package screen

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
)

// mask is the shadow's mask without its header line.
func mask(t *testing.T, s *Screen) string {
	t.Helper()
	var b bytes.Buffer
	if err := s.WriteMask(&b); err != nil {
		t.Fatal(err)
	}
	_, rows, _ := strings.Cut(b.String(), "\n")
	return rows
}

func TestKinds(t *testing.T) {
	for _, tc := range []struct {
		name, out, want string
	}{
		{"plain text", "hi there\r\n", "##.#####..\n@.........\n"},
		{"cursor after text", "abc", "###@......\n..........\n"},
		{"clear", "hello\r\n\x1b[2J\x1b[H", "@.........\n..........\n"},
		{"background shows", "\x1b[41m  \x1b[m", "##@.......\n..........\n"},
		{"reverse shows", "\x1b[7m \x1b[m", "#@........\n..........\n"},
		{"underline shows", "\x1b[4m \x1b[m", "#@........\n..........\n"},
		{"coloured space is blank", "\x1b[31m \x1b[m", ".@........\n..........\n"},
		{"wide character fills two cells", "猫", "##@.......\n..........\n"},
		{"absolute move", "\x1b[2;5Hx", "..........\n....#@....\n"},
		{"emoji makes the rest of its row unsure", "a\U0001F44Db", "#???@?????\n..........\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(10, 2)
			defer s.Close()
			s.Write([]byte(tc.out))
			if got := mask(t, s); got != tc.want {
				t.Errorf("mask\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// Queries the emulator answers must not block it: the real terminal answers the child.
func TestQueriesDoNotBlock(t *testing.T) {
	s := New(10, 2)
	defer s.Close()
	done := make(chan struct{})
	go func() {
		for range 1000 {
			s.Write([]byte("\x1b[c\x1b[?1049$p"))
			s.Sync()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("writing queries blocked")
	}
}

// Nothing that scrolls off the top is kept.
func TestNoScrollback(t *testing.T) {
	s := New(10, 2)
	defer s.Close()
	s.Write([]byte("one\r\ntwo\r\nthree\r\nfour\r\n"))
	s.Sync()
	if n := s.emu.ScrollbackLen(); n != 0 {
		t.Fatalf("%d lines kept in scrollback", n)
	}
}

func TestResize(t *testing.T) {
	s := New(10, 2)
	defer s.Close()
	s.Resize(20, 5)
	if cols, rows := s.Size(); cols != 20 || rows != 5 {
		t.Fatalf("size %dx%d, want 20x5", cols, rows)
	}
}

// BenchmarkWrite feeds streams in 1 KB chunks, as the relay reads them, and reads the shadow
// once at the end.
func BenchmarkWrite(b *testing.B) {
	var seq []byte
	for i := 1; i <= 200000; i++ {
		seq = strconv.AppendInt(seq, int64(i), 10)
		seq = append(seq, '\r', '\n')
	}
	var repaint strings.Builder
	for f := range 400 {
		for y := range 40 {
			fmt.Fprintf(&repaint, "\x1b[%d;1H%3d frame %d some text that fills a line of a full-screen app\x1b[K", y+1, y, f)
		}
	}
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"seq", seq},
		{"colour", []byte(strings.Repeat("drwxr-xr-x  5 user staff  160 Dec  9 \x1b[1;34mdir\x1b[0m\r\n", 20000))},
		{"repaint", []byte(repaint.String())},
	} {
		for _, size := range [][2]int{{120, 40}, {300, 90}} {
			b.Run(fmt.Sprintf("%s/%dx%d", c.name, size[0], size[1]), func(b *testing.B) {
				s := New(size[0], size[1])
				defer s.Close()
				b.SetBytes(int64(len(c.data)))
				for b.Loop() {
					for d := c.data; len(d) > 0; {
						n := min(len(d), 1<<10)
						s.Write(d[:n])
						d = d[n:]
					}
					s.Cursor()
				}
			})
		}
	}
}

// row is what At says of each cell of row 0: B blank, T text, U unsure.
func row(s *Screen) string {
	cols, _ := s.Size()
	var b strings.Builder
	for x := range cols {
		b.WriteByte("BTU"[s.At(x, 0)])
	}
	return b.String()
}

func TestSure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		writes []string // each played onto the shadow on its own
		want   string
	}{
		{"ASCII", []string{"ab c"}, "TTBTBBBBBB"},
		{"box drawing", []string{"\u2500\u2502\u250c"}, "TTTBBBBBBB"},
		{"private-use glyph", []string{"\ue0b0>"}, "TTBBBBBBBB"},
		{"CJK, both halves", []string{"\u732bx"}, "TTTBBBBBBB"},
		{"emoji", []string{"a\U0001F44Db"}, "TUUUUUUUUU"},
		{"joined emoji", []string{"a\U0001F468\u200d\U0001F469b"}, "TUUUUUUUUU"},
		{"decomposed accent in one write", []string{"abe\u0301c"}, "TTUUUUUUUU"},
		{"decomposed accent split across writes", []string{"abe", "\u0301"}, "TUUUUUUUUU"},
		{"replacement character", []string{"a\ufffdb"}, "TUUUUUUUUU"},
		{"wide character ending in the last column", []string{"xxxxxxxx\u732b"}, "TTTTTTTTUU"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(10, 2)
			defer s.Close()
			for _, w := range tc.writes {
				s.Write([]byte(w))
				s.Sync()
			}
			if got := row(s); got != tc.want {
				t.Errorf("row 0 is %s, want %s", got, tc.want)
			}
		})
	}
}

// AppendRestore puts a cell back as the shadow holds it, even over something else drawn there:
// played onto an emulator that saw the same output and then a stray Z in that cell, it makes
// the row the same again.
func TestAppendRestore(t *testing.T) {
	for _, tc := range []struct {
		name, out string
		x         int
	}{
		{"plain", "abc", 1},
		{"styled", "\x1b[1;4:3;38;5;208;48;2;10;20;30;58;2;1;2;3mS\x1b[m", 0},
		{"basic colours", "\x1b[31;102mS\x1b[m", 0},
		{"linked", "\x1b]8;id=a;http://x\x07L\x1b]8;;\x07", 0},
		{"wide, left half", "\u732b", 0},
		{"wide, right half", "\u732b", 1},
		{"blank", "a b", 1},
		{"blank inside a link", "\x1b]8;;http://x\x07a b\x1b]8;;\x07", 1},
		{"coloured space", "\x1b[31m \x1b[m", 0},
		{"background space", "\x1b[41m \x1b[m", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(10, 2)
			defer s.Close()
			term := cvt.NewEmulator(10, 2)
			go io.Copy(io.Discard, term)
			defer term.Close()
			s.Write([]byte(tc.out))
			term.Write([]byte(tc.out))
			term.Write([]byte(fmt.Sprintf("\x1b7\x1b[1;%dH\x1b[45;4mZ\x1b8", tc.x+1)))
			restore := s.AppendRestore(nil, tc.x, 0)
			term.Write([]byte("\x1b7"))
			term.Write(restore)
			term.Write([]byte("\x1b[m\x1b8"))
			for x := range 10 {
				want, got := s.emu.CellAt(x, 0), term.CellAt(x, 0)
				if kind(want) == Blank && kind(got) == Blank && want.Link == got.Link {
					continue
				}
				if !want.Equal(got) {
					t.Fatalf("cell %d after %q: %+v, want %+v", x, restore, *got, *want)
				}
			}
		})
	}
}

func TestAppendRestoreBytes(t *testing.T) {
	s := New(10, 2)
	defer s.Close()
	s.Write([]byte("a b\u732b"))
	if got, want := string(s.AppendRestore(nil, 1, 0)), "\x1b[1;2H\x1b[m\x1b[X"; got != want {
		t.Errorf("a blank is put back with %q, want %q", got, want)
	}
	if l, r := s.AppendRestore(nil, 3, 0), s.AppendRestore(nil, 4, 0); !bytes.Equal(l, r) {
		t.Errorf("the halves of a wide character are put back differently: %q and %q", l, r)
	}
	if got := s.AppendRestore([]byte("x"), 20, 0); string(got) != "x" {
		t.Errorf("outside the screen: %q", got)
	}
}

// cvt has no CSI u, so the shadow adds it.
func TestCSIu(t *testing.T) {
	for _, tc := range []struct {
		name, out string
		x, y      int
	}{
		{"restores", "\x1b[2;5H\x1b[s\x1b[1;1Hx\x1b[u", 4, 1},
		{"after ESC 7, which shares its slot", "\x1b[3;2H\x1b7\x1b[1;1H\x1b[u", 1, 2},
		{"with parameters it is something else", "\x1b[2;5H\x1b[s\x1b[1;1H\x1b[2u", 0, 0},
		{"kitty keyboard is something else", "\x1b[2;5H\x1b[s\x1b[1;1H\x1b[>1u", 0, 0},
		{"text after it", "\x1b[2;5H\x1b[s\x1b[1;1H\x1b[uab", 6, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(10, 3)
			defer s.Close()
			s.Write([]byte(tc.out))
			if x, y := s.Cursor(); x != tc.x || y != tc.y {
				t.Fatalf("cursor %d,%d, want %d,%d", x, y, tc.x, tc.y)
			}
		})
	}
}

// cvt keeps a wrap waiting on the alternate screen after leaving it, so the shadow clears it.
func TestNoWrapLeftOnAltExit(t *testing.T) {
	for _, mode := range []string{"1049", "1047"} {
		s := New(10, 3)
		s.Write([]byte("\x1b[2;3H\x1b[?" + mode + "h\x1b[1;9Hab\x1b[?" + mode + "lx"))
		if x, y := s.Cursor(); x != 3 || y != 1 {
			t.Errorf("?%s: cursor %d,%d after leaving, want 3,1", mode, x, y)
		}
		s.Close()
	}
}
