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
	walkSpeed  = 6.0 // columns a second
	restMin    = 4 * time.Second
	restMax    = 10 * time.Second
	strollMin  = 3 // columns
	strollMax  = 12
	crouchTime = 2 * Tick
	landTime   = 3 * Tick
)

// act is what a mind is doing.
type act uint8

const (
	inAir act = iota // falling or jumping: physics has it
	landing
	resting
	crouching // before a jump
	strolling
)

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
	rng    rand.PCG
}

// NewMind is a mind whose choices come from seed. Its pet starts in the air.
func NewMind(seed uint64) Mind { return Mind{rng: *rand.NewPCG(seed, 0)} }

// Think moves p by dt over t, with the other pets' boxes in taken, and picks what it does next
// and how it shows. Physics gets at most two ticks of dt, so a pet stepped after a long pause
// does not cross the screen in one step; the mind's own timers take all of it.
func Think(m Mind, p Pet, t Terrain, taken []Box, dt time.Duration) (Mind, Pet) {
	switch m.act {
	case landing:
		if m.left -= dt; m.left <= 0 {
			m = m.rest()
		}
	case resting:
		if m.left -= dt; m.left <= 0 {
			m, p = m.choose(p, t, taken)
		}
	case crouching:
		if m.left -= dt; m.left <= 0 {
			p, m.act = Jump(p, m.tx, m.ty), inAir
		}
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

// Rest is how long the pet will stay as it is: the rest it has left, or 0 while it moves.
func (m Mind) Rest() time.Duration {
	if m.act != resting {
		return 0
	}
	return m.left
}

// rest starts a rest of a random length.
func (m Mind) rest() Mind {
	m.act = resting
	m.left = restMin + time.Duration(m.rng.Uint64()%uint64(restMax-restMin+1))
	return m
}

// choose ends a rest: a crouch before a jump to a better spot in reach, or else a stroll of a
// random length in a random direction.
func (m Mind) choose(p Pet, t Terrain, taken []Box) (Mind, Pet) {
	if x, y, ok := Perch(p, t, taken); ok && (x != p.X || y != p.Y) {
		m.act, m.left, m.tx, m.ty = crouching, crouchTime, x, y
		if x != p.X {
			m.Left = x < p.X
		}
		return m, p
	}
	m.act = strolling
	m.cols = strollMin + int(m.rng.Uint64()%(strollMax-strollMin+1))
	m.Left = m.rng.Uint64()%2 == 0
	p.VX = walkSpeed
	if m.Left {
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
	case strolling:
		m.Pose, m.Frame = skin.Walk, p.X
	default:
		m.Pose = skin.Idle
	}
	return m
}
