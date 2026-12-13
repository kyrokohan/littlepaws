package overlay

import (
	"slices"
	"strconv"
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
	// state is the tracker's view, written as the flags that hold: alt, saved, savedAlt, lost,
	// lostAlt, origin, insert, g0, shift, link, old47, sync.
	state := func(tr *tracker) string {
		var f []string
		for _, s := range []struct {
			name string
			on   bool
		}{
			{"alt", tr.alt}, {"saved", tr.saved[0]}, {"savedAlt", tr.saved[1]}, {"lost", tr.lost[0]},
			{"lostAlt", tr.lost[1]}, {"origin", tr.origin}, {"insert", tr.insert}, {"g0", tr.g0},
			{"shift", tr.shift}, {"link", tr.link}, {"old47", tr.old47}, {"sync", tr.sync},
			{"resized", tr.resized[0]}, {"resizedAlt", tr.resized[1]},
		} {
			if s.on {
				f = append(f, s.name)
			}
		}
		return strings.Join(f, " ")
	}
	for _, tc := range []struct {
		name, out, want string
	}{
		{"DECSC", "\x1b7", "saved"},
		{"DECSC then DECRC", "\x1b7x\x1b8", ""},
		{"SCOSC", "\x1b[s", "saved"},
		{"SCOSC then SCORC", "\x1b[s\x1b[u", ""},
		{"kitty keyboard push is no restore", "\x1b[s\x1b[>1u", "saved"},
		{"margins are no save", "\x1b[2;10s", ""},
		{"?1048", "\x1b[?1048h", "saved"},
		{"?1048 restored", "\x1b[?1048h\x1b[?1048l", ""},
		{"scroll region draws", "\x1b[2;5r", ""},
		{"alternate screen", "\x1b[?1049h", "alt saved"},
		{"saves are per screen", "\x1b[?1049h\x1b7", "alt saved savedAlt"},
		{"alternate screen left", "\x1b[?1049h\x1b7\x1b[?1049l", "savedAlt"},
		{"?1047 saves nothing", "\x1b[?1047h", "alt"},
		{"?1047 left", "\x1b[?1047h\x1b[?1047l", ""},
		{"origin mode", "\x1b[?6h", "origin"},
		{"origin mode in a list", "\x1b[?25;6h", "origin"},
		{"origin mode off", "\x1b[?6h\x1b[?6l", ""},
		{"insert mode loses the screen", "\x1b[4h", "lost insert"},
		{"insert mode off, then a clear", "\x1b[4h\x1b[4l\x1b[2J", ""},
		{"insert mode off when it was off", "\x1b[4l", ""},
		{"line drawing", "\x1b(0", "g0"},
		{"line drawing ended", "\x1b(0q\x1b(B", ""},
		{"UK set loses the screen", "\x1b(A", "lost g0"},
		{"G1 is not followed", "\x1b)0", ""},
		{"shift out", "\x0e", "lost shift"},
		{"shift in, then a clear", "\x0eq\x0f\x1b[2J", ""},
		{"shift in while shifted, after a clear", "\x0e\x1b[2Jq\x0f", "lost"},
		{"shift in alone", "\x0f", ""},
		{"link", "\x1b]8;;http://x\x07", "link"},
		{"link with parameters, ended by ST", "\x1b]8;id=1;http://x\x1b\\", "link"},
		{"link closed", "\x1b]8;;http://x\x07a\x1b]8;;\x07", ""},
		{"link whose URI holds a semicolon", "\x1b]8;;http://x/?a=1;b=2\x07", "link"},
		{"OSC 80 is no link", "\x1b]80;;x\x07", ""},
		{"a title is no link", "\x1b]0;a;b;c\x07", ""},
		{"next line loses the screen", "\x1bE", "lost"},
		{"?47", "\x1b[?47h", "lost lostAlt old47"},
		{"?47 off", "\x1b[?47h\x1b[?47l", "lost lostAlt"},
		{"entering the alternate screen trusts it", "\x1b[?47h\x1b[?47l\x1b[?1049h", "alt saved lost"},
		{"lost is per screen", "\x1b[?1049h\x1bE\x1b[?1049l", "lostAlt"},
		{"clear", "\x1bE\x1b[H\x1b[2J", ""},
		{"erase below is no clear", "\x1bE\x1b[J", "lost"},
		{"scrollback erase is no clear", "\x1bE\x1b[3J", "lost"},
		{"synchronized update", "\x1b[?2026h", "sync"},
		{"synchronized update ended", "\x1b[?2026h\x1b[?2026l", ""},
		{"reset", "\x1b[?1049h\x1b7\x1b[4h\x1b(0\x0e\x1b]8;;u\x07\x1b[?47h\x1b[?2026h\x1bc", ""},
		{"soft reset", "\x1b7\x1b[4h\x1b[?6h\x1b(0\x1b[!p", "lost"},
		{"charset designation is no DECSC", "\x1b(B", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTracker()
			tr.feed([]byte(tc.out))
			if got := state(tr); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	// After a resize: only the child's first cursor position on a screen ends it there (rule 9).
	for _, tc := range []struct {
		name, pre, out, want string
	}{
		{"resized", "", "", "resized resizedAlt"},
		{"a position ends it", "", "\x1b[3;4H", "resizedAlt"},
		{"so does CSI f", "", "\x1b[f", "resizedAlt"},
		{"a clear does not", "", "\x1b[2J", "resized resizedAlt"},
		{"a row move does not", "", "\x1b[5d", "resized resizedAlt"},
		{"a restore does not", "", "\x1b8", "resized resizedAlt"},
		{"with an intermediate it is something else", "", "\x1b[1 H", "resized resizedAlt"},
		{"a position on the alternate screen", "\x1b[?1049h", "\x1b[H", "alt saved resized"},
		{"and then on the main screen", "\x1b[?1049h", "\x1b[H\x1b[?1049l\x1b[H", ""},
		{"entering the alternate screen ends it there", "", "\x1b[?1049h", "alt saved resized"},
		{"reset ends both", "", "\x1bc", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTracker()
			tr.feed([]byte(tc.pre))
			tr.resized = [2]bool{true, true}
			tr.feed([]byte(tc.out))
			if got := state(tr); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func BenchmarkTrackerFeed(b *testing.B) {
	var seq []byte
	for i := 1; len(seq) < 16<<10; i++ {
		seq = strconv.AppendInt(seq, int64(i), 10)
		seq = append(seq, '\r', '\n')
	}
	for _, c := range []struct {
		name  string
		chunk []byte
	}{
		{"ls", []byte(strings.Repeat("drwxr-xr-x  5 user staff  160 \x1b[1;34mdir\x1b[0m\r\n", 400))},
		{"seq", seq},
	} {
		b.Run(c.name, func(b *testing.B) {
			tr := newTracker()
			b.SetBytes(int64(len(c.chunk)))
			for b.Loop() {
				tr.feed(c.chunk)
			}
		})
	}
}

func TestTrackerPositions(t *testing.T) {
	tr := newTracker()
	for _, step := range []struct {
		out        string
		lastGround int64
		syncEnds   []int64
	}{
		{"ab\x1b[3", 2, nil},
		{"1mc\x1b[?2026l", 16, []int64{16}},
		{"猫"[:1], 16, []int64{16}},
		{"猫"[1:] + "\x1bc", 21, []int64{16, 21}},
		{"\r\n\t\b\x1b[?2026l", 33, []int64{16, 21, 33}},
	} {
		tr.feed([]byte(step.out))
		if tr.lastGround != step.lastGround || !slices.Equal(tr.syncEnds, step.syncEnds) {
			t.Fatalf("after %q: last ground %d, sync ends %v; want %d, %v", step.out, tr.lastGround, tr.syncEnds, step.lastGround, step.syncEnds)
		}
	}
	tr.dropSyncEnds(16)
	if !slices.Equal(tr.syncEnds, []int64{21, 33}) {
		t.Fatalf("after dropping to 16: %v", tr.syncEnds)
	}
}

func TestTrackerNotesCursorRequests(t *testing.T) {
	tr := newTracker()
	// Only the plain request counts: not ?6n, 5n, a request split from its end and finished
	// later counts once, and 6n inside a string is text.
	out := "a\x1b[6nb\x1b[?6n\x1b[5n\x1b]0;[6n\x07\x1b[6"
	tr.feed([]byte(out))
	tr.feed([]byte("n"))
	want := []int64{5, int64(len(out)) + 1}
	if !slices.Equal(tr.asks, want) {
		t.Fatalf("requests at %v, want %v", tr.asks, want)
	}
	if n := tr.takeAsks(5); n != 1 || len(tr.asks) != 1 {
		t.Fatalf("took %d, %d left", n, len(tr.asks))
	}
}

// The tracker follows a shell's two command marks, OSC 133 C and D, with D's status, however the
// output is split, and nothing else of OSC 133 or of other strings.
func TestCommandMarks(t *testing.T) {
	start, end := mark{}, func(status int) mark { return mark{end: true, status: status} }
	for _, tc := range []struct {
		out  string
		want []mark
	}{
		{"\x1b]133;C\x07", []mark{start}},
		{"\x1b]133;C;cmdline=ls\x07", []mark{start}},
		{"\x1b]133;D\x07", []mark{end(0)}},
		{"\x1b]133;D;1\x07", []mark{end(1)}},
		{"\x1b]133;D;130\x1b\\", []mark{end(130)}},
		{"\x1b]133;D;0;aid=5\x07", []mark{end(0)}},
		{"a\x1b]133;C\x07b\x1b]133;D;2\x07c", []mark{start, end(2)}},
		{"\x1b]133;A\x07\x1b]133;B\x07", nil},
		{"\x1b]1337;C\x07", nil},
		{"\x1b]13;C\x07", nil},
		{"\x1b]133;Cx\x07", nil},
		{"\x1b]133;Dx\x07", nil},
		{"\x1b]133;D;12a\x07", nil},
		{"\x1b]0;133;C\x07", nil},
		{"\x1b]133;C", nil},         // not ended
		{"\x1b]133;C\x18\x07", nil}, // aborted
		{"\x1b[133;C", nil},
	} {
		for cut := range len(tc.out) + 1 {
			tr := newTracker()
			tr.feed([]byte(tc.out[:cut]))
			tr.feed([]byte(tc.out[cut:]))
			if !slices.Equal(tr.marks, tc.want) {
				t.Errorf("%q cut at %d: marks %v, want %v", tc.out, cut, tr.marks, tc.want)
				break
			}
		}
	}
}
