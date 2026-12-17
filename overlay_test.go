package main

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Infinity4B/infishot/internal/capture"
)

// testOverlay is an overlay without a window, over a display of 400 × 300
// DIPs at scale 2, with one window at (50, 40) of 200 × 100.
func testOverlay() (*overlay, *ui.Tester) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	o := &overlay{
		a:       &app{},
		display: mygo.Display{Bounds: mygo.Rectangle{Width: 400, Height: 300}, ScaleFactor: 2},
		img:     img,
		bmp:     ui.NewBitmap(img),
		scale:   2,
		windows: []rect{{50, 40, 200, 100}},
		ptr:     ui.Point{X: -1, Y: -1},
		size:    1,
	}
	o.mosaic = mosaics{img: img, scale: 2}
	return o, ui.NewTester(o.view, 400, 300)
}

func TestOverlayDragSelects(t *testing.T) {
	o, tt := testOverlay()
	if _, ok := tt.Find("复制到剪贴板 (↩ 或 ⌘C)"); ok {
		t.Fatal("toolbar shown before a selection")
	}
	tt.Press(20, 20)
	tt.Move(60, 50)
	tt.Move(100, 80)
	tt.Release(100, 80)
	if !o.has || o.sel != (rect{20, 20, 80, 60}) {
		t.Fatalf("selection = %+v (made %v)", o.sel, o.has)
	}
	if _, ok := tt.Find("复制到剪贴板 (↩ 或 ⌘C)"); !ok {
		t.Fatalf("no toolbar: %q", tt.Texts())
	}
	if got := pixels(o.sel, o.scale, o.img.Bounds().Size()); got != image.Rect(40, 40, 200, 160) {
		t.Fatalf("pixels = %v", got)
	}
}

func TestOverlayClickTakesWindow(t *testing.T) {
	o, tt := testOverlay()
	tt.ClickAt(100, 60)
	if !o.has || o.sel != (rect{50, 40, 200, 100}) {
		t.Fatalf("click in a window selected %+v", o.sel)
	}
	// Outside every window, a click takes the whole display.
	tt.PressButton(1, 5, 5) // right-click lets go of the selection
	tt.ReleaseButton(1, 5, 5)
	if o.has {
		t.Fatal("right-click kept the selection")
	}
	tt.ClickAt(350, 250)
	if o.sel != (rect{0, 0, 400, 300}) {
		t.Fatalf("click outside windows selected %+v", o.sel)
	}
}

func TestOverlayEditSelection(t *testing.T) {
	o, tt := testOverlay()
	o.sel, o.has = rect{100, 100, 100, 50}, true
	tt.Frame()

	// Drag the bottom-right corner.
	tt.Press(200, 150)
	tt.Move(220, 170)
	tt.Release(240, 180)
	if o.sel != (rect{100, 100, 140, 80}) {
		t.Fatalf("resized to %+v", o.sel)
	}
	// Drag the inside.
	tt.Press(150, 120)
	tt.Move(140, 120)
	tt.Release(130, 110)
	if o.sel != (rect{80, 90, 140, 80}) {
		t.Fatalf("moved to %+v", o.sel)
	}
	// Arrows nudge it; Shift+arrows grow it.
	tt.Key(0, ui.KeyRight)
	tt.Key(ui.Shift, ui.KeyDown)
	if o.sel != (rect{81, 90, 140, 81}) {
		t.Fatalf("nudged to %+v", o.sel)
	}
}

// selected is testOverlay with the area (100, 100, 200, 120) selected.
func selected(t *testing.T) (*overlay, *ui.Tester) {
	o, tt := testOverlay()
	o.sel, o.has = rect{100, 100, 200, 120}, true
	tt.Frame()
	return o, tt
}

func TestOverlayDrawShapes(t *testing.T) {
	o, tt := selected(t)
	tt.Key(0, ui.KeyR)
	if o.tool != toolRect {
		t.Fatalf("R chose %v", o.tool)
	}
	tt.Press(120, 120)
	tt.Move(150, 140)
	tt.Release(180, 160)
	if len(o.shapes) != 1 || o.shapes[0].box() != (rect{120, 120, 60, 40}) {
		t.Fatalf("shapes %+v", o.shapes)
	}
	if o.sel != (rect{100, 100, 200, 120}) {
		t.Fatalf("drawing moved the selection to %+v", o.sel)
	}
	// Strokes stay in the selection.
	tt.Key(0, ui.KeyP)
	tt.Press(150, 150)
	tt.Move(170, 150)
	tt.Move(400, 290)
	tt.Release(400, 290)
	pen := o.shapes[1]
	if pen.tool != toolPen || len(pen.pts) != 3 || pen.pts[2] != (ui.Point{X: 300, Y: 220}) {
		t.Fatalf("pen %+v", pen)
	}
	// A click with the rectangle makes nothing.
	tt.Key(0, ui.KeyR)
	tt.ClickAt(200, 200)
	if len(o.shapes) != 2 {
		t.Fatalf("a click drew %+v", o.shapes[2:])
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if len(o.shapes) != 1 {
		t.Fatalf("undo left %d shapes", len(o.shapes))
	}
	// Right-click lets go of the tool, then keeps the marked selection.
	tt.RightClickAt(50, 50)
	if o.tool != toolNone || !o.has {
		t.Fatalf("right-click: tool %v, selection %v", o.tool, o.has)
	}
	tt.RightClickAt(50, 50)
	if !o.has {
		t.Fatal("right-click dropped a marked selection")
	}
	// So does a press outside it.
	tt.Press(20, 20)
	tt.Release(60, 60)
	if o.sel != (rect{100, 100, 200, 120}) {
		t.Fatalf("selection became %+v", o.sel)
	}
}

func TestOverlayToolbarPicksTool(t *testing.T) {
	o, tt := selected(t)
	if err := tt.Click("箭头 (A)"); err != nil {
		t.Fatal(err)
	}
	if o.tool != toolArrow {
		t.Fatalf("tool %v", o.tool)
	}
	if err := tt.Click("颜色 4"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("粗"); err != nil {
		t.Fatal(err)
	}
	tt.Press(120, 200)
	tt.Release(250, 130)
	s := o.shapes[0]
	if s.color != palette[3] || s.size != sizes[toolArrow][2] {
		t.Fatalf("arrow %+v", s)
	}
}

func TestOverlayText(t *testing.T) {
	o, tt := selected(t)
	tt.Key(0, ui.KeyT)
	tt.ClickAt(150, 150)
	if o.editing == nil {
		t.Fatal("no text started")
	}
	tt.Type("你好 InfiShot")
	tt.Key(0, ui.KeyEnter)
	if len(o.shapes) != 1 || o.shapes[0].text != "你好 InfiShot" || o.editing != nil {
		t.Fatalf("shapes %+v, editing %v", o.shapes, o.editing)
	}
	if o.done {
		t.Fatal("Enter in the text finished the capture")
	}
	// Esc ends a text too, and an empty one is dropped.
	tt.ClickAt(150, 190)
	tt.Key(0, ui.KeyEscape)
	if o.done || o.editing != nil || len(o.shapes) != 1 {
		t.Fatalf("Esc: done %v, editing %v, %d shapes", o.done, o.editing, len(o.shapes))
	}
}

func TestAnnotated(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7 / 3)
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	sel := rect{100, 50, 100, 80}
	shot := capture.Crop(img, pixels(sel, 2, img.Bounds().Size()))
	red := &shape{tool: toolRect, color: palette[0], size: 4, pts: []ui.Point{{X: 120, Y: 70}, {X: 170, Y: 110}}}
	m := &mosaics{img: img, scale: 2}
	out := annotated(shot, sel, 2, []*shape{red}, m)
	if out.Bounds() != shot.Bounds() {
		t.Fatalf("bounds %v, want %v", out.Bounds(), shot.Bounds())
	}
	// On the rectangle's left edge, at (20, 40) in the selection.
	if c := out.RGBAAt(40, 80); c.R < 240 || c.G > 80 || c.B > 80 {
		t.Fatalf("edge pixel %v is not red", c)
	}
	// Away from it, the screenshot as it was.
	for _, p := range []image.Point{{4, 4}, {100, 80}, {190, 150}} {
		if out.RGBAAt(p.X, p.Y) != shot.RGBAAt(p.X, p.Y) {
			t.Fatalf("%v changed: %v → %v", p, shot.RGBAAt(p.X, p.Y), out.RGBAAt(p.X, p.Y))
		}
	}
	if annotated(shot, sel, 2, nil, m) != shot {
		t.Fatal("no shapes made a new image")
	}
}

func TestMosaicCells(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 30, 10))
	for x := range 30 {
		for y := range 10 {
			img.Pix[y*img.Stride+x*4] = uint8(x * 8)
			img.Pix[y*img.Stride+x*4+3] = 255
		}
	}
	m := &mosaics{img: img, scale: 2}
	_, _, r := m.region(5, rect{W: 15, H: 5}, 0, 0) // cells of 10 pixels
	if r != (ui.Rect{W: 15, H: 5}) {
		t.Fatalf("covers %v", r)
	}
	_, _, r = m.region(4, rect{W: 15, H: 5}, 0, 0) // 8 pixels: 4 × 2 cells, past the image
	if r != (ui.Rect{W: 16, H: 8}) {
		t.Fatalf("covers %v", r)
	}
}

func TestAnnotatedMosaic(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 13)
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	sel := rect{100, 50, 100, 80}
	shot := capture.Crop(img, pixels(sel, 2, img.Bounds().Size()))
	// Cells of 10 DIPs: 20 pixels, from the screenshot's corner.
	m := &mosaics{img: img, scale: 2}
	s := &shape{tool: toolMosaic, size: 10, pts: []ui.Point{{X: 110, Y: 60}, {X: 150, Y: 100}}}
	out := annotated(shot, sel, 2, []*shape{s}, m)
	// The cell at (120, 60)–(130, 70) DIPs is (40, 20)–(60, 40) in the
	// selection's pixels: one color, away from its edges.
	c := out.RGBAAt(44, 24)
	for _, p := range []image.Point{{55, 24}, {44, 35}, {55, 35}} {
		if out.RGBAAt(p.X, p.Y) != c {
			t.Fatalf("cell not flat: %v at (44, 24), %v at %v", c, out.RGBAAt(p.X, p.Y), p)
		}
	}
	if c == shot.RGBAAt(44, 24) && c == shot.RGBAAt(55, 35) {
		t.Fatal("mosaic left the pixels as they were")
	}
	// Outside the box, untouched.
	if out.RGBAAt(150, 150) != shot.RGBAAt(150, 150) {
		t.Fatal("mosaic spilled out of its box")
	}
}

func TestOverlaySpacePanningDuringCreate(t *testing.T) {
	o, tt := testOverlay()
	tt.Press(20, 20)
	tt.Move(100, 80)
	if o.sel != (rect{20, 20, 80, 60}) {
		t.Fatalf("initial create sel = %+v", o.sel)
	}
	// Hold Space and pan selection by (+40, +30).
	tt.CodeDown(0, ui.CodeSpace)
	if !o.spacePanning {
		t.Fatal("Space did not enter panning mode")
	}
	tt.Move(140, 110)
	if o.sel != (rect{60, 50, 80, 60}) {
		t.Fatalf("panned sel = %+v, want {60 50 80 60}", o.sel)
	}
	if o.press != (ui.Point{X: 60, Y: 50}) {
		t.Fatalf("panned press = %+v, want {60 50}", o.press)
	}
	// Pan past right/bottom screen edge: clamps inside display bounds (400x300).
	tt.Move(500, 400)
	if o.sel != (rect{320, 240, 80, 60}) {
		t.Fatalf("clamped panned sel = %+v, want {320 240 80 60}", o.sel)
	}
	// Release Space and drag corner back inward.
	tt.CodeUp(0, ui.CodeSpace)
	if o.spacePanning {
		t.Fatal("Space release left spacePanning active")
	}
	tt.Move(360, 280)
	tt.Release(360, 280)
	if !o.has || o.sel != (rect{320, 240, 40, 40}) {
		t.Fatalf("after releasing Space and resizing, sel = %+v (has=%v)", o.sel, o.has)
	}
}

func TestOverlayToggleSnapWithG(t *testing.T) {
	o, tt := testOverlay()
	o.a.cfg.Snap = true
	o.setElements([]rect{{70, 50, 80, 40}})
	tt.Move(100, 60)

	// With snap enabled, hovering highlights the element inside the window.
	if ch := o.chain(); len(ch) < 3 {
		t.Fatalf("expected element + window + screen in chain, got %v", ch)
	}
	if _, ok := o.current(); !ok {
		t.Fatal("expected highlight before pressing G")
	}

	// Press G: disables snap and element highlight for this session without mutating config.
	tt.CodeDown(0, ui.CodeKeyG)
	tt.CodeUp(0, ui.CodeKeyG)
	if !o.snapDisabled {
		t.Fatal("G did not disable session snap")
	}
	if !o.a.cfg.Snap {
		t.Fatal("G mutated persisted cfg.Snap")
	}
	if ch := o.chain(); len(ch) != 1 || ch[0] != o.bounds() {
		t.Fatalf("chain while snapDisabled = %v, want only screen bounds", ch)
	}
	if _, ok := o.current(); ok {
		t.Fatal("highlight still shown while snapDisabled")
	}
	// Dragging near a window edge (X=50) should not snap while snapDisabled.
	tt.Press(10, 10)
	tt.Move(48, 80)
	tt.Release(48, 80)
	if o.sel.right() != 48 {
		t.Fatalf("selection snapped to %v while snapDisabled", o.sel.right())
	}

	// Clear selection and press G again to restore snap & element highlight.
	tt.RightClickAt(5, 5)
	tt.Move(100, 60)
	tt.CodeDown(0, ui.CodeKeyG)
	tt.CodeUp(0, ui.CodeKeyG)
	if o.snapDisabled {
		t.Fatal("second G did not re-enable session snap")
	}
	if ch := o.chain(); len(ch) < 3 {
		t.Fatalf("chain after re-enabling snap = %v", ch)
	}
}

func TestOverlayMagnifierCopyAndFormatSwitch(t *testing.T) {
	o, tt := testOverlay()
	var copied []string
	var notices []string
	o.a.clipboardText = func(s string) { copied = append(copied, s) }
	o.a.notifyFn = func(title, body string) { notices = append(notices, title+": "+body) }

	// Paint pixel (200, 160) -> pointer (100, 80) at scale 2 with DodgerBlue (#1E90FF).
	o.img.SetRGBA(200, 160, color.RGBA{0x1E, 0x90, 0xFF, 255})
	tt.Move(100, 80)
	if !o.magnifying() {
		t.Fatal("expected magnifier while aiming")
	}

	// Copy in default HEX format; overlay remains open and emits Swatch Toast.
	var toasts []toastReq
	o.a.toastFn = func(req toastReq) { toasts = append(toasts, req) }
	tt.CodeDown(0, ui.CodeKeyC)
	tt.CodeUp(0, ui.CodeKeyC)
	if o.done {
		t.Fatal("pressing C closed the capture overlay")
	}
	if len(copied) != 1 || copied[0] != "#1E90FF" {
		t.Fatalf("HEX copy = %v", copied)
	}
	wantSwatch := ui.RGB(0x1E, 0x90, 0xFF)
	if len(toasts) != 1 || toasts[0].Text != "#1E90FF" || toasts[0].Detail != "已复制颜色" || toasts[0].Swatch == nil || *toasts[0].Swatch != wantSwatch {
		t.Fatalf("HEX swatch toast = %+v", toasts)
	}
	// Clear toastFn to also verify backward-compatible notifyFn fallback.
	o.a.toastFn = nil

	// Tab switches HEX -> RGB.
	tt.CodeDown(0, ui.CodeTab)
	tt.CodeUp(0, ui.CodeTab)
	if o.colorFmt != colorFormatRGB {
		t.Fatalf("Tab format = %v, want RGB", o.colorFmt)
	}
	tt.CodeDown(0, ui.CodeKeyC)
	tt.CodeUp(0, ui.CodeKeyC)
	if copied[len(copied)-1] != "rgb(30, 144, 255)" {
		t.Fatalf("RGB copy = %v", copied)
	}
	if len(notices) != 1 || notices[0] != "rgb(30, 144, 255): 已复制颜色" {
		t.Fatalf("notifyFn fallback = %v", notices)
	}

	// Short Shift tap (< 350ms) switches RGB -> HSL.
	tt.CodeDown(ui.Shift, ui.CodeShiftLeft)
	tt.Advance(120 * time.Millisecond)
	tt.CodeUp(0, ui.CodeShiftLeft)
	if o.colorFmt != colorFormatHSL {
		t.Fatalf("short Shift format = %v, want HSL", o.colorFmt)
	}
	tt.CodeDown(0, ui.CodeKeyC)
	tt.CodeUp(0, ui.CodeKeyC)
	if copied[len(copied)-1] != "hsl(210, 100%, 56%)" {
		t.Fatalf("HSL copy = %v", copied)
	}

	// Right Shift short tap cycles HSL -> HEX.
	tt.CodeDown(ui.Shift, ui.CodeShiftRight)
	tt.Advance(80 * time.Millisecond)
	tt.CodeUp(0, ui.CodeShiftRight)
	if o.colorFmt != colorFormatHEX {
		t.Fatalf("short right Shift format = %v, want HEX", o.colorFmt)
	}

	// Long Shift hold (>= 350ms) must NOT switch format.
	tt.CodeDown(ui.Shift, ui.CodeShiftLeft)
	tt.Advance(400 * time.Millisecond)
	tt.CodeUp(0, ui.CodeShiftLeft)
	if o.colorFmt != colorFormatHEX {
		t.Fatalf("long Shift hold switched format to %v", o.colorFmt)
	}

	// Shift combined with drag selection must NOT switch format on release.
	tt.CodeDown(ui.Shift, ui.CodeShiftLeft)
	tt.Advance(50 * time.Millisecond)
	tt.Press(40, 40)
	tt.Move(120, 100)
	tt.Release(120, 100)
	tt.Advance(50 * time.Millisecond)
	tt.CodeUp(0, ui.CodeShiftLeft)
	if o.colorFmt != colorFormatHEX {
		t.Fatalf("Shift+drag switched format to %v", o.colorFmt)
	}

	// With a completed selection (magnifier hidden), C must not copy color.
	prevCopied := len(copied)
	tt.CodeDown(0, ui.CodeKeyC)
	tt.CodeUp(0, ui.CodeKeyC)
	if len(copied) != prevCopied {
		t.Fatalf("C copied color while magnifier was hidden: %v", copied)
	}

	// Clear selection and verify Shift + another key does NOT switch format.
	tt.RightClickAt(5, 5)
	tt.Move(100, 80)
	tt.CodeDown(ui.Shift, ui.CodeShiftLeft)
	tt.Advance(30 * time.Millisecond)
	tt.CodeDown(ui.Shift, ui.CodeKeyG)
	tt.CodeUp(ui.Shift, ui.CodeKeyG)
	tt.Advance(30 * time.Millisecond)
	tt.CodeUp(0, ui.CodeShiftLeft)
	if o.colorFmt != colorFormatHEX {
		t.Fatalf("Shift+G switched format to %v", o.colorFmt)
	}
}

func TestOverlayFourEdgeNudgeShortcuts(t *testing.T) {
	o, tt := selected(t) // {100, 100, 200, 120}
	tt.Key(ui.Shift, ui.KeyLeft)
	tt.Key(ui.Shift, ui.KeyUp)
	if o.sel != (rect{99, 99, 201, 121}) {
		t.Fatalf("Shift+Left/Up expand = %+v", o.sel)
	}
	tt.Key(ui.Alt, ui.KeyLeft)
	tt.Key(ui.Alt, ui.KeyRight)
	tt.Key(ui.Alt, ui.KeyUp)
	tt.Key(ui.Alt, ui.KeyDown)
	if o.sel != (rect{100, 100, 199, 119}) {
		t.Fatalf("Alt+Arrows shrink = %+v", o.sel)
	}
}

func TestOverlayMagnifierRelativeInfoAndHintBar(t *testing.T) {
	o, tt := testOverlay()
	tt.Move(50, 40)
	_, _, absText, relText, _, _, ok := o.magnifierInfo()
	if !ok || absText != "(100, 80)" || relText != "" {
		t.Fatalf("aiming magnifierInfo = (%q, %q, %v)", absText, relText, ok)
	}
	if !strings.Contains(o.hintBarText(), "C 取色") {
		t.Fatalf("aiming hint = %q", o.hintBarText())
	}

	// While dragging a selection, magnifier also shows relative size/offset and hint switches.
	tt.Press(20, 20)
	tt.Move(70, 50)
	_, _, absText, relText, _, _, ok = o.magnifierInfo()
	if !ok || absText != "(140, 100)" || relText != "100×60  Δ100,60" {
		t.Fatalf("dragging magnifierInfo = (%q, %q, %v)", absText, relText, ok)
	}
	if !strings.Contains(o.hintBarText(), "Space 平移") {
		t.Fatalf("selection hint = %q", o.hintBarText())
	}
	tt.Release(70, 50)

	// Hint bar moves away when selection covers the bottom of the screen.
	o.sel = rect{40, 240, 320, 55}
	box, visible := o.hintBarRect(220, 28, 400, 300)
	if !visible || box.Y > 40 {
		t.Fatalf("expected hint bar at top to avoid bottom selection, got %+v (visible=%v)", box, visible)
	}
}

func TestOverlayInputCommandCopyFallback(t *testing.T) {
	// Freshly made selection with no tool chosen: InputCommand "copy" falls back to actCopy.
	o, tt := selected(t)
	var gotAction action
	calls := 0
	o.a.useFn = func(act action, _ *image.RGBA, _ mygo.Rectangle, _ bool, _ float64) {
		gotAction = act
		calls++
	}
	tt.Command("copy")
	if calls != 1 || gotAction != actCopy || !o.done {
		t.Fatalf("copy fallback without tool: calls=%d act=%v done=%v", calls, gotAction, o.done)
	}

	// With a shape drawn but not selected (drawing tool active): InputCommand "copy" also copies screenshot.
	o2, tt2 := selected(t)
	calls = 0
	o2.a.useFn = func(act action, _ *image.RGBA, _ mygo.Rectangle, _ bool, _ float64) {
		gotAction = act
		calls++
	}
	tt2.KeyAt(0, ui.KeyR)
	tt2.Press(120, 120)
	tt2.Release(180, 170)
	if o2.selected() != nil || len(o2.shapes) != 1 {
		t.Fatalf("expected unselected drawn shape, selected=%v len=%d", o2.selected(), len(o2.shapes))
	}
	tt2.Command("copy")
	if calls != 1 || gotAction != actCopy || !o2.done {
		t.Fatalf("copy fallback with unselected shape: calls=%d act=%v done=%v", calls, gotAction, o2.done)
	}
}

func TestOverlayInputCommandAfterToolbarControls(t *testing.T) {
	o, tt := selected(t)
	// Click tool button, color swatch, draw shape, interact with blur slider & button, then undo via InputCommand.
	if err := tt.Click("矩形 (R)"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("颜色 3"); err != nil {
		t.Fatal(err)
	}
	tt.Press(120, 120)
	tt.Release(180, 160)
	if len(o.shapes) != 1 {
		t.Fatalf("expected 1 rect, got %d", len(o.shapes))
	}

	// Switch to blur tool and interact with the StepSlider ("强度").
	if err := tt.Click("高斯模糊 (B)"); err != nil {
		t.Fatal(err)
	}
	sliderRect, ok := tt.Find("强度")
	if !ok {
		t.Fatal("missing blur strength slider")
	}
	tt.ClickAt(sliderRect.X+sliderRect.W-4, sliderRect.Y+sliderRect.H/2)
	tt.Press(130, 130)
	tt.Release(200, 180)
	if len(o.shapes) != 2 {
		t.Fatalf("expected 2 shapes, got %d", len(o.shapes))
	}
	// Click toolbar button/slider again, then trigger InputCommand undo.
	tt.ClickAt(sliderRect.X+4, sliderRect.Y+sliderRect.H/2)
	tt.Command("undo")
	if len(o.shapes) != 1 {
		t.Fatalf("undo after slider interaction left %d shapes", len(o.shapes))
	}
	if err := tt.Click("矩形 (R)"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("颜色 2"); err != nil {
		t.Fatal(err)
	}
	tt.Command("undo")
	if len(o.shapes) != 0 {
		t.Fatalf("undo after color swatch left %d shapes", len(o.shapes))
	}
}

func TestOverlayInputCommandTextEditingAndGuards(t *testing.T) {
	o, tt := selected(t)
	// Draw a rectangle first so we can verify text-mode undo does not delete it.
	tt.KeyAt(0, ui.KeyR)
	tt.Press(120, 120)
	tt.Release(180, 160)
	if len(o.shapes) != 1 {
		t.Fatalf("expected 1 rect, got %d", len(o.shapes))
	}

	// Enter text input mode.
	tt.KeyAt(0, ui.KeyT)
	tt.ClickAt(130, 180)
	if o.editing == nil {
		t.Fatal("text input not started")
	}
	tt.Type("Hello")
	tt.Advance(2 * time.Second)
	tt.Type(" World")
	if o.editText != "Hello World" {
		t.Fatalf("editText = %q", o.editText)
	}
	// InputCommand "undo" while editing must only undo TextInputBase content, not the rectangle.
	tt.Command("undo")
	if o.editing == nil || len(o.shapes) != 1 {
		t.Fatalf("text undo touched canvas: editing=%v shapes=%d", o.editing, len(o.shapes))
	}
	if o.editText != "Hello" {
		t.Fatalf("text undo editText = %q, want %q", o.editText, "Hello")
	}
	// Direct call guard check: overlay.input must not swallow InputCommand while editing.
	if o.input(ui.InputEvent{Kind: ui.InputCommand, Text: "undo"}) {
		t.Fatal("overlay.input ate InputCommand while editing text")
	}

	// Commit text, then InputCommand "undo" removes the committed text shape.
	tt.Key(0, ui.KeyEnter)
	if o.editing != nil || len(o.shapes) != 2 || o.shapes[1].text != "Hello" {
		t.Fatalf("committed text: editing=%v shapes=%+v", o.editing, o.shapes)
	}
	tt.Command("undo")
	if len(o.shapes) != 1 {
		t.Fatalf("undo committed text left %d shapes", len(o.shapes))
	}

	// Guard: redacting == true blocks InputCommand "undo".
	o.redacting = true
	tt.Command("undo")
	if len(o.shapes) != 1 {
		t.Fatalf("undo ran while redacting: shapes=%d", len(o.shapes))
	}
	o.redacting = false

	// Guard: busy() == true (actively drawing) blocks InputCommand "undo".
	tt.KeyAt(0, ui.KeyR)
	tt.Press(130, 130)
	tt.Move(170, 170)
	if !o.busy() {
		t.Fatal("expected overlay canvas busy during drag")
	}
	tt.Command("undo")
	if len(o.shapes) != 1 || !o.busy() {
		t.Fatalf("undo disturbed active draw: shapes=%d busy=%v", len(o.shapes), o.busy())
	}
	tt.CancelPress()
}
