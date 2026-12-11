// Package skin holds what pets look like: frames of pixels by pose, made from text in the source.
//
// A frame is W columns by H half rows, so a cell holds two pixels, one above the other. Like the
// pets, a skin holds no text: its art is constant text turned into pixels before main runs.
package skin

import (
	"fmt"
	"strings"

	"glonk.dev/bitmap"
	"glonk.dev/engine"
)

// Pose is what a pet is doing, which picks its frames.
type Pose uint8

// The poses, in the order a contact sheet shows them.
const (
	Idle Pose = iota
	Walk
	Jump
	Fall
	Land // also the crouch before a jump
	Sit
	Sleep
	Startled
	NumPoses
)

var poseNames = [NumPoses]string{"idle", "walk", "jump", "fall", "land", "sit", "sleep", "startled"}

// String names the pose, as a contact sheet labels it.
func (p Pose) String() string {
	if p < NumPoses {
		return poseNames[p]
	}
	return fmt.Sprintf("Pose(%d)", uint8(p))
}

// Skin is a set of frames, all W columns by H half rows, its feet on columns FootL up to, not
// including, FootR of the bottom edge. The feet are centred, so a frame facing left stands on the
// same columns as the one facing right.
type Skin struct {
	W, H         int
	FootL, FootR int
	frames       [NumPoses][2][]*bitmap.Bitmap // by pose, then facing right or left
}

// Len is how many frames pose p has: 0 when the skin does not draw it.
func (s *Skin) Len(p Pose) int {
	if p >= NumPoses {
		return 0
	}
	return len(s.frames[p][0])
}

// Frame is frame i of pose p, facing left or right, with i wrapping round the pose's frames. It
// is nil when the skin does not draw p.
func (s *Skin) Frame(p Pose, i int, left bool) *bitmap.Bitmap {
	n := s.Len(p)
	if n == 0 {
		return nil
	}
	side := 0
	if left {
		side = 1
	}
	return s.frames[p][side][(i%n+n)%n]
}

// palette maps an art letter to its xterm-256 colour; 0 means the letter is not a colour.
type palette [128]uint8

// read turns art into a w by h picture: each line a half row, each letter a pixel in pal's
// colour, '.' see-through. Leading space on a line is ignored, so art can be indented.
func read(art string, w, h int, pal *palette) (*bitmap.Bitmap, error) {
	rows := strings.Fields(art)
	if len(rows) != h {
		return nil, fmt.Errorf("%d rows, want %d", len(rows), h)
	}
	b := bitmap.New(w, h)
	for y, row := range rows {
		if len(row) != w {
			return nil, fmt.Errorf("row %d is %d wide, want %d", y, len(row), w)
		}
		for x := range w {
			c := row[x]
			if c == '.' {
				continue
			}
			if c >= 128 || pal[c] == 0 {
				return nil, fmt.Errorf("row %d: %q is no colour", y, c)
			}
			// 0 to 15 are the theme's to change, and a pet must look the same everywhere.
			if pal[c] < 16 {
				return nil, fmt.Errorf("row %d: %q is theme colour %d", y, c, pal[c])
			}
			b.Set(x, y, engine.Palette(pal[c]))
		}
	}
	return b, nil
}

// build makes a skin from its art, one string per frame by pose, and panics on bad art: every
// skin is built before main runs, so a test run finds it.
func build(w, h, footL, footR int, pal palette, art [NumPoses][]string) *Skin {
	s := &Skin{W: w, H: h, FootL: footL, FootR: footR}
	for p, frames := range art {
		for i, a := range frames {
			b, err := read(a, w, h, &pal)
			if err != nil {
				panic(fmt.Sprintf("skin: %v frame %d: %v", Pose(p), i+1, err))
			}
			s.frames[p][0] = append(s.frames[p][0], b)
			s.frames[p][1] = append(s.frames[p][1], b.Mirrored())
		}
	}
	return s
}
