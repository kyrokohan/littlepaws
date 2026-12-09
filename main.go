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
	shadow := screen.New(cols, rows)
	defer shadow.Close()
	if *debugGrid != "" {
		go dumpOnSignal(shadow, *debugGrid)
	}

	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell)
	cmd.Env = append(os.Environ(), envPID+"="+strconv.Itoa(os.Getpid()))
	ov := overlay.New(os.Stdout, shadow)
	go blink(ov, shadow)
	status, err := relay.Run(os.Stdin, ov, cmd, ov.Resize)
	ov.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, "littlepaws:", err)
		return 1
	}
	return status
}

// blink shows a two-cell magenta block at the right end of the topmost row free there, on and
// off twice a second: the spike's stand-in for a pet.
func blink(ov *overlay.Overlay, shadow *screen.Screen) {
	on := false
	for range time.Tick(500 * time.Millisecond) {
		on = !on
		var cells []overlay.Cell
		if on {
			cols, rows := shadow.Size()
			// The last column stays free, so the block takes the two before it.
			x := cols - 3
			for y := range rows {
				if shadow.At(x, y) == screen.Blank && shadow.At(x+1, y) == screen.Blank && shadow.Plain(y) {
					cells = []overlay.Cell{{X: x, Y: y, Glyph: ' ', BG: 201}, {X: x + 1, Y: y, Glyph: ' ', BG: 201}}
					break
				}
			}
		}
		ov.Show(cells)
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
