package main

import (
	"image"
	"image/color"
	"reflect"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Infinity4B/infishot/internal/capture"
)

func gesture(c *annotationCanvas, x, y, u, v float32) {
	c.HandlePointer(ui.InputEvent{Kind: ui.InputPointerDown, X: x, Y: y})
	c.HandlePointer(ui.InputEvent{Kind: ui.InputPointerMove, X: u, Y: v})
	c.HandlePointer(ui.InputEvent{Kind: ui.InputPointerUp, X: u, Y: v})
}

func roundTrip(t *testing.T, c *annotationCanvas, change func()) {
	t.Helper()
	before := snapshot(c.shapes)
	at := c.stack.at
	change()
	after := snapshot(c.shapes)
	if c.stack.at != at+1 || reflect.DeepEqual(before, after) {
		t.Fatalf("expected one change, revision %d → %d", at, c.stack.at)
	}
	c.undo()
	if !reflect.DeepEqual(snapshot(c.shapes), before) {
		t.Fatal("undo mismatch")
	}
	c.redo()
	if !reflect.DeepEqual(snapshot(c.shapes), after) {
		t.Fatal("redo mismatch")
	}
}

func TestCanvasEdits(t *testing.T) {
	c := newAnnotationCanvas(nil, 1, rect{W: 500, H: 300})
	edit := func(f func()) { t.Helper(); roundTrip(t, &c, f) }
	key := func(mods ui.Modifiers, code ui.KeyCode) {
		t.Helper()
		if !c.HandleKey(ui.InputEvent{Kind: ui.InputKeyDown, Mods: mods, Code: code}) {
			t.Fatalf("missed code %v", code)
		}
	}
	c.pick(toolRect)
	edit(func() { gesture(&c, 20, 20, 100, 80) })
	c.pick(toolNone)
	edit(func() { gesture(&c, 50, 50, 60, 60) })
	if c.selected().box() != (rect{30, 30, 80, 60}) {
		t.Fatal("move")
	}
	edit(func() { gesture(&c, 110, 90, 150, 120) })
	if c.selected().box() != (rect{30, 30, 120, 90}) {
		t.Fatal("resize")
	}
	edit(func() { c.style(3, 1, false) })
	edit(func() { key(0, ui.CodeBracketRight) })
	if c.selected().size != 8 || c.selected().color != palette[3] {
		t.Fatal("restyle")
	}
	key(ui.Cmd, ui.CodeKeyC)
	edit(func() { key(ui.Cmd, ui.CodeKeyV) })
	if len(c.shapes) != 2 || c.shapes[1].box().X != 42 || c.shapes[0].id == c.shapes[1].id {
		t.Fatal("paste")
	}
	// Undoing an insertion drops selection. Select the topmost copy again.
	gesture(&c, 80, 75, 80, 75)
	edit(func() { key(ui.Cmd, ui.CodeKeyD) })
	if c.shapes[2].box().X != 54 {
		t.Fatal("duplicate")
	}
	gesture(&c, 80, 75, 80, 75)
	edit(func() { key(0, ui.CodeBackspace) })
	gesture(&c, 80, 75, 80, 75)
	edit(func() { key(0, ui.CodeDelete) })
	c.pick(toolText)
	gesture(&c, 230, 60, 230, 60)
	c.editText = "Label"
	edit(c.commitText)
	c.pick(toolNone)
	edit(func() { gesture(&c, 235, 60, 250, 80) })
	edit(func() { c.style(3, 2, true) })
	if !c.selected().capsule || c.selected().pts[0].X != 245 {
		t.Fatal("text")
	}
	c.pick(toolLine)
	edit(func() { gesture(&c, 320, 30, 400, 100) })
	c.pick(toolNone)
	gesture(&c, 360, 65, 360, 65)
	edit(func() { gesture(&c, 400, 100, 410, 120) })
	if c.selected().pts[1] != (ui.Point{X: 410, Y: 120}) {
		t.Fatal("endpoint")
	}
	c.pick(toolEraser)
	edit(func() { gesture(&c, 10, 75, 310, 75) })
	if len(c.shapes) != 1 || c.shapes[0].tool != toolLine {
		t.Fatal("sweep")
	}
	edit(c.clearAll)
	c.undo()
	c.pick(toolStep)
	gesture(&c, 20, 40, 20, 40)
	if c.stack.canRedo() {
		t.Fatal("stale redo")
	}
}

func TestCanvasHitAndHandles(t *testing.T) {
	for _, kind := range []tool{toolRect, toolEllipse, toolBlur, toolMosaic, toolSpotlight, toolArrow, toolStep, toolLine, toolPen, toolMarker} {
		c := newAnnotationCanvas(nil, 1, rect{W: 400, H: 300})
		c.pick(kind)
		gesture(&c, 30, 20, 130, 100)
		c.pick(toolNone)
		s := c.shapes[0]
		mid := ui.Point{X: 80, Y: 60}
		if kind == toolEllipse {
			if c.hitTest(mid) != nil {
				t.Fatal("ellipse interior")
			}
			mid.Y = 20
		}
		if c.hitTest(mid) != s || c.hitTest(ui.Point{X: 300, Y: 80}) != nil {
			t.Fatalf("hit %v", kind)
		}
		n := 8
		switch kind {
		case toolArrow, toolStep, toolLine:
			n = 2
		case toolMarker, toolPen:
			n = 0
		}
		if len(s.handles()) != n {
			t.Fatalf("%v handle count", kind)
		}
		for _, v := range s.handles() {
			if hitHandle(s, v.pt) != v.h {
				t.Fatalf("%v handle %v", kind, v.h)
			}
		}
	}
}

func TestStepAndLine(t *testing.T) {
	c := newAnnotationCanvas(nil, 1, rect{W: 400, H: 300})
	c.pick(toolStep)
	gesture(&c, 30, 40, 30, 40)
	gesture(&c, 90, 40, 160, 40)
	if c.shapes[0].stepNum != 1 || c.shapes[1].stepNum != 2 {
		t.Fatal("sequence")
	}
	c.pick(toolNone)
	roundTrip(t, &c, func() { gesture(&c, 30, 40, 50, 70) })
	if c.selected().pts[0].X != 50 {
		t.Fatal("badge move")
	}
	gesture(&c, 110, 40, 110, 40)
	c.HandleKey(ui.InputEvent{Kind: ui.InputKeyDown, Code: ui.CodeDelete})
	c.pick(toolStep)
	gesture(&c, 80, 100, 80, 100)
	if c.shapes[1].stepNum != 2 {
		t.Fatal("resume")
	}
	c.clearAll()
	gesture(&c, 80, 100, 80, 100)
	if c.shapes[0].stepNum != 1 {
		t.Fatal("reset")
	}
	c.pick(toolLine)
	c.HandlePointer(ui.InputEvent{Kind: ui.InputPointerDown, X: 50, Y: 50})
	c.HandlePointer(ui.InputEvent{Kind: ui.InputPointerUp, X: 110, Y: 90, Mods: ui.Shift})
	if p := c.shapes[1].pts[1]; abs(p.X-p.Y) > .001 {
		t.Fatal("45 degree snap", p)
	}
}

func TestAnnotationPhysicalInput(t *testing.T) {
	o, tt := selected(t)
	undo, _ := tt.Find("撤销 (⌘Z)")
	redo, _ := tt.Find("重做 (⌘⇧Z)")
	for _, tk := range toolKeys {
		tt.KeyAt(0, tk.key)
		if o.tool != tk.tool {
			t.Fatalf("physical %v", tk.key)
		}
		code := ui.CodeKeyA + ui.KeyCode(tk.key-ui.KeyA)
		tt.CodeDown(0, code)
		tt.CodeUp(0, code)
		if o.tool != toolNone {
			t.Fatalf("code %v", code)
		}
	}
	tt.KeyAt(0, ui.KeyB)
	if _, ok := tt.Find("颜色 1"); ok {
		t.Fatal("blur palette")
	}
	if _, ok := tt.Find("一键隐私脱敏"); !ok {
		t.Fatal("missing redaction")
	}
	tt.CodeDown(0, ui.CodeBracketRight)
	tt.CodeUp(0, ui.CodeBracketRight)
	if o.strokeWidth != 2 {
		t.Fatal("code bracket")
	}
	tt.KeyAt(0, ui.KeyBracketLeft)
	if o.strokeWidth != 1 {
		t.Fatal("physical bracket")
	}
	tt.KeyAt(0, ui.KeyN)
	tt.ClickAt(160, 150)
	tt.KeyAt(0, ui.KeyN)
	tt.ClickAt(160, 150)
	tt.KeyAt(ui.Cmd, ui.KeyC)
	if o.done || o.clipboard == nil {
		t.Fatal("copy routed to screenshot")
	}
	tt.KeyAt(ui.Cmd, ui.KeyD)
	tt.KeyAt(ui.Cmd, ui.KeyZ)
	if len(o.shapes) != 1 {
		t.Fatal("shortcut undo")
	}
	tt.KeyAt(ui.Cmd|ui.Shift, ui.KeyZ)
	if len(o.shapes) != 2 {
		t.Fatal("shortcut redo")
	}
	if r, ok := tt.Find("撤销 (⌘Z)"); !ok || r != undo {
		t.Fatal("undo moved")
	}
	if r, ok := tt.Find("重做 (⌘⇧Z)"); !ok || r != redo {
		t.Fatal("redo moved")
	}
	tt.KeyAt(0, ui.KeyT)
	if err := tt.Click("胶囊背景"); err != nil {
		t.Fatal(err)
	}
	tt.ClickAt(135, 180)
	if o.editing == nil {
		t.Fatal("text input missing")
	}
	for _, code := range []ui.KeyCode{ui.CodeKeyR, ui.CodeKeyZ, ui.CodeBracketLeft, ui.CodeDelete} {
		if o.input(ui.InputEvent{Kind: ui.InputKeyDown, Code: code}) {
			t.Fatal("stole IME key")
		}
	}
	tt.Type("中文R[]")
	tt.Key(0, ui.KeyEnter)
	if len(o.shapes) != 3 || o.shapes[2].text != "中文R[]" || !o.shapes[2].capsule {
		t.Fatal("text commit")
	}
	tt.KeyAt(0, ui.KeyR)
	if o.tool != toolRect {
		t.Fatal("lost canvas focus")
	}
}

func TestNewAnnotationPixels(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 540, 320))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	sel := rect{10, 10, 240, 130}
	shot := capture.Crop(img, pixels(sel, 2, img.Rect.Size()))
	c := newAnnotationCanvas(img, 2, sel)
	render := func() *image.RGBA { return annotated(shot, sel, 2, c.shapes, &c.mosaic) }
	c.pick(toolStep)
	gesture(&c, 50, 50, 140, 50)
	out := render()
	for _, x := range []int{60, 160, 240} {
		if out.RGBAAt(x, 80).G > 100 {
			t.Fatal("badge or arrow", x)
		}
	}
	c.clearAll()
	c.pick(toolLine)
	gesture(&c, 50, 40, 150, 40)
	if render().RGBAAt(160, 60).G > 100 {
		t.Fatal("line")
	}
	c.clearAll()
	c.pick(toolSpotlight)
	gesture(&c, 40, 40, 200, 100)
	out = render()
	if out.RGBAAt(10, 10).R >= 240 {
		t.Fatal("outside not dimmed")
	}
	for y := 60; y < 180; y++ {
		for x := 60; x < 380; x++ {
			if out.RGBAAt(x, y) != shot.RGBAAt(x, y) {
				t.Fatalf("spotlight spill %d,%d", x, y)
			}
		}
	}
	for _, bg := range []int{4, 1} {
		c.clearAll()
		c.pick(toolNone)
		c.pick(toolText)
		c.style(bg, 1, true)
		gesture(&c, 50, 70, 50, 70)
		c.editText = "Hi"
		c.commitText()
		out = render()
		ink, fill := 0, 0
		for y := 100; y < 132; y++ {
			for x := 80; x < 115; x++ {
				v := out.RGBAAt(x, y)
				if v.R == palette[bg].R && v.G == palette[bg].G {
					fill++
				}
				if v.R == contrastInk(palette[bg]).R && v.G == contrastInk(palette[bg]).G {
					ink++
				}
			}
		}
		if fill == 0 || ink == 0 {
			t.Fatalf("capsule %d fill %d ink %d", bg, fill, ink)
		}
	}
}

func TestBlurTileExport(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 560, 240))
	for y := range 240 {
		for x := range 560 {
			v := uint8(0)
			if x >= 256 {
				v = 255
			}
			img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	sel := rect{10, 10, 250, 100}
	shot := capture.Crop(img, pixels(sel, 2, img.Rect.Size()))
	c := newAnnotationCanvas(img, 2, sel)
	c.pick(toolBlur)
	gesture(&c, 110, 30, 155, 75)
	out := c.Export(shot, sel)
	full := blurTile(img, img.Rect, 12)
	for y := range 200 {
		for x := range 500 {
			want := shot.RGBAAt(x, y)
			if x >= 200 && x < 290 && y >= 40 && y < 130 {
				want = full.RGBAAt(x+20, y+20)
			}
			if got := out.RGBAAt(x, y); got != want {
				t.Fatalf("blur %d,%d got %v want %v", x, y, got, want)
			}
		}
	}
	if v := out.RGBAAt(236, 65).R; v < 100 || v > 155 {
		t.Fatal("not smooth", v)
	}
	if len(c.blurs) != 2 {
		t.Fatal("not local")
	}
	old := c.blurs[blurKey{0, 0, 12}]
	assertMosaicPixels(t, c.Export(shot, sel), out)
	if old == nil || old != c.blurs[blurKey{0, 0, 12}] {
		t.Fatal("cache miss")
	}
}

func BenchmarkBlurLabel(b *testing.B) {
	img := mosaicFixture(1024, 768)
	b.ReportAllocs()
	for b.Loop() {
		blurTile(img, image.Rect(100, 100, 300, 200), 6)
	}
}

func TestStyleRestoreAndScroll(t *testing.T) {
	o, tt := selected(t)
	o.a.cfg = defaultConfig()
	o.a.cfgPath = writeFixture(t, "{}")
	tt.KeyAt(0, ui.KeyR)
	if err := tt.Click("颜色 4"); err != nil {
		t.Fatal(err)
	}
	o.input(ui.InputEvent{Kind: ui.InputScroll, X: 150, Y: 140, DY: -1})
	o.a.flushAnnotationStyle()
	cfg, _, err := loadConfig(o.a.cfgPath)
	if err != nil || cfg.LastAnnotateColor != 3 || cfg.LastAnnotateSize != 2 {
		t.Fatal(cfg, err)
	}
	for _, enabled := range []bool{true, false} {
		next, tester := testOverlay()
		next.a.cfg = cfg
		next.a.cfg.RememberAnnotateStyle = enabled
		next.annotationCanvas = annotationCanvas{}
		tester.Frame()
		if enabled && (next.color != 3 || next.strokeWidth != 2) || !enabled && (next.color != 0 || next.strokeWidth != 1) {
			t.Fatal("restore", enabled, next.color, next.strokeWidth)
		}
	}
}

func TestCanceledGestures(t *testing.T) {
	c := newAnnotationCanvas(nil, 1, rect{W: 400, H: 300})
	c.pick(toolRect)
	gesture(&c, 120, 100, 30, 20)
	want := snapshot(c.shapes)
	for _, kind := range []tool{toolNone, toolEraser, toolBlur} {
		c.pick(kind)
		c.HandlePointer(ui.InputEvent{Kind: ui.InputPointerDown, X: 50, Y: 50})
		c.HandlePointer(ui.InputEvent{Kind: ui.InputPointerMove, X: 90, Y: 90})
		c.HandlePointer(ui.InputEvent{Kind: ui.InputPointerUp, Canceled: true})
		if !reflect.DeepEqual(c.shapes, want) || c.stack.at != 1 || c.busy() {
			t.Fatal("cancel", kind)
		}
	}
}

func TestBlurPreviewParity(t *testing.T) {
	img := mosaicFixture(592, 360)
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	sel := rect{10, 15, 270, 140}
	c := newAnnotationCanvas(img, 2, sel)
	c.pick(toolBlur)
	gesture(&c, 65, 40, 240, 145)
	bmp := ui.NewBitmap(img)
	preview := ui.Render(func(ctx *ui.Context) {
		ui.Box(ctx).Absolute().Top(0).Left(0).Size(296, 180).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Image(bmp, r, ui.FillBox)
			c.Paint(p, 0, 0)
		})
	}, 296, 180, 2)
	area := pixels(sel, 2, img.Bounds().Size())
	assertMosaicPixels(t, c.Export(capture.Crop(img, area), sel), capture.Crop(preview, area))
}

func TestCanceledRedaction(t *testing.T) {
	o, tt := selected(t)
	tt.KeyAt(0, ui.KeyB)
	o.redacting = true
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if !o.done {
		t.Fatal("Esc should close during OCR")
	}
}

func TestEraserClickOnlyRemovesTop(t *testing.T) {
	c := newAnnotationCanvas(nil, 1, rect{W: 300, H: 200})
	c.pick(toolRect)
	gesture(&c, 20, 20, 150, 150)
	gesture(&c, 30, 30, 100, 100)
	c.pick(toolEraser)
	roundTrip(t, &c, func() { gesture(&c, 60, 60, 60, 60) })
	if len(c.shapes) != 1 || c.shapes[0].id != 1 {
		t.Fatal("single click removed lower layer")
	}
}

func TestOverlaySnapEraserAndDuplicate(t *testing.T) {
	o, tt := selected(t)
	if _, ok := tt.Find("橡皮擦 (D)"); !ok {
		t.Fatal("eraser tooltip")
	}
	tt.KeyAt(0, ui.KeyG)
	if !o.snapDisabled || o.tool != toolNone {
		t.Fatal("G should only change snapping")
	}
	tt.KeyAt(0, ui.KeyD)
	if o.tool != toolEraser || !o.snapDisabled {
		t.Fatal("physical D")
	}
	tt.CodeDown(0, ui.CodeKeyG)
	tt.CodeUp(0, ui.CodeKeyG)
	if o.snapDisabled || o.tool != toolEraser {
		t.Fatal("G changed active eraser")
	}
	tt.CodeDown(0, ui.CodeKeyD)
	tt.CodeUp(0, ui.CodeKeyD)
	if o.tool != toolNone || o.snapDisabled {
		t.Fatal("code D")
	}
	tt.KeyAt(0, ui.KeyR)
	tt.Press(130, 130)
	tt.Release(190, 170)
	tt.KeyAt(0, ui.KeyR)
	tt.ClickAt(150, 150)
	orig := o.sel
	if o.selected() == nil {
		t.Fatal("no selection")
	}
	tt.CodeDown(ui.Cmd, ui.CodeKeyD)
	tt.CodeUp(ui.Cmd, ui.CodeKeyD)
	if o.tool != toolNone || len(o.shapes) != 2 || o.selected() != o.shapes[1] || o.selected().box().X != 142 {
		t.Fatal("Cmd+D must duplicate, not erase")
	}
	roundTrip(t, &o.annotationCanvas, func() {
		tt.CodeDown(0, ui.CodeArrowRight)
		tt.CodeUp(0, ui.CodeArrowRight)
	})
	if o.sel != orig || o.selected().box().X != 143 || o.shapes[0].box().X != 130 {
		t.Fatal("arrow should move only the selected object")
	}
	tt.KeyAt(ui.Cmd, ui.KeyC)
	if o.done || o.clipboard == nil || o.clipboard.id != o.selectedID {
		t.Fatal("Cmd+C must copy just the object")
	}
	tt.KeyAt(0, ui.KeyDelete)
	tt.Key(0, ui.KeyLeft)
	if o.sel.X != orig.X-1 || len(o.shapes) != 1 {
		t.Fatal("arrow should move crop when no object selected")
	}
}

func TestOverlayTypingPassesThroughSharedKeys(t *testing.T) {
	o, tt := selected(t)
	tt.KeyAt(0, ui.KeyT)
	tt.ClickAt(130, 160)
	if o.editing == nil {
		t.Fatal("text input missing")
	}
	for _, code := range []ui.KeyCode{ui.CodeKeyD, ui.CodeKeyG, ui.CodeKeyC, ui.CodeKeyS, ui.CodeSpace, ui.CodeShiftLeft, ui.CodeTab, ui.CodeArrowRight, ui.CodeBackspace, ui.CodeEscape} {
		for _, mods := range []ui.Modifiers{0, ui.Cmd, ui.Cmd | ui.Shift} {
			for _, kind := range []ui.InputKind{ui.InputKeyDown, ui.InputKeyUp} {
				if o.input(ui.InputEvent{Kind: kind, Code: code, Mods: mods}) {
					t.Fatalf("ate input %v %v %v", code, mods, kind)
				}
			}
		}
	}
	tt.Type("中文 DGC")
	tt.Key(0, ui.KeyEnter)
	if o.snapDisabled || o.done || o.tool != toolText || len(o.shapes) != 1 || o.shapes[0].text != "中文 DGC" {
		t.Fatal("shared keys changed overlay state")
	}
}

func TestToolbarAndHintUseSameBounds(t *testing.T) {
	o, tt := selected(t)
	fullWidth := rowWidth(len(toolKeys)+3+3+2, 3, tbButton) + 22 + tbGap
	for _, kind := range []tool{toolNone, toolEraser, toolRect, toolText, toolMosaic, toolBlur} {
		o.tool = kind
		tt.Frame()
		wantH := float32(tbButton + 2*tbPad)
		if kind != toolNone && kind != toolEraser {
			wantH += tbRowGap + tbSwatch + 2*tbPad
		}
		wide, ok := o.toolbarRect(1280, 800)
		if !ok || wide.W != fullWidth || wide.H != wantH {
			t.Fatalf("tool %v wide bounds %+v", kind, wide)
		}
		r, ok := o.toolbarRect(400, 300)
		if !ok || r.W != 392 || r.H != wantH || r.right() > 396 {
			t.Fatalf("narrow bounds %+v", r)
		}
		labels := []string{"矩形 (R)", "橡皮擦 (D)", "撤销 (⌘Z)", "重做 (⌘⇧Z)", "清空全部", "快存 (⌘S)", "保存选项", "复制到剪贴板 (↩ 或 ⌘C)"}
		switch kind {
		case toolText:
			labels = append(labels, "胶囊背景")
		case toolRect:
			labels = append(labels, "颜色 6")
		case toolMosaic, toolBlur:
			labels = append(labels, "一键隐私脱敏")
		}
		for _, label := range labels {
			b, ok := tt.Find(label)
			if !ok || b.X < r.X || b.Y < r.Y || b.X+b.W > r.right() || b.Y+b.H > r.bottom() {
				t.Fatalf("%s %+v outside %+v", label, b, r)
			}
		}
	}
	o.tool = toolNone
	o.sel = rect{20, 85, 360, 100}
	o.shapes = []*shape{{id: 1, tool: toolText}}
	o.selectedID = 1
	r, ok := o.toolbarRect(400, 300)
	hint, visible := o.hintBarRect(250, 28, 400, 300)
	if !ok || !visible || r.H != tbButton+tbRowGap+tbSwatch+4*tbPad || !r.pad(6).intersect(rect{hint.X, hint.Y, hint.W, hint.H}).empty() {
		t.Fatalf("selected text toolbar %+v hint %+v", r, hint)
	}
	o.erasing = true
	if _, ok := o.toolbarRect(400, 300); ok {
		t.Fatal("hidden toolbar reserved during erasure")
	}
}

func TestAnnotatedPhysicalSaveCommands(t *testing.T) {
	for _, tc := range []struct {
		mods ui.Modifiers
		act  action
	}{{ui.Cmd, actQuickSave}, {ui.Cmd | ui.Shift, actSaveAs}} {
		o, tt := selected(t)
		tt.KeyAt(0, ui.KeyR)
		tt.Press(120, 120)
		tt.Release(180, 180)
		calls := 0
		o.a.useFn = func(act action, img *image.RGBA, at mygo.Rectangle, invert bool, scale float64) {
			calls++
			if act != tc.act || scale != 2 || img.Bounds().Size() != image.Pt(400, 240) || img.RGBAAt(40, 80).R < 220 {
				t.Fatalf("wrong export %v %v %v", act, scale, img.Bounds())
			}
		}
		tt.CodeDown(tc.mods, ui.CodeKeyS)
		tt.CodeUp(tc.mods, ui.CodeKeyS)
		if calls != 1 || !o.a.lastSel.valid || o.a.lastSel.sel != o.sel {
			t.Fatal("missing save or last selection")
		}
	}
}

func TestAnnotationInputCommands(t *testing.T) {
	o, tt := selected(t)

	// Draw rectangle, then undo/redo via macOS Edit menu InputCommand pipeline.
	tt.KeyAt(0, ui.KeyR)
	tt.Press(120, 120)
	tt.Move(180, 170)
	tt.Release(180, 170)
	if len(o.shapes) != 1 || o.shapes[0].box() != (rect{120, 120, 60, 50}) {
		t.Fatalf("drawn shape = %+v", o.shapes)
	}

	tt.Command("undo")
	if len(o.shapes) != 0 {
		t.Fatalf("InputCommand undo left %d shapes", len(o.shapes))
	}
	tt.Command("redo")
	if len(o.shapes) != 1 || o.shapes[0].box() != (rect{120, 120, 60, 50}) {
		t.Fatalf("InputCommand redo = %+v", o.shapes)
	}

	// Switch to selection mode: select shape, move it, resize via SE handle, change color & width.
	tt.KeyAt(0, ui.KeyR)
	tt.Press(150, 145)
	tt.Move(165, 155)
	tt.Release(165, 155)
	if o.selected() == nil || o.selected().box() != (rect{135, 130, 60, 50}) {
		t.Fatalf("moved shape = %+v", o.selected())
	}
	tt.Command("undo")
	if o.selected() == nil || o.selected().box() != (rect{120, 120, 60, 50}) {
		t.Fatalf("undo move = %+v", o.selected())
	}
	tt.Command("redo")
	if o.selected() == nil || o.selected().box() != (rect{135, 130, 60, 50}) {
		t.Fatalf("redo move = %+v", o.selected())
	}

	// Drag SE handle from (195, 180) to (225, 200).
	tt.Press(195, 180)
	tt.Move(225, 200)
	tt.Release(225, 200)
	if o.selected().box() != (rect{135, 130, 90, 70}) {
		t.Fatalf("resized shape = %+v", o.selected().box())
	}
	tt.Command("undo")
	if o.selected().box() != (rect{135, 130, 60, 50}) {
		t.Fatalf("undo resize = %+v", o.selected().box())
	}
	tt.Command("redo")
	if o.selected().box() != (rect{135, 130, 90, 70}) {
		t.Fatalf("redo resize = %+v", o.selected().box())
	}

	// Change color and stroke width via toolbar buttons, then undo/redo via InputCommand.
	origColor, origSize := o.selected().color, o.selected().size
	if err := tt.Click("颜色 4"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("粗"); err != nil {
		t.Fatal(err)
	}
	if o.selected().color != palette[3] || o.selected().size != sizes[toolRect][2] {
		t.Fatalf("restyled = %+v", o.selected())
	}
	tt.Command("undo")
	if o.selected().size != origSize || o.selected().color != palette[3] {
		t.Fatalf("undo width = %+v", o.selected())
	}
	tt.Command("undo")
	if o.selected().color != origColor {
		t.Fatalf("undo color = %+v", o.selected())
	}
	tt.Command("redo")
	tt.Command("redo")
	if o.selected().color != palette[3] || o.selected().size != sizes[toolRect][2] {
		t.Fatalf("redo style = %+v", o.selected())
	}

	// Copy and paste / pasteAndMatchStyle selected vector without closing overlay.
	tt.Command("copy")
	if o.done || o.clipboard == nil || o.clipboard.id != o.selectedID {
		t.Fatalf("vector copy: done=%v clip=%+v", o.done, o.clipboard)
	}
	tt.Command("paste")
	if o.done || len(o.shapes) != 2 || o.shapes[1].id == o.shapes[0].id {
		t.Fatalf("vector paste: done=%v shapes=%+v", o.done, o.shapes)
	}
	tt.Command("pasteAndMatchStyle")
	if o.done || len(o.shapes) != 3 || o.shapes[2].id == o.shapes[1].id {
		t.Fatalf("vector pasteAndMatchStyle: done=%v shapes=%+v", o.done, o.shapes)
	}
}
