// Package overlay draws pets into the user's terminal between the child's writes. It owns the
// injection rules in docs/DESIGN.md, and nothing else writes to the terminal.
package overlay

import (
	"errors"
	"fmt"
	"io"
	"runtime/debug"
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
	// settle is how long after the last resize nothing is drawn, so a drag leaves no trail.
	settle = 250 * time.Millisecond
	// hush is how long the child must have been quiet before rule 9's request goes.
	hush = 16 * time.Millisecond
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
	left      bool  // the leave bytes went out, after the last frame
	err       error // the terminal's first write error
	dead      bool  // littlepaws' own code failed: nothing reads the shadow or the tracker again
	failure   error // the first such failure, with its stack

	// Commands the shell marked (OSC 133), for the pets' reactions.
	began  time.Time // when the command now running started; zero when none is
	ended  bool      // a command ended since Ended was last called
	status int       // its exit status
	took   time.Duration

	// Rule 8: where the terminal's cursor is, asked so that a terminal that changed its screen by
	// itself (Cmd+K) is followed.
	asked   func(ours bool) // tells the key filter a request is about to reach the terminal; nil: never ask
	open    bool            // our request has had no answer yet
	expect  expectation     // what the answer should say
	gen     uint64          // counts writes, frames and resizes: an answer that crossed one is dropped
	touched []bool          // per cell: a pet drew there, or a put-back may have, since the last matching answer
	repair  bool            // the terminal cleared to the cursor: the next frame is due now

	// Rule 9: after a resize, a screen is started again from the child's first cursor position or
	// from the terminal's answer to one request of ours, sent alone.
	resizedAt time.Time // when the window last changed size
	askedOnce bool      // rule 9's request went since the child last wrote

	wake  chan struct{}   // nudges the writer
	nudge chan<- struct{} // told of output and resizes, for the pets' loop; nil: no one
	done  chan struct{}   // closed once the writer has sent its last frame
	buf   []byte          // the frame being built, owned by the writer
	parts []part          // how buf divides into the child's bytes and ours, for tests
}

// expectation is what the terminal should answer to our request: the shadow's cursor when it
// was asked, and gen then.
type expectation struct {
	x, y    int
	colOK   bool // the cursor's row is sure up to the cursor, so its column is comparable
	gen     uint64
	relearn bool // rule 9's request, sent alone: the answer is where the screen starts again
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
	if err := o.err; err != nil {
		o.mu.Unlock()
		return 0, err
	}
	o.guardLocked(func() bool { o.pumpLocked(p); return false })
	nudge := o.nudge
	o.mu.Unlock()
	o.kick()
	tell(nudge)
	return len(p), nil
}

// pumpLocked plays p onto the shadow and the tracker, and queues it. p is queued even if they
// fail on it: it is the child's.
func (o *Overlay) pumpLocked(p []byte) {
	defer func() { o.queue = append(o.queue, p...) }()
	o.shadow.Write(p)
	o.lastIn = o.now()
	o.gen++
	o.askedOnce = false
	before := o.track.lastGround
	o.track.feed(p)
	for _, m := range o.track.marks {
		switch {
		case !m.end:
			o.began = o.lastIn
		case !o.began.IsZero():
			// An end with no start before it (the first prompt, an empty line) is nothing.
			o.ended, o.status, o.took, o.began = true, m.status, o.lastIn.Sub(o.began), time.Time{}
		}
	}
	o.track.marks = o.track.marks[:0]
	switch {
	case o.track.ground():
		o.tailSince = time.Time{}
	case o.tailSince.IsZero() || o.track.lastGround != before:
		o.tailSince = o.now()
	}
}

// guardLocked runs f, which needs the lock, and reports what it does. If f panics, the overlay is
// dead and it reports true: a fault in littlepaws' own code stops the drawing, not the shell.
func (o *Overlay) guardLocked(f func() bool) (r bool) {
	defer func() {
		if v := recover(); v != nil {
			o.failLocked(v, debug.Stack())
			r = true
		}
	}()
	return f()
}

// Fail makes the overlay dead after a fault elsewhere in littlepaws' own code, such as the pets'
// loop, with v what it panicked with and stack where.
func (o *Overlay) Fail(v any, stack []byte) {
	o.mu.Lock()
	o.failLocked(v, stack)
	o.mu.Unlock()
}

// failLocked makes the overlay dead, keeping the first failure. As after Close, the writer sends
// what is queued with the pets put back, and output passes straight through after; but nothing
// reads the shadow or the tracker again, which may have stopped half way through a chunk.
func (o *Overlay) failLocked(v any, stack []byte) {
	if o.failure == nil {
		o.failure = fmt.Errorf("stopped drawing after a fault: %v\n%s", v, stack)
	}
	o.dead, o.closed = true, true
	o.room.Broadcast()
	o.kick()
}

// Ended reports the last command the shell marked as ended since it was last called: its exit
// status and how long it ran.
func (o *Overlay) Ended() (status int, took time.Duration, ok bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.ended {
		return 0, 0, false
	}
	o.ended = false
	return o.status, o.took, true
}

// Resize follows a new terminal size. The terminal may have reflowed its text, so pets drawn
// before are forgotten rather than put back, where other text may now be, and neither screen is
// trusted again until rule 9 starts it again.
func (o *Overlay) Resize(cols, rows int) {
	o.mu.Lock()
	changed := o.guardLocked(func() bool { return o.resizeLocked(cols, rows) })
	nudge := o.nudge
	o.mu.Unlock()
	if changed {
		o.kick()
		tell(nudge)
	}
}

// resizeLocked is Resize, and reports whether the size changed.
func (o *Overlay) resizeLocked(cols, rows int) bool {
	if o.dead {
		return false
	}
	if c, r := o.shadow.Size(); c == cols && r == rows {
		return false
	}
	o.shadow.Resize(cols, rows)
	o.drawn, o.under, o.repeat = nil, o.under[:0], o.repeat[:0]
	o.track.resized = [2]bool{true, true}
	o.resizedAt = o.now()
	o.gen++
	o.touched, o.repair = nil, false
	return true
}

// Nudge has each write of output and each resize tell c, without waiting when c is full.
func (o *Overlay) Nudge(c chan<- struct{}) {
	o.mu.Lock()
	o.nudge = c
	o.mu.Unlock()
}

// tell sends on c unless it is full or nil.
func tell(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Ask has each frame that draws pets end with a cursor position request when rule 8 allows,
// calling asked first for each request that reaches the terminal, the child's and ours, in order.
func (o *Overlay) Ask(asked func(ours bool)) {
	o.mu.Lock()
	o.asked = asked
	o.mu.Unlock()
}

// CursorAt is the terminal's answer to our request: its cursor's column and row. Compared with
// what the shadow had when it was asked, it tells whether the terminal cleared to the cursor.
func (o *Overlay) CursorAt(x, y int) {
	o.mu.Lock()
	due := o.guardLocked(func() bool { return o.cursorAtLocked(x, y) })
	o.mu.Unlock()
	if due {
		o.kick()
	}
}

// cursorAtLocked acts on an answer, and reports a repair frame due.
func (o *Overlay) cursorAtLocked(x, y int) bool {
	if !o.open {
		return false
	}
	o.open = false
	e := o.expect
	if e.gen != o.gen || o.closed {
		// Output, a frame or a resize came between: the next frame that may ask does, and rule 9's
		// request, which waited for this answer, may go.
		return o.track.resized[o.track.screen()]
	}
	if e.relearn {
		return o.relearnAtLocked(x, y)
	}
	switch {
	case y == e.y:
		// A column alone may differ by a disputed width on this row, which stays on this row.
		cols, rows := o.shadow.Size()
		o.touched = o.touched[:0]
		for _, c := range o.drawn {
			o.touchLocked(c.X, c.Y, cols, rows)
		}
		o.touchLocked(e.x-1, e.y, cols, rows)
		return false
	case y == 0 && e.y > 0 && (x == e.x || !e.colOK) && o.shadow.CursorLineToTop():
		// Nothing is above the terminal's cursor: it deleted the rows above it, as Cmd+K does
		// in Ghostty, and the shadow has just done the same.
		o.rebuildLocked(e.y)
		return true
	default:
		// The shadow is wrong in a way not known, until the next full clear.
		o.track.lost[o.track.screen()] = true
		o.drawn, o.under, o.repeat = nil, o.under[:0], o.repeat[:0]
		o.touched = o.touched[:0]
		return false
	}
}

// relearnAtLocked starts the screen in use again from the terminal's answer to rule 9's request,
// and reports a frame due. An answer in the last two columns is dropped: a wrap may be waiting
// there that the answer does not show, and cvt reports a wide character at the edge one short.
func (o *Overlay) relearnAtLocked(x, y int) bool {
	if cols, _ := o.shadow.Size(); x >= cols-2 || !o.shadow.Forget(x, y) {
		return false
	}
	o.track.resized[o.track.screen()] = false
	return true
}

// rebuildLocked makes the next put-back write the shadow's text, after it dropped d rows, into
// every touched cell and the cell d rows above it, where the terminal moved what was there. What
// put back the pets before was taken from the shadow before the shift.
func (o *Overlay) rebuildLocked(d int) {
	cols, _ := o.shadow.Size()
	o.under, o.repeat = o.under[:0], o.repeat[:0]
	for i, t := range o.touched {
		if !t {
			continue
		}
		x, y := i%cols, i/cols
		o.under = o.appendSureLocked(o.under, x, y)
		if y >= d {
			o.under = o.appendSureLocked(o.under, x, y-d)
		}
	}
	o.repair = true
}

// appendSureLocked appends what puts the cell at x, y back, unless the shadow is unsure of it.
func (o *Overlay) appendSureLocked(b []byte, x, y int) []byte {
	if o.shadow.At(x, y) == screen.Unsure {
		return b
	}
	return o.shadow.AppendRestore(b, x, y)
}

// touchLocked marks the cell at x, y touched, sizing the marks to the screen first.
func (o *Overlay) touchLocked(x, y, cols, rows int) {
	if len(o.touched) != cols*rows {
		o.touched = make([]bool, cols*rows)
	}
	if x >= 0 && y >= 0 && x < cols && y < rows {
		o.touched[y*cols+x] = true
	}
}

// Show sets what the pets look like now. They are drawn when the rules allow.
func (o *Overlay) Show(cells []Cell) {
	o.mu.Lock()
	o.want = slices.Clone(cells)
	o.mu.Unlock()
	o.kick()
}

// Close sends what is queued, puts the pets back and draws no more, then leaves the terminal as a
// shell expects it, once. Writes after it pass straight through. It reports the terminal's first
// write error and any fault in littlepaws' own code.
func (o *Overlay) Close() error {
	o.mu.Lock()
	o.closed = true
	o.room.Broadcast()
	o.mu.Unlock()
	o.kick()
	<-o.done
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.left {
		o.left = true
		b := []byte("\x1b[m\x1b[?25h")
		if !o.dead {
			b = o.track.appendLeave(nil)
		}
		o.parts = append(o.parts[:0], part{end: len(b)})
		if _, err := o.term.Write(b); err != nil && o.err == nil {
			o.err = err
		}
	}
	return errors.Join(o.err, o.failure)
}

func (o *Overlay) kick() { tell(o.wake) }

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
	locked := true
	defer func() {
		if v := recover(); v != nil {
			if !locked {
				o.mu.Lock()
			}
			again := o.dead
			o.failLocked(v, debug.Stack())
			o.mu.Unlock()
			// The next step sends the last frame; after a fault in that, there is none.
			wrote, next, last = true, 0, again
		}
	}()
	if o.dead {
		b := o.deadFrameLocked(o.buf[:0])
		o.buf = b
		o.mu.Unlock()
		locked = false
		if len(b) > 0 {
			o.write(b)
		}
		return len(b) > 0, 0, true
	}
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
	locked = false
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

// deadFrameLocked is the last frame after a fault: the pets put back, from bytes taken when they
// were drawn, then the queue as it is.
func (o *Overlay) deadFrameLocked(b []byte) []byte {
	o.parts = o.parts[:0]
	b = o.appendPetsLocked(b, true, o.queue, nil)
	o.parts = append(o.parts, part{end: len(b)})
	b = append(b, o.queue...)
	o.parts = append(o.parts, part{child: true, end: len(b)})
	o.queue, o.drawn = o.queue[:0], nil
	o.room.Broadcast()
	return b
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
	if wait := o.lastFrame.Add(interval).Sub(now); wait > 0 && len(o.drawn) > 0 && !o.closed && !o.repair {
		return b, wait, false
	}
	var cells []Cell
	if cut && !o.closed && !now.Before(o.resizedAt.Add(settle)) {
		cells = o.allowedLocked()
	}

	if len(o.drawn) == 0 && len(cells) == 0 && !o.repair {
		// No pets before or after: the child's bytes go on as they are.
		b = append(b, q...)
		o.parts = append(o.parts, part{child: true, end: len(b)})
		o.consumeLocked(len(q))
		if len(q) > 0 {
			o.gen++
		}
		b, next = o.relearnLocked(b, now)
		return b, next, o.closed
	}
	if n == 0 && slices.Equal(cells, o.drawn) && !o.repair {
		return b, o.tailWaitLocked(now), false
	}
	// Rule 8: a frame that draws asks where the cursor is when it leaves nothing queued, so the
	// shadow's cursor is the terminal's, and carries no output or the first after a pause. So a
	// still pet and a flood ask nothing.
	ask := o.asked != nil && !o.open && len(cells) > 0 && n == len(q) &&
		(n == 0 || now.Sub(o.lastFrame) >= 2*interval)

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
		b = o.appendSyncEndLocked(b, ask)
	case n > 0:
		b = append(b, "\x1b[?2026h"...)
		b = o.appendPetsLocked(b, true, q[:n], nil)
		o.parts = append(o.parts, part{end: len(b)})
		b = o.appendChildLocked(b, q[:n], qs)
		b = o.appendPetsLocked(b, false, nil, cells)
		b = o.appendSyncEndLocked(b, ask)
	default:
		b = append(b, "\x1b[?2026h"...)
		b = o.appendPetsLocked(b, true, nil, cells)
		b = o.appendSyncEndLocked(b, ask)
	}
	o.drawn = cells
	o.lastFrame = now
	o.repair = false
	o.gen++
	// The child's requests in this frame reach the terminal before ours.
	o.consumeLocked(n)
	if ask {
		x, y := o.shadow.Cursor()
		o.asked(true)
		o.open = true
		o.expect = expectation{x: x, y: y, colOK: x == 0 || o.shadow.At(x-1, y) != screen.Unsure, gen: o.gen}
	}
	return b, o.tailWaitLocked(now), o.closed
}

// relearnLocked appends rule 9's request when it is due, and reports how long until something of
// a resize falls due: the settle's end, or the request. The request goes alone, once the child
// has been quiet, with nothing queued, no other state of rule 6 holding and no request of ours
// open, and once only until the child writes again.
func (o *Overlay) relearnLocked(b []byte, now time.Time) ([]byte, time.Duration) {
	if o.closed {
		return b, 0
	}
	settled := o.resizedAt.Add(settle)
	if !o.track.resized[o.track.screen()] {
		if wait := settled.Sub(now); wait > 0 && len(o.want) > 0 {
			return b, wait
		}
		return b, 0
	}
	if o.asked == nil || o.open || o.askedOnce || len(o.queue) > 0 || !o.track.ground() || o.track.held() {
		return b, 0
	}
	due := settled
	if t := o.lastIn.Add(hush); t.After(due) {
		due = t
	}
	if wait := due.Sub(now); wait > 0 {
		return b, wait
	}
	o.asked(true)
	b = append(b, "\x1b[6n"...)
	o.parts = append(o.parts, part{end: len(b)})
	o.open, o.askedOnce = true, true
	o.expect = expectation{gen: o.gen, relearn: true}
	return b, 0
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
		cols, rows := o.shadow.Size()
		for _, c := range cells {
			o.under = o.shadow.AppendRestore(o.under, c.X, c.Y)
			// The cell left of it too: a put-back of a wide character's right half writes there.
			o.touchLocked(c.X, c.Y, cols, rows)
			o.touchLocked(c.X-1, c.Y, cols, rows)
		}
		if cx, cy := o.shadow.Cursor(); cx > 0 && o.shadow.At(cx-1, cy) == screen.Text {
			o.repeat = o.shadow.AppendRestore(o.repeat, cx-1, cy)
			o.touchLocked(cx-1, cy, cols, rows)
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
// ends theirs. Before it goes our cursor position request, if ask.
func (o *Overlay) appendSyncEndLocked(b []byte, ask bool) []byte {
	if ask {
		b = append(b, "\x1b[6n"...)
	}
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
	sent := o.track.pos - int64(len(o.queue))
	o.track.dropSyncEnds(sent)
	for range o.track.takeAsks(sent) {
		if o.asked != nil {
			o.asked(false)
		}
	}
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
