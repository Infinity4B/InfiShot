package main

import (
	"reflect"
	"testing"
)

func TestParseInfiShotURLValid(t *testing.T) {
	cases := []struct {
		raw  string
		want urlAction
	}{
		{
			raw:  "infishot://capture",
			want: urlAction{Action: "capture"},
		},
		{
			raw:  "infishot://capture/",
			want: urlAction{Action: "capture"},
		},
		{
			raw:  "INFISHOT://Capture/?delay=0",
			want: urlAction{Action: "capture", Delay: 0},
		},
		{
			raw:  "infishot://capture?delay=5",
			want: urlAction{Action: "capture", Delay: 5},
		},
		{
			raw:  "infishot://capture?delay=30",
			want: urlAction{Action: "capture", Delay: 30},
		},
		{
			raw:  "infishot://capture?mode=fullscreen",
			want: urlAction{Action: "capture", Mode: "fullscreen"},
		},
		{
			raw:  "infishot://capture?mode=last",
			want: urlAction{Action: "capture", Mode: "last"},
		},
		{
			raw:  "InfiShot://capture?delay=3&mode=fullscreen",
			want: urlAction{Action: "capture", Delay: 3, Mode: "fullscreen"},
		},
		{
			raw:  "infishot://ocr",
			want: urlAction{Action: "ocr"},
		},
		{
			raw:  "INFISHOT://OCR/",
			want: urlAction{Action: "ocr"},
		},
		{
			raw:  "infishot://pin",
			want: urlAction{Action: "pin"},
		},
		{
			raw:  "infishot://settings",
			want: urlAction{Action: "settings"},
		},
		{
			raw:  "infishot://settings?tab=general",
			want: urlAction{Action: "settings", HasTab: true, Tab: 0, TabName: "general"},
		},
		{
			raw:  "infishot://settings?tab=shortcuts",
			want: urlAction{Action: "settings", HasTab: true, Tab: 1, TabName: "shortcuts"},
		},
		{
			raw:  "infishot://settings/?tab=export",
			want: urlAction{Action: "settings", HasTab: true, Tab: 2, TabName: "export"},
		},
		{
			raw:  "infishot://settings?tab=ocr",
			want: urlAction{Action: "settings", HasTab: true, Tab: 3, TabName: "ocr"},
		},
		{
			raw:  "infishot://toggle-pins",
			want: urlAction{Action: "toggle-pins"},
		},
		{
			raw:  "INFISHOT://Toggle-Pins/",
			want: urlAction{Action: "toggle-pins"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := parseInfiShotURL(tc.raw)
			if err != nil {
				t.Fatalf("parseInfiShotURL(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("parseInfiShotURL(%q) = %+v, want %+v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestParseInfiShotURLInvalid(t *testing.T) {
	invalid := []string{
		"",
		"   ",
		"http://capture",
		"https://infishot.app/capture",
		"file:///etc/passwd",
		"infishot2://capture",
		"infishot:",
		"infishot://",
		"infishot:///capture",
		"infishot://unknown",
		"infishot://exec",
		"infishot://open",
		"infishot://capture/extra",
		"infishot://capture/../etc/passwd",
		"infishot://capture?delay=-1",
		"infishot://capture?delay=31",
		"infishot://capture?delay=999",
		"infishot://capture?delay=abc",
		"infishot://capture?delay=+3",
		"infishot://capture?delay=",
		"infishot://capture?delay=1&delay=2",
		"infishot://capture?mode=region",
		"infishot://capture?mode=",
		"infishot://capture?foo=bar",
		"infishot://capture?cmd=ls",
		"infishot://ocr?delay=3",
		"infishot://pin?path=/etc/passwd",
		"infishot://toggle-pins?all=1",
		"infishot://settings?tab=unknown",
		"infishot://settings?tab=",
		"infishot://settings?foo=bar",
		"infishot://capture\n",
		"infishot://capture\r\n",
		"infishot://capture\x00",
		"infishot://capture?mode=last%00",
		"infishot://capture;rm",
		"infishot://capture|cat",
		"infishot://capture$(id)",
		"infishot://capture`id`",
		"infishot://capture\\test",
		"infishot://user@capture",
		"infishot://capture:8080",
		"infishot://capture#frag",
		"infishot://capture?mode=last%20now",
	}

	for _, raw := range invalid {
		t.Run(raw, func(t *testing.T) {
			if got, err := parseInfiShotURL(raw); err == nil {
				t.Fatalf("parseInfiShotURL(%q) succeeded with %+v, want error", raw, got)
			}
		})
	}
}

func TestHandleURLColdStartQueueAndPermissions(t *testing.T) {
	var dispatched []urlAction
	a := &app{
		dispatch: func(fn func()) { fn() },
		urlDispatchFn: func(act urlAction) {
			dispatched = append(dispatched, act)
		},
	}

	// URLs received before ready() must be buffered in order.
	a.handleURL("infishot://settings?tab=shortcuts")
	a.handleURL("infishot://invalid-action")
	a.handleURL("infishot://capture?mode=fullscreen")
	if len(dispatched) != 0 {
		t.Fatalf("URLs dispatched before ready: %+v", dispatched)
	}

	a.markReadyAndFlushURLs()
	want := []urlAction{
		{Action: "settings", HasTab: true, Tab: 1, TabName: "shortcuts"},
		{Action: "capture", Mode: "fullscreen"},
	}
	if !reflect.DeepEqual(dispatched, want) {
		t.Fatalf("flushed URLs = %+v, want %+v", dispatched, want)
	}

	// Post-ready URLs dispatch immediately.
	a.handleURL("infishot://toggle-pins")
	if len(dispatched) != 3 || dispatched[2].Action != "toggle-pins" {
		t.Fatalf("post-ready URL not dispatched: %+v", dispatched)
	}
}

func TestExecuteURLCaptureChecksMayCapture(t *testing.T) {
	mayCalls := 0
	started := 0
	a := &app{
		dispatch: func(fn func()) { fn() },
		mayCaptureFn: func() bool {
			mayCalls++
			return false
		},
		startCaptureFn: func(bool) { started++ },
	}
	a.markReadyAndFlushURLs()

	a.handleURL("infishot://capture?mode=fullscreen")
	a.handleURL("infishot://capture?mode=last")
	a.handleURL("infishot://capture?delay=3")
	if mayCalls != 3 || started != 0 {
		t.Fatalf("mayCalls=%d started=%d, want 3 and 0", mayCalls, started)
	}
}

func TestExecuteURLTogglePinsRouting(t *testing.T) {
	// 1. Custom hook takes precedence when set.
	hookCalls := 0
	a := &app{
		dispatch:     func(fn func()) { fn() },
		togglePinsFn: func() { hookCalls++ },
	}
	a.markReadyAndFlushURLs()
	a.handleURL("infishot://toggle-pins")
	if hookCalls != 1 {
		t.Fatalf("togglePinsFn calls = %d, want 1", hookCalls)
	}

	// 2. Without hook, routes directly to #16's toggleAllPinsVisible().
	a2 := &app{
		dispatch: func(fn func()) { fn() },
		pins:     []*pin{{hidden: false}, {hidden: true}},
	}
	a2.markReadyAndFlushURLs()
	a2.handleURL("infishot://toggle-pins")
	// Pins without native windows are safely skipped without panic, and tray rebuild is safe with nil tray.
	if a2.togglePinsLabel() != "显示所有贴图" {
		t.Fatalf("unexpected togglePinsLabel = %q", a2.togglePinsLabel())
	}
}
