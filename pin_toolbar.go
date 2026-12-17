package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// The same panel hosts the persistent editing controls in edit mode.
type pinToolbar struct {
	win              *mygo.Window
	hovered, visible bool
	timer            *time.Timer
	pointerUp        bool
	pressed          bool
	wasPressed       bool
	onInvalidate     func()
}

func toolbarBounds(b, area mygo.Rectangle, w, h int) mygo.Rectangle {
	const gap = 5
	x := clampInt(b.X+(b.Width-w)/2, area.X, area.X+area.Width-w)
	y := b.Y + b.Height + gap
	if y+h > area.Y+area.Height {
		y = b.Y - gap - h
		// A tall pin may still have space on either side.
		if y < area.Y {
			if b.X+b.Width+gap+w <= area.X+area.Width {
				x, y = b.X+b.Width+gap, area.Y
			} else if b.X-gap-w >= area.X {
				x, y = b.X-gap-w, area.Y
			}
		}
	}
	return mygo.Rectangle{X: x, Y: y, Width: w, Height: h}
}

func (p *pin) setLevel(level func(*mygo.Window)) {
	level(p.win)
	if p.bar != nil && p.bar.visible {
		level(p.bar.win)
	}
}

func (p *pin) restoreLevel() {
	if p.a != nil && p.a.saveOpen() {
		p.setLevel(lowerPin)
	} else {
		p.setLevel(raisePin)
	}
}

func (p *pin) workArea(b mygo.Rectangle) mygo.Rectangle {
	if p.a != nil && p.a.displaysFn != nil {
		var best mygo.Display
		bestArea := -1
		for _, d := range p.a.displaysFn() {
			r := d.Bounds
			w := min(r.X+r.Width, b.X+b.Width) - max(r.X, b.X)
			h := min(r.Y+r.Height, b.Y+b.Height) - max(r.Y, b.Y)
			if area := max(w, 0) * max(h, 0); area > bestArea {
				best, bestArea = d, area
			}
		}
		return best.WorkArea
	}
	return mygo.Screen.DisplayMatching(b).WorkArea
}

func (p *pin) barBounds() mygo.Rectangle {
	b := p.win.Bounds()
	area := p.workArea(b)
	w, h := 11*tbButton+8, tbButton+8
	switch p.mode {
	case pinCrop:
		w = 2*tbButton + 8
	case pinAnnotate:
		w, h = (len(toolKeys)+4)*tbButton+8, 2*tbButton+8
	}
	return toolbarBounds(b, area, min(w, area.Width), h)
}

func (p *pin) focusWindow() {
	if p.hidden || p.ghost || p.win == nil || p.win.IsDestroyed() {
		return
	}
	if p.a != nil && p.a.saveOpen() {
		return
	}
	if p.focusFn != nil {
		p.focusFn()
		return
	}
	if !mygo.App.IsReady() {
		return
	}
	p.win.Focus()
}

func (p *pin) returnFocusToPin() {
	if p.mode == pinAnnotate && p.edit.canvas.editing != nil {
		return
	}
	p.focusWindow()
}

func (p *pin) trackButtonPress(el ui.Element) {
	if p.bar != nil {
		if _, ok := el.PressedButton(); ok {
			p.bar.pressed = true
		}
	}
}

func (p *pin) syncToolbar() {
	if p.bar != nil && p.bar.visible && p.bar.win != nil && mygo.App.IsReady() {
		p.bar.win.SetBounds(p.barBounds())
	}
}

func (p *pin) showToolbar() {
	if p.hidden || p.ghost || p.win == nil || p.win.IsDestroyed() {
		return
	}
	if p.bar == nil || p.bar.win == nil || p.bar.win.IsDestroyed() {
		if !mygo.App.IsReady() {
			return
		}
		b := p.barBounds()
		p.bar = &pinToolbar{}
		p.bar.win = mygo.NewWindow(mygo.WindowOptions{
			Title: "InfiShot 贴图工具", X: b.X, Y: b.Y, Width: b.Width, Height: b.Height,
			Panel: true, Frameless: true, AlwaysOnTop: true, Hidden: true, CornerRadius: 8,
			DisableResize: true, DisableMove: true, DisableMinimize: true, DisableMaximize: true, DisableFullScreen: true,
			Content: ui.View(p.toolbarView),
		})
		placeFreely(p.bar.win)
		nonActivatingToolbar(p.bar.win)
	}
	bar := p.bar
	if bar.visible {
		return
	}
	bar.visible = true
	if !mygo.App.IsReady() {
		return
	}
	p.syncToolbar()
	if p.a != nil && p.a.saveOpen() {
		lowerPin(bar.win)
	} else {
		raisePin(bar.win)
	}
	bar.win.Invalidate()
	bar.win.ShowInactive()
}

func (p *pin) hideToolbar() {
	b := p.bar
	if b == nil {
		return
	}
	b.stopTimer()
	b.hovered = false
	b.pointerUp, b.pressed, b.wasPressed = false, false, false
	if b.visible {
		b.visible = false
		if b.win != nil && mygo.App.IsReady() {
			b.win.Hide()
		}
	}
}

func (b *pinToolbar) stopTimer() {
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
}

func (p *pin) updateHover() {
	if p.mode != pinView || p.hidden || p.ghost {
		return
	}
	b := p.bar
	if b != nil {
		b.stopTimer()
	}
	if p.hovered || p.dragging || b != nil && b.hovered {
		p.showToolbar()
	} else if b != nil && b.visible {
		var timer *time.Timer
		timer = time.AfterFunc(220*time.Millisecond, func() {
			mygo.RunOnMain(func() {
				if p.bar == b && b.timer == timer {
					p.hideToolbar()
				}
			})
		})
		b.timer = timer
	}
}

func (p *pin) gripInput(ev ui.InputEvent) bool {
	if p.mode != pinView || p.hidden || p.ghost || ev.Button != 0 {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		p.beginMove()
	case ui.InputPointerMove:
		if p.dragging {
			p.move(ev.Mods)
		}
	case ui.InputPointerUp:
		p.endMove(ev.Canceled)
		if p.bar != nil {
			p.bar.pointerUp = false
			p.bar.wasPressed = false
		}
		p.returnFocusToPin()
	default:
		return false
	}
	return true
}

func (p *pin) toolbarView(c *ui.Context) {
	w, h := c.Size()
	if p.bar != nil {
		p.bar.pressed = false
	}
	root := ui.Column(c.Key("pinToolbar")).Size(w, h).Padding(4).Background(c.Theme().Background).AlignItems(ui.Center).
		ObserveInput(func(ev ui.InputEvent) {
			if ev.Kind == ui.InputPointerUp && p.bar != nil {
				p.bar.pointerUp = true
			}
		})
	p.trackButtonPress(root)
	if hover := root.Hovered(); p.bar.visible && hover != p.bar.hovered {
		p.bar.hovered = hover
		p.updateHover()
	}
	var run func()
	skipFocus := false
	root.Children(func() {
		if p.mode != pinView {
			run = p.editControls(c, w-8)
			return
		}
		layout := toolbarLayout{buttonWidth: (w - 8) / 11}
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("grip")).Size(layout.buttonWidth, tbButton).Cursor(ui.CursorGrab).Tooltip("拖动贴图 (⌥ 暂停吸附)").HandleInput(p.gripInput).
				Children(func() { ui.Icon(c, iconPinGrip).Size(18, 18).Absolute().Top(7).Left(7).TextColor(c.Theme().TextMuted) })
			for _, action := range []struct {
				tip       string
				icon      *ui.SVG
				fn        func()
				skipFocus bool
			}{
				{"标注", iconPen, p.enterAnnotate, false},
				{"裁剪", iconPinCrop, p.enterCrop, false},
				{"识别文字", iconOCR, func() {
					var bounds mygo.Rectangle
					if p.win != nil && mygo.App.IsReady() {
						bounds = p.win.Bounds()
					}
					p.a.presentOCRWindow(p.img, bounds, nil)
				}, true},
				{"复制图片", iconPinCopy, p.copyImage, false},
				{"快速保存", iconSave, p.quickSave, false},
				{"顺时针旋转 (R)", iconPinRotate, p.rotate, false},
				{"水平翻转 (F)", iconPinFlip, p.flip, false},
				{"适应屏幕 (⌘9)", iconPinFit, p.fitToScreen, false},
				{"鼠标穿透 (⌘G) · 从托盘恢复", iconPinGhost, p.toggleGhost, true},
				{"关闭", iconClose, p.close, true},
			} {
				el, clicked := layout.iconButtonEl(c, action.tip, action.icon, action.tip, false, false)
				p.trackButtonPress(el)
				if clicked {
					run = action.fn
					skipFocus = action.skipFocus
				}
			}
		})
	})
	released := false
	if p.bar != nil {
		released = p.bar.pointerUp || (p.bar.wasPressed && !p.bar.pressed)
		p.bar.pointerUp = false
		p.bar.wasPressed = p.bar.pressed
	}
	if run != nil && p.bar.visible && !p.hidden && !p.ghost {
		run()
		if p.mode != pinView {
			p.invalidateToolbar()
			if p.win != nil {
				p.win.Invalidate()
			}
		}
		if !skipFocus {
			p.returnFocusToPin()
		}
		return
	}
	if released && p.bar.visible && !p.hidden && !p.ghost && !p.dragging {
		p.returnFocusToPin()
	}
}

func (p *pin) editControls(c *ui.Context, w float32) func() {
	a := &p.edit.canvas
	var run func()
	count := 2
	if p.mode == pinAnnotate {
		count += len(toolKeys) + 2
	}
	layout := toolbarLayout{buttonWidth: w / float32(count)}
	ui.Row(c).AlignItems(ui.Center).Children(func() {
		if p.mode == pinAnnotate {
			for _, tk := range toolKeys {
				el, clicked := layout.iconButtonEl(c, tk.name, tk.icon, tk.tip, a.tool == tk.tool, a.busy())
				p.trackButtonPress(el)
				if clicked {
					run = func() { a.pick(tk.tool) }
				}
			}
			el, clicked := layout.iconButtonEl(c, "undo", iconUndo, "撤销 (⌘Z)", false, !a.stack.canUndo() && a.editing == nil)
			p.trackButtonPress(el)
			if clicked {
				run = a.undo
			}
			el, clicked = layout.iconButtonEl(c, "redo", iconRedo, "重做 (⇧⌘Z)", false, !a.stack.canRedo() || a.editing != nil)
			p.trackButtonPress(el)
			if clicked {
				run = a.redo
			}
		}
		el, clicked := layout.iconButtonEl(c, "cancel", iconClose, "取消 (Esc)", false, false)
		p.trackButtonPress(el)
		if clicked {
			run = p.leaveEdit
		}
		el, clicked = layout.iconButtonEl(c, "done", iconDone, "完成 (Enter)", true, p.mode == pinCrop && p.edit.crop.empty())
		p.trackButtonPress(el)
		if clicked {
			run = p.confirmEdit
		}
	})
	if p.mode == pinAnnotate {
		ui.Row(c).Height(tbButton).AlignItems(ui.Center).Gap(4).Children(func() {
			for i, col := range palette {
				b := ui.ButtonBase(c.Key(fmt.Sprint("color", i))).Size(24, 24).Radius(12).Label(fmt.Sprintf("颜色 %d", i+1))
				if a.color == i {
					b.Border(2, accent)
				}
				b.Children(func() { ui.Box(c).Size(16, 16).Radius(8).Background(col).Border(1, c.Theme().Border) })
				p.trackButtonPress(b)
				if b.Clicked() {
					run = func() { a.style(i, a.strokeWidth, a.capsule) }
				}
			}
			ui.Box(c).Size(1, 18).Background(c.Theme().Border)
			for i, d := range []float32{4, 7, 11} {
				b := ui.ButtonBase(c.Key(fmt.Sprint("width", i))).Size(26, 26).Radius(6).Label([]string{"细", "中", "粗"}[i])
				if a.strokeWidth == i {
					b.Background(c.Theme().SurfacePressed)
				}
				b.Children(func() { ui.Box(c).Size(d, d).Radius(d / 2).Background(c.Theme().Text) })
				p.trackButtonPress(b)
				if b.Clicked() {
					run = func() { a.style(a.color, i, a.capsule) }
				}
			}
			if a.activeTool() == toolText {
				b := ui.ButtonBase(c.Key("capsule")).Size(76, 26).Radius(6).Label("胶囊背景")
				if a.capsule {
					b.Background(c.Theme().SurfacePressed)
				}
				b.Children(func() { ui.Text(c, "胶囊背景").FontSize(12) })
				p.trackButtonPress(b)
				if b.Clicked() {
					run = func() { a.style(a.color, a.strokeWidth, !a.capsule) }
				}
			}
		})
	}
	return run
}
