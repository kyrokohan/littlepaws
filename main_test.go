package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/cvt"
	"glonk.dev/bitmap"
	"glonk.dev/engine"
	"golang.org/x/sys/unix"

	"github.com/kyrokohan/littlepaws/internal/control"
	"github.com/kyrokohan/littlepaws/internal/overlay"
	"github.com/kyrokohan/littlepaws/internal/pet"
	"github.com/kyrokohan/littlepaws/internal/screen"
	"github.com/kyrokohan/littlepaws/internal/skin"
)

// look gives pets what -debug-grid shows, cell for cell, with the cursor, and reuses its memory.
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
		tr, kinds = look(s, tr, kinds)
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
	if n := testing.AllocsPerRun(10, func() { tr, kinds = look(s, tr, kinds) }); n != 0 {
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

// -size n gives a cat n rows tall.
func TestSizes(t *testing.T) {
	for n, s := range sizes {
		if s.H != 2*n {
			t.Errorf("-size %d gives a cat %d half rows tall", n, s.H)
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
	for n, s := range sizes {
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
									t.Errorf("-size %d, %v %d, left %t, %d pixel down: cell %d,%d drawn %t, has a pixel %t", n, p, i, left, top, x, y, !has, has)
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
	for deadline := time.Now().Add(5 * time.Second); !bytes.Contains(term.bytes(), []byte(";38;5;215")); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the cat was never drawn")
		}
	}

	ov.Write([]byte("\x1b[H\x1b[2J"))
	child += "\x1b[H\x1b[2J"
	poses := thinkUntil(t, w, "on the floor", func(c critter) bool {
		return c.body.Y == 2*rows && c.mind.Pose == skin.Idle
	})
	if want := []skin.Pose{skin.Fall, skin.Land, skin.Idle}; !slices.Equal(poses, want) {
		t.Errorf("after the clear it showed %v, want %v", poses, want)
	}
	term.settled(t)
	out := term.bytes()
	if _, after, _ := bytes.Cut(out, []byte("\x1b[2J")); !bytes.Contains(after, []byte(";38;5;215")) {
		t.Fatal("the cat was not drawn after the clear")
	}

	if err := ov.Close(); err != nil {
		t.Fatal(err)
	}
	ref, got := cvt.NewEmulator(cols, rows), cvt.NewEmulator(cols, rows)
	defer ref.Close()
	defer got.Close()
	go io.Copy(io.Discard, ref)
	go io.Copy(io.Discard, got)
	ref.Write([]byte(child))
	got.Write(term.bytes())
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
		}, func() {}, nudge, nil)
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

// ToggleHide hides the pets and stops stepping them, moving or resting, output or not, until the
// next one, which steps them at once.
func TestToggleHides(t *testing.T) {
	var rest atomic.Int64
	steps, nudge := make(chan time.Duration, 100), make(chan struct{}, 1)
	cmds, hid := make(chan control.Command), make(chan struct{}, 10)
	go loop(func(dt time.Duration) time.Duration {
		select {
		case steps <- dt:
		default:
		}
		return time.Duration(rest.Load())
	}, func() { hid <- struct{}{} }, nudge, cmds)
	hide := func(what string) {
		t.Helper()
		<-steps
		cmds <- control.ToggleHide
		select {
		case <-hid:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: not hidden", what)
		}
		for len(steps) > 0 {
			<-steps
		}
		select {
		case <-steps:
			t.Fatalf("%s: stepped while hidden", what)
		case <-time.After(150 * time.Millisecond):
		}
	}
	show := func(what string) {
		t.Helper()
		cmds <- control.ToggleHide
		select {
		case <-steps:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: not stepped once shown again", what)
		}
	}

	hide("moving")
	show("moving")

	rest.Store(int64(10 * time.Second))
	hide("resting")
	nudge <- struct{}{}
	select {
	case <-steps:
		t.Fatal("resting: output stepped it while hidden")
	case <-time.After(150 * time.Millisecond):
	}
	if len(nudge) != 1 {
		t.Fatal("resting: the hidden loop took a nudge")
	}
	<-nudge
	show("resting")
}
