package main

import (
	"fmt"
	"math"
	"strings"
)

type rgb struct{ r, g, b float64 }

var (
	white  = rgb{230, 230, 230}
	text   = rgb{190, 192, 200}
	dim    = rgb{105, 108, 120}
	faint  = rgb{58, 60, 70}
	green  = rgb{80, 220, 140}
	amber  = rgb{240, 190, 90}
	red    = rgb{250, 75, 75}
	blue   = rgb{110, 170, 250}
	cCPU   = rgb{85, 120, 95}
	cMem   = rgb{125, 125, 80}
	cGPU   = rgb{140, 85, 85}
	cNet   = rgb{100, 95, 155}
	cProc  = rgb{95, 110, 135}
	cModel = rgb{145, 95, 150}
)

func fg(c rgb, s string) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[39m", int(c.r), int(c.g), int(c.b), s)
}

func bold(c rgb, s string) string { return "\x1b[1m" + fg(c, s) + "\x1b[22m" }

func mix(a, b rgb, t float64) rgb {
	return rgb{a.r + (b.r-a.r)*t, a.g + (b.g-a.g)*t, a.b + (b.b-a.b)*t}
}

// heat maps 0..100 to green, yellow, red.
func heat(p float64) rgb {
	p = max(0, min(100, p)) / 100
	if p < .5 {
		return mix(green, amber, p*2)
	}
	return mix(amber, red, p*2-1)
}

// clean makes remote text safe to print: one cell per rune, no control codes.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		if r > 126 && (r < 0xa1 || r > 0x24f || r == 0xad) {
			return '?'
		}
		return r
	}, s)
}

func width(s string) int {
	n, esc := 0, false
	for _, r := range s {
		switch {
		case r == 0x1b:
			esc = true
		case esc:
			esc = r != 'm'
		default:
			n++
		}
	}
	return n
}

// fit pads or cuts s to exactly w cells, keeping colour codes intact.
func fit(s string, w int) string {
	if n := width(s); n <= w {
		return s + strings.Repeat(" ", max(0, w-n))
	}
	var b strings.Builder
	n, esc := 0, false
	for _, r := range s {
		if r == 0x1b {
			esc = true
		}
		if esc {
			b.WriteRune(r)
			if r == 'm' {
				esc = false
			}
			continue
		}
		if n < w-1 {
			b.WriteRune(r)
		} else if n == w-1 {
			b.WriteRune('…')
		}
		n++
	}
	return b.String()
}

// spread puts l and r at the two ends; r wins if space is short.
func spread(l, r string, w int) string {
	rw := width(r)
	if rw >= w {
		return fit(r, w)
	}
	return fit(l, w-rw) + r
}

func strip(s string) string {
	var b strings.Builder
	esc := false
	for _, r := range s {
		if r == 0x1b {
			esc = true
		} else if esc {
			esc = r != 'm'
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func meter(p float64, w int) string {
	if w < 1 {
		return ""
	}
	p = max(0, min(100, p))
	on := int(math.Round(p / 100 * float64(w)))
	if p > 0 && on == 0 {
		on = 1
	}
	var b strings.Builder
	for i := 0; i < on; i++ {
		b.WriteString(fg(heat(float64(i+1)/float64(w)*100), "■"))
	}
	return b.String() + fg(faint, strings.Repeat("■", w-on))
}

// graph draws the newest values (0..100) as braille, two samples per cell.
func graph(v []float64, w, h int) []string {
	if w < 1 || h < 1 {
		return nil
	}
	left, right := [4]rune{0x40, 0x04, 0x02, 0x01}, [4]rune{0x80, 0x20, 0x10, 0x08}
	at := func(i int) int { // dots, for sample column i counted from the left
		j := len(v) - w*2 + i
		if j < 0 || math.IsNaN(v[j]) {
			return 0
		}
		return max(1, int(math.Round(max(0, min(100, v[j]))/100*float64(h*4))))
	}
	out := make([]string, h)
	for row := range out {
		base := (h - 1 - row) * 4
		var b strings.Builder
		for x := 0; x < w; x++ {
			c := rune(0x2800)
			l, r := at(x*2)-base, at(x*2+1)-base
			for d := 0; d < 4; d++ {
				if l > d {
					c |= left[d]
				}
				if r > d {
					c |= right[d]
				}
			}
			if c == 0x2800 {
				c = ' '
			}
			b.WriteRune(c)
		}
		out[row] = fg(heat(float64(h-row)/float64(h)*100-50/float64(h)), b.String())
	}
	return out
}

func spark(cores []int) string {
	var b strings.Builder
	for _, c := range cores {
		b.WriteString(fg(heat(float64(c)), string([]rune("▁▂▃▄▅▆▇█")[max(0, min(7, c*8/100))])))
	}
	return b.String()
}

func box(title, right string, c rgb, lines []string, w, h int) []string {
	if w < 6 || h < 2 {
		return nil
	}
	t := fg(c, "╭─┐") + bold(white, title) + fg(c, "┌")
	r := ""
	if right != "" && width(t)+width(right)+4 < w {
		r = fg(c, "┐") + right + fg(c, "┌")
	}
	out := []string{t + fg(c, strings.Repeat("─", max(0, w-width(t)-width(r)-2))) + r + fg(c, "─╮")}
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out = append(out, fg(c, "│")+" "+fit(l, w-4)+" "+fg(c, "│"))
	}
	return append(out, fg(c, "╰"+strings.Repeat("─", w-2)+"╯"))
}

func size(v float64) string {
	for _, u := range []string{"B", "K", "M", "G"} {
		if v < 1000 {
			if v < 10 && u != "B" {
				return fmt.Sprintf("%.1f%s", v, u)
			}
			return fmt.Sprintf("%.0f%s", v, u)
		}
		v /= 1024
	}
	return fmt.Sprintf("%.1fT", v)
}

func gib(v uint64) float64 { return float64(v) / (1 << 30) }
