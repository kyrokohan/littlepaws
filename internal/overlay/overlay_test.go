package overlay

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/kyrokohan/littlepaws/internal/input"
	"github.com/kyrokohan/littlepaws/internal/screen"
)

// rig runs an overlay, stepped by hand on a fake clock, against two emulators standing in for
// the user's terminal: got gets everything the overlay writes, ref only the child's parts of it.
// Before each child part, got must look like ref: every pet put back.
type rig struct {
	t        *testing.T
	now      time.Time
	ref, got *cvt.Emulator
	ov       *Overlay
	child    *tracker // the child's parts as sent, to check where ours land
	sent     []byte   // the child's bytes given to the pump
	written  []byte   // the child's bytes as they reached the terminal
	writes   int
	frames   int    // writes holding bytes of ours
	last     []byte // the last write
	lax      bool   // skip the comparison, after a resize leaves a pet behind

	// With listen, cursor position requests are answered through a real key filter.
	keys      *input.Filter
	kw        io.Writer    // where the terminal's answers are typed
	keyOut    bytes.Buffer // what reached the child
	asks      []rigAsk     // requests that reached the terminal, not yet answered, in order
	childKeys []byte       // the answers the child's own requests should get
	ourAsks   int          // our requests so far
}

// rigAsk is a request that reached the terminal and where the terminal's cursor was then.
type rigAsk struct {
	ours bool
	x, y int
}

func newRig(t *testing.T, cols, rows int) *rig {
	r := &rig{t: t, now: time.Unix(1_000_000, 0), ref: likeShadow(cvt.NewEmulator(cols, rows)), got: likeShadow(cvt.NewEmulator(cols, rows)), child: newTracker()}
	go io.Copy(io.Discard, r.ref)
	go io.Copy(io.Discard, r.got)
	shadow := screen.New(cols, rows)
	t.Cleanup(func() { r.ref.Close(); r.got.Close(); shadow.Close() })
	r.ov = newOverlay(rigTerm{r}, shadow, func() time.Time { return r.now })
	return r
}

// likeShadow teaches e what the shadow adds to cvt (internal/screen: CSI u, and no wrap left
// waiting on leaving the alternate screen), so that e and the shadow agree.
func likeShadow(e *cvt.Emulator) *cvt.Emulator {
	e.RegisterCsiHandler('u', func(p ansi.Params) bool {
		if len(p) != 0 {
			return false
		}
		e.Write([]byte("\x1b8"))
		return true
	})
	e.RegisterCsiHandler(ansi.Command('?', 0, 'l'), func(p ansi.Params) bool {
		if e.IsAltScreen() {
			p.ForEach(0, func(_, mode int, _ bool) {
				if mode == 1049 || mode == 1047 {
					e.Write([]byte("\r"))
				}
			})
		}
		return false
	})
	return e
}

// listen has frames ask where the cursor is, answered by r.answer through a key filter.
func (r *rig) listen() {
	r.keys = input.New(r.ov.CursorAt, nil, 0)
	r.ov.Ask(r.keys.Asked)
	r.kw = r.keys.To(&r.keyOut)
}

// answer has the terminal answer every request so far, in order.
func (r *rig) answer() {
	for len(r.asks) > 0 {
		a := r.asks[0]
		r.answerAs(a.x, a.y)
	}
}

// answerAs has the terminal answer the oldest request with x, y, as if its cursor were there.
func (r *rig) answerAs(x, y int) {
	a := r.asks[0]
	r.asks = r.asks[1:]
	b := fmt.Appendf(nil, "\x1b[%d;%dR", y+1, x+1)
	if !a.ours {
		r.childKeys = append(r.childKeys, b...)
	}
	r.kw.Write(b)
}

// drift does to the terminal what Cmd+K does in Ghostty away from a prompt, behind the
// shadow's back. Until the overlay follows, got shows what a pet put back meanwhile.
func (r *rig) drift() {
	clearToCursor(r.ref)
	clearToCursor(r.got)
	r.lax = true
}

// clearToCursor does to e what Ghostty 1.4.0 does on Cmd+K away from a prompt (Termio.zig
// clearScreen, PageList.zig eraseRows): the rows above the cursor go, the rest move up, blank
// rows come in below, and the cursor keeps its column. It moves cells, not the sequences the
// shadow uses.
func clearToCursor(e *cvt.Emulator) {
	n := e.CursorPosition().Y
	if n == 0 {
		return
	}
	cols, rows := e.Width(), e.Height()
	for y := range rows {
		// Blanked first: setting a wide character writes its right half itself.
		for x := range cols {
			e.SetCell(x, y, nil)
		}
		if y+n >= rows {
			continue
		}
		for x := range cols {
			if c := e.CellAt(x, y+n); c != nil && c.Width > 0 {
				moved := *c
				e.SetCell(x, y, &moved)
			}
		}
	}
	fmt.Fprintf(e, "\x1b[%dA", n)
}

// refWrite sends the child's seg to ref, noting where ref's cursor is at each of the child's
// requests, which the terminal answers with that.
func (r *rig) refWrite(seg []byte) {
	start := r.child.pos
	r.child.feed(seg)
	from := 0
	for _, a := range r.child.asks {
		i := int(a - start)
		r.ref.Write(seg[from:i])
		from = i
		if r.keys != nil {
			p := r.ref.CursorPosition()
			r.asks = append(r.asks, rigAsk{x: p.X, y: p.Y})
		}
	}
	r.child.asks = r.child.asks[:0]
	r.ref.Write(seg[from:])
}

// rigTerm is the terminal the overlay writes to.
type rigTerm struct{ r *rig }

func (w rigTerm) Write(p []byte) (int, error) {
	r := w.r
	r.writes++
	from, ours := 0, false
	for _, pt := range r.ov.parts {
		seg := p[from:pt.end]
		from = pt.end
		if pt.child {
			if !r.lax {
				r.sameScreens()
			}
			r.refWrite(seg)
			r.written = append(r.written, seg...)
			if r.child.alt != r.ref.IsAltScreen() {
				r.t.Fatalf("the tracker has the alternate screen %t, the terminal %t", r.child.alt, r.ref.IsAltScreen())
			}
		} else if len(seg) > 0 {
			if !r.child.ground() {
				r.t.Errorf("bytes of ours inside a sequence: %q", seg)
			}
			ours = true
		}
		r.got.Write(seg)
		if !pt.child && r.keys != nil {
			for range bytes.Count(seg, []byte("\x1b[6n")) {
				p := r.got.CursorPosition()
				r.asks = append(r.asks, rigAsk{ours: true, x: p.X, y: p.Y})
				r.ourAsks++
			}
		}
	}
	if from != len(p) {
		r.t.Fatalf("parts cover %d of %d bytes", from, len(p))
	}
	if ours {
		r.frames++
	}
	r.last = append(r.last[:0], p...)
	return len(p), nil
}

// out is the child writing b.
func (r *rig) out(b []byte) {
	r.sent = append(r.sent, b...)
	r.ov.Write(b)
}

func (r *rig) outs(s string) { r.out([]byte(s)) }

// step lets the writer send what is due.
func (r *rig) step() { r.ov.step() }

// wait lets one frame interval pass.
func (r *rig) wait() { r.now = r.now.Add(interval) }

// close closes the overlay as Close does, without a writer goroutine, then checks that the
// terminal got every byte of the child's, in order, and no pet.
func (r *rig) close() {
	r.t.Helper()
	r.ov.mu.Lock()
	r.ov.closed = true
	r.ov.mu.Unlock()
	if _, _, last := r.ov.step(); !last {
		r.t.Fatal("the frame after Close was not the last")
	}
	if !bytes.Equal(r.written, r.sent) {
		r.t.Fatalf("the child's bytes changed on the way:\nsent    %q\nwritten %q", r.sent, r.written)
	}
	r.sameScreens()
	if r.keys != nil {
		r.answer()
		if !bytes.Equal(r.keyOut.Bytes(), r.childKeys) {
			r.t.Fatalf("the child's answers changed on the way:\nwant %q\ngot  %q", r.childKeys, r.keyOut.Bytes())
		}
	}
}

// appendCells writes each cell from a reset, its background left to the terminal with NoBG.
func TestAppendCells(t *testing.T) {
	got := string(appendCells(nil, []Cell{
		{X: 2, Y: 0, Glyph: ' ', FG: 16, BG: 215},
		{X: 0, Y: 4, Glyph: '▄', FG: 255, BG: 215, NoBG: true},
	}))
	if want := "\x1b[1;3H\x1b[0;38;5;16;48;5;215m \x1b[5;1H\x1b[0;38;5;255m▄"; got != want {
		t.Errorf("appendCells = %q, want %q", got, want)
	}
}

// Output and resizes nudge the pets' loop, and a nudge never waits for it.
func TestNudge(t *testing.T) {
	r := newRig(t, 20, 6)
	c := make(chan struct{}, 1)
	r.ov.Nudge(c)
	nudged := func() bool {
		select {
		case <-c:
			return true
		default:
			return false
		}
	}
	r.outs("hi")
	if !nudged() {
		t.Error("output did not nudge")
	}
	r.ov.Resize(20, 6)
	if nudged() {
		t.Error("a resize to the same size nudged")
	}
	r.ov.Resize(30, 6)
	if !nudged() {
		t.Error("a resize did not nudge")
	}
	done := make(chan struct{})
	go func() {
		r.outs("a")
		r.outs("b") // the channel is full now
		r.ov.Resize(20, 6)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a nudge waited on a full channel")
	}
}

// block is a two-cell magenta block at column x of row y.
func block(x, y int) []Cell {
	return []Cell{{X: x, Y: y, Glyph: ' ', BG: 201}, {X: x + 1, Y: y, Glyph: ' ', BG: 201}}
}

// shows reports whether got has the pet colour at column x of row y.
func (r *rig) shows(x, y int) bool {
	c := r.got.CellAt(x, y)
	return c != nil && c.Style.Bg == ansi.IndexedColor(201)
}

// blank is screen's Blank, for a cell of an emulator here.
func blank(c *uv.Cell) bool {
	st := c.Style
	return c.Content == " " && st.Bg == nil && st.Underline == uv.UnderlineNone &&
		st.Attrs&(uv.AttrReverse|uv.AttrStrikethrough) == 0
}

// sameScreens fails the test unless got looks like ref.
func (r *rig) sameScreens() {
	r.t.Helper()
	if r.ref.IsAltScreen() != r.got.IsAltScreen() {
		r.t.Fatalf("alternate screen: ref %t, got %t", r.ref.IsAltScreen(), r.got.IsAltScreen())
	}
	if rc, gc := r.ref.CursorPosition(), r.got.CursorPosition(); rc != gc {
		r.t.Fatalf("cursor: ref %v, got %v", rc, gc)
	}
	for y := range r.ref.Height() {
		for x := range r.ref.Width() {
			rc, gc := r.ref.CellAt(x, y), r.got.CellAt(x, y)
			if blank(rc) != blank(gc) || rc.Link != gc.Link ||
				(!blank(rc) && (rc.Content != gc.Content || rc.Width != gc.Width || !rc.Style.Equal(&gc.Style))) {
				r.t.Fatalf("cell %d,%d: ref %+v, got %+v\nref:\n%s\ngot:\n%s", x, y, *rc, *gc, r.ref.String(), r.got.String())
			}
		}
	}
}

const clear = "\x1b[H\x1b[2J"

// shown draws a block at column x of row y on a cleared screen and lets a second pass by, so the
// next output is the first after a pause.
func shown(t *testing.T, x, y int) *rig {
	r := newRig(t, 20, 6)
	r.outs(clear + "$ ")
	r.step()
	r.ov.Show(block(x, y))
	r.step()
	if r.frames != 1 || !r.shows(x, y) {
		t.Fatalf("the block did not show: %d frames", r.frames)
	}
	r.now = r.now.Add(time.Second)
	return r
}

func TestStartScrollsOldScreen(t *testing.T) {
	var got bytes.Buffer
	shadow := screen.New(20, 3)
	defer shadow.Close()
	o := New(&got, shadow)
	o.Close()
	if want := "\x1b[3;1H\n\n\n\x1b[H" + leave; got.String() != want {
		t.Fatalf("start wrote %q, want %q", got.String(), want)
	}
}

func TestPutBackBeforeOutput(t *testing.T) {
	r := shown(t, 10, 2)
	r.outs("ls\r\nfile\r\n$ ")
	r.step()
	if r.frames != 2 || !r.shows(10, 2) {
		t.Fatalf("after output: %d frames, block shown %t", r.frames, r.shows(10, 2))
	}
	r.close()
}

// Pets scroll away with nothing: output that scrolls the screen puts them back first.
func TestNothingScrollsAway(t *testing.T) {
	r := shown(t, 10, 0)
	r.outs("\r\n\r\n\r\n\r\n\r\n\r\n")
	r.step()
	r.close()
}

func TestPacing(t *testing.T) {
	r := shown(t, 10, 3)
	r.outs("a")
	r.step()
	if r.frames != 2 {
		t.Fatal("the first output after a pause waited")
	}
	for range 50 {
		r.now = r.now.Add(interval / 100)
		r.outs("b")
		r.step()
	}
	if r.frames != 2 {
		t.Fatalf("%d frames inside one interval", r.frames-1)
	}
	if n := r.ov.shadow.Pending(); n != 50 {
		t.Fatalf("the shadow was read between frames: %d bytes wait for it, want 50", n)
	}
	r.wait()
	r.step()
	if r.frames != 3 || !bytes.Contains(r.last, []byte(strings.Repeat("b", 50))) {
		t.Fatalf("the waiting output did not go as one frame: %d frames", r.frames)
	}
	if n := r.ov.shadow.Pending(); n != 0 {
		t.Fatalf("%d bytes wait for the shadow after a frame", n)
	}
	writes := r.writes
	r.wait()
	r.step()
	r.ov.Show(block(10, 3))
	r.step()
	if r.writes != writes {
		t.Fatal("wrote with nothing to change")
	}
	r.close()
}

func TestQuietCatchUp(t *testing.T) {
	r := newRig(t, 20, 6)
	r.outs("abc")
	if _, next, _ := r.ov.step(); next != interval {
		t.Fatalf("the writer sleeps %v with output waiting for the shadow, want %v", next, interval)
	}
	if n := r.ov.shadow.Pending(); n != 3 {
		t.Fatalf("%d bytes wait for the shadow, want 3", n)
	}
	r.now = r.now.Add(interval / 2)
	r.outs("d")
	if _, next, _ := r.ov.step(); next != interval {
		t.Fatalf("new output did not restart the wait: %v", next)
	}
	r.wait()
	r.step()
	if n := r.ov.shadow.Pending(); n != 0 {
		t.Fatalf("%d bytes still wait for the shadow after a quiet interval", n)
	}
	if _, next, _ := r.ov.step(); next != 0 {
		t.Fatalf("the writer wakes in %v with nothing to do", next)
	}
	r.close()
}

func TestNoPetsNoExtraBytes(t *testing.T) {
	r := newRig(t, 20, 6)
	r.outs(clear + "$ ls")
	r.step()
	r.outs("\x1b[31")
	r.step()
	if r.frames != 0 || !bytes.Equal(r.written, r.sent) {
		t.Fatalf("with no pets: %d frames, held %q", r.frames, r.sent[len(r.written):])
	}
	r.close()
}

func TestTailWaits(t *testing.T) {
	r := shown(t, 10, 3)
	r.outs("ab\x1b[3")
	r.step()
	if !bytes.HasSuffix(r.written, []byte("ab")) || !r.shows(10, 3) {
		t.Fatalf("an unfinished sequence did not wait: written %q", r.written)
	}
	r.outs("1mc")
	r.wait()
	r.step()
	if !bytes.Equal(r.written, r.sent) || !r.shows(10, 3) {
		t.Fatalf("the finished sequence did not go: written %q", r.written)
	}

	// A tail that waits a whole interval goes on with the pets put back.
	r.now = r.now.Add(time.Second)
	r.outs("d\x1b]0;title")
	r.step()
	r.wait()
	r.step()
	if !bytes.Equal(r.written, r.sent) || r.shows(10, 3) {
		t.Fatalf("a stale tail: written %q, block shown %t", r.written, r.shows(10, 3))
	}
	r.outs("\x07")
	r.step()
	if !r.shows(10, 3) {
		t.Fatal("the block did not return once the sequence ended")
	}
	r.close()
}

func TestChildSync(t *testing.T) {
	r := shown(t, 10, 3)
	r.outs("\x1b[?2026hfoo")
	r.step()
	if bytes.HasSuffix(r.last, []byte("\x1b[?2026l")) {
		t.Fatal("ended the child's synchronized update")
	}
	r.now = r.now.Add(time.Second)
	r.outs("bar\x1b[?2026lbaz")
	r.step()
	if !bytes.Contains(r.last, []byte("\x1b[?2026l\x1b[?2026hbaz")) || !bytes.HasSuffix(r.last, []byte("\x1b[?2026l")) {
		t.Fatalf("ours was not opened again after the child's ended: %q", r.last)
	}
	r.close()
}

func TestUnsafeStates(t *testing.T) {
	for _, tc := range []struct{ name, out, end string }{
		{"saved cursor", "\x1b7", "\x1b8"},
		{"saved cursor, SCO", "\x1b[s", "\x1b[u"},
		{"saved cursor, ?1048", "\x1b[?1048h", "\x1b[?1048l"},
		{"origin mode", "\x1b[?6h", "\x1b[?6l"},
		{"insert mode", "\x1b[4h", "\x1b[4l" + clear},
		{"line drawing", "\x1b(0", "\x1b(B"},
		{"shift out", "\x0e", "\x0f" + clear},
		{"open link", "\x1b]8;;http://x\x07", "\x1b]8;;\x07"},
		{"cursor in the last column", "\x1b[1;20H", "\x1b[1;1H"},
		{"wrap waiting after a wide character", "\x1b[1;19H猫", "\r\n"},
		{"next line", "\x1bE", clear},
		{"soft reset", "\x1b[!p", clear},
		{"old screen switch", "\x1b[?47h", "\x1b[?47l" + clear},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, 20, 6)
			r.outs(clear + "$ " + tc.out)
			r.step()
			r.ov.Show(block(10, 2))
			r.step()
			if r.frames != 0 {
				t.Fatal("drew")
			}
			r.outs(tc.end)
			r.wait()
			r.step()
			if !r.shows(10, 2) {
				t.Fatal("did not draw once it ended")
			}
			r.close()
		})
	}
}

// Scroll regions and the alternate screen no longer keep pets off.
func TestDrawsInRegionsAndFullScreen(t *testing.T) {
	for _, out := range []string{"\x1b[2;4r", "\x1b[?1049h", "\x1b[?1049h\x1b[2;4r\x1b[3;1Hvim"} {
		r := newRig(t, 20, 6)
		r.outs(clear + "$ " + out)
		r.step()
		r.ov.Show(block(10, 2))
		r.step()
		if !r.shows(10, 2) {
			t.Fatalf("after %q: did not draw", out)
		}
		r.wait()
		r.outs("\x1bM\x1b[S\x1b[L\x1b[M\x1b[@\x1b[Px\r\n\r\n\r\n")
		r.step()
		r.close()
	}
}

func TestCoversTextAndPutsItBack(t *testing.T) {
	r := newRig(t, 20, 6)
	r.outs(clear + "\x1b[1;31;44mab\x1b]8;;http://x\x07cd\x1b]8;;\x07\x1b[m\x1b[4;58;5;9mef\x1b[m")
	r.step()
	var cells []Cell
	for x := range 9 {
		cells = append(cells, Cell{X: x, Y: 0, Glyph: ' ', BG: 201})
	}
	r.ov.Show(cells)
	r.step()
	for x := range 9 {
		// The cursor is at 6.
		if want := x != 6; r.shows(x, 0) != want {
			t.Errorf("column %d shown %t, want %t", x, r.shows(x, 0), want)
		}
	}
	r.wait()
	r.outs("\r\n$ ")
	r.step()
	r.close()
}

func TestUnsureCellsAreLeftAlone(t *testing.T) {
	r := newRig(t, 20, 6)
	r.outs(clear + "a\U0001F44Db\r\n猫x\r\n")
	r.step()
	r.ov.Show(append(block(0, 0), append(block(4, 0), block(1, 1)...)...))
	r.step()
	if !r.shows(0, 0) || r.shows(1, 0) || r.shows(4, 0) || r.shows(5, 0) {
		t.Error("drew on or right of an emoji")
	}
	if !r.shows(1, 1) || !r.shows(2, 1) {
		t.Error("did not draw over a wide character and the text after it")
	}
	r.wait()
	r.outs("$ ")
	r.step()
	r.close()
}

// Covering either half of a wide character puts the whole character back.
func TestWideCharacterPutBackWhole(t *testing.T) {
	for x := range 2 {
		r := newRig(t, 20, 6)
		r.outs(clear + "猫猫\r\n")
		r.step()
		r.ov.Show([]Cell{{X: x, Y: 0, Glyph: ' ', BG: 201}})
		r.step()
		if !r.shows(x, 0) {
			t.Fatalf("half %d: did not draw", x)
		}
		r.wait()
		r.outs("$ ")
		r.step()
		r.close()
		if c := r.got.CellAt(0, 0); c.Content != "猫" {
			t.Fatalf("half %d: the character came back as %q", x, c.Content)
		}
	}
}

func TestAlternateScreenLeavesMainClean(t *testing.T) {
	r := shown(t, 10, 2)
	r.outs("\x1b[?1049h\x1b[H\x1b[2Jfull screen")
	r.step()
	r.wait()
	r.step()
	if !r.shows(10, 2) {
		t.Fatal("did not draw on the alternate screen")
	}
	r.outs("\x1b[?1049l")
	r.step()
	r.close()
}

// A repeat repeats the child's character, not a pet's.
func TestRepeat(t *testing.T) {
	for _, tc := range []struct {
		name       string
		then, last string
		hide       bool
	}{
		{"after a frame", "", "\x1b[3b", false},
		{"after the pets left with no output", "", "\x1b[3b", true},
		{"split from its final byte", "\x1b[3", "b", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, 20, 6)
			r.ov.Show(block(10, 3))
			r.outs(clear + "ab")
			r.step()
			if !r.shows(10, 3) {
				t.Fatal("did not draw")
			}
			if tc.hide {
				r.ov.Show(nil)
				r.wait()
				r.step()
			}
			if tc.then != "" {
				r.wait()
				r.outs(tc.then)
				r.step()
				r.wait()
				r.step()
			}
			r.wait()
			r.outs(tc.last)
			r.step()
			r.close()
			if got := r.got.CellAt(4, 0).Content; got != "b" {
				t.Fatalf("the repeat wrote %q", got)
			}
		})
	}
}

func TestMovesInOneFrame(t *testing.T) {
	r := shown(t, 10, 2)
	r.ov.Show(block(11, 2))
	r.step()
	if r.frames != 2 || r.shows(10, 2) || !r.shows(11, 2) || !r.shows(12, 2) {
		t.Fatalf("after a move: %d frames", r.frames)
	}
	r.close()
}

// resize changes the size of the terminal and of the overlay's. cvt wraps no line again, so what
// a terminal would move, a test writes into ref and got itself.
func (r *rig) resize(cols, rows int) {
	r.ref.Resize(cols, rows)
	r.got.Resize(cols, rows)
	r.ov.Resize(cols, rows)
	r.lax = true // a pet drawn before the resize stays behind, as on a real terminal
}

// After a resize, pets return once the child has sent a cursor position and the window has kept
// its size for the settle, on the cells written since (rule 9).
func TestResizeReturnsAtAPosition(t *testing.T) {
	r := shown(t, 10, 2)
	r.ov.Resize(20, 6)
	r.ov.Show(block(11, 2))
	r.step()
	if r.frames != 2 {
		t.Fatal("a resize to the same size hid the block")
	}
	r.resize(30, 6)
	r.ov.Show(block(12, 2))
	r.outs(clear)
	// Played on now, so the writer's next wake is the resize's alone.
	r.ov.shadow.Sync()
	if _, next, _ := r.ov.step(); r.shows(12, 2) || next != settle {
		t.Fatalf("before the settle: shown %t, the writer sleeps %v, want %v", r.shows(12, 2), next, settle)
	}
	r.now = r.now.Add(settle)
	r.step()
	if !r.shows(12, 2) {
		t.Fatal("did not draw after a clear once the resize settled")
	}
	r.resize(25, 6)
	r.outs("\x1b[Hab")
	r.now = r.now.Add(settle)
	r.ov.Show(append(block(0, 0), block(5, 3)...))
	r.step()
	if !r.shows(0, 0) || !r.shows(1, 0) || r.shows(5, 3) {
		t.Fatalf("over what was written since the position: %t %t; elsewhere: %t", r.shows(0, 0), r.shows(1, 0), r.shows(5, 3))
	}
}

// With the child quiet after a resize and no position, one request goes alone, once the settle
// and the hush have passed and no other state of rule 6 holds.
func TestResizeAsksOnceQuiet(t *testing.T) {
	r := shown(t, 10, 2)
	r.listen()
	select {
	case <-r.ov.wake:
	default:
	}
	r.resize(30, 6)
	if len(r.ov.wake) == 0 {
		t.Fatal("a resize did not wake the writer, which must ask when the child stays quiet")
	}
	r.outs("$ ")
	r.ov.shadow.Sync()
	if _, next, _ := r.ov.step(); r.ourAsks != 0 || next != settle {
		t.Fatalf("before the settle: %d requests, the writer sleeps %v, want %v", r.ourAsks, next, settle)
	}
	r.now = r.now.Add(settle - time.Millisecond)
	r.outs("x")
	r.ov.shadow.Sync()
	r.now = r.now.Add(time.Millisecond)
	if _, next, _ := r.ov.step(); r.ourAsks != 0 || next != hush-time.Millisecond {
		t.Fatalf("1 ms after output: %d requests, the writer sleeps %v", r.ourAsks, next)
	}
	r.now = r.now.Add(hush)
	r.step()
	if r.ourAsks != 1 || string(r.last) != "\x1b[6n" {
		t.Fatalf("%d requests, the last write %q, want the request alone", r.ourAsks, r.last)
	}
	r.step()
	if r.ourAsks != 1 {
		t.Fatal("asked again with one open")
	}

	r = shown(t, 10, 2)
	r.listen()
	r.resize(30, 6)
	r.outs("\x1b7")
	r.now = r.now.Add(time.Second)
	r.step()
	if r.ourAsks != 0 {
		t.Fatal("asked with the child's cursor saved")
	}
	r.outs("\x1b8")
	r.now = r.now.Add(hush)
	r.step()
	if r.ourAsks != 1 {
		t.Fatal("did not ask once the child restored its cursor")
	}

	r = shown(t, 10, 2)
	r.resize(30, 6)
	r.now = r.now.Add(time.Second)
	r.step()
	if r.frames != 1 || r.ov.open || r.ov.failure != nil {
		t.Fatalf("asked with no one to take the answer: %v", r.ov.failure)
	}
}

// The answer to rule 9's request is where the shadow starts again: its cursor moves there and
// every cell is unsure until written or erased. It is dropped after output, or in the last two
// columns.
func TestResizeAnswer(t *testing.T) {
	r := shown(t, 10, 2)
	r.listen()
	r.resize(30, 6)
	// The terminal moved its text and its cursor down, telling no one.
	r.ref.Write([]byte("\x1b[4;1H"))
	r.got.Write([]byte("\x1b[4;1H"))
	r.now = r.now.Add(time.Second)
	r.step()
	r.answer()
	if x, y := r.ov.shadow.Cursor(); x != 0 || y != 3 || r.ov.track.resized[0] {
		t.Fatalf("after the answer: the shadow's cursor %d,%d, want 0,3; resized %t", x, y, r.ov.track.resized[0])
	}
	if r.ov.shadow.At(0, 0) != screen.Unsure || r.ov.shadow.At(5, 5) != screen.Unsure {
		t.Fatal("the shadow kept cells it had before the answer")
	}
	r.outs("\r\x1b[J")
	r.ov.Show(append(block(4, 1), block(4, 4)...))
	r.step()
	if r.shows(4, 1) || !r.shows(4, 4) {
		t.Fatalf("above the erase: %t, below it: %t", r.shows(4, 1), r.shows(4, 4))
	}

	r = shown(t, 10, 2)
	r.listen()
	r.resize(30, 6)
	r.now = r.now.Add(time.Second)
	r.step()
	r.outs("y")
	<-r.ov.wake
	r.answer()
	if !r.ov.track.resized[0] {
		t.Fatal("took an answer that output crossed")
	}
	if len(r.ov.wake) == 0 {
		t.Fatal("the writer was not woken for the request that waited on the answer")
	}
	r.step()
	r.now = r.now.Add(hush)
	r.step()
	if r.ourAsks != 2 {
		t.Fatalf("%d requests after the next quiet, want 2", r.ourAsks)
	}

	r = shown(t, 10, 2)
	r.listen()
	r.resize(30, 6)
	r.ref.Write([]byte("\x1b[1;29H"))
	r.got.Write([]byte("\x1b[1;29H"))
	r.now = r.now.Add(time.Second)
	r.step()
	r.answer()
	r.step()
	r.now = r.now.Add(time.Second)
	r.step()
	if !r.ov.track.resized[0] || r.ourAsks != 1 {
		t.Fatalf("an answer in the last two columns: resized %t, %d requests", r.ov.track.resized[0], r.ourAsks)
	}
	r.outs("z")
	r.now = r.now.Add(hush)
	r.step()
	if r.ourAsks != 2 {
		t.Fatal("did not ask again after output")
	}

	r = shown(t, 10, 2)
	r.listen()
	r.outs("\x1b[?1049h")
	r.step()
	r.answer()     // rule 8's, as the block is drawn on the alternate screen
	r.ov.Show(nil) // so that rule 8 asks nothing more
	before := r.ourAsks
	r.resize(30, 6)
	r.outs(clear)
	r.now = r.now.Add(time.Second)
	r.step()
	if r.ourAsks != before {
		t.Fatal("asked on an alternate screen the child had cleared")
	}
	r.outs("\x1b[?1049l")
	r.now = r.now.Add(hush)
	r.step()
	if r.ourAsks != before+1 {
		t.Fatal("did not ask for the main screen once it showed")
	}
}

func TestCloseErases(t *testing.T) {
	r := shown(t, 10, 2)
	r.close()
	writes := r.writes
	r.ov.Show(block(5, 2))
	r.step()
	if r.writes != writes {
		t.Fatal("drew after Close")
	}
}

// A terminal that stops reading stops the pump once the queue is full, and then everything
// arrives, in order.
func TestPumpWaitsWhenFull(t *testing.T) {
	pr, pw := io.Pipe()
	shadow := screen.New(80, 24)
	defer shadow.Close()
	o := newOverlay(pw, shadow, time.Now)
	go o.run(nil)

	data := []byte(strings.Repeat("0123456789abcdefghijklmnopqrstuvwxyz\r\n", (5*maxQueue/2)/38))
	var pumped atomic.Int64
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for b := data; len(b) > 0; {
			n := min(len(b), 32<<10)
			o.Write(b[:n])
			pumped.Add(int64(n))
			b = b[n:]
		}
	}()
	// Wait until the pump stops moving.
	for prev, still := int64(-1), 0; still < 5; time.Sleep(20 * time.Millisecond) {
		if p := pumped.Load(); p == prev {
			still++
		} else {
			prev, still = p, 0
		}
	}
	// The writer holds at most one queue's worth in its blocked write; the queue holds the rest.
	if p := pumped.Load(); p < maxQueue || p > 2*maxQueue+32<<10 {
		t.Fatalf("pumped %d bytes into a terminal that reads nothing", p)
	}
	var got []byte
	read := make(chan struct{})
	go func() { got, _ = io.ReadAll(pr); close(read) }()
	<-pumpDone
	o.Close()
	pw.Close()
	<-read
	if !bytes.Equal(got, append(data, leave...)) {
		t.Fatalf("got %d bytes, want %d, or out of order", len(got), len(data)+len(leave))
	}
}

// leave is what Close writes last when the child left nothing on.
const leave = "\x1b[m\x1b[?25h"

// lockedBuffer is a terminal the writer goroutine writes to while a test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (w *lockedBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.b = append(w.b, p...)
	return len(p), nil
}

func (w *lockedBuffer) bytes() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return bytes.Clone(w.b)
}

// waitDrawn fails the test unless a block shows in term within five seconds.
func waitDrawn(t *testing.T, term *lockedBuffer) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !bytes.Contains(term.bytes(), []byte(";48;5;201m")); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the block was not drawn")
		}
	}
}

// faulty is an overlay with its writer running, on a clock that panics while fault is set: a
// fault in littlepaws' own code. It shows a block, then lets the writer go idle.
func faulty(t *testing.T) (o *Overlay, term *lockedBuffer, fault *atomic.Bool) {
	term, fault = new(lockedBuffer), new(atomic.Bool)
	shadow := screen.New(20, 6)
	t.Cleanup(func() { shadow.Close() })
	o = newOverlay(term, shadow, func() time.Time {
		if fault.Load() {
			panic("a fault")
		}
		return time.Now()
	})
	go o.run(nil)
	o.Write([]byte(clear + "$ "))
	o.Show(block(4, 1))
	waitDrawn(t, term)
	time.Sleep(100 * time.Millisecond)
	return o, term, fault
}

// failedOpen fails the test unless Close reports the fault and out, all the overlay wrote, shows
// on a terminal what child alone would, with no pet left.
func failedOpen(t *testing.T, o *Overlay, term *lockedBuffer, child string) {
	t.Helper()
	if err := o.Close(); err == nil || !strings.Contains(err.Error(), "a fault") {
		t.Errorf("Close = %v, want the fault", err)
	}
	got, ref := cvt.NewEmulator(20, 6), cvt.NewEmulator(20, 6)
	for _, e := range []*cvt.Emulator{got, ref} {
		defer e.Close()
		go io.Copy(io.Discard, e)
	}
	got.Write(term.bytes())
	ref.Write([]byte(child))
	if got.String() != ref.String() {
		t.Errorf("the terminal shows\n%s\nwant\n%s", got.String(), ref.String())
	}
	for y := range 6 {
		for x := range 20 {
			if got.CellAt(x, y).Style.Bg == ansi.IndexedColor(201) {
				t.Fatalf("a pet is left at %d,%d", x, y)
			}
		}
	}
}

// A fault while the pump takes output stops the drawing, not the shell: that output still goes
// on, after the pets are put back, later output passes straight through, and Close reports it.
func TestPumpFailsOpen(t *testing.T) {
	o, term, fault := faulty(t)
	fault.Store(true)
	for _, s := range []string{"one\r\n", "two\r\n"} {
		if n, err := o.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
	failedOpen(t, o, term, clear+"$ one\r\ntwo\r\n")
}

// A fault in the writer stops the drawing too, and its last frame reads nothing of the shadow,
// which may be what failed.
func TestWriterFailsOpen(t *testing.T) {
	o, term, fault := faulty(t)
	o.mu.Lock()
	o.shadow = nil
	o.mu.Unlock()
	fault.Store(true)
	o.Show(block(6, 2))
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		o.mu.Lock()
		dead := o.dead
		o.mu.Unlock()
		if dead {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the writer's fault was not caught")
		}
	}
	o.Write([]byte("one\r\n"))
	failedOpen(t, o, term, clear+"$ one\r\n")
}

// A fault while the terminal's answer or a new size is taken stops the drawing, and keys still
// reach the shell.
func TestAnswerFailsOpen(t *testing.T) {
	o := newOverlay(io.Discard, nil, time.Now)
	keys := input.New(o.CursorAt, nil, 0)
	o.Ask(keys.Asked)
	o.open, o.expect = true, expectation{gen: o.gen}
	keys.Asked(true)
	var shell bytes.Buffer
	keys.To(&shell).Write([]byte("\x1b[1;1Rls\r"))
	if shell.String() != "ls\r" {
		t.Errorf("the shell got %q, want %q", shell.String(), "ls\r")
	}
	if o.failure == nil {
		t.Error("the answer's fault was not kept")
	}

	o = newOverlay(io.Discard, nil, time.Now)
	o.Resize(30, 6)
	if o.failure == nil {
		t.Error("the resize's fault was not kept")
	}
}

// Close leaves the terminal as a shell expects it, whatever a killed child left on: the pets put
// back first, then the main screen, no synchronized update open, the parser between sequences,
// the style reset and the cursor shown. A second Close writes nothing.
func TestCloseLeavesTheTerminalClean(t *testing.T) {
	for _, c := range []struct{ name, child string }{
		// A block over "vi": put back after the main screen came back, it would write there.
		{"alternate screen", "main\r\n\x1b[?1049h\x1b[H\x1b[2Jvim\x1b[?25l\x1b[1;31m"},
		{"synchronized update", "main\r\n\x1b[?2026h"},
		{"unfinished sequence", "main\r\n\x1b[3"},
		{"old screen switch", "main\r\n\x1b[?47h"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var term lockedBuffer
			shadow := screen.New(20, 6)
			defer shadow.Close()
			o := New(&term, shadow)
			o.Write([]byte(c.child))
			if c.name == "alternate screen" {
				o.Show(block(0, 0))
				waitDrawn(t, &term)
			}
			o.Close()
			out := term.bytes()
			o.Close()
			if again := term.bytes(); len(again) != len(out) {
				t.Errorf("a second Close wrote %q", again[len(out):])
			}

			e := cvt.NewEmulator(20, 6)
			defer e.Close()
			go io.Copy(io.Discard, e)
			e.Write(out)
			// Whatever comes next lands as plain text where the shell left its cursor.
			e.Write([]byte("ok"))
			if e.IsAltScreen() {
				t.Error("left on the alternate screen")
			}
			if e.CursorHidden() {
				t.Error("left the cursor hidden")
			}
			for x, r := range "main" {
				if got := e.CellAt(x, 0).Content; got != string(r) {
					t.Errorf("the main screen's cell %d is %q, want %q:\n%s", x, got, string(r), e.String())
				}
			}
			for x, r := range "ok" {
				if got := e.CellAt(x, 1); got.Content != string(r) || got.Style.Fg != nil || got.Style.Attrs != 0 {
					t.Errorf("cell %d of the next line is %+v, want a plain %q", x, *got, string(r))
				}
			}
			for _, m := range []string{"2026", "47", "1049"} {
				on, off := bytes.LastIndex(out, []byte("\x1b[?"+m+"h")), bytes.LastIndex(out, []byte("\x1b[?"+m+"l"))
				if on > off {
					t.Errorf("left ?%s on", m)
				}
			}
		})
	}
}

// source hands out fuzz bytes, then zeros.
type source []byte

func (s *source) next() int {
	if len(*s) == 0 {
		return 0
	}
	b := (*s)[0]
	*s = (*s)[1:]
	return int(b)
}

// session is what the fuzz knows of the session so far, so that it restores only a cursor saved
// and leaves only the screen it entered, as programs do. A restore with nothing saved since a pet
// drew is a known limit (docs/DESIGN.md).
type session struct {
	tr    *tracker // the overlay's, which has seen everything pumped
	enter string   // the mode the alternate screen was entered with
	// whole asks for the token to be pumped in one write. cvt ends a character cluster at the end
	// of each write, which terminals do not, so the references would split one the shadow joins
	// and lay out the rest of its row otherwise, which a later overwrite can bring into view.
	whole bool
}

// token is a piece of what shells and programs write, picked by s.
func token(s *source, cols, rows int, ses *session) string {
	switch s.next() % 42 {
	case 0:
		return "hello world"[:1+s.next()%11]
	case 1:
		return "\r\n"
	case 2:
		return fmt.Sprintf("\x1b[%dm", []int{0, 1, 7, 31, 42, 4, 9}[s.next()%7])
	case 3:
		return fmt.Sprintf("\x1b[%d;%dH", 1+s.next()%rows, 1+s.next()%cols)
	case 4:
		return clear
	case 5:
		return "\x1b[K"
	case 6:
		return "\x1b7ab\x1b[1;1Hz\x1b8"
	case 7:
		return "\x1b[scd\x1b[u"
	case 8:
		return "\x1b[2;4r"
	case 9:
		return "\x1b[r"
	case 10:
		if ses.tr.alt {
			return "\x1b[?" + ses.enter + "l"
		}
		return "\x1b[?1049hfull screen\x1b[2J\x1b[?1049l"
	case 11:
		return "\x1b]0;title\x07"
	case 12:
		return "é猫"
	case 13:
		return "\x1b[4hi"
	case 14:
		return "\x1b[4l"
	case 15:
		return "\x1b[?2026h"
	case 16:
		return "\x1b[?2026l"
	case 17:
		return "\t\b"
	case 18:
		return strings.Repeat("w", cols+5)
	case 19:
		return []string{"\x1b[?6h", "\x1b[?6l"}[s.next()%2]
	case 20:
		return "\x1bc"
	case 21:
		return "\x1b[J"
	case 22:
		return fmt.Sprintf("\x1b[%d;1H\n\n", rows)
	case 23:
		// A flood long enough for the shadow to skip what scrolls off.
		var b strings.Builder
		for i := range 3 * rows {
			fmt.Fprintf(&b, "\x1b[3%dmline %d\x1b[0m\r\n", i%8, i)
		}
		return b.String()
	case 24:
		return "\x1b[6n"
	case 25:
		return "\x1b[1;4:3;38;5;208;48;2;10;20;30;58;2;1;2;3mstyled\x1b[m"
	case 26:
		return "\x1b[3;9;53;95mx\x1b[m"
	case 27:
		return "\x1b]8;;http://a\x07link\x1b]8;;\x07"
	case 28:
		return "\x1b]8;id=7;http://b\x07open "
	case 29:
		return "\x1b]8;;\x07"
	case 30:
		return "\u6f22\u5b57\u304b\u306a\ud55c\uae00"
	case 31:
		ses.whole = true
		return "\r\n\U0001F44D ok\r\n"
	case 32:
		ses.whole = true
		return "\r\n\U0001F468\u200d\U0001F469\u200d\U0001F467 hi\r\n"
	case 33:
		ses.whole = true
		return "e\u0301"
	case 34:
		return "\x1b(0lqqk\x1b(B"
	case 35:
		return "\x0e"
	case 36:
		return "\x0f"
	case 37:
		return []string{"\x1bM", "\x1b[S", "\x1b[L", "\x1b[M", "\x1b[@", "\x1b[P"}[s.next()%6]
	case 38:
		// On a line of its own: after a blank or unsure cell a repeat copies a pet, a known limit.
		return "\r\nab\x1b[3b"
	case 39:
		if ses.tr.saved[ses.tr.screen()] {
			return []string{"\x1b8", "\x1b[u", "\x1b[?1048l"}[s.next()%3]
		}
		return []string{"\x1b7", "\x1b[s", "\x1b[?1048h"}[s.next()%3]
	case 40:
		if ses.tr.alt {
			return "\x1b[?" + ses.enter + "l"
		}
		ses.enter = []string{"1049", "1047"}[s.next()%2]
		return "\x1b[?" + ses.enter + "h"
	default:
		return "\x1b[2K\r$ "
	}
}

// transparency plays a session picked by data through the overlay: cut at points data picks,
// with pets shown, the clock moved and the writer stepped at moments it picks. The rig checks
// that pets are put back before every byte of the child's, and that our bytes start only between
// sequences; at the end the child's bytes must have arrived unchanged.
func transparency(t *testing.T, data []byte) {
	const cols, rows = 20, 6
	r := newRig(t, cols, rows)
	r.listen()
	s := source(data)
	ses := &session{tr: r.ov.track}
	// The badge: two ASCII cells at the top right, shown from the start and in every Show.
	badge := []Cell{{X: cols - 3, Glyph: 'l', FG: 215, NoBG: true}, {X: cols - 2, Glyph: 'p', FG: 215, NoBG: true}}
	r.ov.Show(badge)
	for len(s) > 0 {
		tok := []byte(token(&s, cols, rows, ses))
		for len(tok) > 0 {
			n := 1 + s.next()%len(tok)
			if ses.whole {
				n, ses.whole = len(tok), false
			}
			r.out(tok[:n])
			tok = tok[n:]
			switch s.next() % 4 {
			case 0:
				cells := slices.Clone(badge)
				for range 1 + s.next()%4 {
					c := Cell{X: s.next() % cols, Y: s.next() % rows, FG: 15, BG: 201}
					g := s.next() % 3
					c.Glyph, c.NoBG = []rune{' ', '▀', '▄'}[g], g == 2
					cells = append(cells, c)
				}
				r.ov.Show(cells)
			case 1:
				r.now = r.now.Add(time.Duration(s.next()%3) * interval / 2)
			case 3:
				r.answer()
			}
			if s.next()%2 == 0 {
				r.step()
			}
		}
	}
	r.close()
}

func TestTransparency(t *testing.T) {
	for seed := range 500 {
		data := make([]byte, 300)
		for i := range data {
			data[i] = byte((seed*7919 + i*104729) ^ (seed*31+i)>>3)
		}
		t.Run(fmt.Sprint(seed), func(t *testing.T) { transparency(t, data) })
	}
}

func FuzzTransparency(f *testing.F) {
	f.Add([]byte{4, 0, 3, 0, 0, 2, 5, 6, 1, 2, 3, 4})
	f.Add([]byte("\x04\x00\x0f\x00\x00\x00\x06\x00\x00\x00\x13\x01\x02"))
	f.Fuzz(transparency)
}

// BenchmarkPump times the output path in 1 KB chunks, as reads arrive, with a block on screen:
// the pump on this goroutine, the writer on its own, the terminal a sink.
func BenchmarkPump(b *testing.B) {
	var seq []byte
	for i := 1; len(seq) < 2<<20; i++ {
		seq = strconv.AppendInt(seq, int64(i), 10)
		seq = append(seq, '\r', '\n')
	}
	// The stand-in box from #4: 10 columns by 3 rows.
	var box []Cell
	for y := range 3 {
		for x := range 10 {
			box = append(box, Cell{X: 100 + x, Y: y, Glyph: ' ', BG: 201})
		}
	}
	for _, c := range []struct {
		name  string
		chunk []byte
		pets  []Cell
	}{
		{"ls", []byte(strings.Repeat("drwxr-xr-x  5 user staff  160 \x1b[1;34mdir\x1b[0m\r\n", 40000)), block(100, 0)},
		{"seq", seq, block(100, 0)},
		{"seq-box", seq, box},
	} {
		b.Run(c.name, func(b *testing.B) {
			shadow := screen.New(120, 40)
			defer shadow.Close()
			o := newOverlay(io.Discard, shadow, time.Now)
			go o.run(nil)
			o.Write([]byte(clear))
			o.Show(c.pets)
			b.SetBytes(int64(len(c.chunk)))
			for b.Loop() {
				for d := c.chunk; len(d) > 0; {
					n := min(len(d), 1<<10)
					o.Write(d[:n])
					d = d[n:]
				}
			}
			o.Close()
		})
	}
}

// Ended reports the last marked command that ended since it was last called, with its status
// and how long it ran by the overlay's clock; an end with no start is nothing.
func TestEnded(t *testing.T) {
	shadow := screen.New(20, 5)
	defer shadow.Close()
	now := time.Unix(1000, 0)
	o := newOverlay(io.Discard, shadow, func() time.Time { return now })
	ended := func(want string) {
		t.Helper()
		status, took, ok := o.Ended()
		if got := fmt.Sprint(status, took, ok); got != want {
			t.Errorf("Ended: %s, want %s", got, want)
		}
	}
	o.Write([]byte("$ \x1b]133;D;0\x07"))
	ended("0 0s false")
	o.Write([]byte("sleep 6\r\n\x1b]133;C\x07"))
	now = now.Add(6 * time.Second)
	o.Write([]byte("\x1b]133;D;2\x07$ "))
	ended("2 6s true")
	ended("0 0s false")
	// Two between calls: the last.
	o.Write([]byte("\x1b]133;C\x07x\x1b]133;D;1\x07"))
	now = now.Add(time.Second)
	o.Write([]byte("\x1b]133;C\x07"))
	now = now.Add(2 * time.Second)
	o.Write([]byte("\x1b]133;D;0\x07\x1b]133;D;5\x07"))
	ended("0 2s true")
}
