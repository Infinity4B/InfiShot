package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"
)

type config struct {
	CaptureShortcut       string   `json:"captureShortcut"`
	OCRShortcut           string   `json:"ocrShortcut"`
	PinClipboardShortcut  string   `json:"pinClipboardShortcut"`
	FullscreenShortcut    string   `json:"fullscreenShortcut"`
	LastRegionShortcut    string   `json:"lastRegionShortcut"`
	DelayCaptureShortcut  string   `json:"delayCaptureShortcut"`
	TogglePinsShortcut    string   `json:"togglePinsShortcut"`
	DelaySeconds          int      `json:"delaySeconds"`
	TrayClickCapture      bool     `json:"trayClickCapture"`
	QuickAccessEnabled    bool     `json:"quickAccessEnabled"`
	QuickAccessSeconds    int      `json:"quickAccessSeconds"`
	SaveDir               string   `json:"saveDir"`
	ExportFormat          string   `json:"exportFormat"`
	ExportQuality         int      `json:"exportQuality"`
	Downsample1x          bool     `json:"downsample1x"`
	FilenameTemplate      string   `json:"filenameTemplate"`
	HistoryLimit          int      `json:"historyLimit"`
	RememberAnnotateStyle bool     `json:"rememberAnnotateStyle"`
	LastAnnotateColor     int      `json:"lastAnnotateColor"`
	LastAnnotateSize      int      `json:"lastAnnotateSize"`
	OCRLanguages          []string `json:"ocrLanguages"`
	OCRAutoCopy           bool     `json:"ocrAutoCopy"`
	OCRDisplayMode        string   `json:"ocrDisplayMode"`
	PinSelectText         bool     `json:"pinSelectText"`
	Snap                  bool     `json:"snap"`
}

const defaultTemplate = "InfiShot_{datetime}"

func defaultConfig() config {
	return config{
		CaptureShortcut:       "Cmd+Ctrl+A",
		OCRShortcut:           "Ctrl+Shift+O",
		PinClipboardShortcut:  "Ctrl+Shift+V",
		DelaySeconds:          3,
		QuickAccessSeconds:    5,
		ExportFormat:          "png",
		ExportQuality:         90,
		FilenameTemplate:      defaultTemplate,
		HistoryLimit:          20,
		RememberAnnotateStyle: true,
		LastAnnotateSize:      1,
		OCRLanguages:          []string{"zh-Hans", "zh-Hant", "en-US"},
		OCRDisplayMode:        "auto",
		PinSelectText:         true,
		Snap:                  true,
	}
}

func configPath() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// A fatal read error also inhibits automatic writes for this session.
func loadConfig(path string) (config, []string, error) {
	cfg := defaultConfig()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil, saveConfig(path, cfg)
	}
	if err != nil {
		return cfg, nil, err
	}
	var raw map[string]json.RawMessage
	if err = json.Unmarshal(data, &raw); err != nil || raw == nil {
		if err == nil {
			err = errors.New("配置必须是 JSON 对象")
		}
		return cfg, []string{err.Error()}, err
	}
	// Decode into fresh values. Unmarshal can modify a slice even when it fails.
	var warnings []string
	v := reflect.ValueOf(&cfg).Elem()
	for i := 0; i < v.NumField(); i++ {
		name := v.Type().Field(i).Tag.Get("json")
		b, ok := raw[name]
		if !ok {
			continue
		}
		tmp := reflect.New(v.Field(i).Type())
		if string(b) == "null" || json.Unmarshal(b, tmp.Interface()) != nil {
			warnings = append(warnings, name+" 类型错误，已使用默认值")
			continue
		}
		v.Field(i).Set(tmp.Elem())
	}
	warnings = append(warnings, cfg.normalize()...)
	return cfg, warnings, nil
}

func (c *config) normalize() []string {
	var warnings []string
	warn := func(name string) { warnings = append(warnings, name+" 无效，已修正") }
	bound := func(name string, p *int, lo, hi int) {
		if v := clampInt(*p, lo, hi); v != *p {
			*p = v
			warn(name)
		}
	}
	bound("delaySeconds", &c.DelaySeconds, 1, 60)
	bound("quickAccessSeconds", &c.QuickAccessSeconds, 1, 60)
	bound("historyLimit", &c.HistoryLimit, 0, 1000)
	bound("exportQuality", &c.ExportQuality, 1, 100)
	bound("lastAnnotateColor", &c.LastAnnotateColor, 0, len(palette)-1)
	bound("lastAnnotateSize", &c.LastAnnotateSize, 0, len(sizes[toolRect])-1)
	d := defaultConfig()
	for _, s := range shortcutSpecs {
		if acc := *s.field(c); acc != "" {
			if _, err := parseHotKey(acc); err != nil {
				*s.field(c) = *s.field(&d)
				warn(s.id)
			}
		}
	}
	switch c.ExportFormat {
	case "png", "jpg", "webp":
	default:
		c.ExportFormat = d.ExportFormat
		warn("exportFormat")
	}
	switch c.OCRDisplayMode {
	case "auto", "always_silent", "always_popup":
	default:
		c.OCRDisplayMode = d.OCRDisplayMode
		warn("ocrDisplayMode")
	}
	if strings.ContainsRune(c.SaveDir, 0) {
		c.SaveDir = ""
		warn("saveDir")
	}
	for _, lang := range c.OCRLanguages {
		if strings.TrimSpace(lang) == "" || strings.ContainsRune(lang, 0) {
			c.OCRLanguages = d.OCRLanguages
			warn("ocrLanguages")
			break
		}
	}
	if !validTemplate(c.FilenameTemplate) {
		c.FilenameTemplate = defaultTemplate
		warn("filenameTemplate")
	}
	return warnings
}

func validTemplate(s string) bool {
	if strings.Trim(s, " .") == "" || len(s) > 120 || strings.Contains(s, "..") || strings.ContainsAny(s, "/\\:*?\"<>|") || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return false
	}
	for _, token := range []string{"date", "time", "datetime", "w", "h", "format", "seq"} {
		s = strings.ReplaceAll(s, "{"+token+"}", "")
	}
	return !strings.ContainsAny(s, "{}")
}

func (c config) filenamePreview(t time.Time) string {
	tmpl := c.FilenameTemplate
	if !validTemplate(tmpl) {
		tmpl = defaultTemplate
	}
	return strings.NewReplacer(
		"{date}", t.Format("20060102"),
		"{time}", t.Format("150405"),
		"{datetime}", t.Format("20060102_150405"),
		"{w}", "1920", "{h}", "1080", "{seq}", "1", "{format}", c.ExportFormat,
	).Replace(tmpl) + "." + c.ExportFormat
}

func saveConfig(path string, cfg config) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	err = enc.Encode(cfg)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (c config) saveDir() string {
	if c.SaveDir != "" {
		return c.SaveDir
	}
	if dir, err := mygo.App.Path(mygo.PathPictures); err == nil {
		return filepath.Join(dir, "InfiShot")
	}
	home, _ := os.UserHomeDir()
	return home
}
