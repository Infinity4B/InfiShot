package main

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"testing"

	"github.com/Infinity4B/infishot/internal/capture"
	"github.com/egoist/mygo/ui"
)

// Generated premultiplied RGBA, including transparency; no captured user pixels.
func mosaicFixture(w, h int) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	var s uint32 = 7
	for i := 0; i < len(im.Pix); i += 4 {
		s = s*1664525 + 1013904223
		a := byte(s >> 24)
		for j := 0; j < 3; j++ {
			im.Pix[i+j] = byte(uint16(byte(s>>(8*j))) * uint16(a) / 255)
		}
		im.Pix[i+3] = a
	}
	return im
}
func mosaicMark(s float32, a, b, c, d float32) *shape {
	return &shape{tool: toolMosaic, size: s, pts: []ui.Point{{X: a, Y: b}, {X: c, Y: d}}}
}

// fullMosaicReference and renderFullMosaicReference preserve the original
// full-image algorithm at f238b9f, as a test-only reference. The UI renderer
// can round fractional-scale pixels differently on different platforms;
// compare both paths with the same renderer, on the same platform.
type fullMosaicReference struct {
	img   *image.RGBA
	scale float32 // pixels of img per DIP
	cells map[float32]*ui.Bitmap
}

// at returns the screenshot in cells of size DIPs, with the rectangle it
// covers in DIPs, a little larger than the screenshot where its last
// cells reach past it.
func (m *fullMosaicReference) at(size float32) (*ui.Bitmap, ui.Rect) {
	n := max(1, int(math.Round(float64(size*m.scale)))) // a cell's pixels
	b := m.img.Bounds()
	w, h := (b.Dx()+n-1)/n, (b.Dy()+n-1)/n
	r := ui.Rect{W: float32(w*n) / m.scale, H: float32(h*n) / m.scale}
	if bmp, ok := m.cells[size]; ok {
		return bmp, r
	}
	small := image.NewRGBA(image.Rect(0, 0, w, h))
	for cy := range h {
		for cx := range w {
			var sum [4]int
			k := 0
			for y := cy * n; y < min((cy+1)*n, b.Dy()); y++ {
				i := y*m.img.Stride + cx*n*4
				for x := cx * n; x < min((cx+1)*n, b.Dx()); x++ {
					px := m.img.Pix[i : i+4 : i+4]
					sum[0] += int(px[0])
					sum[1] += int(px[1])
					sum[2] += int(px[2])
					sum[3] += int(px[3])
					k++
					i += 4
				}
			}
			j := cy*small.Stride + cx*4
			for c := range 4 {
				small.Pix[j+c] = uint8(sum[c] / k)
			}
		}
	}
	bmp := ui.NewBitmap(small).Pixelated()
	if m.cells == nil {
		m.cells = map[float32]*ui.Bitmap{}
	}
	m.cells[size] = bmp
	return bmp, r
}

func renderFullMosaicReference(shot *image.RGBA, sel rect, scale float32, shapes []*shape, m *fullMosaicReference) *image.RGBA {
	bmp := ui.NewBitmap(shot)
	w, h := int(math.Round(float64(sel.W))), int(math.Round(float64(sel.H)))
	dx, dy := -sel.X, -sel.Y
	return ui.Render(func(c *ui.Context) {
		ui.Box(c).Absolute().Top(0).Left(0).Size(sel.W, sel.H).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Image(bmp, r, ui.FillBox)
			for _, s := range shapes {
				drawFullMosaicReference(p, s, dx, dy, m)
			}
		})
	}, w, h, scale)
}

func drawFullMosaicReference(p *ui.Painter, s *shape, dx, dy float32, m *fullMosaicReference) {
	r := s.box()
	bmp, full := m.at(s.size)
	cols, rows := bmp.Size()
	cw, ch := full.W/float32(cols), full.H/float32(rows) // a cell, in DIPs
	// The cells the box reaches, which ImageRegion draws, as no part of
	// the bitmap outside them.
	x0 := max(0, int(math.Floor(float64(r.X/cw))))
	y0 := max(0, int(math.Floor(float64(r.Y/ch))))
	x1 := min(cols, int(math.Ceil(float64(r.right()/cw))))
	y1 := min(rows, int(math.Ceil(float64(r.bottom()/ch))))
	if x1 <= x0 || y1 <= y0 {
		return
	}
	src := ui.Rect{X: float32(x0), Y: float32(y0), W: float32(x1 - x0), H: float32(y1 - y0)}
	dst := ui.Rect{X: float32(x0)*cw + dx, Y: float32(y0)*ch + dy, W: src.W * cw, H: src.H * ch}
	p.Clip(ui.Rect{X: r.X + dx, Y: r.Y + dy, W: r.W, H: r.H}, 0, func() {
		p.ImageRegion(bmp, src, dst, ui.ImageOptions{})
	})
}

func assertMosaicPixels(t *testing.T, got, want *image.RGBA) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("rendered bounds %v, want %v", got.Bounds(), want.Bounds())
	}
	if !bytes.Equal(got.Pix, want.Pix) {
		for y := got.Rect.Min.Y; y < got.Rect.Max.Y; y++ {
			for x := got.Rect.Min.X; x < got.Rect.Max.X; x++ {
				if a, b := got.RGBAAt(x, y), want.RGBAAt(x, y); a != b {
					t.Fatalf("rendered pixel (%d,%d) = %v, want %v", x, y, a, b)
				}
			}
		}
		t.Fatal("rendered RGBA buffers differ")
	}
}

func TestMosaicRenderParity(t *testing.T) {
	img := mosaicFixture(373, 235)
	for _, scale := range []float32{1, 1.25, 2} {
		t.Run(fmt.Sprintf("scale=%v", scale), func(t *testing.T) {
			sel := rect{X: 3, Y: 4, W: 167, H: 110}
			shot := capture.Crop(img, pixels(sel, scale, img.Bounds().Size()))
			marks := []*shape{
				mosaicMark(6, 18.75, 20.25, 35.5, 48.25),
				mosaicMark(6, 62.5, 64, 3.25, 65.5),
				mosaicMark(16, 25, 28.25, 90.75, 55.5),
				mosaicMark(6, 185.9, 117.5, 145.5, 98.25),
				mosaicMark(10, -2, -1, 43.25, 41.5),
			}
			m := mosaics{img: img, scale: scale}
			original := fullMosaicReference{img: img, scale: scale}
			for i := range marks {
				t.Run(fmt.Sprintf("marks=%d", i+1), func(t *testing.T) {
					assertMosaicPixels(t,
						annotated(shot, sel, scale, marks[:i+1], &m),
						renderFullMosaicReference(shot, sel, scale, marks[:i+1], &original))
				})
			}
		})
	}
}

var benchMosaicPixel byte

func BenchmarkMosaicExport(b *testing.B) {
	img := mosaicFixture(3840, 2160)
	const scale = 2
	for _, tc := range []struct {
		name string
		sel  rect
		mark *shape
	}{
		{"SmallLabel", rect{X: 480, Y: 325, W: 160, H: 70}, mosaicMark(10, 508.5, 341, 583, 366.5)},
		{"LargeSelection", rect{X: 0, Y: 0, W: 1920, H: 1080}, mosaicMark(10, 0, 0, 1920, 1080)},
	} {
		shot := capture.Crop(img, pixels(tc.sel, scale, img.Bounds().Size()))
		for _, cold := range []bool{true, false} {
			b.Run(fmt.Sprintf("%s/cold=%t", tc.name, cold), func(b *testing.B) {
				m := mosaics{img: img, scale: scale}
				marks := []*shape{tc.mark}
				if !cold {
					_ = annotated(shot, tc.sel, scale, marks, &m)
				}
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					if cold {
						m = mosaics{img: img, scale: scale}
					}
					out := annotated(shot, tc.sel, scale, marks, &m)
					benchMosaicPixel = out.Pix[len(out.Pix)/2]
				}
			})
		}
	}
}

// Isolates just preparing the first label; excludes compositing or encoding.
func BenchmarkMosaicPrepareLabel(b *testing.B) {
	img := mosaicFixture(3840, 2160)
	r := mosaicMark(10, 508.5, 341, 583, 366.5).box()
	b.ReportAllocs()
	for b.Loop() {
		m := mosaics{img: img, scale: 2}
		bmp, _, _ := m.region(10, r, 0, 0)
		if bmp == nil {
			b.Fatal("missing mosaic")
		}
	}
}

// Compare even the last partial source cells, including a reversed drag.
// The crop shares its source stride and origin is non-zero.
func TestMosaicSourceEdgeParity(t *testing.T) {
	img := mosaicFixture(201, 139).SubImage(image.Rect(9, 7, 188, 124)).(*image.RGBA)
	const scale = 1.25
	sel := rect{X: 123, Y: 71, W: 20, H: 22}
	shot := capture.Crop(img, pixels(sel, scale, img.Bounds().Size()).Add(img.Bounds().Min))
	m := mosaics{img: img, scale: scale}
	ss := []*shape{mosaicMark(6, 10, 9.75, 14, 14.5), mosaicMark(6, 155, 100, 135.5, 86.25)}
	original := fullMosaicReference{img: img, scale: scale}
	assertMosaicPixels(t, annotated(shot, sel, scale, ss, &m),
		renderFullMosaicReference(shot, sel, scale, ss, &original))
}

// A growing drag followed by an undo-like redraw of an earlier mark.
func BenchmarkMosaicDragPrepare(b *testing.B) {
	img := mosaicFixture(3840, 2160)
	rects := []rect{{X: 508.5, Y: 341, W: 1, H: 1}, {X: 508.5, Y: 341, W: 15, H: 5}, {X: 508.5, Y: 341, W: 35, H: 10}, {X: 508.5, Y: 341, W: 55, H: 14}, {X: 508.5, Y: 341, W: 75, H: 25}, {X: 508.5, Y: 341, W: 55, H: 14}}
	b.ReportAllocs()
	for b.Loop() {
		m := mosaics{img: img, scale: 2}
		for _, r := range rects {
			bmp, _, _ := m.region(10, r, 0, 0)
			if bmp == nil {
				b.Fatal("missing mosaic")
			}
		}
	}
}
