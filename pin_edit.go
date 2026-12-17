package main

import (
	"image"
	"image/draw"
	"math"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type pinMode int

const (
	pinView pinMode = iota
	pinAnnotate
	pinCrop
)

type pinEditor struct {
	canvas         annotationCanvas
	crop, original rect
	grab           handle
	start          ui.Point
}

func (p *pin) enterAnnotate() { p.enterEdit(pinAnnotate) }
func (p *pin) enterCrop()     { p.enterEdit(pinCrop) }

func (p *pin) enterEdit(mode pinMode) {
	if p.mode != pinView || p.hidden || p.ghost {
		return
	}
	p.stopGestures()
	p.hideToolbar()
	b := p.win.Bounds()
	bounds := rect{W: float32(b.Width), H: float32(b.Height)}
	p.mode = mode
	p.edit = pinEditor{canvas: newAnnotationCanvas(p.img, float32(p.img.Rect.Dx())/bounds.W, bounds)}
	if mode == pinAnnotate {
		c := &p.edit.canvas
		c.tool = toolRect
		cfg := p.a.configSnapshot()
		if cfg.RememberAnnotateStyle {
			c.color = clampInt(cfg.LastAnnotateColor, 0, len(palette)-1)
			c.strokeWidth = clampInt(cfg.LastAnnotateSize, 0, 2)
		}
		c.remember = p.a.rememberAnnotationStyle
	}
	p.win.Invalidate()
	p.showToolbar()
	p.focusWindow()
}

func (p *pin) leaveEdit() {
	p.mode = pinView
	p.edit = pinEditor{}
	p.hideToolbar()
	if p.win != nil {
		p.win.Invalidate()
		p.focusWindow()
	}
}

func (p *pin) applyEditedImage(img *image.RGBA) {
	p.ocrGen++
	p.img, p.bmp = img, ui.NewBitmap(img)
	p.clearSelection()
	p.text, p.recognizing = nil, false
	p.anchor, p.focus = caret{}, caret{}
	p.stopGestures()
	p.recognizeText()
	p.win.Invalidate()
}

func (p *pin) confirmEdit() {
	e := &p.edit
	if e.canvas.busy() || e.grab != handleNone {
		return
	}
	switch p.mode {
	case pinAnnotate:
		e.canvas.commitText()
		if len(e.canvas.shapes) > 0 {
			p.applyEditedImage(renderPinAnnotations(&e.canvas))
		}
	case pinCrop:
		img, b := cropPin(p.img, e.crop, p.win.Bounds())
		if img == nil {
			return
		}
		p.w *= float64(img.Rect.Dx()) / float64(p.img.Rect.Dx())
		p.h *= float64(img.Rect.Dy()) / float64(p.img.Rect.Dy())
		p.applyEditedImage(img)
		p.win.SetBounds(b)
	default:
		return
	}
	p.leaveEdit()
}

// A zoomed window rounds each dimension independently. Render the bitmap at
// native resolution and transform only the marks, without selection handles.
func renderPinAnnotations(canvas *annotationCanvas) *image.RGBA {
	s := canvas.img.Rect.Size()
	bmp := ui.NewBitmap(canvas.img)
	transform := ui.Scaling(float32(s.X)/canvas.bounds.W, float32(s.Y)/canvas.bounds.H)
	return ui.Render(func(c *ui.Context) {
		ui.Box(c).Size(float32(s.X), float32(s.Y)).Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Image(bmp, r, ui.FillBox)
			pt.Transform(transform, 0, 0, func() {
				for _, shape := range canvas.shapes {
					canvas.drawShape(pt, shape, 0, 0)
				}
			})
		})
	}, s.X, s.Y, 1)
}

// Round outwards at pixel boundaries. Project the actual retained pixels
// back into the old window, keeping a small crop accessible inside it.
func cropPin(img *image.RGBA, sel rect, b mygo.Rectangle) (*image.RGBA, mygo.Rectangle) {
	if sel.empty() || b.Width <= 0 || b.Height <= 0 {
		return nil, b
	}
	s := img.Rect.Size()
	sx, sy := float64(s.X)/float64(b.Width), float64(s.Y)/float64(b.Height)
	r := image.Rect(
		int(math.Floor(float64(sel.X)*sx)), int(math.Floor(float64(sel.Y)*sy)),
		int(math.Ceil(float64(sel.right())*sx)), int(math.Ceil(float64(sel.bottom())*sy)),
	).Intersect(image.Rectangle{Max: s})
	if r.Empty() {
		return nil, b
	}
	out := image.NewRGBA(image.Rectangle{Max: r.Size()})
	draw.Draw(out, out.Rect, img, img.Rect.Min.Add(r.Min), draw.Src)
	axis := func(origin, length, start, n int, k float64) (int, int) {
		size := min(length, max(8, int(math.Round(float64(n)/k))))
		return origin + min(length-size, int(math.Round(float64(start)/k))), size
	}
	b.X, b.Width = axis(b.X, b.Width, r.Min.X, r.Dx(), sx)
	b.Y, b.Height = axis(b.Y, b.Height, r.Min.Y, r.Dy(), sy)
	return out, b
}

func (p *pin) invalidateToolbar() {
	if p.bar != nil {
		if p.bar.onInvalidate != nil {
			p.bar.onInvalidate()
		}
		if p.bar.win != nil {
			p.bar.win.Invalidate()
		}
	}
}

func (p *pin) commitEditText() {
	p.edit.canvas.commitText()
	p.invalidateToolbar()
	if p.win != nil {
		p.win.Invalidate()
	}
}

func (p *pin) editView(c *ui.Context) {
	e := &p.edit
	a := &e.canvas
	if p.mode == pinAnnotate && a.editing != nil {
		c.OnShortcut(0, ui.KeyEscape, p.commitEditText)
	} else {
		c.OnShortcut(0, ui.KeyEscape, p.leaveEdit)
		c.OnShortcut(0, ui.KeyEnter, p.confirmEdit)
	}
	cursor := ui.CursorCrosshair
	if p.mode == pinCrop {
		cursor = hit(e.crop, p.ptr.X, p.ptr.Y, 5).cursor()
	}
	box := ui.Box(c.Key("edit")).Absolute().Left(0).Top(0).Size(p.size.X, p.size.Y).FocusRing(false).Cursor(cursor).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Image(p.bmp, r, ui.FillBox)
			if p.mode == pinCrop {
				paintPinCrop(pt, r, e.crop)
			} else {
				a.Paint(pt, 0, 0)
			}
		}).HandleInput(p.editInput)
	if s := a.editing; s != nil {
		x, y := s.pts[0].X, s.pts[0].Y
		ink := s.color
		if s.capsule {
			ink = contrastInk(s.color)
		}
		in := ui.TextInputBase(c.Key("pinText"), &a.editText).Absolute().Left(x).Top(y).
			Width(max(80, p.size.X-x-4)).FontSize(s.size).FontWeight(600).TextColor(ink).CaretColor(ink).
			Label("标注文字").AutoFocus().Focus()
		if s.capsule {
			in.Background(s.color).Radius(s.size)
		}
		if in.Submitted() {
			p.commitEditText()
		}
	} else {
		box.Focusable().AutoFocus().Focus()
	}
}

func (p *pin) editInput(ev ui.InputEvent) bool {
	e := &p.edit
	if p.mode == pinAnnotate {
		if e.canvas.HandleCommand(ev) || e.canvas.HandleKey(ev) || e.canvas.HandlePointer(ev) {
			if ev.Kind != ui.InputPointerMove {
				p.invalidateToolbar()
			}
			return true
		}
		return false
	}
	if p.mode != pinCrop || ev.Button != 0 {
		return false
	}
	p.ptr = ui.Point{X: ev.X, Y: ev.Y}
	switch ev.Kind {
	case ui.InputPointerDown:
		e.start, e.original = p.ptr, e.crop
		e.grab = hit(e.crop, ev.X, ev.Y, 5)
		if e.grab == handleNone {
			e.grab = handleCreate
		}
	case ui.InputPointerMove, ui.InputPointerUp:
		if e.grab == handleNone {
			return false
		}
		b := e.canvas.bounds
		switch {
		case ev.Canceled:
			e.crop = e.original
		case e.grab == handleCreate:
			e.crop = span(e.start.X, e.start.Y, ev.X, ev.Y).intersect(b)
		default:
			e.crop = drag(e.original, e.grab, ev.X-e.start.X, ev.Y-e.start.Y, b, snaps{})
		}
		if ev.Kind == ui.InputPointerUp {
			e.grab = handleNone
			p.invalidateToolbar()
		}
	default:
		return false
	}
	return true
}

func paintPinCrop(pt *ui.Painter, r ui.Rect, s rect) {
	if s.empty() {
		pt.Fill(r, ui.RGBA(0, 0, 0, .25), 0)
		return
	}
	for _, mask := range []rect{{0, 0, r.W, s.Y}, {0, s.bottom(), r.W, r.H - s.bottom()}, {0, s.Y, s.X, s.H}, {s.right(), s.Y, r.W - s.right(), s.H}} {
		if !mask.empty() {
			pt.Fill(mask.ui(), dimColor, 0)
		}
	}
	pt.Stroke(s.ui(), accent, 0, 2)
	for _, x := range []float32{s.X, s.X + s.W/2, s.right()} {
		for _, y := range []float32{s.Y, s.Y + s.H/2, s.bottom()} {
			if x == s.X+s.W/2 && y == s.Y+s.H/2 {
				continue
			}
			pt.Fill(ui.Rect{X: x - 3, Y: y - 3, W: 6, H: 6}, ui.RGB(255, 255, 255), 2)
		}
	}
}
