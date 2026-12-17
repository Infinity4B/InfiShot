package main

import (
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type toastKind int

const (
	toastInfo toastKind = iota
	toastError
)

type toastReq struct {
	Text, Detail string
	Swatch       *ui.Color
	ActionLabel  string
	OnAction     func()
	Kind         toastKind
	Duration     time.Duration
}

type toastHUD struct {
	win         *mygo.Window
	req         toastReq
	timer       *time.Timer
	closed      bool
	avoidBounds func() mygo.Rectangle
}

func (a *app) toast(req toastReq) {
	if a.toastFn != nil {
		a.toastFn(req)
		return
	}
	if a.notifyFn != nil {
		a.notifyFn(req.Text, req.Detail)
		return
	}
	mygo.RunOnMain(func() { a.hud.show(req) })
}

func (r toastReq) bounds(area mygo.Rectangle) mygo.Rectangle {
	w := max(152, 32+max(14*utf8.RuneCountInString(r.Text), 12*utf8.RuneCountInString(r.Detail)))
	h := 46
	if r.Detail != "" {
		h = 62
	}
	if r.Swatch != nil {
		w += 40
	}
	if r.OnAction != nil {
		w += 44 + 14*utf8.RuneCountInString(r.ActionLabel)
	}
	w = min(w, 500, area.Width)
	return mygo.Rectangle{X: area.X + (area.Width-w)/2, Y: area.Y + max(0, area.Height-h-48), Width: w, Height: h}
}

func rectsOverlap(a, b mygo.Rectangle) bool {
	return a.Width > 0 && a.Height > 0 && b.Width > 0 && b.Height > 0 &&
		a.X < b.X+b.Width && a.X+a.Width > b.X &&
		a.Y < b.Y+b.Height && a.Y+a.Height > b.Y
}

// boundsAvoiding places the toast HUD while lifting it above an active Quick
// Access card on the same display so the two bottom floating panels never
// overlap or compete visually.
func (r toastReq) boundsAvoiding(area, avoid mygo.Rectangle) mygo.Rectangle {
	b := r.bounds(area)
	if avoid.Width <= 0 || avoid.Height <= 0 || !rectsOverlap(area, avoid) {
		return b
	}
	targetY := max(area.Y+16, avoid.Y-b.Height-12)
	if targetY < b.Y {
		b.Y = targetY
	}
	return b
}

func (n *toastHUD) currentAvoid() mygo.Rectangle {
	if n.avoidBounds == nil {
		return mygo.Rectangle{}
	}
	return n.avoidBounds()
}

func (n *toastHUD) reposition() {
	if n.closed || n.req.Text == "" || n.win == nil || n.win.IsDestroyed() {
		return
	}
	area := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint()).WorkArea
	n.win.SetBounds(n.req.boundsAvoiding(area, n.currentAvoid()))
}

func (n *toastHUD) show(req toastReq) {
	if n.closed {
		return
	}
	n.req = req
	area := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint()).WorkArea
	b := req.boundsAvoiding(area, n.currentAvoid())
	if n.win == nil || n.win.IsDestroyed() {
		n.win = mygo.NewWindow(mygo.WindowOptions{Title: "InfiShot", X: b.X, Y: b.Y, Width: b.Width, Height: b.Height,
			Panel: true, Frameless: true, AlwaysOnTop: true, Hidden: true, CornerRadius: 10,
			DisableResize: true, DisableMove: true, DisableMinimize: true, DisableMaximize: true, DisableFullScreen: true,
			BackgroundColor: "#1e1e1e", Content: ui.View(n.view)})
		placeFreely(n.win)
	}
	n.win.SetBounds(b)
	raisePin(n.win)
	n.win.SetIgnoreMouseEvents(req.OnAction == nil)
	n.win.Invalidate()
	n.win.ShowInactive()
	if n.timer != nil {
		n.timer.Stop()
	}
	d := req.Duration
	if d <= 0 {
		d = 2400 * time.Millisecond
		if req.OnAction != nil || req.Kind == toastError {
			d = 5 * time.Second
		}
	}
	var timer *time.Timer
	timer = time.AfterFunc(d, func() {
		mygo.RunOnMain(func() {
			if n.timer == timer {
				n.hide()
			}
		})
	})
	n.timer = timer
}

func (n *toastHUD) hide() {
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
	n.req = toastReq{}
	if n.win != nil && !n.win.IsDestroyed() {
		n.win.Hide()
	}
}

func (n *toastHUD) close() {
	n.closed = true
	n.hide()
	if n.win != nil && !n.win.IsDestroyed() {
		n.win.Close()
	}
}

func (n *toastHUD) view(c *ui.Context) {
	r := n.req
	fg := ui.RGB(255, 255, 255)
	if r.Kind == toastError {
		fg = ui.RGB(255, 153, 142)
	}
	ui.Row(c).Fill().PaddingX(14).Gap(10).AlignItems(ui.Center).Background(ui.RGB(30, 30, 30)).Children(func() {
		if r.Swatch != nil {
			ui.Box(c).Size(28, 28).Radius(6).Background(*r.Swatch).Border(1, ui.RGBA(255, 255, 255, 0.35))
		}
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, r.Text).FontSize(13).Bold().TextColor(fg).MaxLines(1)
			if r.Detail != "" {
				ui.Text(c, r.Detail).FontSize(11).TextColor(ui.RGB(210, 210, 210)).MaxLines(1)
			}
		})
		if r.OnAction != nil && ui.Button(c, r.ActionLabel).Clicked() {
			n.hide()
			r.OnAction()
		}
	})
}
