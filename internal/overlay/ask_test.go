package overlay

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// prompt is a screen of text with a prompt on row 3, the cursor at column 2.
const prompt = clear + "one\r\ntwo\r\nthree\r\n$ "

// drifted shows a block at column x of row y over prompt, has its request answered, then lets
// the terminal clear to the cursor, as Cmd+K does in Ghostty.
func drifted(t *testing.T, x, y int) *rig {
	t.Helper()
	r := newRig(t, 20, 6)
	r.listen()
	r.outs(prompt)
	r.step()
	r.ov.Show(block(x, y))
	r.step()
	if len(r.asks) != 1 || !r.shows(x, y) {
		t.Fatalf("drawing the block: %d requests, shown %t", len(r.asks), r.shows(x, y))
	}
	r.answer()
	r.drift()
	r.now = r.now.Add(time.Second)
	return r
}

// follow moves the block to column x of row y, which asks, answers, and lets the repair go out.
func (r *rig) follow(x, y int) {
	r.t.Helper()
	r.ov.Show(block(x, y))
	r.step()
	if len(r.asks) != 1 {
		r.t.Fatalf("%d requests after the block moved, want 1", len(r.asks))
	}
	r.answer()
	r.step()
	r.lax = false
}

func TestFollowsClearToCursor(t *testing.T) {
	for _, tc := range []struct {
		name string
		x, y int
	}{
		{"block above the cursor's row", 1, 1},
		{"block on the cursor's row", 4, 3},
		{"block below the cursor's row", 3, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := drifted(t, tc.x, tc.y)
			r.follow(tc.x+1, tc.y)
			r.outs("ls\r\n$ ")
			r.step()
			r.close()
		})
	}
}

func TestCursorOnTopRowHasNothingToFollow(t *testing.T) {
	r := newRig(t, 20, 6)
	r.listen()
	r.outs(clear + "$ ")
	r.step()
	r.ov.Show(block(5, 2))
	r.step()
	r.drift()
	r.answer()
	if r.ov.repair || r.ov.track.lost[0] {
		t.Fatal("acted on a matching answer")
	}
	r.lax = false
	r.close()
}

// An answer that crossed frames is dropped; the next request is answered and followed.
func TestLateAnswer(t *testing.T) {
	r := drifted(t, 1, 1)
	r.ov.Show(block(2, 1))
	r.step()
	for i := range 3 {
		r.wait()
		r.ov.Show(block(3+i, 1))
		r.step()
	}
	if len(r.asks) != 1 {
		t.Fatalf("%d requests open, want 1", len(r.asks))
	}
	r.answer()
	if r.ov.repair {
		t.Fatal("followed an answer that crossed frames")
	}
	r.wait()
	r.follow(8, 1)
	r.close()
}

func TestOutputBetweenRequestAndAnswer(t *testing.T) {
	r := drifted(t, 1, 1)
	r.ov.Show(block(2, 1))
	r.step()
	r.outs("x")
	r.answer()
	if r.ov.repair {
		t.Fatal("followed an answer that output crossed")
	}
	r.wait()
	r.step()
	r.wait()
	r.follow(3, 1)
	r.close()
}

// A still pet asks nothing; the echo of the first key is the first output after a pause, and asks.
func TestStillPetThenAKey(t *testing.T) {
	r := drifted(t, 1, 4)
	r.outs("k")
	r.step()
	if len(r.asks) != 1 {
		t.Fatalf("%d requests after the echo, want 1", len(r.asks))
	}
	r.answer()
	r.step()
	r.lax = false
	r.outs("\r\n$ ")
	r.step()
	r.close()
}

func TestMismatches(t *testing.T) {
	t.Run("column alone", func(t *testing.T) {
		r := newRig(t, 20, 6)
		r.listen()
		r.outs(prompt)
		r.step()
		r.ov.Show(block(5, 1))
		r.step()
		r.answerAs(7, 3)
		if r.ov.track.lost[0] || r.ov.repair || len(r.ov.drawn) == 0 {
			t.Fatal("a different column alone changed something")
		}
		r.close()
	})
	for _, tc := range []struct {
		name string
		alt  bool
		x, y int
	}{
		{"top row, other column", false, 5, 0},
		{"another row", false, 2, 1},
		{"top row on the alternate screen", true, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, 20, 6)
			r.listen()
			if tc.alt {
				r.outs("\x1b[?1049h")
			}
			r.outs(prompt)
			r.step()
			r.ov.Show(block(5, 1))
			r.step()
			r.answerAs(tc.x, tc.y)
			if !r.ov.track.lost[r.ov.track.screen()] || r.ov.repair {
				t.Fatal("not lost")
			}
			r.lax = true // the block stays behind, as after a resize
			r.wait()
			// Away from the block left behind.
			r.ov.Show(block(10, 2))
			r.step()
			if r.shows(10, 2) {
				t.Fatal("drew on a lost screen")
			}
			r.outs(prompt)
			r.wait()
			r.step()
			if !r.shows(10, 2) {
				t.Fatal("did not draw after a clear")
			}
			r.lax = false
			r.close()
		})
	}
}

func TestNoAnswerAsksOnce(t *testing.T) {
	r := newRig(t, 20, 6)
	r.listen()
	r.outs(prompt)
	r.step()
	for i := range 10 {
		r.now = r.now.Add(time.Second)
		r.ov.Show(block(i, 1))
		r.step()
	}
	if len(r.asks) != 1 {
		t.Fatalf("%d requests with none answered, want 1", len(r.asks))
	}
	r.close()
}

// The child's requests and ours are answered in the order they reached the terminal, and the
// child gets its own answers, byte for byte.
func TestChildRequestsKeepTheirAnswers(t *testing.T) {
	r := newRig(t, 20, 6)
	r.listen()
	r.outs(prompt)
	r.step()
	r.ov.Show(block(5, 1))
	r.step()
	r.outs("\x1b[6n")
	r.wait()
	r.step()
	if len(r.asks) != 2 || !r.asks[0].ours || r.asks[1].ours {
		t.Fatalf("requests %+v, want ours then the child's", r.asks)
	}
	r.answer()
	r.now = r.now.Add(time.Second)
	r.outs("ab\x1b[6n")
	r.step()
	if len(r.asks) != 2 || r.asks[0].ours || !r.asks[1].ours {
		t.Fatalf("requests %+v, want the child's then ours", r.asks)
	}
	r.answer()
	if len(r.childKeys) == 0 {
		t.Fatal("the child had no answers")
	}
	r.close()
}

func TestAskingRules(t *testing.T) {
	t.Run("a still pet sends nothing", func(t *testing.T) {
		r := newRig(t, 20, 6)
		r.listen()
		r.outs(prompt)
		r.step()
		r.ov.Show(block(5, 1))
		r.step()
		r.answer()
		writes := r.writes
		for range 10 {
			r.wait()
			r.step()
		}
		if r.writes != writes {
			t.Fatal("wrote with nothing to change")
		}
	})
	t.Run("a flood asks at most at its start", func(t *testing.T) {
		r := newRig(t, 20, 6)
		r.listen()
		r.outs(prompt)
		r.step()
		r.ov.Show(block(5, 1))
		r.step()
		r.answer()
		r.now = r.now.Add(time.Second)
		before := r.ourAsks
		for i := range 100 {
			r.outs(fmt.Sprintf("line %d\r\n", i))
			r.step()
			r.answer()
			r.wait()
		}
		if n := r.ourAsks - before; n > 1 {
			t.Fatalf("%d requests in a flood", n)
		}
		r.close()
	})
}

// clearAtRest plays a prompt-like session picked by data and, at quiet moments, lets the terminal
// clear to its cursor and the overlay follow. The rig's checks hold throughout. It reports how
// many clears moved rows.
func clearAtRest(t *testing.T, data []byte) (shifts int) {
	const cols, rows = 20, 6
	r := newRig(t, cols, rows)
	r.listen()
	s := source(data)
	for len(s) > 0 {
		switch s.next() % 7 {
		case 0:
			r.outs("hello world"[:1+s.next()%11])
		case 1:
			r.outs("\r\n$ ")
		case 2:
			r.outs([]string{"\x1b[1;31m", "\x1b[44m", "\x1b[m", "\x1b[K"}[s.next()%4])
		case 3:
			r.outs("\x1b]8;;http://a\x07link\x1b]8;;\x07")
		case 4:
			var cells []Cell
			for range 1 + s.next()%3 {
				cells = append(cells, Cell{X: s.next() % cols, Y: s.next() % rows, Glyph: ' ', BG: 201})
			}
			r.ov.Show(cells)
		case 5:
			r.now = r.now.Add(time.Duration(s.next()%4) * interval)
		case 6:
			r.answer()
		}
		r.step()
		if s.next()%6 == 0 && r.clearAndFollow() {
			shifts++
		}
	}
	r.close()
	return shifts
}

// clearAndFollow clears the terminal to its cursor while a pet is drawn and nothing is on its way,
// then lets the overlay follow: the pets change, that frame asks, and the answer comes. It
// reports whether rows moved.
func (r *rig) clearAndFollow() (shifted bool) {
	r.t.Helper()
	// What the pets look like now goes out first, so the pets drawn are the ones wanted.
	r.wait()
	r.step()
	r.answer()
	o := r.ov
	if len(o.queue) > 0 || len(o.drawn) == 0 {
		return false
	}
	r.drift()
	want := slices.Clone(o.want)
	for i := range want {
		want[i].Glyph = map[bool]rune{true: '▀', false: ' '}[want[i].Glyph == ' ']
	}
	r.wait()
	o.Show(want)
	r.step()
	if len(r.asks) != 1 {
		r.t.Fatalf("%d requests after the clear, want 1", len(r.asks))
	}
	r.answer()
	shifted = o.repair
	r.step()
	r.lax = false
	return shifted
}

func TestClearAtRest(t *testing.T) {
	shifts := 0
	for seed := range 300 {
		data := make([]byte, 200)
		for i := range data {
			data[i] = byte((seed*7919 + i*104729) ^ (seed*31+i)>>3)
		}
		t.Run(fmt.Sprint(seed), func(t *testing.T) { shifts += clearAtRest(t, data) })
	}
	t.Logf("%d clears moved rows", shifts)
	if shifts < 100 {
		t.Fatalf("only %d clears moved rows", shifts)
	}
}

func FuzzClearAtRest(f *testing.F) {
	f.Add([]byte{0, 5, 1, 4, 1, 3, 2, 0, 0, 0, 1, 2, 4, 0, 4, 1, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) { clearAtRest(t, data) })
}
