package main

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Infinity4B/infishot/internal/capture"
	"github.com/Infinity4B/infishot/internal/ocr"
)

// action is what to do with a selection.
type action int

const (
	actCopy action = iota
	actQuickSave
	actSaveAs
	actPin
	actOCR
	actSave = actSaveAs // pin.go keeps its existing Save As command
)

var (
	accent   = ui.RGB(0x1E, 0x90, 0xFF)
	dimColor = ui.RGBA(0, 0, 0, 0.45)
)

// overlay is the capture in progress: a window over a display showing the
// picture of it taken a moment before, where the user selects an area.
type overlay struct {
	a       *app
	session *captureSession
	win     *mygo.Window
	display mygo.Display
	img     *image.RGBA
	bmp     *ui.Bitmap
	scale   float32 // pixels of img per DIP
	ocrOnly bool    // recognize the selection as soon as it is made
	windows []rect  // the windows under the overlay, front to back
	snap    snaps   // where the edges of the selection snap; none if off

	// The elements found in the picture, in a while (detectElements);
	// the pointer highlights the smallest under it, and the wheel the
	// larger ones around it, level steps up.
	elements []rect
	level    int
	levelOf  rect    // the smallest under the pointer when level was set
	wheel    float32 // the scrolling not yet a step

	sel   rect // the selection, in the window's DIPs
	has   bool // whether sel is a made selection
	grab  handle
	press ui.Point // where the grab started
	orig  rect     // sel when the grab started
	moved bool     // whether the grab moved past the click slop
	ptr   ui.Point
	done  bool

	// Session-only snap toggle (G) and Space panning during handleCreate.
	snapDisabled bool
	spacePanning bool
	spaceAnchor  ui.Point

	// Magnifier color format and short Shift-press detection.
	colorFmt           colorFormat
	shiftDownAt        time.Time
	shiftUsedWithOther bool

	annotationCanvas
	size       int // initial size index before the canvas attaches
	redacting  bool
	redactNote string
}

func newOverlay(a *app, session *captureSession, d mygo.Display, img *image.RGBA, wins []capture.Window, ocrOnly bool) *overlay {
	b := d.Bounds
	o := &overlay{
		a:       a,
		session: session,
		display: d,
		img:     img,
		bmp:     ui.NewBitmap(img).Pixelated(), // the magnifier shows pixels as squares
		scale:   float32(img.Bounds().Dx()) / float32(b.Width),
		ocrOnly: ocrOnly,
		size:    1,
	}
	cfg := a.configSnapshot()
	screen := rect{W: float32(b.Width), H: float32(b.Height)}
	for _, w := range wins {
		// Application windows (layer 0) and the menu bar (24, 25); not the
		// Dock, whose window covers the screen.
		if w.Layer != 0 && w.Layer != 24 && w.Layer != 25 {
			continue
		}
		r := rect{float32(w.X - b.X), float32(w.Y - b.Y), float32(w.W), float32(w.H)}.intersect(screen)
		if !r.empty() {
			o.windows = append(o.windows, r)
		}
	}
	if cfg.Snap {
		o.setElements(nil)
	} else {
		o.snapDisabled = true
	}
	cur := mygo.Screen.CursorScreenPoint()
	o.ptr = ui.Point{X: float32(cur.X - b.X), Y: float32(cur.Y - b.Y)}

	o.win = mygo.NewWindow(mygo.WindowOptions{
		Title:             "InfiShot",
		X:                 b.X,
		Y:                 b.Y,
		Width:             b.Width,
		Height:            b.Height,
		Frameless:         true,
		Panel:             true,
		AlwaysOnTop:       true,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		DisableShadow:     true,
		BackgroundColor:   "#000000",
		Content:           ui.View(o.view),
	})
	// A window at (0, 0) would be centered: place it, then over the menu
	// bar, where the platform's placing does not go.
	o.win.SetBounds(b)
	coverScreen(o.win, b)
	// However it closes, the next capture must start a new overlay.
	o.win.OnClosed(func() {
		o.done = true
		session.windowClosed(o)
	})
	if cfg.Snap {
		go func() {
			els := detectElements(img, o.scale)
			o.win.Update(func() {
				if !o.done {
					o.setElements(els)
				}
			})
		}()
	}
	return o
}

// setElements takes the elements found in the picture, and snaps the
// edges of the selection to them, to the windows and to lines in the
// picture.
func (o *overlay) setElements(els []rect) {
	o.elements = els
	xs, ys := windowEdges(o.windows, o.bounds())
	exs, eys := elementEdges(els)
	xs, ys = append(xs, exs...), append(ys, eys...)
	o.snap = snaps{x: snapTo(xs, o.img, o.scale, true), y: snapTo(ys, o.img, o.scale, false)}
}

// toolKeys are the tools in the toolbar's order, with their keys.
var toolKeys = []struct {
	tool tool
	key  ui.Key
	name string
	icon *ui.SVG
	tip  string
}{
	{toolRect, ui.KeyR, "rect", iconRect, "矩形 (R)"},
	{toolEllipse, ui.KeyE, "ellipse", iconEllipse, "椭圆 (E)"},
	{toolArrow, ui.KeyA, "arrow", iconArrow, "箭头 (A)"},
	{toolLine, ui.KeyL, "line", iconLine, "直线 (L)"},
	{toolStep, ui.KeyN, "step", iconStep, "步骤序号 (N)"},
	{toolSpotlight, ui.KeyK, "spotlight", iconSpotlight, "聚光灯 (K)"},
	{toolPen, ui.KeyP, "pen", iconPen, "画笔 (P)"},
	{toolMarker, ui.KeyM, "marker", iconMarker, "荧光笔 (M)"},
	{toolMosaic, ui.KeyX, "mosaic", iconMosaic, "马赛克 (X)"},
	{toolBlur, ui.KeyB, "blur", iconBlur, "高斯模糊 (B)"},
	{toolEraser, ui.KeyD, "eraser", iconEraser, "橡皮擦 (D)"},
	{toolText, ui.KeyT, "text", iconText, "文字 (T)"},
}

// idle reports whether no drag or typing is in progress, when the
// toolbar and the shortcuts work.
func (o *overlay) idle() bool {
	return !o.redacting && o.grab == handleNone && !o.busy() && o.editing == nil
}

func (o *overlay) view(c *ui.Context) {
	if o.annotationCanvas.img == nil {
		o.annotationCanvas = newAnnotationCanvas(o.img, o.scale, o.sel)
		o.strokeWidth = o.size
		if o.a != nil {
			cfg := o.a.configSnapshot()
			if cfg.RememberAnnotateStyle {
				o.color = clampInt(cfg.LastAnnotateColor, 0, len(palette)-1)
				o.strokeWidth = clampInt(cfg.LastAnnotateSize, 0, 2)
			}
			o.remember = o.a.rememberAnnotationStyle
		}
	}
	o.annotationCanvas.bounds = o.sel
	if o.editing != nil {
		// Esc ends the text, not the capture; Enter ends it in the input.
		c.OnShortcut(0, ui.KeyEscape, o.commitText)
	}

	w, h := c.Size()
	canvas := ui.Box(c.Key("canvas")).Absolute().Top(0).Left(0).Size(w, h).
		FocusRing(false).
		Cursor(o.cursor()).
		Draw(o.paint).
		HandleInput(o.input)
	if o.editing != nil {
		o.textInput(c)
	}
	// Reclaim focus after a toolbar click or a submitted text input.
	if o.editing == nil {
		canvas.Focusable().AutoFocus().Focus()
	}
	if layout, ok := o.layoutToolbar(w, h); ok {
		o.toolbar(c, layout)
	}
}

// textInput is where the text being typed is, drawn as it will be.
func (o *overlay) textInput(c *ui.Context) {
	s := o.editing
	x, y := s.pts[0].X, s.pts[0].Y
	ink := s.color
	if s.capsule {
		ink = contrastInk(s.color)
	}
	in := ui.TextInputBase(c.Key("text-input"), &o.editText).Absolute().Left(x).Top(y).
		Width(max(80, o.sel.right()-x-4)).
		FontSize(s.size).FontWeight(600).TextColor(ink).CaretColor(ink).
		Label("标注文字").AutoFocus().Focus()
	if s.capsule {
		in.Background(s.color).Radius(s.size)
	}
	if in.Submitted() {
		o.commitText()
	}
}

func (o *overlay) bounds() rect {
	return rect{W: float32(o.display.Bounds.Width), H: float32(o.display.Bounds.Height)}
}

// current is what the overlay outlines: the selection being made or made,
// else the window under the pointer, else the whole display.
func (o *overlay) current() (rect, bool) {
	switch {
	case o.grab == handleCreate && o.moved:
		return o.sel, true
	case o.has:
		return o.sel, true
	case o.grab == handleNone || o.grab == handleCreate:
		if o.snapDisabled {
			return rect{}, false
		}
		return o.candidate(), true
	}
	return rect{}, false
}

func (o *overlay) toggleSnap() {
	o.snapDisabled = !o.snapDisabled
	if !o.snapDisabled && o.snap.x == nil && o.img != nil {
		o.setElements(o.elements)
	}
	o.aim()
}

func (o *overlay) candidate() rect {
	ch := o.chain()
	return ch[clampInt(o.level, 0, len(ch)-1)]
}

// elementPad is the room, in DIPs, left around an element highlighted,
// for it not to touch the edges of the picture taken of it.
const elementPad = 6

// chain is what the pointer can highlight, smallest first: the elements
// under it in the window under it with room around them, that window,
// and the display.
func (o *overlay) chain() []rect {
	screen := o.bounds()
	if o.snapDisabled {
		return []rect{screen}
	}
	win := screen
	for _, w := range o.windows {
		if w.contains(o.ptr.X, o.ptr.Y) {
			win = w
			break
		}
	}
	var ch []rect
	for _, e := range o.elements {
		if !e.contains(o.ptr.X, o.ptr.Y) || !e.inside(win, 1) {
			continue
		}
		p := e.pad(elementPad).intersect(win)
		if !p.near(win, 3) {
			ch = append(ch, p)
		}
	}
	slices.SortStableFunc(ch, func(a, b rect) int { return cmp.Compare(a.W*a.H, b.W*b.H) })
	// Of boxes about the same, the smallest.
	kept := ch[:0]
	for _, e := range ch {
		if len(kept) == 0 || !e.near(kept[len(kept)-1], 2) {
			kept = append(kept, e)
		}
	}
	ch = append(kept, win)
	if win != screen {
		ch = append(ch, screen)
	}
	return ch
}

// aim follows the pointer with the highlight: from the smallest element
// under it again when that changes.
func (o *overlay) aim() {
	if o.has || o.grab != handleNone {
		return
	}
	if first := o.chain()[0]; first != o.levelOf {
		o.level, o.levelOf, o.wheel = 0, first, 0
	}
}

// scroll steps the highlight to a larger element around the pointer, or
// a smaller one, a step a notch of a wheel, or 24 DIPs of a touchpad.
func (o *overlay) scroll(ev ui.InputEvent) {
	if o.has || o.grab != handleNone || ev.DY == 0 {
		return
	}
	step := 0
	if ev.Precise {
		o.wheel += ev.DY
		for abs(o.wheel) >= 24 {
			step += int(math.Copysign(1, float64(o.wheel)))
			o.wheel -= float32(math.Copysign(24, float64(o.wheel)))
		}
	} else {
		step = int(math.Copysign(1, float64(ev.DY)))
	}
	// Scrolling up, away, takes in more.
	n := len(o.chain())
	o.level = clampInt(clampInt(o.level, 0, n-1)-step, 0, n-1)
}

func (o *overlay) cursor() ui.Cursor {
	if o.spacePanning {
		return ui.CursorMove
	}
	if o.grab != handleNone {
		return o.grab.cursor()
	}
	if o.drawing != nil {
		return ui.CursorCrosshair
	}
	if o.tool != toolNone && o.has {
		switch {
		case !o.sel.contains(o.ptr.X, o.ptr.Y):
			return ui.CursorDefault
		case o.tool == toolText:
			return ui.CursorText
		}
		return ui.CursorCrosshair
	}
	if o.has {
		if s := o.selected(); s != nil {
			if h := hitHandle(s, o.ptr); h != handleNone {
				return h.cursor()
			}
		}
		return hit(o.sel, o.ptr.X, o.ptr.Y, 6).cursor()
	}
	return ui.CursorCrosshair
}

const shiftTapMaxDuration = 350 * time.Millisecond

func evTime(ev ui.InputEvent) time.Time {
	if !ev.Time.IsZero() {
		return ev.Time
	}
	return time.Now()
}

func isShiftCode(code ui.KeyCode) bool {
	return code == ui.CodeShiftLeft || code == ui.CodeShiftRight
}

// Let the canvas consume object edits before falling back to crop or
// capture commands. A window shortcut for Cmd+C or arrows would preempt
// HandleInput, even when a vector is selected.
func (o *overlay) command(ev ui.InputEvent, key ui.Key) bool {
	if o.ocrOnly || !o.idle() {
		return false
	}
	if o.has && o.HandleKey(ev) {
		o.redactNote = ""
		return true
	}
	if dx, dy := arrowDelta(key); dx != 0 || dy != 0 {
		if !o.has || o.tool != toolNone {
			return false
		}
		switch ev.Mods {
		case 0:
			o.nudge(dx, dy, nudgeMove)
		case ui.Shift:
			o.nudge(dx, dy, nudgeExpand)
		case ui.Alt:
			o.nudge(dx, dy, nudgeShrink)
		default:
			return false
		}
		return true
	}
	switch {
	case ev.Mods == 0 && key == ui.KeyEnter, ev.Mods == ui.Cmd && key == ui.KeyC:
		o.captureShortcut(actCopy, false)
	case ev.Mods == ui.Cmd && key == ui.KeyS:
		o.captureShortcut(actQuickSave, false)
	case ev.Mods == ui.Cmd|ui.Shift && key == ui.KeyS:
		o.captureShortcut(actSaveAs, false)
	case ev.Mods == ui.Cmd && key == ui.KeyT:
		o.captureShortcut(actPin, false)
	case (ev.Mods == ui.Cmd || ev.Mods == ui.Cmd|ui.Alt) && key == ui.KeyO:
		o.captureShortcut(actOCR, ev.Mods&ui.Alt != 0)
	default:
		return false
	}
	return true
}

func (o *overlay) inputCommand(ev ui.InputEvent) bool {
	if o.ocrOnly || !o.idle() {
		return false
	}
	if o.has && o.HandleCommand(ev) {
		o.redactNote = ""
		return true
	}
	if ev.Text == "copy" {
		o.captureShortcut(actCopy, false)
		return true
	}
	return false
}

func (o *overlay) input(ev ui.InputEvent) bool {
	if o.done {
		return true
	}
	if ev.Kind == ui.InputKeyDown || ev.Kind == ui.InputKeyUp || ev.Kind == ui.InputCommand {
		if o.editing != nil {
			return false
		}
		if ev.Kind == ui.InputKeyDown && ev.Mods == 0 && annotationKey(ev) == ui.KeyEscape {
			o.cancel()
			return true
		}
	}
	if o.redacting {
		return true
	}
	switch ev.Kind {
	case ui.InputPointerMove, ui.InputPointerDown, ui.InputScroll:
		if o.session != nil && !o.session.activate(o) {
			return true
		}
	}
	o.annotationCanvas.bounds = o.sel
	pt := ui.Point{X: ev.X, Y: ev.Y}
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputPointerUp, ui.InputPointerMove, ui.InputScroll:
		if !o.shiftDownAt.IsZero() && (ev.Kind != ui.InputPointerMove || o.grab != handleNone || o.busy()) {
			o.shiftUsedWithOther = true
		}
		if ev.Kind == ui.InputPointerDown {
			o.spacePanning = false
		}
		if o.has && !o.ocrOnly && o.grab == handleNone && o.HandlePointer(ev) {
			o.ptr = pt
			return true
		}
	}
	switch ev.Kind {
	case ui.InputCommand:
		if !o.shiftDownAt.IsZero() {
			o.shiftUsedWithOther = true
		}
		return o.inputCommand(ev)

	case ui.InputKeyDown:
		key := annotationKey(ev)
		if isShiftCode(ev.Code) {
			if ev.Repeat {
				return true
			}
			if ev.Mods&^ui.Shift != 0 || !o.shiftDownAt.IsZero() {
				o.shiftUsedWithOther = true
			} else {
				o.shiftDownAt = evTime(ev)
				o.shiftUsedWithOther = false
			}
			return true
		}
		if !o.shiftDownAt.IsZero() {
			o.shiftUsedWithOther = true
		}
		if key == ui.KeySpace {
			if o.grab == handleCreate {
				if !o.spacePanning {
					o.spacePanning = true
					o.spaceAnchor = o.ptr
				}
				return true
			}
			return false
		}
		if ev.Mods == 0 && !ev.Repeat {
			switch key {
			case ui.KeyG:
				o.toggleSnap()
				return true
			case ui.KeyC:
				if o.magnifying() {
					o.copyMagnifierColor()
					return true
				}
			case ui.KeyTab:
				if o.magnifying() {
					o.colorFmt = o.colorFmt.next()
				}
				return true
			}
		}
		return o.command(ev, key)

	case ui.InputKeyUp:
		if annotationKey(ev) == ui.KeySpace {
			if o.spacePanning {
				o.spacePanning = false
				return true
			}
			return false
		}
		if isShiftCode(ev.Code) {
			if !o.shiftDownAt.IsZero() {
				elapsed := evTime(ev).Sub(o.shiftDownAt)
				shouldCycle := !o.shiftUsedWithOther && elapsed >= 0 && elapsed < shiftTapMaxDuration && o.magnifying()
				o.shiftDownAt = time.Time{}
				o.shiftUsedWithOther = false
				if shouldCycle {
					o.colorFmt = o.colorFmt.next()
					return true
				}
			}
			return false
		}
		return false

	case ui.InputScroll:
		o.ptr = pt
		o.aim()
		o.scroll(ev)
		return true

	case ui.InputPointerMove:
		o.ptr = pt
		o.aim()
		if o.grab != handleNone && ev.Button == 0 {
			o.dragTo(pt, ev.Mods)
		}
		return true

	case ui.InputPointerDown:
		o.ptr = pt
		switch ev.Button {
		case 0:
			if ev.Clicks >= 2 && o.has && o.sel.contains(pt.X, pt.Y) && !o.ocrOnly {
				o.finish(actCopy)
				return true
			}
			h := handleNone
			if o.has {
				h = hit(o.sel, pt.X, pt.Y, 6)
				if h == handleNone && len(o.shapes) > 0 {
					return true // the marks are made on this selection: keep it
				}
			}
			if h == handleNone {
				h = handleCreate
				o.has = false
			}
			o.grab, o.press, o.orig, o.moved = h, pt, o.sel, false
		case 1:
			if o.busy() {
				return true
			}
			// Right-click lets go of the text, of the tool, of the
			// selection unless marks were made on it, then of the capture.
			switch {
			case o.editing != nil:
				o.commitText()
			case o.tool != toolNone || o.selectedID != 0:
				o.pick(toolNone)
			case o.has && len(o.shapes) > 0:
			case o.has:
				o.has = false
			default:
				o.cancel()
			}
		}
		return true

	case ui.InputPointerUp:
		if ev.Button != 0 {
			return true
		}
		if o.grab == handleNone {
			o.spacePanning = false
			return true
		}
		if ev.Canceled {
			// The system took the press: undo what it did.
			if o.grab == handleCreate {
				o.has = false
			} else {
				o.sel, o.has = o.orig, true
			}
			o.grab = handleNone
			o.spacePanning = false
			return true
		}
		o.dragTo(pt, ev.Mods)
		o.spacePanning = false
		if o.grab == handleCreate {
			if !o.moved {
				// A click takes the window under it, or the display.
				o.sel = o.candidate()
			}
			o.has = o.sel.W >= 2 && o.sel.H >= 2
		}
		o.grab = handleNone
		if o.has {
			if o.session != nil && len(o.session.overlays) > 1 {
				o.session.selectDisplay(o)
			}
			if o.ocrOnly {
				o.finishWith(actOCR, ev.Mods&ui.Alt != 0)
			}
		}
		return true
	}
	return false
}

// dragTo takes the grab to pt. The edges it moves snap, unless Option
// is held or session snap is toggled off. While Space is held during
// handleCreate, moving the pointer pans both o.press and o.sel together.
func (o *overlay) dragTo(pt ui.Point, mods ui.Modifiers) {
	if o.grab == handleCreate && o.spacePanning && o.moved {
		b := o.bounds()
		stepX, stepY := pt.X-o.spaceAnchor.X, pt.Y-o.spaceAnchor.Y
		newX := clamp(o.sel.X+stepX, b.X, b.right()-o.sel.W)
		newY := clamp(o.sel.Y+stepY, b.Y, b.bottom()-o.sel.H)
		appliedX, appliedY := newX-o.sel.X, newY-o.sel.Y
		o.sel.X, o.sel.Y = newX, newY
		o.press.X = clamp(o.press.X+appliedX, b.X, b.right())
		o.press.Y = clamp(o.press.Y+appliedY, b.Y, b.bottom())
		o.spaceAnchor = pt
		return
	}
	dx, dy := pt.X-o.press.X, pt.Y-o.press.Y
	if !o.moved && abs(dx) < 3 && abs(dy) < 3 {
		return
	}
	o.moved = true
	o.spaceAnchor = pt
	s := o.snap
	if o.snapDisabled || mods&ui.Alt != 0 {
		s = snaps{}
	}
	if o.grab == handleCreate {
		// As dragging the corner of a selection with no size at the press.
		b := o.bounds()
		o.sel = drag(rect{X: o.press.X, Y: o.press.Y}, handleSE, clamp(pt.X, 0, b.W)-o.press.X, clamp(pt.Y, 0, b.H)-o.press.Y, b, s)
		return
	}
	o.sel = drag(o.orig, o.grab, dx, dy, o.bounds(), s)
}

func (o *overlay) nudge(dx, dy float32, mode nudgeMode) {
	if r := nudgeEdge(o.sel, o.bounds(), dx, dy, mode); r.W >= minSelectionSize && r.H >= minSelectionSize {
		o.sel = r
	}
}

func (o *overlay) paint(p *ui.Painter, r ui.Rect) {
	p.Image(o.bmp, r, ui.FillBox)
	if o.session != nil && o.session.active != o {
		p.Fill(r, dimColor, 0)
		return
	}
	sel, ok := o.current()
	if !ok || sel.empty() {
		p.Fill(r, dimColor, 0)
	} else {
		p.Fill(ui.Rect{W: r.W, H: sel.Y}, dimColor, 0)
		p.Fill(ui.Rect{Y: sel.bottom(), W: r.W, H: r.H - sel.bottom()}, dimColor, 0)
		p.Fill(ui.Rect{Y: sel.Y, W: sel.X, H: sel.H}, dimColor, 0)
		p.Fill(ui.Rect{X: sel.right(), Y: sel.Y, W: r.W - sel.right(), H: sel.H}, dimColor, 0)
		if o.has || o.grab >= handleMove { // not over a new selection
			o.annotationCanvas.bounds = sel
			o.Paint(p, 0, 0)
			if s := o.editing; s != nil {
				box := ui.Rect{X: s.pts[0].X - 4, Y: s.pts[0].Y - 2, W: max(80, o.sel.right()-s.pts[0].X-4) + 8, H: s.size*1.4 + 4}
				p.StrokeDashed(box, ui.RGBA(255, 255, 255, 0.8), 2, 1)
			}
		}
		p.Stroke(sel.ui(), accent, 0, 2)
		if o.has || o.grab != handleNone && o.grab != handleCreate {
			o.paintHandles(p, sel)
		}
		o.paintSize(p, sel)
	}
	o.paintHintBar(p, r)
	if o.magnifying() {
		o.paintMagnifier(p, r)
	}
}

func (o *overlay) paintHandles(p *ui.Painter, s rect) {
	const n = 7
	mx, my := s.X+s.W/2, s.Y+s.H/2
	for _, pt := range [][2]float32{
		{s.X, s.Y}, {mx, s.Y}, {s.right(), s.Y},
		{s.X, my}, {s.right(), my},
		{s.X, s.bottom()}, {mx, s.bottom()}, {s.right(), s.bottom()},
	} {
		h := ui.Rect{X: pt[0] - n/2, Y: pt[1] - n/2, W: n, H: n}
		p.Fill(h, ui.RGB(255, 255, 255), n/2)
		p.Stroke(h, accent, n/2, 1.5)
	}
}

// paintSize labels the selection with its size in pixels, above it, or
// inside it when it reaches the top of the display.
func (o *overlay) paintSize(p *ui.Painter, s rect) {
	px := pixels(s, o.scale, o.img.Bounds().Size())
	label := fmt.Sprintf("%d × %d", px.Dx(), px.Dy())
	lbl := ui.Span{Text: label, Size: 12, Weight: 500, Color: ui.RGB(255, 255, 255)}
	w, h := p.MeasureText(0, lbl)
	box := ui.Rect{X: s.X, Y: s.Y - h - 10, W: w + 12, H: h + 6}
	if box.Y < 2 {
		box.X, box.Y = s.X+4, s.Y+4
	}
	p.Fill(box, ui.RGBA(0, 0, 0, 0.7), 4)
	p.RichText(box.X+6, box.Y+3, 0, lbl)
}

// magnifying is whether to show the magnifier: while aiming, making the
// selection or moving an edge, not while moving or Space-panning the selection
// or using the toolbar.
func (o *overlay) magnifying() bool {
	if o.spacePanning {
		return false
	}
	switch o.grab {
	case handleMove:
		return false
	case handleNone:
		return !o.has
	}
	return true
}

func (o *overlay) magnifierPixel() (px, py int, c color.RGBA, ok bool) {
	if o.img == nil {
		return 0, 0, color.RGBA{}, false
	}
	sz := o.img.Bounds().Size()
	if sz.X <= 0 || sz.Y <= 0 {
		return 0, 0, color.RGBA{}, false
	}
	px = clampInt(int(o.ptr.X*o.scale), 0, sz.X-1)
	py = clampInt(int(o.ptr.Y*o.scale), 0, sz.Y-1)
	return px, py, o.img.RGBAAt(px, py), true
}

func (o *overlay) magnifierInfo() (px, py int, absText, relText, colorText string, c color.RGBA, ok bool) {
	px, py, c, ok = o.magnifierPixel()
	if !ok {
		return 0, 0, "", "", "", color.RGBA{}, false
	}
	absText = fmt.Sprintf("(%d, %d)", px, py)
	if o.has || (o.grab == handleCreate && o.moved) || o.grab > handleMove {
		selPx := pixels(o.sel, o.scale, o.img.Bounds().Size())
		relText = fmt.Sprintf("%d×%d  Δ%d,%d", selPx.Dx(), selPx.Dy(), px-selPx.Min.X, py-selPx.Min.Y)
	}
	colorText = formatPixelColor(c, o.colorFmt)
	return px, py, absText, relText, colorText, c, true
}

func (o *overlay) copyMagnifierColor() {
	_, _, c, ok := o.magnifierPixel()
	if !ok {
		return
	}
	val := formatPixelColor(c, o.colorFmt)
	if o.a != nil {
		o.a.writeClipboardText(val)
		swatch := ui.RGB(c.R, c.G, c.B)
		o.a.toast(toastReq{Text: val, Detail: "已复制颜色", Swatch: &swatch})
	}
}

func (o *overlay) paintMagnifier(p *ui.Painter, r ui.Rect) {
	const (
		cells = 15 // pixels across, odd so one is in the middle
		zoom  = 8
		size  = cells * zoom
		gap   = 20
	)
	px, py, absText, relText, colorText, c, ok := o.magnifierInfo()
	if !ok {
		return
	}
	sz := o.img.Bounds().Size()
	white, muted := ui.RGB(255, 255, 255), ui.RGB(180, 180, 180)
	absSpan := ui.Span{Text: absText, Size: 11, Color: muted}
	colSpan := ui.Span{Text: colorText, Size: 11, Color: white}
	absW, _ := p.MeasureText(0, absSpan)
	colW, _ := p.MeasureText(0, colSpan)

	boxW := max(float32(size), absW+8, colW+24)
	infoH := float32(42)
	var relSpan ui.Span
	if relText != "" {
		relSpan = ui.Span{Text: relText, Size: 11, Color: muted}
		relW, _ := p.MeasureText(0, relSpan)
		boxW = max(boxW, relW+8)
		infoH = 58
	}

	x, y := o.ptr.X+gap, o.ptr.Y+gap
	if x+boxW+2 > r.W {
		x = o.ptr.X - gap - boxW
	}
	if y+size+infoH+2 > r.H {
		y = o.ptr.Y - gap - size - infoH
	}
	x = clamp(x, 4, max(4, r.W-boxW-4))
	y = clamp(y, 4, max(4, r.H-size-infoH-4))

	frame := ui.Rect{X: x - 2, Y: y - 2, W: boxW + 4, H: size + infoH + 4}
	p.Fill(frame, ui.RGBA(20, 20, 20, 0.92), 6)
	vx := x + (boxW-size)/2
	view := ui.Rect{X: vx, Y: y, W: size, H: size}
	p.Clip(view, 4, func() {
		// The pixels around the pointer, cut to the image at its edges,
		// where the rest of the view stays dark: MyGo's CPU renderer
		// does not take a source reaching outside the bitmap.
		sx, sy := px-cells/2, py-cells/2
		x0, y0 := max(sx, 0), max(sy, 0)
		x1, y1 := min(sx+cells, sz.X), min(sy+cells, sz.Y)
		if x1 > x0 && y1 > y0 {
			src := ui.Rect{X: float32(x0), Y: float32(y0), W: float32(x1 - x0), H: float32(y1 - y0)}
			dst := ui.Rect{
				X: vx + float32(x0-sx)*zoom, Y: y + float32(y0-sy)*zoom,
				W: src.W * zoom, H: src.H * zoom,
			}
			p.ImageRegion(o.bmp, src, dst, ui.ImageOptions{})
		}
		mid := float32(cells/2) * zoom
		guide := ui.RGBA(0x1E, 0x90, 0xFF, 0.35)
		p.Fill(ui.Rect{X: vx, Y: y + mid, W: size, H: zoom}, guide, 0)
		p.Fill(ui.Rect{X: vx + mid, Y: y, W: zoom, H: size}, guide, 0)
		p.Stroke(ui.Rect{X: vx + mid, Y: y + mid, W: zoom, H: zoom}, ui.RGB(255, 255, 255), 0, 1)
	})
	lineY := y + size + 5
	p.RichText(x+4, lineY, 0, absSpan)
	lineY += 16
	if relText != "" {
		p.RichText(x+4, lineY, 0, relSpan)
		lineY += 16
	}
	p.Fill(ui.Rect{X: x + 4, Y: lineY + 2, W: 10, H: 10}, ui.RGB(c.R, c.G, c.B), 2)
	p.RichText(x+20, lineY, 0, colSpan)
}

func (o *overlay) hintBarText() string {
	if o.editing != nil {
		return ""
	}
	if o.has || (o.grab == handleCreate && o.moved) {
		return "Space 平移 · 方向键 微调 · ⌘S 快存 · ↩ 复制"
	}
	if o.snapDisabled {
		return "滚轮 切换元素 · C 取色 · Shift/Tab 切格式 · G 开关吸附(已关) · Esc 取消"
	}
	return "滚轮 切换元素 · C 取色 · Shift/Tab 切格式 · G 开关吸附 · Esc 取消"
}

func (o *overlay) toolbarRect(winW, winH float32) (rect, bool) {
	layout, ok := o.layoutToolbar(winW, winH)
	if !ok {
		return rect{}, false
	}
	r := layout.main
	if options := layout.options(o.activeTool()); !options.empty() {
		r.W = max(r.W, options.W)
		r.H = options.bottom() - r.Y
	}
	return r, true
}

func (o *overlay) hintBarRect(barW, barH, winW, winH float32) (ui.Rect, bool) {
	const margin = 20
	if winW < 120 || winH < 80 {
		return ui.Rect{}, false
	}
	x := clamp((winW-barW)/2, 8, max(8, winW-barW-8))
	bottom := rect{X: x, Y: max(8, winH-barH-margin), W: barW, H: barH}
	top := rect{X: x, Y: margin, W: barW, H: barH}

	var avoid []rect
	var tb rect
	hasTB := false
	if r, ok := o.toolbarRect(winW, winH); ok {
		tb = r.pad(6)
		hasTB = true
		avoid = append(avoid, tb)
	}
	if o.has || (o.grab == handleCreate && o.moved) {
		avoid = append(avoid, o.sel.pad(6))
	}
	overlapsAny := func(cand rect, rects []rect) bool {
		for _, a := range rects {
			if !cand.intersect(a).empty() {
				return true
			}
		}
		return false
	}
	if !overlapsAny(bottom, avoid) {
		return bottom.ui(), true
	}
	if !overlapsAny(top, avoid) {
		return top.ui(), true
	}
	// If the selection covers both edges, still allow placing away from the toolbar.
	if hasTB {
		if bottom.intersect(tb).empty() {
			return bottom.ui(), true
		}
		if top.intersect(tb).empty() {
			return top.ui(), true
		}
		return ui.Rect{}, false
	}
	return bottom.ui(), true
}

func (o *overlay) paintHintBar(p *ui.Painter, r ui.Rect) {
	text := o.hintBarText()
	if text == "" {
		return
	}
	lbl := ui.Span{Text: text, Size: 12, Weight: 400, Color: ui.RGBA(255, 255, 255, 0.92)}
	tw, th := p.MeasureText(0, lbl)
	box, ok := o.hintBarRect(tw+24, th+12, r.W, r.H)
	if !ok {
		return
	}
	radius := box.H / 2
	p.Fill(box, ui.RGBA(20, 20, 22, 0.78), radius)
	p.Stroke(box, ui.RGBA(255, 255, 255, 0.14), radius, 1)
	p.RichText(box.X+12, box.Y+6, 0, lbl)
}

// The toolbar's metrics.
const (
	tbButton = 32 // a button of the main row
	tbSwatch = 28 // a button of the row of colors and sizes
	tbPad    = 6
	tbGap    = 4
	tbRowGap = 6 // between the rows
)

// rowWidth is the width of a toolbar row of n buttons of size b and seps
// separators.
func rowWidth(n, seps int, b float32) float32 {
	return 2*tbPad + float32(n)*b + float32(seps) + float32(n+seps-1)*tbGap
}

var toolbarActions = []struct {
	key  string
	icon *ui.SVG
	tip  string
	act  action
}{
	{"ocr", iconOCR, "识别文字 (⌘O)", actOCR},
	{"pin", iconPin, "贴到屏幕上 (⌘T)", actPin},
	{"save", iconSave, "快存 (⌘S)", actQuickSave},
}

const (
	tbSaveArrow = 22
	tbOptionsH  = tbSwatch + 2*tbPad
)

type toolbarLayout struct {
	main        rect
	buttonWidth float32
}

func (o *overlay) layoutToolbar(winW, winH float32) (toolbarLayout, bool) {
	if !o.has || o.grab != handleNone || o.busy() || o.ocrOnly {
		return toolbarLayout{}, false
	}
	// Undo, redo and clear always occupy three slots, followed by the
	// actions (including quick save), the save arrow, cancel and copy.
	n := len(toolKeys) + 3 + len(toolbarActions) + 2
	const extra = tbSaveArrow + tbGap
	buttonWidth := clamp((winW-8-rowWidth(n, 3, 0)-extra)/float32(n), 1, tbButton)
	mainW := rowWidth(n, 3, buttonWidth) + extra
	mainH := float32(tbButton + 2*tbPad)
	// Anchor the main row for both heights so toggling tools never shifts
	// the buttons. Only the rows actually visible enter hint avoidance.
	x, y := toolbarAt(o.sel, mainW, mainH+tbRowGap+tbOptionsH, winW, winH)
	return toolbarLayout{main: rect{x, y, mainW, mainH}, buttonWidth: buttonWidth}, true
}

// Resolve after button clicks in the same frame so the option row matches
// the active tool, including when a selected shape is cleared.
func (layout toolbarLayout) options(kind tool) rect {
	levels, ok := sizes[kind]
	if !ok {
		return rect{}
	}
	w := rowWidth(len(levels)+len(palette), 1, tbSwatch)
	switch kind {
	case toolText:
		w += 82 + tbGap
	case toolMosaic, toolBlur:
		w = 360
	}
	return rect{layout.main.X, layout.main.bottom() + tbRowGap, w, tbOptionsH}
}

func (o *overlay) toolbar(c *ui.Context, layout toolbarLayout) {
	t := c.Theme()
	bar := func(key string, r rect, children func()) {
		ui.Row(c.Key(key)).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).Padding(tbPad).Gap(tbGap).
			AlignItems(ui.Center).Radius(10).Background(t.Background).
			Shadow(0, 4, 16, 0, ui.RGBA(0, 0, 0, 0.3)).
			Cursor(ui.CursorDefault).
			Children(children)
	}
	sep := func() { ui.Box(c).Size(1, 20).Background(t.Border) }

	bar("toolbar", layout.main, func() {
		for _, tk := range toolKeys {
			if layout.iconButton(c, tk.name, tk.icon, tk.tip, o.tool == tk.tool, o.redacting) {
				o.redactNote = ""
				o.pick(tk.tool)
			}
		}
		sep()
		if layout.iconButton(c, "undo", iconUndo, "撤销 (⌘Z)", false, o.redacting || !o.stack.canUndo() && o.editing == nil) {
			o.undo()
		}
		if layout.iconButton(c, "redo", iconRedo, "重做 (⌘⇧Z)", false, o.redacting || !o.stack.canRedo() || o.editing != nil) {
			o.redo()
		}
		if layout.iconButton(c, "clear", iconClear, "清空全部", false, o.redacting || len(o.shapes) == 0 && o.editing == nil) {
			o.clearAll()
		}
		sep()
		for _, it := range toolbarActions {
			if layout.iconButton(c, it.key, it.icon, it.tip, false, o.redacting) {
				o.finishWith(it.act, it.act == actOCR && c.Modifiers()&ui.Alt != 0)
			}
		}
		more := ui.ButtonBase(c.Key("saveMenu")).Size(tbSaveArrow, tbButton).Disabled(o.redacting).Radius(6).Label("保存选项").Tooltip("另存为、格式与最近目录")
		if more.Hovered() {
			more.Background(t.SurfaceHover)
		}
		more.Children(func() { ui.Text(c, "▾").FontSize(14) })
		if more.Clicked() && !o.redacting && o.win != nil {
			// Let the current frame finish before entering AppKit's menu loop.
			go mygo.RunOnMain(func() {
				if o.done {
					return
				}
				// Temporarily share the menu level so the overlay cannot obscure it.
				raisePin(o.win)
				o.saveMenu().PopupAt(o.win, int(layout.main.right()-2*layout.buttonWidth-3*tbGap-tbPad-tbSaveArrow-1), int(layout.main.bottom()))
				if !o.done {
					coverScreen(o.win, o.display.Bounds)
				}
			})
		}
		sep()
		if layout.iconButton(c, "cancel", iconClose, "取消 (Esc)", false, false) {
			o.cancel()
		}
		if layout.iconButton(c, "copy", iconDone, "复制到剪贴板 (↩ 或 ⌘C)", true, o.redacting) {
			o.finish(actCopy)
		}
	})
	kind := o.activeTool()
	if options := layout.options(kind); !options.empty() {
		bar("styles", options, func() { o.renderToolOptions(c, kind) })
	}
}

func (o *overlay) renderToolOptions(c *ui.Context, kind tool) {
	t := c.Theme()
	if kind == toolMosaic || kind == toolBlur {
		value := float64(o.strokeWidth)
		label := "颗粒"
		if kind == toolBlur {
			label = "强度"
		}
		ui.Text(c, fmt.Sprintf("%s %.0f", label, sizes[kind][o.strokeWidth])).FontSize(12).Width(54)
		if ui.StepSlider(c.Key("strength"), &value, 0, 2, 1).Width(104).Label(label).Disabled(o.redacting).Changed() {
			o.style(o.color, int(value), o.capsule)
		}
		tip := "一键隐私脱敏"
		if o.redacting {
			tip = "正在识别…"
		} else if o.redactNote != "" {
			tip = o.redactNote
		}
		b := ui.ButtonBase(c.Key("redact")).Size(176, 28).Radius(6).Background(t.SurfaceHover).Label("一键隐私脱敏").Tooltip("仅在本机识别，请在导出前检查遗漏").Disabled(o.redacting)
		b.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Icon(c, iconRedact).Size(16, 16).TextColor(t.Text)
				ui.Text(c, tip).FontSize(12)
			})
		})
		if b.Clicked() && !o.redacting {
			o.startRedaction(kind, o.win.Update)
		}
		return
	}
	for i, d := range []float32{4, 7, 11} {
		b := ui.ButtonBase(c.Key(fmt.Sprint("size", i))).Size(tbSwatch, tbSwatch).Radius(6).
			Tooltip([]string{"细", "中", "粗"}[i]).Label([]string{"细", "中", "粗"}[i])
		if o.strokeWidth == i {
			b.Background(t.SurfacePressed)
		} else if b.Hovered() {
			b.Background(t.SurfaceHover)
		}
		b.Children(func() { ui.Box(c).Size(d, d).Radius(d / 2).Background(t.Text) })
		if b.Clicked() {
			o.style(o.color, i, o.capsule)
		}
	}
	ui.Box(c).Size(1, 20).Background(t.Border)
	for i, col := range palette {
		b := ui.ButtonBase(c.Key(fmt.Sprint("color", i))).Size(tbSwatch, tbSwatch).Radius(tbSwatch / 2).
			Label(fmt.Sprintf("颜色 %d", i+1))
		if o.color == i {
			b.Border(2, accent)
		}
		b.Children(func() {
			ui.Box(c).Size(18, 18).Radius(9).Background(col).Border(1, ui.RGBA(128, 128, 128, 0.5))
		})
		if b.Clicked() {
			o.style(i, o.strokeWidth, o.capsule)
		}
	}
	if kind == toolText {
		b := ui.ButtonBase(c.Key("capsule")).Size(82, 28).Radius(6).Label("胶囊背景")
		fg := t.Text
		if o.capsule {
			b.Background(accent)
			fg = ui.RGB(255, 255, 255)
		} else {
			b.Background(t.SurfaceHover)
		}
		b.Children(func() { ui.Text(c, "胶囊背景").FontSize(12).TextColor(fg) })
		if b.Clicked() {
			o.style(o.color, o.strokeWidth, !o.capsule)
		}
	}
}

// iconButton is a button of the toolbar showing an icon; on is the chosen
// tool, or the main action.
func (layout toolbarLayout) iconButton(c *ui.Context, key string, icon *ui.SVG, tip string, on, disabled bool) bool {
	_, clicked := layout.iconButtonEl(c, key, icon, tip, on, disabled)
	return clicked
}

func (layout toolbarLayout) iconButtonEl(c *ui.Context, key string, icon *ui.SVG, tip string, on, disabled bool) (ui.Element, bool) {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(key)).Size(layout.buttonWidth, tbButton).Radius(7).Tooltip(tip).Label(tip).Disabled(disabled)
	fg := t.Text
	switch {
	case on:
		b.Background(accent)
		fg = ui.RGB(255, 255, 255)
	case disabled:
		fg = t.TextMuted.Alpha(0.5)
	case b.Hovered():
		b.Background(t.SurfaceHover)
	}
	b.Children(func() { d := min(18, layout.buttonWidth); ui.Icon(c, icon).Size(d, d).TextColor(fg) })
	return b, b.Clicked() && !disabled
}

// A key arriving just before hover focus changes still targets the screen
// under the pointer, unless the user already has a selection.
func (o *overlay) captureShortcut(act action, invert bool) {
	if o.session != nil && len(o.session.overlays) > 1 {
		s := o.session
		if s.active != nil && !s.active.idle() {
			return
		}
		s.focus(mygo.Screen.CursorScreenPoint())
		if s.active == nil {
			return
		}
		o = s.active
	}
	o.shortcut(act, invert)
}

// shortcut finishes with the selection, or without one with the highlight.
func (o *overlay) shortcut(act action, invert bool) {
	if !o.has {
		o.sel, o.has = o.candidate(), true
	}
	o.finishWith(act, invert)
}

// finish ends the capture with the selection and the marks on it.
func (o *overlay) finish(act action) {
	o.finishWith(act, false)
}

func (o *overlay) finishWith(act action, invert bool) {
	if o.redacting {
		return
	}
	o.commitText()
	// In whole DIPs, so that the image is whole pixels of the screenshot
	// a DIP and shows in a window of the selection's size unscaled.
	sel := o.sel.snapped().intersect(o.bounds())
	if o.done || sel.empty() {
		return
	}
	o.done = true
	if o.a != nil {
		o.a.recordLastSelection(o.display.Bounds, sel)
	}
	shot := capture.Crop(o.img, pixels(sel, o.scale, o.img.Bounds().Size()))
	o.annotationCanvas.bounds = sel
	shot = o.Export(shot, sel)
	b := o.display.Bounds
	at := mygo.Rectangle{
		X:      b.X + int(sel.X),
		Y:      b.Y + int(sel.Y),
		Width:  max(1, int(sel.W)),
		Height: max(1, int(sel.H)),
	}
	o.close()
	o.a.useWith(act, shot, at, invert, float64(o.scale))
}

func (o *overlay) cancel() {
	if o.done {
		return
	}
	o.done = true
	o.close()
}

func (o *overlay) close() {
	if o.session != nil {
		o.session.close()
		return
	}
	o.closeWindow()
}

func (o *overlay) closeWindow() {
	o.done = true
	if o.win != nil && !o.win.IsDestroyed() {
		o.win.Close()
	}
}

func clampInt(v, lo, hi int) int { return max(lo, min(v, hi)) }

func (o *overlay) saveMenu() *mygo.Menu {
	a := o.a
	cfg := a.configSnapshot()
	items := []*mygo.MenuItem{{Label: "另存为…", Accelerator: "Cmd+Shift+S", Click: func(*mygo.MenuItem, *mygo.Window) { o.finish(actSaveAs) }}, mygo.Separator()}
	for _, label := range []string{"PNG", "JPG", "WebP"} {
		format := strings.ToLower(label)
		items = append(items, &mygo.MenuItem{Label: label, Type: mygo.MenuItemRadio, Checked: cfg.ExportFormat == format, Click: func(*mygo.MenuItem, *mygo.Window) {
			if err := a.updateConfig(func(c *config) { c.ExportFormat = format }); err != nil {
				a.fail("无法保存导出格式", err)
			}
			if w := a.settings; w != nil {
				w.draft.ExportFormat, w.format = format, label
				w.win.Invalidate()
			}
		}})
	}
	if len(a.recentDirs) > 0 {
		items = append(items, mygo.Separator(), &mygo.MenuItem{Label: "快存到最近目录", Disabled: true})
		for _, dir := range a.recentDirs {
			items = append(items, &mygo.MenuItem{Label: dir, Click: func(*mygo.MenuItem, *mygo.Window) {
				if err := a.updateConfig(func(c *config) { c.SaveDir = dir }); err != nil {
					a.fail("无法保存默认目录", err)
				}
				if w := a.settings; w != nil {
					w.draft.SaveDir = dir
					w.win.Invalidate()
				}
				o.finish(actQuickSave)
			}})
		}
	}
	return mygo.NewMenu(items)
}

func (o *overlay) startRedaction(kind tool, update func(func())) {
	// Keep the crop fixed and avoid exporting unmasked pixels while Vision runs.
	// Esc and the cancel button still close the overlay.
	o.redacting = true
	o.redactNote = ""
	sel := o.sel
	level := o.strokeWidth
	langs := o.a.configSnapshot().OCRLanguages
	area := pixels(sel, o.scale, o.img.Bounds().Size())
	img := o.img
	go func() {
		data, err := encodePNG(capture.Crop(img, area), png.BestSpeed)
		var result ocr.Result
		if err == nil {
			result, err = o.a.recognizeImage(data, langs...)
		}
		update(func() { o.finishRedaction(sel, kind, level, result, err) })
	}()
}

func (o *overlay) finishRedaction(sel rect, kind tool, level int, result ocr.Result, err error) {
	o.redacting = false
	if o.done || !o.has || o.sel != sel {
		return
	}
	if err != nil {
		o.redactNote = "识别失败，点击重试"
		return
	}
	if n := o.redact(result, sel, kind, level); n == 0 {
		o.redactNote = "未发现，请人工检查"
	} else {
		o.redactNote = fmt.Sprintf("识别到 %d 处，请检查", n)
	}
}
