package pet

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/kyrokohan/littlepaws/internal/skin"
)

// shown adds pose to poses unless it is already the last.
func shown(poses []skin.Pose, pose skin.Pose) []skin.Pose {
	if len(poses) > 0 && poses[len(poses)-1] == pose {
		return poses
	}
	return append(poses, pose)
}

// untilRest thinks for p over tr, tick by tick, until it rests, and lists the poses it showed.
func untilRest(t *testing.T, mi Mind, p Pet, tr Terrain) (Mind, Pet, []skin.Pose) {
	t.Helper()
	var poses []skin.Pose
	for i := 0; i == 0 || mi.Rest() == 0; i++ {
		if i == 200 {
			t.Fatalf("no rest after %d ticks; it showed %v and stands at %d,%d", i, poses, p.X, p.Y)
		}
		mi, p = Think(mi, p, tr, nil, Senses{}, tick)
		poses = shown(poses, mi.Pose)
	}
	return mi, p, poses
}

// restEnds is a mind whose rest ends on its next tick.
func restEnds(seed uint64) Mind {
	mi := NewMind(seed)
	mi.act, mi.left = resting, tick
	return mi
}

// blankMap is a map of cols by rows blank cells.
func blankMap(cols, rows int) string {
	row := make([]byte, cols)
	for i := range row {
		row[i] = '.'
	}
	rs := make([]string, rows)
	for i := range rs {
		rs[i] = string(row)
	}
	return m(rs...)
}

// It falls in, lands crouched for a moment, then rests standing.
func TestFallsLandsAndRests(t *testing.T) {
	tr, p := parse(t, blankMap(16, 8))
	p.Air = true
	mi := NewMind(1)
	var poses []skin.Pose
	landed := 0
	for i := 0; i == 0 || mi.Rest() == 0; i++ {
		if i == 200 {
			t.Fatalf("no rest; it showed %v", poses)
		}
		mi, p = Think(mi, p, tr, nil, Senses{}, tick)
		poses = shown(poses, mi.Pose)
		if mi.Pose == skin.Land {
			landed++
		}
	}
	if want := []skin.Pose{skin.Fall, skin.Land, skin.Idle}; !slices.Equal(poses, want) {
		t.Errorf("poses %v, want %v", poses, want)
	}
	if landed != int(landTime/tick) {
		t.Errorf("landed for %d ticks, want %d", landed, landTime/tick)
	}
	if p.Air || p.Y != 16 || mi.Rest() < restMin || mi.Rest() > restMax {
		t.Errorf("ends at %d,%d, air %t, resting %v", p.X, p.Y, p.Air, mi.Rest())
	}
}

// After a rest with nowhere better in reach it strolls 3 to 12 columns, its legs following the
// columns and its face the way it goes, then rests again.
func TestStrolls(t *testing.T) {
	tr, _ := parse(t, blankMap(40, 6))
	dirs := map[bool]bool{}
	for seed := range uint64(20) {
		p := Pet{X: 15, Y: 12, W: 10, H: 6, FootL: 3, FootR: 7}
		mi := restEnds(seed)
		mi, p = Think(mi, p, tr, nil, Senses{}, tick)
		for i := 0; mi.Pose == skin.Walk; i++ {
			if i == 200 {
				t.Fatalf("seed %d: walks on", seed)
			}
			if mi.Frame != p.X || mi.Left != (p.VX < 0) {
				t.Fatalf("seed %d: at column %d walking %v, frame %d, facing left %t", seed, p.X, p.VX, mi.Frame, mi.Left)
			}
			dirs[mi.Left] = true
			mi, p = Think(mi, p, tr, nil, Senses{}, tick)
		}
		if d := max(p.X-15, 15-p.X); d < strollMin || d > strollMax || mi.Pose != skin.Idle || mi.Rest() == 0 {
			t.Errorf("seed %d: strolled %d columns, then %v resting %v", seed, d, mi.Pose, mi.Rest())
		}
	}
	if len(dirs) != 2 {
		t.Errorf("20 strolls all one way: %v", dirs)
	}
}

// A stroll with nowhere to go ends in a rest.
func TestRefusedStrollRests(t *testing.T) {
	tr, _ := parse(t, blankMap(11, 4))
	p := Pet{X: 0, Y: 8, W: 10, H: 6, FootL: 3, FootR: 7}
	mi, p := Think(restEnds(1), p, tr, nil, Senses{}, tick)
	if mi.Pose != skin.Walk {
		t.Fatalf("pose %v after its rest, want a walk", mi.Pose)
	}
	for i := 0; mi.Pose == skin.Walk; i++ {
		if i == 4 {
			t.Fatal("still walking after its first step")
		}
		mi, p = Think(mi, p, tr, nil, Senses{}, tick)
	}
	if mi.Pose != skin.Idle || mi.Rest() == 0 || p.X != 0 || p.VX != 0 {
		t.Errorf("after a refused step: %v resting %v at column %d, walking %v", mi.Pose, mi.Rest(), p.X, p.VX)
	}
}

// After a rest it crouches and jumps to a better spot in reach; with none in reach, it strolls.
func TestJumpsToABetterSpot(t *testing.T) {
	tr, p := parse(t, m(
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		"cccccccccc########..",
		"cccccccccc..........",
		"cccccccccc..........",
	))
	mi, p, poses := untilRest(t, restEnds(1), p, tr)
	if want := []skin.Pose{skin.Land, skin.Jump, skin.Land, skin.Idle}; !slices.Equal(poses, want) {
		t.Errorf("poses %v, want %v", poses, want)
	}
	if p.X != 4 || p.Y != 10 || mi.Left {
		t.Errorf("ends at %d,%d facing left %t, want 4,10 facing right", p.X, p.Y, mi.Left)
	}

	// The ledge is 11 rows up, more than three times its height.
	tr, p = parse(t, m(
		"....................",
		"....................",
		"....................",
		"..........########..",
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		"....................",
		"cccccccccc..........",
		"cccccccccc..........",
		"cccccccccc..........",
	))
	if mi, _ := Think(restEnds(1), p, tr, nil, Senses{}, tick); mi.Pose != skin.Walk {
		t.Errorf("with the ledge out of reach: %v, want a walk", mi.Pose)
	}
}

// When its ground goes, whatever it was doing, it falls, lands and rests.
func TestGroundGoes(t *testing.T) {
	_, start := parse(t, m(
		"................",
		"..cccccccccc....",
		"..cccccccccc....",
		"..cccccccccc....",
		"..##########....",
		"................",
		"................",
		"................",
	))
	gone, _ := parse(t, blankMap(16, 8))
	for _, tc := range []struct {
		name string
		set  func(*Mind, *Pet)
	}{
		{"resting", func(mi *Mind, _ *Pet) { mi.act, mi.left = resting, 5*time.Second }},
		{"strolling", func(mi *Mind, p *Pet) { mi.act, mi.cols, p.VX = strolling, 5, walkSpeed }},
		{"crouching", func(mi *Mind, _ *Pet) { mi.act, mi.left, mi.tx, mi.ty = crouching, crouchTime, 5, 16 }},
	} {
		mi, p := NewMind(1), start
		tc.set(&mi, &p)
		_, p, poses := untilRest(t, mi, p, gone)
		if want := []skin.Pose{skin.Fall, skin.Land, skin.Idle}; !slices.Equal(poses, want) {
			t.Errorf("%s: poses %v, want %v", tc.name, poses, want)
		}
		if p.Y != 16 {
			t.Errorf("%s: ends on half row %d, want the floor, 16", tc.name, p.Y)
		}
	}
}

// Stepped after a long pause, its timers run out but it falls only as far as two ticks take it.
func TestLongPause(t *testing.T) {
	_, p := parse(t, m(
		"................",
		"..cccccccccc....",
		"..cccccccccc....",
		"..cccccccccc....",
		"..##########....",
		"................",
		"................",
		"................",
	))
	gone, _ := parse(t, blankMap(16, 8))
	mi := NewMind(1)
	mi.act, mi.left = resting, 5*time.Second
	if _, q := Think(mi, p, gone, nil, Senses{}, 30*time.Second); !q.Air || q.Y-p.Y > 4 {
		t.Errorf("after 30 s with its ground gone: air %t, fell %d half rows", q.Air, q.Y-p.Y)
	}
	tr, _ := parse(t, blankMap(40, 6))
	p = Pet{X: 15, Y: 12, W: 10, H: 6, FootL: 3, FootR: 7}
	if mi, _ := Think(mi, p, tr, nil, Senses{}, 30*time.Second); mi.Rest() != 0 {
		t.Errorf("after 30 s of a 5 s rest: still resting %v", mi.Rest())
	}
}

// Its choices come from its seed: the same seed walks the same path, another seed another.
func TestSeed(t *testing.T) {
	tr, p := parse(t, m(
		"................................",
		"................................",
		"................................",
		"..............########..........",
		"................................",
		"................................",
		"................................",
		"................................",
	))
	p.Air = true
	path := func(seed uint64) []Pet {
		mi, q := NewMind(seed), p
		var out []Pet
		for range 60 * time.Second / tick {
			mi, q = Think(mi, q, tr, nil, Senses{}, tick)
			out = append(out, q)
		}
		return out
	}
	if !slices.Equal(path(1), path(1)) {
		t.Error("seed 1 walked two paths")
	}
	if slices.Equal(path(1), path(2)) {
		t.Error("seeds 1 and 2 walked the same path")
	}
}

// Typing near it sends it away: keys, with the cursor on its rows and a few columns off. It stays
// for keys far away, for no keys, and for a cursor on the row under its feet.
func TestStepsAwayFromTyping(t *testing.T) {
	floor := blankMap(40, 6)
	ledge := m(
		"........................................",
		"........................................",
		"........................................",
		"........................................",
		"........................................",
		"..........#####################.........",
		"........................................",
		"........................................",
	)
	for _, tc := range []struct {
		name         string
		terrain      string
		y            int // its feet, at column 15
		cx, cy, keys int
		want         string // "stays", "walks to N" or "jumps"
	}{
		{"near, to its right", floor, 12, 27, 4, 1, "walks to 11"},
		{"near, to its left", floor, 12, 12, 3, 2, "walks to 19"},
		{"near, but no keys", floor, 12, 27, 4, 0, "stays"},
		{"keys, but far", floor, 12, 31, 4, 1, "stays"},
		{"keys on the row under its feet", ledge, 10, 27, 5, 1, "stays"},
		{"keys near, and a better spot", ledge, 16, 27, 7, 1, "jumps"},
	} {
		tr, _ := parse(t, tc.terrain)
		tr.CursorX, tr.CursorY = tc.cx, tc.cy
		p := Pet{X: 15, Y: tc.y, W: 10, H: 6, FootL: 3, FootR: 7}
		mi := NewMind(1)
		mi.act, mi.left = resting, 8*time.Second
		mi, p = Think(mi, p, tr, nil, Senses{Keys: tc.keys}, tick)
		got := "stays"
		switch mi.Pose {
		case skin.Land:
			got = "jumps"
		case skin.Walk:
			for i := 0; mi.Pose == skin.Walk; i++ {
				if i == 100 {
					t.Fatalf("%s: walks on", tc.name)
				}
				mi, p = Think(mi, p, tr, nil, Senses{}, tick)
			}
			got = fmt.Sprintf("walks to %d", p.X)
		}
		if got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// Cornered, with nowhere to go, it tries once and then not again for a while, however much is
// typed.
func TestCorneredTriesOnce(t *testing.T) {
	tr, _ := parse(t, blankMap(11, 4))
	tr.CursorX, tr.CursorY = 5, 2
	p := Pet{X: 0, Y: 8, W: 10, H: 6, FootL: 3, FootR: 7}
	mi := NewMind(1)
	mi.act, mi.left = resting, 8*time.Second
	tries := 0
	for range 3 * time.Second / tick {
		was := mi.Pose
		mi, p = Think(mi, p, tr, nil, Senses{Keys: 1}, tick)
		if mi.Pose == skin.Walk && was != skin.Walk {
			tries++
		}
	}
	if want := 2; tries != want || p.X != 0 {
		t.Errorf("tried %d times in 3 s, want %d, and ended at column %d", tries, want, p.X)
	}
}
