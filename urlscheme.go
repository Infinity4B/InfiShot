package main

import (
	"errors"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

const infiShotURLScheme = "infishot"

// urlAction is a validated, whitelisted action parsed from an infishot:// URL.
type urlAction struct {
	Action  string // "capture", "ocr", "pin", "settings", "toggle-pins"
	Delay   int    // 0..30 seconds (only valid for "capture")
	Mode    string // "", "fullscreen", "last" (only valid for "capture")
	HasTab  bool   // true when ?tab=... was supplied for "settings"
	Tab     int    // 0=general, 1=shortcuts, 2=export, 3=ocr
	TabName string // "general", "shortcuts", "export", "ocr"
}

var settingsTabByName = map[string]int{
	"general":   0,
	"shortcuts": 1,
	"export":    2,
	"ocr":       3,
}

// parseInfiShotURL validates and parses an infishot:// URL using a strict
// action and parameter whitelist. It never accepts arbitrary paths, control
// characters, or injection sequences.
func parseInfiShotURL(raw string) (urlAction, error) {
	if raw == "" {
		return urlAction{}, errors.New("URL 不能为空")
	}
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return urlAction{}, errors.New("URL 包含非法空白或控制字符")
		}
	}
	if strings.Contains(raw, "..") || strings.ContainsAny(raw, "\\;'\"`$|<>()") {
		return urlAction{}, errors.New("URL 包含非法字符")
	}
	if strings.Contains(strings.ToLower(raw), "%00") {
		return urlAction{}, errors.New("URL 包含空字节")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return urlAction{}, fmt.Errorf("无效 URL: %w", err)
	}
	if !strings.EqualFold(u.Scheme, infiShotURLScheme) {
		return urlAction{}, fmt.Errorf("不支持的协议 %q", u.Scheme)
	}
	if u.Opaque != "" || u.User != nil || u.Fragment != "" || u.Port() != "" {
		return urlAction{}, errors.New("不支持的 URL 格式")
	}
	if u.Host == "" {
		return urlAction{}, errors.New("缺少动作名称")
	}
	if u.Path != "" && u.Path != "/" {
		return urlAction{}, fmt.Errorf("不支持的路径 %q", u.Path)
	}

	action := strings.ToLower(u.Host)
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return urlAction{}, fmt.Errorf("无效查询参数: %w", err)
	}
	for k, vals := range q {
		if len(vals) != 1 {
			return urlAction{}, fmt.Errorf("参数 %q 重复或为空", k)
		}
		if strings.ContainsFunc(vals[0], func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
			return urlAction{}, fmt.Errorf("参数 %q 包含非法字符", k)
		}
	}

	act := urlAction{Action: action}
	switch action {
	case "capture":
		for k, vals := range q {
			v := vals[0]
			switch k {
			case "delay":
				n, err := parseStrictInt(v, 0, 30)
				if err != nil {
					return urlAction{}, fmt.Errorf("delay 参数无效（需为 0..30 整数）: %q", v)
				}
				act.Delay = n
			case "mode":
				mode := strings.ToLower(v)
				if mode != "fullscreen" && mode != "last" {
					return urlAction{}, fmt.Errorf("不支持的 mode 参数 %q", v)
				}
				act.Mode = mode
			default:
				return urlAction{}, fmt.Errorf("capture 不支持参数 %q", k)
			}
		}
		return act, nil

	case "ocr", "pin", "toggle-pins":
		if len(q) > 0 {
			return urlAction{}, fmt.Errorf("%s 不接受查询参数", action)
		}
		return act, nil

	case "settings":
		for k, vals := range q {
			if k != "tab" {
				return urlAction{}, fmt.Errorf("settings 不支持参数 %q", k)
			}
			tabName := strings.ToLower(vals[0])
			idx, ok := settingsTabByName[tabName]
			if !ok {
				return urlAction{}, fmt.Errorf("不支持的设置标签 %q", vals[0])
			}
			act.HasTab = true
			act.Tab = idx
			act.TabName = tabName
		}
		return act, nil

	default:
		return urlAction{}, fmt.Errorf("不支持的动作 %q", action)
	}
}

func parseStrictInt(s string, lo, hi int) (int, error) {
	if s == "" {
		return 0, errors.New("empty")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errors.New("non-digit")
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < lo || n > hi {
		return 0, errors.New("out of range")
	}
	return n, nil
}

// handleURL queues URLs received during cold start until a.ready() completes,
// and dispatches them immediately once the app is ready.
func (a *app) handleURL(raw string) {
	a.urlMu.Lock()
	if !a.isReady {
		a.pendingURLs = append(a.pendingURLs, raw)
		a.urlMu.Unlock()
		return
	}
	a.urlMu.Unlock()
	a.onMain(func() { a.dispatchURL(raw) })
}

// markReadyAndFlushURLs marks the app ready and dispatches any cold-start URLs
// in the exact order they arrived.
func (a *app) markReadyAndFlushURLs() {
	a.urlMu.Lock()
	a.isReady = true
	queued := a.pendingURLs
	a.pendingURLs = nil
	a.urlMu.Unlock()
	for _, raw := range queued {
		a.dispatchURL(raw)
	}
}

func (a *app) dispatchURL(raw string) {
	act, err := parseInfiShotURL(raw)
	if err != nil {
		log.Printf("忽略无效 URL %q: %v", raw, err)
		return
	}
	if a.urlDispatchFn != nil {
		a.urlDispatchFn(act)
		return
	}
	a.executeURLAction(act)
}

func (a *app) executeURLAction(act urlAction) {
	switch act.Action {
	case "capture":
		run := func() {
			switch act.Mode {
			case "fullscreen":
				a.captureFullscreen()
			case "last":
				a.captureLastRegion()
			default:
				a.startInteractiveCapture(false)
			}
		}
		if act.Delay > 0 {
			a.startDelayCaptureWith(act.Delay, run)
		} else {
			run()
		}
	case "ocr":
		a.startInteractiveCapture(true)
	case "pin":
		a.pinClipboard()
	case "settings":
		if act.HasTab {
			a.openSettingsTab(act.Tab)
		} else {
			a.openSettings()
		}
	case "toggle-pins":
		if a.togglePinsFn != nil {
			a.togglePinsFn()
		} else {
			a.toggleAllPinsVisible()
		}
	}
}
