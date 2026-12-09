package overlay

import (
	"slices"
	"strconv"
	"unicode/utf8"
)

// Cell is one terminal cell of a pet: a glyph in two xterm-256 colours. Glyphs are spaces or
// characters outside ASCII, which no character set the child designates remaps.
type Cell struct {
	X, Y   int
	Glyph  rune
	FG, BG uint8
}

// appendFrame appends one frame: blanks where old cells are gone, then the new cells, inside a
// synchronized update and between a cursor save and restore, which also restores the colours.
func appendFrame(b []byte, old, cells []Cell) []byte {
	b = append(b, "\x1b[?2026h\x1b7"...)
	for _, c := range old {
		if !slices.Contains(cells, c) {
			b = appendMove(b, c.X, c.Y)
			b = append(b, "\x1b[m "...)
		}
	}
	for _, c := range cells {
		if !slices.Contains(old, c) {
			b = appendMove(b, c.X, c.Y)
			b = append(b, "\x1b[0;38;5;"...)
			b = strconv.AppendUint(b, uint64(c.FG), 10)
			b = append(b, ";48;5;"...)
			b = strconv.AppendUint(b, uint64(c.BG), 10)
			b = append(b, 'm')
			b = utf8.AppendRune(b, c.Glyph)
		}
	}
	return append(b, "\x1b[m\x1b8\x1b[?2026l"...)
}

// appendMove appends a move to column x of row y, both counted from 0.
func appendMove(b []byte, x, y int) []byte {
	b = append(b, "\x1b["...)
	b = strconv.AppendInt(b, int64(y+1), 10)
	b = append(b, ';')
	b = strconv.AppendInt(b, int64(x+1), 10)
	return append(b, 'H')
}
