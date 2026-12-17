package main

import (
	"errors"
	"image"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Infinity4B/infishot/internal/ocr"
)

func TestShouldSilentOCRMatrix(t *testing.T) {
	smallRect := image.Rect(0, 0, 400, 120)    // 48,000 px² <= 180,000
	boundaryRect := image.Rect(0, 0, 600, 300) // 180,000 px² == threshold
	largeRect := image.Rect(0, 0, 1200, 800)   // 960,000 px² > threshold
	emptyRect := image.Rectangle{}             // invalid/empty
	emptyRes := ocr.Result{}
	shortRes := ocr.Result{Lines: []ocr.Line{
		{Text: "ERROR 404", Box: ocr.Rect{X: 0.1, Y: 0.1, W: 0.4, H: 0.1}},
		{Text: "Not Found", Box: ocr.Rect{X: 0.1, Y: 0.3, W: 0.4, H: 0.1}},
	}}
	// Exactly 3 lines and 160 runes.
	exactLimitRes := ocr.Result{Lines: []ocr.Line{
		{Text: strings.Repeat("a", 50), Box: ocr.Rect{X: 0.1, Y: 0.1, W: 0.8, H: 0.1}},
		{Text: strings.Repeat("b", 50), Box: ocr.Rect{X: 0.1, Y: 0.4, W: 0.8, H: 0.1}},
		{Text: strings.Repeat("c", 58), Box: ocr.Rect{X: 0.1, Y: 0.7, W: 0.8, H: 0.1}}, // 50+1+50+1+58 = 160 runes
	}}
	tooManyLinesRes := ocr.Result{Lines: []ocr.Line{
		{Text: "line 1", Box: ocr.Rect{X: 0.1, Y: 0.1, W: 0.3, H: 0.1}},
		{Text: "line 2", Box: ocr.Rect{X: 0.1, Y: 0.3, W: 0.3, H: 0.1}},
		{Text: "line 3", Box: ocr.Rect{X: 0.1, Y: 0.5, W: 0.3, H: 0.1}},
		{Text: "line 4", Box: ocr.Rect{X: 0.1, Y: 0.7, W: 0.3, H: 0.1}},
	}}
	tooLongTextRes := ocr.Result{Lines: []ocr.Line{
		{Text: strings.Repeat("字", 161), Box: ocr.Rect{X: 0.1, Y: 0.1, W: 0.9, H: 0.1}},
	}}
	// Two segments on the same row count as 1 logical row, so 3 rows total stays short.
	sameRowSegmentsRes := ocr.Result{Lines: []ocr.Line{
		{Text: "hello", Box: ocr.Rect{X: 0.1, Y: 0.1, W: 0.2, H: 0.1}},
		{Text: "world", Box: ocr.Rect{X: 0.4, Y: 0.11, W: 0.2, H: 0.1}},
		{Text: "row 2", Box: ocr.Rect{X: 0.1, Y: 0.4, W: 0.2, H: 0.1}},
		{Text: "row 3", Box: ocr.Rect{X: 0.1, Y: 0.7, W: 0.2, H: 0.1}},
	}}

	cases := []struct {
		name   string
		mode   string
		invert bool
		rect   image.Rectangle
		res    ocr.Result
		want   bool
	}{
		// always_silent
		{"always_silent_small", ocrDisplayAlwaysSilent, false, smallRect, emptyRes, true},
		{"always_silent_large_long", ocrDisplayAlwaysSilent, false, largeRect, tooLongTextRes, true},
		{"always_silent_invert", ocrDisplayAlwaysSilent, true, smallRect, shortRes, false},
		{"always_silent_large_invert", ocrDisplayAlwaysSilent, true, largeRect, tooManyLinesRes, false},

		// always_popup
		{"always_popup_small", ocrDisplayAlwaysPopup, false, smallRect, shortRes, false},
		{"always_popup_large", ocrDisplayAlwaysPopup, false, largeRect, emptyRes, false},
		{"always_popup_invert", ocrDisplayAlwaysPopup, true, smallRect, shortRes, true},
		{"always_popup_large_long_invert", ocrDisplayAlwaysPopup, true, largeRect, tooLongTextRes, true},

		// auto (pre-OCR area check)
		{"auto_pre_small", ocrDisplayAuto, false, smallRect, emptyRes, true},
		{"auto_pre_boundary", ocrDisplayAuto, false, boundaryRect, emptyRes, true},
		{"auto_pre_large", ocrDisplayAuto, false, largeRect, emptyRes, false},
		{"auto_pre_empty_rect", ocrDisplayAuto, false, emptyRect, emptyRes, false},
		{"auto_pre_small_invert", ocrDisplayAuto, true, smallRect, emptyRes, false},
		{"auto_pre_large_invert", ocrDisplayAuto, true, largeRect, emptyRes, true},

		// auto (post-OCR text check)
		{"auto_post_short", ocrDisplayAuto, false, smallRect, shortRes, true},
		{"auto_post_exact_limit", ocrDisplayAuto, false, smallRect, exactLimitRes, true},
		{"auto_post_same_row_segments", ocrDisplayAuto, false, smallRect, sameRowSegmentsRes, true},
		{"auto_post_large_rect_short_text", ocrDisplayAuto, false, largeRect, shortRes, true},
		{"auto_post_small_rect_too_many_lines", ocrDisplayAuto, false, smallRect, tooManyLinesRes, false},
		{"auto_post_small_rect_too_many_runes", ocrDisplayAuto, false, smallRect, tooLongTextRes, false},
		{"auto_post_short_invert", ocrDisplayAuto, true, smallRect, shortRes, false},
		{"auto_post_long_invert", ocrDisplayAuto, true, largeRect, tooManyLinesRes, true},

		// empty / unknown mode falls back to auto
		{"empty_mode_small", "", false, smallRect, emptyRes, true},
		{"unknown_mode_long", "bogus", false, smallRect, tooManyLinesRes, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldSilentOCR(tc.mode, tc.invert, tc.rect, tc.res); got != tc.want {
				t.Fatalf("shouldSilentOCR(%q, invert=%v, %v, lines=%d) = %v, want %v",
					tc.mode, tc.invert, tc.rect, len(tc.res.Lines), got, tc.want)
			}
		})
	}
}

func TestOCRPreview(t *testing.T) {
	if got := ocrPreview("  hello\n\tworld  ", 40); got != "hello world" {
		t.Fatalf("ocrPreview short = %q, want %q", got, "hello world")
	}
	longCJK := strings.Repeat("识", 45)
	got := ocrPreview(longCJK, 40)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("ocrPreview long = %q, missing ellipsis", got)
	}
	if n := utf8.RuneCountInString(got); n != 41 {
		t.Fatalf("ocrPreview rune count = %d, want 41", n)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("ocrPreview produced invalid UTF-8: %q", got)
	}
}

type ocrTestHarness struct {
	mu       sync.Mutex
	app      *app
	copied   []string
	notices  [][2]string
	opened   []*ocrOutcome
	ocrCalls int
	doneCh   chan struct{}
}

func newOCRTestHarness(mode string, res ocr.Result, err error) *ocrTestHarness {
	h := &ocrTestHarness{doneCh: make(chan struct{}, 4)}
	a := &app{cfg: config{OCRDisplayMode: mode, OCRLanguages: []string{"zh-Hans", "en-US"}}}
	a.ocrRecognize = func([]byte, ...string) (ocr.Result, error) {
		h.mu.Lock()
		h.ocrCalls++
		h.mu.Unlock()
		return res, err
	}
	a.clipboardText = func(text string) {
		h.mu.Lock()
		h.copied = append(h.copied, text)
		h.mu.Unlock()
	}
	a.notifyFn = func(title, body string) {
		h.mu.Lock()
		h.notices = append(h.notices, [2]string{title, body})
		h.mu.Unlock()
		h.doneCh <- struct{}{}
	}
	a.openOCR = func(_ *image.RGBA, _ mygo.Rectangle, prefilled *ocrOutcome) {
		h.mu.Lock()
		h.opened = append(h.opened, prefilled)
		h.mu.Unlock()
		h.doneCh <- struct{}{}
	}
	h.app = a
	return h
}

func (h *ocrTestHarness) wait(t *testing.T) {
	t.Helper()
	select {
	case <-h.doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OCR flow")
	}
}

func TestSilentOCRSuccessCopiesAndNotifies(t *testing.T) {
	longSingleLine := "错误码 E_TIMEOUT: " + strings.Repeat("细节描述", 15) // <= 160 runes, > 40 runes
	res := ocr.Result{Lines: []ocr.Line{{Text: longSingleLine, Box: ocr.Rect{X: 0.1, Y: 0.1, W: 0.8, H: 0.2}}}}
	h := newOCRTestHarness(ocrDisplayAuto, res, nil)

	img := image.NewRGBA(image.Rect(0, 0, 320, 80))
	h.app.startOCR(img, mygo.Rectangle{Width: 160, Height: 40}, false)
	h.wait(t)

	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.opened) != 0 {
		t.Fatalf("silent OCR unexpectedly opened popup: %d", len(h.opened))
	}
	if len(h.copied) != 1 || h.copied[0] != longSingleLine {
		t.Fatalf("copied = %q, want [%q]", h.copied, longSingleLine)
	}
	if len(h.notices) != 1 || h.notices[0][0] != "已复制识别文字" || h.notices[0][1] != ocrPreview(longSingleLine, ocrPreviewRunes) {
		t.Fatalf("notices = %+v", h.notices)
	}
}

func TestSilentOCREmptyAndErrorNotify(t *testing.T) {
	t.Run("empty_result", func(t *testing.T) {
		h := newOCRTestHarness(ocrDisplayAlwaysSilent, ocr.Result{}, nil)
		h.app.startOCR(image.NewRGBA(image.Rect(0, 0, 200, 60)), mygo.Rectangle{}, false)
		h.wait(t)

		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.copied) != 0 || len(h.opened) != 0 {
			t.Fatalf("empty result copied=%d opened=%d, want 0, 0", len(h.copied), len(h.opened))
		}
		if len(h.notices) != 1 || h.notices[0][1] != "没有识别到文字" {
			t.Fatalf("notices = %+v", h.notices)
		}
	})

	t.Run("ocr_error", func(t *testing.T) {
		h := newOCRTestHarness(ocrDisplayAlwaysSilent, ocr.Result{}, errors.New("vision failed"))
		h.app.startOCR(image.NewRGBA(image.Rect(0, 0, 200, 60)), mygo.Rectangle{}, false)
		h.wait(t)

		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.copied) != 0 || len(h.opened) != 0 {
			t.Fatalf("error copied=%d opened=%d, want 0, 0", len(h.copied), len(h.opened))
		}
		if len(h.notices) != 1 || h.notices[0][0] != "文字识别失败" || h.notices[0][1] != "vision failed" {
			t.Fatalf("notices = %+v", h.notices)
		}
	})
}

func TestAutoSilentLongTextFallsBackToPrefilledPopup(t *testing.T) {
	longRes := ocr.Result{Lines: []ocr.Line{
		{Text: "第一行内容", Box: ocr.Rect{X: 0.1, Y: 0.1, W: 0.8, H: 0.1}},
		{Text: "第二行内容", Box: ocr.Rect{X: 0.1, Y: 0.3, W: 0.8, H: 0.1}},
		{Text: "第三行内容", Box: ocr.Rect{X: 0.1, Y: 0.5, W: 0.8, H: 0.1}},
		{Text: "第四行超出静默阈值", Box: ocr.Rect{X: 0.1, Y: 0.7, W: 0.8, H: 0.1}},
	}}
	h := newOCRTestHarness(ocrDisplayAuto, longRes, nil)

	// Small selection starts in background silent mode, then falls back to
	// popup once it discovers > 3 lines, without repeating OCR.
	h.app.startOCR(image.NewRGBA(image.Rect(0, 0, 300, 120)), mygo.Rectangle{Width: 150, Height: 60}, false)
	h.wait(t)

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ocrCalls != 1 {
		t.Fatalf("ocrCalls = %d, want 1 (no duplicate OCR)", h.ocrCalls)
	}
	if len(h.copied) != 0 || len(h.notices) != 0 {
		t.Fatalf("fallback unexpectedly copied=%d notices=%d", len(h.copied), len(h.notices))
	}
	if len(h.opened) != 1 || h.opened[0] == nil {
		t.Fatalf("expected 1 prefilled popup, got %+v", h.opened)
	}
	if got := h.opened[0].res.Text(); got != longRes.Text() {
		t.Fatalf("prefilled text = %q, want %q", got, longRes.Text())
	}
}

func TestAlwaysModesAndOptionInvertFlow(t *testing.T) {
	longRes := ocr.Result{Lines: []ocr.Line{
		{Text: "l1", Box: ocr.Rect{Y: 0.1, H: 0.1}},
		{Text: "l2", Box: ocr.Rect{Y: 0.3, H: 0.1}},
		{Text: "l3", Box: ocr.Rect{Y: 0.5, H: 0.1}},
		{Text: "l4", Box: ocr.Rect{Y: 0.7, H: 0.1}},
	}}
	shortRes := ocr.Result{Lines: []ocr.Line{{Text: "ok", Box: ocr.Rect{Y: 0.1, H: 0.1}}}}
	largeImg := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	smallImg := image.NewRGBA(image.Rect(0, 0, 200, 80))

	t.Run("always_silent_ignores_length", func(t *testing.T) {
		h := newOCRTestHarness(ocrDisplayAlwaysSilent, longRes, nil)
		h.app.startOCR(largeImg, mygo.Rectangle{}, false)
		h.wait(t)
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.opened) != 0 || len(h.copied) != 1 || h.copied[0] != longRes.Text() {
			t.Fatalf("opened=%d copied=%q", len(h.opened), h.copied)
		}
	})

	t.Run("always_silent_option_inverts_to_popup", func(t *testing.T) {
		h := newOCRTestHarness(ocrDisplayAlwaysSilent, shortRes, nil)
		h.app.startOCR(smallImg, mygo.Rectangle{}, true)
		h.wait(t)
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.opened) != 1 || h.opened[0] != nil || h.ocrCalls != 0 {
			t.Fatalf("expected immediate popup without silent OCR, opened=%+v ocrCalls=%d", h.opened, h.ocrCalls)
		}
	})

	t.Run("always_popup_option_inverts_to_silent", func(t *testing.T) {
		h := newOCRTestHarness(ocrDisplayAlwaysPopup, longRes, nil)
		h.app.startOCR(largeImg, mygo.Rectangle{}, true)
		h.wait(t)
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.opened) != 0 || len(h.copied) != 1 || h.copied[0] != longRes.Text() {
			t.Fatalf("opened=%d copied=%q", len(h.opened), h.copied)
		}
	})

	t.Run("auto_large_option_inverts_to_silent", func(t *testing.T) {
		h := newOCRTestHarness(ocrDisplayAuto, shortRes, nil)
		h.app.startOCR(largeImg, mygo.Rectangle{}, true)
		h.wait(t)
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.opened) != 0 || len(h.copied) != 1 || h.copied[0] != "ok" {
			t.Fatalf("opened=%d copied=%q", len(h.opened), h.copied)
		}
	})
}

func TestOverlayPassesOptionModifierToOCR(t *testing.T) {
	shortRes := ocr.Result{Lines: []ocr.Line{{Text: "hello", Box: ocr.Rect{Y: 0.1, H: 0.1}}}}

	newWiredOverlay := func(ocrOnly bool) (*overlay, *ui.Tester, *ocrTestHarness) {
		h := newOCRTestHarness(ocrDisplayAuto, shortRes, nil)
		o, tt := testOverlay()
		o.a = h.app
		o.ocrOnly = ocrOnly
		// Small selection: 100×60 DIPs @ scale 2 = 200×120 px = 24,000 px² (silent in auto).
		if !ocrOnly {
			o.sel, o.has = rect{100, 100, 100, 60}, true
		}
		tt.Frame()
		return o, tt, h
	}

	t.Run("cmd_o_is_not_inverted", func(t *testing.T) {
		_, tt, h := newWiredOverlay(false)
		tt.Key(ui.Cmd, ui.KeyO)
		h.wait(t)
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.copied) != 1 || len(h.opened) != 0 {
			t.Fatalf("Cmd+O on small selection: copied=%d opened=%d, want 1, 0", len(h.copied), len(h.opened))
		}
	})

	t.Run("alt_cmd_o_inverts_to_popup", func(t *testing.T) {
		_, tt, h := newWiredOverlay(false)
		tt.Key(ui.Cmd|ui.Alt, ui.KeyO)
		h.wait(t)
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.opened) != 1 || len(h.copied) != 0 {
			t.Fatalf("Option+Cmd+O on small selection: opened=%d copied=%d, want 1, 0", len(h.opened), len(h.copied))
		}
	})

	t.Run("toolbar_button_respects_alt_modifier", func(t *testing.T) {
		_, tt, h := newWiredOverlay(false)
		if err := tt.ClickWith(ui.Alt, "识别文字 (⌘O)"); err != nil {
			t.Fatal(err)
		}
		h.wait(t)
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.opened) != 1 || len(h.copied) != 0 {
			t.Fatalf("Option+click OCR toolbar button: opened=%d copied=%d, want 1, 0", len(h.opened), len(h.copied))
		}
	})

	t.Run("ocr_only_release_with_alt_inverts", func(t *testing.T) {
		o, _, h := newWiredOverlay(true)
		o.input(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 20, Y: 20})
		o.input(ui.InputEvent{Kind: ui.InputPointerMove, Button: 0, X: 120, Y: 80})
		o.input(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 120, Y: 80, Mods: ui.Alt})
		h.wait(t)
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.opened) != 1 || len(h.copied) != 0 {
			t.Fatalf("Option+release in ocrOnly: opened=%d copied=%d, want 1, 0", len(h.opened), len(h.copied))
		}
	})
}
