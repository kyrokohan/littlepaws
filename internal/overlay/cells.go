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

// appendCells appends what turns the old cells into the new ones, between a cursor save and
// restore, which also restores the colours. It appends nothing when they are the same.
func appendCells(b []byte, old, cells []Cell) []byte {
	start := len(b)
	b = append(b, "\x1b7"...)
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
	if len(b) == start+2 {
		return b[:start]
	}
	return append(b, "\x1b[m\x1b8"...)
}

// appendMove appends a move to column x of row y, both counted from 0.
func appendMove(b []byte, x, y int) []byte {
	b = append(b, "\x1b["...)
	b = strconv.AppendInt(b, int64(y+1), 10)
	b = append(b, ';')
	b = strconv.AppendInt(b, int64(x+1), 10)
	return append(b, 'H')
}
