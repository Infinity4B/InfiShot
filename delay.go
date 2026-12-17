package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const delayHideGrace = 50 * time.Millisecond

// delayBadge displays a compact, non-focus-stealing countdown HUD while
// waiting to freeze the screen for a delayed capture.
type delayBadge struct {
	a         *app
	win       *mygo.Window
	remaining int
	running   bool
	seq       uint64
	timer     *time.Timer
	onCapture func()
}

func (d *delayBadge) active() bool {
	return d != nil && d.running
}

func (d *delayBadge) start(seconds int, onCapture func()) {
	seconds = clampInt(seconds, 1, 60)
	d.stopTimer()
	d.seq++
	seq := d.seq
	d.remaining = seconds
	d.running = true
	d.onCapture = onCapture

	const (
		w       = 196
		h       = 60
		marginT = 28
	)
	area := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint()).WorkArea
	bounds := mygo.Rectangle{
		X:      area.X + (area.Width-w)/2,
		Y:      area.Y + marginT,
		Width:  w,
		Height: h,
	}
	if d.win == nil || d.win.IsDestroyed() {
		d.win = mygo.NewWindow(mygo.WindowOptions{
			Title:             "InfiShot 延时截图",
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
			CornerRadius:      14,
			BackgroundColor:   "#1c1c1e",
			Content:           ui.View(d.view),
		})
		placeFreely(d.win)
	}
	d.win.SetBounds(bounds)
	raisePin(d.win)
	d.win.Invalidate()
	d.win.ShowInactive()
	d.scheduleTick(seq)
}

func (d *delayBadge) scheduleTick(seq uint64) {
	d.stopTimer()
	d.timer = time.AfterFunc(time.Second, func() {
		mygo.RunOnMain(func() { d.tick(seq) })
	})
}

func (d *delayBadge) tick(seq uint64) {
	if !d.running || d.seq != seq {
		return
	}
	d.remaining--
	if d.remaining > 0 {
		if d.win != nil && !d.win.IsDestroyed() {
			d.win.Invalidate()
		}
		d.scheduleTick(seq)
		return
	}
	d.running = false
	d.stopTimer()
	if d.win != nil && !d.win.IsDestroyed() {
		d.win.Hide()
	}
	if d.a != nil {
		d.a.hud.hide()
	}
	cb := d.onCapture
	d.onCapture = nil
	if cb == nil {
		return
	}
	// Allow the compositor to drop the hidden countdown panel before taking
	// snapshots so the badge never appears in the captured image.
	d.timer = time.AfterFunc(delayHideGrace, func() {
		mygo.RunOnMain(func() {
			if d.seq == seq {
				cb()
			}
		})
	})
}

func (d *delayBadge) cancel() bool {
	if d == nil {
		return false
	}
	wasRunning := d.running
	d.seq++
	d.running = false
	d.remaining = 0
	d.onCapture = nil
	d.stopTimer()
	if d.win != nil && !d.win.IsDestroyed() {
		d.win.Hide()
	}
	return wasRunning
}

func (d *delayBadge) close() {
	d.cancel()
	if d != nil && d.win != nil && !d.win.IsDestroyed() {
		d.win.Close()
	}
}

func (d *delayBadge) stopTimer() {
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
}

func (d *delayBadge) view(c *ui.Context) {
	c.OnShortcut(0, ui.KeyEscape, func() { d.cancel() })
	ui.Row(c).Fill().PaddingX(16).PaddingY(10).Gap(12).AlignItems(ui.Center).
		Background(ui.RGB(0x1C, 0x1C, 0x1E)).Children(func() {
		ui.Text(c, fmt.Sprintf("%d", max(0, d.remaining))).
			FontSize(26).Bold().TextColor(accent)
		ui.Column(c).Grow(1).Gap(1).Children(func() {
			ui.Text(c, "延时截图").FontSize(12).Bold().TextColor(ui.RGB(255, 255, 255))
			ui.Text(c, "秒后冻结屏幕").FontSize(11).TextColor(ui.RGB(0xA8, 0xA8, 0xB0))
		})
		b := ui.ButtonBase(c.Key("cancel-delay")).PaddingX(10).PaddingY(5).Radius(7).
			Background(ui.RGBA(255, 255, 255, 0.14)).Label("取消")
		if b.Hovered() {
			b.Background(ui.RGBA(255, 255, 255, 0.24))
		}
		b.Children(func() {
			ui.Text(c, "取消").FontSize(12).TextColor(ui.RGB(255, 255, 255))
		})
		if b.Clicked() {
			d.cancel()
		}
	})
}
