// Package input filters the keys on their way from the terminal to the child. It takes out the
// terminal's answers to littlepaws' own cursor position requests (rule 8 in docs/DESIGN.md), and
// littlepaws' hotkey with the key after it. While no answer is awaited it looks at a read only to
// tell whether it is the hotkey alone, or, after one, a command key or the hotkey again.
package input

import (
	"bytes"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kyrokohan/littlepaws/internal/control"
)

const (
	// patience is how long after a request an unfinished answer may still be held.
	patience = time.Second
	// hold is how long an unfinished answer at the end of a read waits for the rest of it.
	hold = 25 * time.Millisecond
	// maxAsked is how many requests may wait for an answer.
	maxAsked = 64
	// maxDigits bounds each number of an answer, so a held prefix stays short.
	maxDigits = 5
)

// Filter sits between the terminal's input and the child's pseudo-terminal. It is safe for use
// by several goroutines.
type Filter struct {
	answer  func(x, y int)
	command func(control.Command)
	now     func() time.Time
	after   func(time.Duration, func())

	// The write lock: Write and the flush hold it for their whole call, and nothing else takes
	// it, so every byte to the child goes in order.
	wmu    sync.Mutex
	w      io.Writer
	held   []byte // an unfinished answer kept from the end of the last read
	holdID int    // numbers each hold, so a late flush passes on only its own
	buf    []byte // the held bytes and the next read, together
	out    []byte // what goes on to the child
	leader []byte // the hotkey's bytes, held until the next key

	leaders [][]byte // the hotkey as a terminal may send it; none: no hotkey

	// The list lock, a leaf: held only to read or change the list.
	mu      sync.Mutex
	asked   []request // who asked, in the order the requests reached the terminal
	stopped bool      // the list overflowed: asking is over for the session

	keys atomic.Uint64 // writes passed on to the child
}

// request is one cursor position request that has had no answer yet.
type request struct {
	ours bool
	at   time.Time
}

// New returns a filter that hands our answers to answer, as the cursor's column and row counted
// from 0, and the hotkey's commands to command. The hotkey is Ctrl with key, ']' or a lower-case
// letter; with key 0 or command nil there is no hotkey. answer and command are called with the
// list lock released and the write lock held, so they must not wait.
func New(answer func(x, y int), command func(control.Command), key byte) *Filter {
	return newFilter(answer, command, key, time.Now, func(d time.Duration, f func()) { time.AfterFunc(d, f) })
}

func newFilter(answer func(x, y int), command func(control.Command), key byte, now func() time.Time, after func(time.Duration, func())) *Filter {
	f := &Filter{answer: answer, command: command, now: now, after: after}
	if key != 0 && command != nil {
		f.leaders = leaders(key)
	}
	return f
}

// To sets w, the child's pseudo-terminal, as where the keys go, and returns the filter to write
// them to.
func (f *Filter) To(w io.Writer) io.Writer {
	f.wmu.Lock()
	f.w = w
	f.wmu.Unlock()
	return f
}

// Asked notes a cursor position request about to reach the terminal: ours, or the child's.
func (f *Filter) Asked(ours bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopped {
		return
	}
	if len(f.asked) == maxAsked {
		// shortcut: a terminal that answers nothing while a program keeps asking; revisit if a
		// real terminal does this.
		f.asked, f.stopped = nil, true
		return
	}
	f.asked = append(f.asked, request{ours: ours, at: f.now()})
}

// Write passes keys on to the child, less the answers to our requests and the hotkey with its
// command key.
func (f *Filter) Write(p []byte) (int, error) {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	b := p
	if len(f.held) > 0 {
		// Held bytes are older than anything a later read brings, so they go first.
		f.buf = append(append(f.buf[:0], f.held...), p...)
		b = f.buf
		f.held = f.held[:0]
		f.holdID++
	}
	f.out = f.out[:0]
	from := 0
	for i := 0; i < len(b); {
		ours, waiting, young := f.head()
		if !waiting {
			break
		}
		j := indexESC(b, i)
		if j < 0 {
			break
		}
		n, x, y := match(b[j:])
		switch {
		case n > 0:
			// Each answer is the next request's, so a program's own still reaches it.
			f.pop()
			if ours {
				f.out = append(f.out, b[from:j]...)
				from = j + n
				f.answer(x, y)
			}
			i = j + n
		case n < 0 && young:
			// The read ends inside what may be an answer: wait a little for the rest. Held for
			// a program's request too, or its split answer would be taken for ours.
			f.out = append(f.out, b[from:j]...)
			f.held = append(f.held[:0], b[j:]...)
			from = len(b)
			id := f.holdID
			f.after(hold, func() { f.flush(id) })
			i = len(b)
		default:
			i = j + 1
		}
	}
	f.out = append(f.out, b[from:]...)
	out := f.hotkey(f.out)
	if len(out) == 0 {
		return len(p), nil
	}
	if _, err := f.w.Write(out); err != nil {
		return 0, err
	}
	f.keys.Add(1)
	return len(p), nil
}

// Keys is how many times keys were passed on to the child, less our answers: a count, and nothing
// about which keys.
func (f *Filter) Keys() uint64 { return f.keys.Load() }

// flush passes on the hold numbered id as typed, unless a read took it first.
func (f *Filter) flush(id int) {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	if id != f.holdID || len(f.held) == 0 {
		return
	}
	f.holdID++
	if out := f.hotkey(f.held); len(out) > 0 {
		// A failed write shows again on the next read's.
		f.w.Write(out)
		f.keys.Add(1)
	}
	f.held = f.held[:0]
}

// leaders are Ctrl with key as a terminal sends it: the plain byte, and the two forms a program can
// ask for with fuller key reports (CSI u, and xterm's modifyOtherKeys). For Ctrl-], 0x1d,
// CSI 93;5u and CSI 27;5;93~.
func leaders(key byte) [][]byte {
	return [][]byte{{key & 0x1f}, fmt.Appendf(nil, "\x1b[%d;5u", key), fmt.Appendf(nil, "\x1b[27;5;%d~", key)}
}

// hotkey returns what of out, the keys one read passes on, goes to the child. A read that is the
// hotkey alone is held; the next read with keys then decides: s or p is a command and neither
// goes on, the hotkey again sends one, and anything else goes on after the held hotkey.
func (f *Filter) hotkey(out []byte) []byte {
	if f.leaders == nil || len(out) == 0 {
		return out
	}
	lead := f.leader
	if lead == nil {
		if f.isLeader(out) {
			// out is reused by the next read.
			f.leader = bytes.Clone(out)
			return nil
		}
		return out
	}
	f.leader = nil
	switch {
	case f.isLeader(out):
		return lead
	case len(out) == 1 && out[0] == 's':
		f.command(control.ToggleHide)
		return nil
	case len(out) == 1 && out[0] == 'p':
		f.command(control.Pet)
		return nil
	}
	return append(lead, out...)
}

// isLeader reports whether b is the hotkey and nothing else.
func (f *Filter) isLeader(b []byte) bool {
	for _, l := range f.leaders {
		if bytes.Equal(b, l) {
			return true
		}
	}
	return false
}

// head reports the oldest request: whether it is ours, whether there is one, and whether it is
// recent enough to hold input for.
func (f *Filter) head() (ours, waiting, young bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.asked) == 0 {
		return false, false, false
	}
	h := f.asked[0]
	return h.ours, true, f.now().Sub(h.at) < patience
}

// pop forgets the oldest request, which has its answer.
func (f *Filter) pop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.asked) > 0 {
		f.asked = f.asked[1:]
	}
}

// indexESC is the index of the first ESC in b at or after i, or -1.
func indexESC(b []byte, i int) int {
	for ; i < len(b); i++ {
		if b[i] == 0x1b {
			return i
		}
	}
	return -1
}

// match reads a cursor position answer, ESC [ row ; col R, at the start of b. n is its length
// with x and y counted from 0; 0 when b does not start with one; -1 when b ends inside one.
func match(b []byte) (n, x, y int) {
	if len(b) == 0 || b[0] != 0x1b {
		return 0, 0, 0
	}
	if len(b) == 1 {
		return -1, 0, 0
	}
	if b[1] != '[' {
		return 0, 0, 0
	}
	i := 2
	var nums [2]int
	for k := range nums {
		digits := 0
		for ; i < len(b) && b[i] >= '0' && b[i] <= '9'; i++ {
			if digits++; digits > maxDigits {
				return 0, 0, 0
			}
			nums[k] = nums[k]*10 + int(b[i]-'0')
		}
		if i == len(b) {
			return -1, 0, 0
		}
		if digits == 0 || b[i] != [2]byte{';', 'R'}[k] {
			return 0, 0, 0
		}
		i++
	}
	return i, max(nums[1]-1, 0), max(nums[0]-1, 0)
}
