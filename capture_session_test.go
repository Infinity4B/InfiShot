package main

import (
	"errors"
	"image"
	"image/color"
	"reflect"
	"strings"
	"testing"
	"time"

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

func TestCaptureFullscreenSingleDisplay(t *testing.T) {
	left := mygo.Display{ID: 2, Bounds: mygo.Rectangle{X: -1920, Y: 0, Width: 1920, Height: 1080}, ScaleFactor: 1}
	main := mygo.Display{ID: 1, Bounds: mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}, ScaleFactor: 2}

	var captured []capture.Rect
	var gotAct action
	var gotImg *image.RGBA
	var gotAt mygo.Rectangle
	var gotScale float64
	var notices []string
	var hudHiddenBeforeTake bool
	cursor := mygo.Point{X: -500, Y: 400}

	var a *app
	a = &app{
		mayCaptureFn: func() bool { return true },
		displaysFn:   func() []mygo.Display { return []mygo.Display{main, left} },
		cursorFn:     func() mygo.Point { return cursor },
		takeRegionFn: func(r capture.Rect) (*image.RGBA, error) {
			hudHiddenBeforeTake = a.hud.req.Text == ""
			captured = append(captured, r)
			scale := 1
			if r.X == 0 {
				scale = 2
			}
			return image.NewRGBA(image.Rect(0, 0, r.W*scale, r.H*scale)), nil
		},
		useFn: func(act action, img *image.RGBA, at mygo.Rectangle, _ bool, scale float64) {
			gotAct, gotImg, gotAt, gotScale = act, img, at, scale
		},
		notifyFn: func(title, body string) { notices = append(notices, title+": "+body) },
	}
	a.hud.req = toastReq{Text: "previous toast"}

	a.captureFullscreen()

	wantRect := []capture.Rect{{X: -1920, Y: 0, W: 1920, H: 1080}}
	if !reflect.DeepEqual(captured, wantRect) {
		t.Fatalf("captured = %v, want only cursor display %v", captured, wantRect)
	}
	if !hudHiddenBeforeTake {
		t.Fatal("Toast HUD was not hidden before fullscreen capture")
	}
	if gotAct != actCopy || gotAt != left.Bounds || gotScale != 1 || gotImg == nil || gotImg.Bounds().Size() != image.Pt(1920, 1080) {
		t.Fatalf("unexpected fullscreen output: act=%v at=%+v scale=%v img=%v", gotAct, gotAt, gotScale, gotImg.Bounds())
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "1920 × 1080") {
		t.Fatalf("unexpected notices: %v", notices)
	}

	// Capture on Retina main display propagates ScaleFactor=2.
	cursor = mygo.Point{X: 200, Y: 200}
	a.captureFullscreen()
	if gotScale != 2 || gotImg.Bounds().Size() != image.Pt(2880, 1800) {
		t.Fatalf("Retina fullscreen output: scale=%v size=%v", gotScale, gotImg.Bounds().Size())
	}
}

func TestCaptureLastRegionHitAndFallback(t *testing.T) {
	main := mygo.Display{ID: 1, Bounds: mygo.Rectangle{X: 0, Y: 0, Width: 400, Height: 300}, ScaleFactor: 2}
	ext := mygo.Display{ID: 2, Bounds: mygo.Rectangle{X: 400, Y: 0, Width: 500, Height: 300}, ScaleFactor: 1}

	var gotAct action
	var gotImg *image.RGBA
	var gotAt mygo.Rectangle
	var gotScale float64
	var notices []string
	var hudHiddenBeforeTake bool
	interactiveCalls := 0
	displays := []mygo.Display{main, ext}

	var a *app
	a = &app{
		mayCaptureFn: func() bool { return true },
		displaysFn:   func() []mygo.Display { return displays },
		takeRegionFn: func(r capture.Rect) (*image.RGBA, error) {
			hudHiddenBeforeTake = a.hud.req.Text == ""
			scale := 1
			if r.X == 0 {
				scale = 2
			}
			img := image.NewRGBA(image.Rect(0, 0, r.W*scale, r.H*scale))
			// Mark top-left pixel of expected selection (50, 40)@2x -> (100, 80).
			if scale == 2 {
				img.SetRGBA(100, 80, color.RGBA{0xAA, 0xBB, 0xCC, 255})
			}
			return img, nil
		},
		useFn: func(act action, img *image.RGBA, at mygo.Rectangle, _ bool, scale float64) {
			gotAct, gotImg, gotAt, gotScale = act, img, at, scale
		},
		startCaptureFn: func(bool) { interactiveCalls++ },
		notifyFn:       func(title, body string) { notices = append(notices, title+": "+body) },
	}

	// 1. No previous selection -> notify and fall back to interactive capture.
	a.captureLastRegion()
	if interactiveCalls != 1 || gotImg != nil {
		t.Fatalf("expected fallback with no last selection: interactive=%d img=%v", interactiveCalls, gotImg)
	}

	// 2. Record a valid selection on Retina main display -> direct hit, hide HUD, pass ScaleFactor=2.
	a.recordLastSelection(main.Bounds, rect{X: 50, Y: 40, W: 100, H: 60})
	a.hud.req = toastReq{Text: "previous toast"}
	a.captureLastRegion()
	if interactiveCalls != 1 {
		t.Fatalf("valid last selection should not fall back, interactive=%d", interactiveCalls)
	}
	if !hudHiddenBeforeTake {
		t.Fatal("Toast HUD was not hidden before last-region capture")
	}
	wantAt := mygo.Rectangle{X: 50, Y: 40, Width: 100, Height: 60}
	if gotAct != actCopy || gotAt != wantAt || gotScale != 2 || gotImg == nil || gotImg.Bounds().Size() != image.Pt(200, 120) {
		t.Fatalf("unexpected hit result: act=%v at=%+v scale=%v bounds=%v", gotAct, gotAt, gotScale, gotImg.Bounds())
	}
	if c := gotImg.RGBAAt(0, 0); c != (color.RGBA{0xAA, 0xBB, 0xCC, 255}) {
		t.Fatalf("cropped origin pixel = %v, want {170 187 204 255}", c)
	}

	// 3. Display disconnected / changed resolution -> safe fallback, no panic.
	gotImg = nil
	a.recordLastSelection(ext.Bounds, rect{X: 100, Y: 50, W: 200, H: 100})
	displays = []mygo.Display{main} // ext removed
	a.captureLastRegion()
	if interactiveCalls != 2 || gotImg != nil {
		t.Fatalf("expected fallback when display removed: interactive=%d img=%v", interactiveCalls, gotImg)
	}

	// 4. Out-of-bounds selection -> safe fallback, no panic.
	a.lastSel = lastSelection{
		displayBounds: main.Bounds,
		sel:           rect{X: 350, Y: 250, W: 100, H: 100},
		valid:         true,
	}
	a.captureLastRegion()
	if interactiveCalls != 3 || gotImg != nil {
		t.Fatalf("expected fallback when selection out of bounds: interactive=%d img=%v", interactiveCalls, gotImg)
	}
}

func TestWaitMenuClosedEarlyExitAndTimeout(t *testing.T) {
	polls := 0
	start := time.Now()
	waitMenuClosed(func() bool {
		polls++
		return polls < 3
	}, 5*time.Millisecond, 250*time.Millisecond)
	if polls != 3 {
		t.Fatalf("polls = %d, want 3", polls)
	}
	if elapsed := time.Since(start); elapsed >= 150*time.Millisecond {
		t.Fatalf("waitMenuClosed did not exit early: %v", elapsed)
	}

	start = time.Now()
	waitMenuClosed(func() bool { return true }, 5*time.Millisecond, 30*time.Millisecond)
	if elapsed := time.Since(start); elapsed < 25*time.Millisecond || elapsed > 150*time.Millisecond {
		t.Fatalf("timeout fallback duration = %v", elapsed)
	}
}

func TestDelayBadgeViewCancels(t *testing.T) {
	d := &delayBadge{remaining: 3, running: true}
	tt := ui.NewTester(d.view, 196, 60)
	if !tt.HasText("3") {
		t.Fatalf("countdown text missing: %q", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if d.active() {
		t.Fatal("clicking cancel did not stop countdown")
	}

	d.remaining, d.running = 5, true
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if d.active() {
		t.Fatal("pressing Esc did not stop countdown")
	}
}

func TestDelayBadgeHidesHUDAtZero(t *testing.T) {
	a := &app{}
	a.hud.req = toastReq{Text: "visible toast"}
	d := &delayBadge{a: a, remaining: 1, running: true, seq: 1}
	d.tick(1)
	if d.active() {
		t.Fatal("delay badge remained active at 0")
	}
	if a.hud.req.Text != "" {
		t.Fatalf("Toast HUD was not hidden when delay countdown reached 0: %+v", a.hud.req)
	}
}

func TestOverlayFinishRecordsLastSelectionForRecapture(t *testing.T) {
	main := mygo.Display{ID: 1, Bounds: mygo.Rectangle{X: 0, Y: 0, Width: 400, Height: 300}, ScaleFactor: 2}
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	img.SetRGBA(80, 60, color.RGBA{0x12, 0x34, 0x56, 255})

	var lastUsed *image.RGBA
	var lastScale float64
	a := &app{
		mayCaptureFn: func() bool { return true },
		displaysFn:   func() []mygo.Display { return []mygo.Display{main} },
		takeRegionFn: func(capture.Rect) (*image.RGBA, error) { return img, nil },
		useFn: func(_ action, shot *image.RGBA, _ mygo.Rectangle, _ bool, scale float64) {
			lastUsed, lastScale = shot, scale
		},
		notifyFn: func(string, string) {},
	}
	o := &overlay{
		a:       a,
		display: main,
		img:     img,
		bmp:     ui.NewBitmap(img),
		scale:   2,
		sel:     rect{X: 40, Y: 30, W: 120, H: 80},
		has:     true,
		size:    1,
	}
	o.mosaic = mosaics{img: img, scale: 2}
	o.finish(actCopy)

	if !a.lastSel.valid || a.lastSel.displayBounds != main.Bounds || a.lastSel.sel != (rect{40, 30, 120, 80}) {
		t.Fatalf("overlay.finish did not record lastSel: %+v", a.lastSel)
	}
	if lastScale != 2 {
		t.Fatalf("overlay.finish scale = %v, want 2", lastScale)
	}

	lastUsed, lastScale = nil, 0
	a.captureLastRegion()
	if lastUsed == nil || lastUsed.Bounds().Size() != image.Pt(240, 160) || lastScale != 2 {
		t.Fatalf("recapture size = %v scale = %v, want 240x160 scale=2", lastUsed.Bounds(), lastScale)
	}
	if c := lastUsed.RGBAAt(0, 0); c != (color.RGBA{0x12, 0x34, 0x56, 255}) {
		t.Fatalf("recapture pixel = %v", c)
	}
}

func TestTriggerDelayCaptureCancelsWhenAlreadyActive(t *testing.T) {
	var notices []string
	a := &app{
		delay:    &delayBadge{remaining: 2, running: true},
		notifyFn: func(title, body string) { notices = append(notices, title) },
	}
	a.triggerDelayCapture()
	if a.delay.active() {
		t.Fatal("re-triggering delay shortcut did not cancel active countdown")
	}
	if len(notices) != 1 || notices[0] != "已取消延时截图" {
		t.Fatalf("unexpected notices: %v", notices)
	}
}
