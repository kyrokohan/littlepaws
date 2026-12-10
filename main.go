// Command littlepaws runs your shell with a little cat in your terminal.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/kyrokohan/littlepaws/internal/input"
	"github.com/kyrokohan/littlepaws/internal/overlay"
	"github.com/kyrokohan/littlepaws/internal/relay"
	"github.com/kyrokohan/littlepaws/internal/screen"
)

// envPID names the running littlepaws in its shell's environment, so a second one refuses.
const envPID = "LITTLEPAWS_PID"

func main() { os.Exit(run()) }

// run starts the user's shell through the relay and returns the exit status to leave with.
func run() int {
	debugGrid := flag.String("debug-grid", "", "on SIGUSR1, write what the shadow screen sees (no characters) to `file`")
	bare := flag.Bool("bare", false, "relay only, with no shadow screen and no pets: the baseline for timing")
	flag.Parse()

	if os.Getenv(envPID) != "" {
		fmt.Fprintln(os.Stderr, "littlepaws: already running in this terminal")
		return 1
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "littlepaws: needs a terminal")
		return 1
	}
	cols, rows, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		fmt.Fprintln(os.Stderr, "littlepaws:", err)
		return 1
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell)
	cmd.Env = append(os.Environ(), envPID+"="+strconv.Itoa(os.Getpid()))
	if *bare {
		return exit(relay.Run(os.Stdin, os.Stdout, cmd, nil, nil))
	}

	shadow := screen.New(cols, rows)
	defer shadow.Close()
	if *debugGrid != "" {
		go dumpOnSignal(shadow, *debugGrid)
	}
	ov := overlay.New(os.Stdout, shadow)
	// The terminal's answers to the overlay's cursor requests come back with the keys.
	keys := input.New(ov.CursorAt)
	ov.Ask(keys.Asked)
	go testBlock(ov, shadow)
	status, err := relay.Run(os.Stdin, ov, cmd, ov.Resize, keys.To)
	ov.Close()
	return exit(status, err)
}

// exit turns the relay's result into the status littlepaws leaves with.
func exit(status int, err error) int {
	if err != nil {
		fmt.Fprintln(os.Stderr, "littlepaws:", err)
		return 1
	}
	return status
}

// testBlock bounces a two-cell magenta block across the whole screen, one cell every 50 ms: the
// spike's stand-in for a pet. The overlay leaves out the cells it may not cover.
func testBlock(ov *overlay.Overlay, shadow *screen.Screen) {
	x, y, dx, dy := 0, 0, 1, 1
	for range time.Tick(50 * time.Millisecond) {
		cols, rows := shadow.Size()
		// The last column stays free, so the block's left cell goes no further than cols-3.
		right := max(cols-3, 0)
		if x+dx < 0 || x+dx > right {
			dx = -dx
		}
		if y+dy < 0 || y+dy > rows-1 {
			dy = -dy
		}
		x, y = min(max(x+dx, 0), right), min(max(y+dy, 0), max(rows-1, 0))
		ov.Show([]overlay.Cell{{X: x, Y: y, Glyph: ' ', BG: 201}, {X: x + 1, Y: y, Glyph: ' ', BG: 201}})
	}
}

// dumpOnSignal writes the shadow's mask to path on each SIGUSR1.
func dumpOnSignal(shadow *screen.Screen, path string) {
	usr1 := make(chan os.Signal, 1)
	signal.Notify(usr1, unix.SIGUSR1)
	for range usr1 {
		f, err := os.Create(path)
		if err != nil {
			continue
		}
		shadow.WriteMask(f)
		f.Close()
	}
}
