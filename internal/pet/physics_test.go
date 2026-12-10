package pet

import (
	"strings"
	"testing"
	"time"
)

// tick is the stand-in's frame time, the clock every test moves by.
const tick = time.Second / 12

// cat is the pet the tests use: the stand-in's size, 10 columns by 3 rows, its feet the middle 4.
func cat() Pet { return Pet{W: 10, H: 6, FootL: 3, FootR: 7} }

// m joins the rows of a map.
func m(rows ...string) string { return strings.Join(rows, "\n") }

// parse reads a map: '.' blank, '#' text, '?' unsure, '@' the cursor's cell (blank), and the
// pet's box as 'c' over blank or 'C' over text. The pet stands where its box is drawn; with no
// box it is above the top row, at column 2.
func parse(t *testing.T, s string) (Terrain, Pet) {
	t.Helper()
	rows := strings.Split(s, "\n")
	tr := Terrain{Cols: len(rows[0]), Rows: len(rows), CursorX: -1, CursorY: -1}
	p, seen := cat(), false
	p.X = 2
	for y, row := range rows {
		if len(row) != tr.Cols {
			t.Fatalf("row %d is %d wide, want %d", y, len(row), tr.Cols)
		}
		for x, ch := range row {
			k := Blank
			switch ch {
			case '#', 'C':
				k = Text
			case '?':
				k = Unsure
			case '@':
				tr.CursorX, tr.CursorY = x, y
			case '.', 'c':
			default:
				t.Fatalf("map has %q", ch)
			}
			if ch == 'c' || ch == 'C' {
				if !seen {
					p.X, seen = x, true
				}
				p.Y = 2 * (y + 1)
			}
			tr.Cells = append(tr.Cells, k)
		}
	}
	return tr, p
}

// draw is the map of tr with p's box on it, in parse's alphabet.
func draw(tr Terrain, p Pet) string {
	var b strings.Builder
	for y := range tr.Rows {
		if y > 0 {
			b.WriteByte('\n')
		}
		for x := range tr.Cols {
			in := 2*y >= p.Y-p.H && 2*y < p.Y && x >= p.X && x < p.X+p.W
			k := tr.At(x, y)
			switch {
			case in && k == Text:
				b.WriteByte('C')
			case in:
				b.WriteByte('c')
			case x == tr.CursorX && y == tr.CursorY:
				b.WriteByte('@')
			case k == Text:
				b.WriteByte('#')
			case k == Unsure:
				b.WriteByte('?')
			default:
				b.WriteByte('.')
			}
		}
	}
	return b.String()
}

// run steps p over tr for n ticks.
func run(p Pet, tr Terrain, taken []Box, n int) Pet {
	for range n {
		p = Step(p, tr, taken, tick)
	}
	return p
}

func TestMapRoundTrip(t *testing.T) {
	s := m(
		"..........@.....",
		"..cccccccccc....",
		"..CCCCcccccc....",
		"..cccccccccc..?.",
		"..##########....",
	)
	tr, p := parse(t, s)
	if got := draw(tr, p); got != s {
		t.Fatalf("drawn back as\n%s\nwant\n%s", got, s)
	}
	if p.X != 2 || p.Y != 8 {
		t.Fatalf("pet at %d,%d, want 2,8", p.X, p.Y)
	}
}

// Falling and landing: the pet starts on the first map, the terrain changes to the second, and
// three seconds later it rests as the third shows.
func TestFallAndLand(t *testing.T) {
	blank := m(
		"................",
		"................",
		"................",
		"................",
		"................",
		"................",
		"................",
		"................",
	)
	for _, tc := range []struct {
		name  string
		start string
		air   bool
		then  string // the terrain after the start, if it changes
		want  string
	}{
		{
			name: "a blanked grid drops it to the floor",
			start: m(
				"................",
				"................",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				"..##########....",
				"................",
				"................",
			),
			then: blank,
			want: m(
				"................",
				"................",
				"................",
				"................",
				"................",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
			),
		},
		{
			name: "text appearing under a falling cat catches it",
			start: m(
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				"................",
				"................",
				"................",
				"................",
				"................",
			),
			air: true,
			then: m(
				"................",
				"................",
				"................",
				"................",
				"................",
				"######..........",
				"................",
				"................",
			),
			want: m(
				"................",
				"................",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				"######..........",
				"................",
				"................",
			),
		},
		{
			name: "removing its support drops it",
			start: m(
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				"....######......",
				"................",
				"................",
				"###############.",
				"................",
			),
			then: m(
				"................",
				"................",
				"................",
				"................",
				"................",
				"................",
				"###############.",
				"................",
			),
			want: m(
				"................",
				"................",
				"................",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				"###############.",
				"................",
			),
		},
		{
			name: "from inside a paragraph it falls to the next top edge",
			start: m(
				"................",
				"..cccccccccc....",
				"##CCCCCCCCCC#...",
				"##CCCCCCCCCC#...",
				"#############...",
				"................",
				"................",
				"................",
			),
			air: true,
			want: m(
				"................",
				"................",
				"#############...",
				"#############...",
				"#############...",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
			),
		},
		{
			name: "text with text above is no landing",
			air:  true,
			start: m(
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				"................",
				"................",
				"###########.....",
				"###########.....",
				"................",
			),
			want: m(
				"................",
				"................",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				"###########.....",
				"###########.....",
				"................",
			),
		},
		{
			name: "text in the top rows is no landing",
			air:  true,
			start: m(
				"................",
				"................",
				"###############.",
				"................",
				"................",
				"................",
				"................",
				"................",
			),
			want: m(
				"................",
				"................",
				"###############.",
				"................",
				"................",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
			),
		},
		{
			name: "a ledge under the tail only does not hold",
			start: m(
				"................",
				"................",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				"..###......##...",
				"................",
				"................",
			),
			want: m(
				"................",
				"................",
				"................",
				"................",
				"................",
				"..CCCccccccC#...",
				"..cccccccccc....",
				"..cccccccccc....",
			),
		},
		{
			name: "a ledge under one foot column holds",
			start: m(
				"................",
				"................",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				".....#..........",
				"................",
				"................",
			),
			want: m(
				"................",
				"................",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				".....#..........",
				"................",
				"................",
			),
		},
		{
			name: "unsure is not ground",
			air:  true,
			start: m(
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				"................",
				"................",
				"??????????????..",
				"................",
				"................",
			),
			want: m(
				"................",
				"................",
				"................",
				"................",
				"................",
				"??cccccccccc??..",
				"..cccccccccc....",
				"..cccccccccc....",
			),
		},
		{
			name: "an unsure cell above is not a blank above",
			air:  true,
			start: m(
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				"................",
				".....????.......",
				".....####.......",
				"................",
				"................",
			),
			want: m(
				"................",
				"................",
				"................",
				"................",
				".....????.......",
				"..cccCCCCccc....",
				"..cccccccccc....",
				"..cccccccccc....",
			),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, p := parse(t, tc.start)
			p.Air = tc.air
			if tc.then != "" {
				tr, _ = parse(t, tc.then)
			}
			p = run(p, tr, nil, 36)
			if p.Air {
				t.Fatalf("still in the air at %d,%d", p.X, p.Y)
			}
			if got := draw(tr, p); got != tc.want {
				t.Fatalf("rests at\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// Scrolling is a treadmill: text runs under a standing pet, which stays where it is on screen.
func TestScrollLeavesItInPlace(t *testing.T) {
	for _, tc := range []struct {
		name          string
		start, scroll string
	}{
		{
			name: "perched on a block of lines",
			start: m(
				"................",
				"................",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
				"##############..",
				"##############..",
				"##############..",
			),
			scroll: m(
				"................",
				"................",
				"................",
				"................",
				"##############..",
				"##############..",
				"##############..",
				"##############..",
			),
		},
		{
			name: "on the floor",
			start: m(
				"................",
				"................",
				"................",
				"................",
				"###.............",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
			),
			scroll: m(
				"................",
				"................",
				"................",
				"###.............",
				"................",
				"................",
				"................",
				"................",
			),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, p := parse(t, tc.start)
			p = run(p, tr, nil, 3)
			want := p
			tr, _ = parse(t, tc.scroll)
			if p = run(p, tr, nil, 12); p != want {
				t.Fatalf("after the scroll %+v, want %+v", p, want)
			}
		})
	}
}

// However long a tick, a fall stops on the first ledge, and a pet only ever rests on a row's
// top edge, though it passes odd half rows on the way down.
func TestFallIsHalfRowByHalfRow(t *testing.T) {
	tr, _ := parse(t, m(
		"................",
		"................",
		"................",
		"................",
		"................",
		"######..........",
		"................",
		"######..........",
	))
	p := cat()
	p.X, p.Air = 2, true
	if q := Step(p, tr, nil, time.Second); q.Air || q.Y != 10 {
		t.Fatalf("a one-second tick: at half row %d, in the air %t; want standing on 10", q.Y, q.Air)
	}
	odd := false
	for i := 0; p.Air && i < 100; i++ {
		p = Step(p, tr, nil, time.Second/100)
		odd = odd || p.Y%2 != 0
	}
	if p.Air || p.Y != 10 || !odd {
		t.Fatalf("small ticks: at half row %d, in the air %t, passed an odd half row %t", p.Y, p.Air, odd)
	}
}

func TestShrunkTerrainClampsIt(t *testing.T) {
	tr, p := parse(t, m(
		"................",
		"................",
		"................",
		"................",
		"................",
		".....cccccccccc.",
		".....cccccccccc.",
		".....cccccccccc.",
	))
	p = run(p, tr, nil, 1)
	small, _ := parse(t, m(
		"............",
		"............",
		"............",
		"............",
		"............",
		"............",
	))
	if p = run(p, small, nil, 1); p.X != 1 || p.Y != 12 || p.Air {
		t.Fatalf("at %d,%d, in the air %t; want standing at 1,12", p.X, p.Y, p.Air)
	}
}

// Walking: a step a tick at 8 columns a second, one row up, level or one row down.
func TestWalk(t *testing.T) {
	floorStart := m(
		"................",
		"................",
		"................",
		"................",
		"................",
		"cccccccccc......",
		"cccccccccc......",
		"cccccccccc......",
	)
	for _, tc := range []struct {
		name    string
		start   string
		vx      float64
		steps   int
		taken   []Box
		want    string
		refused bool
	}{
		{
			name: "along a line",
			start: m(
				"................",
				"................",
				"cccccccccc......",
				"cccccccccc......",
				"cccccccccc......",
				"###############.",
				"................",
				"................",
			),
			vx: 8, steps: 3,
			want: m(
				"................",
				"................",
				"...cccccccccc...",
				"...cccccccccc...",
				"...cccccccccc...",
				"###############.",
				"................",
				"................",
			),
		},
		{
			name: "one row up",
			start: m(
				"................",
				"................",
				"cccccccccc......",
				"cccccccccc......",
				"cccccccccc#####.",
				"########........",
				"................",
				"................",
			),
			vx: 8, steps: 4,
			want: m(
				"................",
				"....cccccccccc..",
				"....cccccccccc..",
				"....cccccccccc..",
				"..........#####.",
				"########........",
				"................",
				"................",
			),
		},
		{
			name: "one row down",
			start: m(
				"................",
				"cccccccccc......",
				"cccccccccc......",
				"cccccccccc......",
				"#######.........",
				".......########.",
				"................",
				"................",
			),
			vx: 8, steps: 4,
			want: m(
				"................",
				"................",
				"....cccccccccc..",
				"....cccccccccc..",
				"####CCCccccccc..",
				".......########.",
				"................",
				"................",
			),
		},
		{
			name: "a two-row cliff stops it",
			start: m(
				"cccccccccc......",
				"cccccccccc......",
				"cccccccccc......",
				"#######.........",
				"................",
				"###############.",
				"................",
				"................",
			),
			vx: 8, steps: 6,
			want: m(
				"...cccccccccc...",
				"...cccccccccc...",
				"...cccccccccc...",
				"#######.........",
				"................",
				"###############.",
				"................",
				"................",
			),
			refused: true,
		},
		{
			name:  "the left edge stops it",
			start: floorStart, vx: -8, steps: 1,
			want: floorStart, refused: true,
		},
		{
			name: "the last column stops it",
			start: m(
				"................",
				"................",
				"................",
				"................",
				"................",
				"....cccccccccc..",
				"....cccccccccc..",
				"....cccccccccc..",
			),
			vx: 8, steps: 3,
			want: m(
				"................",
				"................",
				"................",
				"................",
				"................",
				".....cccccccccc.",
				".....cccccccccc.",
				".....cccccccccc.",
			),
			refused: true,
		},
		{
			name:  "another pet's box stops it",
			start: floorStart, vx: 8, steps: 4,
			taken: []Box{{X: 12, Y: 12, W: 2, H: 2}},
			want: m(
				"................",
				"................",
				"................",
				"................",
				"................",
				"..cccccccccc....",
				"..cccccccccc....",
				"..cccccccccc....",
			),
			refused: true,
		},
		{
			name: "it walks in front of text under an overhang",
			start: m(
				"................",
				"................",
				"................",
				"................",
				"................",
				"CCCCCCCCCC##....",
				"cccccccccc......",
				"cccccccccc......",
			),
			vx: 8, steps: 4,
			want: m(
				"................",
				"................",
				"................",
				"................",
				"................",
				"####CCCCCCCCcc..",
				"....cccccccccc..",
				"....cccccccccc..",
			),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, p := parse(t, tc.start)
			p.VX = tc.vx
			for range tc.steps {
				p = Step(p, tr, tc.taken, time.Second/8)
			}
			if got := draw(tr, p); got != tc.want {
				t.Fatalf("walked to\n%s\nwant\n%s", got, tc.want)
			}
			if p.Air || (p.VX == 0) != tc.refused {
				t.Fatalf("in the air %t, VX %v; want refused %t", p.Air, p.VX, tc.refused)
			}
		})
	}
}

// Perch ranks spots: drawable whole, off the cursor's row, covering the least text, on text
// rather than the bottom edge, nearest. In each map the pet is above the top row at column 2,
// and the first rank in which the two kinds of spot differ decides.
func TestPerch(t *testing.T) {
	coversText := m(
		"................................",
		"................................",
		"#########################.......",
		"................................",
		"###############.................",
		"................................",
		"................................",
		"................................",
	)
	farLedge := m(
		"................................",
		"................................",
		"................................",
		"....................############",
		"................................",
		"................................",
		"................................",
		"................................",
	)
	for _, tc := range []struct {
		name  string
		terr  string
		taken []Box
		x, y  int
		ok    bool
	}{
		{
			name: "an unsure cell or the cursor's cell ranks below the cursor's row",
			terr: m(
				".........??.....................",
				"................................",
				"................................",
				"##############..................",
				"................................",
				"................................",
				"..@.............................",
				"................................",
			),
			x: 3, y: 16, ok: true,
		},
		{
			name: "the cursor's row ranks below covering text",
			terr: m(
				"................................",
				"................................",
				"#########################.......",
				"................................",
				"###############.................",
				"................................",
				"................................",
				"...............................@",
			),
			x: 2, y: 8, ok: true,
		},
		{
			name: "covering text ranks below the bottom edge",
			terr: coversText, x: 2, y: 16, ok: true,
		},
		{
			name: "the bottom edge ranks below a farther ledge",
			terr: farLedge, x: 14, y: 6, ok: true,
		},
		{
			name: "a full screen of text yields the spot covering least",
			terr: m(
				"################################",
				"################################",
				"################################",
				"################################",
				"################################",
				"################################",
				"################################",
				"####################..........##",
			),
			x: 20, y: 16, ok: true,
		},
		{
			name: "taken spots are skipped",
			terr: farLedge, taken: []Box{{X: 14, Y: 0, W: 10, H: 6}},
			x: 2, y: 16, ok: true,
		},
		{
			name: "no spot above the top row",
			terr: m(
				"................................",
				"................................",
				"################################",
				"................................",
				"................................",
				"................................",
				"................................",
				"................................",
			),
			x: 2, y: 16, ok: true,
		},
		{
			name: "no spot in the last column",
			terr: m(
				"...........",
				"...........",
				"...........",
				"...........",
			),
			x: 0, y: 8, ok: true,
		},
		{
			name: "nothing fits",
			terr: m(
				"..........",
				"..........",
				"..........",
				"..........",
			),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, p := parse(t, tc.terr)
			x, y, ok := Perch(p, tr, tc.taken)
			if x != tc.x || y != tc.y || ok != tc.ok {
				t.Fatalf("perch %d,%d ok %t; want %d,%d ok %t", x, y, ok, tc.x, tc.y, tc.ok)
			}
		})
	}
}

// A pet jumps up at most three times its height, and down from any height.
func TestReach(t *testing.T) {
	// The cat stands on the floor of a 14-row screen, with a ledge `up` rows above its feet.
	ledge := func(up int) string {
		rows := make([]string, 14)
		for i := range rows {
			rows[i] = strings.Repeat(".", 32)
		}
		rows[14-up] = strings.Repeat("#", 31) + "."
		for i := 11; i < 14; i++ {
			rows[i] = "..cccccccccc" + strings.Repeat(".", 20)
		}
		return m(rows...)
	}
	for _, tc := range []struct {
		name string
		up   int
		y    int
	}{
		{"nine rows up is in reach", 9, 10},
		{"ten rows up is not", 10, 28},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, p := parse(t, ledge(tc.up))
			if _, y, ok := Perch(p, tr, nil); !ok || y != tc.y {
				t.Fatalf("perch on half row %d ok %t, want %d", y, ok, tc.y)
			}
		})
	}
	t.Run("a jump out of reach is refused", func(t *testing.T) {
		p := cat()
		p.X, p.Y = 2, 28
		if q := Jump(p, 2, 9); q != p {
			t.Fatalf("jumped 19 half rows up: %+v", q)
		}
		if q := Jump(p, 2, 10); !q.Air {
			t.Fatal("refused a jump 18 half rows up")
		}
	})
	t.Run("down, any height", func(t *testing.T) {
		p := cat()
		p.X, p.Y = 2, 6
		if q := Jump(p, 2, 200); !q.Air {
			t.Fatal("refused a jump far down")
		}
	})
}

func TestJump(t *testing.T) {
	// A wall stands between the pet on the floor and a ledge on the right.
	wall := m(
		"................................",
		"................................",
		"...........##...................",
		"...........##...................",
		"...........##.......############",
		"...........##...................",
		"cccccccccc.##...................",
		"cccccccccc.##...................",
	)
	t.Run("it arrives on its spot, over what is between", func(t *testing.T) {
		tr, p := parse(t, wall)
		p.Y = 16
		p = Jump(p, 18, 8)
		top := p.Y
		for i := 0; p.Air && i < 24; i++ {
			p = Step(p, tr, nil, tick)
			top = min(top, p.Y)
		}
		if p.Air || p.X != 18 || p.Y != 8 {
			t.Fatalf("at %d,%d, in the air %t; want standing at 18,8", p.X, p.Y, p.Air)
		}
		if top >= 8 {
			t.Fatalf("the arc's top is half row %d, not above both ends", top)
		}
	})
	t.Run("it falls when its spot is gone on arrival", func(t *testing.T) {
		tr, p := parse(t, wall)
		p.Y = 16
		p = Jump(p, 18, 8)
		p = run(p, tr, nil, 2)
		gone, _ := parse(t, m(
			"................................",
			"................................",
			"...........##...................",
			"...........##...................",
			"...........##...................",
			"...........##...................",
			"...........##...................",
			"...........##...................",
		))
		for range 36 {
			if p = Step(p, gone, nil, tick); !p.Air && p.Y != 16 {
				t.Fatalf("rests at %d,%d with nothing under it", p.X, p.Y)
			}
		}
		if p.Air || p.X != 18 || p.Y != 16 {
			t.Fatalf("at %d,%d, in the air %t; want standing at 18,16", p.X, p.Y, p.Air)
		}
	})
	t.Run("it never rests on an odd half row", func(t *testing.T) {
		tr, p := parse(t, wall)
		p.Y = 16
		p = run(Jump(p, 18, 9), tr, nil, 36)
		if p.Air || p.X != 18 || p.Y != 16 {
			t.Fatalf("at %d,%d, in the air %t; want standing at 18,16", p.X, p.Y, p.Air)
		}
	})
	t.Run("a pet in the air cannot jump", func(t *testing.T) {
		p := cat()
		p.Air = true
		if q := Jump(p, 18, 8); q != p {
			t.Fatalf("jumped from the air: %+v", q)
		}
	})
}
