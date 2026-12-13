package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/cvt"
	"glonk.dev/bitmap"
	"glonk.dev/engine"
	"golang.org/x/sys/unix"

	"github.com/kyrokohan/littlepaws/internal/config"
	"github.com/kyrokohan/littlepaws/internal/control"
	"github.com/kyrokohan/littlepaws/internal/overlay"
	"github.com/kyrokohan/littlepaws/internal/pet"
	"github.com/kyrokohan/littlepaws/internal/screen"
	"github.com/kyrokohan/littlepaws/internal/skin"
)

// A release says the version it was built as; any other build says something.
func TestProgramVersion(t *testing.T) {
	defer func(v string) { version = v }(version)
	version = "v1.2.3"
	if got := programVersion(); got != "v1.2.3" {
		t.Errorf("a release built as v1.2.3 says %q", got)
	}
	version = ""
	if got := programVersion(); got == "" {
		t.Error("a build with no version says nothing")
	}
}

// look gives pets what -debug-grid shows, cell for cell, with the cursor, and reuses its memory.
// It says when a cell's kind or the cursor changed since the last look, and only then.
func TestLookMatchesTheMask(t *testing.T) {
	s := screen.New(12, 4)
	defer s.Close()
	var (
		tr    pet.Terrain
		kinds []screen.Kind
	)
	for _, out := range []string{
		"hi there\r\n\x1b[41m  \x1b[m a\U0001F44Db\r\nabc",
		"\x1b[2J\x1b[H猫x\r\n\r\n\x1b[4;3Hzz",
	} {
		s.Write([]byte(out))
		var changed bool
		if tr, kinds, changed = look(s, tr, kinds); !changed {
			t.Errorf("after %q: look saw no change", out)
		}
		var mask bytes.Buffer
		if err := s.WriteMask(&mask); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(mask.String(), "\n"), "\n")
		var head string
		fmt.Sscanf(lines[0], "%s", &head)
		if want := fmt.Sprintf("%dx%d", tr.Cols, tr.Rows); head != want {
			t.Fatalf("after %q: mask is %s, terrain %s", out, head, want)
		}
		for y, row := range lines[1:] {
			for x, ch := range row {
				got := ".#?"[tr.At(x, y)]
				if x == tr.CursorX && y == tr.CursorY {
					got = '@'
				}
				if rune(got) != ch {
					t.Errorf("after %q: cell %d,%d is %c, the mask has %c", out, x, y, got, ch)
				}
			}
		}
	}
	if _, _, changed := look(s, tr, kinds); changed {
		t.Error("a second look with no output saw a change")
	}
	// The cursor alone moves: the cells and the size are as they were.
	s.Write([]byte("\x1b[1;1H"))
	if tr, kinds, _ = look(s, tr, kinds); tr.CursorX != 0 || tr.CursorY != 0 {
		t.Fatalf("cursor at %d,%d after a home", tr.CursorX, tr.CursorY)
	}
	s.Write([]byte("\x1b[2;5H"))
	tr, kinds, changed := look(s, tr, kinds)
	if !changed {
		t.Error("a cursor move alone is no change")
	}
	// Text alone changes: the cursor goes back where it was.
	s.Write([]byte("\x1b[3;1Hzz\x1b[2;5H"))
	if _, _, changed := look(s, tr, kinds); !changed {
		t.Error("new text with the cursor where it was is no change")
	}
	if n := testing.AllocsPerRun(10, func() { tr, kinds, _ = look(s, tr, kinds) }); n != 0 {
		t.Errorf("look allocates %v times a call", n)
	}
}

// appendCell writes a cell's palette colours as xterm-256 codes, from a reset, and none for the
// terminal's own colours.
func TestAppendCell(t *testing.T) {
	for _, tc := range []struct {
		c    engine.Cell
		want string
	}{
		{engine.Cell{Character: ' '}, "\x1b[0m "},
		{engine.Cell{Character: ' ', Background: engine.Palette(215)}, "\x1b[0;48;5;215m "},
		{engine.Cell{Character: '▀', Foreground: engine.Palette(16)}, "\x1b[0;38;5;16m▀"},
		{engine.Cell{Character: '▀', Foreground: engine.Palette(255), Background: engine.Palette(0)}, "\x1b[0;38;5;255;48;5;0m▀"},
	} {
		if got := string(appendCell(nil, tc.c)); got != tc.want {
			t.Errorf("appendCell(%+v) = %q, want %q", tc.c, got, tc.want)
		}
	}
}

// -poses shows every frame of every skin once, in order, under its label.
func TestPosesNamesEveryFrame(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	var b bytes.Buffer
	if err := writePoses(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.ContainsAny(out, "▀▄") {
		t.Error("no half blocks outside Terminal.app")
	}
	rest := out
	for _, sh := range sheets {
		want := []string{sh.name + ":"}
		for p := range skin.NumPoses {
			n := sh.s.Len(p)
			for i := range n {
				label := p.String()
				if n > 1 {
					label = fmt.Sprintf("%v %d", p, i+1)
				}
				want = append(want, label)
			}
		}
		for _, w := range want {
			i := strings.Index(rest, w)
			if i < 0 {
				t.Fatalf("%q missing, or out of order, in:\n%s", w, out)
			}
			rest = rest[i+len(w):]
		}
	}
	if got, want := strings.Count(out, "sleep"), len(sheets); got != want {
		t.Errorf("sleep shows %d times, want %d", got, want)
	}
	for c, color := range colors {
		if color == "" || strings.Count(out, color+" cat, -size") != len(sizes) {
			t.Errorf("coat %d (%q) is not on the sheet in every size", c, color)
		}
	}
}

// Under Terminal.app glonk draws whole cells, and so does -poses.
func TestPosesInTerminalApp(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "Apple_Terminal")
	var b bytes.Buffer
	if err := writePoses(&b); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(b.String(), "▀▄") {
		t.Error("half blocks under Terminal.app")
	}
}

// -size n gives a cat n rows tall, in every colour, and no other size gives a cat.
func TestSizes(t *testing.T) {
	for c := range skin.NumCoats {
		for _, n := range sizes {
			if s := catSkin(c, n); s == nil || s.H != 2*n {
				t.Errorf("%s, -size %d: %+v, want a cat %d half rows tall", colors[c], n, s, 2*n)
			}
		}
		for _, n := range []int{0, 2, 5} {
			if catSkin(c, n) != nil {
				t.Errorf("%s, -size %d gives a cat", colors[c], n)
			}
		}
	}
}

// petCells draws a frame at either half-row offset, above the top row too: a cell with one pixel
// is a half block on the terminal's background, and under Seamless every cell is whole.
func TestPetCells(t *testing.T) {
	a, b := engine.Palette(215), engine.Palette(16)
	for _, tc := range []struct {
		name        string
		seamless    bool
		top, bottom engine.Color
		feet        int
		want        []overlay.Cell
	}{
		{"feet on a row's edge", false, a, b, 6, []overlay.Cell{{X: 3, Y: 2, Glyph: '▀', FG: 215, BG: 16}}},
		{"feet half a row off", false, a, b, 5, []overlay.Cell{
			{X: 3, Y: 1, Glyph: '▄', FG: 215, NoBG: true},
			{X: 3, Y: 2, Glyph: '▀', FG: 16, NoBG: true},
		}},
		{"above the top row", false, a, b, -1, []overlay.Cell{
			{X: 3, Y: -2, Glyph: '▄', FG: 215, NoBG: true},
			{X: 3, Y: -1, Glyph: '▀', FG: 16, NoBG: true},
		}},
		{"both pixels alike", false, a, a, 6, []overlay.Cell{{X: 3, Y: 2, Glyph: ' ', BG: 215}}},
		{"whole cells", true, a, b, 5, []overlay.Cell{{X: 3, Y: 2, Glyph: ' ', BG: 215}}},
	} {
		pic := bitmap.New(1, 2)
		pic.Set(0, 0, tc.top)
		pic.Set(0, 1, tc.bottom)
		fb, err := engine.NewFrameBuffer(1, 2)
		if err != nil {
			t.Fatal(err)
		}
		fb.Canvas().Seamless = tc.seamless
		if got := petCells(nil, fb, pic, pet.Pet{X: 3, Y: tc.feet, W: 1, H: 2}); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}

	// Every frame of every cat, at both offsets: a cell where the frame has a pixel, and only there.
	for _, sh := range sheets {
		s := sh.s
		fb, err := engine.NewFrameBuffer(s.W, s.H/2+1)
		if err != nil {
			t.Fatal(err)
		}
		fb.Canvas().Seamless = false
		for p := range skin.NumPoses {
			for i := range s.Len(p) {
				for _, left := range []bool{false, true} {
					frame := s.Frame(p, i, left)
					for top := range 2 {
						got := map[[2]int]bool{}
						for _, c := range petCells(nil, fb, frame, pet.Pet{Y: s.H + top, W: s.W, H: s.H}) {
							got[[2]int{c.X, c.Y}] = true
						}
						for y := range s.H/2 + 1 {
							for x := range s.W {
								has := !frame.At(x, 2*y-top).IsDefault() || !frame.At(x, 2*y+1-top).IsDefault()
								if got[[2]int{x, y}] != has {
									t.Errorf("%s, %v %d, left %t, %d pixel down: cell %d,%d drawn %t, has a pixel %t", sh.name, p, i, left, top, x, y, !has, has)
								}
							}
						}
					}
				}
			}
		}
	}
}

// lockedBuffer is a terminal that keeps what is written to it, safe for use by two goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b = append(l.b, p...)
	return len(p), nil
}

// bytes is what was written so far.
func (l *lockedBuffer) bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.b)
}

// settled waits until nothing more has been written for 100 ms, and is how much was.
func (l *lockedBuffer) settled(t *testing.T) int {
	t.Helper()
	n, since := -1, time.Now()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if m := len(l.bytes()); m != n {
			n, since = m, time.Now()
		} else if time.Since(since) >= 100*time.Millisecond {
			return n
		}
	}
	t.Fatal("the overlay kept writing")
	return 0
}

// thinkUntil steps w a tick at a time, for at most a minute of its time, until done holds for its
// cat, and lists the poses the cat showed.
func thinkUntil(t *testing.T, w *pets, what string, done func(critter) bool) []skin.Pose {
	t.Helper()
	var poses []skin.Pose
	for i := 0; ; i++ {
		c := w.all[0]
		if i == int(time.Minute/pet.Tick) {
			t.Fatalf("not %s after a minute: it showed %v and is at %d,%d", what, poses, c.body.X, c.body.Y)
		}
		w.step(pet.Tick)
		c = w.all[0]
		if len(poses) == 0 || poses[len(poses)-1] != c.mind.Pose {
			poses = append(poses, c.mind.Pose)
		}
		if done(c) {
			return poses
		}
	}
}

// Through the real overlay, on the pets' own clock: the cat falls in, finds the line of text and
// rests on it, falls to the floor when the screen is cleared, and once littlepaws stops the
// terminal shows what the shell printed, and no cat.
func TestCatLivesOnScreen(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	const cols, rows = 40, 12
	shadow := screen.New(cols, rows)
	defer shadow.Close()
	var term lockedBuffer
	ov := overlay.New(&term, shadow)
	// Seed 25 drops it at column 25, off the line, so it gets there by a jump.
	w, err := newPets(ov, shadow, skin.Cat, noKeys, 25)
	if err != nil {
		t.Fatal(err)
	}
	child := "\r\n\r\n\r\n\r\nhello world\r\n$ "
	ov.Write([]byte(child))
	thinkUntil(t, w, "on the line", func(c critter) bool {
		return !c.body.Air && c.body.Y == 8 && c.mind.Pose == skin.Idle
	})
	// The nose: the badge is orange too.
	for deadline := time.Now().Add(5 * time.Second); !bytes.Contains(term.bytes(), []byte(";5;211")); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the cat was never drawn")
		}
	}

	ov.Write([]byte("\x1b[H\x1b[2J"))
	child += "\x1b[H\x1b[2J"
	poses := thinkUntil(t, w, "on the floor", func(c critter) bool {
		return c.body.Y == 2*rows && c.mind.Pose == skin.Idle
	})
	if want := []skin.Pose{skin.Startled, skin.Fall, skin.Land, skin.Idle}; !slices.Equal(poses, want) {
		t.Errorf("after the clear it showed %v, want %v", poses, want)
	}
	term.settled(t)
	out := term.bytes()
	if _, after, _ := bytes.Cut(out, []byte("\x1b[2J")); !bytes.Contains(after, []byte(";5;211")) {
		t.Fatal("the cat was not drawn after the clear")
	}

	if err := ov.Close(); err != nil {
		t.Fatal(err)
	}
	sameAsChild(t, cols, rows, child, term.bytes())
}

// sameAsChild checks that a terminal fed out shows what one fed only the child's bytes does.
func sameAsChild(t *testing.T, cols, rows int, child string, out []byte) {
	t.Helper()
	ref, got := emulate(cols, rows, []byte(child)), emulate(cols, rows, out)
	defer ref.Close()
	defer got.Close()
	if rc, gc := ref.CursorPosition(), got.CursorPosition(); rc != gc {
		t.Errorf("cursor at %v, want %v", gc, rc)
	}
	for y := range rows {
		for x := range cols {
			if rc, gc := ref.CellAt(x, y), got.CellAt(x, y); rc.Content != gc.Content || !rc.Style.Equal(&gc.Style) {
				t.Fatalf("cell %d,%d is %+v, want %+v\ngot:\n%s", x, y, *gc, *rc, got.String())
			}
		}
	}
}

// emulate is a terminal that has been fed out.
func emulate(cols, rows int, out []byte) *cvt.Emulator {
	e := cvt.NewEmulator(cols, rows)
	go io.Copy(io.Discard, e)
	e.Write(out)
	return e
}

// A resting cat with no output writes nothing.
func TestIdleWritesNothing(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	shadow := screen.New(40, 12)
	defer shadow.Close()
	var term lockedBuffer
	ov := overlay.New(&term, shadow)
	defer ov.Close()
	w, err := newPets(ov, shadow, skin.Cat, noKeys, 1)
	if err != nil {
		t.Fatal(err)
	}
	thinkUntil(t, w, "resting", func(c critter) bool { return c.mind.Rest() > 0 })
	n := term.settled(t)
	for range 2 * time.Second / pet.Tick {
		w.step(pet.Tick)
		time.Sleep(time.Millisecond)
	}
	if m := term.settled(t); m != n {
		t.Errorf("a resting cat wrote %d bytes in 2 s", m-n)
	}
}

// After a minute and a half with no key and no change, the cat loafs where it is and writes
// nothing, however long the loop leaves it.
func TestSleepyWritesNothing(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	shadow := screen.New(40, 12)
	defer shadow.Close()
	var term lockedBuffer
	ov := overlay.New(&term, shadow)
	defer ov.Close()
	w, err := newPets(ov, shadow, skin.Cat, noKeys, 1)
	if err != nil {
		t.Fatal(err)
	}
	// As the loop does: a tick while it moves, else as long as it rests.
	rest := w.step(pet.Tick)
	steps := func(d time.Duration) {
		for at := time.Duration(0); at < d; {
			dt := max(min(rest, d-at), pet.Tick)
			rest, at = w.step(dt), at+dt
			time.Sleep(time.Millisecond)
		}
	}
	steps(100 * time.Second)
	thinkUntil(t, w, "loafing", func(c critter) bool { return c.mind.Pose == skin.Sleep })
	n, at := term.settled(t), w.all[0].body
	steps(5 * time.Minute)
	if c := w.all[0]; c.body != at || c.mind.Pose != skin.Sleep {
		t.Errorf("5 minutes later it is at %d,%d showing %v, was loafing at %d,%d", c.body.X, c.body.Y, c.mind.Pose, at.X, at.Y)
	}
	if m := term.settled(t); m != n {
		t.Errorf("a sleepy cat wrote %d bytes in 5 minutes", m-n)
	}
}

// noKeys is a key count for tests: nothing typed.
func noKeys() uint64 { return 0 }

// The loop steps each tick while a pet moves, and sleeps while they rest, until output nudges it.
func TestLoopSleepsUntilNudged(t *testing.T) {
	run := func(rest time.Duration) (chan time.Duration, chan struct{}) {
		steps, nudge := make(chan time.Duration, 100), make(chan struct{}, 1)
		go loop(func(dt time.Duration) time.Duration {
			select {
			case steps <- dt:
			default:
			}
			return rest
		}, func() {}, func() {}, nudge, nil)
		<-steps // the first step comes at once
		return steps, nudge
	}

	steps, nudge := run(0)
	nudge <- struct{}{}
	for range 3 {
		select {
		case <-steps:
		case <-time.After(2 * time.Second):
			t.Fatal("a moving pet was not stepped every tick")
		}
	}
	// Awake, it does not wake for output: a flood would wake it for every chunk.
	if len(nudge) != 1 {
		t.Error("the loop took a nudge while a pet moved")
	}

	steps, nudge = run(10 * time.Second)
	select {
	case <-steps:
		t.Fatal("a resting pet was stepped")
	case <-time.After(150 * time.Millisecond):
	}
	nudge <- struct{}{}
	select {
	case dt := <-steps:
		if dt < 150*time.Millisecond {
			t.Errorf("stepped with %v gone, want the time since the last step", dt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("output did not wake it")
	}
}

// A name left in the environment stops a start only while it names a running littlepaws: a tmux
// server keeps the name of the littlepaws it was started in.
func TestRunning(t *testing.T) {
	t.Setenv(envPID, "")
	if _, ok := running(); ok {
		t.Error("running with no littlepaws named")
	}
	sleep := exec.Command("sleep", "30")
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	defer sleep.Process.Kill()
	t.Setenv(envPID, strconv.Itoa(sleep.Process.Pid))
	if _, ok := running(); ok {
		t.Error("running with sleep named")
	}
	sleep.Process.Kill()
	sleep.Wait()
	if _, ok := running(); ok {
		t.Error("running with a process gone named")
	}
	t.Setenv(envPID, strconv.Itoa(os.Getpid()))
	if pid, ok := running(); !ok || pid != os.Getpid() {
		t.Errorf("running = %d, %v with this test, a program of its own name, named", pid, ok)
	}
}

// littlepaws starts under a name left behind, and refuses under a running littlepaws's. It runs
// itself again as littlepaws, with no terminal: past the check, the start ends for want of one.
func TestStartsUnderAStaleName(t *testing.T) {
	if os.Getenv("LITTLEPAWS_TEST_RUN") == "1" {
		os.Args = os.Args[:1]
		os.Exit(run())
	}
	sleep := exec.Command("sleep", "30")
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	defer sleep.Process.Kill()
	for _, c := range []struct {
		pid  int
		want string
	}{{sleep.Process.Pid, "needs a terminal"}, {os.Getpid(), "already running"}} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestStartsUnderAStaleName$")
		cmd.Env = append(os.Environ(), "LITTLEPAWS_TEST_RUN=1", envPID+"="+strconv.Itoa(c.pid))
		out, _ := cmd.CombinedOutput()
		if !strings.Contains(string(out), c.want) {
			t.Errorf("named %d: %q, want %q", c.pid, out, c.want)
		}
	}
}

// A fault in the pets' loop reaches fail once, with what it panicked with, and ends the loop, not
// littlepaws.
func TestGuarded(t *testing.T) {
	faults, done := make(chan any, 2), make(chan struct{})
	go func() {
		defer close(done)
		guard(func() {
			loop(func(time.Duration) time.Duration { panic("a fault") }, func() {}, func() {}, make(chan struct{}), make(chan control.Command))
		}, func(v any, _ []byte) { faults <- v })
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not end")
	}
	if len(faults) != 1 {
		t.Fatalf("%d faults reached fail, want 1", len(faults))
	}
	if v := <-faults; v != "a fault" {
		t.Errorf("fail got %v", v)
	}
}

// littlepaws shoo signals only a littlepaws: the process named in the environment, once its name
// is checked.
func TestShoo(t *testing.T) {
	t.Setenv(envPID, "")
	if shoo() != 1 {
		t.Error("shoo succeeded with no littlepaws named")
	}

	sleep := exec.Command("sleep", "30")
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	defer sleep.Process.Kill()
	ended := make(chan error, 1)
	go func() { ended <- sleep.Wait() }()
	t.Setenv(envPID, strconv.Itoa(sleep.Process.Pid))
	if shoo() != 1 {
		t.Error("shoo succeeded with sleep named")
	}
	select {
	case err := <-ended:
		t.Errorf("shoo ended sleep: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	usr2 := make(chan os.Signal, 1)
	signal.Notify(usr2, unix.SIGUSR2)
	defer signal.Stop(usr2)
	t.Setenv(envPID, strconv.Itoa(os.Getpid()))
	if shoo() != 0 {
		t.Error("shoo failed with this test, a program of its own name, named")
	}
	select {
	case <-usr2:
	case <-time.After(5 * time.Second):
		t.Error("no SIGUSR2 came")
	}
}

// ToggleHide hides the pets: the loop calls hide in place of step, at once and then on output, at
// most once a tick, and nothing else. The next ToggleHide steps them at once, with none of the
// time hidden.
// The hotkey's send never waits, even while the loop is not reading: the input filter calls it
// with its write lock held.
func TestCommandNeverWaits(t *testing.T) {
	cmds, send := queue()
	done := make(chan struct{})
	go func() {
		for range 100 {
			send(control.ToggleHide)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a send waited on a full queue")
	}
	if len(cmds) == 0 {
		t.Error("nothing was queued")
	}
}

func TestToggleHides(t *testing.T) {
	steps, hides := make(chan time.Duration, 100), make(chan time.Time, 100)
	nudge, cmds, strokes := make(chan struct{}, 1), make(chan control.Command), make(chan struct{}, 10)
	// A moving cat, stepped every tick while shown.
	go loop(func(dt time.Duration) time.Duration {
		steps <- dt
		return 0
	}, func() { hides <- time.Now() }, func() { strokes <- struct{}{} }, nudge, cmds)
	look := func(what string) time.Time {
		t.Helper()
		select {
		case at := <-hides:
			return at
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: no look", what)
		}
		return time.Time{}
	}
	none := func(what string) {
		t.Helper()
		select {
		case <-steps:
			t.Fatalf("%s: stepped while hidden", what)
		case <-hides:
			t.Fatalf("%s: looked with no output", what)
		case <-time.After(150 * time.Millisecond):
		}
	}

	<-steps
	hiddenAt := time.Now()
	cmds <- control.ToggleHide
	look("hidden")
	for len(steps) > 0 {
		<-steps
	}
	none("after the hide")

	nudge <- struct{}{}
	first := look("output")
	nudge <- struct{}{}
	time.Sleep(10 * time.Millisecond)
	// Taken, it holds the next look to a tick after the last; a third waits for that look.
	nudge <- struct{}{}
	time.Sleep(10 * time.Millisecond)
	if len(nudge) != 1 {
		t.Fatal("the hidden loop took a nudge before its next look was due")
	}
	if gap := look("more output").Sub(first); gap < pet.Tick/2 {
		t.Fatalf("two looks %v apart, want a tick", gap)
	}
	look("the waiting nudge")
	none("after the output")
	cmds <- control.Pet
	none("petted while hidden")
	if len(strokes) > 0 {
		t.Fatal("hidden pets were petted")
	}

	hidden := time.Since(hiddenAt)
	cmds <- control.ToggleHide
	select {
	case dt := <-steps:
		if dt >= hidden {
			t.Fatalf("shown again, the pets aged %v: the %v hidden counted", dt, hidden)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not stepped once shown again")
	}
	select {
	case <-hides:
		t.Fatal("looked as hidden once shown again")
	default:
	}
	cmds <- control.Pet
	select {
	case <-strokes:
	case <-time.After(2 * time.Second):
		t.Fatal("shown pets were not petted")
	}
}

// Petted, a resting cat shows a heart over its head for a moment, and the terminal is left as the
// child left it.
func TestPetShowsAHeart(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	const cols, rows = 40, 12
	shadow := screen.New(cols, rows)
	defer shadow.Close()
	var term lockedBuffer
	ov := overlay.New(&term, shadow)
	w, err := newPets(ov, shadow, skin.Cat, noKeys, 5)
	if err != nil {
		t.Fatal(err)
	}
	child := "$ "
	ov.Write([]byte(child))
	thinkUntil(t, w, "resting", func(c critter) bool { return !c.body.Air && c.mind.Rest() > 0 })
	w.stroke()
	// The loop steps a petted cat with all the time it rested since its last step.
	w.step(5 * time.Second)
	c := w.all[0]
	// Over the middle of the head, which faces the way the cat does, a row above its ears.
	x := c.body.X + 7
	if c.mind.Left {
		x = c.body.X + 2
	}
	want := overlay.Cell{X: x, Y: (c.body.Y-c.body.H)/2 - 1, Glyph: '♥', FG: heartColour, NoBG: true}
	if !slices.Contains(w.cells, want) {
		t.Fatalf("petted, no heart %+v among %+v", want, w.cells)
	}
	term.settled(t)
	if !bytes.Contains(term.bytes(), []byte("♥")) {
		t.Fatal("the heart was never drawn")
	}
	w.step(1500 * time.Millisecond)
	if slices.ContainsFunc(w.cells, func(c overlay.Cell) bool { return c.Glyph == '♥' }) {
		t.Fatal("still a heart after the purr")
	}
	if err := ov.Close(); err != nil {
		t.Fatal(err)
	}
	sameAsChild(t, cols, rows, child, term.bytes())
}

// terrain is a screen drawn in -debug-grid's alphabet: . blank, # text, ? unsure, @ the cursor on
// a blank cell.
func terrain(rows ...string) pet.Terrain {
	t := pet.Terrain{Cols: len(rows[0]), Rows: len(rows), CursorX: -1, CursorY: -1}
	for y, row := range rows {
		for x, ch := range row {
			k := pet.Blank
			switch ch {
			case '#':
				k = pet.Text
			case '?':
				k = pet.Unsure
			case '@':
				t.CursorX, t.CursorY = x, y
			}
			t.Cells = append(t.Cells, k)
		}
	}
	return t
}

// The badge takes the two cells before the last column on the topmost row where both are blank,
// else the topmost where both are sure, never the cursor's cell; grey while the pets are hidden.
func TestBadgeCells(t *testing.T) {
	at := func(y int, fg uint8) []overlay.Cell {
		return []overlay.Cell{{X: 5, Y: y, Glyph: 'l', FG: fg, NoBG: true}, {X: 6, Y: y, Glyph: 'p', FG: fg, NoBG: true}}
	}
	for _, tc := range []struct {
		name   string
		screen []string
		hidden bool
		want   []overlay.Cell
	}{
		{"blank", []string{"........", "........", "........"}, false, at(0, 215)},
		{"last column ignored", []string{".......#", "........", "........"}, false, at(0, 215)},
		{"text under l", []string{".....#..", "........", "........"}, false, at(1, 215)},
		{"text under p", []string{"......#.", "........", "........"}, false, at(1, 215)},
		{"two rows full", []string{"########", "########", "........"}, false, at(2, 215)},
		{"cursor on p", []string{"......@.", "........", "........"}, false, at(1, 215)},
		{"every row full", []string{"########", "########", "########"}, false, at(0, 215)},
		{"full, unsure in row 0", []string{"######?#", "########", "########"}, false, at(1, 215)},
		{"full, cursor in row 0", []string{"#####@##", "########", "########"}, false, at(1, 215)},
		{"all unsure", []string{"????????", "????????"}, false, nil},
		{"two columns", []string{"..", ".."}, false, nil},
		{"hidden", []string{"........", "........"}, true, at(0, 244)},
	} {
		if got := badgeCells(nil, terrain(tc.screen...), tc.hidden); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// Through the real overlay: the badge is listed before the cat, moves down when text reaches it,
// is put back while the child has a saved cursor, stays grey and alone once the pets are hidden,
// and leaves the terminal as the child left it.
func TestBadgeOnScreen(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	const cols, rows = 40, 12
	shadow := screen.New(cols, rows)
	defer shadow.Close()
	var term lockedBuffer
	ov := overlay.New(&term, shadow)
	w, err := newPets(ov, shadow, skin.Cat, noKeys, 1)
	if err != nil {
		t.Fatal(err)
	}
	badgeAt := func(y int, fg uint8) {
		t.Helper()
		want := []overlay.Cell{{X: cols - 3, Y: y, Glyph: 'l', FG: fg, NoBG: true}, {X: cols - 2, Y: y, Glyph: 'p', FG: fg, NoBG: true}}
		if len(w.cells) < 2 || !slices.Equal(w.cells[:2], want) {
			t.Fatalf("want the badge first, on row %d in %d: %+v", y, fg, w.cells)
		}
	}
	shows := func(what string, y int, want bool) {
		t.Helper()
		term.settled(t)
		e := emulate(cols, rows, term.bytes())
		defer e.Close()
		if got := e.CellAt(cols-3, y).Content == "l"; got != want {
			t.Fatalf("%s: the terminal shows the badge %t, want %t\n%s", what, got, want, e.String())
		}
	}

	line := strings.Repeat("#", cols-1) + "\r\n"
	w.step(pet.Tick)
	badgeAt(0, badgeShown)
	child := line
	ov.Write([]byte(line))
	w.step(pet.Tick)
	badgeAt(1, badgeShown)
	shows("after a full first line", 1, true)
	ov.Write([]byte("\x1b7"))
	shows("with a saved cursor", 1, false)
	ov.Write([]byte("\x1b8"))
	child += "\x1b7\x1b8"
	shows("restored", 1, true)

	w.hide()
	badgeAt(1, badgeHidden)
	if len(w.cells) != 2 {
		t.Fatalf("hidden, %d cells are shown, want the badge's 2", len(w.cells))
	}
	ov.Write([]byte(line))
	child += line
	w.hide()
	badgeAt(2, badgeHidden)
	shows("hidden, after another full line", 2, true)

	if err := ov.Close(); err != nil {
		t.Fatal(err)
	}
	sameAsChild(t, cols, rows, child, term.bytes())
}

// Through the real overlay: after a resize to 30 columns and the child's home and clear, the badge
// comes back at the new right edge once the resize has settled, with no step needed after.
func TestBadgeReturnsAfterResize(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	shadow := screen.New(20, 6)
	defer shadow.Close()
	var term lockedBuffer
	ov := overlay.New(&term, shadow)
	w, err := newPets(ov, shadow, skin.Cat, noKeys, 1)
	if err != nil {
		t.Fatal(err)
	}
	w.step(pet.Tick)
	term.settled(t)
	ov.Resize(30, 6)
	ov.Write([]byte("\x1b[H\x1b[2J"))
	w.step(pet.Tick)
	if len(w.cells) < 2 || w.cells[0].X != 27 || w.cells[0].Y != 0 {
		t.Fatalf("the badge is placed at %+v, want 27,0", w.cells[:min(len(w.cells), 2)])
	}
	time.Sleep(300 * time.Millisecond)
	term.settled(t)
	e := emulate(30, 6, term.bytes())
	defer e.Close()
	if e.CellAt(27, 0).Content != "l" || e.CellAt(28, 0).Content != "p" {
		t.Fatalf("the terminal has no badge at 27,0 after the resize settled:\n%s", e.String())
	}
	if err := ov.Close(); err != nil {
		t.Fatal(err)
	}
}

// No config file is no warning. A file littlepaws cannot use is one line of warning and the empty
// File, so the defaults hold, and never an end to the start.
func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if f, warn := loadConfig(filepath.Join(dir, "none.toml")); warn != "" || f.Pets != nil {
		t.Errorf("no file: %+v, %q", f, warn)
	}
	good := write("good.toml", "[[pet]]\ncolor = \"black\"\n")
	if f, warn := loadConfig(good); warn != "" || len(f.Pets) != 1 || f.Pets[0].Color != "black" {
		t.Errorf("a good file: %+v, %q", f, warn)
	}
	fifo := filepath.Join(dir, "fifo.toml")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, path, want string }{
		{"a directory", dir, "is not a regular file"},
		{"a FIFO", fifo, "is not a regular file"},
		{"65 KB", write("big.toml", strings.Repeat("#", 65<<10)), "is over 64 KB"},
		{"a syntax error", write("bad.toml", "[[pet]]\ncolour = \"black\"\n"), `line 2: unknown key "colour"`},
	} {
		f, warn := loadConfig(tc.path)
		if !strings.Contains(warn, tc.want) || !strings.HasSuffix(warn, "; using the defaults") || strings.Contains(warn, "\n") || f.Pets != nil {
			t.Errorf("%s: %+v, %q, want one line with %q", tc.name, f, warn, tc.want)
		}
	}
}

// The file picks the coat and size; a -size flag wins; any fault in it gives every default.
func TestChoose(t *testing.T) {
	pet := func(p config.Pet) config.File { return config.File{Pets: []config.Pet{p}} }
	def := choice{skin.Orange, 3, ']', true}
	hot := func(k string) config.File { return config.File{Hotkey: k} }
	for _, tc := range []struct {
		name string
		file config.File
		flag int
		want choice
		err  string
	}{
		{"no file", config.File{}, 0, def, ""},
		{"an empty table", pet(config.Pet{}), 0, def, ""},
		{"black and 4", pet(config.Pet{Kind: "cat", Color: "black", Size: 4}), 0, choice{skin.Black, 4, ']', true}, ""},
		{"gray", pet(config.Pet{Color: "gray"}), 0, choice{skin.Grey, 3, ']', true}, ""},
		{"-size 3 over size = 4", pet(config.Pet{Color: "white", Size: 4}), 3, choice{skin.White, 3, ']', true}, ""},
		{"calico", pet(config.Pet{Color: "calico"}), 0, choice{skin.Calico, 3, ']', true}, ""},
		{"-size 4 and no file", config.File{}, 4, choice{skin.Orange, 4, ']', true}, ""},
		{"no hotkey", hot("none"), 0, choice{skin.Orange, 3, 0, true}, ""},
		{"ctrl-a", hot("ctrl-a"), 0, choice{skin.Orange, 3, 'a', true}, ""},
		{"Ctrl-Z", hot("Ctrl-Z"), 0, choice{skin.Orange, 3, 'z', true}, ""},
		{"ctrl-]", hot("ctrl-]"), 0, def, ""},
		{"ctrl-m is Enter", hot("ctrl-m"), 0, def, `hotkey "ctrl-m" is not`},
		{"ctrl-i is Tab", hot("ctrl-i"), 0, def, "hotkey"},
		{"alt-x", hot("alt-x"), 0, def, "hotkey"},
		{"ctrl-1", hot("ctrl-1"), 0, def, "hotkey"},
		{"ctrl-ab", hot("ctrl-ab"), 0, def, "hotkey"},
		{"a bad hotkey and a good pet", config.File{Hotkey: "f1", Pets: []config.Pet{{Color: "black"}}}, 0, def, "hotkey"},
		{"a bad colour beside a good size", pet(config.Pet{Color: "blue", Size: 4}), 0, def, `color "blue" is not`},
		{"a bad colour, and -size 4", pet(config.Pet{Color: "blue"}), 4, choice{skin.Orange, 4, ']', true}, "color"},
		{"a dog", pet(config.Pet{Kind: "dog", Color: "black"}), 0, def, `kind "dog" is not cat`},
		{"size 5", pet(config.Pet{Color: "black", Size: 5}), 0, def, "size 5 is not 3 or 4"},
		{"two pets", config.File{Pets: []config.Pet{{Color: "black"}, {Color: "grey"}}}, 0, def, "one [[pet]] for now"},
		{"react off", config.File{NoReact: true}, 0, choice{skin.Orange, 3, ']', false}, ""},
		{"react off, and a bad colour", config.File{NoReact: true, Pets: []config.Pet{{Color: "blue"}}}, 0, def, "color"},
	} {
		got, err := choose(tc.file, tc.flag)
		switch {
		case got != tc.want:
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		case tc.err == "" && err != nil, tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("%s: error %v, want %q", tc.name, err, tc.err)
		}
		if catSkin(got.coat, got.rows) == nil {
			t.Errorf("%s: %+v is no cat", tc.name, got)
		}
	}
}

// The file is under an absolute $XDG_CONFIG_HOME, else under ~/.config.
func TestConfigPath(t *testing.T) {
	for _, tc := range []struct{ xdg, home, want string }{
		{"/x", "/h", "/x/littlepaws/config.toml"},
		{"rel", "/h", "/h/.config/littlepaws/config.toml"},
		{"", "/h", "/h/.config/littlepaws/config.toml"},
		{"", "", ""},
	} {
		t.Setenv("XDG_CONFIG_HOME", tc.xdg)
		t.Setenv("HOME", tc.home)
		if got := configPath(); got != tc.want {
			t.Errorf("XDG_CONFIG_HOME %q, HOME %q: %q, want %q", tc.xdg, tc.home, got, tc.want)
		}
	}
}

// The zsh hook sends the two command marks, C and D with the status, and no other OSC 133: the
// prompt marks A and B would change what Ghostty's Cmd+K does.
func TestZshHook(t *testing.T) {
	if n := strings.Count(zshHook, "133;"); n != 2 || !strings.Contains(zshHook, `133;C\a`) || !strings.Contains(zshHook, `133;D;'$?`) {
		t.Errorf("the hook holds 133; %d times, want twice, as C and as D with the status:\n%s", n, zshHook)
	}
}

// Sourced by zsh with LITTLEPAWS_PID set, the hook's functions print C, then D with the status of
// the command before; without it, the hook defines nothing.
func TestZshHookRuns(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("no zsh")
	}
	env := slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, envPID+"=") })
	cmd := exec.Command(zsh, "-f", "-c", zshHook+"_littlepaws_preexec; (exit 3); _littlepaws_precmd")
	cmd.Env = append(env, envPID+"=1")
	if out, err := cmd.Output(); err != nil || string(out) != "\x1b]133;C\a\x1b]133;D;3\a" {
		t.Errorf("inside littlepaws: %q, %v; want C, then D;3", out, err)
	}
	cmd = exec.Command(zsh, "-f", "-c", zshHook+"whence -w _littlepaws_preexec _littlepaws_precmd")
	cmd.Env = env
	if out, _ := cmd.Output(); string(out) != "_littlepaws_preexec: none\n_littlepaws_precmd: none\n" {
		t.Errorf("outside littlepaws, the hook defined %q", out)
	}
}

// Through the real overlay: a failed command makes a resting cat flinch, and a word makes it
// pounce, unless react = false, or it came while the pets were hidden.
func TestReactOff(t *testing.T) {
	for _, tc := range []struct {
		name    string
		out     string
		noReact bool
		hidden  bool
		want    bool // it reacts
	}{
		{"react on", "\x1b]133;C\x07\x1b]133;D;1\x07", false, false, true},
		{"react = false", "\x1b]133;C\x07\x1b]133;D;1\x07", true, false, false},
		{"hidden", "\x1b]133;C\x07\x1b]133;D;1\x07", false, true, false},
		{"a word", "\x1b[6;10Hpanic\x1b[H", false, false, true},
		{"a word, react = false", "\x1b[6;10Hpanic\x1b[H", true, false, false},
		{"a word, hidden", "\x1b[6;10Hpanic\x1b[H", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TERM_PROGRAM", "")
			shadow := screen.New(40, 12)
			defer shadow.Close()
			ov := overlay.New(io.Discard, shadow)
			defer ov.Close()
			w, err := newPets(ov, shadow, skin.Cat, noKeys, 1)
			if err != nil {
				t.Fatal(err)
			}
			w.noReact = tc.noReact
			thinkUntil(t, w, "resting", func(c critter) bool { return c.mind.Rest() > 0 })
			ov.Write([]byte(tc.out))
			if tc.hidden {
				w.hide()
			}
			before := w.all[0].mind.Pose
			w.step(pet.Tick)
			if got := w.all[0].mind.Pose != before; got != tc.want {
				t.Errorf("it showed %v, then %v; reacted %t, want %t", before, w.all[0].mind.Pose, got, tc.want)
			}
		})
	}
}
