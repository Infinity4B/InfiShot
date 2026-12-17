package main

import (
	"image"
	"math"
	"strconv"

	"github.com/egoist/mygo/ui"
)

// tool is what dragging in the selection draws.
type tool int

const (
	toolNone tool = iota // dragging edits the selection
	toolRect
	toolEllipse
	toolArrow
	toolPen
	toolMarker
	toolMosaic
	toolText
	toolStep
	toolLine
	toolSpotlight
	toolBlur
	toolEraser
)

// palette is the colors to draw in.
var palette = []ui.Color{
	ui.RGB(0xFF, 0x3B, 0x30), // red
	ui.RGB(0xFF, 0xCC, 0x00), // yellow
	ui.RGB(0x34, 0xC7, 0x59), // green
	ui.RGB(0x0A, 0x84, 0xFF), // blue
	ui.RGB(0x00, 0x00, 0x00),
	ui.RGB(0xFF, 0xFF, 0xFF),
}

// sizes are the small, medium and large sizes of each tool, in DIPs: the
// width of strokes, the height of text, the cells of the mosaic.
var sizes = map[tool][3]float32{
	toolLine:      {2, 4, 8},
	toolStep:      {2, 4, 8},
	toolSpotlight: {2, 4, 8},
	toolBlur:      {3, 6, 10},
	toolRect:      {2, 4, 8},
	toolEllipse:   {2, 4, 8},
	toolArrow:     {2, 4, 8},
	toolPen:       {2, 4, 8},
	toolMarker:    {12, 20, 32},
	toolMosaic:    {6, 10, 16},
	toolText:      {14, 20, 30},
}

// shape is a mark drawn over the capture, in the overlay's DIPs.
type shape struct {
	id, stepNum    int
	capsule, solid bool
	blurRadius     float32
	tool           tool
	color          ui.Color
	size           float32
	// pts are the corners a drag went between for rectangles, ellipses,
	// arrows and mosaics, the path of the pen and the marker, and the
	// top left corner of text.
	pts  []ui.Point
	text string
}

// box is the rectangle between a shape's first and last points.
func (s *shape) box() rect {
	a, b := s.pts[0], s.pts[len(s.pts)-1]
	return span(a.X, a.Y, b.X, b.Y)
}

// visible reports whether the shape draws anything worth keeping: not a
// click that made a dot of a rectangle.
func (s *shape) visible() bool {
	switch s.tool {
	case toolText:
		return s.text != ""
	case toolStep, toolPen, toolMarker:
		return len(s.pts) > 0
	case toolArrow, toolLine:
		a, b := s.pts[0], s.pts[len(s.pts)-1]
		return math.Hypot(float64(b.X-a.X), float64(b.Y-a.Y)) >= 4
	}
	r := s.box()
	return r.W >= 3 && r.H >= 3
}

// textSpan is how text shapes draw.
func textSpan(text string, size float32, c ui.Color) ui.Span {
	return ui.Span{Text: text, Size: size, Weight: 600, Color: c}
}

// mosaics are the screenshot pixelated in cells of each size, made as the
// mosaic first uses one.
type mosaics struct {
	img   *image.RGBA
	scale float32 // pixels of img per DIP
	cells map[float32]mosaicTile
}

// Keep full bitmap coordinates so fractional DIP scales and ImageRegion's
// sampling stay identical. Only the cells a mark can actually show need
// averaging. Keep the old bitmap immutable (earlier draw calls can still
// reference it), and grow the prepared area geometrically during a drag.
type mosaicTile struct {
	ready image.Rectangle
	bmp   *ui.Bitmap
}

func (m *mosaics) region(size float32, r rect, dx, dy float32) (*ui.Bitmap, ui.Rect, ui.Rect) {
	n := max(1, int(math.Round(float64(size*m.scale))))
	b := m.img.Bounds()
	w, h := (b.Dx()+n-1)/n, (b.Dy()+n-1)/n
	if w == 0 || h == 0 {
		return nil, ui.Rect{}, ui.Rect{}
	}
	cw, ch := float32(w*n)/m.scale/float32(w), float32(h*n)/m.scale/float32(h)
	all := image.Rect(0, 0, w, h)
	area := image.Rectangle{
		Min: image.Pt(int(math.Floor(float64(r.X/cw))), int(math.Floor(float64(r.Y/ch)))),
		Max: image.Pt(int(math.Ceil(float64(r.right()/cw))), int(math.Ceil(float64(r.bottom()/ch)))),
	}.Intersect(all)
	if area.Empty() {
		return nil, ui.Rect{}, ui.Rect{}
	}
	tile := m.cells[size]
	if !area.Inset(-1).Intersect(all).In(tile.ready) {
		// Preserve every already cached cell, and avoid rebuilding for
		// each additional cell when a handle moves across the image.
		pad := max(2, max(tile.ready.Dx(), tile.ready.Dy())/2)
		ready := area.Union(tile.ready).Inset(-pad).Intersect(all)
		small := image.NewRGBA(all)
		for cy := ready.Min.Y; cy < ready.Max.Y; cy++ {
			y0, y1 := cy*n, min((cy+1)*n, b.Dy())
			for cx := ready.Min.X; cx < ready.Max.X; cx++ {
				x0, x1 := cx*n, min((cx+1)*n, b.Dx())
				var sum [4]int
				for y := y0; y < y1; y++ {
					row := m.img.Pix[y*m.img.Stride+x0*4 : y*m.img.Stride+x1*4]
					for len(row) >= 4 {
						sum[0] += int(row[0])
						sum[1] += int(row[1])
						sum[2] += int(row[2])
						sum[3] += int(row[3])
						row = row[4:]
					}
				}
				k := (x1 - x0) * (y1 - y0)
				j := cy*small.Stride + cx*4
				for c := range sum {
					small.Pix[j+c] = uint8(sum[c] / k)
				}
			}
		}
		tile = mosaicTile{ready, ui.NewBitmap(small).Pixelated()}
		if m.cells == nil {
			m.cells = make(map[float32]mosaicTile)
		}
		m.cells[size] = tile
	}
	src := ui.Rect{X: float32(area.Min.X), Y: float32(area.Min.Y), W: float32(area.Dx()), H: float32(area.Dy())}
	// Match the original multiply-add order when translating the cell grid.
	dst := ui.Rect{X: src.X*cw + dx, Y: src.Y*ch + dy, W: src.W * cw, H: src.H * ch}
	return tile.bmp, src, dst
}

// drawShape draws s, moved by (dx, dy): in the overlay at (0, 0), and in
// the image of the selection by minus its corner.
func (c *annotationCanvas) drawShape(p *ui.Painter, s *shape, dx, dy float32) {
	pt := func(q ui.Point) (float32, float32) { return q.X + dx, q.Y + dy }
	switch s.tool {
	case toolRect:
		r := s.box()
		if s.solid {
			r.X += dx
			r.Y += dy
			p.Fill(r.ui(), s.color, 0)
			return
		}
		r.X += dx
		r.Y += dy
		var path ui.Path
		path.MoveTo(r.X, r.Y).LineTo(r.right(), r.Y).LineTo(r.right(), r.bottom()).LineTo(r.X, r.bottom()).Close()
		p.StrokePath(path.Join(ui.MiterJoin), s.size, s.color)

	case toolEllipse:
		r := s.box()
		p.StrokePath(ellipse(r.X+dx, r.Y+dy, r.W, r.H), s.size, s.color)

	case toolBlur:
		radius := s.blurRadius
		if radius <= 0 {
			radius = s.size
		}
		c.blurs.paint(p, c.img, c.scale, s.box(), radius, dx, dy)
	case toolSpotlight:
		b := c.bounds
		r := s.box().intersect(b)
		if r.empty() {
			return
		}
		fill := func(x, y, w, h float32) {
			if w > 0 && h > 0 {
				p.Fill(ui.Rect{X: x + dx, Y: y + dy, W: w, H: h}, dimColor, 0)
			}
		}
		fill(b.X, b.Y, b.W, r.Y-b.Y)
		fill(b.X, r.bottom(), b.W, b.bottom()-r.bottom())
		fill(b.X, r.Y, r.X-b.X, r.H)
		fill(r.right(), r.Y, b.right()-r.right(), r.H)
		// Keep the entire outline outside the focus area.
		frame := r.pad(s.size)
		frame.X += dx
		frame.Y += dy
		p.Stroke(frame.ui(), s.color, 0, s.size)
	case toolLine:
		var line ui.Path
		line.MoveTo(pt(s.pts[0])).LineTo(pt(s.pts[1]))
		p.StrokePath(&line, s.size, s.color)
	case toolStep:
		x, y := pt(s.pts[0])
		endX, endY := pt(s.pts[len(s.pts)-1])
		drawArrow(p, x, y, endX, endY, s.size, s.color)
		radius := s.badgeRadius()
		p.Fill(ui.Rect{X: x - radius, Y: y - radius, W: 2 * radius, H: 2 * radius}, s.color, radius)
		label := textSpan(strconv.Itoa(s.stepNum), radius*1.15, contrastInk(s.color))
		w, h := p.MeasureText(0, label)
		if w > radius*1.7 {
			label.Size *= radius * 1.7 / w
			w, h = p.MeasureText(0, label)
		}
		p.RichText(x-w/2, y-h/2, 0, label)
	case toolArrow:
		x0, y0 := pt(s.pts[0])
		x1, y1 := pt(s.pts[len(s.pts)-1])
		drawArrow(p, x0, y0, x1, y1, s.size, s.color)

	case toolPen, toolMarker:
		var path ui.Path
		x, y := pt(s.pts[0])
		path.MoveTo(x, y)
		if len(s.pts) == 1 {
			path.LineTo(x+0.01, y) // a dot
		}
		for _, q := range s.pts[1:] {
			path.LineTo(pt(q))
		}
		c := s.color
		if s.tool == toolMarker {
			c = c.Alpha(0.4)
			path.Cap(ui.ButtCap)
		}
		p.StrokePath(&path, s.size, c)

	case toolMosaic:
		r := s.box()
		bmp, src, dst := c.mosaic.region(s.size, r, dx, dy)
		if bmp == nil {
			return
		}
		p.Clip(ui.Rect{X: r.X + dx, Y: r.Y + dy, W: r.W, H: r.H}, 0, func() {
			p.ImageRegion(bmp, src, dst, ui.ImageOptions{})
		})

	case toolText:
		x, y := pt(s.pts[0])
		label := textSpan(s.text, s.size, s.color)
		if s.capsule {
			w, h := p.MeasureText(0, label)
			pad := s.size * 0.45
			p.Fill(ui.Rect{X: x - pad, Y: y - 2, W: w + 2*pad, H: h + 4}, s.color, (h+4)/2)
			label.Color = contrastInk(s.color)
		}
		p.RichText(x, y, 0, label)
	}
}

// ellipse is the path of the ellipse inside the rectangle (x, y, w, h).
func ellipse(x, y, w, h float32) *ui.Path {
	const k = 0.5522848 // control points' distance for a quarter circle
	rx, ry := w/2, h/2
	cx, cy := x+rx, y+ry
	ox, oy := rx*k, ry*k
	var p ui.Path
	p.MoveTo(cx+rx, cy).
		CubeTo(cx+rx, cy+oy, cx+ox, cy+ry, cx, cy+ry).
		CubeTo(cx-ox, cy+ry, cx-rx, cy+oy, cx-rx, cy).
		CubeTo(cx-rx, cy-oy, cx-ox, cy-ry, cx, cy-ry).
		CubeTo(cx+ox, cy-ry, cx+rx, cy-oy, cx+rx, cy).
		Close()
	return &p
}

// drawArrow draws an arrow from (x0, y0) to its head at (x1, y1), with a
// line width wide.
func drawArrow(p *ui.Painter, x0, y0, x1, y1, width float32, c ui.Color) {
	dx, dy := x1-x0, y1-y0
	n := float32(math.Hypot(float64(dx), float64(dy)))
	if n < 1 {
		return
	}
	ux, uy := dx/n, dy/n
	head := min(max(10, width*4), n) // the head's length
	half := head * 0.55              // the head's half width
	bx, by := x1-ux*head, y1-uy*head // the middle of the head's base

	var shaft ui.Path
	// Into the head, which covers the line's round end.
	shaft.MoveTo(x0, y0).LineTo(bx+ux*head*0.3, by+uy*head*0.3)
	p.StrokePath(&shaft, width, c)
	var tip ui.Path
	tip.MoveTo(x1, y1).
		LineTo(bx-uy*half, by+ux*half).
		LineTo(bx+ux*head*0.15, by+uy*head*0.15).
		LineTo(bx+uy*half, by-ux*half).
		Close()
	p.FillPath(&tip, c)
}

// annotated returns the selection's image with the shapes drawn over it,
// at the screenshot's resolution, drawn by MyGo's CPU renderer as the
// overlay draws them. sel is in whole DIPs and shot is its pixels.
func annotated(shot *image.RGBA, sel rect, scale float32, shapes []*shape, m *mosaics) *image.RGBA {
	if m == nil {
		m = &mosaics{img: shot, scale: scale}
	}
	c := newAnnotationCanvas(m.img, scale, sel)
	c.shapes = shapes
	c.mosaic = *m
	out := c.Export(shot, sel)
	*m = c.mosaic
	return out
}

func contrastInk(bg ui.Color) ui.Color {
	if 299*int(bg.R)+587*int(bg.G)+114*int(bg.B) >= 145000 {
		return ui.RGB(0, 0, 0)
	}
	return ui.RGB(255, 255, 255)
}

func (s *shape) badgeRadius() float32 { return 10 + s.size }

func (canvas *annotationCanvas) Export(shot *image.RGBA, sel rect) *image.RGBA {
	if len(canvas.shapes) == 0 {
		return shot
	}
	bmp := ui.NewBitmap(shot)
	w, h := int(math.Round(float64(sel.W))), int(math.Round(float64(sel.H)))
	out := ui.Render(func(c *ui.Context) {
		ui.Box(c).Absolute().Top(0).Left(0).Size(sel.W, sel.H).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Image(bmp, r, ui.FillBox)
			for _, s := range canvas.shapes {
				canvas.drawShape(p, s, -sel.X, -sel.Y)
			}
		})
	}, w, h, canvas.scale)
	return out
}
