package main

import (
	"errors"
	"image"
	"reflect"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Infinity4B/infishot/internal/capture"
)

func TestCaptureDisplaysKeepsIndependentImages(t *testing.T) {
	left := mygo.Rectangle{X: -1920, Y: 0, Width: 1920, Height: 1080}
	main := mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}
	above := mygo.Rectangle{X: 0, Y: -900, Width: 1440, Height: 900}
	displays := []mygo.Display{{Bounds: main}, {Bounds: main}, {Bounds: left}, {Bounds: above}, {}}
	unavailable := errors.New("display disconnected")
	var attempted []capture.Rect
	shots, err := captureDisplays(displays, func(r capture.Rect) (*image.RGBA, error) {
		attempted = append(attempted, r)
		if r.Y < 0 {
			return nil, unavailable
		}
		scale := 1
		if r.X == 0 {
			scale = 2
		}
		return image.NewRGBA(image.Rect(0, 0, r.W*scale, r.H*scale)), nil
	})
	want := []capture.Rect{{X: 0, Y: 0, W: 1440, H: 900}, {X: -1920, W: 1920, H: 1080}, {Y: -900, W: 1440, H: 900}}
	if !reflect.DeepEqual(attempted, want) {
		t.Fatalf("captured desktop rectangles %v, want %v", attempted, want)
	}
	if !errors.Is(err, unavailable) || len(shots) != 2 {
		t.Fatalf("got %d images and error %v", len(shots), err)
	}
	if shots[0].img.Bounds().Size() != image.Pt(2880, 1800) || shots[1].img.Bounds().Size() != image.Pt(1920, 1080) {
		t.Fatal("independent pixel dimensions were not preserved")
	}
}

func TestCaptureSessionChoosesAnyDisplayAndKeepsDragOnOrigin(t *testing.T) {
	a := &app{}
	s := &captureSession{app: a}
	a.screenshot = s
	main := &overlay{a: a, session: s, display: mygo.Display{Bounds: mygo.Rectangle{Width: 200, Height: 100}}}
	left := &overlay{a: a, session: s, display: mygo.Display{Bounds: mygo.Rectangle{X: -120, Width: 120, Height: 100}}}
	s.overlays = []*overlay{main, left}

	s.focus(mygo.Point{X: 0, Y: 32})
	if s.active != main {
		t.Fatal("shared edge belongs to the display on the right")
	}
	left.input(ui.InputEvent{Kind: ui.InputPointerMove, X: 15, Y: 20})
	if s.active != left {
		t.Fatal("hover did not move the active overlay")
	}
	left.input(ui.InputEvent{Kind: ui.InputPointerDown, X: 15, Y: 20})
	main.input(ui.InputEvent{Kind: ui.InputPointerMove, X: 24, Y: 53})
	if s.active != left || main.grab != handleNone {
		t.Fatal("moving across the boundary transferred an in-progress drag")
	}
	left.input(ui.InputEvent{Kind: ui.InputPointerUp, X: 120, Y: 60, Canceled: true})
	if len(s.overlays) != 2 || left.has || main.done {
		t.Fatal("a canceled drag must leave both displays available")
	}

	main.input(ui.InputEvent{Kind: ui.InputPointerDown, X: 25, Y: 40})
	main.input(ui.InputEvent{Kind: ui.InputPointerMove, X: -20, Y: 65})
	main.input(ui.InputEvent{Kind: ui.InputPointerUp, X: -20, Y: 65})
	if !main.has || main.sel.X != 0 || main.sel.right() != 25 || main.sel.Y != 40 || main.sel.bottom() != 65 {
		t.Fatalf("selection crossed the screen boundary: %+v", main.sel)
	}
	if s.active != main || !left.done || len(s.overlays) != 1 {
		t.Fatal("a completed selection did not dismiss only the other overlay")
	}
	s.windowClosed(left) // a delayed OS notification is harmless
	if a.screenshot != s || main.done {
		t.Fatal("closing the inactive screen ended the selected screen")
	}
	main.cancel()
	if a.screenshot != nil || !main.done {
		t.Fatal("cancel left a live screenshot session")
	}
}

func TestCaptureSessionClosingUnselectedWindowEndsWholeSession(t *testing.T) {
	a := &app{}
	s := &captureSession{app: a}
	a.screenshot = s
	first, second := &overlay{session: s}, &overlay{session: s}
	s.overlays, s.active = []*overlay{first, second}, first
	second.cancel()
	if a.screenshot != nil || !first.done || !second.done {
		t.Fatal("all overlay windows should end with the session")
	}
}

func TestCaptureSessionCompletesOnSecondaryDisplay(t *testing.T) {
	s := &captureSession{}
	first := &overlay{session: s, display: mygo.Display{Bounds: mygo.Rectangle{Width: 200, Height: 100}}}
	second := &overlay{session: s, display: mygo.Display{Bounds: mygo.Rectangle{Y: -240, Width: 300, Height: 240}}}
	s.overlays, s.active = []*overlay{first, second}, first

	// A first click works even if the OS didn't deliver a hover event.
	second.input(ui.InputEvent{Kind: ui.InputPointerDown, X: 30, Y: 26})
	second.input(ui.InputEvent{Kind: ui.InputPointerUp, X: 146, Y: 90})
	if !second.has || second.sel != (rect{X: 30, Y: 26, W: 116, H: 64}) {
		t.Fatalf("wrong selection on display above main: %+v", second.sel)
	}
	if s.active != second || !first.done || second.done {
		t.Fatal("the secondary display did not become the sole selected window")
	}
}
