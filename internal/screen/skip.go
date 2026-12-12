package screen

import (
	"bytes"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
)

// maxPending is how much output waits before the shadow catches up without being read.
const maxPending = 64 << 10

// The shadow takes the child's output in batches and plays it onto cvt only when it is read.
// In a flood most lines scroll off before that, so in a run of plain bytes it skips all but
// the lines that can still be on screen. Plain bytes move the cursor down or along its row
// only, and change nothing but the cells, the pen and the last character printed:
//
//   - The kept tail starts on a carriage return, which puts the cursor in column 0 and
//     clears a pending wrap, wherever the skipped part left it.
//   - The tail holds at least 2 x rows line feeds. The first rows-1 at most bring the cursor
//     to the bottom, and each one after scrolls the whole screen, so every row on screen at
//     the end was blanked, with the pen of that moment, and filled during the tail.
//   - In place of the skipped part cvt gets its colour sequences, in order, for the pen,
//     then its last printable character, for CSI b and a pending single shift. That
//     character's cell scrolls off in the tail.
//
// This holds only while the active screen's margins are the whole screen, which the shadow
// follows itself, since cvt does not export them. FuzzSkip checks it against plain cvt.

// syncLocked plays the pending output onto cvt, skipping what scrolls off.
func (s *Screen) syncLocked() {
	b := s.pending
	if len(b) == 0 {
		return
	}
	rows := s.emu.Height()
	from := 0
	for i := 0; i < len(b); {
		if s.p.State() == parser.GroundState {
			if j := simpleEnd(b, i); j > i {
				if c, ok := cut(b[i:j], rows); ok {
					// The margins are those cvt has when it reaches i.
					s.feed(b[from:i])
					from = i
					if s.margins[s.active()] == 0 {
						s.scratch = kept(s.scratch[:0], b[i:i+c])
						s.feed(s.scratch)
						from = i + c
					}
				}
				i = j
				continue
			}
			// A complete character skips the parser, as in cvt's Write.
			if c := b[i]; c >= 0xC2 && c <= 0xF4 {
				if _, n := utf8.DecodeRune(b[i:]); n > 1 {
					i += n
					continue
				}
			}
		}
		before := s.p.State()
		s.p.Advance(b[i])
		if after := s.p.State(); after != before {
			if isString(after) {
				s.headN, s.link = 0, false
			}
		} else if isString(before) && !s.link {
			// A byte that keeps cvt's parser in the same string state changes nothing but the
			// payload, which is never read, so it is not fed: titles and clipboard writes are not
			// kept. A link's payload is, to put links back.
			s.feed(b[from:i])
			from = i + 1
			if before == parser.OscStringState && s.headN < len(s.head) && b[i] >= 0x20 {
				s.head[s.headN] = b[i]
				s.headN++
				if s.head == [2]byte{'8', ';'} && s.headN == 2 {
					s.link = true
					s.feed(s.head[:])
				}
			}
		}
		i++
	}
	s.feed(b[from:])
	s.pending = s.pending[:0]
	s.emu.ClearScrollback()
}

// isString reports whether st is inside a string sequence's payload: OSC, DCS, SOS, PM or APC.
func isString(st parser.State) bool {
	return st == parser.DcsStringState || st >= parser.OscStringState && st <= parser.ApcStringState
}

// feed writes b to cvt.
func (s *Screen) feed(b []byte) {
	if len(b) > 0 {
		s.emu.Write(b)
		s.fed += len(b)
	}
}

// active is the index of the screen in use: 0 the main one, 1 the alternate one.
func (s *Screen) active() int {
	if s.emu.IsAltScreen() {
		return 1
	}
	return 0
}

// region follows DECSTBM, as cvt's own handler does after it.
func (s *Screen) region(params ansi.Params) bool {
	top, _, _ := params.Param(0, 1)
	top = max(top, 1)
	h := s.emu.Height()
	bottom, _, _ := params.Param(1, h)
	if bottom < 1 || bottom > h {
		bottom = h
	}
	if top < bottom {
		// Side margins stay as they were.
		if top > 1 || bottom < h {
			s.margins[s.active()] |= regionSet
		} else {
			s.margins[s.active()] &^= regionSet
		}
	}
	return false
}

// The margins a screen may have set, as bits.
const (
	regionSet uint8 = 1 << iota // a scroll region
	sidesSet                    // left and right margins
)

// sideMargins notes a CSI s with parameters, which sets left and right margins when DECLRMM
// is on. shortcut: it counts as set until a reset or resize, whatever the mode; follow
// DECLRMM if programs that send it are common enough for floods to matter there.
func (s *Screen) sideMargins(params ansi.Params) bool {
	if len(params) > 0 {
		s.margins[s.active()] |= sidesSet
	}
	return false
}

// reset follows RIS, which gives both screens whole margins again.
func (s *Screen) reset() bool {
	s.margins = [2]uint8{}
	return false
}

// simpleEnd is the end of the run of plain bytes from b[i]: printable ASCII, CR, LF, tab,
// backspace and whole SGR sequences.
func simpleEnd(b []byte, i int) int {
	for i < len(b) {
		switch c := b[i]; {
		case c >= 0x20 && c < 0x7f, c == '\r', c == '\n', c == '\t', c == '\b':
			i++
		case c == 0x1b:
			n := sgrLen(b[i:])
			if n == 0 {
				return i
			}
			i += n
		default:
			return i
		}
	}
	return i
}

// sgrLen is the length of the whole SGR sequence at the start of b, or 0 if there is none.
func sgrLen(b []byte) int {
	if len(b) < 3 || b[0] != 0x1b || b[1] != '[' {
		return 0
	}
	for i := 2; i < len(b); i++ {
		switch c := b[i]; {
		case c == 'm':
			return i + 1
		case c >= '0' && c <= '9', c == ';', c == ':':
		default:
			return 0
		}
	}
	return 0
}

// cut is where the kept tail of the plain run b starts: the last CR before its last
// 2 x rows line feeds. ok is false when the run is too short or nothing would be skipped.
func cut(b []byte, rows int) (at int, ok bool) {
	if len(b) <= 2*rows {
		return 0, false
	}
	i := len(b)
	for range 2 * rows {
		if i = bytes.LastIndexByte(b[:i], '\n'); i < 0 {
			return 0, false
		}
	}
	if at = bytes.LastIndexByte(b[:i], '\r'); at <= 0 {
		return 0, false
	}
	return at, true
}

// kept appends to dst what of the skipped plain bytes p still matters once their lines have
// scrolled off: their SGR sequences in order, then their last printable character.
func kept(dst, p []byte) []byte {
	var last byte
	for i := 0; i < len(p); {
		c := p[i]
		if c == 0x1b {
			n := sgrLen(p[i:])
			dst = append(dst, p[i:i+n]...)
			i += n
			continue
		}
		if c >= 0x20 && c < 0x7f {
			last = c
		}
		i++
	}
	if last != 0 {
		dst = append(dst, last)
	}
	return dst
}
