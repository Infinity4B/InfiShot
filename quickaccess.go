package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/HugoSmits86/nativewebp"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
)

const (
	quickAccessMaxThumbW    = 220 // DIPs
	quickAccessMaxThumbH    = 140 // DIPs
	quickAccessThumbScale   = 2   // @2x backing pixels => max 440x280px
	quickAccessMaxThumbPxW  = quickAccessMaxThumbW * quickAccessThumbScale
	quickAccessMaxThumbPxH  = quickAccessMaxThumbH * quickAccessThumbScale
	quickAccessCardW        = 256
	quickAccessCardH        = 206
	quickAccessMargin       = 16
	quickAccessTickInterval = 200 * time.Millisecond
)

type quickAccessReq struct {
	thumb     *ui.Bitmap
	thumbW    int
	thumbH    int
	imgW      int
	imgH      int
	scale     float64
	filePath  string
	historyID uint64
	histPath  string
	at        mygo.Rectangle
	seconds   int
}

type quickAccessTarget struct {
	filePath  string
	histPath  string
	historyID uint64
	scale     float64
	at        mygo.Rectangle
}

// quickAccessCard is a singleton, non-focus-stealing thumbnail card shown at
// the bottom-right corner of the active display after a capture completes.
//
// Memory invariant: it holds only a small scaled *ui.Bitmap (<= 220x140pt @2x)
// and on-disk path/history references—never a full-resolution *image.RGBA.
type quickAccessCard struct {
	a       *app
	win     *mygo.Window
	visible bool
	closed  bool
	bounds  mygo.Rectangle

	thumb      *ui.Bitmap
	thumbW     int
	thumbH     int
	imgW, imgH int
	scale      float64

	filePath  string
	historyID uint64
	histPath  string
	at        mygo.Rectangle

	total     time.Duration
	remaining time.Duration
	hovered   bool
	dragging  bool
	seq       uint64
	timer     *time.Timer

	// Headless / deterministic test hooks; nil/false in production.
	headless    bool
	onPin       func(quickAccessTarget)
	onAnnotate  func(quickAccessTarget)
	onOCR       func(quickAccessTarget)
	onReveal    func(quickAccessTarget)
	onClose     func()
	onDragStart func() transfer.Data
	onHide      func()
}

// makeQuickAccessThumb produces a freshly allocated thumbnail scaled
// proportionally to fit within 220x140pt @2x (440x280px), along with its
// display dimensions in DIPs (<= 220x140pt).
func makeQuickAccessThumb(img *image.RGBA) (thumb *image.RGBA, dispW, dispH int) {
	if img == nil || img.Bounds().Empty() {
		return nil, 0, 0
	}
	srcW, srcH := img.Bounds().Dx(), img.Bounds().Dy()
	pxScale := min(1.0, float64(quickAccessMaxThumbPxW)/float64(srcW), float64(quickAccessMaxThumbPxH)/float64(srcH))
	dstW := clampInt(int(math.Round(float64(srcW)*pxScale)), 1, quickAccessMaxThumbPxW)
	dstH := clampInt(int(math.Round(float64(srcH)*pxScale)), 1, quickAccessMaxThumbPxH)

	// Always allocate an independent small RGBA buffer so the caller's full-res
	// screenshot can be garbage-collected immediately.
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if dstW == srcW && dstH == srcH {
		draw.Draw(dst, dst.Rect, img, img.Bounds().Min, draw.Src)
	} else {
		draw.ApproxBiLinear.Scale(dst, dst.Rect, img, img.Bounds(), draw.Src, nil)
	}

	dispScale := min(1.0, float64(quickAccessMaxThumbW)/float64(dstW), float64(quickAccessMaxThumbH)/float64(dstH))
	dispW = clampInt(int(math.Round(float64(dstW)*dispScale)), 1, quickAccessMaxThumbW)
	dispH = clampInt(int(math.Round(float64(dstH)*dispScale)), 1, quickAccessMaxThumbH)
	return dst, dispW, dispH
}

func quickAccessBounds(area mygo.Rectangle) mygo.Rectangle {
	w := min(quickAccessCardW, area.Width)
	h := min(quickAccessCardH, area.Height)
	x := area.X + max(0, area.Width-w-quickAccessMargin)
	y := area.Y + max(0, area.Height-h-quickAccessMargin)
	return mygo.Rectangle{X: x, Y: y, Width: w, Height: h}
}

func (q *quickAccessCard) currentBounds() mygo.Rectangle {
	if q == nil || !q.visible {
		return mygo.Rectangle{}
	}
	return q.bounds
}

func (q *quickAccessCard) show(req quickAccessReq) {
	if q == nil || q.closed {
		return
	}
	q.stopTimer()
	q.seq++
	seq := q.seq

	secs := req.seconds
	if secs <= 0 {
		secs = 5
	}
	secs = clampInt(secs, 1, 60)

	// Replace thumbnail immediately so any previous bitmap can be GC'd.
	q.thumb = req.thumb
	q.thumbW = clampInt(req.thumbW, 1, quickAccessMaxThumbW)
	q.thumbH = clampInt(req.thumbH, 1, quickAccessMaxThumbH)
	q.imgW = req.imgW
	q.imgH = req.imgH
	q.scale = req.scale
	q.filePath = req.filePath
	q.historyID = req.historyID
	q.histPath = req.histPath
	q.at = req.at
	q.total = time.Duration(secs) * time.Second
	q.remaining = q.total
	q.dragging = false
	q.visible = true

	if !q.headless {
		area := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint()).WorkArea
		b := quickAccessBounds(area)
		q.bounds = b
		if q.win == nil || q.win.IsDestroyed() {
			q.win = mygo.NewWindow(mygo.WindowOptions{
				Title:             "InfiShot 快捷浮窗",
				X:                 b.X,
				Y:                 b.Y,
				Width:             b.Width,
				Height:            b.Height,
				Panel:             true,
				Frameless:         true,
				AlwaysOnTop:       true,
				Hidden:            true,
				CornerRadius:      12,
				DisableResize:     true,
				DisableMove:       true,
				DisableMinimize:   true,
				DisableMaximize:   true,
				DisableFullScreen: true,
				BackgroundColor:   "#1c1c1e",
				Content:           ui.View(q.view),
			})
			placeFreely(q.win)
		}
		q.win.SetBounds(b)
		raisePin(q.win)
		q.win.Invalidate()
		q.win.ShowInactive()
		if q.a != nil {
			q.a.hud.reposition()
		}
		q.scheduleTick(seq)
	}
}

func (q *quickAccessCard) scheduleTick(seq uint64) {
	q.stopTimer()
	q.timer = time.AfterFunc(quickAccessTickInterval, func() {
		mygo.RunOnMain(func() {
			q.tick(seq, quickAccessTickInterval)
		})
	})
}

func (q *quickAccessCard) tick(seq uint64, dt time.Duration) bool {
	if q == nil || !q.visible || q.seq != seq {
		return false
	}
	if q.hovered || q.dragging {
		if !q.headless {
			q.scheduleTick(seq)
		}
		return true
	}
	q.remaining -= dt
	if q.remaining <= 0 {
		q.hide()
		return false
	}
	if !q.headless {
		if q.win != nil && !q.win.IsDestroyed() {
			q.win.Invalidate()
		}
		q.scheduleTick(seq)
	}
	return true
}

func (q *quickAccessCard) setHovered(h bool) {
	if q == nil || q.hovered == h {
		return
	}
	q.hovered = h
}

func (q *quickAccessCard) setDragging(d bool) {
	if q == nil || q.dragging == d {
		return
	}
	q.dragging = d
}

func (q *quickAccessCard) hide() {
	if q == nil {
		return
	}
	q.seq++
	q.stopTimer()
	wasVisible := q.visible
	q.visible = false
	q.remaining = 0
	q.hovered = false
	q.dragging = false
	q.thumb = nil
	q.filePath = ""
	q.histPath = ""
	q.historyID = 0
	q.bounds = mygo.Rectangle{}
	if q.win != nil && !q.win.IsDestroyed() {
		q.win.Hide()
	}
	if wasVisible && q.onHide != nil {
		q.onHide()
	}
}

func (q *quickAccessCard) close() {
	if q == nil {
		return
	}
	q.closed = true
	q.hide()
	if q.win != nil && !q.win.IsDestroyed() {
		q.win.Close()
	}
}

func (q *quickAccessCard) stopTimer() {
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
}

func (q *quickAccessCard) target() quickAccessTarget {
	return quickAccessTarget{
		filePath:  q.filePath,
		histPath:  q.histPath,
		historyID: q.historyID,
		scale:     q.scale,
		at:        q.at,
	}
}

func (q *quickAccessCard) dragData() transfer.Data {
	if q.onDragStart != nil {
		q.setDragging(true)
		return q.onDragStart()
	}
	path := q.resolveDragPNGPath()
	if path == "" {
		return transfer.Data{}
	}
	data, err := transfer.FileData(path)
	if err != nil {
		return transfer.Data{}
	}
	q.setDragging(true)
	return data
}

func (q *quickAccessCard) resolveDragPNGPath() string {
	// 1. Reuse an already-saved PNG file directly.
	if q.filePath != "" && strings.EqualFold(filepath.Ext(q.filePath), ".png") && fileExists(q.filePath) {
		return q.filePath
	}
	// 2. Reuse the lossless PNG from history cache if present.
	if q.histPath != "" && fileExists(q.histPath) {
		return q.histPath
	}
	if q.a != nil && q.historyID != 0 {
		if p := q.a.historyPathByID(q.historyID); p != "" && fileExists(p) {
			q.histPath = p
			return p
		}
	}
	// 3. Fallback: decode saved non-PNG file on demand and materialize a temp PNG.
	if q.filePath != "" && fileExists(q.filePath) {
		if img, err := loadImageFileRGBA(q.filePath); err == nil {
			if p, err := prepareDragPNG(img, "InfiShot"); err == nil {
				return p
			}
		}
	}
	return ""
}

func (q *quickAccessCard) triggerPin() {
	t := q.target()
	q.hide()
	if q.onPin != nil {
		q.onPin(t)
		return
	}
	if q.a != nil {
		go q.a.quickAccessPin(t, false)
	}
}

func (q *quickAccessCard) triggerAnnotate() {
	t := q.target()
	q.hide()
	if q.onAnnotate != nil {
		q.onAnnotate(t)
		return
	}
	if q.a != nil {
		go q.a.quickAccessPin(t, true)
	}
}

func (q *quickAccessCard) triggerOCR() {
	t := q.target()
	q.hide()
	if q.onOCR != nil {
		q.onOCR(t)
		return
	}
	if q.a != nil {
		go q.a.quickAccessOCR(t)
	}
}

func (q *quickAccessCard) triggerReveal() {
	t := q.target()
	q.hide()
	if q.onReveal != nil {
		q.onReveal(t)
		return
	}
	if q.a != nil {
		go q.a.quickAccessReveal(t)
	}
}

func (q *quickAccessCard) triggerClose() {
	q.hide()
	if q.onClose != nil {
		q.onClose()
	}
}

func (q *quickAccessCard) view(c *ui.Context) {
	c.OnShortcut(0, ui.KeyEscape, q.triggerClose)

	root := ui.Column(c.Key("qa-root")).Fill().Padding(10).Gap(6).
		Background(ui.RGB(0x1C, 0x1C, 0x1E)).
		Border(1, ui.RGBA(255, 255, 255, 0.14))
	q.setHovered(root.Hovered())

	root.Children(func() {
		// Preview box with drag-out PNG support and sibling top-right close button.
		ui.Box(c.Key("qa-preview-wrap")).
			Width(quickAccessCardW - 20).Height(quickAccessMaxThumbH).
			Children(func() {
				preview := ui.Box(c.Key("qa-preview")).
					Fill().
					Radius(8).
					Background(ui.RGB(0x12, 0x12, 0x14)).
					Border(1, ui.RGBA(255, 255, 255, 0.08)).
					AlignItems(ui.Center).Justify(ui.Center).
					Cursor(ui.CursorGrab).
					Tooltip("拖拽图片到其他应用").
					DragDataFrom(q.dragData, transfer.DragOptions{
						Operations: transfer.Copy,
						Done:       func(transfer.Result) { q.setDragging(false) },
					})
				preview.Children(func() {
					if q.thumb != nil {
						w := float32(max(1, q.thumbW))
						h := float32(max(1, q.thumbH))
						ui.Image(c, q.thumb).Size(w, h)
					}
					if q.imgW > 0 && q.imgH > 0 {
						ui.Box(c).Absolute().Left(6).Bottom(6).PaddingX(6).PaddingY(2).Radius(4).
							Background(ui.RGBA(0, 0, 0, 0.62)).Children(func() {
							ui.Text(c, fmt.Sprintf("%d×%d", q.imgW, q.imgH)).
								FontSize(10).TextColor(ui.RGB(235, 235, 240))
						})
					}
				})
				closeBtn := ui.ButtonBase(c.Key("qa-close")).
					Absolute().Top(6).Right(6).
					Size(22, 22).Radius(11).
					AlignItems(ui.Center).Justify(ui.Center).
					Background(ui.RGBA(0, 0, 0, 0.58)).
					Label("关闭").Tooltip("关闭")
				if closeBtn.Hovered() {
					closeBtn.Background(ui.RGBA(255, 255, 255, 0.24))
				}
				closeBtn.Children(func() {
					ui.Icon(c, iconClose).Size(12, 12).TextColor(ui.RGB(255, 255, 255))
				})
				if closeBtn.Clicked() {
					q.triggerClose()
				}
			})

		// Slim countdown bar (pauses visually while hovered or dragging).
		frac := float32(0)
		if q.total > 0 && q.remaining > 0 {
			frac = float32(float64(q.remaining) / float64(q.total))
			if frac > 1 {
				frac = 1
			}
		}
		barColor := accent
		if q.hovered || q.dragging {
			barColor = ui.RGBA(255, 255, 255, 0.45)
		}
		ui.Box(c).Width(quickAccessCardW - 20).Height(3).Radius(2).
			Background(ui.RGBA(255, 255, 255, 0.12)).Children(func() {
			if frac > 0 {
				ui.Box(c).Width((quickAccessCardW - 20) * frac).Height(3).Radius(2).Background(barColor)
			}
		})

		// Action row.
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			q.actionButton(c, "qa-pin", "贴图", "贴图", q.triggerPin)
			q.actionButton(c, "qa-annotate", "标注", "再次标注", q.triggerAnnotate)
			q.actionButton(c, "qa-ocr", "OCR", "OCR", q.triggerOCR)
			q.actionButton(c, "qa-reveal", "访达", "在访达中显示", q.triggerReveal)
		})
	})
}

func (q *quickAccessCard) actionButton(c *ui.Context, key, text, label string, onClick func()) {
	b := ui.ButtonBase(c.Key(key)).
		Grow(1).Height(28).Radius(6).
		AlignItems(ui.Center).Justify(ui.Center).
		Background(ui.RGBA(255, 255, 255, 0.12)).
		Label(label).Tooltip(label)
	if b.Hovered() {
		b.Background(ui.RGBA(255, 255, 255, 0.22))
	}
	b.Children(func() {
		ui.Text(c, text).FontSize(12).TextColor(ui.RGB(245, 245, 247))
	})
	if b.Clicked() {
		onClick()
	}
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func loadImageFileRGBA(path string) (*image.RGBA, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var img image.Image
	if strings.EqualFold(filepath.Ext(path), ".webp") {
		img, err = nativewebp.Decode(bytes.NewReader(data))
	} else {
		img, _, err = image.Decode(bytes.NewReader(data))
		if err != nil {
			img, err = nativewebp.Decode(bytes.NewReader(data))
		}
	}
	if err != nil {
		return nil, err
	}
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba, nil
	}
	rgba := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(rgba, rgba.Rect, img, img.Bounds().Min, draw.Src)
	return rgba, nil
}

// historyPathByID returns the on-disk cached PNG path for a history entry ID.
func (a *app) historyPathByID(id uint64) string {
	if id == 0 {
		return ""
	}
	a.history.mu.Lock()
	defer a.history.mu.Unlock()
	for i := range a.history.count {
		e := a.history.at(i)
		if e.id == id {
			return e.path
		}
	}
	return ""
}

func (a *app) loadQuickAccessImage(t quickAccessTarget) (*image.RGBA, error) {
	candidates := []string{}
	if t.histPath != "" {
		candidates = append(candidates, t.histPath)
	}
	if t.historyID != 0 {
		if p := a.historyPathByID(t.historyID); p != "" && p != t.histPath {
			candidates = append(candidates, p)
		}
	}
	if t.filePath != "" {
		candidates = append(candidates, t.filePath)
	}
	var lastErr error
	for _, p := range candidates {
		if !fileExists(p) {
			continue
		}
		img, err := loadImageFileRGBA(p)
		if err == nil {
			return img, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("截图文件已不可用")
}

func (a *app) quickAccessPin(t quickAccessTarget, annotate bool) {
	img, err := a.loadQuickAccessImage(t)
	if err != nil {
		a.fail("贴图失败", err)
		return
	}
	a.onMain(func() {
		if a.hud.closed {
			return
		}
		at := t.at
		if at.Width <= 0 || at.Height <= 0 {
			at = imagePlacement(img, t.scale)
		}
		var p *pin
		if a.newPinFn != nil {
			p = a.newPinFn(img, at)
		} else {
			p = newPin(a, img, at)
		}
		if p == nil {
			return
		}
		a.pins = append(a.pins, p)
		if annotate {
			if a.enterAnnotateFn != nil {
				a.enterAnnotateFn(p)
			} else {
				p.enterAnnotate()
			}
		}
	})
}

func (a *app) quickAccessOCR(t quickAccessTarget) {
	img, err := a.loadQuickAccessImage(t)
	if err != nil {
		a.fail("文字识别失败", err)
		return
	}
	a.onMain(func() {
		if a.hud.closed {
			return
		}
		at := t.at
		if at.Width <= 0 || at.Height <= 0 {
			at = imagePlacement(img, t.scale)
		}
		a.startOCR(img, at, false)
	})
}

func (a *app) quickAccessReveal(t quickAccessTarget) {
	if t.filePath != "" && fileExists(t.filePath) {
		a.onMain(func() { mygo.Shell.ShowItemInFolder(t.filePath) })
		return
	}
	img, err := a.loadQuickAccessImage(t)
	if err != nil {
		a.fail("保存失败", err)
		return
	}
	cfg := a.configSnapshot()
	if cfg.ExportFormat == "" {
		cfg.ExportFormat = "png"
	}
	opt := exportOptions{
		Format:       cfg.ExportFormat,
		Quality:      cfg.ExportQuality,
		Downsample1x: cfg.Downsample1x,
		DisplayScale: t.scale,
	}
	size := opt.size(img.Rect.Size())
	name := renderFilename(cfg.FilenameTemplate, exportMeta{
		Time:   time.Now(),
		Width:  size.X,
		Height: size.Y,
		Seq:    1,
		Format: opt.Format,
	})
	data, ext, err := encodeImage(img, opt)
	if err != nil {
		a.fail("保存失败", err)
		return
	}
	path, err := writeExport(cfg.saveDir(), name, ext, "", data)
	if err != nil {
		a.fail("保存失败", err)
		return
	}
	a.onMain(func() {
		if a.hud.closed {
			return
		}
		mygo.Shell.ShowItemInFolder(path)
	})
}

// presentQuickAccess builds the small thumbnail off the UI thread (releasing
// the caller's full-res image reference immediately) and shows the card on the
// main thread when QuickAccessEnabled is on.
func (a *app) presentQuickAccess(img *image.RGBA, scale float64, at mygo.Rectangle, filePath string, historyID uint64) {
	cfg := a.configSnapshot()
	if !cfg.QuickAccessEnabled || img == nil || img.Bounds().Empty() {
		return
	}
	thumbImg, dispW, dispH := makeQuickAccessThumb(img)
	if thumbImg == nil {
		return
	}
	imgW, imgH := img.Bounds().Dx(), img.Bounds().Dy()
	histPath := a.historyPathByID(historyID)
	if filePath == "" && histPath == "" {
		// History is disabled (HistoryLimit == 0); materialize a temp PNG on
		// disk so Quick Access actions and drag-out work without keeping the
		// full-resolution image in memory.
		if p, err := prepareDragPNG(img, "InfiShot"); err == nil {
			histPath = p
		}
	}
	seconds := cfg.QuickAccessSeconds
	a.onMain(func() {
		if a.hud.closed || !a.configSnapshot().QuickAccessEnabled {
			return
		}
		if a.qa == nil {
			a.qa = &quickAccessCard{a: a}
		}
		bmp := ui.NewBitmap(thumbImg)
		thumbImg = nil
		a.qa.show(quickAccessReq{
			thumb:     bmp,
			thumbW:    dispW,
			thumbH:    dispH,
			imgW:      imgW,
			imgH:      imgH,
			scale:     scale,
			filePath:  filePath,
			historyID: historyID,
			histPath:  histPath,
			at:        at,
			seconds:   seconds,
		})
	})
}

func (a *app) hideQuickAccess() {
	if a.qa != nil {
		a.qa.hide()
	}
}

func (a *app) closeQuickAccess() {
	if a.qa != nil {
		a.qa.close()
	}
}
