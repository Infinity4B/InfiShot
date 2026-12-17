package main

import (
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
)

func (s *shape) clone() *shape {
	v := *s
	v.pts = slices.Clone(s.pts)
	return &v
}

func snapshot(shapes []*shape) []*shape {
	out := make([]*shape, len(shapes))
	for i, s := range shapes {
		out[i] = s.clone()
	}
	return out
}

// Index zero is the empty canvas. Snapshots never share writable point
// slices with a gesture, the clipboard, or another revision.
type historyStack struct {
	states [][]*shape
	at     int
}

func (h *historyStack) push(shapes []*shape) {
	clear(h.states[h.at:])
	h.states = append(h.states[:h.at], snapshot(shapes))
	h.at++
}

func (h *historyStack) canUndo() bool { return h.at > 0 }

func (h *historyStack) canRedo() bool { return h.at < len(h.states) }

func (h *historyStack) current() []*shape {
	if h.at == 0 {
		return nil
	}
	return snapshot(h.states[h.at-1])
}

func (h *historyStack) undo() []*shape {
	if h.canUndo() {
		h.at--
	}
	return h.current()
}

func (h *historyStack) redo() []*shape {
	if h.canRedo() {
		h.at++
	}
	return h.current()
}

func distance(a, b ui.Point) float32 { return float32(math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y))) }

func segmentDistance(pt, a, b ui.Point) float32 {
	dx, dy := b.X-a.X, b.Y-a.Y
	if dx == 0 && dy == 0 {
		return distance(pt, a)
	}
	t := clamp(((pt.X-a.X)*dx+(pt.Y-a.Y)*dy)/(dx*dx+dy*dy), 0, 1)
	return distance(pt, ui.Point{X: a.X + t*dx, Y: a.Y + t*dy})
}

func (s *shape) extent() rect {
	a := s.pts[0]
	switch s.tool {
	case toolText:
		w, h := ui.ShapeText(s.text, ui.Font{Size: s.size, Weight: 600}, 0).Size()
		pad := float32(0)
		if s.capsule {
			pad = s.size * .45
		}
		return rect{a.X - pad, a.Y - 2, w + 2*pad, h + 4}
	case toolPen, toolMarker:
		x, y, u, v := a.X, a.Y, a.X, a.Y
		for _, pt := range s.pts {
			x = min(x, pt.X)
			y = min(y, pt.Y)
			u = max(u, pt.X)
			v = max(v, pt.Y)
		}
		return span(x, y, u, v).pad(s.size / 2)
	case toolStep:
		r := s.badgeRadius()
		b := s.pts[len(s.pts)-1]
		return span(min(a.X-r, b.X), min(a.Y-r, b.Y), max(a.X+r, b.X), max(a.Y+r, b.Y))
	}
	return s.box()
}

func (s *shape) contains(pt ui.Point) bool {
	r := s.extent()
	tol := 4 + s.size/2
	switch s.tool {
	case toolEllipse:
		// Distance to the nearest point on a flattened ellipse. Bounding the
		// chord error avoids treating a long narrow ellipse as a filled box.
		if !r.pad(tol).contains(pt.X, pt.Y) {
			return false
		}
		n := max(24, int(math.Ceil(math.Pi*math.Sqrt(float64(max(r.W, r.H))))))
		prev := ui.Point{X: r.right(), Y: r.Y + r.H/2}
		for i := 1; i <= n; i++ {
			sin, cos := math.Sincos(2 * math.Pi * float64(i) / float64(n))
			q := ui.Point{X: r.X + r.W/2*(1+float32(cos)), Y: r.Y + r.H/2*(1+float32(sin))}
			if segmentDistance(pt, prev, q) <= tol {
				return true
			}
			prev = q
		}
		return false
	case toolLine, toolArrow, toolStep, toolPen, toolMarker:
		if s.tool == toolStep && distance(pt, s.pts[0]) <= s.badgeRadius()+3 {
			return true
		}
		if len(s.pts) == 1 {
			return distance(pt, s.pts[0]) <= tol
		}
		for i := 1; i < len(s.pts); i++ {
			if segmentDistance(pt, s.pts[i-1], s.pts[i]) <= tol {
				return true
			}
		}
		return false
	case toolRect, toolSpotlight:
		return r.pad(tol).contains(pt.X, pt.Y)
	default:
		return r.pad(3).contains(pt.X, pt.Y)
	}
}

func (c *annotationCanvas) hitTest(pt ui.Point) *shape {
	for i := len(c.shapes) - 1; i >= 0; i-- {
		if s := c.shapes[i]; s.contains(pt) {
			return s
		}
	}
	return nil
}

type controlPoint struct {
	h  handle
	pt ui.Point
}

const (
	handleStart handle = handleSW + 1
	handleEnd   handle = handleSW + 2
)

func (s *shape) handles() []controlPoint {
	switch s.tool {
	case toolStep:
		if len(s.pts) < 2 || distance(s.pts[0], s.pts[1]) < 4 {
			return nil
		}
		fallthrough
	case toolArrow, toolLine:
		return []controlPoint{{handleStart, s.pts[0]}, {handleEnd, s.pts[1]}}
	case toolRect, toolEllipse, toolMosaic, toolBlur, toolSpotlight:
		r := s.box()
		x, y := r.X+r.W/2, r.Y+r.H/2
		return []controlPoint{
			{handleNW, ui.Point{X: r.X, Y: r.Y}}, {handleN, ui.Point{X: x, Y: r.Y}}, {handleNE, ui.Point{X: r.right(), Y: r.Y}},
			{handleW, ui.Point{X: r.X, Y: y}}, {handleE, ui.Point{X: r.right(), Y: y}},
			{handleSW, ui.Point{X: r.X, Y: r.bottom()}}, {handleS, ui.Point{X: x, Y: r.bottom()}}, {handleSE, ui.Point{X: r.right(), Y: r.bottom()}},
		}
	}
	return nil
}

func hitHandle(s *shape, pt ui.Point) handle {
	best, d := handleNone, float32(7)
	for _, v := range s.handles() {
		if n := distance(v.pt, pt); n < d {
			best, d = v.h, n
		}
	}
	return best
}

func (s *shape) transform(orig *shape, h handle, dx, dy float32, bounds rect) {
	if dx == 0 && dy == 0 {
		copy(s.pts, orig.pts)
		return
	}
	switch h {
	case handleMove:
		r := orig.extent()
		dx = clamp(dx, min(0, bounds.X-r.X), max(0, bounds.right()-r.right()))
		dy = clamp(dy, min(0, bounds.Y-r.Y), max(0, bounds.bottom()-r.bottom()))
		for i, p := range orig.pts {
			s.pts[i] = ui.Point{X: p.X + dx, Y: p.Y + dy}
		}
	case handleStart, handleEnd:
		i := int(h - handleStart)
		p := orig.pts[i]
		s.pts[i] = ui.Point{X: clamp(p.X+dx, bounds.X, bounds.right()), Y: clamp(p.Y+dy, bounds.Y, bounds.bottom())}
	default:
		r := drag(orig.box(), h, dx, dy, bounds, snaps{})
		s.pts[0], s.pts[1] = ui.Point{X: r.X, Y: r.Y}, ui.Point{X: r.right(), Y: r.bottom()}
	}
}
