package main

import (
	"errors"
	"fmt"
	"image"
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Infinity4B/infishot/internal/capture"
)

type displayCapture struct {
	display mygo.Display
	img     *image.RGBA
}

type lastSelection struct {
	displayBounds mygo.Rectangle
	sel           rect
	valid         bool
}

// displayAt returns the display containing p, falling back to the nearest valid
// display when p lies outside every display rectangle.
func displayAt(displays []mygo.Display, p mygo.Point) (mygo.Display, bool) {
	for _, d := range displays {
		b := d.Bounds
		if b.Width <= 0 || b.Height <= 0 {
			continue
		}
		if p.X >= b.X && p.X < b.X+b.Width && p.Y >= b.Y && p.Y < b.Y+b.Height {
			return d, true
		}
	}
	var best mygo.Display
	bestDist := math.Inf(1)
	found := false
	for _, d := range displays {
		b := d.Bounds
		if b.Width <= 0 || b.Height <= 0 {
			continue
		}
		cx := clampInt(p.X, b.X, b.X+b.Width-1)
		cy := clampInt(p.Y, b.Y, b.Y+b.Height-1)
		dx, dy := float64(p.X-cx), float64(p.Y-cy)
		dist := dx*dx + dy*dy
		if !found || dist < bestDist {
			best, bestDist, found = d, dist, true
		}
	}
	return best, found
}

// captureFullscreenDisplay snapshots only the display containing cursor.
func captureFullscreenDisplay(displays []mygo.Display, cursor mygo.Point, take func(capture.Rect) (*image.RGBA, error)) (displayCapture, error) {
	d, ok := displayAt(displays, cursor)
	if !ok {
		return displayCapture{}, errors.New("没有可截图的显示器")
	}
	b := d.Bounds
	img, err := take(capture.Rect{X: b.X, Y: b.Y, W: b.Width, H: b.Height})
	if err != nil {
		return displayCapture{}, fmt.Errorf("显示器 %v: %w", d.ID, err)
	}
	if img == nil || img.Bounds().Empty() {
		return displayCapture{}, errors.New("截屏结果为空")
	}
	return displayCapture{display: d, img: img}, nil
}

// displayScale returns the display's backing scale factor, falling back to the
// captured pixel-to-DIP ratio or 1 when ScaleFactor is unset.
func displayScale(d mygo.Display, img *image.RGBA) float64 {
	if d.ScaleFactor > 0 {
		return d.ScaleFactor
	}
	if img != nil && d.Bounds.Width > 0 && img.Bounds().Dx() > 0 {
		return float64(img.Bounds().Dx()) / float64(d.Bounds.Width)
	}
	return 1
}

// captureLastRegionFrom validates that the previously selected display is still
// online with matching bounds and that last.sel fits within it, then captures
// and crops the region. If validation fails, fallbackReason explains why the
// caller should fall back to an interactive capture.
func captureLastRegionFrom(last lastSelection, displays []mygo.Display, take func(capture.Rect) (*image.RGBA, error)) (shot *image.RGBA, at mygo.Rectangle, scale float64, fallbackReason string, err error) {
	if !last.valid {
		return nil, mygo.Rectangle{}, 0, "暂无上次选区记录", nil
	}
	var target mygo.Display
	matched := false
	for _, d := range displays {
		if d.Bounds == last.displayBounds && d.Bounds.Width > 0 && d.Bounds.Height > 0 {
			target = d
			matched = true
			break
		}
	}
	if !matched {
		return nil, mygo.Rectangle{}, 0, "上次选区所在显示器已断开或分辨率变更", nil
	}
	b := target.Bounds
	sel := last.sel
	if sel.W < minSelectionSize || sel.H < minSelectionSize ||
		sel.X < 0 || sel.Y < 0 ||
		sel.right() > float32(b.Width) || sel.bottom() > float32(b.Height) {
		return nil, mygo.Rectangle{}, 0, "上次选区超出当前显示器边界", nil
	}
	img, err := take(capture.Rect{X: b.X, Y: b.Y, W: b.Width, H: b.Height})
	if err != nil {
		return nil, mygo.Rectangle{}, 0, "", fmt.Errorf("显示器 %v: %w", target.ID, err)
	}
	if img == nil || img.Bounds().Empty() {
		return nil, mygo.Rectangle{}, 0, "", errors.New("截屏结果为空")
	}
	pixScale := float32(img.Bounds().Dx()) / float32(b.Width)
	cropRect := pixels(sel, pixScale, img.Bounds().Size())
	if cropRect.Empty() {
		return nil, mygo.Rectangle{}, 0, "上次选区超出当前画面像素范围", nil
	}
	shot = capture.Crop(img, cropRect)
	at = mygo.Rectangle{
		X:      b.X + int(sel.X),
		Y:      b.Y + int(sel.Y),
		Width:  max(1, int(sel.W)),
		Height: max(1, int(sel.H)),
	}
	return shot, at, displayScale(target, img), "", nil
}

// waitMenuClosed polls hasPopup at interval until it reports false or timeout
// elapses, avoiding a fixed 250ms sleep after clicking a tray menu item.
func waitMenuClosed(hasPopup func() bool, interval, timeout time.Duration) {
	if hasPopup == nil {
		return
	}
	if interval <= 0 {
		interval = 15 * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	for hasPopup() && time.Now().Before(deadline) {
		time.Sleep(interval)
	}
}

// Take every snapshot before opening any overlay, so none of the new
// windows appear in the capture. Mirrored displays share a desktop rect.
func captureDisplays(displays []mygo.Display, take func(capture.Rect) (*image.RGBA, error)) ([]displayCapture, error) {
	seen := make(map[mygo.Rectangle]bool, len(displays))
	var shots []displayCapture
	var errs []error
	for _, d := range displays {
		b := d.Bounds
		if b.Width <= 0 || b.Height <= 0 || seen[b] {
			continue
		}
		seen[b] = true
		img, err := take(capture.Rect{X: b.X, Y: b.Y, W: b.Width, H: b.Height})
		if err != nil {
			errs = append(errs, fmt.Errorf("显示器 %v: %w", d.ID, err))
			continue
		}
		shots = append(shots, displayCapture{display: d, img: img})
	}
	return shots, errors.Join(errs...)
}

// A single shortcut starts one session. All displays can accept the first
// press, but one window owns a gesture and a finished selection.
type captureSession struct {
	app      *app
	overlays []*overlay
	active   *overlay
}

func (s *captureSession) at(p mygo.Point) *overlay {
	for _, o := range s.overlays {
		b := o.display.Bounds
		if p.X >= b.X && p.X < b.X+b.Width && p.Y >= b.Y && p.Y < b.Y+b.Height {
			return o
		}
	}
	if s.active != nil {
		return s.active
	}
	if len(s.overlays) != 0 {
		return s.overlays[0]
	}
	return nil
}

func (s *captureSession) activate(o *overlay) bool {
	if o.done {
		return false
	}
	if s.active == o {
		return true
	}
	if s.active != nil && !s.active.idle() {
		return false
	}
	previous := s.active
	s.active = o
	if previous != nil && previous.win != nil {
		previous.win.Update(func() {})
	}
	if o.win != nil {
		o.win.Focus()
	}
	return true
}

func (s *captureSession) focus(p mygo.Point) {
	o := s.at(p)
	locked := s.active != nil && !s.active.idle()
	if locked {
		o = s.active
	}
	if o == nil {
		return
	}
	if len(s.overlays) > 1 && !locked {
		b := o.display.Bounds
		o.ptr = ui.Point{X: float32(p.X - b.X), Y: float32(p.Y - b.Y)}
		o.aim()
	}
	if s.active == o {
		if o.win != nil {
			o.win.Focus()
		}
		return
	}
	s.activate(o)
}

// Keep peers available on a canceled drag, but close them as soon as a
// selection exists. Editing and exporting then use the original single-
// display flow, including its coordinates and backing scale.
func (s *captureSession) selectDisplay(o *overlay) {
	previous := s.overlays
	s.overlays, s.active = []*overlay{o}, o
	for _, other := range previous {
		if other != o {
			other.closeWindow()
		}
	}
}

func (s *captureSession) windowClosed(o *overlay) {
	for _, current := range s.overlays {
		if current == o {
			s.close()
			return
		}
	}
}

func (s *captureSession) close() {
	previous := s.overlays
	s.overlays, s.active = nil, nil
	if s.app != nil && s.app.screenshot == s {
		s.app.screenshot = nil
	}
	for _, o := range previous {
		o.closeWindow()
	}
}
