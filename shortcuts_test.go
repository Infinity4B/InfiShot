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
	m.system = func() map[hotKey]bool { return nil }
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
	m.system = func() map[hotKey]bool { reads++; return map[hotKey]bool{key: true} }
	m.probe = func(hotKey) error { probes++; return errExclusive }
	if m.CheckAccelerator("ocrShortcut", cfg.CaptureShortcut).state != conflictInternal || reads != 0 {
		t.Fatal(reads)
	}
	m.Suspend()
	cfg.OCRShortcut = ""
	cfg.PinClipboardShortcut = ""
	m.Reconcile(cfg)
	m.Resume()
	if m.status["captureShortcut"].state != conflictSystem || probes != 0 {
		t.Fatal(m.status)
	}
	m.system = func() map[hotKey]bool { return nil }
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
