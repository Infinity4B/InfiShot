package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

type fakeLogin struct{ err error }

func (f *fakeLogin) OpenAtLogin() bool { return false }

func (f *fakeLogin) SetOpenAtLogin(bool) error { return f.err }

func settingsTester(t *testing.T) (*settingsWindow, *ui.Tester) {
	a := &app{cfg: defaultConfig(), cfgPath: filepath.Join(t.TempDir(), "config.json"), shortcuts: testShortcuts(&testRegistrar{})}
	a.shortcuts.Reconcile(a.cfg)
	w := newSettings(a, &fakeLogin{})
	w.close = func() { t.Fatal("unexpected close") }
	return w, ui.NewTester(w.view, 580, 480)
}

func settingsClick(t *testing.T, v *ui.Tester, label string) {
	t.Helper()
	if err := v.Click(label); err != nil {
		t.Fatalf("%s: %v", err, v.Texts())
	}
}

func TestSettingsTabs(t *testing.T) {
	w, v := settingsTester(t)
	for i, label := range []string{"常规", "快捷键", "标注与导出", "OCR 与贴图"} {
		settingsClick(t, v, label)
		if w.tab != i {
			t.Fatal(i, v.Texts())
		}
		if i == 1 {
			if r, ok := v.Find("无法检测其他应用共享或拦截的按键。预留项暂不注册。"); !ok || r.Y+r.H > 480 {
				t.Fatal(r, v.Texts())
			}
		}
	}
	settingsClick(t, v, "英语")
	if len(w.a.cfg.OCRLanguages) != 2 || len(w.a.shortcuts.cfg.OCRLanguages) != 2 {
		t.Fatal(w.a.cfg)
	}
	cfg, _, err := loadConfig(w.a.cfgPath)
	if err != nil || len(cfg.OCRLanguages) != 2 {
		t.Fatal(cfg, err)
	}
}

func TestSettingsRecording(t *testing.T) {
	w, v := settingsTester(t)
	settingsClick(t, v, "快捷键")
	start := func() {
		settingsClick(t, v, "录制截图")
		if !w.a.shortcuts.suspended {
			t.Fatal(v.Texts())
		}
	}
	start()
	v.Key(0, ui.KeyEscape)
	if w.a.shortcuts.suspended || w.a.cfg.CaptureShortcut != "Cmd+Ctrl+A" {
		t.Fatal(w.recording)
	}
	start()
	v.Key(ui.Ctrl|ui.Shift, ui.KeyO)
	if !v.HasText("与「截图并识别文字」重复") || w.a.shortcuts.suspended {
		t.Fatal(v.Texts())
	}
	for _, key := range []ui.Key{ui.KeyBackspace, ui.KeyDelete} {
		start()
		v.Key(ui.Alt, ui.KeyF1)
		if w.a.shortcuts.registered["captureShortcut"] != "Alt+F1" {
			t.Fatal(v.Texts())
		}
		start()
		v.Key(0, key)
		if w.a.cfg.CaptureShortcut != "" || w.a.shortcuts.suspended {
			t.Fatal(v.Texts())
		}
	}
	settingsClick(t, v, "恢复默认")
	if w.a.cfg.CaptureShortcut != "Cmd+Ctrl+A" {
		t.Fatal(w.a.cfg)
	}
	start()
	settingsClick(t, v, "常规")
	if w.a.shortcuts.suspended {
		t.Fatal("tab change left registration suspended")
	}
}

func TestSettingsRecordingModifiers(t *testing.T) {
	w, v := settingsTester(t)
	settingsClick(t, v, "快捷键")
	for _, tc := range []struct {
		mods ui.Modifiers
		key  ui.Key
	}{
		{0, ui.KeyA}, {0, ui.KeySpace}, {0, ui.KeyEnter}, {ui.Shift, ui.KeyA},
		{ui.Shift, ui.KeyBackspace}, {ui.Shift, ui.KeyDelete}, {ui.Shift, ui.KeyEscape},
	} {
		settingsClick(t, v, "录制截图")
		v.Key(tc.mods, tc.key)
		if !v.HasText("请搭配 ⌘、⌃ 或 ⌥") || w.a.cfg.CaptureShortcut != "Cmd+Ctrl+A" || w.a.shortcuts.registered["captureShortcut"] != "Cmd+Ctrl+A" {
			t.Errorf("%+v: %v", tc, v.Texts())
		}
	}
	if _, err := os.Stat(w.a.cfgPath); !os.IsNotExist(err) {
		t.Error("rejected shortcuts must not write config")
	}
	for _, tc := range []struct {
		mods ui.Modifiers
		key  ui.Key
		want string
	}{
		{0, ui.KeyF12, "F12"},
		{ui.Super, ui.KeyBackspace, "Cmd+Backspace"},
		{ui.Ctrl, ui.KeyDelete, "Ctrl+Delete"},
		{ui.Alt, ui.KeyEscape, "Alt+Escape"},
	} {
		settingsClick(t, v, "录制截图")
		v.Key(tc.mods, tc.key)
		cfg, warnings, err := loadConfig(w.a.cfgPath)
		if err != nil || len(warnings) != 0 || cfg.CaptureShortcut != tc.want || w.a.shortcuts.registered["captureShortcut"] != tc.want {
			t.Errorf("%s: saved %q, status %v, %v", tc.want, cfg.CaptureShortcut, warnings, err)
		}
	}
}

func TestSettingsOCRModeFallback(t *testing.T) {
	w, _ := settingsTester(t)
	for _, tc := range []struct{ label, want string }{
		{"始终静默", "always_silent"}, {"始终弹窗", "always_popup"}, {"未知模式", "auto"},
	} {
		w.mode = tc.label
		w.saveOCRMode()
		if w.draft.OCRDisplayMode != tc.want || w.a.cfg.OCRDisplayMode != tc.want {
			t.Errorf("%s: draft %q, applied %q", tc.label, w.draft.OCRDisplayMode, w.a.cfg.OCRDisplayMode)
		}
	}
}

func TestSettingsLoginError(t *testing.T) {
	w, v := settingsTester(t)
	for msg, want := range map[string]string{"needs an app bundle": "请从打包好的 InfiShot.app 启动，再开启开机自启。", "smRequiresApproval": "请在「系统设置 → 通用 → 登录项」中允许 InfiShot。"} {
		w.login.(*fakeLogin).err = errors.New(msg)
		settingsClick(t, v, "开机自启开关")
		if !v.HasText(want) || w.atLogin {
			t.Fatal(v.Texts())
		}
	}
}

func TestSettingsExternalWarnings(t *testing.T) {
	w, v := settingsTester(t)
	settingsClick(t, v, "快捷键")
	m := w.a.shortcuts
	k, _ := parseHotKey("Alt+F2")
	m.system = func() map[hotKey]bool { return map[hotKey]bool{k: true} }
	m.probe = func(key hotKey) error {
		if key == k {
			return errExclusive
		}
		return nil
	}
	for _, message := range []string{"macOS 已占用", "其他应用独占"} {
		settingsClick(t, v, "录制截图")
		v.Key(ui.Alt, ui.KeyF2)
		if !v.HasText(message) || m.registered["captureShortcut"] != "Cmd+Ctrl+A" {
			t.Fatal(v.Texts())
		}
		m.system = func() map[hotKey]bool { return nil }
	}
	closed := 0
	w.close = func() { closed++ }
	v.Key(0, ui.KeyEscape)
	v.Key(ui.Cmd, ui.KeyW)
	if closed != 2 {
		t.Fatal(closed)
	}
}

func TestSettingsTemplate(t *testing.T) {
	w, v := settingsTester(t)
	settingsClick(t, v, "标注与导出")
	settingsClick(t, v, "编辑文件名模板")
	v.Key(ui.Cmd, ui.KeyA)
	v.Type("Shot_{w}")
	if w.a.cfg.FilenameTemplate != "Shot_{w}" || !v.HasText("预览  Shot_1920.png") {
		t.Fatal(w.a.cfg, v.Texts())
	}
	v.Type("/")
	settingsClick(t, v, "记住标注颜色和粗细开关")
	if w.a.cfg.FilenameTemplate != "Shot_{w}" || w.a.cfg.RememberAnnotateStyle {
		t.Fatal(w.a.cfg)
	}
}
