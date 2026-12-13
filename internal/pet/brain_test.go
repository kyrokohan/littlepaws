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
	// Rest is the time until it sits, the first change.
	if p.Air || p.Y != 16 || mi.Rest() != sitAfter {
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
		if want := []skin.Pose{skin.Startled, skin.Fall, skin.Land, skin.Idle}; !slices.Equal(poses, want) {
			t.Errorf("%s: poses %v, want %v", tc.name, poses, want)
		}
		if p.Y != 16 {
			t.Errorf("%s: ends on half row %d, want the floor, 16", tc.name, p.Y)
		}
	}
}

// Stepped after a long pause, its timers run out but it falls only as far as two ticks take it.
// Its ground gone, a pet shows the startled pose in place for startleTime, even when first
// stepped after a long sleep, then falls, lands and rests on the floor. Ground that comes back
// during the startle leaves it where it is.
func TestStartlesWhenGroundGoes(t *testing.T) {
	ground, start := parse(t, m(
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
	mi, p := NewMind(1), start
	mi.act, mi.left = resting, time.Minute
	// The loop's step after a quiet rest carries all of it.
	mi, p = Think(mi, p, gone, nil, Senses{}, 5*time.Second)
	if mi.Pose != skin.Startled || p != start {
		t.Fatalf("first step: %v at %+v, want startled at %+v", mi.Pose, p, start)
	}
	held := tick
	for ; mi.Pose == skin.Startled; held += tick {
		if p.Y != start.Y || p.Air {
			t.Fatalf("moved while startled: %+v", p)
		}
		mi, p = Think(mi, p, gone, nil, Senses{}, tick)
	}
	if held < startleTime || held > startleTime+tick {
		t.Errorf("startled for %v, want %v", held, startleTime)
	}
	_, p, poses := untilRest(t, mi, p, gone)
	if want := []skin.Pose{skin.Fall, skin.Land, skin.Idle}; !slices.Equal(poses, want) || p.Y != 16 {
		t.Errorf("then %v to half row %d, want %v to the floor, 16", poses, p.Y, want)
	}

	mi, p = NewMind(1), start
	mi.act, mi.left = resting, time.Minute
	mi, p = Think(mi, p, gone, nil, Senses{}, tick)
	for range int(startleTime/tick) + 1 {
		mi, p = Think(mi, p, ground, nil, Senses{}, tick)
	}
	if p.Air || p.Y != start.Y || mi.Pose == skin.Startled {
		t.Errorf("its ground back: %v, air %t at half row %d; want settled at %d", mi.Pose, p.Air, p.Y, start.Y)
	}
}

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
	p.Air = true
	if _, q := Think(mi, p, gone, nil, Senses{}, 30*time.Second); !q.Air || q.Y-p.Y > 4 {
		t.Errorf("after 30 s in the air: air %t, fell %d half rows", q.Air, q.Y-p.Y)
	}
	mi.act, mi.left = resting, 5*time.Second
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

// napping is a pet standing on the floor of a 16 by 8 map, at the start of a minute's nap.
func napping(t *testing.T) (Mind, Pet, Terrain) {
	t.Helper()
	tr, _ := parse(t, blankMap(16, 8))
	mi := NewMind(1)
	mi.act, mi.left = resting, time.Minute
	return mi, Pet{X: 3, Y: 16, W: 10, H: 6, FootL: 3, FootR: 7}, tr
}

// Petted, a pet purrs for purrTime and no longer, its rest wakes for the purr's end, and it keeps
// its pose: a loafing cat goes on loafing.
func TestPettedPurrs(t *testing.T) {
	mi, p, tr := napping(t)
	for range int(20 * time.Second / tick) {
		mi, p = Think(mi, p, tr, nil, Senses{}, tick)
	}
	if mi.Pose != skin.Sleep {
		t.Fatalf("not loafing after 20 s: %v", mi.Pose)
	}
	mi = mi.Petted()
	if !mi.Purring() || mi.Rest() != purrTime {
		t.Fatalf("petted: purring %v, rest %v; want true, %v", mi.Purring(), mi.Rest(), purrTime)
	}
	var purred time.Duration
	for mi.Purring() {
		if purred > 2*purrTime {
			t.Fatal("still purring")
		}
		mi, p = Think(mi, p, tr, nil, Senses{}, tick)
		purred += tick
		if mi.Pose != skin.Sleep {
			t.Fatalf("showed %v while purring", mi.Pose)
		}
	}
	if purred < purrTime || purred > purrTime+tick {
		t.Errorf("purred %v, want %v", purred, purrTime)
	}
}

// Resting, it stands, sits after sitAfter and loafs after loafAfter, and does not move.
func TestSitsThenLoafs(t *testing.T) {
	mi, p, tr := napping(t)
	start := p
	var poses []skin.Pose
	var at []time.Duration
	for i := 1; i <= int(50*time.Second/tick); i++ {
		mi, p = Think(mi, p, tr, nil, Senses{}, tick)
		if len(poses) == 0 || poses[len(poses)-1] != mi.Pose {
			poses, at = append(poses, mi.Pose), append(at, time.Duration(i)*tick)
		}
	}
	if want := []skin.Pose{skin.Idle, skin.Sit, skin.Sleep}; !slices.Equal(poses, want) {
		t.Fatalf("poses %v, want %v", poses, want)
	}
	// Within a tick: twelve ticks come to a hair under a second.
	if at[1] < sitAfter || at[1] > sitAfter+tick || at[2] < loafAfter || at[2] > loafAfter+tick {
		t.Errorf("sat at %v and loafed at %v, want %v and %v", at[1], at[2], sitAfter, loafAfter)
	}
	if p != start {
		t.Errorf("moved while resting: %+v, was %+v", p, start)
	}
}

// One rest in about four is a nap of napMin to napMax; the others last restMin to restMax and end
// before it loafs.
func TestShortRestNeverLoafs(t *testing.T) {
	tr, _ := parse(t, blankMap(16, 8))
	naps := 0
	const seeds = 200
	for seed := range uint64(seeds) {
		mi := NewMind(seed).rest()
		switch total := mi.left; {
		case total >= napMin && total <= napMax:
			naps++
			continue
		case total < restMin || total > restMax:
			t.Fatalf("seed %d: a rest of %v", seed, total)
		}
		p := Pet{X: 3, Y: 16, W: 10, H: 6, FootL: 3, FootR: 7}
		for mi.act == resting {
			if mi, p = Think(mi, p, tr, nil, Senses{}, tick); mi.Pose == skin.Sleep {
				t.Fatalf("seed %d: a short rest loafed", seed)
			}
		}
	}
	if naps < seeds/8 || naps > seeds*3/8 {
		t.Errorf("%d naps in %d rests, want about a quarter", naps, seeds)
	}
}

// Rest is the time to the next change: sitting, loafing or the end of the rest, whichever comes
// first, so the loop wakes for each pose.
func TestRestWakesForEachPose(t *testing.T) {
	mi, p, tr := napping(t)
	for _, tc := range []struct{ dt, want time.Duration }{
		{time.Second, sitAfter - time.Second},
		{4 * time.Second, loafAfter - 5*time.Second},
		{15 * time.Second, time.Minute - 20*time.Second},
	} {
		if mi, p = Think(mi, p, tr, nil, Senses{}, tc.dt); mi.Rest() != tc.want {
			t.Errorf("after %v more: Rest %v, want %v", tc.dt, mi.Rest(), tc.want)
		}
	}
	for _, tc := range []struct{ rest, after time.Duration }{
		{2 * time.Second, time.Second},     // ends before it would sit
		{5 * time.Second, 4 * time.Second}, // ends before it would loaf
	} {
		mi, p, tr = napping(t)
		mi.left = tc.rest
		if mi, _ = Think(mi, p, tr, nil, Senses{}, tc.after); mi.Rest() != tc.rest-tc.after {
			t.Errorf("a %v rest after %v: Rest %v, want the %v it has left", tc.rest, tc.after, mi.Rest(), tc.rest-tc.after)
		}
	}
}

// A loafing pet still leaves typing near it, standing at its next rest, and still falls when its
// ground goes.
func TestLoafEnds(t *testing.T) {
	loafing := func(tr Terrain, p Pet) Mind {
		t.Helper()
		mi, _, _ := napping(t)
		mi, _ = Think(mi, p, tr, nil, Senses{}, loafAfter)
		if mi.Pose != skin.Sleep {
			t.Fatalf("not loafing: %v", mi.Pose)
		}
		return mi
	}
	tr, _ := parse(t, blankMap(40, 6))
	tr.CursorX, tr.CursorY = 27, 4
	p := Pet{X: 15, Y: 12, W: 10, H: 6, FootL: 3, FootR: 7}
	mi, q := Think(loafing(tr, p), p, tr, nil, Senses{Keys: 1}, tick)
	if mi.Pose != skin.Walk {
		t.Fatalf("typing near a loafing pet: it shows %v, want it to walk away", mi.Pose)
	}
	if mi, _, _ = untilRest(t, mi, q, tr); mi.Pose != skin.Idle {
		t.Errorf("its next rest starts as %v, want Idle", mi.Pose)
	}

	_, ledge := parse(t, m(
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
	shelf, _ := parse(t, m(
		"................",
		"................",
		"................",
		"................",
		"..##########....",
		"................",
		"................",
		"................",
	))
	if mi, _ := Think(loafing(shelf, ledge), ledge, gone, nil, Senses{}, tick); mi.Pose != skin.Startled {
		t.Errorf("a loafing pet whose ground went shows %v, want Startled", mi.Pose)
	}
}

// A change after quietTime with no key and no change makes a resting pet stand and face the
// cursor, and it chooses again lookTime later. Sooner, or soon after a key, it does nothing.
func TestCurious(t *testing.T) {
	// quietFor thinks for secs seconds of ticks, with a key in second keyAt if it is not 0.
	quietFor := func(secs, keyAt int) (Mind, Pet, Terrain) {
		t.Helper()
		mi, p, tr := napping(t)
		for i := 1; i <= secs*12; i++ {
			s := Senses{}
			if i == keyAt*12 {
				s.Keys = 1 // the cursor is on row 0, far from the pet: it does not step away
			}
			mi, p = Think(mi, p, tr, nil, s, tick)
		}
		return mi, p, tr
	}
	// As zsh does it on Enter, the key can come a step before the change.
	triggers := map[string][]Senses{
		"a change":                   {{Changed: true}},
		"a key":                      {{Keys: 1}},
		"a key, then a change":       {{Keys: 1}, {Changed: true}},
		"a key and a change at once": {{Keys: 1, Changed: true}},
	}
	for name, steps := range triggers {
		for _, cursor := range []int{0, 15} {
			mi, p, tr := quietFor(20, 0)
			if mi.Pose != skin.Sleep {
				t.Fatalf("not loafing after 20 s: %v", mi.Pose)
			}
			tr.CursorX = cursor
			for _, s := range steps {
				mi, p = Think(mi, p, tr, nil, s, tick)
			}
			if mi.Pose != skin.Idle || mi.Left != (cursor == 0) {
				t.Errorf("cursor at %d, %s after 20 s quiet: %v facing left %t, want it standing, facing the cursor", cursor, name, mi.Pose, mi.Left)
			}
			for at := tick * time.Duration(len(steps)); at < lookTime; at += tick {
				if mi, p = Think(mi, p, tr, nil, Senses{}, tick); mi.act != resting || mi.Pose != skin.Idle {
					t.Fatalf("%s: %v into its look it shows %v", name, at, mi.Pose)
				}
			}
			if mi, _ = Think(mi, p, tr, nil, Senses{}, tick); mi.act == resting {
				t.Errorf("cursor at %d, %s: still resting %v after it looked", cursor, name, lookTime)
			}
		}
	}
	for _, tc := range []struct {
		name         string
		quiet, keyAt int
	}{
		{"a change after 5 s quiet", 5, 0},
		{"a change 5 s after a key", 20, 15},
		{"a change 5 s after a key, under 10 s from the start", 8, 3},
	} {
		mi, p, tr := quietFor(tc.quiet, tc.keyAt)
		tr.CursorX = 0
		if got, _ := Think(mi, p, tr, nil, Senses{Changed: true}, tick); got.Pose != mi.Pose || got.Left != mi.Left {
			t.Errorf("%s: %v facing left %t, was %v facing left %t", tc.name, got.Pose, got.Left, mi.Pose, mi.Left)
		}
	}
}

// After sleepyAfter with no key and no change, a pet stops choosing: once it loafs it stays where
// it is, its rest renewed, for as long as it is quiet, and a change wakes it.
func TestSleepy(t *testing.T) {
	mi, p, tr := napping(t)
	for at := tick; at <= 210*time.Second; at += tick {
		mi, p = Think(mi, p, tr, nil, Senses{}, tick)
	}
	if mi.Pose != skin.Sleep || mi.act != resting {
		t.Fatalf("after 210 s quiet it shows %v, want it loafing", mi.Pose)
	}
	held, pose := p, mi.Pose
	// As the loop steps it: asleep for as long as Rest says.
	for at := time.Duration(0); at < 5*time.Minute; {
		dt := max(mi.Rest(), tick)
		at += dt
		if mi, p = Think(mi, p, tr, nil, Senses{}, dt); p != held || mi.Pose != pose {
			t.Fatalf("%v later it is at %d,%d showing %v, was at %d,%d showing %v", at, p.X, p.Y, mi.Pose, held.X, held.Y, pose)
		}
	}
	if mi.Rest() <= 0 {
		t.Errorf("a sleepy pet's Rest is %v, so the loop would not sleep", mi.Rest())
	}
	if mi, _ = Think(mi, p, tr, nil, Senses{Changed: true}, tick); mi.Pose != skin.Idle {
		t.Errorf("a change woke it to %v, want it standing", mi.Pose)
	}
}

// A failed command makes a pet on the ground flinch: startled in place, then a crouch as it
// lands where it was, then a rest. A walk stops. A command that ends well, or a pet in the air,
// does nothing.
func TestFlinches(t *testing.T) {
	failed := Senses{Ended: true, Status: 1, Took: time.Second}
	mi, p, tr := napping(t)
	start := p
	mi, p = Think(mi, p, tr, nil, failed, tick)
	if mi.Pose != skin.Startled || p != start {
		t.Fatalf("a failed command: %v at %d,%d, want Startled at %d,%d", mi.Pose, p.X, p.Y, start.X, start.Y)
	}
	mi, p, poses := untilRest(t, mi, p, tr)
	if want := []skin.Pose{skin.Startled, skin.Land, skin.Idle}; !slices.Equal(poses, want) || p.X != start.X || p.Y != start.Y {
		t.Errorf("then %v, at %d,%d; want %v at %d,%d", poses, p.X, p.Y, want, start.X, start.Y)
	}

	mi, p, tr = napping(t)
	mi, p = mi.stroll(p, false, 10)
	mi, p = Think(mi, p, tr, nil, Senses{}, tick)
	mi, p = Think(mi, p, tr, nil, failed, tick)
	if mi.Pose != skin.Startled || p.VX != 0 {
		t.Fatalf("a failed command while it walks: %v, walking at %v, want Startled and stopped", mi.Pose, p.VX)
	}
	x := p.X
	if _, p, _ = untilRest(t, mi, p, tr); p.X != x {
		t.Errorf("it slid from column %d to %d after it flinched", x, p.X)
	}

	mi, p, tr = napping(t)
	if got, q := Think(mi, p, tr, nil, Senses{Ended: true, Took: time.Second}, tick); got.Pose != mi.Pose || q != p {
		t.Errorf("a short command that ended well: %v, want %v where it was", got.Pose, mi.Pose)
	}
	p.Air = true
	if got, _ := Think(NewMind(1), p, tr, nil, failed, tick); got.Pose == skin.Startled {
		t.Error("a pet in the air flinched")
	}
}

// A command that ran longTime or more and ended well makes a resting pet hop where it stands: a
// crouch, a jump, and back on its spot. A shorter one does nothing, nor one under a pet that
// could not land where it stands.
func TestHops(t *testing.T) {
	long := Senses{Ended: true, Took: longTime}
	mi, p, tr := napping(t)
	start := p
	var poses []skin.Pose
	var rose bool
	for i := 0; i == 0 || mi.Rest() == 0; i++ {
		if i == 100 {
			t.Fatalf("no rest after %d ticks; it showed %v", i, poses)
		}
		s := Senses{}
		if i == 0 {
			s = long
		}
		mi, p = Think(mi, p, tr, nil, s, tick)
		poses, rose = shown(poses, mi.Pose), rose || p.Y < start.Y
	}
	if want := []skin.Pose{skin.Land, skin.Jump, skin.Land, skin.Idle}; !slices.Equal(poses, want) || !rose || p.X != start.X || p.Y != start.Y {
		t.Errorf("a long command: %v, rose %t, ended at %d,%d; want %v, rising, back at %d,%d", poses, rose, p.X, p.Y, want, start.X, start.Y)
	}

	mi, p, tr = napping(t)
	if got, _ := Think(mi, p, tr, nil, Senses{Ended: true, Took: longTime - 100*time.Millisecond}, tick); got.Pose != mi.Pose {
		t.Errorf("a command of %v: %v, want it to rest on", longTime-100*time.Millisecond, got.Pose)
	}

	// On text with text above its feet it stays, but could not land there after a hop.
	_, under := parse(t, m(
		"................",
		"..cccccccccc....",
		"..cccccccccc....",
		"..cccccccccc....",
		"..##########....",
		"................",
		"................",
		"................",
	))
	stacked, _ := parse(t, m(
		"................",
		"................",
		"................",
		"..##########....",
		"..##########....",
		"................",
		"................",
		"................",
	))
	mi.act, mi.left = resting, time.Minute
	if got, _ := Think(mi, under, stacked, nil, long, tick); got.act != resting {
		t.Errorf("a pet that could not land where it stands hopped: %v", got.Pose)
	}
}

// A listed word in reach makes a resting pet pounce: a crouch, a jump that ends standing on the
// word's row, its first foot over the word. Out of reach, it only turns to it. It pounces at no
// other word for pounceGap.
func TestPounces(t *testing.T) {
	tr, _ := parse(t, blankMap(30, 16))
	for c := 15; c < 20; c++ {
		tr.Cells[12*tr.Cols+c] = Text // the word, on row 12
	}
	atRest := func() (Mind, Pet) {
		mi := NewMind(1)
		mi.act, mi.left = resting, time.Minute
		return mi, Pet{X: 18, Y: 32, W: 10, H: 6, FootL: 3, FootR: 7}
	}
	word := func(y int) Senses { return Senses{Changed: true, Word: 1, WordX: 15, WordY: y} }

	mi, p := atRest()
	mi, p = Think(mi, p, tr, nil, word(12), tick)
	mi, p, poses := untilRest(t, mi, p, tr)
	if want := []skin.Pose{skin.Land, skin.Jump, skin.Land, skin.Idle}; !slices.Equal(poses, want) || p.X != 12 || p.Y != 24 {
		t.Errorf("a word in reach: %v, at %d,%d; want %v, at 12,24 on the word", poses, p.X, p.Y, want)
	}
	// 5 s on, another word is let be.
	for i := 0; i < 5*12; i++ {
		mi, p = Think(mi, p, tr, nil, Senses{}, tick)
	}
	if got, _ := Think(mi, p, tr, nil, Senses{Changed: true, Word: 2, WordX: 3, WordY: 15}, tick); got.act != resting {
		t.Errorf("a second word 5 s after a pounce: %v, want it to rest on", got.Pose)
	}

	mi, p = atRest()
	if mi, _ = Think(mi, p, tr, nil, word(3), tick); mi.act != resting || mi.Pose != skin.Idle || !mi.Left {
		t.Errorf("a word out of reach: %v facing left %t, want it standing where it is, facing the word", mi.Pose, mi.Left)
	}
}
