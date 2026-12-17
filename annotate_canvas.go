package main

import (
	"image"
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// Coordinates are DIPs relative to img. The host supplies the editable
// bounds and owns the text input widget and any preference persistence.
type annotationCanvas struct {
	img                         *image.RGBA
	scale                       float32
	bounds                      rect
	shapes                      []*shape
	stack                       historyStack
	selectedID, nextID          int
	tool                        tool
	color, strokeWidth          int // palette and tool-specific size indices
	capsule                     bool
	mosaic                      mosaics
	blurs                       blurs
	drawing, editing, clipboard *shape
	editText                    string
	gesture                     handle
	origin                      *shape
	anchor                      ui.Point
	erasing                     bool
	erased                      bool
	scrollDelta                 float32
	remember                    func(int, int)
}

func newAnnotationCanvas(img *image.RGBA, scale float32, bounds rect) annotationCanvas {
	return annotationCanvas{img: img, scale: scale, bounds: bounds, strokeWidth: 1, mosaic: mosaics{img: img, scale: scale}}
}

func (c *annotationCanvas) selected() *shape {
	if c.selectedID != 0 {
		for _, s := range c.shapes {
			if s.id == c.selectedID {
				return s
			}
		}
	}
	return nil
}

func (c *annotationCanvas) activeTool() tool {
	if s := c.selected(); s != nil {
		return s.tool
	}
	return c.tool
}

func (c *annotationCanvas) selectShape(s *shape) {
	c.selectedID = 0
	if s == nil {
		return
	}
	c.selectedID = s.id
	if i := slices.Index(palette, s.color); i >= 0 {
		c.color = i
	}
	levels := sizes[s.tool]
	if i := slices.Index(levels[:], s.size); i >= 0 {
		c.strokeWidth = i
	}
	if s.tool == toolText {
		c.capsule = s.capsule
	}
}

func (c *annotationCanvas) pick(t tool) {
	c.commitText()
	c.selectedID = 0
	if c.tool == t {
		t = toolNone
	}
	c.tool = t
	c.scrollDelta = 0
}

func (c *annotationCanvas) style(color, width int, capsule bool) {
	width = clampInt(width, 0, 2)
	changed := c.color != color || c.strokeWidth != width
	if !changed && capsule == c.capsule {
		return
	}
	c.color, c.strokeWidth, c.capsule = color, width, capsule
	if changed && c.remember != nil {
		c.remember(color, width)
	}
	s := c.selected()
	if c.editing != nil {
		s = c.editing
	}
	if s != nil {
		s.color = palette[color]
		s.size = sizes[s.tool][width]
		if s.tool == toolText {
			s.capsule = capsule
		}
		if s.tool == toolBlur {
			s.blurRadius = s.size
		}
		if s != c.editing {
			c.stack.push(c.shapes)
		}
	}
}

func (c *annotationCanvas) adjust(delta int) { c.style(c.color, c.strokeWidth+delta, c.capsule) }

func (c *annotationCanvas) commitText() {
	if c.editing == nil {
		return
	}
	c.editing.text = strings.TrimRight(c.editText, " ")
	if c.editing.visible() {
		c.shapes = append(c.shapes, c.editing)
		c.stack.push(c.shapes)
	}
	c.editing, c.editText = nil, ""
}

func (c *annotationCanvas) undo() {
	if c.editing != nil {
		c.editing = nil
		c.editText = ""
		return
	}
	if c.stack.canUndo() {
		c.shapes = c.stack.undo()
		c.selectShape(c.selected())
	}
}

func (c *annotationCanvas) redo() {
	if c.stack.canRedo() {
		c.shapes = c.stack.redo()
		c.selectShape(c.selected())
	}
}

func (c *annotationCanvas) clearAll() {
	c.editing = nil
	c.editText = ""
	if len(c.shapes) == 0 {
		return
	}
	c.shapes = nil
	c.selectedID = 0
	c.stack.push(nil)
}

func (c *annotationCanvas) remove(s *shape) {
	c.shapes = slices.DeleteFunc(c.shapes, func(q *shape) bool { return q.id == s.id })
	if c.selectedID == s.id {
		c.selectedID = 0
	}
}

func (c *annotationCanvas) newShape(t tool) *shape {
	c.nextID++
	s := &shape{id: c.nextID, tool: t, color: palette[c.color], size: sizes[t][c.strokeWidth]}
	switch t {
	case toolText:
		s.capsule = c.capsule
	case toolBlur:
		s.blurRadius = s.size
	case toolStep:
		s.stepNum = 1
		for _, q := range c.shapes {
			s.stepNum = max(s.stepNum, q.stepNum+1)
		}
	}
	return s
}

func (c *annotationCanvas) duplicate(src *shape) {
	s := src.clone()
	fresh := c.newShape(s.tool)
	s.id, s.stepNum = fresh.id, fresh.stepNum
	dx, dy := float32(12), float32(12)
	r := s.extent()
	if r.right()+dx > c.bounds.right() {
		dx = -dx
	}
	if r.bottom()+dy > c.bounds.bottom() {
		dy = -dy
	}
	s.transform(src, handleMove, dx, dy, c.bounds)
	c.shapes = append(c.shapes, s)
	c.stack.push(c.shapes)
	c.tool = toolNone
	c.selectShape(s)
}

func annotationKey(ev ui.InputEvent) ui.Key {
	if ev.Code >= ui.CodeKeyA && ev.Code <= ui.CodeKeyZ {
		return ui.KeyA + ui.Key(ev.Code-ui.CodeKeyA)
	}
	switch ev.Code {
	case ui.CodeArrowLeft:
		return ui.KeyLeft
	case ui.CodeArrowRight:
		return ui.KeyRight
	case ui.CodeArrowUp:
		return ui.KeyUp
	case ui.CodeArrowDown:
		return ui.KeyDown
	case ui.CodeSpace:
		return ui.KeySpace
	case ui.CodeEnter, ui.CodeNumpadEnter:
		return ui.KeyEnter
	case ui.CodeTab:
		return ui.KeyTab
	case ui.CodeEscape:
		return ui.KeyEscape
	case ui.CodeBracketLeft:
		return ui.KeyBracketLeft
	case ui.CodeBracketRight:
		return ui.KeyBracketRight
	case ui.CodeDelete:
		return ui.KeyDelete
	case ui.CodeBackspace:
		return ui.KeyBackspace
	}
	if ev.PhysicalKey != ui.KeyUnknown {
		return ev.PhysicalKey
	}
	return ev.Key
}

func arrowDelta(key ui.Key) (float32, float32) {
	switch key {
	case ui.KeyLeft:
		return -1, 0
	case ui.KeyRight:
		return 1, 0
	case ui.KeyUp:
		return 0, -1
	case ui.KeyDown:
		return 0, 1
	}
	return 0, 0
}

func (c *annotationCanvas) busy() bool {
	return c.drawing != nil || c.gesture != handleNone || c.erasing
}

func (c *annotationCanvas) HandleCommand(ev ui.InputEvent) bool {
	if ev.Kind != ui.InputCommand || c.editing != nil || c.busy() {
		return false
	}
	switch ev.Text {
	case "undo":
		c.undo()
		return true
	case "redo":
		c.redo()
		return true
	case "copy":
		if s := c.selected(); s != nil {
			c.clipboard = s.clone()
			return true
		}
	case "paste", "pasteAndMatchStyle":
		if c.clipboard != nil {
			c.duplicate(c.clipboard)
			return true
		}
	}
	return false
}

func (c *annotationCanvas) HandleKey(ev ui.InputEvent) bool {
	if ev.Kind == ui.InputCommand {
		return c.HandleCommand(ev)
	}
	if ev.Kind != ui.InputKeyDown || c.editing != nil || c.busy() {
		return false
	}
	key := annotationKey(ev)
	s := c.selected()
	switch ev.Mods {
	case ui.Cmd | ui.Shift:
		if key == ui.KeyZ {
			c.redo()
			return true
		}
	case ui.Cmd:
		switch key {
		case ui.KeyZ:
			c.undo()
			return true
		case ui.KeyC:
			if s != nil {
				c.clipboard = s.clone()
				return true
			}
		case ui.KeyV:
			if c.clipboard != nil {
				c.duplicate(c.clipboard)
				return true
			}
		case ui.KeyD:
			if s != nil {
				c.duplicate(s)
				return true
			}
		}
	case 0:
		if dx, dy := arrowDelta(key); s != nil && (dx != 0 || dy != 0) {
			before := s.clone()
			s.transform(before, handleMove, dx, dy, c.bounds)
			if !slices.Equal(s.pts, before.pts) {
				c.stack.push(c.shapes)
			}
			return true
		}
		switch key {
		case ui.KeyDelete, ui.KeyBackspace:
			if s != nil {
				c.remove(s)
				c.stack.push(c.shapes)
				return true
			}
		case ui.KeyBracketLeft:
			c.adjust(-1)
			return true
		case ui.KeyBracketRight:
			c.adjust(1)
			return true
		}
		for _, tk := range toolKeys {
			if tk.key == key {
				if !ev.Repeat {
					c.pick(tk.tool)
				}
				return true
			}
		}
	}
	return false
}

// HandlePointer returns false on blank space in selection mode, allowing
// the host to move or resize its crop.
func (c *annotationCanvas) HandlePointer(ev ui.InputEvent) bool {
	pt := ui.Point{X: ev.X, Y: ev.Y}
	inside := c.bounds.contains(pt.X, pt.Y)
	if ev.Kind == ui.InputScroll {
		if _, ok := sizes[c.activeTool()]; !ok || !inside || c.busy() || c.editing != nil || ev.DY == 0 {
			return false
		}
		if ev.Precise {
			c.scrollDelta += ev.DY
			if abs(c.scrollDelta) < 24 {
				return true
			}
			c.scrollDelta = 0
		}
		if ev.DY < 0 {
			c.adjust(1)
		} else {
			c.adjust(-1)
		}
		return true
	}
	if ev.Button != 0 {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		if c.busy() {
			return true
		}
		if c.editing != nil {
			c.commitText()
			return true
		}
		if !inside && c.tool != toolNone {
			return true
		}
		c.anchor = pt
		switch c.tool {
		case toolEraser:
			c.erasing = true
			c.erased = false
			c.eraseTo(pt)
		case toolNone:
			s := c.selected()
			if s != nil {
				c.gesture = hitHandle(s, pt)
			}
			if c.gesture == handleNone {
				if !inside {
					return false
				}
				s = c.hitTest(pt)
				c.selectShape(s)
				if s == nil {
					return false
				}
				c.gesture = handleMove
			}
			c.origin = s.clone()
		default:
			c.startShape(pt)
		}
		return true
	case ui.InputPointerMove, ui.InputPointerUp:
		if !c.busy() {
			return false
		}
		if !ev.Canceled {
			switch {
			case c.erasing:
				if pt != c.anchor {
					c.eraseTo(pt)
				}
			case c.drawing != nil:
				c.extend(pt, ev.Mods&ui.Shift != 0)
			default:
				c.selected().transform(c.origin, c.gesture, pt.X-c.anchor.X, pt.Y-c.anchor.Y, c.bounds)
			}
		}
		if ev.Kind == ui.InputPointerUp {
			switch {
			case ev.Canceled:
				c.shapes = c.stack.current()
			case c.erasing:
				if c.erased {
					c.stack.push(c.shapes)
				}
			case c.drawing != nil:
				if c.drawing.visible() {
					c.shapes = append(c.shapes, c.drawing)
					c.stack.push(c.shapes)
				}
			default:
				s := c.selected()
				if !s.visible() {
					s.pts = c.origin.pts
				} else if !slices.Equal(s.pts, c.origin.pts) {
					c.stack.push(c.shapes)
				}
			}
			c.gesture, c.origin, c.drawing, c.erasing = handleNone, nil, nil, false
		}
		return true
	}
	return false
}

// Sample between coalesced mouse events to catch thin strokes.
func (c *annotationCanvas) eraseTo(pt ui.Point) {
	steps := max(1, int(math.Ceil(float64(distance(c.anchor, pt)/3))))
	for i := 1; i <= steps; i++ {
		f := float32(i) / float32(steps)
		q := ui.Point{X: c.anchor.X + f*(pt.X-c.anchor.X), Y: c.anchor.Y + f*(pt.Y-c.anchor.Y)}
		if c.bounds.contains(q.X, q.Y) {
			if s := c.hitTest(q); s != nil {
				c.remove(s)
				c.erased = true
			}
		}
	}
	c.anchor = pt
}

// startShape starts drawing with the tool at pt, in the selection.
func (c *annotationCanvas) startShape(pt ui.Point) {
	s := c.newShape(c.tool)
	switch c.tool {
	case toolText:
		// The click is at the middle of the first line.
		s.pts = []ui.Point{{X: pt.X, Y: pt.Y - s.size*0.7}}
		c.editing, c.editText = s, ""
		return
	case toolPen, toolMarker:
		s.pts = []ui.Point{pt}
	default:
		s.pts = []ui.Point{pt, pt}
	}
	c.drawing = s
}

// extend takes the shape being drawn to pt, kept in the selection. With
// square, rectangles and ellipses are squares and circles, and arrows
// point at multiples of 45°.
func (c *annotationCanvas) extend(pt ui.Point, square bool) {
	s := c.drawing
	pt.X = clamp(pt.X, c.bounds.X, c.bounds.right())
	pt.Y = clamp(pt.Y, c.bounds.Y, c.bounds.bottom())
	switch s.tool {
	case toolPen, toolMarker:
		last := s.pts[len(s.pts)-1]
		if abs(pt.X-last.X)+abs(pt.Y-last.Y) >= 1 {
			s.pts = append(s.pts, pt)
		}
		return
	}
	a := s.pts[0]
	if square {
		dx, dy := pt.X-a.X, pt.Y-a.Y
		if s.tool == toolArrow || s.tool == toolLine || s.tool == toolStep {
			n := math.Hypot(float64(dx), float64(dy))
			th := math.Round(math.Atan2(float64(dy), float64(dx))/(math.Pi/4)) * (math.Pi / 4)
			pt = ui.Point{X: a.X + float32(n*math.Cos(th)), Y: a.Y + float32(n*math.Sin(th))}
		} else {
			d := max(abs(dx), abs(dy))
			pt = ui.Point{X: a.X + copySign(d, dx), Y: a.Y + copySign(d, dy)}
		}
		// Constrain the snapped vector without changing its angle.
		x, y := pt.X-a.X, pt.Y-a.Y
		f := float32(1)
		if x != 0 {
			f = min(f, (clamp(pt.X, c.bounds.X, c.bounds.right())-a.X)/x)
		}
		if y != 0 {
			f = min(f, (clamp(pt.Y, c.bounds.Y, c.bounds.bottom())-a.Y)/y)
		}
		pt = ui.Point{X: a.X + f*x, Y: a.Y + f*y}
	}
	s.pts[1] = pt
}

func copySign(v, sign float32) float32 { return float32(math.Copysign(float64(v), float64(sign))) }

func (c *annotationCanvas) Paint(p *ui.Painter, dx, dy float32) {
	b := c.bounds
	b.X += dx
	b.Y += dy
	p.Clip(b.ui(), 0, func() {
		for _, s := range c.shapes {
			c.drawShape(p, s, dx, dy)
		}
		if c.drawing != nil {
			c.drawShape(p, c.drawing, dx, dy)
		}
		if s := c.selected(); s != nil {
			r := s.extent().pad(2)
			r.X += dx
			r.Y += dy
			p.StrokeDashed(r.ui(), accent, 0, 1)
			for _, cp := range s.handles() {
				box := ui.Rect{X: cp.pt.X + dx - 4, Y: cp.pt.Y + dy - 4, W: 8, H: 8}
				p.Fill(box, ui.RGB(255, 255, 255), 4)
				p.Stroke(box, accent, 4, 1.5)
			}
		}
	})
}
