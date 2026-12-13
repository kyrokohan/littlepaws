// Command littlepaws runs your shell with a little cat in your terminal.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"glonk.dev/bitmap"
	"glonk.dev/engine"
	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/kyrokohan/littlepaws/internal/config"
	"github.com/kyrokohan/littlepaws/internal/control"
	"github.com/kyrokohan/littlepaws/internal/input"
	"github.com/kyrokohan/littlepaws/internal/overlay"
	"github.com/kyrokohan/littlepaws/internal/pet"
	"github.com/kyrokohan/littlepaws/internal/relay"
	"github.com/kyrokohan/littlepaws/internal/screen"
	"github.com/kyrokohan/littlepaws/internal/skin"
)

// zshHook is what littlepaws init zsh prints, for eval in ~/.zshrc: zsh marks where each command
// starts and ends, with its exit status, inside littlepaws only. Never the prompt marks A and B,
// which change what Ghostty's Cmd+K does.
const zshHook = `# littlepaws: marks where each command starts and ends, for the cat's reactions.
# Only OSC 133 C and D, and only inside littlepaws.
if [[ -n $LITTLEPAWS_PID ]]; then
  _littlepaws_preexec() { builtin print -rn -- $'\e]133;C\a' }
  _littlepaws_precmd() { builtin print -rn -- $'\e]133;D;'$?$'\a' }
  autoload -Uz add-zsh-hook
  add-zsh-hook preexec _littlepaws_preexec
  add-zsh-hook precmd _littlepaws_precmd
fi
`

// envPID names the running littlepaws in its shell's environment, so a second one refuses.
const envPID = "LITTLEPAWS_PID"

// colors name the cat's coats, as the config file and -poses do. Orange is the default.
var colors = [skin.NumCoats]string{skin.Orange: "orange", skin.Black: "black", skin.Grey: "grey", skin.White: "white", skin.Calico: "calico"}

// sizes are how many rows tall -size may make the cat, the default first: skin.Cats' order.
var sizes = [2]int{3, 4}

// maxConfig is the most a config file may hold. Anything larger is not one.
const maxConfig = 64 << 10

// choice is the pet, the hotkey and the reactions the config file and the flags pick.
type choice struct {
	coat  skin.Coat
	rows  int
	key   byte // the hotkey is Ctrl with it; 0: no hotkey
	react bool // the pet reacts to the shell's commands
}

// defaults are what no config file picks: the orange cat 3 rows tall, Ctrl-], and reactions.
var defaults = choice{skin.Orange, sizes[0], ']', true}

// configPath is $XDG_CONFIG_HOME/littlepaws/config.toml when that is an absolute path, else
// ~/.config/littlepaws/config.toml; "" when neither can be known.
func configPath() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "littlepaws", "config.toml")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "littlepaws", "config.toml")
	}
	return ""
}

// loadConfig reads the config file at path. No file is no warning; a file that cannot be read,
// or that the reader refuses, is a warning and the empty File, so the defaults hold.
func loadConfig(path string) (f config.File, warn string) {
	if path == "" {
		return config.File{}, ""
	}
	bad := func(why string) (config.File, string) {
		return config.File{}, fmt.Sprintf("%s: %s; using the defaults", path, why)
	}
	// Stat first: opening a FIFO would wait for a writer, and the shell with it.
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return config.File{}, ""
	case err != nil:
		return bad("cannot be read")
	case !info.Mode().IsRegular():
		return bad("is not a regular file")
	case info.Size() > maxConfig:
		return bad("is over 64 KB")
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) > maxConfig {
		return bad("cannot be read")
	}
	defer func() {
		if recover() != nil {
			f, warn = bad("cannot be read: littlepaws failed reading it")
		}
	}()
	if f, err = config.Parse(b); err != nil {
		return bad(err.Error())
	}
	return f, ""
}

// choose picks the pet the config file names: every default, and an error naming the first
// fault, if a value is not one littlepaws knows. rows, when not 0, is a -size flag, which wins.
func choose(f config.File, rows int) (choice, error) {
	c, err := chooseFile(f)
	if err != nil {
		c = defaults
	}
	if rows != 0 {
		c.rows = rows
	}
	return c, err
}

// chooseFile reads the file's hotkey and one pet, as choose does, with no flag.
func chooseFile(f config.File) (choice, error) {
	c := defaults
	switch k := strings.ToLower(f.Hotkey); {
	case k == "none":
		c.key = 0
	case len(k) == len("ctrl-]") && strings.HasPrefix(k, "ctrl-") && (k[5] == ']' || 'a' <= k[5] && k[5] <= 'z' && !strings.ContainsRune("hijm", rune(k[5]))):
		c.key = k[5]
	case k != "":
		// A terminal sends Ctrl-H, -I, -J and -M as Backspace, Tab and Enter.
		return c, fmt.Errorf("hotkey %.24q is not ctrl-], ctrl- and a letter but h, i, j or m, or none", f.Hotkey)
	}
	c.react = !f.NoReact
	if len(f.Pets) > 1 {
		return c, errors.New("one [[pet]] for now")
	}
	if len(f.Pets) == 0 {
		return c, nil
	}
	p := f.Pets[0]
	if p.Kind != "" && p.Kind != "cat" {
		return c, fmt.Errorf("kind %.24q is not cat", p.Kind)
	}
	if p.Color != "" {
		i := slices.Index(colors[:], p.Color)
		if p.Color == "gray" {
			i = int(skin.Grey)
		}
		if i < 0 {
			return c, fmt.Errorf("color %.24q is not orange, black, grey, white or calico", p.Color)
		}
		c.coat = skin.Coat(i)
	}
	if p.Size != 0 {
		if !slices.Contains(sizes[:], p.Size) {
			return c, fmt.Errorf("size %d is not 3 or 4", p.Size)
		}
		c.rows = p.Size
	}
	return c, nil
}

// catSkin is the cat of coat c, rows tall; nil for a size that does not ship.
func catSkin(c skin.Coat, rows int) *skin.Skin {
	for i, n := range sizes {
		if n == rows {
			return skin.Cats[c][i]
		}
	}
	return nil
}

// version is the release this program is: the release workflow sets it. Built any other way it
// is empty, and -version prints what the build recorded.
var version string

func main() { os.Exit(run()) }

// programVersion is the release's version, else the module's as go install recorded it, else dev.
func programVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

// run starts the user's shell through the relay and returns the exit status to leave with.
func run() int {
	debugGrid := flag.String("debug-grid", "", "on SIGUSR1, write what the shadow screen sees (no characters) to `file`")
	bare := flag.Bool("bare", false, "relay only, with no shadow screen and no pets: the baseline for timing")
	poses := flag.Bool("poses", false, "print every frame of every pet, and leave")
	size := flag.Int("size", sizes[0], "how many rows tall the cat is: 3 or 4, whatever the config file says")
	showVersion := flag.Bool("version", false, "print the version, and leave")
	flag.Parse()
	if *showVersion {
		fmt.Println(programVersion())
		return 0
	}
	if *poses {
		return exit(0, writePoses(os.Stdout))
	}
	switch args := flag.Args(); {
	case len(args) == 1 && args[0] == "shoo":
		return shoo()
	case len(args) == 2 && args[0] == "init" && args[1] == "zsh":
		fmt.Print(zshHook)
		return 0
	case len(args) > 0 && args[0] == "init":
		fmt.Fprintln(os.Stderr, "littlepaws: init knows only zsh: littlepaws init zsh")
		return 2
	case len(args) > 0:
		fmt.Fprintf(os.Stderr, "littlepaws: unknown command %q; the commands are shoo and init zsh\n", args[0])
		return 2
	}
	sized, badSize := 0, false // -size, when given: it wins over the config file
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "size" {
			sized, badSize = *size, catSkin(skin.Orange, *size) == nil
		}
	})
	if badSize {
		fmt.Fprintln(os.Stderr, "littlepaws: -size is 3 or 4")
		return 2
	}

	if _, ok := running(); ok {
		fmt.Fprintln(os.Stderr, "littlepaws: already running in this terminal")
		return 1
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "littlepaws: needs a terminal")
		return 1
	}
	cols, rows, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		fmt.Fprintln(os.Stderr, "littlepaws:", err)
		return 1
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell)
	cmd.Env = append(os.Environ(), envPID+"="+strconv.Itoa(os.Getpid()))
	if *bare {
		return exit(relay.Run(os.Stdin, os.Stdout, cmd, nil, nil, nil))
	}

	// Said at start, where it scrolls away with the old screen, and again on leaving.
	path := configPath()
	file, warn := loadConfig(path)
	pick, err := choose(file, sized)
	if err != nil {
		warn = fmt.Sprintf("%s: %v; using the defaults", path, err)
	}
	if warn != "" {
		fmt.Fprintln(os.Stderr, "littlepaws:", warn)
	}
	cat := catSkin(pick.coat, pick.rows)

	shadow := screen.New(cols, rows)
	defer shadow.Close()
	if *debugGrid != "" {
		go dumpOnSignal(shadow, *debugGrid)
	}
	ov := overlay.New(os.Stdout, shadow)
	cmds, send := commands()
	// The terminal's answers to the overlay's cursor requests come back with the keys, and so
	// does the hotkey.
	keys := input.New(ov.CursorAt, send, pick.key)
	pets, err := newPets(ov, shadow, cat, keys.Keys, uint64(time.Now().UnixNano()))
	if err != nil {
		ov.Close()
		return exit(0, err)
	}
	pets.noReact = !pick.react
	nudge := make(chan struct{}, 1)
	ov.Nudge(nudge)
	go guard(func() { loop(pets.step, pets.hide, pets.stroke, nudge, cmds) }, ov.Fail)
	// Closed before the terminal's settings are restored, and again for a return before raw mode.
	// The overlay asks nothing until the keys path is live: an answer before raw mode is echoed.
	status, err := relay.Run(os.Stdin, ov, cmd, ov.Resize, func(w io.Writer) io.Writer {
		ov.Ask(keys.Asked)
		return keys.To(w)
	}, func() { ov.Close() })
	// Printed with the terminal restored; the status stays the shell's.
	if fault := ov.Close(); fault != nil {
		fmt.Fprintln(os.Stderr, "littlepaws:", fault)
	}
	if warn != "" {
		fmt.Fprintln(os.Stderr, "littlepaws:", warn)
	}
	return exit(status, err)
}

// guard runs f and hands fail what it panics with, and where: a fault in the pets' code stops the
// pets, not the shell.
func guard(f func(), fail func(v any, stack []byte)) {
	defer func() {
		if v := recover(); v != nil {
			fail(v, debug.Stack())
		}
	}()
	f()
}

// exit turns the relay's result into the status littlepaws leaves with.
func exit(status int, err error) int {
	if err != nil {
		fmt.Fprintln(os.Stderr, "littlepaws:", err)
		return 1
	}
	return status
}

// pets looks at the shadow, lets each pet think and shows them through the overlay: a list of
// one cat for now.
type pets struct {
	ov     *overlay.Overlay
	shadow *screen.Screen
	skin   *skin.Skin
	fb     *engine.FrameBuffer // where a frame is drawn into cells
	keys   func() uint64       // how many times keys went to the shell so far
	seen   uint64              // keys at the last step
	all    []critter
	t      pet.Terrain
	kinds  []screen.Kind
	taken  []pet.Box
	cells  []overlay.Cell
	petted bool // stroked since the last step
	// react = false: no command or word reaches a pet, and no row is compared
	noReact bool
}

// critter is one pet: its body and its mind.
type critter struct {
	body pet.Pet
	mind pet.Mind
}

// newPets is a cat of skin s, about to fall in at a column picked by seed, which its mind's
// choices also come from. keys counts the times keys went to the shell.
func newPets(ov *overlay.Overlay, shadow *screen.Screen, s *skin.Skin, keys func() uint64, seed uint64) (*pets, error) {
	fb, err := engine.NewFrameBuffer(s.W, s.H/2+1)
	if err != nil {
		return nil, err
	}
	cols, _ := shadow.Size()
	x := 0
	if n := cols - s.W; n > 0 {
		x = int(seed % uint64(n))
	}
	body := pet.Pet{X: x, W: s.W, H: s.H, FootL: s.FootL, FootR: s.FootR, Air: true}
	return &pets{ov: ov, shadow: shadow, skin: s, fb: fb, keys: keys, all: []critter{{body, pet.NewMind(seed)}}}, nil
}

// loop calls step at once, then again a tick later while it returns 0. Otherwise it sleeps for as
// long as step returned, unless nudged first by output, which wakes it a tick after the last
// look. step gets the time the pets have lived since its last call. ToggleHide on cmds hides
// them: hide is called in place of step, at once and then on output, and the pets do not age
// until the next ToggleHide, which steps them at once. Pet on cmds calls stroke and steps them at
// once; hidden pets are not petted.
func loop(step func(dt time.Duration) time.Duration, hide, stroke func(), nudge <-chan struct{}, cmds <-chan control.Command) {
	last := time.Now() // the last look, step or hide
	stepped := last    // the pets' clock: the last step, moved on by the time hidden since
	due := last
	timer := time.NewTimer(0)
	hidden, hiddenAt := false, time.Time{}
	for {
		// Nudges are heard only while asleep: a flood nudges on every chunk, and waking for each
		// costs it speed.
		var wake <-chan struct{}
		if next := last.Add(pet.Tick); next.Before(due) {
			wake = nudge
		}
		select {
		case <-timer.C:
		case <-wake:
			due = last.Add(pet.Tick)
			timer.Reset(time.Until(due))
			continue
		case c := <-cmds:
			switch {
			case c == control.ToggleHide:
				now := time.Now()
				if hidden = !hidden; hidden {
					hiddenAt = now
				} else {
					stepped = stepped.Add(now.Sub(hiddenAt))
				}
				due = now
				timer.Reset(0)
			case c == control.Pet && !hidden:
				stroke()
				due = time.Now()
				timer.Reset(0)
			}
			continue
		}
		now := time.Now()
		rest := time.Duration(math.MaxInt64)
		if hidden {
			hide()
		} else {
			rest = step(now.Sub(stepped))
			stepped = now
		}
		last, due = now, now.Add(max(rest, pet.Tick))
		timer.Reset(due.Sub(now))
	}
}

// step lets dt pass for every pet and shows them as they are now. It returns how long they will
// all stay as they are, 0 while one moves.
func (w *pets) step(dt time.Duration) time.Duration {
	var changed bool
	w.t, w.kinds, changed = look(w.shadow, w.t, w.kinds)
	k := w.keys()
	s := pet.Senses{Keys: int(k - w.seen), Changed: changed}
	if !w.noReact {
		s.Status, s.Took, s.Ended = w.ov.Ended()
		s.Word, s.WordX, s.WordY = w.shadow.Word()
	}
	w.seen = k
	rest := time.Duration(math.MaxInt64)
	// The badge goes first, so a pet passing over it is drawn in front.
	w.cells = badgeCells(w.cells[:0], w.t, false)
	for i := range w.all {
		c := &w.all[i]
		w.taken = w.taken[:0]
		for j, o := range w.all {
			if j != i {
				w.taken = append(w.taken, o.body.Box())
			}
		}
		c.mind, c.body = pet.Think(c.mind, c.body, w.t, w.taken, s, dt)
		if w.petted {
			// After the step, so the purr starts now and not when the pets last looked.
			c.mind = c.mind.Petted()
		}
		w.cells = petCells(w.cells, w.fb, w.skin.Frame(c.mind.Pose, c.mind.Frame, c.mind.Left), c.body)
		if c.mind.Purring() {
			w.cells = append(w.cells, heart(c.body, c.mind.Left))
		}
		rest = min(rest, c.mind.Rest())
	}
	w.petted = false
	w.ov.Show(w.cells)
	return rest
}

// stroke pets every pet at the next step.
func (w *pets) stroke() { w.petted = true }

// heartColour is the cat's nose pink.
const heartColour = 211

// heart is the cell a purring p shows above its head, facing left or right. The cats' heads start
// in their fifth column from the tail, so the heart sits over the middle of that.
func heart(p pet.Pet, left bool) overlay.Cell {
	x := p.X + (p.W+4)/2
	if left {
		x = p.X + p.W - 1 - (p.W+4)/2
	}
	return overlay.Cell{X: x, Y: (p.Y-p.H)>>1 - 1, Glyph: '♥', FG: heartColour, NoBG: true}
}

// The badge's colours: orange while the pets show, whatever the cat's coat, so a grey cat's badge
// never reads as hidden; mid grey while they are hidden.
const (
	badgeShown  = 215
	badgeHidden = 244
)

// badgeCells appends the lp badge for the screen t shows, grey while the pets are hidden. It sits
// in the two cells before the last column, on the topmost row where both are blank, else the
// topmost where both are sure, and never on the cursor's cell, which the overlay would not draw.
func badgeCells(dst []overlay.Cell, t pet.Terrain, hidden bool) []overlay.Cell {
	if t.Cols < 3 {
		return dst
	}
	fg := uint8(badgeShown)
	if hidden {
		fg = badgeHidden
	}
	x := t.Cols - 3
	for _, most := range [...]pet.Kind{pet.Blank, pet.Text} {
		fits := func(x, y int) bool { return t.At(x, y) <= most && (x != t.CursorX || y != t.CursorY) }
		for y := range t.Rows {
			if fits(x, y) && fits(x+1, y) {
				return append(dst,
					overlay.Cell{X: x, Y: y, Glyph: 'l', FG: fg, NoBG: true},
					overlay.Cell{X: x + 1, Y: y, Glyph: 'p', FG: fg, NoBG: true})
			}
		}
	}
	return dst
}

// hide takes the pets off the screen, putting back what they covered, and shows the badge grey.
func (w *pets) hide() {
	// A command that ends or a word that shows while the pets are hidden is not reacted to when
	// they come back.
	w.ov.Ended()
	if !w.noReact {
		w.shadow.Word()
	}
	w.t, w.kinds, _ = look(w.shadow, w.t, w.kinds)
	w.cells = badgeCells(w.cells[:0], w.t, true)
	w.ov.Show(w.cells)
}

// commands is where the pets' loop hears from outside, and send what the hotkey hands its
// commands to. Each SIGUSR2, which littlepaws shoo sends, arrives as ToggleHide.
func commands() (cmds <-chan control.Command, send func(control.Command)) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, unix.SIGUSR2)
	c, send := queue()
	go func() {
		for range sig {
			send(control.ToggleHide)
		}
	}()
	return c, send
}

// queue returns a channel of commands and a send to it that never waits: the input filter sends
// with its write lock held, and a full queue drops the command rather than stall the keys.
func queue() (<-chan control.Command, func(control.Command)) {
	c := make(chan control.Command, 8)
	return c, func(cmd control.Command) {
		select {
		case c <- cmd:
		default:
		}
	}
}

// shoo hides or shows the pets of the littlepaws this shell runs in, and returns the status to
// leave with.
func shoo() int {
	pid, ok := running()
	if !ok {
		fmt.Fprintln(os.Stderr, "littlepaws: not running in this terminal")
		return 1
	}
	if err := unix.Kill(pid, unix.SIGUSR2); err != nil {
		fmt.Fprintln(os.Stderr, "littlepaws:", err)
		return 1
	}
	return 0
}

// running returns the littlepaws named in the environment, if that process is one. The name can
// outlive it, as in a tmux server started inside one, and SIGUSR2 ends most programs.
func running() (int, bool) {
	pid, err := strconv.Atoi(os.Getenv(envPID))
	if err != nil || pid <= 0 || !isLittlepaws(pid) {
		return 0, false
	}
	return pid, true
}

// isLittlepaws reports whether process pid runs a program of this one's name.
func isLittlepaws(pid int) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && filepath.Base(strings.TrimSpace(string(out))) == filepath.Base(self)
}

// look copies what the shadow shows into t, as pets see it, reusing t's and kinds' memory, and
// reports whether a cell's kind, the cursor or the size differs from t's.
func look(s *screen.Screen, t pet.Terrain, kinds []screen.Kind) (pet.Terrain, []screen.Kind, bool) {
	old, cols, x, y := t.Cells, t.Cols, t.CursorX, t.CursorY
	kinds, t.Cols, t.CursorX, t.CursorY = s.Kinds(kinds[:0])
	changed := len(kinds) != len(old) || t.Cols != cols || t.CursorX != x || t.CursorY != y
	t.Rows = 0
	if t.Cols > 0 {
		t.Rows = len(kinds) / t.Cols
	}
	t.Cells = t.Cells[:0]
	for i, k := range kinds {
		c := pet.Blank
		switch k {
		case screen.Text:
			c = pet.Text
		case screen.Unsure:
			c = pet.Unsure
		}
		// old shares t.Cells' memory: cell i is read before the append below writes it.
		changed = changed || old[i] != c
		t.Cells = append(t.Cells, c)
	}
	return t, kinds, changed
}

// petCells appends the cells of frame drawn for p, through fb, a scratch buffer p.W wide and
// p.H/2+1 tall. With its feet half a row off the grid the picture sits one pixel lower in a
// buffer one row taller; under Seamless, whole cells, it is drawn half a row lower instead. A
// cell with no pixel is left out, so the text there shows.
func petCells(dst []overlay.Cell, fb *engine.FrameBuffer, frame *bitmap.Bitmap, p pet.Pet) []overlay.Cell {
	c := fb.Canvas()
	top := p.Y - p.H
	row, off := top>>1, top&1 // floor, above the screen too
	if c.Seamless {
		row, off = (top+1)>>1, 0
	}
	fb.Clear()
	frame.Draw(c, 0, off)
	c.Compose()
	for y := range fb.Height() {
		for x := range fb.Width() {
			cell := fb.At(x, y)
			if cell.Foreground.IsDefault() && cell.Background.IsDefault() {
				continue
			}
			dst = append(dst, overlay.Cell{
				X: p.X + x, Y: row + y, Glyph: cell.Character,
				FG: xterm[cell.Foreground], BG: xterm[cell.Background], NoBG: cell.Background.IsDefault(),
			})
		}
	}
	return dst
}

// dumpOnSignal writes the shadow's mask to path on each SIGUSR1.
func dumpOnSignal(shadow *screen.Screen, path string) {
	usr1 := make(chan os.Signal, 1)
	signal.Notify(usr1, unix.SIGUSR1)
	for range usr1 {
		f, err := os.Create(path)
		if err != nil {
			continue
		}
		shadow.WriteMask(f)
		f.Close()
	}
}
