package main

import (
	"errors"
	"fmt"
	"image"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Infinity4B/infishot/internal/capture"
)

type displayCapture struct {
	display mygo.Display
	img     *image.RGBA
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
