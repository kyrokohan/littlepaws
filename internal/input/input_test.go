package input

import (
	"bytes"
	"slices"
	"sync"
	"testing"
	"time"
)

// clock is a fake clock with timers fired by hand.
type clock struct {
	t      time.Time
	timers []func()
}

func (c *clock) now() time.Time { return c.t }

func (c *clock) after(_ time.Duration, f func()) { c.timers = append(c.timers, f) }

// fire runs every timer set so far, oldest first.
func (c *clock) fire() {
	ts := c.timers
	c.timers = nil
	for _, f := range ts {
		f()
	}
}

// harness is a filter writing to a buffer, on a fake clock, noting the answers it hands on.
type harness struct {
	*Filter
	clk     *clock
	out     bytes.Buffer
	answers [][2]int
}

func newHarness() *harness {
	h := &harness{clk: &clock{t: time.Unix(1_000_000, 0)}}
	h.Filter = newFilter(func(x, y int) { h.answers = append(h.answers, [2]int{x, y}) }, h.clk.now, h.clk.after)
	h.To(&h.out)
	return h
}

func (h *harness) write(s string) { h.Write([]byte(s)) }

// Keys counts the writes that reach the child: not one that held only our answer, and a held
// answer flushed as typed once.
func TestKeysCounted(t *testing.T) {
	h := newHarness()
	h.write("a")
	h.write("b")
	if n := h.Keys(); n != 2 {
		t.Errorf("two writes counted %d", n)
	}
	h.Asked(true)
	h.write("\x1b[3;4R")
	if n := h.Keys(); n != 2 {
		t.Errorf("our answer alone counted, now %d", n-2)
	}
	h.Asked(true)
	h.write("\x1b[3")
	h.clk.t = h.clk.t.Add(time.Second)
	h.clk.fire()
	if n := h.Keys(); n != 3 || h.out.String() != "ab\x1b[3" {
		t.Errorf("after a flushed hold: %d writes, %q passed on", n, h.out.String())
	}
}

func TestFilter(t *testing.T) {
	for _, tc := range []struct {
		name    string
		asked   []bool // true for ours
		reads   []string
		out     string
		answers [][2]int
	}{
		{"nothing awaited", nil, []string{"a\x1b[3;4Rb"}, "a\x1b[3;4Rb", nil},
		{"a whole answer", []bool{true}, []string{"\x1b[12;5R"}, "", [][2]int{{4, 11}}},
		{"between typed bytes", []bool{true}, []string{"ab\x1b[3;4Rcd"}, "abcd", [][2]int{{3, 2}}},
		{"two in one read", []bool{true, true}, []string{"\x1b[1;1R\x1b[2;3R"}, "", [][2]int{{0, 0}, {2, 1}}},
		{"the child's first", []bool{false, true}, []string{"\x1b[1;1R\x1b[2;3R"}, "\x1b[1;1R", [][2]int{{2, 1}}},
		{"ours first", []bool{true, false}, []string{"\x1b[1;1R\x1b[2;3R"}, "\x1b[2;3R", [][2]int{{0, 0}}},
		{"an extended report is not one", []bool{true}, []string{"\x1b[?1;1;1R\x1b[2;2R"}, "\x1b[?1;1;1R", [][2]int{{1, 1}}},
		{"keys that look nothing like one", []bool{true}, []string{"\x1b[A\x1bOP\x1b[1;5D", "\x1b[2;2R"}, "\x1b[A\x1bOP\x1b[1;5D", [][2]int{{1, 1}}},
		{"too many digits", []bool{true}, []string{"\x1b[123456;1R"}, "\x1b[123456;1R", nil},
		{"answers once awaited no more", []bool{true}, []string{"\x1b[1;1R\x1b[2;2R"}, "\x1b[2;2R", [][2]int{{0, 0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness()
			for _, ours := range tc.asked {
				h.Asked(ours)
			}
			for _, r := range tc.reads {
				h.write(r)
			}
			h.clk.fire()
			if h.out.String() != tc.out || !slices.Equal(h.answers, tc.answers) {
				t.Fatalf("out %q answers %v, want %q %v", h.out.String(), h.answers, tc.out, tc.answers)
			}
		})
	}
}

func TestSplitAnswer(t *testing.T) {
	const keys = "x\x1b[12;40Ry"
	for at := 1; at < len(keys); at++ {
		h := newHarness()
		h.Asked(true)
		h.write(keys[:at])
		h.write(keys[at:])
		if h.out.String() != "xy" || !slices.Equal(h.answers, [][2]int{{39, 11}}) {
			t.Fatalf("split at %d: out %q answers %v", at, h.out.String(), h.answers)
		}
		h.clk.fire()
		if h.out.String() != "xy" {
			t.Fatalf("split at %d: a late flush wrote %q", at, h.out.String())
		}
	}
}

func TestHeldEscapeFlushed(t *testing.T) {
	h := newHarness()
	h.Asked(true)
	h.write("\x1b")
	if h.out.Len() != 0 {
		t.Fatalf("a lone Escape went on at once while an answer was awaited: %q", h.out.String())
	}
	h.clk.fire()
	if h.out.String() != "\x1b" {
		t.Fatalf("the flush wrote %q", h.out.String())
	}
}

func TestNothingHeldPastPatience(t *testing.T) {
	h := newHarness()
	h.Asked(true)
	h.clk.t = h.clk.t.Add(patience)
	h.write("\x1b[1")
	if h.out.String() != "\x1b[1" {
		t.Fatalf("held an unfinished answer for a stale request: %q", h.out.String())
	}
	// The request is still open, and a late answer is still taken out.
	h.write("\x1b[2;2R")
	if h.out.String() != "\x1b[1" || len(h.answers) != 1 {
		t.Fatalf("a late answer: out %q answers %v", h.out.String(), h.answers)
	}
}

func TestCap(t *testing.T) {
	h := newHarness()
	for range maxAsked + 1 {
		h.Asked(false)
	}
	h.Asked(true)
	h.write("\x1b[1;1R")
	if h.out.String() != "\x1b[1;1R" || len(h.answers) != 0 {
		t.Fatalf("after the cap: out %q answers %v", h.out.String(), h.answers)
	}
}

// The flush and Write both write to the child; held bytes always go first, and once.
func TestWriteOrder(t *testing.T) {
	t.Run("flush, then a read", func(t *testing.T) {
		h := newHarness()
		h.Asked(true)
		h.write("a\x1b[")
		h.clk.fire()
		h.write("b")
		if h.out.String() != "a\x1b[b" {
			t.Fatalf("out %q", h.out.String())
		}
	})
	t.Run("a read takes the hold, then its flush", func(t *testing.T) {
		h := newHarness()
		h.Asked(true)
		h.write("\x1b[")
		h.write("zz")
		h.clk.fire()
		if h.out.String() != "\x1b[zz" {
			t.Fatalf("out %q", h.out.String())
		}
	})
	t.Run("a late timer does not pass on a newer hold", func(t *testing.T) {
		h := newHarness()
		h.Asked(true)
		h.write("\x1b[")
		h.write("1")
		if len(h.clk.timers) != 2 {
			t.Fatalf("%d timers, want 2", len(h.clk.timers))
		}
		h.clk.timers[0]()
		if h.out.Len() != 0 {
			t.Fatalf("the first hold's timer wrote %q", h.out.String())
		}
		h.clk.timers[1]()
		if h.out.String() != "\x1b[1" {
			t.Fatalf("out %q", h.out.String())
		}
	})
	t.Run("a read blocked on the child, the flush meanwhile", func(t *testing.T) {
		g := newGate()
		h := newHarness()
		h.To(g)
		h.Asked(true)
		h.write("\x1b[")
		done := make(chan struct{})
		go func() { h.write("zz"); close(done) }()
		<-g.entered
		flushed := make(chan struct{})
		go func() { h.clk.fire(); close(flushed) }()
		g.open()
		<-done
		<-flushed
		if g.String() != "\x1b[zz" {
			t.Fatalf("out %q", g.String())
		}
	})
	t.Run("the flush blocked on the child, a read meanwhile", func(t *testing.T) {
		g := newGate()
		h := newHarness()
		h.To(g)
		h.Asked(true)
		h.write("\x1b[")
		flushed := make(chan struct{})
		go func() { h.clk.fire(); close(flushed) }()
		<-g.entered
		done := make(chan struct{})
		go func() { h.write("b"); close(done) }()
		g.open()
		<-flushed
		<-done
		if g.String() != "\x1b[b" {
			t.Fatalf("out %q", g.String())
		}
	})
}

// A shell that does not read its input blocks the keys, not the overlay: Asked returns.
func TestAskedDoesNotWaitForTheChild(t *testing.T) {
	g := newGate()
	h := newHarness()
	h.To(g)
	go h.write("a")
	<-g.entered
	asked := make(chan struct{})
	go func() { h.Asked(true); close(asked) }()
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("Asked waited on a blocked write")
	}
	g.open()
}

// gate is a child that takes no input until opened, and tells when a write first waits.
type gate struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	entered   chan struct{}
	opened    chan struct{}
	enterOnce sync.Once
}

func newGate() *gate { return &gate{entered: make(chan struct{}), opened: make(chan struct{})} }

func (g *gate) Write(p []byte) (int, error) {
	g.enterOnce.Do(func() { close(g.entered) })
	<-g.opened
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.buf.Write(p)
}

func (g *gate) open() { close(g.opened) }

func (g *gate) String() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.buf.String()
}

// FuzzFilter: with nothing awaited, keys pass byte for byte in any chunking. With ours awaited
// and one answer placed among keys that hold no other, the output is the keys less that answer,
// handed on once; or, when a flush passed part of it on as typed, the keys whole and no answer.
func FuzzFilter(f *testing.F) {
	f.Add([]byte("ab\x1bcd"), []byte{1, 0x82, 3}, true)
	f.Add([]byte("\x1b[1;1R"), []byte{2, 2}, false)
	f.Fuzz(func(t *testing.T, keys, cuts []byte, awaited bool) {
		h := newHarness()
		in := keys
		answer := []byte("\x1b[12;40R")
		var less []byte
		if awaited {
			h.Asked(true)
			plain := bytes.ReplaceAll(keys, []byte{0x1b}, []byte{'e'})
			at := 0
			if len(cuts) > 0 {
				at = int(cuts[0]) % (len(plain) + 1)
			}
			in = slices.Concat(plain[:at], answer, plain[at:])
			less = plain
		}
		rest := in
		for i := 0; len(rest) > 0; i++ {
			n := len(rest)
			if i < len(cuts) {
				n = 1 + int(cuts[i]&0x7f)%len(rest)
			}
			h.Write(rest[:n])
			rest = rest[n:]
			if i < len(cuts) && cuts[i]&0x80 != 0 {
				h.clk.fire()
			}
		}
		h.clk.fire()
		got := h.out.Bytes()
		switch {
		case !awaited:
			if !bytes.Equal(got, in) || len(h.answers) != 0 {
				t.Fatalf("nothing awaited: out %q answers %v, want %q", got, h.answers, in)
			}
		case len(h.answers) == 1:
			if h.answers[0] != [2]int{39, 11} || !bytes.Equal(got, less) {
				t.Fatalf("answered: out %q answer %v, want %q", got, h.answers[0], less)
			}
		default:
			if !bytes.Equal(got, in) || len(h.answers) != 0 {
				t.Fatalf("not answered: out %q answers %v, want %q", got, h.answers, in)
			}
		}
	})
}
