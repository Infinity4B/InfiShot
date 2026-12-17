package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeFixture(t *testing.T, data string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestConfigFieldIsolation(t *testing.T) {
	p := writeFixture(t, `{"captureShortcut":"Alt+F1","pinClipboardShortcut":"","saveDir":"/tmp/my shots","ocrLanguages":["ja-JP"],"ocrAutoCopy":true,"snap":"bad","unknown":false}`)
	cfg, warnings, err := loadConfig(p)
	want := defaultConfig()
	want.CaptureShortcut = "Alt+F1"
	want.PinClipboardShortcut = ""
	want.SaveDir = "/tmp/my shots"
	want.OCRLanguages = []string{"ja-JP"}
	want.OCRAutoCopy = true
	if err != nil || !reflect.DeepEqual(cfg, want) || len(warnings) != 1 || !strings.Contains(warnings[0], "snap") {
		t.Fatal(cfg, warnings, err)
	}
	p = writeFixture(t, `{"ocrLanguages":["en",2],"snap":null,"ocrShortcut":"invalid","pinSelectText":false}`)
	cfg, warnings, err = loadConfig(p)
	want = defaultConfig()
	want.PinSelectText = false
	if err != nil || !reflect.DeepEqual(cfg, want) || len(warnings) != 3 {
		t.Fatal(cfg, warnings, err)
	}
}

func TestConfigRanges(t *testing.T) {
	p := writeFixture(t, `{"exportQuality":150,"exportFormat":"gif","ocrDisplayMode":"hidden","filenameTemplate":"../bad","historyLimit":-1,"delaySeconds":0,"quickAccessSeconds":400,"lastAnnotateColor":999,"lastAnnotateSize":-2}`)
	c, warnings, err := loadConfig(p)
	if err != nil || len(warnings) != 9 || c.ExportQuality != 100 || c.ExportFormat != "png" || c.OCRDisplayMode != "auto" || c.FilenameTemplate != defaultTemplate || c.HistoryLimit != 0 || c.DelaySeconds != 1 || c.QuickAccessSeconds != 60 || c.LastAnnotateColor != len(palette)-1 || c.LastAnnotateSize != 0 {
		t.Fatal(c, warnings, err)
	}
	for _, s := range []string{"", "..", "{unknown}", "a/b", "a\\b", "a:b", "\x00"} {
		if validTemplate(s) {
			t.Fatal(s)
		}
	}
	c.FilenameTemplate = "{date}-{time}-{w}x{h}-{seq}"
	if got := c.filenamePreview(time.Date(2026, 12, 17, 3, 2, 1, 0, time.UTC)); got != "20261217-030201-1920x1080-1.png" {
		t.Fatal(got)
	}
}

func TestConfigShortcutModifiers(t *testing.T) {
	for _, acc := range []string{"A", "Space", "Enter", "Shift+A"} {
		p := writeFixture(t, `{"captureShortcut":"`+acc+`","ocrShortcut":"F12","pinClipboardShortcut":"Cmd+Backspace","saveDir":"/tmp/shots","snap":false}`)
		cfg, warnings, err := loadConfig(p)
		want := defaultConfig()
		want.OCRShortcut = "F12"
		want.PinClipboardShortcut = "Cmd+Backspace"
		want.SaveDir = "/tmp/shots"
		want.Snap = false
		if err != nil || !reflect.DeepEqual(cfg, want) || len(warnings) != 1 || !strings.Contains(warnings[0], "captureShortcut") {
			t.Errorf("%s: %+v, warnings %v, err %v", acc, cfg, warnings, err)
		}
	}
}

func TestConfigCorruptProtected(t *testing.T) {
	for _, data := range []string{"{", "null", "[]"} {
		p := writeFixture(t, data)
		cfg, warnings, err := loadConfig(p)
		if err == nil || len(warnings) == 0 || !reflect.DeepEqual(cfg, defaultConfig()) {
			t.Fatal(cfg, warnings, err)
		}
		a := &app{cfg: cfg, cfgPath: p, configErr: err}
		a.rememberAnnotationStyle(2, 2)
		a.flushAnnotationStyle()
		if a.updateConfig(func(c *config) { c.Snap = false }) == nil {
			t.Fatal("write accepted")
		}
		if got, _ := os.ReadFile(p); string(got) != data {
			t.Fatal(string(got))
		}
	}
}

func TestConfigAtomic(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nested", "config.json")
	c, _, err := loadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	c.OCRDisplayMode = "always_silent"
	c.ExportFormat = "webp"
	if err = saveConfig(p, c); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(p)
	if err != nil || os.SameFile(before, after) {
		t.Fatal("file not replaced", err)
	}
	got, warnings, err := loadConfig(p)
	if err != nil || len(warnings) != 0 || !reflect.DeepEqual(got, c) {
		t.Fatal(got, warnings, err)
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Fatal(entries)
	}
}

func TestStyleFlush(t *testing.T) {
	a := &app{cfg: defaultConfig(), cfgPath: filepath.Join(t.TempDir(), "config.json")}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() { a.rememberAnnotationStyle(i, i) })
	}
	wg.Wait()
	a.rememberAnnotationStyle(2, 0)
	if _, err := os.Stat(a.cfgPath); !os.IsNotExist(err) {
		t.Fatal("not debounced")
	}
	a.flushAnnotationStyle()
	c, _, err := loadConfig(a.cfgPath)
	if err != nil || c.LastAnnotateColor != 2 || c.LastAnnotateSize != 0 || a.styleTimer != nil {
		t.Fatal(c, err)
	}
	a.cfg.RememberAnnotateStyle = false
	a.rememberAnnotationStyle(1, 1)
	if a.styleTimer != nil || a.cfg.LastAnnotateColor != 2 {
		t.Fatal("disabled")
	}
}
