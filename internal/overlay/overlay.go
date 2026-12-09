// Package overlay draws pets into the user's terminal between the child's writes. It owns the
// injection rules in docs/DESIGN.md, and nothing else writes to the terminal.
package overlay

import (
	"io"
	"slices"
	"sync"
	"time"

	"github.com/kyrokohan/littlepaws/internal/screen"
)

// quiet is how long the child's output must pause before pets are drawn again.
const quiet = 50 * time.Millisecond

// Overlay sits in the output path: the child's output passes through it to the terminal and
// the shadow screen, and pets are drawn when the rules allow. It is safe for use by several
// goroutines.
type Overlay struct {
	mu      sync.Mutex
	term    io.Writer
	shadow  *screen.Screen
	track   *tracker
	want    []Cell // what the pets look like now
	drawn   []Cell // what is on the terminal now
	lastOut time.Time
	stale   bool // the shadow may not match the terminal until the next full clear
	closed  bool
	now     func() time.Time
	timer   *time.Timer // nil in tests, which call sync themselves
}

// New returns an overlay writing to term, with shadow fed the same output.
func New(term io.Writer, shadow *screen.Screen) *Overlay {
	o := newOverlay(term, shadow, time.Now)
	o.timer = time.AfterFunc(time.Hour, o.sync)
	o.timer.Stop()
	return o
}

func newOverlay(term io.Writer, shadow *screen.Screen, now func() time.Time) *Overlay {
	// The shadow starts blank, but the terminal still shows what was there before littlepaws.
	return &Overlay{term: term, shadow: shadow, track: newTracker(), now: now, stale: true}
}

// Write passes a chunk of the child's output on: pets are erased first, so none scrolls into
// scrollback, then the terminal gets the chunk, then the shadow.
func (o *Overlay) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.eraseLocked(); err != nil {
		return 0, err
	}
	n, err := o.term.Write(p)
	o.shadow.Write(p)
	o.track.feed(p)
	if o.track.cleared {
		o.track.cleared = false
		o.stale = false
	}
	o.lastOut = o.now()
	o.wakeLocked(quiet)
	return n, err
}

// Resize follows a new terminal size. The terminal may have reflowed its text, so pets drawn
// before are forgotten rather than erased, where text may now be, and the shadow is not
// trusted again until the next full clear.
func (o *Overlay) Resize(cols, rows int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if c, r := o.shadow.Size(); c == cols && r == rows {
		return
	}
	o.shadow.Resize(cols, rows)
	o.drawn = nil
	o.stale = true
}

// Show sets what the pets look like now. They are drawn when the rules allow.
func (o *Overlay) Show(cells []Cell) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.want = slices.Clone(cells)
	o.syncLocked()
}

// Close erases the pets and draws no more.
func (o *Overlay) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	if o.timer != nil {
		o.timer.Stop()
	}
	return o.eraseLocked()
}

func (o *Overlay) sync() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.syncLocked()
}

// syncLocked brings the terminal to what the rules allow of the pets, writing nothing when that
// is already shown.
func (o *Overlay) syncLocked() {
	if o.closed {
		return
	}
	if wait := o.lastOut.Add(quiet).Sub(o.now()); wait > 0 {
		o.wakeLocked(wait)
		return
	}
	cells := o.allowedLocked()
	if slices.Equal(cells, o.drawn) {
		return
	}
	o.term.Write(appendFrame(nil, o.drawn, cells))
	o.drawn = cells
}

// allowedLocked is the part of the pets that may be drawn now, by rules 1, 4 and 5.
func (o *Overlay) allowedLocked() []Cell {
	cols, rows := o.shadow.Size()
	cx, cy := o.shadow.Cursor()
	t := o.track
	if o.stale || !t.ground() || t.savedCursor || t.origin || t.insert || t.sync ||
		t.regionSet(rows) || o.shadow.AltScreen() || cx >= cols-1 {
		return nil
	}
	var cells []Cell
	plain := map[int]bool{}
	for _, c := range o.want {
		// The last column is left alone: a character there leaves the cursor waiting to wrap.
		if c.X < 0 || c.Y < 0 || c.X >= cols-1 || c.Y >= rows || (c.X == cx && c.Y == cy) {
			continue
		}
		if o.shadow.At(c.X, c.Y) != screen.Blank {
			continue
		}
		p, ok := plain[c.Y]
		if !ok {
			p = o.shadow.Plain(c.Y)
			plain[c.Y] = p
		}
		if p {
			cells = append(cells, c)
		}
	}
	return cells
}

// eraseLocked takes the pets off the terminal. Pets are drawn only between sequences, and any
// output erases them first, so the output is still between sequences here.
func (o *Overlay) eraseLocked() error {
	if len(o.drawn) == 0 {
		return nil
	}
	_, err := o.term.Write(appendFrame(nil, o.drawn, nil))
	o.drawn = nil
	return err
}

// wakeLocked syncs again after d.
func (o *Overlay) wakeLocked(d time.Duration) {
	if o.timer != nil {
		o.timer.Reset(d)
	}
}
