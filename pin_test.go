package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/Infinity4B/infishot/internal/ocr"
)

func pinImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), uint8(x + y), 255})
		}
	}
	return img
}

func TestPinTransforms(t *testing.T) {
	img := pinImage(5, 3)
	orig := bytes.Clone(img.Pix)
	rot, flip := rotateCW90(img), flipHorizontal(img)
	if rot.Rect.Size() != image.Pt(3, 5) || rot.RGBAAt(2, 4) != img.RGBAAt(4, 0) || flip.RGBAAt(0, 1) != img.RGBAAt(4, 1) {
		t.Fatal("wrong direction")
	}
	for range 3 {
		rot = rotateCW90(rot)
	}
	if rot.Rect != img.Rect || !bytes.Equal(rot.Pix, orig) || !bytes.Equal(flipHorizontal(flip).Pix, orig) || !bytes.Equal(img.Pix, orig) {
		t.Fatal("lossy or modified source")
	}
}

func TestPinFit(t *testing.T) {
	area := mygo.Rectangle{X: -1000, Y: 30, Width: 1000, Height: 800}
	for _, tc := range []struct {
		w, h int
		want mygo.Rectangle
	}{
		{2000, 1000, mygo.Rectangle{X: -925, Y: 217, Width: 850, Height: 425}},
		{500, 1000, mygo.Rectangle{X: -670, Y: 90, Width: 340, Height: 680}},
		{100, 80, mygo.Rectangle{X: -550, Y: 390, Width: 100, Height: 80}},
	} {
		got, k := fitPinBounds(mygo.Rectangle{Width: tc.w, Height: tc.h}, area)
		if got != tc.want || k > 1 {
			t.Errorf("fit %dx%d = %+v at %v", tc.w, tc.h, got, k)
		}
	}
}

func TestPinSnap(t *testing.T) {
	area := mygo.Rectangle{X: -100, Y: 20, Width: 1000, Height: 800}
	size := mygo.Point{X: 100, Y: 60}
	other := []mygo.Rectangle{{X: 300, Y: 300, Width: 200, Height: 200}}
	for _, tc := range []struct{ x, y, wx, wy int }{
		{-94, 15, -100, 20}, {805, 754, 800, 760},
		{295, 306, 300, 300}, {404, 439, 400, 440},
		{194, 244, 200, 240}, {505, 496, 500, 500},
		{293, 507, 293, 507},
	} {
		pos := mygo.Point{X: tc.x, Y: tc.y}
		if got := snapPinPosition(pos, size, other, area, pinReach(0)); got.X != tc.wx || got.Y != tc.wy {
			t.Errorf("%v snapped to %v", tc, got)
		}
		if got := snapPinPosition(pos, size, other, area, pinReach(ui.Alt|ui.Shift)); got != pos {
			t.Errorf("option moved %+v", tc)
		}
	}
}

func TestPinToolbarBounds(t *testing.T) {
	area := mygo.Rectangle{X: -500, Y: 20, Width: 500, Height: 400}
	for _, tc := range []struct{ x, y, wx, wy int }{
		{-300, 40, -350, 145}, {-300, 300, -350, 255}, {-495, 40, -500, 145}, {-105, 40, -200, 145},
	} {
		got := toolbarBounds(mygo.Rectangle{X: tc.x, Y: tc.y, Width: 100, Height: 100}, area, 200, 40)
		if got.X != tc.wx || got.Y != tc.wy || got.Width != 200 || got.Height != 40 {
			t.Errorf("%+v placed at %+v", tc, got)
		}
	}
}

func pinResult(text string) ocr.Result {
	return ocr.Result{Lines: []ocr.Line{{Text: text, Box: ocr.Rect{X: .2, Y: .2, W: .4, H: .1}}}}
}

func TestPinDoubleClickGuard(t *testing.T) {
	now := time.Unix(1000, 0)
	p := &pin{text: newTextLayer(pinResult("text")), size: ui.Point{X: 200, Y: 100}}
	if p.text.on(.16, .25) || !p.nearText(.16, .25) || shouldDoubleClickClose(now, time.Time{}, p.nearText(.16, .25)) {
		t.Fatal("close margin must not expand selection hit area")
	}
	if shouldDoubleClickClose(now, now.Add(-449*time.Millisecond), false) || !shouldDoubleClickClose(now, now.Add(-450*time.Millisecond), p.nearText(.9, .9)) {
		t.Fatal("guard duration")
	}
	p.selectAll()
	p.input(ui.InputEvent{Kind: ui.InputPointerDown, X: 180, Y: 90, Clicks: 2})
	if p.hasSelection() || p.clearSelAt.IsZero() {
		t.Fatal("double click did not clear selection safely")
	}
}

func TestPinCrop(t *testing.T) {
	src := pinImage(400, 200)
	b := mygo.Rectangle{X: -120, Y: 80, Width: 160, Height: 80}
	img, got := cropPin(src, rect{20, 12, 100, 40}, b)
	if got != (mygo.Rectangle{X: -100, Y: 92, Width: 100, Height: 40}) || img.Rect.Size() != image.Pt(250, 100) {
		t.Fatalf("crop %v %v", got, img.Rect)
	}
	for y := range 100 {
		for x := range 250 {
			if img.RGBAAt(x, y) != src.RGBAAt(x+50, y+30) {
				t.Fatalf("crop pixel %d,%d", x, y)
			}
		}
	}
	tiny, got := cropPin(src, rect{159, 79, 20, 10}, b)
	if tiny.Rect.Size() != image.Pt(3, 3) || got != (mygo.Rectangle{X: 32, Y: 152, Width: 8, Height: 8}) {
		t.Fatalf("tiny crop %v %v", tiny.Rect, got)
	}
	if invalid, _ := cropPin(src, rect{}, b); invalid != nil {
		t.Fatal("empty crop")
	}
}

func TestPinOCROutOfOrder(t *testing.T) {
	p := &pin{a: &app{}, win: &mygo.Window{}, text: newTextLayer(pinResult("old")), recognizing: true}
	p.selectAll()
	old := p.ocrGen
	p.applyEditedImage(pinImage(6, 5))
	if p.ocrGen != old+1 || p.text != nil || p.hasSelection() || p.bmp == nil {
		t.Fatal("image replacement did not reset OCR")
	}
	p.recognizing = true
	p.finishRecognition(old, pinResult("expired"), nil)
	if !p.recognizing || p.text != nil {
		t.Fatal("stale completion disturbed pending work")
	}
	p.finishRecognition(p.ocrGen, pinResult("current"), nil)
	p.finishRecognition(old, pinResult("expired"), nil)
	if p.recognizing || p.text.text(p.text.all()) != "current" {
		t.Fatal("stale OCR won")
	}
}

func TestPinAnnotationNativeResolution(t *testing.T) {
	img := pinImage(201, 99)
	a := newAnnotationCanvas(img, 2.01, rect{W: 100, H: 50})
	a.shapes = []*shape{{tool: toolRect, solid: true, color: ui.RGB(255, 0, 0), pts: []ui.Point{{X: 20, Y: 10}, {X: 40, Y: 30}}}}
	got := renderPinAnnotations(&a)
	if got.Rect != img.Rect || got.RGBAAt(60, 40) != (color.RGBA{255, 0, 0, 255}) || got.RGBAAt(30, 15) != img.RGBAAt(30, 15) || got.RGBAAt(200, 98) != img.RGBAAt(200, 98) {
		t.Fatalf("scaled output %v %v %v %v", got.Rect, got.RGBAAt(60, 40), got.RGBAAt(30, 15), got.RGBAAt(200, 98))
	}
}

func TestPinEditInput(t *testing.T) {
	img := pinImage(200, 100)
	p := &pin{mode: pinCrop, img: img, bmp: ui.NewBitmap(img), bar: &pinToolbar{win: &mygo.Window{}}}
	p.edit.canvas = newAnnotationCanvas(img, 2, rect{W: 100, H: 50})
	v := ui.NewTester(p.view, 100, 50)
	v.Press(10, 5)
	v.Move(75, 35)
	v.Release(75, 35)
	v.Press(75, 35)
	v.Move(90, 40)
	v.Release(90, 40)
	if p.edit.crop != (rect{10, 5, 80, 35}) || p.dragging {
		t.Fatalf("adjusted crop %+v", p.edit.crop)
	}
	p.mode = pinAnnotate
	v.Key(0, ui.KeyR)
	v.Press(10, 10)
	v.Move(60, 40)
	v.Release(60, 40)
	if len(p.edit.canvas.shapes) != 1 || p.edit.canvas.shapes[0].tool != toolRect || p.img != img {
		t.Fatal("editor did not isolate R and drawing")
	}
}

func TestPinEscapeCommitsTextBeforeLeavingEdit(t *testing.T) {
	img := pinImage(240, 120)
	p := &pin{mode: pinAnnotate, img: img, bmp: ui.NewBitmap(img), bar: &pinToolbar{}}
	p.edit.canvas = newAnnotationCanvas(img, 2, rect{W: 120, H: 60})
	a := &p.edit.canvas
	a.tool = toolRect
	a.HandlePointer(ui.InputEvent{Kind: ui.InputPointerDown, X: 5, Y: 5})
	a.HandlePointer(ui.InputEvent{Kind: ui.InputPointerUp, X: 80, Y: 50})
	first := a.shapes[0]
	a.pick(toolText)
	a.HandlePointer(ui.InputEvent{Kind: ui.InputPointerDown, X: 12, Y: 24})
	v := ui.NewTester(p.view, 120, 60)
	v.Type("note")
	v.Key(0, ui.KeyEscape)
	if p.mode != pinAnnotate || a.editing != nil || len(a.shapes) != 2 ||
		a.shapes[0] != first || a.shapes[1].tool != toolText || a.shapes[1].text != "note" {
		t.Fatalf("first Esc: mode=%d editing=%v shapes=%v", p.mode, a.editing, a.shapes)
	}
	v.Key(0, ui.KeyEscape)
	if p.mode != pinView || p.img != img || len(a.shapes) != 0 {
		t.Fatal("second Esc should cancel editing without replacing the image")
	}
}

func TestPinSaveScale(t *testing.T) {
	if got := (&pin{w: 200}).exportScale(); got != 1 {
		t.Fatalf("nil image scale: got %v, want 1", got)
	}
	img := pinImage(400, 200)
	for _, tc := range []struct{ width, want float64 }{
		{200, 2}, {400, 1}, {0, 1}, {-1, 1}, {math.NaN(), 1}, {math.Inf(1), 1}, {math.SmallestNonzeroFloat64, 1},
	} {
		p := &pin{a: &app{}, img: img, w: tc.width, zoom: 0.5, bar: &pinToolbar{visible: true}}
		var calls []action
		p.a.useFn = func(act action, got *image.RGBA, _ mygo.Rectangle, _ bool, scale float64) {
			calls = append(calls, act)
			if got != img || scale != tc.want {
				t.Errorf("action %v width %v: got scale %v, want %v", act, tc.width, scale, tc.want)
			}
		}
		p.save()
		v := ui.NewTester(p.toolbarView, 360, 40)
		v.Move(180, 20)
		v.ClickAt(180, 20)
		if !slices.Equal(calls, []action{actSaveAs, actQuickSave}) {
			t.Fatalf("save actions: %v", calls)
		}
	}
}

func TestPinDrag(t *testing.T) {
	p := &pin{size: ui.Point{X: 100, Y: 100}, text: newTextLayer(pinResult("text"))}
	p.input(ui.InputEvent{Kind: ui.InputPointerDown, X: 10, Y: 10, Mods: ui.Cmd})
	p.input(ui.InputEvent{Kind: ui.InputPointerMove, X: 14, Y: 10})
	if !p.cmdDragPending || p.dragging {
		t.Fatal("command drag threshold")
	}
	p.input(ui.InputEvent{Kind: ui.InputPointerUp})
	p.input(ui.InputEvent{Kind: ui.InputPointerDown, X: 40, Y: 25, Mods: ui.Cmd})
	if p.cmdDragPending || !p.selecting {
		t.Fatal("text selection lost")
	}
	img := pinImage(500, 1000)
	if got := pinPreview(img).Rect.Size(); got != image.Pt(80, 160) {
		t.Fatal(got)
	}
	path := filepath.Join(t.TempDir(), "文件 #1.png")
	if err := writeSavedPNG(path, img); err != nil {
		t.Fatal(err)
	}
	d, err := pinDragData(path)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := d.Files()
	if err != nil || !slices.Equal(paths, []string{path}) {
		t.Fatal(paths, err)
	}
	file, _ := d.Read(transfer.FileList)
	uri, _ := d.Read(transfer.URIList)
	data, _ := d.Read(transfer.PNG)
	got, err := png.Decode(bytes.NewReader(data))
	if err != nil || got.Bounds() != img.Rect || !bytes.Contains(data, []byte("sRGB")) || len(uri) == 0 || !bytes.Equal(file, uri) {
		t.Fatal("incomplete representations", err)
	}
}

func TestPinToolbarLevel(t *testing.T) {
	p := &pin{win: &mygo.Window{}, bar: &pinToolbar{win: &mygo.Window{}, visible: true}}
	var calls []*mygo.Window
	record := func(w *mygo.Window) { calls = append(calls, w) }
	p.setLevel(record)
	p.bar.visible = false
	p.setLevel(record)
	if !slices.Equal(calls, []*mygo.Window{p.win, p.bar.win, p.win}) {
		t.Fatal("panel not paired with pin")
	}
}

func TestPinToolbarActions(t *testing.T) {
	img := pinImage(100, 50)
	p := &pin{a: &app{}, win: &mygo.Window{}, img: img, bar: &pinToolbar{win: &mygo.Window{}, visible: true}}
	var saved *image.RGBA
	p.a.useFn = func(act action, got *image.RGBA, _ mygo.Rectangle, _ bool, _ float64) {
		if act == actQuickSave {
			saved = got
		}
	}
	v := ui.NewTester(p.toolbarView, 360, 40)
	v.Move(180, 20)
	v.ClickAt(180, 20)
	if !p.bar.hovered || saved != img {
		t.Fatalf("quick save not reachable, hover=%v", p.bar.hovered)
	}
	v.ClickAt(244, 20)
	if p.img.RGBAAt(0, 0) != img.RGBAAt(99, 0) {
		t.Fatal("flip not reachable")
	}
	p.mode = pinAnnotate
	var run func()
	edit := ui.NewTester(func(c *ui.Context) {
		run = p.editControls(c, 512)
		if run != nil {
			run()
		}
	}, 512, 64)
	edit.ClickAt(80, 16)
	if p.edit.canvas.tool != toolArrow {
		t.Fatalf("tool=%v", p.edit.canvas.tool)
	}
}

func TestPinHideCancelsOnlyActiveGesture(t *testing.T) {
	p := &pin{mode: pinAnnotate, opacity: .4, zoom: 2}
	p.edit.canvas = newAnnotationCanvas(pinImage(200, 100), 2, rect{W: 100, H: 50})
	a := &p.edit.canvas
	a.tool = toolRect
	a.HandlePointer(ui.InputEvent{Kind: ui.InputPointerDown, X: 10, Y: 10})
	a.HandlePointer(ui.InputEvent{Kind: ui.InputPointerUp, X: 40, Y: 40})
	a.HandlePointer(ui.InputEvent{Kind: ui.InputPointerDown, X: 20, Y: 10})
	p.stopGestures()
	if a.busy() || len(a.shapes) != 1 || p.mode != pinAnnotate || p.opacity != .4 || p.zoom != 2 {
		t.Fatal("hide changed persistent state or left an active gesture")
	}
	app := &app{pins: []*pin{p, {ghost: true, hidden: true}, {ghost: true}}}
	if app.ghostCount() != 2 || app.togglePinsLabel() != "显示所有贴图" {
		t.Fatal("hidden ghost missing from tray")
	}
	app.removePin(app.pins[1])
	if app.ghostCount() != 1 || app.togglePinsLabel() != "隐藏所有贴图" {
		t.Fatal("stale tray state")
	}
}
