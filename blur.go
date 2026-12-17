package main

import (
	"image"
	"image/draw"
	"math"

	"github.com/egoist/mygo/ui"
)

// Tiles are anchored to source pixels. Once handed to a Painter a bitmap
// must not change, even when a later drag crosses into the adjacent tile.
type blurKey struct{ x, y, radius int }
type blurs map[blurKey]*ui.Bitmap

func (cache *blurs) paint(p *ui.Painter, img *image.RGBA, scale float32, r rect, radius, dx, dy float32) {
	if r.empty() {
		return
	}
	const side = 256
	area := pixels(r, scale, img.Bounds().Size())
	n := max(1, int(math.Round(float64(radius*scale))))
	if *cache == nil {
		*cache = make(blurs)
	}
	r.X += dx
	r.Y += dy
	p.Clip(r.ui(), 0, func() {
		for y := area.Min.Y / side * side; y < area.Max.Y; y += side {
			for x := area.Min.X / side * side; x < area.Max.X; x += side {
				k := blurKey{x, y, n}
				tile := image.Rect(x, y, x+side, y+side).Add(img.Rect.Min).Intersect(img.Rect)
				bmp := (*cache)[k]
				if bmp == nil {
					bmp = ui.NewBitmap(blurTile(img, tile, n)).Pixelated()
					(*cache)[k] = bmp
				}
				p.Image(bmp, ui.Rect{X: float32(x)/scale + dx, Y: float32(y)/scale + dy, W: float32(tile.Dx()) / scale, H: float32(tile.Dy()) / scale}, ui.FillBox)
			}
		}
	})
}

// Each pass can sample another radius beyond the requested pixels.
// Replicate edge pixels at the actual screenshot boundary.
func blurTile(src *image.RGBA, tile image.Rectangle, radius int) *image.RGBA {
	area := tile.Inset(-3 * radius).Intersect(src.Rect)
	a := image.NewRGBA(image.Rectangle{Max: area.Size()})
	draw.Draw(a, a.Rect, src, area.Min, draw.Src)
	b := make([]byte, len(a.Pix))
	w, h := area.Dx(), area.Dy()
	for range 3 {
		boxPass(b, a.Pix, w, h, 4, a.Stride, radius)
		boxPass(a.Pix, b, h, w, a.Stride, 4, radius)
	}
	out := image.NewRGBA(image.Rectangle{Max: tile.Size()})
	draw.Draw(out, out.Rect, a, tile.Min.Sub(area.Min), draw.Src)
	return out
}

// Sliding sums, one row (or column) at a time. Initialize the repeated
// boundary contributions by multiplication even for tiny images.
func boxPass(dst, src []byte, length, lines, step, pitch, r int) {
	divisor := 2*r + 1
	for line := range lines {
		base := line * pitch
		var sum [4]int
		for j := range sum {
			sum[j] = (r+1)*int(src[base+j]) + max(0, r-length+1)*int(src[base+(length-1)*step+j]) + r
		}
		for x := 1; x <= min(r, length-1); x++ {
			i := base + x*step
			for j := range sum {
				sum[j] += int(src[i+j])
			}
		}
		for x := range length {
			i := base + x*step
			left, right := base+max(0, x-r)*step, base+min(length-1, x+r+1)*step
			for j := range sum {
				dst[i+j] = byte(sum[j] / divisor)
				sum[j] += int(src[right+j]) - int(src[left+j])
			}
		}
	}
}
