package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"glonk.dev/engine"

	"github.com/kyrokohan/littlepaws/internal/pet"
	"github.com/kyrokohan/littlepaws/internal/screen"
	"github.com/kyrokohan/littlepaws/internal/skin"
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

// appendCell writes a cell's palette colours as xterm-256 codes, from a reset, and none for the
// terminal's own colours.
func TestAppendCell(t *testing.T) {
	for _, tc := range []struct {
		c    engine.Cell
		want string
	}{
		{engine.Cell{Character: ' '}, "\x1b[0m "},
		{engine.Cell{Character: ' ', Background: engine.Palette(215)}, "\x1b[0;48;5;215m "},
		{engine.Cell{Character: '▀', Foreground: engine.Palette(16)}, "\x1b[0;38;5;16m▀"},
		{engine.Cell{Character: '▀', Foreground: engine.Palette(255), Background: engine.Palette(0)}, "\x1b[0;38;5;255;48;5;0m▀"},
	} {
		if got := string(appendCell(nil, tc.c)); got != tc.want {
			t.Errorf("appendCell(%+v) = %q, want %q", tc.c, got, tc.want)
		}
	}
}

// -poses shows every frame of every skin once, in order, under its label.
func TestPosesNamesEveryFrame(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	var b bytes.Buffer
	if err := writePoses(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.ContainsAny(out, "▀▄") {
		t.Error("no half blocks outside Terminal.app")
	}
	rest := out
	for _, sh := range sheets {
		want := []string{sh.name + ":"}
		for p := range skin.NumPoses {
			n := sh.s.Len(p)
			for i := range n {
				label := p.String()
				if n > 1 {
					label = fmt.Sprintf("%v %d", p, i+1)
				}
				want = append(want, label)
			}
		}
		for _, w := range want {
			i := strings.Index(rest, w)
			if i < 0 {
				t.Fatalf("%q missing, or out of order, in:\n%s", w, out)
			}
			rest = rest[i+len(w):]
		}
	}
	if got, want := strings.Count(out, "sleep"), len(sheets); got != want {
		t.Errorf("sleep shows %d times, want %d", got, want)
	}
}

// Under Terminal.app glonk draws whole cells, and so does -poses.
func TestPosesInTerminalApp(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "Apple_Terminal")
	var b bytes.Buffer
	if err := writePoses(&b); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(b.String(), "▀▄") {
		t.Error("half blocks under Terminal.app")
	}
}

// -size n gives a cat n rows tall.
func TestSizes(t *testing.T) {
	for n, s := range sizes {
		if s.H != 2*n {
			t.Errorf("-size %d gives a cat %d half rows tall", n, s.H)
		}
	}
}
