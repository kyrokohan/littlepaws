package screen

import (
	"strings"
	"testing"
)

// A listed word is reported once when it newly shows on the main screen, at its cell: not again
// while it stays or scrolls, not on the cursor's row until the line ends, not on the alternate
// screen, and at its own column after a wide character.
func TestWord(t *testing.T) {
	s := New(30, 8)
	defer s.Close()
	for _, tc := range []struct {
		name    string
		out     string
		n, x, y int
	}{
		{"nothing yet", "", 0, 0, 0},
		{"a line with a word", "$ make\r\nbuild error: x\r\n$ ", 1, 6, 1},
		{"again, no output", "", 0, 0, 0},
		{"more output, the same words", "\r\n1\r\n2\r\n3\r\n4\r\n5\r\n$ ", 0, 0, 0},
		{"in upper case, inside a word", "PANICKED\r\n$ ", 3, 2, 6},
		{"typed on the cursor's row", "echo fish", 0, 0, 0},
		{"the line ends", "\r\nfish\r\n$ ", 6, 0, 6},
		{"the alternate screen", "\x1b[?1049hmouse mouse\r\n\r\n", 0, 0, 0},
		{"back from it", "\x1b[?1049l", 0, 0, 0},
		{"after a wide character", "\x1b[2J\x1b[H猫 bird\r\n$ ", 5, 3, 0},
		{"two new words: the first listed", "bird fail\r\n$ ", 2, 7, 1},
	} {
		s.Write([]byte(tc.out))
		if n, x, y := s.Word(); n != tc.n || (n != 0 && (x != tc.x || y != tc.y)) {
			t.Errorf("%s: word %d at %d,%d, want %d at %d,%d", tc.name, n, x, y, tc.n, tc.x, tc.y)
		}
	}
}

// BenchmarkWord compares a full screen after output.
func BenchmarkWord(b *testing.B) {
	s := New(120, 40)
	defer s.Close()
	s.Write([]byte(strings.Repeat("drwxr-xr-x  5 user  staff   160 Dec 13 09:41 internal\r\n", 40)))
	for b.Loop() {
		s.Write([]byte("x"))
		s.Word()
	}
}
