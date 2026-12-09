package overlay

import (
	"strings"
	"testing"
)

func TestTrackerGround(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pieces []string
		ground []bool // after each piece
	}{
		{"text", []string{"hello"}, []bool{true}},
		{"split CSI", []string{"\x1b[", "31", "m"}, []bool{false, false, true}},
		{"split ESC", []string{"\x1b", "7"}, []bool{false, true}},
		{"split UTF-8", []string{"猫"[:1], "猫"[1:2], "猫"[2:]}, []bool{false, false, true}},
		{"OSC ended by BEL", []string{"\x1b]0;title", "\x07"}, []bool{false, true}},
		{"OSC ended by ST", []string{"\x1b]0;title\x1b", "\\"}, []bool{false, true}},
		{"DCS", []string{"\x1bPq#0", "\x1b\\"}, []bool{false, true}},
		{"CAN aborts", []string{"\x1b[3", "\x18"}, []bool{false, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTracker()
			for i, p := range tc.pieces {
				tr.feed([]byte(p))
				if got := tr.ground(); got != tc.ground[i] {
					t.Fatalf("after %q: ground %t, want %t", p, got, tc.ground[i])
				}
			}
		})
	}
}

func TestTrackerStates(t *testing.T) {
	type state struct {
		saved, origin, insert, sync, region, cleared bool
	}
	for _, tc := range []struct {
		name string
		out  string
		want state
	}{
		{"DECSC", "\x1b7", state{saved: true}},
		{"DECSC then DECRC", "\x1b7x\x1b8", state{}},
		{"SCOSC", "\x1b[s", state{saved: true}},
		{"SCOSC then SCORC", "\x1b[s\x1b[u", state{}},
		{"kitty keyboard push is no restore", "\x1b[s\x1b[>1u", state{saved: true}},
		{"margins are no save", "\x1b[2;10s", state{}},
		{"scroll region", "\x1b[2;5r", state{region: true}},
		{"scroll region reset", "\x1b[2;5r\x1b[r", state{}},
		{"full-screen region", "\x1b[1;24r", state{}},
		{"origin mode", "\x1b[?6h", state{origin: true}},
		{"origin mode in a list", "\x1b[?25;6h", state{origin: true}},
		{"origin mode off", "\x1b[?6h\x1b[?6l", state{}},
		{"insert mode", "\x1b[4h", state{insert: true}},
		{"synchronized update", "\x1b[?2026h", state{sync: true}},
		{"synchronized update ended", "\x1b[?2026h\x1b[?2026l", state{}},
		{"clear", "\x1b[H\x1b[2J", state{cleared: true}},
		{"erase below is no clear", "\x1b[J", state{}},
		{"scrollback erase is no clear", "\x1b[3J", state{}},
		{"reset", "\x1b7\x1b[4h\x1b[2;5r\x1b[?2026h\x1bc", state{cleared: true}},
		{"soft reset", "\x1b7\x1b[4h\x1b[?6h\x1b[2;5r\x1b[!p", state{}},
		{"charset designation is no DECSC", "\x1b(0", state{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTracker()
			tr.feed([]byte(tc.out))
			got := state{tr.savedCursor, tr.origin, tr.insert, tr.sync, tr.regionSet(24), tr.cleared}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func BenchmarkTrackerFeed(b *testing.B) {
	chunk := []byte(strings.Repeat("drwxr-xr-x  5 user staff  160 \x1b[1;34mdir\x1b[0m\r\n", 400))
	tr := newTracker()
	b.SetBytes(int64(len(chunk)))
	for b.Loop() {
		tr.feed(chunk)
	}
}
