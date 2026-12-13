package overlay

import (
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
)

// tracker follows the child's output for the states in which drawing between its writes is
// unsafe: inside a sequence, modes that a cursor save and restore does not undo, and screens the
// shadow may have wrong (rule 6 in docs/DESIGN.md).
type tracker struct {
	p     *ansi.Parser
	alt   bool    // the alternate screen is on
	saved [2]bool // per screen, main then alternate: the child saved the cursor and has not restored it
	lost  [2]bool // per screen: the shadow may not match it until it is fully cleared
	// per screen: the window was resized, and the shadow has not been started again from a cell
	// where its cursor is the terminal's (rule 9)
	resized [2]bool
	origin  bool // origin mode: positions count from the scroll region
	insert  bool // insert mode: a character drawn pushes text right
	g0      bool // G0 is not ASCII, as for line drawing
	shift   bool // shifted out to G1
	link    bool // a hyperlink is open
	old47   bool // the old screen switch ?47, which cvt does not follow, is on
	sync    bool // the child's own synchronized update is open

	semis  int  // semicolons so far in the string sequence being parsed
	oscURI bool // the string sequence has bytes after its second semicolon: an OSC 8 with a URI
	mk     markState
	marks  []mark // the command marks followed since the overlay last took them

	pos        int64   // bytes followed so far
	cur        int64   // the position just after the byte being parsed, for the handlers
	lastGround int64   // the last position at which the output was between sequences
	syncEnds   []int64 // positions just after each sequence that may end a synchronized update
	asks       []int64 // positions just after each cursor position request of the child's
}

func newTracker() *tracker {
	t := &tracker{p: ansi.NewParser()}
	// Two bytes of a string's payload tell OSC 8 from OSC 80; the rest is never read.
	t.p.SetDataSize(2)
	t.p.SetHandler(ansi.Handler{HandleEsc: t.esc, HandleCsi: t.csi, Execute: t.execute, HandleOsc: t.osc})
	return t
}

// mark is a shell's command mark: a command starts (OSC 133 ; C) or ends (OSC 133 ; D), with
// its exit status when it ends. 0 when the mark gives none.
type mark struct {
	end    bool
	status int
}

// markState follows the payload of a string sequence, a byte at a time, for the two command
// marks, keeping nothing of it: how far it matched, and the status so far.
type markState struct {
	at     uint8 // 0 to 4: bytes of "133;" matched; then one of the states below
	status int
}

// The states of markState.at past "133;".
const (
	markNo     uint8 = iota + 5 // not a mark
	markC                       // a start, so far
	markD                       // an end with no status, so far
	markStatus                  // an end, its status's digits so far
	markOpts                    // a mark whose options follow, which say nothing more
	markOptsD                   // the same for an end
)

// step follows one byte of the payload, from 0x20 up.
func (m *markState) step(c byte) {
	const prefix = "133;"
	switch at := m.at; {
	case at < 4:
		if c == prefix[at] {
			m.at++
		} else {
			m.at = markNo
		}
	case at == 4 && c == 'C':
		m.at = markC
	case at == 4 && c == 'D':
		m.at, m.status = markD, 0
	case at == markC && c == ';':
		m.at = markOpts
	case at == markD && c == ';':
		m.at = markStatus
	case at == markStatus && c >= '0' && c <= '9':
		m.status = min(m.status*10+int(c-'0'), 1<<16)
	case at == markStatus && c == ';':
		m.at = markOptsD
	case at == markOpts, at == markOptsD:
	default:
		m.at = markNo
	}
}

// done is the mark the payload so far makes, if it ends here.
func (m markState) done() (mark, bool) {
	switch m.at {
	case markC, markOpts:
		return mark{}, true
	case markD, markStatus, markOptsD:
		return mark{end: true, status: m.status}, true
	}
	return mark{}, false
}

// stops are the bytes on the ground that the tracker must see: ESC, SO, SI and all but ASCII.
// Any other ASCII there changes nothing tracked here, and is most of the output: control
// characters there never leave the ground.
var stops = func() (s [256]bool) {
	for c := 0x7f; c < 256; c++ {
		s[c] = true
	}
	s[0x1b], s[ansi.SO], s[ansi.SI] = true, true, true
	return s
}()

// feed follows b, the next bytes of the child's output.
func (t *tracker) feed(b []byte) {
	for i := 0; i < len(b); i++ {
		state := t.p.State()
		if state == parser.GroundState {
			for i < len(b) && !stops[b[i]] {
				i++
			}
			if i == len(b) {
				break
			}
		}
		c := b[i]
		switch {
		case state == parser.GroundState:
			t.lastGround = t.pos + int64(i)
			t.semis, t.oscURI, t.mk = 0, false, markState{}
		case state != parser.OscStringState:
			t.semis, t.oscURI, t.mk = 0, false, markState{}
		case c < 0x20:
		case c == ';':
			t.semis++
			t.mk.step(c)
		default:
			t.oscURI = t.oscURI || t.semis >= 2
			t.mk.step(c)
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

// takeAsks forgets the child's cursor position requests at or before pos, and reports how many.
func (t *tracker) takeAsks(pos int64) int {
	i := 0
	for i < len(t.asks) && t.asks[i] <= pos {
		i++
	}
	t.asks = t.asks[i:]
	return i
}

// ground reports the output being between sequences and characters, where bytes may be added.
func (t *tracker) ground() bool {
	return t.p.State() == parser.GroundState
}

// screen is the active screen's index: 0 main, 1 alternate.
func (t *tracker) screen() int {
	if t.alt {
		return 1
	}
	return 0
}

// unsafe reports a state in which nothing new may be drawn.
func (t *tracker) unsafe() bool {
	return t.resized[t.screen()] || t.held()
}

// held reports a state of rule 6 other than a resize, in which rule 9's request waits too.
func (t *tracker) held() bool {
	s := t.screen()
	return t.saved[s] || t.lost[s] || t.origin || t.insert || t.g0 || t.shift || t.link || t.old47
}

func (t *tracker) execute(c byte) {
	switch c {
	case ansi.SO:
		// cvt does not follow SO (its handler sits among the C1 controls).
		t.shift = true
		t.lost[t.screen()] = true
	case ansi.SI:
		// tmux's sgr0 ends in SI, so only SI after SO loses the screen.
		if t.shift {
			t.lost[t.screen()] = true
		}
		t.shift = false
	}
}

func (t *tracker) osc(cmd int, _ []byte) {
	if cmd == 8 {
		t.link = t.oscURI
	}
	// The parser reads the number from the two payload bytes it keeps, so OSC 133 is not told
	// apart by cmd.
	if m, ok := t.mk.done(); ok {
		t.marks = append(t.marks, m)
	}
}

func (t *tracker) esc(cmd ansi.Cmd) {
	s := t.screen()
	switch cmd.Intermediate() {
	case '(':
		// shortcut: G1 to G3, locking shifts 2 and 3 and single shifts are not followed.
		t.g0 = cmd.Final() != 'B'
		if cmd.Final() == 'A' {
			// cvt maps the UK set's $ rather than its #.
			t.lost[s] = true
		}
		return
	case 0:
	default:
		return
	}
	switch cmd.Final() {
	case '7': // DECSC
		t.saved[s] = true
	case '8': // DECRC
		t.saved[s] = false
	case 'E': // NEL, which cvt does not follow
		t.lost[s] = true
	case 'c': // RIS: the terminal and the shadow start again, and it may end a synchronized update
		t.softReset()
		t.alt, t.saved, t.lost, t.resized = false, [2]bool{}, [2]bool{}, [2]bool{}
		t.link, t.old47, t.sync = false, false, false
		t.syncEnds = append(t.syncEnds, t.cur)
	}
}

func (t *tracker) csi(cmd ansi.Cmd, params ansi.Params) {
	prefix, inter, final := cmd.Prefix(), cmd.Intermediate(), cmd.Final()
	switch {
	case inter == '!' && final == 'p': // DECSTR, which cvt does not follow; it may end a synchronized update too
		t.softReset()
		t.lost[t.screen()] = true
		t.syncEnds = append(t.syncEnds, t.cur)
	case inter != 0:
	case prefix == 0 && final == 'n' && len(params) == 1:
		// A cursor position request, CSI 6 n: the terminal answers it with the keys, in order
		// with ours (rule 8). CSI ? 6 n has another answer.
		if n, _, _ := params.Param(0, 0); n == 6 {
			t.asks = append(t.asks, t.cur)
		}
	// shortcut: CSI s with parameters sets margins and is never taken for a save.
	case prefix == 0 && final == 's' && len(params) == 0: // SCOSC
		t.saved[t.screen()] = true
	case prefix == 0 && final == 'u' && len(params) == 0: // SCORC; with a prefix it is the kitty keyboard protocol
		t.saved[t.screen()] = false
	case prefix == 0 && (final == 'H' || final == 'f'):
		// The shadow forgets this screen here, at the same byte (screen.relearner).
		t.resized[t.screen()] = false
	case prefix == 0 && final == 'J':
		if n, _, _ := params.Param(0, 0); n == 2 {
			t.lost[t.screen()] = false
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
			case prefix == '?' && (mode == 1047 || mode == 1049):
				if mode == 1049 {
					// The cursor is saved on the main screen, which it leaves.
					t.saved[0] = on
				}
				t.alt = on
				if on {
					// Entered, the alternate screen is blank in the terminal and the shadow.
					t.lost[1], t.resized[1] = false, false
				}
			case prefix == '?' && mode == 1048:
				t.saved[t.screen()] = on
			case prefix == '?' && mode == 47:
				t.old47 = on
				if on {
					t.lost = [2]bool{true, true}
				}
			case prefix == 0 && mode == 4:
				// cvt stores insert mode but never applies it.
				if t.insert != on {
					t.lost[t.screen()] = true
				}
				t.insert = on
			}
		})
	}
}

// appendLeave appends what undoes the states the child may leave on when it is killed: its
// synchronized update ended, the main screen back, the style reset and the cursor shown. Each
// starts with ESC, which ends any sequence the child left unfinished. The style goes after the
// screen, whose restored cursor may carry a saved one.
func (t *tracker) appendLeave(b []byte) []byte {
	if t.sync {
		b = append(b, "\x1b[?2026l"...)
	}
	if t.alt {
		b = append(b, "\x1b[?1049l"...)
	}
	if t.old47 {
		b = append(b, "\x1b[?47l"...)
	}
	return append(b, "\x1b[m\x1b[?25h"...)
}

// softReset is what a soft reset clears.
func (t *tracker) softReset() {
	t.saved[t.screen()] = false
	t.origin, t.insert, t.g0, t.shift = false, false, false, false
}
