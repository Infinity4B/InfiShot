package main

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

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
	r, g, blue, _ := tt.Image().At(28, b.Height/2).RGBA()
	if r < 60000 || g > 5000 || blue > 5000 {
		t.Fatalf("swatch %v %v %v", r, g, blue)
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
