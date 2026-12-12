// Package relay runs a child on a pseudo-terminal and copies bytes, unchanged, between it and
// the user's terminal.
package relay

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// drainGrace is how long output is still copied after the child exits. A background job of the
// shell can hold the pseudo-terminal open and keep its output from ever ending.
const drainGrace = 250 * time.Millisecond

// Run starts cmd on a new pseudo-terminal the size of in, puts in into raw mode, copies bytes
// both ways until the child exits, restores in, and returns the child's exit status. Each chunk
// of the child's output is one write to out. resized, if not nil, hears each new size. keys, if
// not nil, is handed the pseudo-terminal once in is raw and before the child starts, and returns
// what the input is written to instead. closing, if not nil, runs on every return once in is raw, before its settings are restored.
func Run(in *os.File, out io.Writer, cmd *exec.Cmd, resized func(cols, rows int), keys func(io.Writer) io.Writer, closing func()) (int, error) {
	master, slave, err := openPTY()
	if err != nil {
		return 0, err
	}
	defer master.Close()
	if _, err := copySize(master, in); err != nil {
		slave.Close()
		return 0, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	// A session of its own with the pseudo-terminal as its controlling terminal, so job
	// control, Ctrl-C and SIGWINCH reach the child as they would in a real terminal.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, unix.SIGWINCH)
	defer signal.Stop(winch)
	// Caught so the terminal is restored; the child is hung up on, as a closed terminal would.
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, unix.SIGHUP, unix.SIGTERM)
	defer signal.Stop(hangup)

	saved, err := term.MakeRaw(int(in.Fd()))
	if err != nil {
		slave.Close()
		return 0, err
	}
	defer term.Restore(int(in.Fd()), saved)
	if closing != nil {
		// Deferred after the restore, so it runs before it: what it writes goes out raw.
		defer closing()
	}
	// Before the child starts, so the filter hears of every request it makes; once raw, so an
	// answer to one of littlepaws' own is never echoed.
	var to io.Writer = master
	if keys != nil {
		to = keys(master)
	}

	err = cmd.Start()
	slave.Close()
	if err != nil {
		return 0, err
	}

	outDone := make(chan struct{})
	go func() {
		defer close(outDone)
		buf := make([]byte, 32<<10)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				if _, err := out.Write(buf[:n]); err != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	// shortcut: this goroutine stays blocked reading in after Run returns, harmless while the
	// process exits right after; a caller that lives on needs a read it can cancel.
	go io.Copy(to, in)

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	for {
		select {
		case <-winch:
			if ws, err := copySize(master, in); err == nil && resized != nil {
				resized(int(ws.Col), int(ws.Row))
			}
		case <-hangup:
			cmd.Process.Signal(unix.SIGHUP)
		case err := <-exited:
			select {
			case <-outDone:
			case <-time.After(drainGrace):
			}
			var exit *exec.ExitError
			if err != nil && !errors.As(err, &exit) {
				return 0, err
			}
			return exitStatus(cmd.ProcessState), nil
		}
	}
}

// openTTY opens a terminal device for blocking use. os.OpenFile would also register it with
// Go's poller, and a registered pseudo-terminal wakes the poller's thread on every chunk of
// output whenever any timer is pending.
func openTTY(path string) (*os.File, error) {
	for {
		fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		}
		return os.NewFile(uintptr(fd), path), nil
	}
}

// copySize gives the pseudo-terminal the size of tty, and returns it; the kernel tells the child
// with SIGWINCH.
func copySize(master, tty *os.File) (*unix.Winsize, error) {
	ws, err := unix.IoctlGetWinsize(int(tty.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return nil, err
	}
	return ws, unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, ws)
}

// exitStatus is the status a shell reports: the exit code, or 128 plus the signal that killed it.
func exitStatus(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}
