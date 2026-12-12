package screen

import (
	"fmt"
	"io"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"charm.land/cvt"
)

func TestSimpleEnd(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int
	}{
		{"ab\r\n\t\bc", 7},
		{"a\x1b[1;31mb\x1b[m", 12},
		{"a\x1b[38:2:1:2:3mb", 15},
		{"ab\x1b[3", 2},   // an SGR cut by the batch end
		{"ab\x1b[2Jc", 2}, // another sequence
		{"ab\x1b[>4;2m", 2},
		{"abé", 2},
		{"ab\x7fc", 2},
		{"ab\x07c", 2},
		{"\x1b]0;t\x07", 0},
	} {
		if got := simpleEnd([]byte(c.in), 0); got != c.want {
			t.Errorf("simpleEnd(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestCut(t *testing.T) {
	for _, c := range []struct {
		in   string
		rows int
		at   int
		ok   bool
	}{
		{"a\r\nb\r\nc\r\n", 2, 0, false},          // too few lines
		{"a\nb\nc\nd\ne\n", 2, 0, false},          // no carriage return
		{"a\r\nb\r\nc\r\nd\r\ne\r\n", 2, 4, true}, // keeps "\r\nc\r\nd\r\ne\r\n"
		{"x\ra\nb\nc\nd\n", 2, 1, true},           // the last CR before them, wherever it is
		{"\r\na\r\nb\r\nc\r\nd\r\n", 2, 3, true},  // keeps the last four
		{"\r\nb\r\nc\r\nd\r\n", 2, 0, false},      // nothing before the first CR to skip
	} {
		at, ok := cut([]byte(c.in), c.rows)
		if at != c.at || ok != c.ok {
			t.Errorf("cut(%q, %d) = %d, %t; want %d, %t", c.in, c.rows, at, ok, c.at, c.ok)
		}
	}
}

func TestKept(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"\r\n\r\n", ""},
		{"ab\r\ncd\r\n", "d"},
		{"a\x1b[31mb\x1b[0m\r\n", "\x1b[31m\x1b[0mb"},
		{"ab\x1b[1m\r\n\t", "\x1b[1mb"},
	} {
		if got := string(kept(nil, []byte(c.in))); got != c.want {
			t.Errorf("kept(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSkipFeedsLittle(t *testing.T) {
	s := New(80, 24)
	defer s.Close()
	var b strings.Builder
	for i := range 10000 {
		fmt.Fprintf(&b, "line %d\r\n", i)
	}
	for c := []byte(b.String()); len(c) > 0; {
		n := min(len(c), 1024)
		s.Write(c[:n])
		c = c[n:]
	}
	s.Sync()
	if s.fed >= 4<<10 {
		t.Fatalf("cvt was fed %d bytes of %d", s.fed, b.Len())
	}
	if x, y := s.Cursor(); x != 0 || y != 23 {
		t.Fatalf("cursor at %d,%d", x, y)
	}
}

// flood is n plain lines, enough to skip at 24 rows when n is 100.
func flood(n int) []byte {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d\r\n", i)
	}
	return []byte(b.String())
}

// No string sequence but a link reaches cvt, wherever a read splits it, and the text after it
// lands where plain cvt puts it.
func TestStringsDoNotReachTheEmulator(t *testing.T) {
	payload := strings.Repeat("x;", 500)
	for _, seq := range []string{
		"\x1b]0;" + payload + "\x07",               // title
		"\x1b]7;file://host/" + payload + "\x1b\\", // working directory
		"\x1b]52;c;" + payload + "\x07",            // clipboard write
		"\x1b]80;" + payload + "\x07",              // not a link, though it starts with 8
		"\x1bPq" + payload + "\x1b\\",              // DCS, a sixel image
		"\x1b_G" + payload + "\x1b\\",              // APC, a kitty image
		"\x1b^" + payload + "\x1b\\",               // PM
		"\x1bX" + payload + "\x1b\\",               // SOS
	} {
		s := New(20, 4)
		// A link before it, whose payload cvt gets, ends with the link.
		s.Write([]byte("\x1b]8;;http://x\x07"))
		s.Sync()
		for k := 0; k <= len(seq); k++ {
			fed := s.fed
			s.Write([]byte(seq[:k]))
			s.Sync()
			s.Write([]byte(seq[k:] + "\rab"))
			s.Sync()
			if n := s.fed - fed - len("\rab"); n >= 16 {
				t.Fatalf("%.8q split at %d: %d bytes reached cvt", seq, k, n)
			}
			if x, y := s.emu.CursorPosition().X, s.emu.CursorPosition().Y; x != 2 || s.emu.CellAt(0, y).Content != "a" || s.emu.CellAt(1, y).Content != "b" {
				t.Fatalf("%.8q split at %d: the text after it is not at the start of the row", seq, k)
			}
		}
		emu := reflect.ValueOf(s.emu).Elem()
		for _, f := range []string{"title", "iconName", "cwd"} {
			if v := emu.FieldByName(f).String(); v != "" {
				t.Errorf("%.8q: cvt kept %s %.12q", seq, f, v)
			}
		}
		s.Close()
	}
}

// A link split anywhere reaches cvt whole, so it can be put back.
func TestLinksReachTheEmulator(t *testing.T) {
	seq := "\x1b]8;id=1;https://example.com/x\x07hi\x1b]8;;\x1b\\!"
	ref := cvt.NewEmulator(20, 2)
	defer ref.Close()
	ref.Write([]byte(seq))
	if ref.CellAt(0, 0).Link.URL == "" {
		t.Fatal("plain cvt kept no link")
	}
	for k := 0; k <= len(seq); k++ {
		s := New(20, 2)
		s.Write([]byte(seq[:k]))
		s.Sync()
		s.Write([]byte(seq[k:]))
		s.Sync()
		for x := range 3 {
			if got, want := s.emu.CellAt(x, 0).Link, ref.CellAt(x, 0).Link; got != want {
				t.Fatalf("split at %d: cell %d links %v, want %v", k, x, got, want)
			}
		}
		s.Close()
	}
}

func TestSkipMargins(t *testing.T) {
	skips := func(s *Screen, before string) bool {
		s.Write([]byte(before))
		s.Sync()
		fed := s.fed
		f := flood(100)
		s.Write(f)
		s.Sync()
		return s.fed-fed < len(f)
	}
	for _, c := range []struct {
		name   string
		before string
		want   bool
	}{
		{"whole", "", true},
		{"scroll region", "\x1b[2;10r", false},
		{"region reset", "\x1b[2;10r\x1b[r", true},
		{"region to the bottom", "\x1b[1;24r", true},
		{"region past the bottom", "\x1b[1;999r", true},
		{"region ignored", "\x1b[5;2r", true},
		{"side margins", "\x1b[?69h\x1b[2;10s", false},
		{"side margins, region reset", "\x1b[?69h\x1b[2;10s\x1b[;r", false},
		{"region reset, then side margins", "\x1b[2;10r\x1b[r\x1b[?69h\x1b[2;10s", false},
		{"after RIS", "\x1b[2;10r\x1bc", true},
		{"region on the other screen", "\x1b[?1049h\x1b[2;10r\x1b[?1049l", true},
		{"region on this alternate screen", "\x1b[?1049h\x1b[2;10r", false},
	} {
		s := New(80, 24)
		if got := skips(s, c.before); got != c.want {
			t.Errorf("%s: skipped %t, want %t", c.name, got, c.want)
		}
		s.Close()
	}

	s := New(80, 24)
	defer s.Close()
	s.Write([]byte("\x1b[2;10r"))
	s.Resize(80, 30)
	if !skips(s, "") {
		t.Error("no skip after a resize")
	}
}

// bytes is a session's choices, one byte at a time.
type bytesSource []byte

func (s *bytesSource) next() int {
	if len(*s) == 0 {
		return 0
	}
	c := (*s)[0]
	*s = (*s)[1:]
	return int(c)
}

// skipToken is one piece of a session: mostly floods and colours, with every sequence that
// bears on the skip mixed in.
func skipToken(s *bytesSource, cols, rows int) string {
	pick := func(xs ...string) string { return xs[s.next()%len(xs)] }
	switch s.next() % 24 {
	case 0, 1, 2, 3, 4, 5:
		var b strings.Builder
		for range 1 + s.next()%(4*rows) {
			for range s.next() % (2 * cols) {
				switch s.next() % 12 {
				case 0:
					b.WriteString("\t")
				case 1:
					b.WriteString("\b")
				case 2:
					b.WriteString(pick("\x1b[31m", "\x1b[0m", "\x1b[m", "\x1b[1;44m"))
				default:
					b.WriteByte(byte(0x21 + s.next()%94))
				}
			}
			b.WriteString(pick("\r\n", "\r\n", "\r\n", "\n", "\r"))
		}
		return b.String()
	case 6, 7:
		return "\x1b[" + pick("", "0", "1", "31", "41", "48;5;201", "38:2:1:2:3", ";", "7", "4:3",
			"3;", ";;", "999999", strings.Repeat("1;", 40)+"2") + "m"
	case 8:
		return pick("\x1b[r", "\x1b[2;4r", fmt.Sprintf("\x1b[1;%dr", rows), "\x1b[;r", "\x1b[5;2r",
			"\x1b[1;999r", "\x1b[2r", "\x1b[0;0r", fmt.Sprintf("\x1b[2;%dr", rows))
	case 9:
		return pick("\x1b[?69h", "\x1b[?69l", "\x1b[2;10s", "\x1b[s", "\x1b[u")
	case 10:
		return pick("\x1b[?1049h", "\x1b[?1049l", "\x1b[?47h", "\x1b[?47l", "\x1b[?1047h", "\x1b[?1047l")
	case 11:
		return pick("\x1b[?6h", "\x1b[?6l", "\x1b[?7l", "\x1b[?7h", "\x1b[20h", "\x1b[20l", "\x1b[4h", "\x1b[4l")
	case 12:
		return pick("\x1bc", "\x1b[!p", "\x1b[3b", "\x1b7", "\x1b8")
	case 13:
		return pick("\x1b(0", "\x1b(B", "\x0e", "\x0f", "\x1bN", "\x1bO", "\x1b)0", "\x1b*0")
	case 14:
		return pick("\x1bH", "\x1b[g", "\x1b[3g")
	case 15:
		return pick("é", "猫", "é", "👍", "\xe7\x8c", "\xff", "\xc2\x9b", "\x9b1m", "\x9b")
	case 16:
		return pick("\x1b]0;title\x07", "\x1b]8;;http://x\x1b\\", "\x1b]8;;\x1b\\", "\x1bP1$qm\x1b\\", "\x1b[3\x18", "\x1b]0;t")
	case 17:
		return fmt.Sprintf("\x1b[%d;%dH", s.next()%(rows+2), s.next()%(cols+2))
	case 18:
		return pick("\x1b[A", "\x1b[2J", "\x1b[K", "\x1b[L", "\x1b[M", "\x1b[S", "\x1b[T", "\x1bD", "\x1bM", "\x1bE")
	default:
		return pick("ab", "\r\n", "\n", "x\r", "\x1b[1m")
	}
}

// skipSession plays a session read from data into a Screen and into plain cvt fed the same
// batches, and fails at the first difference a read could see.
func skipSession(t *testing.T, data []byte) {
	t.Helper()
	s := bytesSource(data)
	cols, rows := 8+s.next()%13, 3+s.next()%6
	sh := New(cols, rows)
	defer sh.Close()
	sh.maxPending = 16 + s.next()%512
	ref := cvt.NewEmulator(cols, rows)
	ref.SetScrollbackSize(1)
	re := relearn(ref)
	restoreOnCSIu(ref)
	noWrapLeftOnAltExit(ref)
	go io.Copy(io.Discard, ref)
	defer ref.Close()

	var batch []byte
	catchUp := func() {
		if len(batch) > 0 {
			ref.Write(batch)
			batch = batch[:0]
		}
	}
	read := func(at string) {
		t.Helper()
		sh.Sync()
		catchUp()
		sameScreen(t, sh.emu, ref, at)
	}
	for step := 0; len(s) > 0; step++ {
		switch s.next() % 12 {
		case 0:
			read(fmt.Sprint("read ", step))
		case 1:
			cols, rows = 4+s.next()%17, 2+s.next()%7
			sh.Resize(cols, rows)
			catchUp()
			ref.Resize(cols, rows)
			re.resize()
		default:
			tok := []byte(skipToken(&s, cols, rows))
			for len(tok) > 0 {
				n := 1 + s.next()%len(tok)
				sh.Write(tok[:n])
				batch = append(batch, tok[:n]...)
				if sh.Pending() == 0 {
					catchUp()
				}
				tok = tok[n:]
			}
		}
		if t.Failed() {
			return
		}
	}
	read("end")
	// Hidden state shows in cells once written on: the last character and the pen (CSI b),
	// a pending wrap, tab stops, the saved cursor, the margins (line feeds), origin mode and
	// the character set (an absolute move, then a line-drawing character).
	probe := "\x1b[3bZ\t\x1b8" + strings.Repeat("\n", rows) + "\x1b[2;2Hqé"
	sh.Write([]byte(probe))
	batch = append(batch, probe...)
	read("probe")
}

// sameScreen fails if a and b differ in anything a read of the shadow could see.
func sameScreen(t *testing.T, a, b *cvt.Emulator, at string) {
	t.Helper()
	if a.Width() != b.Width() || a.Height() != b.Height() {
		t.Fatalf("%s: size %dx%d, want %dx%d", at, a.Width(), a.Height(), b.Width(), b.Height())
	}
	if a.IsAltScreen() != b.IsAltScreen() {
		t.Fatalf("%s: alternate screen %t, want %t", at, a.IsAltScreen(), b.IsAltScreen())
	}
	if p, q := a.CursorPosition(), b.CursorPosition(); p != q {
		t.Fatalf("%s: cursor %v, want %v", at, p, q)
	}
	for y := range a.Height() {
		for x := range a.Width() {
			c, d := a.CellAt(x, y), b.CellAt(x, y)
			if (c == nil) != (d == nil) || c != nil && !c.Equal(d) {
				t.Fatalf("%s: cell %d,%d is %+v, want %+v", at, x, y, c, d)
			}
		}
	}
}

func TestSkipSessions(t *testing.T) {
	for seed := range 2000 {
		r := rand.New(rand.NewPCG(uint64(seed), 1))
		data := make([]byte, 200+r.IntN(1200))
		for i := range data {
			data[i] = byte(r.Uint32())
		}
		t.Run(fmt.Sprint(seed), func(t *testing.T) { skipSession(t, data) })
		if t.Failed() {
			return
		}
	}
}

func FuzzSkip(f *testing.F) {
	f.Add([]byte("\x00\x00\x00\x00\x05\x09"))
	f.Add([]byte(strings.Repeat("\x01\x07\x30", 200)))
	f.Fuzz(func(t *testing.T, data []byte) { skipSession(t, data) })
}
