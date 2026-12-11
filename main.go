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
	"github.com/kyrokohan/littlepaws/internal/pet"
	"github.com/kyrokohan/littlepaws/internal/relay"
	"github.com/kyrokohan/littlepaws/internal/screen"
	"github.com/kyrokohan/littlepaws/internal/skin"
)

// envPID names the running littlepaws in its shell's environment, so a second one refuses.
const envPID = "LITTLEPAWS_PID"

// sizes are the cats -size picks from, by how many rows tall they are.
var sizes = map[int]*skin.Skin{3: skin.Cat, 4: skin.Cat4}

func main() { os.Exit(run()) }

// run starts the user's shell through the relay and returns the exit status to leave with.
func run() int {
	debugGrid := flag.String("debug-grid", "", "on SIGUSR1, write what the shadow screen sees (no characters) to `file`")
	bare := flag.Bool("bare", false, "relay only, with no shadow screen and no pets: the baseline for timing")
	poses := flag.Bool("poses", false, "print every frame of every pet, and leave")
	size := flag.Int("size", 3, "how many rows tall the cat is: 3 or 4")
	flag.Parse()
	if *poses {
		return exit(0, writePoses(os.Stdout))
	}
	cat, ok := sizes[*size]
	if !ok {
		fmt.Fprintln(os.Stderr, "littlepaws: -size is 3 or 4")
		return 2
	}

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
	go testBox(ov, shadow, cat)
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

// testBox runs a magenta box the size of cat s on the pets' physics, the stand-in until #6 brings
// the cat: it falls in, paces, rests two seconds and leaps to the best spot when there is a
// better one than where it is.
func testBox(ov *overlay.Overlay, shadow *screen.Screen, s *skin.Skin) {
	const (
		tick  = time.Second / 12
		rest  = 2 * time.Second
		speed = 6.0 // columns a second
	)
	cols, _ := shadow.Size()
	p := pet.Pet{X: max(cols/2-s.W/2, 0), W: s.W, H: s.H, FootL: s.FootL, FootR: s.FootR, Air: true}
	var (
		t     pet.Terrain
		kinds []screen.Kind
		cells []overlay.Cell
		still time.Duration
		dir   = 1.0
	)
	for range time.Tick(tick) {
		t, kinds = look(shadow, t, kinds)
		if !p.Air && p.VX == 0 {
			if still += tick; still >= rest {
				still = 0
				if x, y, ok := pet.Perch(p, t, nil); ok && (x != p.X || y != p.Y) {
					p = pet.Jump(p, x, y)
				} else {
					dir = -dir
					p.VX = dir * speed
				}
			}
		}
		p = pet.Step(p, t, nil, tick)
		cells = boxCells(cells[:0], p)
		ov.Show(cells)
	}
}

// look copies what the shadow shows into t, as pets see it, reusing t's and kinds' memory.
func look(s *screen.Screen, t pet.Terrain, kinds []screen.Kind) (pet.Terrain, []screen.Kind) {
	kinds, t.Cols, t.CursorX, t.CursorY = s.Kinds(kinds[:0])
	t.Rows = 0
	if t.Cols > 0 {
		t.Rows = len(kinds) / t.Cols
	}
	t.Cells = t.Cells[:0]
	for _, k := range kinds {
		switch k {
		case screen.Text:
			t.Cells = append(t.Cells, pet.Text)
		case screen.Unsure:
			t.Cells = append(t.Cells, pet.Unsure)
		default:
			t.Cells = append(t.Cells, pet.Blank)
		}
	}
	return t, kinds
}

// boxCells appends the cells of p's box in whole rows, its feet rounded down to a row's edge.
// The overlay leaves out cells off the screen.
func boxCells(dst []overlay.Cell, p pet.Pet) []overlay.Cell {
	bottom := (p.Y + 1) / 2
	for y := bottom - p.H/2; y < bottom; y++ {
		for x := p.X; x < p.X+p.W; x++ {
			dst = append(dst, overlay.Cell{X: x, Y: y, Glyph: ' ', BG: 201})
		}
	}
	return dst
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
