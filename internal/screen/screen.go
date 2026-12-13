// Package screen keeps a shadow copy of the terminal's screen, fed the child's output, so the
// pet knows where text and the cursor are. It is the only package that imports the emulator.
package screen

import (
	"bufio"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"sync"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
)

// Kind is what a cell shows, which is all the pet ever learns of it.
type Kind uint8

const (
	// Blank shows nothing: a space with no background and no mark drawn through it.
	Blank Kind = iota
	// Text shows something: a character, or a space with a background or a line.
	Text
	// Unsure may not be where the terminal has it: a character whose width terminals dispute,
	// or anything right of one on its row.
	Unsure
)

// Screen is the shadow screen. It is safe for use by several goroutines.
type Screen struct {
	mu  sync.Mutex
	emu *cvt.Emulator

	pending    []byte       // output not yet played onto cvt
	maxPending int          // how much may wait before Write catches up
	p          *ansi.Parser // follows cvt's parser, to know where its sequences end
	margins    [2]uint8     // per screen: a scroll region (regionSet) or side margins (sidesSet) may be set
	re         *relearner
	head       [2]byte // an OSC's first payload bytes, held until they show whether it is a link
	headN      int
	link       bool // the OSC being read is a link, whose payload cvt gets
	scratch    []byte
	fed        int // bytes written to cvt, for tests

	// For Word: output came since it last compared the rows; how many times each word showed
	// then; a row's letters.
	wrote  bool
	counts [len(words)]int
	row    []byte
}

// noAltScrollback gives the alternate screen no scrollback, and reports whether it could. cvt
// keeps up to 10,000 lines scrolled off it and exports no way to reach them.
// shortcut: reaches into cvt's unexported screens; delete when cvt gives the alternate screen none
// (#23).
func noAltScrollback(emu *cvt.Emulator) bool {
	scrs := reflect.ValueOf(emu).Elem().FieldByName("scrs")
	if scrs.Kind() != reflect.Array || scrs.Len() != 2 || scrs.Type().Elem() != reflect.TypeFor[cvt.Screen]() {
		return false
	}
	(*cvt.Screen)(unsafe.Pointer(scrs.Index(1).UnsafeAddr())).SetScrollback(nil)
	return true
}

// New returns a blank shadow screen of the given size.
func New(cols, rows int) *Screen {
	emu := cvt.NewEmulator(cols, rows)
	// cvt has no size for none; catching up clears it, so nothing that scrolls off is kept.
	emu.SetScrollbackSize(1)
	noAltScrollback(emu)
	// The emulator answers queries such as device attributes into a pipe, and blocks until they
	// are read. The real terminal answers the child, so these are thrown away.
	go io.Copy(io.Discard, emu)
	s := &Screen{emu: emu, maxPending: maxPending, p: ansi.NewParser()}
	// String payloads, such as window titles, are never read.
	s.p.SetDataSize(1)
	// Registered after cvt's own, these run first and let cvt's run after them.
	emu.RegisterCsiHandler('r', s.region)
	emu.RegisterCsiHandler('s', s.sideMargins)
	emu.RegisterEscHandler('c', s.reset)
	s.re = relearn(emu)
	restoreOnCSIu(emu)
	noWrapLeftOnAltExit(emu)
	return s
}

// noWrapLeftOnAltExit clears a wrap waiting on the alternate screen as ?1049l or ?1047l leaves it.
// cvt keeps that flag for the emulator, not per screen, and restores no cursor on leaving
// (csi_mode.go:88-95), so the main screen's next character would wrap where a terminal's does not.
// shortcut: a carriage return on the alternate screen, which is cleared and homed on the next
// entry, clears it; delete when cvt keeps the flag per screen (#28).
func noWrapLeftOnAltExit(emu *cvt.Emulator) {
	emu.RegisterCsiHandler(ansi.Command('?', 0, 'l'), func(p ansi.Params) bool {
		if emu.IsAltScreen() {
			p.ForEach(0, func(_, mode int, _ bool) {
				if mode == 1049 || mode == 1047 {
					emu.Write([]byte("\r"))
				}
			})
		}
		return false
	})
}

// restoreOnCSIu teaches emu CSI u, which restores the cursor CSI s saved. cvt keeps one slot for
// ESC 7 and CSI s (handlers.go:357-367, 919-922) but has no CSI u.
// shortcut: writes to the emulator from inside its own handler, which x/ansi v0.12.0 allows (it
// sets its state after the handler returns); delete when cvt has CSI u.
func restoreOnCSIu(emu *cvt.Emulator) {
	emu.RegisterCsiHandler('u', func(p ansi.Params) bool {
		// With parameters, or a prefix that the handler does not see, it is something else.
		if len(p) != 0 {
			return false
		}
		emu.Write([]byte("\x1b8"))
		return true
	})
}

// Write takes the child's output for the shadow, which plays it on when next read, or once
// enough waits. It never fails.
func (s *Screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = append(s.pending, p...)
	s.wrote = s.wrote || len(p) > 0
	if len(s.pending) >= s.maxPending {
		s.syncLocked()
	}
	return len(p), nil
}

// Sync plays all the output taken so far onto the shadow.
func (s *Screen) Sync() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()
}

// Pending is how many bytes of output wait to be played onto the shadow.
func (s *Screen) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending)
}

// Resize sets the shadow's size.
func (s *Screen) Resize(cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()
	s.emu.Resize(cols, rows)
	// cvt gives both screens whole margins on a resize.
	s.margins = [2]uint8{}
	s.re.resize()
}

// mark stands in for a cell the shadow lost track of: U+FFFD, which sure rejects.
var mark = uv.Cell{Content: "\uFFFD", Width: 1}

// Forget starts the screen in use again after a resize, with its cursor at x, y as the terminal
// answered: every cell is unsure until the child writes or erases it (rule 9). It reports false,
// changing nothing, inside a sequence.
func (s *Screen) Forget(x, y int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()
	if s.p.State() != parser.GroundState {
		return false
	}
	s.re.forget()
	s.feed(fmt.Appendf(s.scratch[:0], "\x1b[%d;%dH", y+1, x+1))
	return true
}

// relearner forgets a screen after a resize, at the child's first cursor position or the
// terminal's answer (rule 9): the terminal moved its text in ways the shadow cannot follow.
type relearner struct {
	emu     *cvt.Emulator
	resized [2]bool // per screen: resized, and not yet forgotten
	cleared [2]bool // per screen: fully cleared since the resize
}

// relearn has a relearner follow emu, through handlers that run before cvt's own.
func relearn(emu *cvt.Emulator) *relearner {
	r := &relearner{emu: emu}
	emu.RegisterCsiHandler('H', r.position)
	emu.RegisterCsiHandler('f', r.position)
	emu.RegisterCsiHandler('J', r.erase)
	emu.RegisterCsiHandler(ansi.Command('?', 0, 'h'), r.altEntered)
	emu.RegisterEscHandler('c', r.reset)
	return r
}

func (r *relearner) active() int {
	if r.emu.IsAltScreen() {
		return 1
	}
	return 0
}

// resize notes that both screens were resized.
func (r *relearner) resize() { r.resized, r.cleared = [2]bool{true, true}, [2]bool{} }

// forget marks every cell of the screen in use unsure, unless it was fully cleared since the
// resize and is still blank, and ends the resize for it. The marks are cells, so they move as the
// terminal moves the text it has there.
func (r *relearner) forget() {
	i := r.active()
	r.resized[i] = false
	cols, rows := r.emu.Width(), r.emu.Height()
	// shortcut: erases between the clear and the first position may land on other rows in the
	// terminal, where the shadow then calls text blank; upgrade if a leftover is seen after one.
	if r.cleared[i] {
		blank := true
		for y := range rows {
			for x := range cols {
				blank = blank && kind(r.emu.CellAt(x, y)) == Blank
			}
		}
		if blank {
			return
		}
	}
	for y := range rows {
		for x := range cols {
			r.emu.SetCell(x, y, &mark)
		}
	}
}

// position forgets the screen at the child's first cursor position after a resize: there the
// terminal's cursor and the shadow's are on the same cell.
func (r *relearner) position(ansi.Params) bool {
	if r.resized[r.active()] {
		r.forget()
	}
	return false
}

// erase notes a full clear after a resize.
func (r *relearner) erase(p ansi.Params) bool {
	if n, _, _ := p.Param(0, 0); n == 2 && r.resized[r.active()] {
		r.cleared[r.active()] = true
	}
	return false
}

// altEntered ends a resize for the alternate screen as it is entered, blank in the terminal too.
func (r *relearner) altEntered(p ansi.Params) bool {
	p.ForEach(0, func(_, mode int, _ bool) {
		if mode == 1049 || mode == 1047 {
			r.resized[1] = false
		}
	})
	return false
}

// reset ends both resizes: RIS clears both screens and homes the cursor.
func (r *relearner) reset() bool {
	r.resized, r.cleared = [2]bool{}, [2]bool{}
	return false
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
	s.syncLocked()
	// A mark up to two cells right of x makes x unsure too.
	if s.firstUnsureLocked(y, x+3) <= x {
		return Unsure
	}
	return kind(s.emu.CellAt(x, y))
}

// AppendRestore appends to dst what writes the cell at column x of row y back as the shadow
// holds it: a move, its whole style from a reset, its link and its character. A blank is erased
// rather than typed, and a wide character is written whole from either half. It is for the
// overlay alone, which puts back what a pet covers; deps_test.go holds that.
func (s *Screen) AppendRestore(dst []byte, x, y int) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()
	c := s.emu.CellAt(x, y)
	if c == nil {
		return dst
	}
	if l := s.emu.CellAt(x-1, y); c.Width == 0 && l != nil && l.Width == 2 {
		x, c = x-1, l
	}
	dst = append(dst, "\x1b["...)
	dst = strconv.AppendInt(dst, int64(y+1), 10)
	dst = append(dst, ';')
	dst = strconv.AppendInt(dst, int64(x+1), 10)
	dst = append(dst, "H\x1b[m"...)
	if kind(c) == Blank && c.Link.IsZero() {
		// Erase-character: the default background, with no space typed and no cursor move.
		return append(dst, "\x1b[X"...)
	}
	if !c.Style.IsZero() {
		dst = append(dst, c.Style.String()...)
	}
	if c.Link.IsZero() {
		return append(dst, c.Content...)
	}
	// ESC 8 does not restore a link in terminals, so the link closes here.
	dst = append(dst, ansi.SetHyperlink(c.Link.URL, c.Link.Params)...)
	dst = append(dst, c.Content...)
	return append(dst, ansi.ResetHyperlink()...)
}

// Cursor is the cursor's column and row.
func (s *Screen) Cursor() (x, y int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()
	p := s.emu.CursorPosition()
	return p.X, p.Y
}

// CursorLineToTop drops the rows above the cursor, as a terminal does when it clears to the
// cursor (Ghostty 1.4.0: Termio.zig clearScreen): the cursor's row becomes the top one, blank
// rows come in below, and the cursor keeps its column. It reports false, changing nothing, on the
// alternate screen, with a scroll region or side margins set, or inside a sequence.
func (s *Screen) CursorLineToTop() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()
	if s.emu.IsAltScreen() || s.margins[0] != 0 || s.p.State() != parser.GroundState {
		return false
	}
	n := s.emu.CursorPosition().Y
	if n == 0 {
		return true
	}
	// Scroll up leaves the cursor where it is, and cursor up keeps its column; neither touches
	// the pen, modes or the saved cursor.
	s.feed(fmt.Appendf(s.scratch[:0], "\x1b[%dS\x1b[%dA", n, n))
	// cvt fills the rows it scrolls in with the pen's background, a terminal's are blank.
	cols, rows := s.emu.Width(), s.emu.Height()
	for y := rows - n; y < rows; y++ {
		for x := range cols {
			s.emu.SetCell(x, y, nil)
		}
	}
	s.emu.ClearScrollback()
	return true
}

// Close stops the shadow.
func (s *Screen) Close() error {
	return s.emu.Close()
}

// Kinds appends to dst what each cell shows, row by row, and returns it with the width and the
// cursor's cell: the whole screen in one look, as pets see it.
func (s *Screen) Kinds(dst []Kind) (kinds []Kind, cols, cx, cy int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()
	cur := s.emu.CursorPosition()
	return s.appendKindsLocked(dst), s.emu.Width(), cur.X, cur.Y
}

// appendKindsLocked appends what each cell shows, row by row, scanning each row once.
func (s *Screen) appendKindsLocked(dst []Kind) []Kind {
	cols, rows := s.emu.Width(), s.emu.Height()
	for y := range rows {
		unsure := s.firstUnsureLocked(y, cols)
		for x := range cols {
			k := Unsure
			if x < unsure {
				k = kind(s.emu.CellAt(x, y))
			}
			dst = append(dst, k)
		}
	}
	return dst
}

// WriteMask writes what the shadow sees, one line per row: '.' blank, '#' text, '?' unsure,
// '@' the cursor. It never writes the characters themselves.
func (s *Screen) WriteMask(w io.Writer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncLocked()
	cols, rows := s.emu.Width(), s.emu.Height()
	cur := s.emu.CursorPosition()
	kinds := s.appendKindsLocked(nil)
	b := bufio.NewWriter(w)
	fmt.Fprintf(b, "%dx%d cursor %d,%d alt=%t\n", cols, rows, cur.X, cur.Y, s.emu.IsAltScreen())
	for y := range rows {
		for x := range cols {
			if x == cur.X && y == cur.Y {
				b.WriteByte('@')
			} else {
				b.WriteByte(".#?"[kinds[y*cols+x]])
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

// firstUnsureLocked is the first column of row y, before limit, that terminals may not have
// where the shadow has it, or limit. Every cell right of a disputed one may be shifted.
func (s *Screen) firstUnsureLocked(y, limit int) int {
	cols := s.emu.Width()
	afterWide := false
	for x := range min(limit, cols) {
		c := s.emu.CellAt(x, y)
		if c == nil {
			return limit
		}
		// A wide character ending in the last column would leave a wrap waiting when put back.
		if !sure(c, afterWide) || c.Width == 2 && x == cols-2 {
			// A lone mark is one the shadow's batches split from its base, which a terminal
			// joined to the cell before; with a wide base, two before.
			if r, _ := utf8.DecodeRuneInString(c.Content); unicode.IsMark(r) {
				return max(x-2, 0)
			}
			return x
		}
		afterWide = c.Width == 2
	}
	return limit
}

// sure reports whether terminals agree with the shadow on the width of c: one code point that is
// narrow in the basic plane, or long-standing wide CJK. afterWide is whether the cell before c
// is a sure wide character, whose right half c may be.
func sure(c *uv.Cell, afterWide bool) bool {
	if c.Width == 0 {
		return c.Content == "" && afterWide
	}
	r, n := utf8.DecodeRuneInString(c.Content)
	// RuneError is also U+FFFD itself, which stands in for bytes a terminal may show otherwise.
	if n != len(c.Content) || r == utf8.RuneError {
		return false
	}
	switch c.Width {
	case 1:
		return r < 0x10000 && (unicode.IsGraphic(r) || unicode.Is(unicode.Co, r)) && !unicode.IsMark(r)
	case 2:
		return r >= 0x3041 && r <= 0x30FF || r >= 0x3400 && r <= 0x4DBF || r >= 0x4E00 && r <= 0x9FFF ||
			r >= 0xAC00 && r <= 0xD7A3 || r >= 0xFF01 && r <= 0xFF60
	}
	return false
}
