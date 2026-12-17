package main

import (
	"bytes"
	"errors"
	"image/png"
	"testing"
	"time"

	"github.com/Infinity4B/infishot/internal/ocr"
)

func TestSensitiveSpans(t *testing.T) {
	for _, value := range []string{
		"sk-proj-AbC12DE345fg6789abcd", "ghp_0123abcd4567efgh89ijklmn", "AKIAIOSFODNN7EXAMPLE", "xoxb-123456789-987654321-AbCdEf",
		"test+tag@example.co.uk", "13812345678", "139 1234 5678", "192.168.1.1", "2001:db8::1", "fe80::", "2001:db8:1::", "+86 13812345678", "::1", "::ffff:192.0.2.128",
		"11010519491231002X", "11010519491231002x", "4111111111111111", "5555 5555 5555 4444",
	} {
		text := "📌测试：" + value + "，完成"
		hits := findSensitiveSpans(text)
		if len(hits) != 1 || string([]rune(text)[hits[0].start:hits[0].end]) != value {
			t.Errorf("%s → %v", value, hits)
		}
	}
	for _, v := range []string{"1.2.3", "2026-12-17", "20261217", "123456", "12:30:00", "999.123.1.2", "138123456789", "110105194912310021", "4111111111111112", "sk-short", "ghp_abc", "AKIA1234"} {
		if len(findSensitiveSpans(v)) > 0 {
			t.Errorf("false match %q", v)
		}
	}
}

func TestRedactionBatch(t *testing.T) {
	line := ocr.Line{Text: "邮件：a@example.com 电话 13812345678", Box: ocr.Rect{X: .1, Y: .2, W: .8, H: .1}}
	result := ocr.Result{Lines: []ocr.Line{line}}
	sel := rect{20, 30, 500, 200}
	for _, kind := range []tool{toolBlur, toolMosaic} {
		c := newAnnotationCanvas(nil, 2, sel)
		c.pick(toolRect)
		gesture(&c, 30, 40, 70, 80)
		roundTrip(t, &c, func() {
			if n := c.redact(result, sel, kind, 2); n != 2 {
				t.Fatalf("got %d masks", n)
			}
		})
		boxes := glyphBoxes(line, []rune(line.Text))
		for i, s := range c.shapes[1:] {
			if s.tool != kind || s.size != sizes[kind][2] {
				t.Fatal("style")
			}
			first := []int{3, 20}[i]
			if d := abs(s.box().X - (sel.X + float32(boxes[first].X)*sel.W - 2)); d > .01 || s.box().Y != 68 || s.box().H != 24 {
				t.Fatalf("mask %d: %+v delta %v", i, s.box(), d)
			}
		}
		if c.shapes[1].box().right() >= c.shapes[2].box().X {
			t.Fatal("masked unrelated text")
		}
	}
}

func TestRedactionLateResult(t *testing.T) {
	o, _ := selected(t)
	result := ocr.Result{Lines: []ocr.Line{{Text: "a@example.com", Box: ocr.Rect{W: .5, H: .1}}}}
	o.redacting = true
	o.finishRedaction(rect{}, toolMosaic, 1, result, nil)
	if len(o.shapes) > 0 || o.redacting {
		t.Fatal("stale selection")
	}
	o.finishRedaction(o.sel, toolMosaic, 1, result, errors.New("worker failure"))
	if len(o.shapes) > 0 || o.redactNote == "" {
		t.Fatal("failure")
	}
	o.done = true
	o.finishRedaction(o.sel, toolMosaic, 1, result, nil)
	if len(o.shapes) > 0 || o.stack.canUndo() {
		t.Fatal("closed overlay")
	}
}

func TestRedactionWorkerDelivery(t *testing.T) {
	o, _ := selected(t)
	updates := make(chan func(), 1)
	o.a.cfg.OCRLanguages = []string{"zh-Hans"}
	o.a.ocrRecognize = func(data []byte, langs ...string) (ocr.Result, error) {
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != 400 || cfg.Height != 240 || len(langs) != 1 || langs[0] != "zh-Hans" {
			return ocr.Result{}, errors.New("wrong worker input")
		}
		return ocr.Result{Lines: []ocr.Line{{Text: "a@example.com", Box: ocr.Rect{W: .5, H: .1}}}}, nil
	}
	o.startRedaction(toolBlur, func(fn func()) { updates <- fn })
	if !o.redacting {
		t.Fatal("missing loading state")
	}
	o.finish(actCopy)
	if o.done {
		t.Fatal("exported before masking")
	}
	select {
	case fn := <-updates:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("delivery timeout")
	}
	if o.redacting || len(o.shapes) != 1 || o.shapes[0].tool != toolBlur {
		t.Fatal(o.redactNote)
	}
}
