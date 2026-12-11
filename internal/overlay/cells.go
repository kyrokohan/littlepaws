package overlay

import (
	"strconv"
	"unicode/utf8"
)

// Cell is one terminal cell of a pet: a glyph in two xterm-256 colours, or on the terminal's own
// background with NoBG. A character set the child designates can redraw ASCII glyphs, such as the
// badge's letters; rule 6 holds drawing off under line drawing and shift-out.
type Cell struct {
	X, Y   int
	Glyph  rune
	FG, BG uint8
	NoBG   bool
}

// appendCells appends each cell drawn: a move, its colours and its glyph.
func appendCells(b []byte, cells []Cell) []byte {
	for _, c := range cells {
		b = appendMove(b, c.X, c.Y)
		b = append(b, "\x1b[0;38;5;"...)
		b = strconv.AppendUint(b, uint64(c.FG), 10)
		if !c.NoBG {
			b = append(b, ";48;5;"...)
			b = strconv.AppendUint(b, uint64(c.BG), 10)
		}
		b = append(b, 'm')
		b = utf8.AppendRune(b, c.Glyph)
	}
	return b
}

// appendMove appends a move to column x of row y, both counted from 0.
func appendMove(b []byte, x, y int) []byte {
	b = append(b, "\x1b["...)
	b = strconv.AppendInt(b, int64(y+1), 10)
	b = append(b, ';')
	b = strconv.AppendInt(b, int64(x+1), 10)
	return append(b, 'H')
}
