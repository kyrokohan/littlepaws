package screen

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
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

func TestAltScreen(t *testing.T) {
	s := New(10, 2)
	defer s.Close()
	s.Write([]byte("shell"))
	s.Write([]byte("\x1b[?1049h"))
	if !s.AltScreen() {
		t.Fatal("alternate screen not seen")
	}
	s.Write([]byte("\x1b[?1049l"))
	if s.AltScreen() {
		t.Fatal("alternate screen still on")
	}
	if s.At(0, 0) != Text {
		t.Fatal("main screen lost its text")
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
