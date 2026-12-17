package main

import (
	"image"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type inkBounds struct {
	minX, minY, maxX, maxY int
	ok                     bool
}

func isToastInk(r, g, b uint8) bool {
	const threshold = 8
	dr, dg, db := int(r)-30, int(g)-30, int(b)-30
	if dr < 0 {
		dr = -dr
	}
	if dg < 0 {
		dg = -dg
	}
	if db < 0 {
		db = -db
	}
	return dr > threshold || dg > threshold || db > threshold
}

func isSwatchBlue(r, g, b uint8) bool {
	return int(b) > 150 && int(b) > int(g)+40 && int(g) > int(r)+40
}

func scanInk(img *image.RGBA, y0, y1 int, match func(r, g, b uint8) bool) inkBounds {
	r := img.Bounds()
	out := inkBounds{minX: r.Dx(), minY: r.Dy(), maxX: -1, maxY: -1}
	y0 = max(0, y0)
	y1 = min(r.Dy(), y1)
	for y := y0; y < y1; y++ {
		for x := 0; x < r.Dx(); x++ {
			off := img.PixOffset(r.Min.X+x, r.Min.Y+y)
			if !match(img.Pix[off], img.Pix[off+1], img.Pix[off+2]) {
				continue
			}
			out.ok = true
			out.minX = min(out.minX, x)
			out.minY = min(out.minY, y)
			out.maxX = max(out.maxX, x)
			out.maxY = max(out.maxY, y)
		}
	}
	return out
}

func inkMargins(b inkBounds, img *image.RGBA, scale float32) (left, right, top, bottom float32) {
	r := img.Bounds()
	left = float32(b.minX) / scale
	right = float32(r.Dx()-1-b.maxX) / scale
	top = float32(b.minY) / scale
	bottom = float32(r.Dy()-1-b.maxY) / scale
	return
}

func renderToast(t *testing.T, n *toastHUD, area mygo.Rectangle) (*ui.Tester, mygo.Rectangle, *image.RGBA) {
	t.Helper()
	b := n.req.bounds(area)
	tt := ui.NewTester(n.view, b.Width, b.Height)
	tt.SetScale(2)
	tt.Frame()
	return tt, b, tt.Image()
}

func assertSymmetricInk(t *testing.T, label string, img *image.RGBA, scale float32) inkBounds {
	t.Helper()
	b := scanInk(img, 0, img.Bounds().Dy(), isToastInk)
	if !b.ok {
		t.Fatalf("%s: no ink found", label)
	}
	left, right, _, _ := inkMargins(b, img, scale)
	if diff := absF(right - left); diff > 2.0 {
		t.Fatalf("%s: horizontal ink margins L=%.2f R=%.2f diff=%.2f (> 2.0 DIP)", label, left, right, diff)
	}
	return b
}

func assertSymmetricVerticalInk(t *testing.T, label string, img *image.RGBA, scale float32) {
	t.Helper()
	b := scanInk(img, 0, img.Bounds().Dy(), isToastInk)
	if !b.ok {
		t.Fatalf("%s: no ink found", label)
	}
	_, _, top, bottom := inkMargins(b, img, scale)
	if diff := absF(bottom - top); diff > 2.0 {
		t.Fatalf("%s: vertical ink margins T=%.2f B=%.2f diff=%.2f (> 2.0 DIP)", label, top, bottom, diff)
	}
}

func absF(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestToastReplacement(t *testing.T) {
	n := toastHUD{req: toastReq{Text: "已复制到剪贴板"}}
	area := mygo.Rectangle{X: -1440, Y: 100, Width: 1440, Height: 900}
	b := n.req.bounds(area)
	if b.X+b.Width/2 != -720 || b.Y+b.Height != 952 {
		t.Fatal(b)
	}
	tt := ui.NewTester(n.view, b.Width, b.Height)
	if !tt.HasText(n.req.Text) {
		t.Fatal(tt.Texts())
	}
	swatch := ui.RGB(255, 0, 0)
	n.req = toastReq{Text: "#FF0000", Swatch: &swatch}
	b = n.req.bounds(area)
	tt.SetSize(b.Width, b.Height)
	tt.Frame()
	if tt.HasText("已复制到剪贴板") || !tt.HasText("#FF0000") {
		t.Fatal(tt.Texts())
	}
	img := tt.Image()
	scale := float32(2)
	tt.SetScale(scale)
	tt.Frame()
	img = tt.Image()
	red := scanInk(img, 0, img.Bounds().Dy(), func(r, g, b uint8) bool {
		return r > 180 && g < 80 && b < 80
	})
	if !red.ok {
		t.Fatal("swatch not rendered")
	}
	sw := float32(red.maxX-red.minX+1) / scale
	sh := float32(red.maxY-red.minY+1) / scale
	if sw < 27 || sw > 29 || sh < 27 || sh > 29 {
		t.Fatalf("swatch %.2f×%.2f DIP, want 28×28", sw, sh)
	}
	calls := 0
	n.req = toastReq{Text: "已保存截图", Detail: "shot.png", ActionLabel: "在访达中显示", OnAction: func() { calls++ }}
	b = n.req.bounds(area)
	tt.SetSize(b.Width, b.Height)
	tt.Frame()
	if !tt.HasText("shot.png") || tt.HasText("#FF0000") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click(n.req.ActionLabel); err != nil || calls != 1 {
		t.Fatalf("%v, calls=%d", err, calls)
	}
}

func TestToastInkCenteredSingleLine(t *testing.T) {
	area := mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}
	for _, text := range []string{"已复制到剪贴板", "已恢复所有穿透贴图"} {
		n := toastHUD{req: toastReq{Text: text}}
		_, _, img := renderToast(t, &n, area)
		assertSymmetricInk(t, text, img, 2)
		assertSymmetricVerticalInk(t, text, img, 2)
	}
}

func TestToastInkCenteredTwoLines(t *testing.T) {
	area := mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}
	cases := []struct{ text, detail string }{
		{"已复制全屏截图", "2560 × 1440"},
		{"文字识别", "没有识别到文字"},
	}
	for _, tc := range cases {
		n := toastHUD{req: toastReq{Text: tc.text, Detail: tc.detail}}
		_, b, img := renderToast(t, &n, area)
		if b.Height != 62 {
			t.Fatalf("%s: height=%d want 62", tc.text, b.Height)
		}
		midY := img.Bounds().Dy() / 2
		for _, part := range []struct {
			name string
			y0   int
			y1   int
		}{
			{"text", 0, midY},
			{"detail", midY, img.Bounds().Dy()},
		} {
			bx := scanInk(img, part.y0, part.y1, isToastInk)
			if !bx.ok {
				t.Fatalf("%s/%s: no ink", tc.text, part.name)
			}
			left, right, _, _ := inkMargins(bx, img, 2)
			if diff := absF(right - left); diff > 2.0 {
				t.Fatalf("%s/%s: L=%.2f R=%.2f diff=%.2f", tc.text, part.name, left, right, diff)
			}
		}
		assertSymmetricVerticalInk(t, tc.text, img, 2)
	}
}

func swatchDims(t *testing.T, img *image.RGBA, scale float32) (w, h float32, box inkBounds) {
	t.Helper()
	box = scanInk(img, 0, img.Bounds().Dy(), isSwatchBlue)
	if !box.ok {
		t.Fatal("swatch not found")
	}
	return float32(box.maxX-box.minX+1) / scale, float32(box.maxY-box.minY+1) / scale, box
}

func TestToastSwatchCenteredAndUncompressed(t *testing.T) {
	area := mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}
	blue := ui.RGB(30, 144, 255)
	cases := []struct{ text, detail string }{
		{"#1E90FF", ""},
		{"rgb(30, 144, 255)", "已复制颜色"},
	}
	for _, tc := range cases {
		n := toastHUD{req: toastReq{Text: tc.text, Detail: tc.detail, Swatch: &blue}}
		_, _, img := renderToast(t, &n, area)
		assertSymmetricInk(t, tc.text, img, 2)
		sw, sh, sb := swatchDims(t, img, 2)
		if sw < 27 || sw > 29 || sh < 27 || sh > 29 {
			t.Fatalf("%s: swatch %.2f×%.2f, want 28×28", tc.text, sw, sh)
		}
		// Text ink is separated from the swatch by the 10pt gap.
		text := scanInk(img, 0, img.Bounds().Dy(), func(r, g, b uint8) bool {
			return r > 150 && g > 150 && b > 150
		})
		if !text.ok || text.minX <= sb.maxX {
			t.Fatalf("%s: text ink not found right of swatch", tc.text)
		}
		gap := float32(text.minX-sb.maxX-1) / 2
		if gap < 9 || gap > 12 {
			t.Fatalf("%s: swatch-to-text gap %.2f DIP, want ~10", tc.text, gap)
		}
	}

	// Narrow display with overflowing text keeps the swatch at 28×28.
	narrow := mygo.Rectangle{X: 0, Y: 0, Width: 160, Height: 900}
	n := toastHUD{req: toastReq{Text: strings.Repeat("已复制颜色", 10), Detail: strings.Repeat("detail ", 20), Swatch: &blue}}
	_, b, img := renderToast(t, &n, narrow)
	if b.Width > int(narrow.Width) {
		t.Fatalf("narrow toast width %d exceeds area %v", b.Width, narrow.Width)
	}
	sw, sh, _ := swatchDims(t, img, 2)
	if sw < 27 || sw > 29 || sh < 27 || sh > 29 {
		t.Fatalf("narrow swatch %.2f×%.2f, want 28×28", sw, sh)
	}
}

func TestToastActionTightAndClickable(t *testing.T) {
	area := mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}
	calls := 0
	n := toastHUD{req: toastReq{
		Text:        "已保存截图",
		Detail:      "InfiShot_2026-12-17_15-58-00.png",
		ActionLabel: "在访达中显示",
		OnAction:    func() { calls++ },
	}}
	tt, b, img := renderToast(t, &n, area)
	assertSymmetricInk(t, "action", img, 2)
	if b.Width >= 380 {
		t.Fatalf("action toast width %d, want < 380", b.Width)
	}
	if err := tt.Click(n.req.ActionLabel); err != nil || calls != 1 {
		t.Fatalf("click: %v, calls=%d", err, calls)
	}

	// Very long filename saturates at the 500 DIP cap and the button stays clickable.
	calls = 0
	n.req = toastReq{
		Text:        "已保存截图",
		Detail:      strings.Repeat("a", 180) + ".png",
		ActionLabel: "在访达中显示",
		OnAction:    func() { calls++ },
	}
	tt, b, _ = renderToast(t, &n, area)
	if b.Width > 500 {
		t.Fatalf("capped action toast width %d > 500", b.Width)
	}
	if err := tt.Click(n.req.ActionLabel); err != nil || calls != 1 {
		t.Fatalf("capped click: %v, calls=%d", err, calls)
	}
}

func TestToastErrorAndNewlineDetail(t *testing.T) {
	area := mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}
	n := toastHUD{req: toastReq{Text: "复制失败", Detail: "permission denied", Kind: toastError}}
	_, _, img := renderToast(t, &n, area)
	assertSymmetricInk(t, "error", img, 2)

	first := n.req.bounds(area)
	n.req.Detail = "first line only\nsecond line that is much longer and must not widen the toast"
	withNewline := n.req.bounds(area)
	if withNewline != first {
		t.Fatalf("newline detail changed bounds: %+v vs %+v", withNewline, first)
	}
	_, _, img = renderToast(t, &n, area)
	assertSymmetricInk(t, "newline detail", img, 2)
}

func TestToastTesterReuseNarrowSwitch(t *testing.T) {
	area := mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}
	calls := 0
	n := toastHUD{req: toastReq{
		Text:        "已保存截图",
		Detail:      strings.Repeat("a", 180) + ".png",
		ActionLabel: "在访达中显示",
		OnAction:    func() { calls++ },
	}}
	tt, b, _ := renderToast(t, &n, area)
	if b.Width != 500 {
		t.Fatalf("wide toast width %d, want 500", b.Width)
	}
	n.req = toastReq{Text: "已复制到剪贴板"}
	b = n.req.bounds(area)
	tt.SetSize(b.Width, b.Height)
	tt.Frame()
	img := tt.Image()
	assertSymmetricInk(t, "reused narrow", img, 2)
	assertSymmetricVerticalInk(t, "reused narrow", img, 2)
	if calls != 0 {
		t.Fatalf("unexpected action call %d", calls)
	}
}
