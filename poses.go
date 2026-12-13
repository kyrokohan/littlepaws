package main

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"glonk.dev/engine"

	"github.com/kyrokohan/littlepaws/internal/skin"
)

// sheet is a skin -poses shows, under its name.
type sheet struct {
	name string
	s    *skin.Skin
}

// sheets are the skins -poses shows: every colour, in every size.
var sheets = func() (all []sheet) {
	for c, color := range colors {
		for _, n := range sizes {
			name := fmt.Sprintf("%s cat, -size %d", color, n)
			if skin.Coat(c) == skin.Orange && n == sizes[0] {
				name += " (the default)"
			}
			all = append(all, sheet{name, catSkin(skin.Coat(c), n)})
		}
	}
	return all
}()

// sheetBand is how many frames go side by side: five of the widest skin fit in 80 columns.
const sheetBand = 5

// xterm gives each of the 256 palette colours its number back, which glonk does not.
var xterm = func() map[engine.Color]uint8 {
	m := make(map[engine.Color]uint8, 256)
	for i := range 256 {
		m[engine.Palette(uint8(i))] = uint8(i)
	}
	return m
}()

// sheetFrame is one frame of a skin on the sheet.
type sheetFrame struct {
	label string
	p     skin.Pose
	i     int
}

// writePoses prints a contact sheet of every frame of every skin, facing right, drawn as glonk
// draws on this terminal: in whole cells under Terminal.app, in half blocks elsewhere.
func writePoses(w io.Writer) error {
	var out []byte
	for k, sh := range sheets {
		s := sh.s
		if k > 0 {
			out = append(out, '\n')
		}
		out = fmt.Appendf(out, "%s: %d by %d cells, standing on its middle %d columns\n", sh.name, s.W, s.H/2, s.FootR-s.FootL)
		col := s.W + 2 // a frame and the gap after it, its label above
		var frames []sheetFrame
		for p := range skin.NumPoses {
			n := s.Len(p)
			for i := range n {
				label := p.String()
				if n > 1 {
					label = fmt.Sprintf("%v %d", p, i+1)
				}
				frames = append(frames, sheetFrame{label, p, i})
			}
		}
		for len(frames) > 0 {
			band := frames[:min(sheetBand, len(frames))]
			frames = frames[len(band):]
			var labels strings.Builder
			for _, f := range band {
				fmt.Fprintf(&labels, "%-*s", col, f.label)
			}
			out = append(out, '\n')
			out = append(out, strings.TrimRight(labels.String(), " ")...)
			out = append(out, '\n')
			fb, err := engine.NewFrameBuffer(len(band)*col, s.H/2)
			if err != nil {
				return err
			}
			c := fb.Canvas()
			for j, f := range band {
				s.Frame(f.p, f.i, false).Draw(c, j*col, 0)
			}
			c.Compose()
			for y := range fb.Height() {
				for x := range fb.Width() {
					out = appendCell(out, fb.At(x, y))
				}
				out = append(out, "\x1b[0m\n"...)
			}
		}
	}
	_, err := w.Write(out)
	return err
}

// appendCell appends c from a reset: its colours as xterm-256 codes, then its character. The
// terminal's own colours, glonk's default, get no code.
func appendCell(dst []byte, c engine.Cell) []byte {
	dst = append(dst, "\x1b[0"...)
	if n, ok := xterm[c.Foreground]; ok {
		dst = fmt.Appendf(dst, ";38;5;%d", n)
	}
	if n, ok := xterm[c.Background]; ok {
		dst = fmt.Appendf(dst, ";48;5;%d", n)
	}
	dst = append(dst, 'm')
	return utf8.AppendRune(dst, c.Character)
}
