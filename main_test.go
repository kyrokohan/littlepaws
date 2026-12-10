package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/kyrokohan/littlepaws/internal/pet"
	"github.com/kyrokohan/littlepaws/internal/screen"
)

// look gives pets what -debug-grid shows, cell for cell, with the cursor, and reuses its memory.
func TestLookMatchesTheMask(t *testing.T) {
	s := screen.New(12, 4)
	defer s.Close()
	var (
		tr    pet.Terrain
		kinds []screen.Kind
	)
	for _, out := range []string{
		"hi there\r\n\x1b[41m  \x1b[m a\U0001F44Db\r\nabc",
		"\x1b[2J\x1b[H猫x\r\n\r\n\x1b[4;3Hzz",
	} {
		s.Write([]byte(out))
		tr, kinds = look(s, tr, kinds)
		var mask bytes.Buffer
		if err := s.WriteMask(&mask); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(mask.String(), "\n"), "\n")
		var head string
		fmt.Sscanf(lines[0], "%s", &head)
		if want := fmt.Sprintf("%dx%d", tr.Cols, tr.Rows); head != want {
			t.Fatalf("after %q: mask is %s, terrain %s", out, head, want)
		}
		for y, row := range lines[1:] {
			for x, ch := range row {
				got := ".#?"[tr.At(x, y)]
				if x == tr.CursorX && y == tr.CursorY {
					got = '@'
				}
				if rune(got) != ch {
					t.Errorf("after %q: cell %d,%d is %c, the mask has %c", out, x, y, got, ch)
				}
			}
		}
	}
	if n := testing.AllocsPerRun(10, func() { tr, kinds = look(s, tr, kinds) }); n != 0 {
		t.Errorf("look allocates %v times a call", n)
	}
}
