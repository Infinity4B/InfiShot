package main

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

type shortcutSpec struct {
	id, label string
	field     func(*config) *string
}

var shortcutSpecs = []shortcutSpec{
	{"captureShortcut", "截图", func(c *config) *string { return &c.CaptureShortcut }},
	{"ocrShortcut", "截图并识别文字", func(c *config) *string { return &c.OCRShortcut }},
	{"pinClipboardShortcut", "剪贴板贴图", func(c *config) *string { return &c.PinClipboardShortcut }},
	{"fullscreenShortcut", "全屏截图", func(c *config) *string { return &c.FullscreenShortcut }},
	{"lastRegionShortcut", "复截上次区域", func(c *config) *string { return &c.LastRegionShortcut }},
	{"delayCaptureShortcut", "延时截图", func(c *config) *string { return &c.DelayCaptureShortcut }},
	{"togglePinsShortcut", "显示或隐藏贴图", func(c *config) *string { return &c.TogglePinsShortcut }},
}

type shortcutState string

const (
	shortcutOK        shortcutState = "ok"
	shortcutEmpty     shortcutState = "empty"
	conflictInternal  shortcutState = "conflict_internal"
	conflictSystem    shortcutState = "conflict_system"
	conflictExclusive shortcutState = "conflict_exclusive"
	registerError     shortcutState = "register_error"
)

type shortcutStatus struct {
	state  shortcutState
	detail string
}

type registrar interface {
	Register(string, func()) error
	Unregister(string)
}

type shortcutManager struct {
	reg        registrar
	actions    map[string]func()
	system     func() map[hotKey]string
	probe      func(hotKey) error
	registered map[string]string
	status     map[string]shortcutStatus
	cfg        config
	suspended  bool
}

func newShortcutManager(reg registrar, actions map[string]func()) *shortcutManager {
	return &shortcutManager{
		reg: reg, actions: actions,
		system: systemHotKeys, probe: probeExclusiveHotKey,
		registered: make(map[string]string), status: make(map[string]shortcutStatus),
	}
}

func (m *shortcutManager) Suspend() {
	m.suspended = true
	for id, acc := range m.registered {
		m.reg.Unregister(acc)
		delete(m.registered, id)
	}
}

func (m *shortcutManager) Resume() {
	if m.suspended {
		m.suspended = false
		m.Reconcile(m.cfg)
	}
}

func (m *shortcutManager) CheckAccelerator(excludeID, acc string) shortcutStatus {
	return m.check(excludeID, acc, m.cfg, m.system)
}

func (m *shortcutManager) check(id, acc string, cfg config, system func() map[hotKey]string) shortcutStatus {
	if acc == "" {
		return shortcutStatus{shortcutEmpty, ""}
	}
	key, err := parseHotKey(acc)
	if err != nil {
		return shortcutStatus{registerError, err.Error()}
	}
	for _, s := range shortcutSpecs {
		if other, err := parseHotKey(*s.field(&cfg)); err == nil && s.id != id && other == key {
			return shortcutStatus{conflictInternal, "与「" + s.label + "」重复"}
		}
	}
	if sysName, occupied := system()[key]; occupied {
		detail := "macOS 已占用"
		if sysName != "" {
			detail = "macOS 已占用（" + sysName + "）"
		}
		return shortcutStatus{conflictSystem, detail}
	}
	if own, err := parseHotKey(m.registered[id]); err != nil || own != key {
		if err := m.probe(key); err != nil {
			if err == errExclusive {
				return shortcutStatus{conflictExclusive, err.Error()}
			}
			return shortcutStatus{registerError, err.Error()}
		}
	}
	return shortcutStatus{shortcutOK, ""}
}

// Recheck unregisters active bindings and re-runs system and exclusive conflict
// probes for every shortcut against the current configuration.
func (m *shortcutManager) Recheck() {
	if m.suspended {
		return
	}
	for id, acc := range m.registered {
		m.reg.Unregister(acc)
		delete(m.registered, id)
	}
	m.Reconcile(m.cfg)
}

func (m *shortcutManager) Reconcile(cfg config) {
	m.cfg = cfg
	if m.suspended {
		return
	}
	// Release all changed bindings first, including both sides of a swap.
	for _, s := range shortcutSpecs {
		if old := m.registered[s.id]; old != "" && old != *s.field(&cfg) {
			m.reg.Unregister(old)
			delete(m.registered, s.id)
		}
	}
	// Existing owners win. For a new duplicate, the first row wins.
	var owners config
	for _, s := range shortcutSpecs {
		*s.field(&owners) = m.registered[s.id]
	}
	system := sync.OnceValue(m.system)
	for _, s := range shortcutSpecs {
		if m.registered[s.id] != "" {
			continue
		}
		acc := *s.field(&cfg)
		st := m.check(s.id, acc, owners, system)
		*s.field(&owners) = acc
		// Future workflows can store and check their bindings without swallowing
		// system-wide keystrokes before an action exists.
		if fn := m.actions[s.id]; st.state == shortcutOK && fn != nil {
			if err := m.reg.Register(acc, fn); err != nil {
				st = shortcutStatus{registerError, err.Error()}
			} else {
				m.registered[s.id] = acc
			}
		}
		m.status[s.id] = st
	}
}

var errExclusive = errors.New("其他应用独占")

// ANSI virtual key codes and Carbon modifier bits, matching MyGo's Darwin
// backend. Compare physical chords so aliases and modifier order agree.
type hotKey struct{ code, mods uint32 }

const (
	cmdMask   = 1 << 8
	shiftMask = 1 << 9
	altMask   = 1 << 11
	ctrlMask  = 1 << 12
)

var virtualKeys = map[string]uint32{
	"a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7,
	"c": 8, "v": 9, "b": 11, "q": 12, "w": 13, "e": 14, "r": 15, "y": 16, "t": 17,
	"1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23, "=": 24,
	"9": 25, "7": 26, "-": 27, "8": 28, "0": 29, "]": 30, "o": 31, "u": 32,
	"[": 33, "i": 34, "p": 35,
	"enter": 36, "l": 37, "j": 38, "'": 39, "k": 40, ";": 41, "\\": 42, ",": 43,
	"/": 44, "n": 45, "m": 46, ".": 47,
	"tab": 48, "space": 49, "`": 50, "backspace": 51, "escape": 53,
	"delete": 117, "home": 115, "end": 119, "pageup": 116, "pagedown": 121, "insert": 114,
	"left": 123, "right": 124, "down": 125, "up": 126,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98, "f8": 100,
	"f9": 101, "f10": 109, "f11": 103, "f12": 111, "f13": 105, "f14": 107, "f15": 113, "f16": 106,
	"f17": 64, "f18": 79, "f19": 80, "f20": 90,
	"volumeup": 72, "volumedown": 73, "volumemute": 74,
	"num0": 82, "num1": 83, "num2": 84, "num3": 85, "num4": 86, "num5": 87,
	"num6": 88, "num7": 89, "num8": 91, "num9": 92, "numdec": 65, "nummult": 67, "numadd": 69, "numdiv": 75, "numsub": 78,
}

var errUnsupportedKey = errors.New("不支持这个组合")

func parseHotKey(acc string) (hotKey, error) {
	var k hotKey
	if acc == "+" || strings.HasSuffix(acc, "++") {
		acc = strings.TrimSuffix(acc, "+") + "plus"
	}
	parts := strings.Split(strings.ToLower(acc), "+")
	for _, p := range parts[:len(parts)-1] {
		switch strings.TrimSpace(p) {
		case "command", "cmd", "super", "meta", "win", "commandorcontrol", "cmdorctrl":
			k.mods |= cmdMask
		case "control", "ctrl":
			k.mods |= ctrlMask
		case "alt", "option", "altgr":
			k.mods |= altMask
		case "shift":
			k.mods |= shiftMask
		default:
			return hotKey{}, errUnsupportedKey
		}
	}
	key := strings.TrimSpace(parts[len(parts)-1])
	switch key {
	case "plus":
		key = "="
		k.mods |= shiftMask
	case "esc":
		key = "escape"
	case "return":
		key = "enter"
	case "del":
		key = "delete"
	case "ins":
		key = "insert"
	}
	code, ok := virtualKeys[key]
	if !ok {
		return hotKey{}, errUnsupportedKey
	}
	// Of the supported names, only F1–F20 (not the letter F) may be
	// global shortcuts without a primary modifier.
	functionKey := len(key) > 1 && key[0] == 'f'
	if !functionKey && k.mods&(cmdMask|ctrlMask|altMask) == 0 {
		return hotKey{}, errors.New("请搭配 ⌘、⌃ 或 ⌥")
	}
	k.code = code
	return k, nil
}

var namedPositions = []struct {
	k    ui.Key
	code ui.KeyCode
	name string
}{
	{ui.KeyEnter, ui.CodeEnter, "Enter"},
	{ui.KeyTab, ui.CodeTab, "Tab"},
	{ui.KeySpace, ui.CodeSpace, "Space"},
	{ui.KeyLeft, ui.CodeArrowLeft, "Left"},
	{ui.KeyRight, ui.CodeArrowRight, "Right"},
	{ui.KeyDown, ui.CodeArrowDown, "Down"},
	{ui.KeyUp, ui.CodeArrowUp, "Up"},
	{ui.KeyHome, ui.CodeHome, "Home"},
	{ui.KeyEnd, ui.CodeEnd, "End"},
	{ui.KeyPageUp, ui.CodePageUp, "PageUp"},
	{ui.KeyPageDown, ui.CodePageDown, "PageDown"},
	{ui.KeyInsert, ui.CodeInsert, "Insert"},
	{ui.KeyMinus, ui.CodeMinus, "-"},
	{ui.KeyEqual, ui.CodeEqual, "="},
	{ui.KeyComma, ui.CodeComma, ","},
	{ui.KeyPeriod, ui.CodePeriod, "."},
	{ui.KeySlash, ui.CodeSlash, "/"},
	{ui.KeySemicolon, ui.CodeSemicolon, ";"},
	{ui.KeyQuote, ui.CodeQuote, "'"},
	{ui.KeyBracketLeft, ui.CodeBracketLeft, "["},
	{ui.KeyBracketRight, ui.CodeBracketRight, "]"},
	{ui.KeyBackslash, ui.CodeBackslash, "\\"},
	{ui.KeyBackquote, ui.CodeBackquote, "`"},
	{ui.KeyEscape, ui.CodeEscape, "Escape"},
	{ui.KeyBackspace, ui.CodeBackspace, "Backspace"},
	{ui.KeyDelete, ui.CodeDelete, "Delete"},
}

func keyName(ev ui.InputEvent) string {
	k := ev.PhysicalKey
	if k == ui.KeyUnknown {
		switch code := ev.Code; {
		case code >= ui.CodeKeyA && code <= ui.CodeKeyZ:
			k = ui.KeyA + ui.Key(code-ui.CodeKeyA)
		case code >= ui.CodeDigit1 && code <= ui.CodeDigit0:
			return string("1234567890"[code-ui.CodeDigit1])
		case code >= ui.CodeF1 && code <= ui.CodeF12:
			return fmt.Sprintf("F%d", code-ui.CodeF1+1)
		case code >= ui.CodeF13 && code <= ui.CodeF20:
			return fmt.Sprintf("F%d", code-ui.CodeF13+13)
		default:
			for _, p := range namedPositions {
				if code == p.code {
					return p.name
				}
			}
			k = ev.Key
		}
	}
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return string(rune('A' + k - ui.KeyA))
	case k >= ui.Key0 && k <= ui.Key9:
		return string(rune('0' + k - ui.Key0))
	case k >= ui.KeyF1 && k <= ui.KeyF12:
		return fmt.Sprintf("F%d", k-ui.KeyF1+1)
	}
	for _, p := range namedPositions {
		if k == p.k {
			return p.name
		}
	}
	return ""
}

func accelerator(ev ui.InputEvent) string {
	key := keyName(ev)
	if ev.Kind != ui.InputKeyDown || key == "" || ev.Repeat {
		return ""
	}
	var parts []string
	for _, m := range []struct {
		mod  ui.Modifiers
		name string
	}{{ui.Super, "Cmd"}, {ui.Ctrl, "Ctrl"}, {ui.Alt, "Alt"}, {ui.Shift, "Shift"}} {
		if ev.Mods&m.mod != 0 {
			parts = append(parts, m.name)
		}
	}
	return strings.Join(append(parts, key), "+")
}

// symbolicHotKeyName maps common macOS Carbon SymbolicHotKey IDs to localized
// Chinese feature names so conflict diagnostics tell the user what owns a key.
func symbolicHotKeyName(id int) string {
	switch id {
	case 28:
		return "系统截屏（全屏保存）"
	case 29:
		return "系统截屏（全屏复制）"
	case 30:
		return "系统截屏（选区保存）"
	case 31:
		return "系统截屏（选区复制）"
	case 32:
		return "调度中心"
	case 33:
		return "应用程序窗口"
	case 36:
		return "显示桌面"
	case 52:
		return "自动隐藏程序坞"
	case 60:
		return "切换上一个输入源"
	case 61:
		return "切换输入源菜单"
	case 64:
		return "聚焦搜索"
	case 65:
		return "访达搜索窗口"
	case 79:
		return "向左切换空间"
	case 81:
		return "向右切换空间"
	case 118:
		return "切换到桌面 1"
	case 119:
		return "切换到桌面 2"
	case 120:
		return "切换到桌面 3"
	case 121:
		return "切换到桌面 4"
	case 160:
		return "启动台"
	case 163:
		return "通知中心"
	case 175:
		return "勿扰模式"
	case 184:
		return "系统截屏与录屏选项"
	case 190:
		return "快速备忘录"
	default:
		return ""
	}
}

var defaultSystemHotKeys = func() map[hotKey]int {
	entries := []struct {
		acc string
		id  int
	}{
		{"Cmd+Shift+3", 28},
		{"Cmd+Ctrl+Shift+3", 29},
		{"Cmd+Shift+4", 30},
		{"Cmd+Ctrl+Shift+4", 31},
		{"Ctrl+Up", 32},
		{"Ctrl+Down", 33},
		{"F11", 36},
		{"Cmd+Alt+D", 52},
		{"Ctrl+Space", 60},
		{"Ctrl+Alt+Space", 61},
		{"Cmd+Space", 64},
		{"Cmd+Alt+Space", 65},
		{"Ctrl+Left", 79},
		{"Ctrl+Right", 81},
		{"Cmd+Shift+5", 184},
	}
	m := make(map[hotKey]int, len(entries))
	for _, e := range entries {
		if k, err := parseHotKey(e.acc); err == nil {
			m[k] = e.id
		}
	}
	return m
}()

func defaultSystemHotKeyName(k hotKey) string {
	if id, ok := defaultSystemHotKeys[k]; ok {
		return symbolicHotKeyName(id)
	}
	return ""
}

type shortcutPreset struct {
	id       string
	name     string
	bindings map[string]string
}

var shortcutPresets = []shortcutPreset{
	{
		id:   "default",
		name: "默认组合",
		bindings: map[string]string{
			"captureShortcut":      "Cmd+Ctrl+A",
			"ocrShortcut":          "Ctrl+Shift+O",
			"pinClipboardShortcut": "Ctrl+Shift+V",
			"fullscreenShortcut":   "",
			"lastRegionShortcut":   "",
			"delayCaptureShortcut": "",
			"togglePinsShortcut":   "",
		},
	},
	{
		id:   "low_conflict",
		name: "低冲突组合 (⌥+字母)",
		bindings: map[string]string{
			"captureShortcut":      "Alt+A",
			"ocrShortcut":          "Alt+O",
			"pinClipboardShortcut": "Alt+V",
			"fullscreenShortcut":   "Alt+F",
			"lastRegionShortcut":   "Alt+R",
			"delayCaptureShortcut": "Alt+D",
			"togglePinsShortcut":   "Alt+T",
		},
	},
	{
		id:   "function_keys",
		name: "功能键组合",
		bindings: map[string]string{
			"captureShortcut":      "F1",
			"ocrShortcut":          "F2",
			"pinClipboardShortcut": "F3",
			"fullscreenShortcut":   "F4",
			"lastRegionShortcut":   "F5",
			"delayCaptureShortcut": "F6",
			"togglePinsShortcut":   "F7",
		},
	},
}

func shortcutPresetNames() []string {
	names := make([]string, len(shortcutPresets))
	for i, p := range shortcutPresets {
		names[i] = p.name
	}
	return names
}

func findShortcutPreset(name string) (shortcutPreset, bool) {
	for _, p := range shortcutPresets {
		if p.name == name || p.id == name {
			return p, true
		}
	}
	return shortcutPreset{}, false
}

func applyShortcutPreset(cfg *config, name string) bool {
	p, ok := findShortcutPreset(name)
	if !ok {
		return false
	}
	for _, s := range shortcutSpecs {
		*s.field(cfg) = p.bindings[s.id]
	}
	return true
}

type shortcutDiagSummary struct {
	registered int
	conflicts  int
	reserved   int
	empty      int
}

func (m *shortcutManager) summary() shortcutDiagSummary {
	var sum shortcutDiagSummary
	if m == nil {
		return sum
	}
	for _, s := range shortcutSpecs {
		st := m.status[s.id]
		switch st.state {
		case shortcutOK:
			if m.actions[s.id] != nil {
				sum.registered++
			} else {
				sum.reserved++
			}
		case shortcutEmpty, "":
			sum.empty++
		default:
			sum.conflicts++
		}
	}
	return sum
}
