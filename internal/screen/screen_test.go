package screen

import (
	"bytes"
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

func BenchmarkWrite(b *testing.B) {
	line := []byte("drwxr-xr-x  12 user  staff   384 Dec  9 11:06 \x1b[1;34mlittlepaws\x1b[0m and some more text\r\n")
	chunk := bytes.Repeat(line, 32<<10/len(line))
	s := New(120, 40)
	defer s.Close()
	b.SetBytes(int64(len(chunk)))
	for b.Loop() {
		s.Write(chunk)
	}
}
