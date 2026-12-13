package input

import (
	"bytes"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kyrokohan/littlepaws/internal/control"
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
	clk      *clock
	out      bytes.Buffer
	answers  [][2]int
	commands []control.Command
}

func newHarness() *harness { return newHarnessKey(']') }

// newHarnessKey is newHarness with Ctrl and key as the hotkey.
func newHarnessKey(key byte) *harness {
	h := &harness{clk: &clock{t: time.Unix(1_000_000, 0)}}
	h.Filter = newFilter(func(x, y int) { h.answers = append(h.answers, [2]int{x, y}) }, func(c control.Command) { h.commands = append(h.commands, c) }, key, h.clk.now, h.clk.after)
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

func TestHotkey(t *testing.T) {
	const ctrl, csiu, other = "\x1d", "\x1b[93;5u", "\x1b[27;5;93~"
	hide := []control.Command{control.ToggleHide}
	for _, tc := range []struct {
		name     string
		asked    bool // one request of ours awaits an answer
		reads    []string
		fire     bool // the timers fire after the reads
		out      string
		commands []control.Command
		keys     uint64
	}{
		{"the byte, then s", false, []string{ctrl, "s"}, false, "", hide, 0},
		{"CSI u, then s", false, []string{csiu, "s"}, false, "", hide, 0},
		{"modifyOtherKeys, then s", false, []string{other, "s"}, false, "", hide, 0},
		{"then p", false, []string{ctrl, "p"}, false, "", []control.Command{control.Pet}, 0},
		{"twice sends the first", false, []string{csiu, ctrl}, false, csiu, nil, 1},
		{"an unknown key goes on after it", false, []string{ctrl, "x"}, false, ctrl + "x", nil, 1},
		{"s with more after it is no command", false, []string{ctrl, "sx"}, false, ctrl + "sx", nil, 1},
		{"inside a larger read", false, []string{"a" + ctrl, ctrl + "s"}, false, "a" + ctrl + ctrl + "s", nil, 2},
		{"s alone is a key", false, []string{"s"}, false, "s", nil, 1},
		{"waits for the next key", false, []string{"a", ctrl}, false, "a", nil, 1},
		{"our answer is not the next key", true, []string{ctrl, "\x1b[3;4R", "s"}, false, "", hide, 0},
		{"a held escape goes on after it", true, []string{ctrl, "\x1b"}, true, ctrl + "\x1b", nil, 1},
	} {
		h := newHarness()
		if tc.asked {
			h.Asked(true)
		}
		for _, r := range tc.reads {
			h.write(r)
		}
		if tc.fire {
			h.clk.fire()
		}
		if got := h.out.String(); got != tc.out || !slices.Equal(h.commands, tc.commands) || h.Keys() != tc.keys {
			t.Errorf("%s: out %q, commands %v, %d writes; want %q, %v, %d", tc.name, got, h.commands, h.Keys(), tc.out, tc.commands, tc.keys)
		}
	}

	// Another key, from the config file: Ctrl-A in each encoding, and Ctrl-] a key like any other.
	for _, tc := range []struct {
		name     string
		reads    []string
		out      string
		commands []control.Command
	}{
		{"the byte, then s", []string{"\x01", "s"}, "", hide},
		{"CSI u, then s", []string{"\x1b[97;5u", "s"}, "", hide},
		{"modifyOtherKeys, then p", []string{"\x1b[27;5;97~", "p"}, "", []control.Command{control.Pet}},
		{"twice sends one", []string{"\x01", "\x01"}, "\x01", nil},
		{"Ctrl-] is a key", []string{ctrl, "s"}, ctrl + "s", nil},
		{"Ctrl-] in CSI u is a key", []string{csiu, "s"}, csiu + "s", nil},
	} {
		h := newHarnessKey('a')
		for _, r := range tc.reads {
			h.write(r)
		}
		if got := h.out.String(); got != tc.out || !slices.Equal(h.commands, tc.commands) {
			t.Errorf("Ctrl-A, %s: out %q, commands %v; want %q, %v", tc.name, got, h.commands, tc.out, tc.commands)
		}
	}
}

// With no command to hand on, or no key, the hotkey is a key like any other.
func TestNoHotkey(t *testing.T) {
	for _, f := range []*Filter{New(func(x, y int) {}, nil, ']'), New(func(x, y int) {}, func(control.Command) {}, 0)} {
		var out bytes.Buffer
		f.To(&out)
		// NUL too: Ctrl with no key would be Ctrl-@.
		for _, r := range []string{"\x1d", "s", "\x00", "s"} {
			f.Write([]byte(r))
		}
		if out.String() != "\x1ds\x00s" {
			t.Errorf("passed on %q", out.String())
		}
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

// FuzzFilter: with nothing awaited and no read that is the hotkey alone, keys pass byte for byte
// in any chunking. With ours awaited and one answer placed among keys that hold no other and no
// hotkey, the output is the keys less that answer, handed on once; or, when a flush passed part of
// it on as typed, the keys whole and no answer.
func FuzzFilter(f *testing.F) {
	f.Add([]byte("ab\x1bcd"), []byte{1, 0x82, 3}, true)
	f.Add([]byte("\x1b[1;1R"), []byte{2, 2}, false)
	f.Add([]byte("as"), []byte{0}, false)
	f.Add([]byte("a\x1dsp\x1b[93;5u"), []byte{1, 2}, false)
	f.Fuzz(func(t *testing.T, keys, cuts []byte, awaited bool) {
		h := newHarness()
		in := keys
		answer := []byte("\x1b[12;40R")
		var less []byte
		if awaited {
			h.Asked(true)
			plain := bytes.ReplaceAll(keys, []byte{0x1b}, []byte{'e'})
			plain = bytes.ReplaceAll(plain, []byte{0x1d}, []byte{'e'})
			at := 0
			if len(cuts) > 0 {
				at = int(cuts[0]) % (len(plain) + 1)
			}
			in = slices.Concat(plain[:at], answer, plain[at:])
			less = plain
		}
		var chunks [][]byte
		for rest, i := in, 0; len(rest) > 0; i++ {
			n := len(rest)
			if i < len(cuts) {
				n = 1 + int(cuts[i]&0x7f)%len(rest)
			}
			if h.isLeader(rest[:n]) {
				t.Skip("a read that is the hotkey alone")
			}
			chunks = append(chunks, rest[:n])
			rest = rest[n:]
		}
		for i, c := range chunks {
			h.Write(c)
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
