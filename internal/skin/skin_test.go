package skin

import (
	"cmp"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"glonk.dev/bitmap"
	"glonk.dev/engine"
)

var update = flag.Bool("update", false, "rewrite testdata/frames.golden")

// skins are the skins that ship, by the name the tests give them.
var skins = []struct {
	name string
	s    *Skin
}{{"cat", Cat}, {"cat4", Cat4}}

// fixed holds the xterm-256 colours no theme changes, 16 to 255.
var fixed = func() map[engine.Color]bool {
	m := map[engine.Color]bool{}
	for i := 16; i < 256; i++ {
		m[engine.Palette(uint8(i))] = true
	}
	return m
}()

func TestRead(t *testing.T) {
	pal := palette{'a': 100, 'b': 200, 't': 7}
	t.Run("letters become their colours", func(t *testing.T) {
		b, err := read("\n\t\tab.\n\t\t..b\n", 3, 2, &pal)
		if err != nil {
			t.Fatal(err)
		}
		want := [2][3]engine.Color{
			{engine.Palette(100), engine.Palette(200), {}},
			{{}, {}, engine.Palette(200)},
		}
		for y := range 2 {
			for x := range 3 {
				if got := b.At(x, y); got != want[y][x] {
					t.Errorf("pixel (%d, %d) is %v, want %v", x, y, got, want[y][x])
				}
			}
		}
	})
	for _, tc := range []struct{ name, art string }{
		{"a short line", "ab.\n.b"},
		{"a long line", "ab.\n.b.a"},
		{"a missing row", "ab."},
		{"a row too many", "ab.\n..b\n..."},
		{"an unknown letter", "ab.\n.x."},
		{"a letter past ASCII", "ab.\n.é"},
		{"a theme colour", "ab.\n.t."},
	} {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			if _, err := read(tc.art, 3, 2, &pal); err == nil {
				t.Errorf("read %q: no error", tc.art)
			}
		})
	}
}

func TestFrames(t *testing.T) {
	for _, sk := range skins {
		s := sk.s
		t.Run(sk.name, func(t *testing.T) {
			if s.H%2 != 0 {
				t.Errorf("H is %d half rows, not whole rows", s.H)
			}
			if s.FootL+s.FootR != s.W || s.FootL >= s.FootR {
				t.Errorf("feet on columns %d to %d of %d are not centred", s.FootL, s.FootR, s.W)
			}
			for p := range NumPoses {
				if s.Len(p) == 0 {
					t.Errorf("no %v frame", p)
				}
				for i := range s.Len(p) {
					b := s.Frame(p, i, false)
					if b.Width() != s.W || b.Height() != s.H {
						t.Errorf("%v %d is %d by %d, want %d by %d", p, i+1, b.Width(), b.Height(), s.W, s.H)
					}
					for y := range s.H {
						for x := range s.W {
							if c := b.At(x, y); !c.IsDefault() && !fixed[c] {
								t.Errorf("%v %d: pixel (%d, %d) is %v, not a fixed colour", p, i+1, x, y, c)
							}
						}
					}
					if p != Jump && p != Fall && !onFeet(b, s) {
						t.Errorf("%v %d does not stand: nothing on its bottom row over its feet", p, i+1)
					}
				}
			}
		})
	}
}

// onFeet reports whether b has a pixel on its bottom row over s's feet.
func onFeet(b *bitmap.Bitmap, s *Skin) bool {
	for x := s.FootL; x < s.FootR; x++ {
		if !b.At(x, s.H-1).IsDefault() {
			return true
		}
	}
	return false
}

func TestMirror(t *testing.T) {
	for _, sk := range skins {
		s := sk.s
		for p := range NumPoses {
			for i := range s.Len(p) {
				right, left := s.Frame(p, i, false), s.Frame(p, i, true)
				for y := range s.H {
					for x := range s.W {
						if left.At(x, y) != right.At(s.W-1-x, y) {
							t.Fatalf("%s %v %d: facing left is not facing right flipped, at (%d, %d)", sk.name, p, i+1, x, y)
						}
					}
				}
			}
		}
	}
}

func TestFrameWraps(t *testing.T) {
	if Cat.Frame(Walk, 2, false) != Cat.Frame(Walk, 0, false) || Cat.Frame(Walk, -1, false) != Cat.Frame(Walk, 1, false) {
		t.Error("walk's frame index does not wrap")
	}
	idleOnly := build(1, 2, 0, 1, palette{'a': 100}, [NumPoses][]string{Idle: {"a a"}})
	if idleOnly.Frame(Jump, 0, false) != nil || Cat.Frame(NumPoses, 0, false) != nil {
		t.Error("a pose the skin does not draw has a frame")
	}
}

// Every frame, as glonk composes it into half blocks and pixel by pixel in its palette's letters,
// against testdata/frames.golden. The half blocks alone miss a colour change inside a cell.
func TestGolden(t *testing.T) {
	letter := map[engine.Color]byte{}
	for c, n := range catPalette {
		if n != 0 {
			letter[engine.Palette(n)] = byte(c)
		}
	}
	var b strings.Builder
	for _, sk := range skins {
		s := sk.s
		fb, err := engine.NewFrameBuffer(s.W, s.H/2)
		if err != nil {
			t.Fatal(err)
		}
		for p := range NumPoses {
			for i := range s.Len(p) {
				fb.Clear()
				c := fb.Canvas()
				c.Seamless = false // glonk turns it on under Terminal.app
				s.Frame(p, i, false).Draw(c, 0, 0)
				c.Compose()
				fmt.Fprintf(&b, "%s %v %d\n%s\n", sk.name, p, i+1, fb)
				for y := range s.H {
					for x := range s.W {
						l := byte('.')
						if c := s.Frame(p, i, false).At(x, y); !c.IsDefault() {
							l = cmp.Or(letter[c], '?')
						}
						b.WriteByte(l)
					}
					b.WriteByte('\n')
				}
				b.WriteByte('\n')
			}
		}
	}
	path := filepath.Join("testdata", "frames.golden")
	if *update {
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.String(); got != string(want) {
		t.Errorf("frames differ from %s; run with -update if the change is meant:\n%s", path, got)
	}
}
