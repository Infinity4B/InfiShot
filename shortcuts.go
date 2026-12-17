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
	system     func() map[hotKey]bool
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

func (m *shortcutManager) check(id, acc string, cfg config, system func() map[hotKey]bool) shortcutStatus {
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
	if system()[key] {
		return shortcutStatus{conflictSystem, "macOS 已占用"}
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
