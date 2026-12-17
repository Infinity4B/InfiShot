package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Infinity4B/infishot/internal/ocr"
)

const (
	ocrDisplayAuto         = "auto"
	ocrDisplayAlwaysSilent = "always_silent"
	ocrDisplayAlwaysPopup  = "always_popup"

	// Thresholds for "auto" silent OCR: compact regions (~300×150 DIPs at 2×
	// Retina) start silently in the background, and stay silent when the
	// recognized text fits within 3 lines and 160 runes; longer text
	// automatically falls back to opening ocrWindow with the result prefilled.
	silentOCRMaxAreaPx = 600 * 300
	silentOCRMaxLines  = 3
	silentOCRMaxRunes  = 160
	ocrPreviewRunes    = 40
)

func normalizeOCRDisplayMode(mode string) string {
	switch mode {
	case ocrDisplayAlwaysSilent, ocrDisplayAlwaysPopup, ocrDisplayAuto:
		return mode
	default:
		return ocrDisplayAuto
	}
}

func isSmallOCRArea(selPx image.Rectangle) bool {
	w, h := selPx.Dx(), selPx.Dy()
	if w <= 0 || h <= 0 {
		return false
	}
	return int64(w)*int64(h) <= silentOCRMaxAreaPx
}

func isShortOCRResult(res ocr.Result) bool {
	text := strings.TrimSpace(res.Text())
	if text == "" {
		return true
	}
	lines := len(ocr.Rows(res.Lines))
	if n := strings.Count(text, "\n") + 1; n > lines {
		lines = n
	}
	return lines <= silentOCRMaxLines && utf8.RuneCountInString(text) <= silentOCRMaxRunes
}

// shouldSilentOCR decides whether OCR should run/complete silently without
// opening ocrWindow.
//
// In "auto" mode: before OCR finishes (len(res.Lines) == 0), it uses selPx's
// pixel area to decide whether to start silently in the background; once OCR
// returns lines, it checks whether the text fits within the short-text limits
// (<= 3 lines and <= 160 runes), falling back to popup when longer.
// When invert is true (Option/Alt held at trigger), the decision is inverted.
func shouldSilentOCR(mode string, invert bool, selPx image.Rectangle, res ocr.Result) bool {
	var silent bool
	switch normalizeOCRDisplayMode(mode) {
	case ocrDisplayAlwaysSilent:
		silent = true
	case ocrDisplayAlwaysPopup:
		silent = false
	default:
		if len(res.Lines) == 0 {
			silent = isSmallOCRArea(selPx)
		} else {
			silent = isShortOCRResult(res)
		}
	}
	if invert {
		return !silent
	}
	return silent
}

// ocrPreview condenses recognized text into a single-line snippet of at most
// maxRunes runes for lightweight copy notifications.
func ocrPreview(text string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	if maxRunes <= 0 || utf8.RuneCountInString(collapsed) <= maxRunes {
		return collapsed
	}
	runes := []rune(collapsed)
	return string(runes[:maxRunes]) + "…"
}

type ocrOutcome struct {
	res     ocr.Result
	err     error
	elapsed time.Duration
}

func encodeOCRImage(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (a *app) recognizeImage(data []byte, langs ...string) (ocr.Result, error) {
	if a.ocrRecognize != nil {
		return a.ocrRecognize(data, langs...)
	}
	return ocr.Recognize(data, langs...)
}

func (a *app) presentOCRWindow(img *image.RGBA, near mygo.Rectangle, prefilled *ocrOutcome) {
	if a.openOCR != nil {
		a.openOCR(img, near, prefilled)
		return
	}
	if prefilled != nil {
		a.ocrs = append(a.ocrs, newOCRWindowWithResult(a, img, near, prefilled.res, prefilled.err, prefilled.elapsed))
		return
	}
	a.ocrs = append(a.ocrs, newOCRWindow(a, img, near))
}

// startOCR runs OCR according to the current OCRDisplayMode and whether Option
// was held (invert). Small/silent triggers run in the background without
// opening a window; larger/popup triggers open ocrWindow immediately.
func (a *app) startOCR(img *image.RGBA, near mygo.Rectangle, invert bool) {
	cfg := a.configSnapshot()
	if !shouldSilentOCR(cfg.OCRDisplayMode, invert, img.Bounds(), ocr.Result{}) {
		a.presentOCRWindow(img, near, nil)
		return
	}
	go a.runSilentOCR(img, near, invert)
}

func (a *app) runSilentOCR(img *image.RGBA, near mygo.Rectangle, invert bool) {
	start := time.Now()
	langs := slices.Clone(a.configSnapshot().OCRLanguages)
	data, err := encodeOCRImage(img)
	var res ocr.Result
	if err == nil {
		res, err = a.recognizeImage(data, langs...)
	}
	a.finishSilentOCR(img, near, invert, res, err, time.Since(start))
}

func (a *app) finishSilentOCR(img *image.RGBA, near mygo.Rectangle, invert bool, res ocr.Result, err error, elapsed time.Duration) {
	if err != nil {
		a.notify("文字识别失败", err.Error())
		return
	}
	text := res.Text()
	if len(res.Lines) == 0 || strings.TrimSpace(text) == "" {
		a.notify("文字识别", "没有识别到文字")
		return
	}
	// In auto mode (without explicit Option inversion), unexpectedly long text
	// inside a small selection automatically falls back to ocrWindow with the
	// already-recognized text prefilled (no duplicate OCR).
	mode := a.configSnapshot().OCRDisplayMode
	if normalizeOCRDisplayMode(mode) == ocrDisplayAuto && !invert && !shouldSilentOCR(mode, invert, img.Bounds(), res) {
		outcome := &ocrOutcome{res: res, elapsed: elapsed}
		if a.openOCR != nil {
			a.openOCR(img, near, outcome)
		} else {
			mygo.RunOnMain(func() { a.presentOCRWindow(img, near, outcome) })
		}
		return
	}
	a.writeClipboardText(text)
	a.notify("已复制识别文字", ocrPreview(text, ocrPreviewRunes))
}

// ocrWindow shows the text recognized in an image, editable, to copy.
type ocrWindow struct {
	a      *app
	win    *mygo.Window
	thumb  *ui.Bitmap
	text   string
	status string
	busy   bool
	failed bool
}

func openOCRWindow(a *app, img *image.RGBA, near mygo.Rectangle, busy bool) *ocrWindow {
	o := &ocrWindow{a: a, thumb: ui.NewBitmap(img), busy: busy}
	if busy {
		o.status = "正在识别…"
	}
	const w, h = 520, 400
	opts := mygo.WindowOptions{
		Title:     "文字识别 - InfiShot",
		Width:     w,
		Height:    h,
		MinWidth:  360,
		MinHeight: 260,
		Content:   ui.View(o.view),
	}
	// Beside what was recognized when there is room, else centered.
	if near.Width > 0 {
		area := mygo.Screen.DisplayMatching(near).WorkArea
		x, y := near.X+near.Width+12, near.Y
		if x+w > area.X+area.Width {
			x = near.X - w - 12
		}
		if x >= area.X {
			opts.X = x
			opts.Y = max(area.Y, min(y, area.Y+area.Height-h))
		}
	}
	o.win = mygo.NewWindow(opts)
	o.win.OnClosed(func() { a.removeOCR(o) })
	mygo.App.Focus() // an accessory app gives its windows the keyboard only when active
	o.win.Focus()
	return o
}

func newOCRWindow(a *app, img *image.RGBA, near mygo.Rectangle) *ocrWindow {
	o := openOCRWindow(a, img, near, true)

	langs := slices.Clone(a.configSnapshot().OCRLanguages)
	go func() {
		start := time.Now()
		data, err := encodeOCRImage(img)
		var res ocr.Result
		if err == nil {
			res, err = a.recognizeImage(data, langs...)
		}
		elapsed := time.Since(start)
		o.win.Update(func() { o.done(res, err, elapsed) })
	}()
	go func() {
		// The first recognition after installing or updating the app
		// loads and compiles the system's model, which takes a while;
		// later ones take a fraction of a second.
		time.Sleep(2 * time.Second)
		o.win.Update(func() {
			if o.busy {
				o.status = "首次识别需要加载系统模型，可能需要十几秒…"
			}
		})
	}()
	return o
}

func newOCRWindowWithResult(a *app, img *image.RGBA, near mygo.Rectangle, res ocr.Result, err error, elapsed time.Duration) *ocrWindow {
	o := openOCRWindow(a, img, near, false)
	o.done(res, err, elapsed)
	o.win.Invalidate()
	return o
}

func (o *ocrWindow) done(res ocr.Result, err error, elapsed time.Duration) {
	o.busy = false
	switch {
	case err != nil:
		o.failed = true
		o.status = err.Error()
	case len(res.Lines) == 0:
		o.status = "没有识别到文字"
	default:
		o.text = res.Text()
		o.status = fmt.Sprintf("识别到 %d 行，用时 %s", len(res.Lines), elapsed.Round(10*time.Millisecond))
		if o.a.configSnapshot().OCRAutoCopy {
			o.a.writeClipboardText(o.text)
			o.status += "，已复制"
		}
	}
}

func (o *ocrWindow) view(c *ui.Context) {
	c.OnShortcut(0, ui.KeyEscape, o.win.Close)
	c.OnShortcut(ui.Cmd, ui.KeyW, o.win.Close)
	t := c.Theme()
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		ui.Row(c).Gap(12).Height(56).Children(func() {
			ui.Image(c, o.thumb).Size(96, 56).Fit(ui.Contain).Radius(4)
			ui.Column(c).Grow(1).Gap(4).Children(func() {
				ui.Text(c, "文字识别").FontSize(16).Bold()
				status := ui.Text(c, o.status).FontSize(12)
				if o.failed {
					status.TextColor(ui.RGB(0xE5, 0x48, 0x4D))
				} else {
					status.TextColor(t.TextMuted)
				}
			})
			if o.busy {
				ui.Spinner(c)
			}
		})
		ui.TextArea(c.Key("text"), &o.text).Grow(1).Label("识别结果").
			Placeholder("识别出的文字会显示在这里，可直接编辑").ReadOnly(o.busy)
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, "Esc 关闭").FontSize(11).TextColor(t.TextMuted)
			ui.Spacer(c)
			if ui.Button(c, "关闭").Clicked() {
				o.win.Close()
			}
			if ui.PrimaryButton(c, "复制全部").Disabled(o.text == "").Clicked() {
				o.a.writeClipboardText(o.text)
				o.status = "已复制到剪贴板"
			}
		})
	})
}

// noticeHUD is a lightweight, permission-free, non-focus-stealing panel used
// by app.notify until the full Toast HUD lands.
type noticeHUD struct {
	win   *mygo.Window
	title string
	body  string
	seq   uint64
	timer *time.Timer
}

func (a *app) showNotice(title, body string) {
	if a.notice == nil {
		a.notice = &noticeHUD{}
	}
	n := a.notice
	n.title, n.body = title, body
	n.seq++
	seq := n.seq

	const (
		w, h     = 340, 62
		marginB  = 48
		duration = 2400 * time.Millisecond
	)
	area := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint()).WorkArea
	bounds := mygo.Rectangle{
		X:      area.X + (area.Width-w)/2,
		Y:      area.Y + area.Height - h - marginB,
		Width:  w,
		Height: h,
	}
	if n.win == nil || n.win.IsDestroyed() {
		n.win = mygo.NewWindow(mygo.WindowOptions{
			Title:             "InfiShot",
			X:                 bounds.X,
			Y:                 bounds.Y,
			Width:             bounds.Width,
			Height:            bounds.Height,
			Hidden:            true,
			Frameless:         true,
			Panel:             true,
			AlwaysOnTop:       true,
			DisableResize:     true,
			DisableMove:       true,
			DisableMinimize:   true,
			DisableMaximize:   true,
			DisableFullScreen: true,
			CornerRadius:      10,
			BackgroundColor:   "#1e1e1e",
			Content:           ui.View(n.view),
		})
		placeFreely(n.win)
		n.win.SetIgnoreMouseEvents(true)
	}
	n.win.SetBounds(bounds)
	raisePin(n.win)
	n.win.Invalidate()
	n.win.ShowInactive()

	if n.timer != nil {
		n.timer.Stop()
	}
	n.timer = time.AfterFunc(duration, func() {
		mygo.RunOnMain(func() {
			if n.seq == seq && n.win != nil && !n.win.IsDestroyed() {
				n.win.Hide()
			}
		})
	})
}

func (n *noticeHUD) view(c *ui.Context) {
	ui.Column(c).Fill().PaddingX(14).PaddingY(10).Gap(2).Justify(ui.Center).
		Background(ui.RGB(0x1E, 0x1E, 0x1E)).Children(func() {
		ui.Text(c, n.title).FontSize(13).Bold().TextColor(ui.RGB(255, 255, 255))
		if n.body != "" {
			ui.Text(c, n.body).FontSize(11).TextColor(ui.RGB(0xC8, 0xC8, 0xC8)).MaxLines(1)
		}
	})
}

func (n *noticeHUD) close() {
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
	if n.win != nil && !n.win.IsDestroyed() {
		n.win.Close()
	}
}
