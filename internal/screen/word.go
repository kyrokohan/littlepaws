package screen

import "bytes"

// words are the words pets react to, numbered from 1 in this order. ASCII and lower case: each
// cell's letter is lowered before it is compared, so they match in any case and inside longer
// words.
var words = [...][]byte{[]byte("error"), []byte("fail"), []byte("panic"), []byte("mouse"), []byte("bird"), []byte("fish")}

// Word reports a listed word that newly shows on the main screen: its number in the list and the
// cell it starts in, or 0. It compares rows only if output came since it was last called, and
// never the cursor's row, where a line may still be typed. A word is new when it shows more
// times than at the last compare; it is reported at its lowest place.
func (s *Screen) Word() (n, x, y int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.wrote {
		return 0, 0, 0
	}
	s.wrote = false
	s.syncLocked()
	if s.emu.IsAltScreen() {
		return 0, 0, 0
	}
	cols, rows := s.emu.Width(), s.emu.Height()
	cy := s.emu.CursorPosition().Y
	var counts [len(words)]int
	var at [len(words)][2]int
	for r := range rows {
		if r == cy {
			continue
		}
		// One byte a cell, so a column is an offset: a letter lowered, anything else 0.
		s.row = s.row[:0]
		for c := range cols {
			b := byte(0)
			if cell := s.emu.CellAt(c, r); cell != nil && len(cell.Content) == 1 {
				b = cell.Content[0] | 0x20
				if b < 'a' || b > 'z' {
					b = 0
				}
			}
			s.row = append(s.row, b)
		}
		for i, w := range words {
			if k := bytes.Count(s.row, w); k > 0 {
				counts[i] += k
				at[i] = [2]int{bytes.LastIndex(s.row, w), r}
			}
		}
	}
	for i := range words {
		if counts[i] > s.counts[i] && n == 0 {
			n, x, y = i+1, at[i][0], at[i][1]
		}
	}
	s.counts = counts
	return n, x, y
}
