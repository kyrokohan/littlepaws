// Package screen keeps a shadow copy of the terminal's screen, fed the child's output, so the
// pet knows where text and the cursor are. It is the only package that imports the emulator.
package screen

import (
	"bufio"
	"fmt"
	"io"
	"sync"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
)

// Kind is what a cell shows, which is all the pet ever learns of it.
type Kind uint8

const (
	// Blank shows nothing: a space with no background and no mark drawn through it.
	Blank Kind = iota
	// Text shows something: a character, or a space with a background or a line.
	Text
)

// Screen is the shadow screen. It is safe for use by several goroutines.
type Screen struct {
	mu  sync.Mutex
	emu *cvt.Emulator
}

// New returns a blank shadow screen of the given size.
func New(cols, rows int) *Screen {
	emu := cvt.NewEmulator(cols, rows)
	// cvt has no size for none; Write clears it, so nothing that scrolls off is kept.
	emu.SetScrollbackSize(1)
	// The emulator answers queries such as device attributes into a pipe, and blocks until they
	// are read. The real terminal answers the child, so these are thrown away.
	go io.Copy(io.Discard, emu)
	return &Screen{emu: emu}
}

// Write plays the child's output onto the shadow. It never fails.
func (s *Screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emu.Write(p)
	s.emu.ClearScrollback()
	return len(p), nil
}

// Resize sets the shadow's size.
func (s *Screen) Resize(cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emu.Resize(cols, rows)
}

// Size is the shadow's size.
func (s *Screen) Size() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.emu.Width(), s.emu.Height()
}

// At is what the cell at column x of row y shows. Outside the screen it is Blank.
func (s *Screen) At(x, y int) Kind {
	s.mu.Lock()
	defer s.mu.Unlock()
	return kind(s.emu.CellAt(x, y))
}

// Plain reports whether row y holds only ASCII. Where a terminal gives a wide, combining or
// ambiguous-width character another width than the shadow, every cell to its right moves.
// shortcut: box drawing and most emoji count against a row too, though terminals agree on
// them; a width table can allow them if pets shun too many rows.
func (s *Screen) Plain(y int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for x := range s.emu.Width() {
		c := s.emu.CellAt(x, y)
		if c == nil || c.Width != 1 || len(c.Content) != 1 || c.Content[0] >= 0x80 {
			return false
		}
	}
	return true
}

// Cursor is the cursor's column and row.
func (s *Screen) Cursor() (x, y int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.emu.CursorPosition()
	return p.X, p.Y
}

// AltScreen reports whether the alternate screen is on, as in vim, less and htop.
func (s *Screen) AltScreen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.emu.IsAltScreen()
}

// Close stops the shadow.
func (s *Screen) Close() error {
	return s.emu.Close()
}

// WriteMask writes what the shadow sees, one line per row: '.' blank, '#' text, '@' the
// cursor. It never writes the characters themselves.
func (s *Screen) WriteMask(w io.Writer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cols, rows := s.emu.Width(), s.emu.Height()
	cur := s.emu.CursorPosition()
	b := bufio.NewWriter(w)
	fmt.Fprintf(b, "%dx%d cursor %d,%d alt=%t\n", cols, rows, cur.X, cur.Y, s.emu.IsAltScreen())
	for y := range rows {
		for x := range cols {
			switch {
			case x == cur.X && y == cur.Y:
				b.WriteByte('@')
			case kind(s.emu.CellAt(x, y)) == Text:
				b.WriteByte('#')
			default:
				b.WriteByte('.')
			}
		}
		b.WriteByte('\n')
	}
	return b.Flush()
}

// kind is what c shows.
func kind(c *uv.Cell) Kind {
	if c == nil {
		return Blank
	}
	st := c.Style
	// An empty Content is the placeholder in the second column of a wide character: text.
	if c.Content == " " && st.Bg == nil && st.Underline == uv.UnderlineNone &&
		st.Attrs&(uv.AttrReverse|uv.AttrStrikethrough) == 0 {
		return Blank
	}
	return Text
}
