package pet

import (
	"math/rand/v2"
	"time"

	"github.com/kyrokohan/littlepaws/internal/skin"
)

// Tick is how often a moving pet is stepped.
const Tick = time.Second / 12

// The brain's timings, first guesses to be tuned by eye.
const (
	walkSpeed   = 6.0 // columns a second
	restMin     = 4 * time.Second
	restMax     = 10 * time.Second
	strollMin   = 3 // columns
	strollMax   = 12
	crouchTime  = 2 * Tick
	landTime    = 3 * Tick
	typingGap   = 6 // columns: typing closer than this to a pet sends it away
	calmTime    = 2 * time.Second
	sitAfter    = 3 * time.Second  // into a rest, it sits
	loafAfter   = 12 * time.Second // and then loafs
	napOdds     = 4                // one rest in napOdds is a nap
	napMin      = 30 * time.Second
	napMax      = 90 * time.Second
	purrTime    = 1500 * time.Millisecond // a pet purrs this long when petted
	startleTime = 5 * Tick                // a pet whose ground goes hangs startled this long
	quietTime   = 10 * time.Second        // a change after this long with no key and no change makes a resting pet look
	lookTime    = sitAfter                // and it looks this long before it chooses again
	sleepyAfter = 90 * time.Second        // after this long quiet, a rest that ends starts again where it is
	sleepyRest  = 30 * time.Second        // how long each of those rests lasts
	longTime    = 5 * time.Second         // a command that ran this long and ends well makes a resting pet hop
	pounceGap   = 10 * time.Second        // after a pounce at a word, a pet pounces at no other for this long
)

// act is what a mind is doing.
type act uint8

const (
	inAir act = iota // falling or jumping: physics has it
	landing
	resting
	crouching // before a jump
	strolling
	startled // its ground went: it hangs in place, then falls
)

// Senses is what a pet senses besides the terrain: how many times keys went to the shell since
// its last step, never which keys, whether the terrain or the cursor changed since then, and
// whether a command the shell marked ended, with its exit status and how long it ran, and a
// listed word that newly shows: its number, from 1, and the cell it starts in.
type Senses struct {
	Keys         int
	Changed      bool
	Ended        bool
	Status       int
	Took         time.Duration
	Word         int
	WordX, WordY int
}

// Mind is what a pet is doing and how it shows it: the pose, frame and facing to draw, and the
// state behind them. It is a plain value: tests compare minds with ==.
type Mind struct {
	Pose  skin.Pose
	Frame int
	Left  bool // facing left

	act    act
	left   time.Duration // how long a landing, a rest or a crouch still lasts
	cols   int           // columns still to stroll
	tx, ty int           // where the crouch jumps to
	calm   time.Duration // how long until typing near it can send it away again
	rested time.Duration // how long the rest has lasted
	purr   time.Duration // how long it still purrs
	quiet  time.Duration // how long since a key or a change
	cool   time.Duration // how long until it may pounce at a word again
	rng    rand.PCG
}

// NewMind is a mind whose choices come from seed. Its pet starts in the air.
func NewMind(seed uint64) Mind { return Mind{rng: *rand.NewPCG(seed, 0)} }

// Think moves p by dt over t, with the other pets' boxes in taken and what it senses in s, and
// picks what it does next and how it shows. Physics gets at most two ticks of dt, so a pet
// stepped after a long pause does not cross the screen in one step; the mind's own timers take
// all of it.
func Think(m Mind, p Pet, t Terrain, taken []Box, s Senses, dt time.Duration) (Mind, Pet) {
	m.calm = max(m.calm-dt, 0)
	m.purr = max(m.purr-dt, 0)
	m.cool = max(m.cool-dt, 0)
	// All of dt is quiet up to this step, however long it slept, and this step's senses end it.
	quiet := m.quiet + dt
	m.quiet = quiet
	if s.Keys > 0 || s.Changed {
		m.quiet = 0
	}
	if m.act == startled {
		if m.left -= dt; m.left > 0 {
			return m.show(p), p
		}
		// Physics has it now: it falls, or settles if its ground came back.
		m.act = inAir
	} else if !p.Air && m.act != inAir && (s.Ended && s.Status != 0 || !t.stays(p, p.X, p.Y)) {
		// Its ground went, or a command failed: it flinches in place, and stops any walk, so it
		// does not slide on when it lands. Before physics, and with none of this step's time
		// spent, so a step after a long sleep still shows it.
		p.VX, p.fx = 0, 0
		m.act, m.left = startled, startleTime
		return m.show(p), p
	}
	switch m.act {
	case landing:
		if m.left -= dt; m.left <= 0 {
			m = m.rest()
		}
	case resting:
		m.rested += dt
		switch m.left -= dt; {
		case s.Ended && s.Took >= longTime && t.lands(p, p.X, p.Y):
			// A long command ended well (a failure flinched above): it hops where it stands.
			m = m.crouch(p, p.X, p.Y)
		case s.Word > 0 && m.cool == 0:
			m = m.pounce(p, t, s.WordX, s.WordY)
		case (s.Keys > 0 || s.Changed) && quiet >= quietTime:
			// Curious: it stands, faces the cursor, and chooses again a little later. A key counts
			// as a change does: on Enter zsh first writes a mode change, so the key's step sees no
			// change, and the change's step no longer sees the quiet.
			m.rested, m.left = 0, lookTime
			m.Left = t.CursorX < p.X+p.W/2
		case m.left > 0:
		case m.quiet >= sleepyAfter:
			// Sleepy: it stays as it is, and so writes nothing, until a key or a change.
			m.left = sleepyRest
		default:
			m, p = m.choose(p, t, taken)
		}
	case crouching:
		if m.left -= dt; m.left <= 0 {
			p, m.act = Jump(p, m.tx, m.ty), inAir
		}
	}
	if s.Keys > 0 && m.calm == 0 && !p.Air && m.act != inAir && m.act != crouching && t.near(p) {
		m, p = m.stepAway(p, t, taken)
	}
	x := p.X
	p = Step(p, t, taken, min(dt, 2*Tick))
	switch {
	case p.Air:
		// Also when its ground went, whatever it was doing.
		m.act = inAir
	case m.act == inAir:
		m.act, m.left = landing, landTime
	case m.act == strolling:
		m.cols -= max(p.X-x, x-p.X)
		if p.VX == 0 || m.cols <= 0 {
			p.VX, p.fx = 0, 0
			m = m.rest()
		}
	}
	return m.show(p), p
}

// Rest is how long the pet will stay as it is: until it sits, loafs, ends its rest or stops
// purring, or 0 while it moves.
func (m Mind) Rest() time.Duration {
	if m.act != resting {
		return 0
	}
	rest := m.left
	switch {
	case m.rested < sitAfter:
		rest = min(rest, sitAfter-m.rested)
	case m.rested < loafAfter:
		rest = min(rest, loafAfter-m.rested)
	}
	if m.purr > 0 {
		rest = min(rest, m.purr)
	}
	return rest
}

// Petted is m petted: it purrs for a moment, whatever it is doing, and does nothing else for it.
func (m Mind) Petted() Mind {
	m.purr = purrTime
	return m
}

// Purring reports whether the pet still purrs from its last petting.
func (m Mind) Purring() bool { return m.purr > 0 }

// rest starts a rest of a random length: one in napOdds a nap.
func (m Mind) rest() Mind {
	m.act, m.rested = resting, 0
	lo, hi := restMin, restMax
	if m.rng.Uint64()%napOdds == 0 {
		lo, hi = napMin, napMax
	}
	m.left = lo + time.Duration(m.rng.Uint64()%uint64(hi-lo+1))
	return m
}

// choose ends a rest: a crouch before a jump to a better spot in reach, or else a stroll of a
// random length in a random direction.
func (m Mind) choose(p Pet, t Terrain, taken []Box) (Mind, Pet) {
	if x, y, ok := Perch(p, t, taken); ok && (x != p.X || y != p.Y) {
		return m.crouch(p, x, y), p
	}
	cols := strollMin + int(m.rng.Uint64()%(strollMax-strollMin+1))
	return m.stroll(p, m.rng.Uint64()%2 == 0, cols)
}

// stepAway leaves typing near p: a crouch before a jump to a better spot, which Perch ranks off
// the cursor's row, or else a walk away from the cursor until it is typingGap columns clear. It
// does not try again until it has been calm for a while, so a cornered pet does not twitch.
func (m Mind) stepAway(p Pet, t Terrain, taken []Box) (Mind, Pet) {
	m.calm = calmTime
	if x, y, ok := Perch(p, t, taken); ok && (x != p.X || y != p.Y) {
		return m.crouch(p, x, y), p
	}
	if t.CursorX >= p.X+p.W/2 {
		return m.stroll(p, true, p.X+p.W+typingGap-t.CursorX)
	}
	return m.stroll(p, false, t.CursorX+typingGap+1-p.X)
}

// near reports whether t's cursor is on a row of p's box and within typingGap columns of it. The
// row under its feet, where a pet on the command line stands, is not one of them.
func (t Terrain) near(p Pet) bool {
	b := p.Box()
	return t.CursorY >= b.Y>>1 && t.CursorY <= (b.Y+b.H-1)>>1 &&
		t.CursorX >= p.X-typingGap && t.CursorX < p.X+p.W+typingGap
}

// pounce starts a crouch before a jump at the word whose first cell is x, y: feet on the top
// edge of its row, the first foot over its first letter. Out of reach, it only stands and faces
// the word. Either way it pounces at no other word for pounceGap.
func (m Mind) pounce(p Pet, t Terrain, x, y int) Mind {
	m.cool = pounceGap
	if y*2 < p.H || !reaches(p, y*2) {
		m.rested, m.left = 0, lookTime
		m.Left = x < p.X+p.W/2
		return m
	}
	return m.crouch(p, max(min(x-p.FootL, t.Cols-1-p.W), 0), y*2)
}

// crouch starts a crouch before a jump to the spot with its box's left column at x and its feet
// on half row y, facing it.
func (m Mind) crouch(p Pet, x, y int) Mind {
	m.act, m.left, m.tx, m.ty = crouching, crouchTime, x, y
	if x != p.X {
		m.Left = x < p.X
	}
	return m
}

// stroll starts a walk of cols columns, to the left or the right.
func (m Mind) stroll(p Pet, left bool, cols int) (Mind, Pet) {
	m.act, m.cols, m.Left = strolling, cols, left
	p.VX = walkSpeed
	if left {
		p.VX = -walkSpeed
	}
	return m, p
}

// show picks the pose and frame for what m is doing. A walk shows the frame of its column, so
// the legs follow the distance.
func (m Mind) show(p Pet) Mind {
	m.Frame = 0
	switch m.act {
	case inAir:
		m.Pose = skin.Fall
		if p.jump.dur > 0 {
			m.Pose = skin.Jump
		}
	case landing, crouching:
		m.Pose = skin.Land
	case startled:
		m.Pose = skin.Startled
	case strolling:
		m.Pose, m.Frame = skin.Walk, p.X
	case resting:
		switch {
		case m.rested >= loafAfter:
			m.Pose = skin.Sleep
		case m.rested >= sitAfter:
			m.Pose = skin.Sit
		default:
			m.Pose = skin.Idle
		}
	default:
		m.Pose = skin.Idle
	}
	return m
}
