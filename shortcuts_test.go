package main

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

type testRegistrar struct {
	calls []string
	err   error
}

func (r *testRegistrar) Register(acc string, fn func()) error {
	r.calls = append(r.calls, "+"+acc)
	return r.err
}

func (r *testRegistrar) Unregister(acc string) { r.calls = append(r.calls, "-"+acc) }

func testShortcuts(r *testRegistrar) *shortcutManager {
	m := newShortcutManager(r, map[string]func(){"captureShortcut": func() {}, "ocrShortcut": func() {}, "pinClipboardShortcut": func() {}})
	m.system = func() map[hotKey]string { return nil }
	m.probe = func(hotKey) error { return nil }
	return m
}

func TestAccelerator(t *testing.T) {
	for _, tc := range []struct {
		ev   ui.InputEvent
		want string
	}{
		{ui.InputEvent{PhysicalKey: ui.KeyA, Key: ui.KeyQ, Mods: ui.Super | ui.Ctrl}, "Cmd+Ctrl+A"},
		{ui.InputEvent{Code: ui.CodeDigit0, Mods: ui.Alt | ui.Shift}, "Alt+Shift+0"},
		{ui.InputEvent{Code: ui.CodeKeyZ, Mods: ui.Ctrl}, "Ctrl+Z"},
		{ui.InputEvent{Key: ui.KeyComma, Mods: ui.Super}, "Cmd+,"},
		{ui.InputEvent{Code: ui.CodeF12}, "F12"},
		{ui.InputEvent{Code: ui.CodeShiftLeft}, ""},
	} {
		tc.ev.Kind = ui.InputKeyDown
		if got := accelerator(tc.ev); got != tc.want {
			t.Errorf("%+v: %q want %q", tc.ev, got, tc.want)
		}
	}
}

func TestGlobalShortcutModifiers(t *testing.T) {
	r := &testRegistrar{}
	m := testShortcuts(r)
	for _, acc := range []string{"A", "F", "Space", "Enter", "Shift+A", "Shift+Space", "Shift+Up", "F21"} {
		if st := m.CheckAccelerator("captureShortcut", acc); st.state != registerError {
			t.Errorf("%s accepted: %+v", acc, st)
		}
		m.Reconcile(config{CaptureShortcut: acc})
	}
	if len(r.calls) != 0 {
		t.Errorf("invalid shortcuts reached registrar: %v", r.calls)
	}
	valid := []string{"Cmd+Backspace", "Ctrl+Enter", "Alt+Space", "Shift+F12"}
	for i := 1; i <= 20; i++ {
		valid = append(valid, fmt.Sprintf("F%d", i))
	}
	for _, acc := range valid {
		if st := m.CheckAccelerator("captureShortcut", acc); st.state != shortcutOK {
			t.Errorf("%s rejected: %+v", acc, st)
		}
	}
}

func TestReconcileSwapSuspend(t *testing.T) {
	r := &testRegistrar{}
	m := testShortcuts(r)
	cfg := defaultConfig()
	m.Reconcile(cfg)
	m.Reconcile(cfg)
	if !slices.Equal(r.calls, []string{"+Cmd+Ctrl+A", "+Ctrl+Shift+O", "+Ctrl+Shift+V"}) {
		t.Fatal(r.calls)
	}
	r.calls = nil
	cfg.CaptureShortcut, cfg.OCRShortcut = cfg.OCRShortcut, cfg.CaptureShortcut
	m.Reconcile(cfg)
	if !slices.Equal(r.calls, []string{"-Cmd+Ctrl+A", "-Ctrl+Shift+O", "+Ctrl+Shift+O", "+Cmd+Ctrl+A"}) {
		t.Fatal(r.calls)
	}
	r.calls = nil
	m.Suspend()
	m.Suspend()
	cfg.CaptureShortcut = ""
	m.Reconcile(cfg)
	if len(m.registered) != 0 || len(r.calls) != 3 {
		t.Fatal(r.calls)
	}
	m.Resume()
	m.Resume()
	if !slices.Equal(r.calls[3:], []string{"+Cmd+Ctrl+A", "+Ctrl+Shift+V"}) || m.status["captureShortcut"].state != shortcutEmpty {
		t.Fatal(r.calls)
	}
}

func TestShortcutPriority(t *testing.T) {
	r := &testRegistrar{}
	m := testShortcuts(r)
	cfg := defaultConfig()
	cfg.OCRShortcut = "Control+CmdOrCtrl+a"
	m.Reconcile(cfg)
	if m.status["ocrShortcut"].state != conflictInternal {
		t.Fatal(m.status)
	}
	key, _ := parseHotKey("Cmd+Ctrl+A")
	var reads, probes int
	m.system = func() map[hotKey]string { reads++; return map[hotKey]string{key: "聚焦搜索"} }
	m.probe = func(hotKey) error { probes++; return errExclusive }
	if m.CheckAccelerator("ocrShortcut", cfg.CaptureShortcut).state != conflictInternal || reads != 0 {
		t.Fatal(reads)
	}
	m.Suspend()
	cfg.OCRShortcut = ""
	cfg.PinClipboardShortcut = ""
	m.Reconcile(cfg)
	m.Resume()
	if st := m.status["captureShortcut"]; st.state != conflictSystem || st.detail != "macOS 已占用（聚焦搜索）" || probes != 0 {
		t.Fatal(m.status)
	}
	m.system = func() map[hotKey]string { return nil }
	m.Reconcile(cfg)
	if m.status["captureShortcut"].state != conflictExclusive || probes != 1 {
		t.Fatal(m.status)
	}
	m.probe = func(hotKey) error { return nil }
	r.err = errors.New("backend")
	m.Reconcile(cfg)
	if m.status["captureShortcut"].state != registerError || len(m.registered) > 0 {
		t.Fatal(m.status)
	}
}

func TestSymbolicHotKeyNameMapping(t *testing.T) {
	want := map[int]string{
		28:  "系统截屏（全屏保存）",
		29:  "系统截屏（全屏复制）",
		30:  "系统截屏（选区保存）",
		31:  "系统截屏（选区复制）",
		32:  "调度中心",
		36:  "显示桌面",
		60:  "切换上一个输入源",
		61:  "切换输入源菜单",
		64:  "聚焦搜索",
		65:  "访达搜索窗口",
		184: "系统截屏与录屏选项",
	}
	for id, name := range want {
		if got := symbolicHotKeyName(id); got != name {
			t.Errorf("symbolicHotKeyName(%d) = %q, want %q", id, got, name)
		}
	}
	if got := symbolicHotKeyName(99999); got != "" {
		t.Errorf("unknown id mapped to %q, want empty", got)
	}
	// Default system chord lookup also resolves cleanly.
	k, _ := parseHotKey("Cmd+Space")
	if got := defaultSystemHotKeyName(k); got != "聚焦搜索" {
		t.Errorf("defaultSystemHotKeyName(Cmd+Space) = %q, want 聚焦搜索", got)
	}
	k4, _ := parseHotKey("Cmd+Shift+4")
	if got := defaultSystemHotKeyName(k4); got != "系统截屏（选区保存）" {
		t.Errorf("defaultSystemHotKeyName(Cmd+Shift+4) = %q, want 系统截屏（选区保存）", got)
	}
}

func TestShortcutPresetsValidAndZeroInternalConflict(t *testing.T) {
	if len(shortcutPresets) < 3 {
		t.Fatalf("expected at least 3 presets, got %d", len(shortcutPresets))
	}
	for _, preset := range shortcutPresets {
		t.Run(preset.id, func(t *testing.T) {
			cfg := defaultConfig()
			if !applyShortcutPreset(&cfg, preset.name) {
				t.Fatalf("applyShortcutPreset(%q) returned false", preset.name)
			}
			seen := map[hotKey]string{}
			for _, s := range shortcutSpecs {
				acc := *s.field(&cfg)
				if acc == "" {
					continue
				}
				k, err := parseHotKey(acc)
				if err != nil {
					t.Fatalf("preset %q %s (%q) invalid: %v", preset.name, s.id, acc, err)
				}
				if prev, dup := seen[k]; dup {
					t.Fatalf("preset %q internal conflict between %s and %s (%q)", preset.name, prev, s.id, acc)
				}
				seen[k] = s.id
				if sysName := defaultSystemHotKeyName(k); sysName != "" {
					t.Fatalf("preset %q %s (%q) collides with default macOS shortcut %q", preset.name, s.id, acc, sysName)
				}
			}

			r := &testRegistrar{}
			m := newShortcutManager(r, map[string]func(){
				"captureShortcut":      func() {},
				"ocrShortcut":          func() {},
				"pinClipboardShortcut": func() {},
				"fullscreenShortcut":   func() {},
				"lastRegionShortcut":   func() {},
				"delayCaptureShortcut": func() {},
				"togglePinsShortcut":   func() {},
			})
			m.system = func() map[hotKey]string { return nil }
			m.probe = func(hotKey) error { return nil }
			m.Reconcile(cfg)
			for _, s := range shortcutSpecs {
				st := m.status[s.id]
				if st.state != shortcutOK && st.state != shortcutEmpty {
					t.Fatalf("preset %q %s reconcile status = %+v", preset.name, s.id, st)
				}
			}
		})
	}
}

func TestShortcutRecheck(t *testing.T) {
	r := &testRegistrar{}
	m := testShortcuts(r)
	cfg := defaultConfig()
	m.Reconcile(cfg)
	if m.status["captureShortcut"].state != shortcutOK {
		t.Fatalf("initial status = %+v", m.status["captureShortcut"])
	}

	// Simulate a system shortcut later grabbing Cmd+Ctrl+A.
	k, _ := parseHotKey(cfg.CaptureShortcut)
	m.system = func() map[hotKey]string { return map[hotKey]string{k: "系统截屏（选区保存）"} }
	m.Recheck()
	if st := m.status["captureShortcut"]; st.state != conflictSystem || st.detail != "macOS 已占用（系统截屏（选区保存））" {
		t.Fatalf("after Recheck status = %+v", st)
	}

	// System releases it -> Recheck recovers registration.
	m.system = func() map[hotKey]string { return nil }
	m.Recheck()
	if st := m.status["captureShortcut"]; st.state != shortcutOK || m.registered["captureShortcut"] != cfg.CaptureShortcut {
		t.Fatalf("after recovery Recheck status = %+v, registered=%v", st, m.registered)
	}
}
