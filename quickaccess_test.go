package main

import (
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestQuickAccessThumbnailScalingAndMemoryInvariant(t *testing.T) {
	// Verify struct memory invariant: quickAccessCard must never hold *image.RGBA or image.Image.
	qaType := reflect.TypeOf(quickAccessCard{})
	rgbaType := reflect.TypeOf((*image.RGBA)(nil))
	imgIface := reflect.TypeOf((*image.Image)(nil)).Elem()
	for i := 0; i < qaType.NumField(); i++ {
		ft := qaType.Field(i).Type
		if ft == rgbaType || (ft.Kind() == reflect.Interface && ft.Implements(imgIface)) {
			t.Fatalf("quickAccessCard field %s has forbidden full-image type %v", qaType.Field(i).Name, ft)
		}
	}

	// 5K (5120x2880) 16:9 screenshot -> <= 220x140pt @2x (440x280px).
	big := image.NewRGBA(image.Rect(0, 0, 5120, 2880))
	big.SetRGBA(0, 0, color.RGBA{R: 0x33, G: 0x88, B: 0xCC, A: 0xFF})
	thumb, dispW, dispH := makeQuickAccessThumb(big)
	if thumb == nil {
		t.Fatal("nil thumbnail for 5K image")
	}
	w, h := thumb.Bounds().Dx(), thumb.Bounds().Dy()
	if w > quickAccessMaxThumbPxW || h > quickAccessMaxThumbPxH {
		t.Fatalf("5K thumb pixels = %dx%d, exceeds %dx%d", w, h, quickAccessMaxThumbPxW, quickAccessMaxThumbPxH)
	}
	if w != 440 || h != 248 {
		t.Fatalf("5K thumb pixels = %dx%d, want 440x248", w, h)
	}
	if dispW > quickAccessMaxThumbW || dispH > quickAccessMaxThumbH || dispW != 220 || dispH != 124 {
		t.Fatalf("5K thumb DIPs = %dx%d, want 220x124", dispW, dispH)
	}

	// Tall portrait image (1000x4000) -> constrained by height 280px (140pt).
	tall := image.NewRGBA(image.Rect(0, 0, 1000, 4000))
	thumbTall, tw, th := makeQuickAccessThumb(tall)
	if thumbTall.Bounds().Dx() != 70 || thumbTall.Bounds().Dy() != 280 {
		t.Fatalf("portrait thumb pixels = %dx%d, want 70x280", thumbTall.Bounds().Dx(), thumbTall.Bounds().Dy())
	}
	if tw > quickAccessMaxThumbW || th > quickAccessMaxThumbH || th != 140 {
		t.Fatalf("portrait thumb DIPs = %dx%d, want <= 220x140 with h=140", tw, th)
	}

	// Small image (100x80) is not upscaled and does not alias source pixels.
	small := image.NewRGBA(image.Rect(0, 0, 100, 80))
	small.SetRGBA(10, 10, color.RGBA{R: 250, G: 10, B: 20, A: 255})
	thumbSmall, sw, sh := makeQuickAccessThumb(small)
	if thumbSmall.Bounds().Dx() != 100 || thumbSmall.Bounds().Dy() != 80 || sw != 100 || sh != 80 {
		t.Fatalf("small thumb = %dx%d DIPs=%dx%d", thumbSmall.Bounds().Dx(), thumbSmall.Bounds().Dy(), sw, sh)
	}
	small.SetRGBA(10, 10, color.RGBA{R: 0, G: 0, B: 0, A: 255})
	if c := thumbSmall.RGBAAt(10, 10); c.R != 250 {
		t.Fatalf("small thumb aliased source slice: %+v", c)
	}
}

func TestQuickAccessCountdownHoverDragAndReplacement(t *testing.T) {
	bmp1 := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 40, 30)))
	bmp2 := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 60, 40)))

	hides := 0
	q := &quickAccessCard{
		headless: true,
		onHide:   func() { hides++ },
	}
	q.show(quickAccessReq{
		thumb:     bmp1,
		thumbW:    40,
		thumbH:    30,
		imgW:      400,
		imgH:      300,
		filePath:  "/tmp/first.png",
		historyID: 1,
		seconds:   1,
	})
	seq1 := q.seq
	if !q.visible || q.remaining != time.Second || q.thumb != bmp1 {
		t.Fatalf("initial state: visible=%v rem=%v thumb=%p", q.visible, q.remaining, q.thumb)
	}

	// Normal tick decrements remaining.
	if !q.tick(seq1, 200*time.Millisecond) || q.remaining != 800*time.Millisecond {
		t.Fatalf("after 1 tick: rem=%v", q.remaining)
	}

	// Hovered pauses countdown.
	q.setHovered(true)
	for range 3 {
		if !q.tick(seq1, 200*time.Millisecond) {
			t.Fatal("hovered tick hid card")
		}
	}
	if q.remaining != 800*time.Millisecond {
		t.Fatalf("hovered should pause countdown, rem=%v", q.remaining)
	}

	// Unhover resumes countdown.
	q.setHovered(false)
	if !q.tick(seq1, 200*time.Millisecond) || q.remaining != 600*time.Millisecond {
		t.Fatalf("after unhover tick: rem=%v", q.remaining)
	}

	// Dragging pauses countdown.
	q.setDragging(true)
	if !q.tick(seq1, 200*time.Millisecond) || q.remaining != 600*time.Millisecond {
		t.Fatalf("dragging should pause countdown, rem=%v", q.remaining)
	}
	q.setDragging(false)

	// New screenshot replaces thumbnail immediately and resets countdown.
	q.show(quickAccessReq{
		thumb:     bmp2,
		thumbW:    60,
		thumbH:    40,
		imgW:      600,
		imgH:      400,
		filePath:  "/tmp/second.png",
		historyID: 2,
		seconds:   2,
	})
	seq2 := q.seq
	if seq2 == seq1 || q.thumb != bmp2 || q.remaining != 2*time.Second || q.filePath != "/tmp/second.png" {
		t.Fatalf("replacement state: seq=%d/%d thumb=%p rem=%v path=%q", seq1, seq2, q.thumb, q.remaining, q.filePath)
	}
	// Stale tick from previous sequence must be ignored.
	if q.tick(seq1, 5*time.Second) || !q.visible || q.remaining != 2*time.Second {
		t.Fatalf("stale seq tick mutated card: visible=%v rem=%v", q.visible, q.remaining)
	}

	// Ticking to zero hides card and releases thumbnail reference.
	for i := 0; i < 9; i++ {
		if !q.tick(seq2, 200*time.Millisecond) {
			t.Fatalf("hid too early at tick %d, rem=%v", i, q.remaining)
		}
	}
	if q.tick(seq2, 200*time.Millisecond) {
		t.Fatal("expected hide at zero")
	}
	if q.visible || q.remaining != 0 || q.thumb != nil || q.filePath != "" || hides != 1 {
		t.Fatalf("after expire: visible=%v rem=%v thumb=%v path=%q hides=%d", q.visible, q.remaining, q.thumb, q.filePath, hides)
	}
}

func TestQuickAccessViewActions(t *testing.T) {
	bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 120, 80)))
	var events []string
	var lastTarget quickAccessTarget

	q := &quickAccessCard{
		headless: true,
		onPin: func(target quickAccessTarget) {
			events = append(events, "pin")
			lastTarget = target
		},
		onAnnotate: func(target quickAccessTarget) {
			events = append(events, "annotate")
			lastTarget = target
		},
		onOCR: func(target quickAccessTarget) {
			events = append(events, "ocr")
			lastTarget = target
		},
		onReveal: func(target quickAccessTarget) {
			events = append(events, "reveal")
			lastTarget = target
		},
		onClose: func() {
			events = append(events, "close")
		},
	}

	reset := func() {
		q.show(quickAccessReq{
			thumb:     bmp,
			thumbW:    120,
			thumbH:    80,
			imgW:      1200,
			imgH:      800,
			filePath:  "/tmp/shot.png",
			historyID: 7,
			seconds:   5,
		})
	}

	reset()
	tt := ui.NewTester(q.view, quickAccessCardW, quickAccessCardH)
	if !tt.HasText("1200×800") {
		t.Fatalf("dimension pill missing: %v", tt.Texts())
	}

	buttons := []struct {
		label string
		event string
	}{
		{"贴图", "pin"},
		{"再次标注", "annotate"},
		{"OCR", "ocr"},
		{"在访达中显示", "reveal"},
		{"关闭", "close"},
	}
	for _, tc := range buttons {
		reset()
		tt.Frame()
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click %q: %v (texts=%v)", tc.label, err, tt.Texts())
		}
		if q.visible || q.thumb != nil {
			t.Fatalf("after %q card should be hidden and thumb released: visible=%v thumb=%v", tc.label, q.visible, q.thumb)
		}
		if len(events) == 0 || events[len(events)-1] != tc.event {
			t.Fatalf("after %q events=%v, want last=%q", tc.label, events, tc.event)
		}
		if tc.event != "close" && (lastTarget.filePath != "/tmp/shot.png" || lastTarget.historyID != 7) {
			t.Fatalf("after %q target=%+v", tc.label, lastTarget)
		}
	}

	// Escape key also closes card.
	reset()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if q.visible || q.thumb != nil {
		t.Fatal("Escape key did not close Quick Access card")
	}
}

func TestQuickAccessResolveDragPNGPath(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "saved.png")
	if err := writeSavedPNG(pngPath, image.NewRGBA(image.Rect(0, 0, 16, 12))); err != nil {
		t.Fatal(err)
	}
	jpgPath := filepath.Join(dir, "saved.jpg")
	f, err := os.Create(jpgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	// 1. Direct PNG reuse.
	q := &quickAccessCard{filePath: pngPath}
	if got := q.resolveDragPNGPath(); got != pngPath {
		t.Fatalf("png reuse = %q, want %q", got, pngPath)
	}

	// 2. History PNG reuse when filePath is empty.
	q = &quickAccessCard{histPath: pngPath}
	if got := q.resolveDragPNGPath(); got != pngPath {
		t.Fatalf("hist reuse = %q, want %q", got, pngPath)
	}

	// 3. JPG file falls back to prepareDragPNG producing a .png file.
	q = &quickAccessCard{filePath: jpgPath}
	got := q.resolveDragPNGPath()
	if got == "" || !strings.HasSuffix(strings.ToLower(got), ".png") || !fileExists(got) {
		t.Fatalf("jpg drag fallback = %q, want existing .png", got)
	}
	t.Cleanup(func() { _ = os.Remove(got) })
}

func TestQuickAccessBoundsAndToastAvoidance(t *testing.T) {
	area := mygo.Rectangle{X: -1440, Y: 100, Width: 1440, Height: 900}
	qaRect := quickAccessBounds(area)
	wantX := area.X + area.Width - quickAccessCardW - quickAccessMargin
	wantY := area.Y + area.Height - quickAccessCardH - quickAccessMargin
	if qaRect.X != wantX || qaRect.Y != wantY || qaRect.Width != quickAccessCardW || qaRect.Height != quickAccessCardH {
		t.Fatalf("qaRect = %+v, want X=%d Y=%d W=%d H=%d", qaRect, wantX, wantY, quickAccessCardW, quickAccessCardH)
	}

	req := toastReq{Text: "已保存截图", Detail: "InfiShot_2026.png", ActionLabel: "在访达中显示", OnAction: func() {}}
	normal := req.bounds(area)
	if got := req.boundsAvoiding(area, mygo.Rectangle{}); got != normal {
		t.Fatalf("empty avoid changed toast bounds: %+v vs %+v", got, normal)
	}

	// Avoid on another display does not move the toast.
	otherDisplayQA := quickAccessBounds(mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1080})
	if got := req.boundsAvoiding(area, otherDisplayQA); got != normal {
		t.Fatalf("other display avoid changed toast bounds: %+v vs %+v", got, normal)
	}

	// Active Quick Access card on the same display lifts Toast above it with >= 12pt clearance.
	lifted := req.boundsAvoiding(area, qaRect)
	if lifted.Y+lifted.Height > qaRect.Y-12 {
		t.Fatalf("toast %+v overlaps or crowds qa %+v", lifted, qaRect)
	}
	if rectsOverlap(lifted, qaRect) {
		t.Fatalf("lifted toast %+v still overlaps qa %+v", lifted, qaRect)
	}
}

func TestQuickAccessPinVsAnnotateIntegration(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "capture.png")
	src := image.NewRGBA(image.Rect(0, 0, 120, 80))
	src.SetRGBA(10, 10, color.RGBA{R: 0x22, G: 0x99, B: 0xEE, A: 0xFF})
	if err := writeSavedPNG(pngPath, src); err != nil {
		t.Fatal(err)
	}

	var annotated []*pin
	a := &app{
		dispatch: func(fn func()) { fn() },
		newPinFn: func(img *image.RGBA, at mygo.Rectangle) *pin {
			return &pin{img: img, w: float64(at.Width), h: float64(at.Height), mode: pinView}
		},
		enterAnnotateFn: func(p *pin) {
			p.mode = pinAnnotate
			annotated = append(annotated, p)
		},
	}

	target := quickAccessTarget{
		filePath: pngPath,
		scale:    2,
		at:       mygo.Rectangle{X: 100, Y: 100, Width: 60, Height: 40},
	}

	// Regular Pin keeps pinView and must never enter annotation mode.
	a.quickAccessPin(target, false)
	if len(a.pins) != 1 || a.pins[0].mode != pinView || len(annotated) != 0 {
		t.Fatalf("quickAccessPin(false): pins=%d mode=%v annotated=%d", len(a.pins), a.pins[0].mode, len(annotated))
	}

	// Re-annotate creates a pin and immediately calls enterAnnotate() to enter pinAnnotate mode.
	a.quickAccessPin(target, true)
	if len(a.pins) != 2 {
		t.Fatalf("quickAccessPin(true): pins=%d, want 2", len(a.pins))
	}
	if a.pins[1].mode != pinAnnotate || len(annotated) != 1 || annotated[0] != a.pins[1] {
		t.Fatalf("quickAccessPin(true) did not enter annotate mode: mode=%v annotated=%v", a.pins[1].mode, annotated)
	}
}
