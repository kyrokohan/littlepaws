package overlay

import (
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
)

// tracker follows the child's output for the states in which drawing between its writes is
// unsafe: inside a sequence, and modes that a cursor save and restore does not undo.
type tracker struct {
	p           *ansi.Parser
	savedCursor bool // the child saved the cursor and has not restored it
	top, bottom int  // the child's scroll region, 1-based; 0 for the screen's edge
	origin      bool // origin mode: positions count from the scroll region
	insert      bool // insert mode: a character drawn pushes text right
	sync        bool // the child's own synchronized update is open
	cleared     bool // the whole screen was erased or reset; the reader resets it

	pos        int64   // bytes followed so far
	cur        int64   // the position just after the byte being parsed, for the handlers
	lastGround int64   // the last position at which the output was between sequences
	syncEnds   []int64 // positions just after each sequence that may end a synchronized update
}

func newTracker() *tracker {
	t := &tracker{p: ansi.NewParser()}
	// String payloads, such as window titles, are never read.
	t.p.SetDataSize(1)
	t.p.SetHandler(ansi.Handler{HandleEsc: t.esc, HandleCsi: t.csi})
	return t
}

// feed follows b, the next bytes of the child's output.
func (t *tracker) feed(b []byte) {
	for i, c := range b {
		ground := t.p.State() == parser.GroundState
		// ASCII on the ground other than ESC changes nothing tracked here, and is most of the
		// output: control characters there never leave the ground.
		if ground && c < 0x7f && c != 0x1b {
			continue
		}
		if ground {
			t.lastGround = t.pos + int64(i)
		}
		t.cur = t.pos + int64(i) + 1
		t.p.Advance(c)
	}
	t.pos += int64(len(b))
	if t.ground() {
		t.lastGround = t.pos
	}
}

// dropSyncEnds forgets the ends at or before pos.
func (t *tracker) dropSyncEnds(pos int64) {
	i := 0
	for i < len(t.syncEnds) && t.syncEnds[i] <= pos {
		i++
	}
	t.syncEnds = t.syncEnds[i:]
}

// ground reports the output being between sequences and characters, where bytes may be added.
func (t *tracker) ground() bool {
	return t.p.State() == parser.GroundState
}

func (t *tracker) esc(cmd ansi.Cmd) {
	if cmd.Intermediate() != 0 {
		return
	}
	switch cmd.Final() {
	case '7': // DECSC
		t.savedCursor = true
	case '8': // DECRC
		t.savedCursor = false
	case 'c': // RIS
		t.reset()
		t.sync = false
		t.cleared = true
		t.syncEnds = append(t.syncEnds, t.cur)
	}
}

func (t *tracker) csi(cmd ansi.Cmd, params ansi.Params) {
	prefix, inter, final := cmd.Prefix(), cmd.Intermediate(), cmd.Final()
	switch {
	case inter == '!' && final == 'p': // DECSTR; it may end a synchronized update too
		t.reset()
		t.syncEnds = append(t.syncEnds, t.cur)
	case inter != 0:
	case prefix == 0 && final == 's' && len(params) == 0: // SCOSC; with parameters it sets margins
		t.savedCursor = true
	case prefix == 0 && final == 'u' && len(params) == 0: // SCORC; with a prefix it is the kitty keyboard protocol
		t.savedCursor = false
	case prefix == 0 && final == 'r': // DECSTBM
		t.top, _, _ = params.Param(0, 0)
		t.bottom, _, _ = params.Param(1, 0)
	case prefix == 0 && final == 'J':
		if n, _, _ := params.Param(0, 0); n == 2 {
			t.cleared = true
		}
	case final == 'h' || final == 'l':
		on := final == 'h'
		params.ForEach(0, func(_, mode int, _ bool) {
			switch {
			case prefix == '?' && mode == 6:
				t.origin = on
			case prefix == '?' && mode == 2026:
				t.sync = on
				if !on {
					t.syncEnds = append(t.syncEnds, t.cur)
				}
			case prefix == 0 && mode == 4:
				t.insert = on
			}
		})
	}
}

// reset is what a soft reset clears.
func (t *tracker) reset() {
	t.savedCursor, t.origin, t.insert = false, false, false
	t.top, t.bottom = 0, 0
}

// regionSet reports a scroll region narrower than a screen of the given rows.
func (t *tracker) regionSet(rows int) bool {
	return t.top > 1 || (t.bottom != 0 && t.bottom < rows)
}
