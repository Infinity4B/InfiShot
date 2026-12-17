package main

import (
	"image"
	"testing"
)

func TestSpan(t *testing.T) {
	if got := span(10, 20, 4, 5); got != (rect{4, 5, 6, 15}) {
		t.Fatalf("span = %+v", got)
	}
}

func TestHit(t *testing.T) {
	r := rect{100, 100, 200, 100}
	for _, tc := range []struct {
		x, y float32
		want handle
	}{
		{100, 100, handleNW},
		{300, 200, handleSE},
		{302, 98, handleNE},
		{98, 202, handleSW},
		{200, 100, handleN},
		{200, 199, handleS},
		{100, 150, handleW},
		{301, 150, handleE},
		{200, 150, handleMove},
		{50, 50, handleNone},
	} {
		if got := hit(r, tc.x, tc.y, 6); got != tc.want {
			t.Errorf("hit(%v, %v) = %v, want %v", tc.x, tc.y, got, tc.want)
		}
	}
	if hit(rect{}, 0, 0, 6) != handleNone {
		t.Error("an empty selection was hit")
	}
}

func TestDrag(t *testing.T) {
	bounds := rect{0, 0, 1000, 800}
	r := rect{100, 100, 200, 100}

	if got := drag(r, handleMove, 50, -20, bounds, snaps{}); got != (rect{150, 80, 200, 100}) {
		t.Errorf("move = %+v", got)
	}
	if got := drag(r, handleMove, -500, 0, bounds, snaps{}); got.X != 0 || got.W != 200 {
		t.Errorf("move past the edge = %+v", got)
	}
	if got := drag(r, handleSE, 10, 20, bounds, snaps{}); got != (rect{100, 100, 210, 120}) {
		t.Errorf("resize SE = %+v", got)
	}
	// Dragging the left edge past the right one flips the selection.
	if got := drag(r, handleW, 250, 0, bounds, snaps{}); got != (rect{300, 100, 50, 100}) {
		t.Errorf("flip = %+v", got)
	}
	if got := drag(r, handleN, 0, -500, bounds, snaps{}); got.Y != 0 || got.bottom() != 200 {
		t.Errorf("resize past the edge = %+v", got)
	}
}

func TestPixels(t *testing.T) {
	got := pixels(rect{10.4, 20, 100.3, 50}, 2, image.Pt(400, 200))
	if want := image.Rect(20, 40, 222, 140); got != want {
		t.Errorf("pixels = %v, want %v", got, want)
	}
	if got := pixels(rect{150, 50, 100, 100}, 2, image.Pt(400, 200)); got.Max != image.Pt(400, 200) {
		t.Errorf("pixels not clamped: %v", got)
	}
}

func TestToolbarAt(t *testing.T) {
	// Below the selection, right-aligned.
	if x, y := toolbarAt(rect{100, 100, 300, 200}, 200, 40, 1000, 800); x != 200 || y != 308 {
		t.Errorf("below = %v, %v", x, y)
	}
	// No room below: above.
	if _, y := toolbarAt(rect{100, 500, 300, 280}, 200, 40, 1000, 800); y != 452 {
		t.Errorf("above = %v", y)
	}
	// The whole screen: inside.
	if _, y := toolbarAt(rect{0, 0, 1000, 800}, 200, 40, 1000, 800); y != 752 {
		t.Errorf("inside = %v", y)
	}
	// Kept in the window on the left.
	if x, _ := toolbarAt(rect{0, 100, 50, 50}, 200, 40, 1000, 800); x != 4 {
		t.Errorf("left = %v", x)
	}
}

func TestNudgeEdge(t *testing.T) {
	bounds := rect{0, 0, 400, 300}
	sel := rect{100, 80, 50, 40}

	// Move in all four directions.
	if got := nudgeEdge(sel, bounds, -1, 0, nudgeMove); got != (rect{99, 80, 50, 40}) {
		t.Errorf("move left = %+v", got)
	}
	if got := nudgeEdge(sel, bounds, 1, 0, nudgeMove); got != (rect{101, 80, 50, 40}) {
		t.Errorf("move right = %+v", got)
	}
	if got := nudgeEdge(sel, bounds, 0, -1, nudgeMove); got != (rect{100, 79, 50, 40}) {
		t.Errorf("move up = %+v", got)
	}
	if got := nudgeEdge(sel, bounds, 0, 1, nudgeMove); got != (rect{100, 81, 50, 40}) {
		t.Errorf("move down = %+v", got)
	}
	// Move clamps at bounds without shrinking size.
	if got := nudgeEdge(rect{0, 0, 50, 40}, bounds, -5, -5, nudgeMove); got != (rect{0, 0, 50, 40}) {
		t.Errorf("move clamp top-left = %+v", got)
	}
	if got := nudgeEdge(rect{350, 260, 50, 40}, bounds, 5, 5, nudgeMove); got != (rect{350, 260, 50, 40}) {
		t.Errorf("move clamp bottom-right = %+v", got)
	}

	// Expand each of the four edges outward by 1pt.
	if got := nudgeEdge(sel, bounds, -1, 0, nudgeExpand); got != (rect{99, 80, 51, 40}) {
		t.Errorf("expand left = %+v", got)
	}
	if got := nudgeEdge(sel, bounds, 1, 0, nudgeExpand); got != (rect{100, 80, 51, 40}) {
		t.Errorf("expand right = %+v", got)
	}
	if got := nudgeEdge(sel, bounds, 0, -1, nudgeExpand); got != (rect{100, 79, 50, 41}) {
		t.Errorf("expand top = %+v", got)
	}
	if got := nudgeEdge(sel, bounds, 0, 1, nudgeExpand); got != (rect{100, 80, 50, 41}) {
		t.Errorf("expand bottom = %+v", got)
	}
	// Expand clamps to bounds.
	if got := nudgeEdge(rect{0, 0, 400, 300}, bounds, -1, -1, nudgeExpand); got != (rect{0, 0, 400, 300}) {
		t.Errorf("expand clamp top-left = %+v", got)
	}
	if got := nudgeEdge(rect{0, 0, 400, 300}, bounds, 1, 1, nudgeExpand); got != (rect{0, 0, 400, 300}) {
		t.Errorf("expand clamp bottom-right = %+v", got)
	}

	// Shrink each of the four edges inward by 1pt.
	if got := nudgeEdge(sel, bounds, -1, 0, nudgeShrink); got != (rect{101, 80, 49, 40}) {
		t.Errorf("shrink left = %+v", got)
	}
	if got := nudgeEdge(sel, bounds, 1, 0, nudgeShrink); got != (rect{100, 80, 49, 40}) {
		t.Errorf("shrink right = %+v", got)
	}
	if got := nudgeEdge(sel, bounds, 0, -1, nudgeShrink); got != (rect{100, 81, 50, 39}) {
		t.Errorf("shrink top = %+v", got)
	}
	if got := nudgeEdge(sel, bounds, 0, 1, nudgeShrink); got != (rect{100, 80, 50, 39}) {
		t.Errorf("shrink bottom = %+v", got)
	}

	// Minimum 2x2 size protection on shrink from every side.
	tiny := rect{100, 80, 2, 2}
	for _, tc := range []struct {
		name   string
		dx, dy float32
	}{
		{"left", -1, 0},
		{"right", 1, 0},
		{"top", 0, -1},
		{"bottom", 0, 1},
		{"large-left", -10, 0},
		{"large-bottom", 0, 10},
	} {
		if got := nudgeEdge(tiny, bounds, tc.dx, tc.dy, nudgeShrink); got != tiny {
			t.Errorf("shrink tiny %s = %+v, want %+v", tc.name, got, tiny)
		}
	}
	// Shrinking a 3x3 box stops cleanly at 2x2.
	small := rect{100, 80, 3, 3}
	if got := nudgeEdge(small, bounds, -5, 0, nudgeShrink); got != (rect{101, 80, 2, 3}) {
		t.Errorf("shrink 3x3 left = %+v", got)
	}
	if got := nudgeEdge(small, bounds, 0, 5, nudgeShrink); got != (rect{100, 80, 3, 2}) {
		t.Errorf("shrink 3x3 bottom = %+v", got)
	}
}
