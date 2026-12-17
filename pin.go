package main

import (
	"errors"
	"fmt"
	"image"
	"image/png"
	"log"
	"math"
	"os"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"

	"github.com/Infinity4B/infishot/internal/ocr"
)

// pin is an image kept on top of every window, as a reference to look at
// while working elsewhere. Drag it to move it, scroll to zoom it, Option
// and scroll to fade it, double-click or Esc to close it.
type pin struct {
	a    *app
	win  *mygo.Window
	img  *image.RGBA
	bmp  *ui.Bitmap
	w, h float64 // its size at 100%, in DIPs

	zoom, opacity float64
	hint          string    // a passing label, as the zoom after it changes
	hintUntil     time.Time // when the label goes
	focused       bool

	mode                   pinMode
	edit                   pinEditor
	bar                    *pinToolbar
	hovered, hidden, ghost bool
	clearSelAt             time.Time
	ocrGen                 uint64
	cmdDragPending         bool
	cmdStart               ui.Point
	dragging               bool
	dragFrom, at0          mygo.Point // the pointer and the window when a drag started

	// The text in the image, recognized in the background, to select
	// with the pointer as in a document.
	text          *textLayer
	recognizing   bool
	anchor, focus caret // the selection, empty when they are the same
	selecting     bool  // whether a drag is selecting text
	ptr           ui.Point
	size          ui.Point // the window's, in DIPs
	focusFn       func()   // optional hook for deterministic unit tests
}

func newPin(a *app, img *image.RGBA, at mygo.Rectangle) *pin {
	p := &pin{
		a:       a,
		img:     img,
		bmp:     ui.NewBitmap(img),
		w:       float64(at.Width),
		h:       float64(at.Height),
		zoom:    1,
		opacity: 1,
	}
	p.win = mygo.NewWindow(mygo.WindowOptions{
		Title:             "InfiShot 贴图",
		X:                 at.X,
		Y:                 at.Y,
		Width:             at.Width,
		Height:            at.Height,
		Frameless:         true,
		Panel:             true, // over full-screen apps, on every Space, out of the Dock
		AlwaysOnTop:       true,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		Content:           ui.View(p.view),
	})
	placeFreely(p.win)
	// Keep newly created pins below any already-open save panel; the last
	// panel's completion handler raises all open pins once it closes.
	p.restoreLevel()
	// Where it was taken from, even at (0, 0), which would center it.
	p.win.SetBounds(at)
	p.win.OnFocus(func() { p.focused = true; p.win.Invalidate() })
	p.win.OnBlur(func() { p.focused = false; p.win.Invalidate() })
	p.win.OnMove(p.syncToolbar)
	p.win.OnResize(p.syncToolbar)
	p.win.OnClosed(func() {
		p.ocrGen++
		p.hideToolbar()
		if p.bar != nil {
			p.bar.win.Close()
		}
		a.removePin(p)
	})
	p.win.Focus()
	p.recognizeText()
	return p
}

func (p *pin) view(c *ui.Context) {
	w, h := c.Size()
	p.size = ui.Point{X: w, Y: h}
	if p.mode != pinView {
		p.editView(c)
		return
	}
	c.OnShortcut(ui.Cmd, ui.KeyG, p.toggleGhost)
	if p.ghost || p.hidden {
		ui.Box(c).Size(w, h).Draw(p.paint)
		return
	}
	c.OnShortcut(0, ui.KeyR, p.rotate)
	c.OnShortcut(0, ui.KeyF, p.flip)
	c.OnShortcut(ui.Cmd, ui.Key9, p.fitToScreen)
	c.OnShortcut(0, ui.KeyEscape, func() {
		if p.hasSelection() {
			p.clearSelection()
		} else {
			p.close()
		}
	})
	c.OnShortcut(ui.Cmd, ui.KeyA, p.selectAll)
	c.OnShortcut(ui.Cmd, ui.KeyW, p.close)
	c.OnShortcut(ui.Cmd, ui.KeyC, p.copy)
	c.OnShortcut(ui.Cmd, ui.KeyS, p.save)
	c.OnShortcut(ui.Cmd, ui.KeyO, p.recognize)
	c.OnShortcut(ui.Cmd, ui.Key0, func() { p.setZoom(1, -1, -1) })
	c.OnShortcut(ui.Cmd, ui.KeyEqual, func() { p.setZoom(p.zoom*1.25, -1, -1) })
	c.OnShortcut(ui.Cmd, ui.KeyMinus, func() { p.setZoom(p.zoom/1.25, -1, -1) })

	box := ui.Box(c.Key("pin")).Absolute().Top(0).Left(0).Size(w, h).
		Cursor(p.cursor()).
		Draw(p.paint).
		HandleInput(p.input).
		ContextMenu(p.menu)
	if hover := box.Hovered(); hover != p.hovered {
		p.hovered = hover
		p.updateHover()
	}
}

func (p *pin) paint(pt *ui.Painter, r ui.Rect) {
	pt.Image(p.bmp, r, ui.FillBox)
	if p.hasSelection() {
		for _, b := range p.text.rects(p.anchor, p.focus) {
			pt.Fill(ui.Rect{X: r.X + float32(b.X)*r.W, Y: r.Y + float32(b.Y)*r.H, W: float32(b.W) * r.W, H: float32(b.H) * r.H},
				ui.RGBA(0x1E, 0x90, 0xFF, 0.3), 2)
		}
	}
	border := ui.RGBA(0, 0, 0, 0.25)
	if p.focused {
		border = accent
	}
	pt.Stroke(r, border, 0, 1)
	if now := pt.Now(); now.Before(p.hintUntil) {
		lbl := ui.Span{Text: p.hint, Size: 12, Weight: 500, Color: ui.RGB(255, 255, 255)}
		w, h := pt.MeasureText(0, lbl)
		box := ui.Rect{X: r.X + (r.W-w-12)/2, Y: r.Y + (r.H-h-6)/2, W: w + 12, H: h + 6}
		pt.Fill(box, ui.RGBA(0, 0, 0, 0.7), 4)
		pt.RichText(box.X+6, box.Y+3, 0, lbl)
		pt.After(p.hintUntil.Sub(now))
	}
}

func (p *pin) input(ev ui.InputEvent) bool {
	if p.ghost || p.hidden || p.mode != pinView {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false // the context menu
		}
		p.ptr = ui.Point{X: ev.X, Y: ev.Y}
		x, y := p.frac(p.ptr)
		onText := p.text.on(x, y)
		p.clearSelection()
		switch {
		case !onText && ev.Mods&ui.Cmd != 0:
			p.dragging, p.selecting = false, false
			p.cmdDragPending, p.cmdStart = true, p.ptr
			return true
		case onText && ev.Clicks >= 2:
			// A double click on text selects its line.
			c := p.text.caretAt(x, y)
			p.anchor, p.focus = caret{line: c.line}, p.text.lineEnd(c.line)
			p.selecting = false
			return true
		case ev.Clicks >= 2:
			if shouldDoubleClickClose(time.Now(), p.clearSelAt, p.nearText(x, y)) {
				p.close()
			}
			return true
		case onText:
			p.anchor = p.text.caretAt(x, y)
			p.focus, p.selecting = p.anchor, true
			return true
		}
		p.beginMove()
		return true
	case ui.InputPointerMove:
		p.ptr = ui.Point{X: ev.X, Y: ev.Y}
		if p.cmdDragPending && ev.Button == 0 {
			if distance(p.ptr, p.cmdStart) > 4 {
				p.cmdDragPending = false
				if err := p.dragPNG(); err != nil {
					p.a.fail("拖出图片失败", err)
				}
			}
			return true
		}
		if p.selecting && ev.Button == 0 {
			p.focus = p.text.caretAt(p.frac(p.ptr))
			return true
		}
		if p.dragging && ev.Button == 0 {
			p.move(ev.Mods)
		}
		return true
	case ui.InputPointerUp:
		p.cmdDragPending = false
		if p.selecting {
			p.selecting = false
			return ev.Button == 0
		}
		p.endMove(ev.Canceled)
		return ev.Button == 0
	case ui.InputScroll:
		dy := float64(ev.DY)
		if !ev.Precise {
			dy *= 4 // a wheel's notch
		}
		if ev.Mods&ui.Alt != 0 {
			p.setOpacity(p.opacity - dy/400)
		} else {
			p.setZoom(p.zoom*math.Exp(-dy/300), float64(ev.X), float64(ev.Y))
		}
		return true
	case ui.InputZoom:
		p.setZoom(p.zoom*float64(ev.Scale), float64(ev.X), float64(ev.Y))
		return true
	}
	return false
}

func (p *pin) menu(m *ui.Menu) {
	if p.hasSelection() {
		if m.Item("复制文字").Shortcut(ui.Cmd, ui.KeyC).Chosen() {
			p.copy()
		}
		if m.Item("复制图片").Chosen() {
			p.copyImage()
		}
	} else if m.Item("复制图片").Shortcut(ui.Cmd, ui.KeyC).Chosen() {
		p.copyImage()
	}
	switch {
	case !p.text.empty():
		if m.Item("复制全部文字").Chosen() {
			p.copyText(p.text.text(p.text.all()))
		}
		if m.Item("全选文字").Shortcut(ui.Cmd, ui.KeyA).Chosen() {
			p.selectAll()
		}
	case p.recognizing:
		m.Item("正在识别文字…").Disabled(true)
	}
	if m.Item("另存为…").Shortcut(ui.Cmd, ui.KeyS).Chosen() {
		p.save()
	}
	if m.Item("识别文字").Shortcut(ui.Cmd, ui.KeyO).Chosen() {
		p.recognize()
	}
	m.Separator()
	if m.Item("标注").Chosen() {
		p.enterAnnotate()
	}
	if m.Item("裁剪").Chosen() {
		p.enterCrop()
	}
	if m.Item("顺时针旋转 90°").Shortcut(0, ui.KeyR).Chosen() {
		p.rotate()
	}
	if m.Item("水平翻转").Shortcut(0, ui.KeyF).Chosen() {
		p.flip()
	}
	if m.Item("适应屏幕").Shortcut(ui.Cmd, ui.Key9).Chosen() {
		p.fitToScreen()
	}
	if m.Item("鼠标穿透").Shortcut(ui.Cmd, ui.KeyG).Chosen() {
		p.toggleGhost()
	}
	if m.Item("原始大小").Shortcut(ui.Cmd, ui.Key0).Disabled(p.zoom == 1).Chosen() {
		p.setZoom(1, -1, -1)
	}
	m.Submenu("不透明度", func(m *ui.Menu) {
		for _, v := range []float64{1, 0.8, 0.6, 0.4} {
			if m.Item(fmt.Sprintf("%.0f%%", v*100)).Radio(math.Abs(p.opacity-v) < 0.01).Chosen() {
				p.setOpacity(v)
			}
		}
	})
	m.Separator()
	if m.Item("关闭").Shortcut(0, ui.KeyEscape).Chosen() {
		p.close()
	}
	if m.Item("关闭所有贴图").Chosen() {
		p.a.closePins()
	}
}

// setZoom resizes the window to zoom times the image's size, keeping the
// point (x, y) of the window where it is, or the center for x < 0.
func (p *pin) setZoom(zoom, x, y float64) {
	zoom = math.Max(0.1, math.Min(zoom, 8))
	if math.Abs(zoom-1) < 0.02 {
		zoom = 1 // snap to the original size
	}
	if p.win != nil && mygo.App.IsReady() {
		b := p.win.Bounds()
		w, h := math.Max(8, p.w*zoom), math.Max(8, p.h*zoom)
		if x < 0 {
			x, y = float64(b.Width)/2, float64(b.Height)/2
		}
		kx, ky := w/float64(b.Width), h/float64(b.Height)
		p.win.SetBounds(mygo.Rectangle{
			X:      b.X + int(math.Round(x-x*kx)),
			Y:      b.Y + int(math.Round(y-y*ky)),
			Width:  int(math.Round(w)),
			Height: int(math.Round(h)),
		})
	}
	p.zoom = zoom
	p.syncToolbar()
	p.flash(fmt.Sprintf("%.0f%%", zoom*100))
}

func (p *pin) setOpacity(v float64) {
	p.opacity = math.Max(0.2, math.Min(v, 1))
	p.win.SetOpacity(p.opacity)
	p.flash(fmt.Sprintf("不透明度 %.0f%%", p.opacity*100))
}

func (p *pin) flash(s string) {
	p.hint, p.hintUntil = s, time.Now().Add(800*time.Millisecond)
	p.win.Invalidate()
}

// copy copies the selected text, or the image when none is selected.
func (p *pin) copy() {
	if p.hasSelection() {
		p.copyText(p.text.text(p.anchor, p.focus))
		return
	}
	p.copyImage()
}

func (p *pin) copyImage() {
	p.a.use(actCopy, p.img, mygo.Rectangle{})
	p.flash("已复制图片")
}

func (p *pin) copyText(s string) {
	mygo.Clipboard.WriteText(s)
	p.flash("已复制文字")
}

func (p *pin) hasSelection() bool { return p.text != nil && p.anchor != p.focus }

func (p *pin) selectAll() {
	if !p.text.empty() {
		p.anchor, p.focus = p.text.all()
	}
}

// frac is pt in fractions of the window, which shows the whole image.
func (p *pin) frac(pt ui.Point) (float64, float64) {
	if p.size.X <= 0 || p.size.Y <= 0 {
		return -1, -1
	}
	return float64(pt.X / p.size.X), float64(pt.Y / p.size.Y)
}

func (p *pin) cursor() ui.Cursor {
	if p.selecting || !p.dragging && p.text.on(p.frac(p.ptr)) {
		return ui.CursorText
	}
	return ui.CursorGrab
}

// recognizeText finds the text in the image in the background, for the
// pointer to select.
func (p *pin) recognizeText() {
	cfg := p.a.configSnapshot()
	if !cfg.PinSelectText {
		return
	}
	p.recognizing = true
	img, langs, gen := p.img, slices.Clone(cfg.OCRLanguages), p.ocrGen
	go func() {
		data, err := encodePNG(img, png.BestSpeed)
		var res ocr.Result
		if err == nil {
			res, err = p.a.recognizeImage(data, langs...)
		}
		p.win.Update(func() { p.finishRecognition(gen, res, err) })
	}()
}

func (p *pin) finishRecognition(gen uint64, res ocr.Result, err error) {
	if gen != p.ocrGen {
		return
	}
	p.recognizing = false
	if err != nil {
		if !errors.Is(err, ocr.ErrUnsupported) {
			log.Printf("贴图文字识别: %v", err)
		}
		return
	}
	p.text = newTextLayer(res)
	if !p.text.empty() && !p.dragging && p.mode == pinView && !p.hidden && !p.ghost {
		p.flash("可以直接选择文字")
	}
}

// Export uses the original logical width, independent of the current zoom.
func (p *pin) exportScale() float64 {
	if p.img == nil || p.w <= 0 {
		return 1
	}
	scale := float64(p.img.Rect.Dx()) / p.w
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return 1
	}
	return scale
}

func (p *pin) save() { p.a.useWith(actSave, p.img, mygo.Rectangle{}, false, p.exportScale()) }

func (p *pin) quickSave() { p.a.useWith(actQuickSave, p.img, mygo.Rectangle{}, false, p.exportScale()) }

func (p *pin) recognize() { p.a.use(actOCR, p.img, p.win.Bounds()) }

func (p *pin) close() {
	if p.win != nil && mygo.App.IsReady() {
		p.win.Close()
	}
}

func (p *pin) clearSelection() {
	if p.hasSelection() {
		p.clearSelAt = time.Now()
	}
	p.focus = p.anchor
}

func shouldDoubleClickClose(now, clearSelAt time.Time, nearTextGuard bool) bool {
	return !nearTextGuard && (clearSelAt.IsZero() || now.Sub(clearSelAt) >= 450*time.Millisecond)
}

func (p *pin) nearText(x, y float64) bool {
	if p.text.empty() || p.size.X <= 0 || p.size.Y <= 0 {
		return false
	}
	for _, l := range p.text.lines {
		b := l.Box
		mx, my := b.H*.2+6/float64(p.size.X), b.H*.2+6/float64(p.size.Y)
		if x >= b.X-mx && x <= b.X+b.W+mx && y >= b.Y-my && y <= b.Y+b.H+my {
			return true
		}
	}
	return false
}

func (p *pin) stopGestures() {
	p.selecting, p.dragging, p.cmdDragPending = false, false, false
	p.hovered = false
	if p.edit.grab != handleNone {
		p.edit.crop, p.edit.grab = p.edit.original, handleNone
	}
	if p.edit.canvas.busy() {
		p.edit.canvas.HandlePointer(ui.InputEvent{Kind: ui.InputPointerUp, Canceled: true})
	}
}

func (p *pin) toggleGhost() { p.setGhost(!p.ghost) }

func (p *pin) setGhost(on bool) {
	if p.ghost == on || p.mode != pinView {
		return
	}
	p.ghost = on
	p.stopGestures()
	p.hideToolbar()
	if p.win != nil && mygo.App.IsReady() {
		p.win.SetIgnoreMouseEvents(on)
		// Keep the user's opacity unchanged while applying a temporary override.
		if on {
			p.win.SetOpacity(.65)
		} else {
			p.win.SetOpacity(p.opacity)
		}
	}
	if p.win != nil {
		p.win.Invalidate()
	}
	if p.a != nil {
		p.a.rebuildTray()
	}
}

func (p *pin) dragPNG() error {
	path, err := prepareDragPNG(p.img, "InfiShot")
	if err != nil {
		return err
	}
	data, err := pinDragData(path)
	if err != nil {
		return err
	}
	return p.win.StartDataDrag(data, mygo.DragOptions{Operations: transfer.Copy, Preview: pinPreview(p.img)})
}

func pinDragData(path string) (transfer.Data, error) {
	file, err := transfer.FileData(path)
	if err != nil {
		return transfer.Data{}, err
	}
	uri, err := file.Read(transfer.FileList)
	if err != nil {
		return transfer.Data{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return transfer.Data{}, err
	}
	return transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.FileList, uri),
		transfer.Bytes(transfer.URIList, uri),
		transfer.Bytes(transfer.PNG, raw),
	)), nil
}

func pinPreview(img *image.RGBA) *image.RGBA {
	s := img.Rect.Size()
	k := 160 / float64(max(s.X, s.Y))
	if k >= 1 {
		return img
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(1, int(math.Round(float64(s.X)*k))), max(1, int(math.Round(float64(s.Y)*k)))))
	draw.ApproxBiLinear.Scale(dst, dst.Rect, img, img.Rect, draw.Src, nil)
	return dst
}

func rotateCW90(img *image.RGBA) *image.RGBA {
	b := img.Rect
	out := image.NewRGBA(image.Rect(0, 0, b.Dy(), b.Dx()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			out.SetRGBA(b.Dy()-1-y, x, img.RGBAAt(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

func flipHorizontal(img *image.RGBA) *image.RGBA {
	b := img.Rect
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			out.SetRGBA(b.Dx()-1-x, y, img.RGBAAt(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

func (p *pin) rotate() {
	b := p.win.Bounds()
	b.X += (b.Width - b.Height) / 2
	b.Y += (b.Height - b.Width) / 2
	b.Width, b.Height = b.Height, b.Width
	p.w, p.h = p.h, p.w
	p.applyEditedImage(rotateCW90(p.img))
	p.win.SetBounds(b)
	p.syncToolbar()
}

func (p *pin) flip() { p.applyEditedImage(flipHorizontal(p.img)) }

func fitPinBounds(b, area mygo.Rectangle) (mygo.Rectangle, float64) {
	k := min(1, float64(area.Width*85/100)/float64(b.Width), float64(area.Height*85/100)/float64(b.Height))
	b.Width, b.Height = max(1, int(math.Round(float64(b.Width)*k))), max(1, int(math.Round(float64(b.Height)*k)))
	b.X, b.Y = area.X+(area.Width-b.Width)/2, area.Y+(area.Height-b.Height)/2
	return b, k
}

func (p *pin) fitToScreen() {
	b := p.win.Bounds()
	target, k := fitPinBounds(b, mygo.Screen.DisplayMatching(b).WorkArea)
	p.zoom *= k
	p.win.SetBounds(target)
	p.syncToolbar()
}
