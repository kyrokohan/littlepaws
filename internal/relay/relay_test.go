package relay

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/kyrokohan/littlepaws/internal/input"
)

// childEnv tells the test binary, started again as the relay's child, which part to play.
const childEnv = "LITTLEPAWS_TEST_CHILD"

const payloadSize = 1 << 20

func TestMain(m *testing.M) {
	if mode := os.Getenv(childEnv); mode != "" {
		os.Exit(child(mode))
	}
	os.Exit(m.Run())
}

// child is the relay's child in a test, with stdin, stdout and stderr on the pseudo-terminal.
func child(mode string) int {
	switch mode {
	case "write": // raw, prints the payload, never reads
		term.MakeRaw(0)
		os.Stdout.Write(payload())
	case "echo": // raw, says it is ready, then echoes the payload's length of input
		term.MakeRaw(0)
		os.Stdout.WriteString("R")
		io.CopyN(os.Stdout, os.Stdin, payloadSize)
	case "size": // prints its size, then again after a SIGWINCH
		winch := make(chan os.Signal, 1)
		signal.Notify(winch, unix.SIGWINCH)
		printSize()
		<-winch
		printSize()
	case "exit":
		return 7
	case "wait": // says it is ready, then reads until it is hung up on
		os.Stdout.WriteString("R")
		io.Copy(io.Discard, os.Stdin)
	}
	return 0
}

// printSize prints the terminal's rows and columns.
func printSize() {
	ws, _ := unix.IoctlGetWinsize(0, unix.TIOCGWINSZ)
	fmt.Printf("size %d %d\n", ws.Row, ws.Col)
}

// payload is the same 1 MiB of every byte value each call.
func payload() []byte {
	b := make([]byte, payloadSize)
	rand.NewChaCha8([32]byte{1}).Read(b)
	return b
}

// session is a relay under test: its terminal is the slave of an outer pseudo-terminal, whose
// master the test types into and reads from.
type session struct {
	outer  *os.File      // what a terminal emulator holds
	tty    *os.File      // what the relay holds
	before *unix.Termios // tty's settings before the relay started
	cmd    *exec.Cmd     // the child
	done   chan result

	mu    sync.Mutex
	got   []byte
	sizes []string // what the relay reported after each resize
}

type result struct {
	status int
	err    error
}

// start runs the relay on a fresh outer terminal of 30 rows by 100 columns, with the test
// binary in mode as its child.
func start(t *testing.T, mode string) *session {
	t.Helper()
	return startWith(t, mode, nil, nil)
}

// startWith is start with keys and closing handed to Run.
func startWith(t *testing.T, mode string, keys func(io.Writer) io.Writer, closing func(s *session)) *session {
	t.Helper()
	outer, tty, err := openPTY()
	if err != nil {
		t.Skipf("no pseudo-terminals here: %v", err)
	}
	t.Cleanup(func() { tty.Close(); outer.Close() })
	setSize(t, outer, 30, 100)
	before, err := unix.IoctlGetTermios(int(tty.Fd()), ioctlGetTermios)
	if err != nil {
		t.Fatal(err)
	}

	s := &session{outer: outer, tty: tty, before: before, done: make(chan result, 1)}
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, err := outer.Read(buf)
			s.mu.Lock()
			s.got = append(s.got, buf[:n]...)
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), childEnv+"="+mode)
	s.cmd = cmd
	go func() {
		status, err := Run(tty, tty, cmd, func(cols, rows int) {
			s.mu.Lock()
			s.sizes = append(s.sizes, fmt.Sprintf("%dx%d", cols, rows))
			s.mu.Unlock()
		}, keys, func() {
			if closing != nil {
				closing(s)
			}
		})
		s.done <- result{status, err}
	}()
	return s
}

// output is what the relay has written to the terminal so far.
func (s *session) output() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Clone(s.got)
}

// waitFor fails the test unless the output satisfies ok within ten seconds.
func (s *session) waitFor(t *testing.T, what string, ok func([]byte) bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok(s.output()) {
			return
		}
	}
	t.Fatalf("waited for %s; the terminal has %d bytes, ending %q", what, len(s.output()), tail(s.output()))
}

// wait fails the test unless the relay returns within ten seconds, and gives its status.
func (s *session) wait(t *testing.T) int {
	t.Helper()
	select {
	case r := <-s.done:
		if r.err != nil {
			t.Fatalf("Run: %v", r.err)
		}
		return r.status
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
		return 0
	}
}

// contains reports output holding sub.
func contains(sub string) func([]byte) bool {
	return func(b []byte) bool { return bytes.Contains(b, []byte(sub)) }
}

func tail(b []byte) []byte {
	return b[max(0, len(b)-40):]
}

func setSize(t *testing.T, f *os.File, rows, cols uint16) {
	t.Helper()
	if err := unix.IoctlSetWinsize(int(f.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: rows, Col: cols}); err != nil {
		t.Fatalf("setting the size: %v", err)
	}
}

// TestPTYStaysOutOfThePoller holds both ends of a new pty outside Go's poller, where they would
// slow the relay whenever any timer is pending, and closed on exec, so the shell cannot keep
// the master open.
func TestPTYStaysOutOfThePoller(t *testing.T) {
	master, slave, err := openPTY()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer slave.Close()
	for _, f := range []*os.File{master, slave} {
		if err := f.SetReadDeadline(time.Now()); !errors.Is(err, os.ErrNoDeadline) {
			t.Errorf("%s takes a deadline (%v), so it is in the poller", f.Name(), err)
		}
		flags, err := unix.FcntlInt(f.Fd(), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC == 0 {
			t.Errorf("%s is not closed on exec: flags %#x, %v", f.Name(), flags, err)
		}
	}
}

func TestOutputArrivesUnchanged(t *testing.T) {
	s := start(t, "write")
	want := payload()
	s.waitFor(t, "the payload", func(b []byte) bool { return len(b) >= len(want) })
	if status := s.wait(t); status != 0 {
		t.Fatalf("status %d, want 0", status)
	}
	if got := s.output(); !bytes.Equal(got, want) {
		t.Fatalf("output differs: %d bytes, want %d", len(got), len(want))
	}
}

func TestInputArrivesUnchanged(t *testing.T) {
	s := start(t, "echo")
	s.waitFor(t, "the child to be ready", contains("R"))
	want := payload()
	go s.outer.Write(want)
	s.waitFor(t, "the echo", func(b []byte) bool { return len(b) >= 1+len(want) })
	if status := s.wait(t); status != 0 {
		t.Fatalf("status %d, want 0", status)
	}
	if got := s.output(); !bytes.Equal(got[1:], want) {
		t.Fatalf("echo differs: %d bytes, want %d", len(got)-1, len(want))
	}
}

// A child that never reads must not hold up its output behind typed input it leaves unread, with
// the key filter in too, scanning for an answer of ours.
func TestUnreadInputDoesNotStallOutput(t *testing.T) {
	for _, filtered := range []bool{false, true} {
		t.Run(fmt.Sprint("filtered ", filtered), func(t *testing.T) {
			var keys func(io.Writer) io.Writer
			if filtered {
				f := input.New(func(x, y int) {}, nil, 0)
				f.Asked(true)
				keys = f.To
			}
			s := startWith(t, "write", keys, nil)
			go s.outer.Write(bytes.Repeat([]byte("x"), payloadSize))
			want := payload()
			s.waitFor(t, "the payload", func(b []byte) bool { return len(b) >= len(want) })
			if status := s.wait(t); status != 0 {
				t.Fatalf("status %d, want 0", status)
			}
		})
	}
}

func TestResizeReachesChild(t *testing.T) {
	s := start(t, "size")
	s.waitFor(t, "the first size", contains("size 30 100"))
	setSize(t, s.outer, 40, 120)
	syscall.Kill(os.Getpid(), syscall.SIGWINCH)
	s.waitFor(t, "the new size", contains("size 40 120"))
	s.wait(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Equal(s.sizes, []string{"120x40"}) {
		t.Fatalf("resizes reported %v, want [120x40]", s.sizes)
	}
}

func TestExitStatusPassesThrough(t *testing.T) {
	s := start(t, "exit")
	if status := s.wait(t); status != 7 {
		t.Fatalf("status %d, want 7", status)
	}
}

// closing runs while the terminal is still raw, so what it writes, the pets put back, goes out as
// the relay sent everything else; the settings come back after it.
// keys gets the pseudo-terminal with the terminal raw, so the answer to a request littlepaws
// makes then is not echoed, and before the child starts, so no request of the child's is missed.
func TestKeysOnceRawBeforeTheChild(t *testing.T) {
	sc, seen := make(chan *session, 1), make(chan [2]bool, 1)
	s := startWith(t, "exit", func(w io.Writer) io.Writer {
		s := <-sc
		now, err := unix.IoctlGetTermios(int(s.tty.Fd()), ioctlGetTermios)
		seen <- [2]bool{err == nil && *now != *s.before, s.cmd.Process == nil}
		return w
	}, nil)
	sc <- s
	s.wait(t)
	select {
	case r := <-seen:
		if !r[0] || !r[1] {
			t.Errorf("keys ran with the terminal raw %v and the child not started %v", r[0], r[1])
		}
	default:
		t.Fatal("keys did not run")
	}
}

func TestClosingRunsBeforeRestore(t *testing.T) {
	raw := make(chan bool, 1)
	s := startWith(t, "exit", nil, func(s *session) {
		now, err := unix.IoctlGetTermios(int(s.tty.Fd()), ioctlGetTermios)
		raw <- err == nil && *now != *s.before
	})
	s.wait(t)
	select {
	case r := <-raw:
		if !r {
			t.Error("closing ran with the settings restored")
		}
	default:
		t.Fatal("closing did not run")
	}
	after, err := unix.IoctlGetTermios(int(s.tty.Fd()), ioctlGetTermios)
	if err != nil {
		t.Fatal(err)
	}
	if *after != *s.before {
		t.Fatal("the settings were not restored after closing")
	}
}

func TestTerminalRestored(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mode   string
		signal syscall.Signal
		status int
	}{
		{"on exit", "exit", 0, 7},
		{"on SIGTERM", "wait", syscall.SIGTERM, 128 + int(syscall.SIGHUP)},
		{"on SIGHUP", "wait", syscall.SIGHUP, 128 + int(syscall.SIGHUP)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := start(t, tc.mode)
			if tc.signal != 0 {
				s.waitFor(t, "the child to be ready", contains("R"))
				syscall.Kill(os.Getpid(), tc.signal)
			}
			if status := s.wait(t); status != tc.status {
				t.Fatalf("status %d, want %d", status, tc.status)
			}
			after, err := unix.IoctlGetTermios(int(s.tty.Fd()), ioctlGetTermios)
			if err != nil {
				t.Fatal(err)
			}
			if *after != *s.before {
				t.Fatalf("terminal settings changed:\nbefore %+v\nafter  %+v", *s.before, *after)
			}
		})
	}
}
