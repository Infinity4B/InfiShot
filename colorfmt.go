package main

import (
	"fmt"
	"image/color"
	"math"
)

type colorFormat int

const (
	colorFormatHEX colorFormat = iota
	colorFormatRGB
	colorFormatHSL
	colorFormatCount
)

func (m colorFormat) next() colorFormat {
	if m < 0 || m >= colorFormatCount {
		return colorFormatHEX
	}
	return (m + 1) % colorFormatCount
}

func (m colorFormat) label() string {
	switch m {
	case colorFormatRGB:
		return "RGB"
	case colorFormatHSL:
		return "HSL"
	default:
		return "HEX"
	}
}

// formatPixelColor formats an sRGB pixel color in HEX, RGB, or HSL.
func formatPixelColor(c color.RGBA, mode colorFormat) string {
	switch mode {
	case colorFormatRGB:
		return fmt.Sprintf("rgb(%d, %d, %d)", c.R, c.G, c.B)
	case colorFormatHSL:
		h, s, l := rgbaToHSL(c)
		return fmt.Sprintf("hsl(%d, %d%%, %d%%)", h, s, l)
	default:
		return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
	}
}

func rgbaToHSL(c color.RGBA) (h, s, l int) {
	r := float64(c.R) / 255
	g := float64(c.G) / 255
	b := float64(c.B) / 255
	maxC := max(r, g, b)
	minC := min(r, g, b)
	lf := (maxC + minC) / 2
	d := maxC - minC

	var hf, sf float64
	if d > 0 {
		sf = d / (1 - math.Abs(2*lf-1))
		switch maxC {
		case r:
			hf = math.Mod((g-b)/d, 6)
			if hf < 0 {
				hf += 6
			}
		case g:
			hf = (b-r)/d + 2
		case b:
			hf = (r-g)/d + 4
		}
		hf *= 60
	}

	h = int(math.Round(hf)) % 360
	if h < 0 {
		h += 360
	}
	s = clampInt(int(math.Round(sf*100)), 0, 100)
	l = clampInt(int(math.Round(lf*100)), 0, 100)
	return h, s, l
}
