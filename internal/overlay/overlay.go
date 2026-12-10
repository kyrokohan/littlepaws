// Package overlay draws pets into the user's terminal between the child's writes. It owns the
// injection rules in docs/DESIGN.md, and nothing else writes to the terminal.
package overlay

import (
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kyrokohan/littlepaws/internal/screen"
)

const (
	// interval is the least time between frames while pets are on screen: about one refresh.
	interval = 8 * time.Millisecond
	// maxQueue is how much of the child's output may wait for the terminal before the child waits.
	maxQueue = 1 << 20
)

// Overlay sits in the output path. Write, the pump, plays the child's output onto the shadow and
// queues it. A writer goroutine, the only thing that writes to the terminal, sends it on in
// frames: pets put back, the child's bytes, pets drawn again. It is safe for use by several
// goroutines.
type Overlay struct {
	mu     sync.Mutex
	room   sync.Cond // the queue has room, or the overlay closed
	term   io.Writer
	shadow *screen.Screen
	track  *tracker
	now    func() time.Time

	queue     []byte    // the child's output not yet sent on
	tailSince time.Time // when the queue's unfinished sequence began; zero when there is none
	want      []Cell    // what the pets look like now
	drawn     []Cell    // what is on the terminal now
	under     []byte    // what puts the drawn pets back, taken from the shadow as they were drawn
	repeat    []byte    // what writes the character before the cursor again, taken at the same time
	lastFrame time.Time // when pets were last put back or drawn
	lastIn    time.Time // when the child's output last came
	inSeq     bool      // the bytes sent so far end inside a sequence, so nothing of ours may follow yet
	closed    bool
	err       error // the terminal's first write error

	wake  chan struct{} // nudges the writer
	done  chan struct{} // closed once the writer has sent its last frame
	buf   []byte        // the frame being built, owned by the writer
	parts []part        // how buf divides into the child's bytes and ours, for tests
}

// part ends at end in the frame and is the child's bytes or ours.
type part struct {
	child bool
	end   int
}

// New returns an overlay writing to term, with shadow fed the same output. Its first write
// scrolls the terminal's old screen into scrollback, so the terminal and the blank shadow agree.
func New(term io.Writer, shadow *screen.Screen) *Overlay {
	o := newOverlay(term, shadow, time.Now)
	_, rows := shadow.Size()
	start := appendMove(nil, 0, rows-1)
	start = append(start, strings.Repeat("\n", rows)...)
	start = append(start, "\x1b[H"...)
	go o.run(start)
	return o
}

func newOverlay(term io.Writer, shadow *screen.Screen, now func() time.Time) *Overlay {
	o := &Overlay{
		term: term, shadow: shadow, track: newTracker(), now: now,
		wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
	o.room.L = &o.mu
	return o
}

// Write is the pump: it plays a chunk of the child's output onto the shadow and queues it,
// waiting only while the queue is full. The shadow is fed before the bytes are queued, so a frame
// built from the shadow matches the bytes sent before it.
func (o *Overlay) Write(p []byte) (int, error) {
	o.mu.Lock()
	for len(o.queue) >= maxQueue && !o.closed {
		o.room.Wait()
	}
	if o.closed {
		o.mu.Unlock()
		<-o.done
		return o.term.Write(p)
	}
	if o.err != nil {
		defer o.mu.Unlock()
		return 0, o.err
	}
	o.shadow.Write(p)
	o.lastIn = o.now()
	before := o.track.lastGround
	o.track.feed(p)
	switch {
	case o.track.ground():
		o.tailSince = time.Time{}
	case o.tailSince.IsZero() || o.track.lastGround != before:
		o.tailSince = o.now()
	}
	o.queue = append(o.queue, p...)
	o.mu.Unlock()
	o.kick()
	return len(p), nil
}

// Resize follows a new terminal size. The terminal may have reflowed its text, so pets drawn
// before are forgotten rather than put back, where other text may now be, and neither screen is
// trusted again until it is fully cleared.
func (o *Overlay) Resize(cols, rows int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if c, r := o.shadow.Size(); c == cols && r == rows {
		return
	}
	o.shadow.Resize(cols, rows)
	o.drawn, o.under, o.repeat = nil, o.under[:0], o.repeat[:0]
	o.track.lost = [2]bool{true, true}
}

// Show sets what the pets look like now. They are drawn when the rules allow.
func (o *Overlay) Show(cells []Cell) {
	o.mu.Lock()
	o.want = slices.Clone(cells)
	o.mu.Unlock()
	o.kick()
}

// Close sends what is queued, puts the pets back and draws no more. Writes after it pass
// straight through.
func (o *Overlay) Close() error {
	o.mu.Lock()
	o.closed = true
	o.room.Broadcast()
	o.mu.Unlock()
	o.kick()
	<-o.done
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.err
}

func (o *Overlay) kick() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// run is the writer: it writes start, then sends frames as they fall due until the overlay closes.
func (o *Overlay) run(start []byte) {
	defer close(o.done)
	o.write(start)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	for {
		wrote, next, last := o.step()
		if last {
			return
		}
		if wrote {
			continue
		}
		if next > 0 {
			timer.Reset(next)
		}
		select {
		case <-o.wake:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// step writes what is due now. next is how long until more falls due without a nudge, 0 for
// never; last reports the final frame, after Close.
func (o *Overlay) step() (wrote bool, next time.Duration, last bool) {
	o.mu.Lock()
	now := o.now()
	b, next, last := o.composeLocked(now)
	o.buf = b
	// Output waiting for the shadow is played on once the child has been quiet for an interval,
	// so it is not held in memory for longer than a frame.
	quiet := false
	if o.shadow.Pending() > 0 {
		if wait := o.lastIn.Add(interval).Sub(now); wait > 0 {
			if next == 0 || wait < next {
				next = wait
			}
		} else {
			quiet = true
		}
	}
	o.mu.Unlock()
	if quiet {
		o.shadow.Sync()
	}
	if len(b) == 0 {
		return false, next, last
	}
	o.write(b)
	return true, next, last
}

func (o *Overlay) write(b []byte) {
	if _, err := o.term.Write(b); err != nil {
		o.mu.Lock()
		if o.err == nil {
			o.err = err
		}
		o.mu.Unlock()
	}
}

// composeLocked builds the next frame: the pets put back, the child's queued bytes up to where
// its output was last between sequences, and the pets drawn again, all in one synchronized
// update. It returns an empty frame when nothing is due, and how long until something is.
func (o *Overlay) composeLocked(now time.Time) (b []byte, next time.Duration, last bool) {
	b = o.buf[:0]
	o.parts = o.parts[:0]
	q := o.queue
	qs := o.track.pos - int64(len(q))
	n := len(q)
	// cut reports that the bytes up to n end between sequences, so pets may be drawn after them.
	cut := o.track.ground()
	if !cut && o.track.lastGround >= qs && !o.closed && now.Sub(o.tailSince) < interval {
		// An unfinished sequence waits for its end, for at most one interval.
		n = int(o.track.lastGround - qs)
		cut = true
	}
	// Before the shadow is read, so that output between frames reaches it in one batch.
	if wait := o.lastFrame.Add(interval).Sub(now); wait > 0 && len(o.drawn) > 0 && !o.closed {
		return b, wait, false
	}
	var cells []Cell
	if cut && !o.closed {
		cells = o.allowedLocked()
	}

	if len(o.drawn) == 0 && len(cells) == 0 {
		// No pets before or after: the child's bytes go on as they are.
		b = append(b, q...)
		o.parts = append(o.parts, part{child: true, end: len(b)})
		o.consumeLocked(len(q))
		return b, 0, o.closed
	}
	if n == 0 && slices.Equal(cells, o.drawn) {
		return b, o.tailWaitLocked(now), false
	}

	switch {
	case !cut:
		// The child's bytes end inside a sequence, where nothing of ours may follow them.
		b = o.appendPetsLocked(b, true, q[:n], nil)
		o.parts = append(o.parts, part{end: len(b)})
		b = append(b, q[:n]...)
		o.parts = append(o.parts, part{child: true, end: len(b)})
	case o.inSeq:
		// The child's bytes finish a sequence sent before; pets were off, so none go back.
		b = o.appendChildLocked(b, q[:n], qs)
		b = append(b, "\x1b[?2026h"...)
		b = o.appendPetsLocked(b, false, nil, cells)
		b = o.appendSyncEndLocked(b)
	case n > 0:
		b = append(b, "\x1b[?2026h"...)
		b = o.appendPetsLocked(b, true, q[:n], nil)
		o.parts = append(o.parts, part{end: len(b)})
		b = o.appendChildLocked(b, q[:n], qs)
		b = o.appendPetsLocked(b, false, nil, cells)
		b = o.appendSyncEndLocked(b)
	default:
		b = append(b, "\x1b[?2026h"...)
		b = o.appendPetsLocked(b, true, nil, cells)
		b = o.appendSyncEndLocked(b)
	}
	o.drawn = cells
	o.lastFrame = now
	o.consumeLocked(n)
	return b, o.tailWaitLocked(now), o.closed
}

// appendPetsLocked appends, between one cursor save and restore, the drawn pets put back if back
// is set, then cells drawn, keeping what puts them back. Any change is a full put-back and a full
// draw: a wide character put back beside a pet cell that stays would erase it. child is what the
// frame sends next. It appends nothing when there is nothing to do.
func (o *Overlay) appendPetsLocked(b []byte, back bool, child []byte, cells []Cell) []byte {
	start := len(b)
	b = append(b, "\x1b7"...)
	if back {
		b = append(b, o.under...)
		// A repeat (CSI b) repeats the last character printed, which is now ours, so the child's
		// is written again: before a repeat, and before output that may bring one.
		if len(child) > 0 && mayRepeat(child) || len(child) == 0 && len(cells) == 0 {
			b = append(b, o.repeat...)
		}
		o.under, o.repeat = o.under[:0], o.repeat[:0]
	}
	if len(cells) > 0 {
		for _, c := range cells {
			o.under = o.shadow.AppendRestore(o.under, c.X, c.Y)
		}
		if cx, cy := o.shadow.Cursor(); cx > 0 && o.shadow.At(cx-1, cy) == screen.Text {
			o.repeat = o.shadow.AppendRestore(o.repeat, cx-1, cy)
		}
		b = appendCells(b, cells)
	}
	if len(b) == start+2 {
		return b[:start]
	}
	return append(b, "\x1b[m\x1b8"...)
}

// mayRepeat reports whether b starts with a repeat of the last character, CSI digits b, or may
// once more of it comes.
func mayRepeat(b []byte) bool {
	for i, c := range b {
		switch {
		case i == 0:
			if c != 0x1b {
				return false
			}
		case i == 1:
			if c != '[' {
				return false
			}
		case c == 'b':
			return true
		case c < '0' || c > '9':
			return false
		}
	}
	return true
}

// appendChildLocked appends the child's bytes, which start at position qs of its output, and
// opens our synchronized update again after each sequence of the child's that may end it.
func (o *Overlay) appendChildLocked(b, child []byte, qs int64) []byte {
	from := 0
	for _, e := range o.track.syncEnds {
		i := int(e - qs)
		if i <= from || i > len(child) {
			continue
		}
		b = append(b, child[from:i]...)
		o.parts = append(o.parts, part{child: true, end: len(b)})
		b = append(b, "\x1b[?2026h"...)
		o.parts = append(o.parts, part{end: len(b)})
		from = i
	}
	b = append(b, child[from:]...)
	o.parts = append(o.parts, part{child: true, end: len(b)})
	return b
}

// appendSyncEndLocked ends our synchronized update, unless the child's own is open: ours never
// ends theirs.
func (o *Overlay) appendSyncEndLocked(b []byte) []byte {
	if !o.track.sync {
		b = append(b, "\x1b[?2026l"...)
	}
	o.parts = append(o.parts, part{end: len(b)})
	return b
}

// consumeLocked drops the first n queued bytes, which have been sent.
func (o *Overlay) consumeLocked(n int) {
	if n > 0 {
		o.inSeq = o.track.pos-int64(len(o.queue)-n) != o.track.lastGround
	}
	o.queue = append(o.queue[:0], o.queue[n:]...)
	o.track.dropSyncEnds(o.track.pos - int64(len(o.queue)))
	o.room.Broadcast()
}

// tailWaitLocked is how long the queue's unfinished sequence may still wait, 0 when there is none.
func (o *Overlay) tailWaitLocked(now time.Time) time.Duration {
	if len(o.queue) == 0 {
		return 0
	}
	return max(o.tailSince.Add(interval).Sub(now), time.Nanosecond)
}

// allowedLocked is the part of the pets that may be drawn after the bytes sent so far: cells the
// shadow is sure of, while no state of rule 6 holds. It reads the shadow, which has also seen any
// unfinished sequence held back, and such a tail changes nothing in its grid.
// shortcut: a control character inside a held sequence, such as a line feed, does move the
// shadow's cursor early; output that does that is malformed and rare.
func (o *Overlay) allowedLocked() []Cell {
	// Checked before the shadow is read, which makes it catch up.
	if len(o.want) == 0 || o.track.unsafe() {
		return nil
	}
	cols, rows := o.shadow.Size()
	// A cursor at the right edge may be waiting to wrap, which a restore can lose. After a wide
	// character there, cvt reports it one column short of the last.
	cx, cy := o.shadow.Cursor()
	if cx >= cols-2 {
		return nil
	}
	var cells []Cell
	for _, c := range o.want {
		// The last column is left alone: a character there leaves the cursor waiting to wrap.
		if c.X < 0 || c.Y < 0 || c.X >= cols-1 || c.Y >= rows || (c.X == cx && c.Y == cy) {
			continue
		}
		if o.shadow.At(c.X, c.Y) != screen.Unsure {
			cells = append(cells, c)
		}
	}
	return cells
}
