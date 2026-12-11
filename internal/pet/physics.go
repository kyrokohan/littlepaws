// Package pet moves pets over the screen: where a pet may stand, how it walks, falls, lands and
// jumps, and what it chooses to do. It sees which cells are blank, text or unsure, never the text
// itself, and it reads no clock: time comes in as an argument.
package pet

import (
	"math"
	"slices"
	"time"
)

// Kind is what a cell of the terrain shows.
type Kind uint8

const (
	// Blank shows nothing.
	Blank Kind = iota
	// Text shows something: ground a pet may stand on.
	Text
	// Unsure may not be where the terminal has it: never ground, and never drawn on.
	Unsure
)

// Terrain is a copy of the screen as pets see it: a kind per cell and the cursor's cell.
type Terrain struct {
	Cols, Rows       int
	Cells            []Kind // row by row
	CursorX, CursorY int
}

// At is the kind of the cell at column x of row y; Blank outside the screen.
func (t Terrain) At(x, y int) Kind {
	if x < 0 || y < 0 || x >= t.Cols || y >= t.Rows || y*t.Cols+x >= len(t.Cells) {
		return Blank
	}
	return t.Cells[y*t.Cols+x]
}

// floor is the half row of the window's bottom edge.
func (t Terrain) floor() int { return 2 * t.Rows }

// Physics, first guesses to be tuned by eye.
const (
	gravity  = 120.0 // half rows a second, every second
	maxFall  = 100.0 // half rows a second
	jumpMin  = 0.3   // seconds, a jump in place
	jumpMax  = 0.9   // seconds, a jump of jumpFar cells or more
	jumpFar  = 60.0  // cells
	jumpLift = 3     // half rows the arc's top rises above the straight line, plus half the climb
	jumpUp   = 3     // how many times its own height a pet can jump up; down, any distance
)

// Pet is one pet's body and motion. Positions are whole columns across and half rows down, the
// pixels of a half-block character. It is a plain value: tests compare pets with ==.
type Pet struct {
	X, Y         int     // left column of its box; the half row its feet stand on, the box's bottom edge
	W, H         int     // columns wide, half rows tall
	FootL, FootR int     // its feet: columns FootL up to, not including, FootR of the box
	VX           float64 // its walk, columns a second; Step zeroes it when a step is refused
	Air          bool    // falling or jumping

	vy     float64 // falling speed, half rows a second
	fx, fy float64 // fractions of a column and of a half row carried to the next step
	jump   arc     // the jump under way, if its dur is not 0
}

// arc is a jump: a set path from one spot to another, over a fixed time.
type arc struct {
	x0, y0, x1, y1 int
	top            float64 // half rows above the straight line at its middle
	t, dur         float64 // seconds gone, and in all
}

// Box is a rectangle in columns and half rows: its top left and its size.
type Box struct{ X, Y, W, H int }

// Box is the rectangle p fills.
func (p Pet) Box() Box { return Box{X: p.X, Y: p.Y - p.H, W: p.W, H: p.H} }

// overlaps reports whether b and c share a cell.
func (b Box) overlaps(c Box) bool {
	return b.X < c.X+c.W && c.X < b.X+b.W && b.Y < c.Y+c.H && c.Y < b.Y+b.H
}

// lands reports whether p may come to rest with its box's left column at x and its feet on half
// row y: on the window's bottom edge, or on the top edge of a row where a foot column has text
// with a blank cell above it.
func (t Terrain) lands(p Pet, x, y int) bool {
	return t.ground(p, x, y, true)
}

// stays reports whether p, standing, keeps standing with its box's left column at x and its feet
// on half row y: on the bottom edge, or while a foot column has text under it. So text that
// scrolls runs under a standing pet.
func (t Terrain) stays(p Pet, x, y int) bool {
	return t.ground(p, x, y, false)
}

// ground is lands, or stays when blankAbove is false.
func (t Terrain) ground(p Pet, x, y int, blankAbove bool) bool {
	if y == t.floor() {
		return true
	}
	// Feet stand on a row's top edge, and the box never rests above the top row.
	if y%2 != 0 || y < p.H || y > t.floor() {
		return false
	}
	r := y / 2
	for c := x + p.FootL; c < x+p.FootR; c++ {
		if t.At(c, r) == Text && (!blankAbove || t.At(c, r-1) == Blank) {
			return true
		}
	}
	return false
}

// fits reports whether p's box, with its left column at x, is clear of the screen's edges: the
// last column is left alone, where a character leaves the cursor waiting to wrap.
func (t Terrain) fits(p Pet, x int) bool {
	return x >= 0 && x+p.W <= t.Cols-1
}

// free reports whether p's box at x, y overlaps none of taken.
func free(p Pet, x, y int, taken []Box) bool {
	return !slices.ContainsFunc(taken, Box{X: x, Y: y - p.H, W: p.W, H: p.H}.overlaps)
}

// Step moves p by dt over t, with the other pets' boxes in taken: it finishes a jump, falls, or
// walks at p.VX along the ground. A walk step that has nowhere to go sets VX to 0.
func Step(p Pet, t Terrain, taken []Box, dt time.Duration) Pet {
	s := dt.Seconds()
	p = clamp(p, t)
	if p.jump.dur > 0 {
		p.jump.t += s
		if p.jump.t < p.jump.dur {
			p.X, p.Y = p.jump.at()
			return p
		}
		s = p.jump.t - p.jump.dur
		p.X, p.Y, p.jump = p.jump.x1, p.jump.y1, arc{}
		if t.lands(p, p.X, p.Y) {
			p.Air, p.vy, p.fy = false, 0, 0
			return p
		}
	}
	if !p.Air && !t.stays(p, p.X, p.Y) {
		p.Air, p.VX, p.fx, p.vy, p.fy = true, 0, 0, 0, 0
	}
	if p.Air {
		return fall(p, t, s)
	}
	return walk(p, t, taken, s)
}

// clamp keeps p on a terrain that may have shrunk; a jump whose end is gone becomes a fall.
func clamp(p Pet, t Terrain) Pet {
	right := max(t.Cols-1-p.W, 0)
	p.X = min(max(p.X, 0), right)
	if p.Y > t.floor() {
		p.Y = t.floor()
	}
	if j := p.jump; j.dur > 0 && (j.x1 < 0 || j.x1 > right || j.y1 > t.floor()) {
		p.jump, p.Air, p.vy, p.fy = arc{}, true, 0, 0
	}
	return p
}

// fall moves p down for s seconds, half row by half row, so it stops on the first spot that
// lands however long s is.
func fall(p Pet, t Terrain, s float64) Pet {
	p.vy = min(p.vy+gravity*s, maxFall)
	p.fy += p.vy * s
	for ; p.fy >= 1; p.fy-- {
		p.Y++
		if t.lands(p, p.X, p.Y) {
			p.Air, p.vy, p.fy = false, 0, 0
			return p
		}
	}
	return p
}

// walk moves p at p.VX for s seconds, a column at a time, each step one row up, level or one row
// down, in that order. It never leaves the ground: a step with nowhere to go stops the walk.
func walk(p Pet, t Terrain, taken []Box, s float64) Pet {
	if p.VX == 0 {
		return p
	}
	p.fx += p.VX * s
	dir := 1
	if p.fx < 0 {
		dir = -1
	}
	for ; p.fx*float64(dir) >= 1; p.fx -= float64(dir) {
		x := p.X + dir
		y, ok := -1, false
		if t.fits(p, x) {
			switch {
			case t.lands(p, x, p.Y-2) && free(p, x, p.Y-2, taken):
				y, ok = p.Y-2, true
			case t.stays(p, x, p.Y) && free(p, x, p.Y, taken):
				y, ok = p.Y, true
			case t.lands(p, x, p.Y+2) && free(p, x, p.Y+2, taken):
				y, ok = p.Y+2, true
			}
		}
		if !ok {
			p.VX, p.fx = 0, 0
			return p
		}
		p.X, p.Y = x, y
	}
	return p
}

// Perch is the best spot on the screen for p to rest, with its box's left column at x and its
// feet on half row y, among those where it lands, it reaches and no other pet is. In order, it
// prefers: no unsure cell or the cursor's cell in its box, its box off the cursor's row, the
// fewest text cells covered, text rather than the bottom edge, and the nearest. ok is false when
// none fits.
func Perch(p Pet, t Terrain, taken []Box) (x, y int, ok bool) {
	var best [5]int
	for cy := p.H + p.H%2; cy <= t.floor(); cy += 2 {
		for cx := 0; t.fits(p, cx); cx++ {
			if !t.lands(p, cx, cy) || !reaches(p, cy) || !free(p, cx, cy, taken) {
				continue
			}
			rank := t.rank(p, cx, cy)
			if !ok || less(rank, best) {
				x, y, ok, best = cx, cy, true, rank
			}
		}
	}
	return x, y, ok
}

// rank scores p's box at x, y for Perch: lower is better, compared in order.
func (t Terrain) rank(p Pet, x, y int) [5]int {
	var bad, text int
	top, bottom := (y-p.H)/2, (y-1)/2
	for r := top; r <= bottom; r++ {
		for c := x; c < x+p.W; c++ {
			switch {
			case t.At(c, r) == Unsure || c == t.CursorX && r == t.CursorY:
				bad++
			case t.At(c, r) == Text:
				text++
			}
		}
	}
	onCursorRow := 0
	if t.CursorY >= top && t.CursorY <= bottom {
		onCursorRow = 1
	}
	onFloor := 0
	if y == t.floor() {
		onFloor = 1
	}
	dx, dy := x-p.X, y-p.Y
	return [5]int{bad, onCursorRow, text, onFloor, 4*dx*dx + dy*dy}
}

// less reports whether rank a comes before rank b.
func less(a, b [5]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// Jump starts p on an arc to the spot with its box's left column at x and its feet on half row y,
// passing in front of whatever is between. At the end it lands if the spot still holds it, and
// falls from there if not. A pet in the air cannot jump, nor to a spot out of its reach.
func Jump(p Pet, x, y int) Pet {
	if p.Air || !reaches(p, y) {
		return p
	}
	dx, dy := float64(x-p.X), float64(y-p.Y)
	d := math.Hypot(dx, dy/2)
	p.jump = arc{
		x0: p.X, y0: p.Y, x1: x, y1: y,
		top: math.Abs(dy)/2 + jumpLift,
		dur: jumpMin + (jumpMax-jumpMin)*min(d/jumpFar, 1),
	}
	p.Air, p.VX, p.fx = true, 0, 0
	return p
}

// reaches reports whether p, standing, can jump to a spot with its feet on half row y: up at most
// jumpUp times its own height, down any distance.
func reaches(p Pet, y int) bool { return p.Y-y <= jumpUp*p.H }

// at is where the arc is after j.t seconds: a straight line from start to end, lifted by a
// parabola that is j.top high at the middle and 0 at both ends.
func (j arc) at() (x, y int) {
	f := j.t / j.dur
	x = j.x0 + int(math.Round(float64(j.x1-j.x0)*f))
	y = j.y0 + int(math.Round(float64(j.y1-j.y0)*f-4*j.top*f*(1-f)))
	return x, y
}
