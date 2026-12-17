package main

import (
	"image/color"
	"testing"
)

func TestFormatPixelColor(t *testing.T) {
	cases := []struct {
		name string
		c    color.RGBA
		hex  string
		rgb  string
		hsl  string
	}{
		{"black", color.RGBA{0, 0, 0, 255}, "#000000", "rgb(0, 0, 0)", "hsl(0, 0%, 0%)"},
		{"white", color.RGBA{255, 255, 255, 255}, "#FFFFFF", "rgb(255, 255, 255)", "hsl(0, 0%, 100%)"},
		{"red", color.RGBA{255, 0, 0, 255}, "#FF0000", "rgb(255, 0, 0)", "hsl(0, 100%, 50%)"},
		{"green", color.RGBA{0, 255, 0, 255}, "#00FF00", "rgb(0, 255, 0)", "hsl(120, 100%, 50%)"},
		{"blue", color.RGBA{0, 0, 255, 255}, "#0000FF", "rgb(0, 0, 255)", "hsl(240, 100%, 50%)"},
		{"yellow", color.RGBA{255, 255, 0, 255}, "#FFFF00", "rgb(255, 255, 0)", "hsl(60, 100%, 50%)"},
		{"cyan", color.RGBA{0, 255, 255, 255}, "#00FFFF", "rgb(0, 255, 255)", "hsl(180, 100%, 50%)"},
		{"magenta", color.RGBA{255, 0, 255, 255}, "#FF00FF", "rgb(255, 0, 255)", "hsl(300, 100%, 50%)"},
		{"mid-gray", color.RGBA{128, 128, 128, 255}, "#808080", "rgb(128, 128, 128)", "hsl(0, 0%, 50%)"},
		{"light-gray", color.RGBA{204, 204, 204, 255}, "#CCCCCC", "rgb(204, 204, 204)", "hsl(0, 0%, 80%)"},
		{"dodgerblue", color.RGBA{0x1E, 0x90, 0xFF, 255}, "#1E90FF", "rgb(30, 144, 255)", "hsl(210, 100%, 56%)"},
		{"coral", color.RGBA{255, 127, 80, 255}, "#FF7F50", "rgb(255, 127, 80)", "hsl(16, 100%, 66%)"},
		{"wrap-hue-red", color.RGBA{255, 0, 1, 255}, "#FF0001", "rgb(255, 0, 1)", "hsl(0, 100%, 50%)"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatPixelColor(tc.c, colorFormatHEX); got != tc.hex {
				t.Errorf("HEX = %q, want %q", got, tc.hex)
			}
			if got := formatPixelColor(tc.c, colorFormatRGB); got != tc.rgb {
				t.Errorf("RGB = %q, want %q", got, tc.rgb)
			}
			if got := formatPixelColor(tc.c, colorFormatHSL); got != tc.hsl {
				t.Errorf("HSL = %q, want %q", got, tc.hsl)
			}
		})
	}
}

func TestColorFormatCycle(t *testing.T) {
	m := colorFormatHEX
	if m = m.next(); m != colorFormatRGB {
		t.Fatalf("after HEX got %v", m)
	}
	if m = m.next(); m != colorFormatHSL {
		t.Fatalf("after RGB got %v", m)
	}
	if m = m.next(); m != colorFormatHEX {
		t.Fatalf("after HSL got %v", m)
	}
}
