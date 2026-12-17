package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	settingsWindowWidth  = 620
	settingsWindowHeight = 560
	urlSchemeExampleCmd  = `open "infishot://capture"`
)

type loginService interface {
	OpenAtLogin() bool
	SetOpenAtLogin(bool) error
}

type settingsWindow struct {
	a                             *app
	win                           *mygo.Window
	tab                           int
	draft                         config
	login                         loginService
	atLogin                       bool
	loginNote, saveNote           string
	urlCopyNote                   string
	urlSchemeRegistered           func(string) bool
	recording, warningID, warning string
	preset                        string
	quality, seconds, delay       float64
	format, mode                  string
	languages                     [3]bool
	close                         func()
}

var modeLabels = []string{"自动", "始终静默", "始终弹窗"}
var modeValues = []string{"auto", "always_silent", "always_popup"}

func newSettings(a *app, login loginService) *settingsWindow {
	cfg := a.configSnapshot()
	w := &settingsWindow{
		a:                   a,
		draft:               cfg,
		login:               login,
		atLogin:             login.OpenAtLogin(),
		preset:              shortcutPresets[0].name,
		quality:             float64(cfg.ExportQuality),
		seconds:             float64(cfg.QuickAccessSeconds),
		delay:               float64(cfg.DelaySeconds),
		format:              strings.ToUpper(cfg.ExportFormat),
		mode:                modeLabels[max(0, slices.Index(modeValues, cfg.OCRDisplayMode))],
		urlSchemeRegistered: func(string) bool { return false },
	}
	if cfg.ExportFormat == "webp" {
		w.format = "WebP"
	}
	for i, lang := range defaultConfig().OCRLanguages {
		w.languages[i] = slices.Contains(cfg.OCRLanguages, lang)
	}
	if a.configErr != nil {
		w.saveNote = "配置文件无法读取。请修复后重启，本次更改仅临时生效。"
	}
	return w
}

func (w *settingsWindow) selectTab(tab int) {
	tab = clampInt(tab, 0, 3)
	if w.tab != tab {
		w.cancelRecording()
		w.tab = tab
	}
	if w.win != nil && !w.win.IsDestroyed() {
		w.win.Invalidate()
	}
}

func (a *app) openSettings() {
	a.openSettingsTab(-1)
}

func (a *app) openSettingsTab(tab int) {
	if a.settings == nil || (a.settings.win != nil && a.settings.win.IsDestroyed()) {
		w := newSettings(a, mygo.App)
		w.urlSchemeRegistered = mygo.App.IsURLSchemeRegistered
		if tab >= 0 {
			w.tab = clampInt(tab, 0, 3)
		}
		w.win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "InfiShot 设置",
			Width:           settingsWindowWidth,
			Height:          settingsWindowHeight,
			DisableResize:   true,
			DisableMaximize: true,
			Content:         ui.View(w.view),
		})
		w.close = w.win.Close
		w.win.OnBlur(w.cancelRecording)
		w.win.OnFocus(func() {
			w.atLogin = w.login.OpenAtLogin()
			if w.atLogin {
				w.loginNote = ""
			}
			w.win.Invalidate()
		})
		w.win.OnClosed(func() {
			w.cancelRecording()
			if a.settings == w {
				a.settings = nil
			}
		})
		a.settings = w
	} else if tab >= 0 {
		a.settings.selectTab(tab)
	}
	if a.settings.win != nil {
		mygo.App.Focus()
		a.settings.win.Focus()
	}
}

func (w *settingsWindow) save() {
	if err := w.a.updateConfig(func(c *config) {
		color, size, template := c.LastAnnotateColor, c.LastAnnotateSize, c.FilenameTemplate
		*c = w.draft
		c.LastAnnotateColor, c.LastAnnotateSize = color, size
		if !validTemplate(c.FilenameTemplate) {
			c.FilenameTemplate = template
		}
	}); err != nil {
		w.saveNote = "无法写入配置，本次更改仅临时生效。请检查文件并重启。"
	} else {
		w.saveNote = ""
	}
}

func (w *settingsWindow) view(c *ui.Context) {
	c.OnShortcut(ui.Cmd, ui.KeyW, func() { w.cancelRecording(); w.close() })
	c.OnShortcut(0, ui.KeyEscape, func() {
		if w.recording != "" {
			w.cancelRecording()
		} else {
			w.close()
		}
	})
	ui.Column(c).Fill().Padding(16, 22).Gap(10).Children(func() {
		if ui.Tabs(c, &w.tab, "常规", "快捷键", "标注与导出", "OCR 与贴图").Changed() {
			w.cancelRecording()
		}
		ui.Column(c.Key(fmt.Sprint("page", w.tab))).Gap(6).Padding(12).Radius(12).Background(c.Theme().Surface).Border(1, c.Theme().Border).Children(func() {
			switch w.tab {
			case 0:
				w.general(c)
			case 1:
				w.shortcuts(c)
			case 2:
				w.export(c)
			case 3:
				w.ocr(c)
			}
		})
		if w.saveNote != "" {
			ui.Text(c, w.saveNote).FontSize(12).TextColor(waitColor)
		}
	})
}

func settingRow(c *ui.Context, label string, controls func()) {
	ui.Row(c).Height(32).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Text(c, label).FontSize(13).Grow(1)
		controls()
	})
}

func (w *settingsWindow) toggle(c *ui.Context, label string, value *bool) {
	settingRow(c, label, func() {
		if ui.Switch(c.Key(label), value).Label(label + "开关").Changed() {
			w.save()
		}
	})
}

func hint(c *ui.Context, text string) {
	ui.Text(c, text).FontSize(12).TextColor(c.Theme().TextMuted).MaxLines(1).Ellipsis("…").Tooltip(text)
}

func (w *settingsWindow) general(c *ui.Context) {
	settingRow(c, "开机自启", func() {
		if ui.Switch(c.Key("login"), &w.atLogin).Label("开机自启开关").Changed() {
			w.loginNote = ""
			if err := w.login.SetOpenAtLogin(w.atLogin); err != nil {
				switch msg := err.Error(); {
				case strings.Contains(msg, "bundle"):
					w.loginNote = "请从打包好的 InfiShot.app 启动，再开启开机自启。"
				case strings.Contains(msg, "Login Items") || strings.Contains(msg, "smRequiresApproval"):
					w.loginNote = "请在「系统设置 → 通用 → 登录项」中允许 InfiShot。"
				default:
					w.loginNote = "开机自启设置失败：" + msg
				}
			}
			w.atLogin = w.login.OpenAtLogin()
		}
	})
	if w.loginNote != "" {
		ui.Text(c, w.loginNote).FontSize(12).TextColor(waitColor).MaxLines(2).Tooltip(w.loginNote)
	}
	w.toggle(c, "左键点击菜单栏图标截图，右键打开菜单", &w.draft.TrayClickCapture)
	w.toggle(c, "截图后显示快捷浮窗", &w.draft.QuickAccessEnabled)
	settingRow(c, "浮窗停留时间（秒）", func() {
		if ui.NumberInput(c, &w.seconds, 1, 60, 1).Width(110).Changed() {
			w.draft.QuickAccessSeconds = int(w.seconds)
			w.save()
		}
	})
	settingRow(c, "延时截图倒计时（秒）", func() {
		if ui.NumberInput(c, &w.delay, 1, 60, 1).Width(110).Changed() {
			w.draft.DelaySeconds = int(w.delay)
			w.save()
		}
	})
	settingRow(c, "URL Scheme 自动化 (infishot://)", func() {
		registered := w.urlSchemeRegistered != nil && w.urlSchemeRegistered(infiShotURLScheme)
		if registered {
			ui.Badge(c, "已注册").TextColor(okColor).Tooltip("系统已关联 infishot:// 协议")
		} else {
			ui.Badge(c, "未注册").TextColor(waitColor).Tooltip("打包为 InfiShot.app 并运行后自动注册 infishot:// 协议")
		}
		if ui.Button(c.Key("copy-url-example"), "复制调用示例").Clicked() {
			w.a.writeClipboardText(urlSchemeExampleCmd)
			w.urlCopyNote = "已复制调用示例：" + urlSchemeExampleCmd
			w.a.notify("已复制 URL Scheme 示例", urlSchemeExampleCmd)
		}
	})
	if w.urlCopyNote != "" {
		hint(c, w.urlCopyNote)
	} else {
		hint(c, `示例：`+urlSchemeExampleCmd+`（支持 ocr / pin / settings?tab=shortcuts / toggle-pins）`)
	}
	settingRow(c, "手动编辑后请重启应用", func() {
		if ui.Button(c, "打开配置文件…").Clicked() {
			w.a.openConfig()
		}
	})
}

func (w *settingsWindow) cancelRecording() {
	if w.recording != "" {
		w.recording = ""
		w.a.shortcuts.Resume()
	}
}

func (w *settingsWindow) applyPreset(name string) {
	w.cancelRecording()
	w.warningID = ""
	if applyShortcutPreset(&w.draft, name) {
		w.preset = name
		w.save()
	}
}

func (w *settingsWindow) record(s shortcutSpec, ev ui.InputEvent) bool {
	if w.recording != s.id || ev.Kind != ui.InputKeyDown {
		return false
	}
	if ev.Repeat {
		return true
	}
	acc := accelerator(ev)
	if acc == "" {
		return true
	}
	if ev.Mods == 0 {
		switch acc {
		case "Escape":
			w.cancelRecording()
			return true
		case "Delete", "Backspace":
			acc = ""
		}
	}
	st := w.a.shortcuts.CheckAccelerator(s.id, acc)
	if st.detail != "" {
		w.warningID, w.warning = s.id, st.detail
	} else {
		*s.field(&w.draft) = acc
		w.save()
	}
	w.cancelRecording()
	return true
}

func (w *settingsWindow) shortcuts(c *ui.Context) {
	// Top summary diagnostic banner.
	sum := w.a.shortcuts.summary()
	bannerColor := okColor
	bannerText := fmt.Sprintf("诊断正常：已注册 %d 项快捷键，未发现已知冲突", sum.registered)
	if sum.conflicts > 0 {
		bannerColor = waitColor
		bannerText = fmt.Sprintf("发现 %d 项快捷键冲突（已注册 %d 项），可修改组合或应用推荐预设", sum.conflicts, sum.registered)
	}
	ui.Row(c).PaddingX(10).PaddingY(6).Radius(8).Gap(8).AlignItems(ui.Center).
		Background(c.Theme().Background).Border(1, c.Theme().Border).Children(func() {
		ui.Box(c).Size(8, 8).Radius(4).Background(bannerColor)
		ui.Text(c, bannerText).FontSize(12).TextColor(bannerColor).Grow(1).MaxLines(1).Ellipsis("…").Tooltip(bannerText)
	})

	for _, s := range shortcutSpecs {
		settingRow(c, s.label, func() {
			st := w.a.shortcuts.status[s.id]
			message := st.detail
			if w.warningID == s.id {
				message = w.warning
			}
			switch {
			case message != "":
				ui.Badge(c, message).Tooltip(message).TextColor(waitColor)
			case w.a.shortcuts.actions[s.id] == nil:
				ui.Badge(c, "预留").Tooltip("对应功能接入后自动注册")
			case st.state == shortcutOK:
				ui.Badge(c, "已注册").Tooltip("已注册（未发现已知冲突）").TextColor(okColor)
			}
			label := *s.field(&w.draft)
			if label == "" {
				label = "未设置"
			}
			if w.recording == s.id {
				label = "请按组合键…"
			}
			b := ui.Button(c.Key(s.id), label).Width(186).Label("录制" + s.label)
			if b.Clicked() {
				w.cancelRecording()
				w.warningID = ""
				w.recording = s.id
				w.a.shortcuts.Suspend()
				c.Invalidate()
			}
			if w.recording == s.id {
				b.Focus().HandleInput(func(ev ui.InputEvent) bool { return w.record(s, ev) })
			}
		})
	}
	ui.Row(c).Height(34).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Select(c.Key("shortcut-preset"), &w.preset, shortcutPresetNames()).Width(176)
		if ui.Button(c.Key("apply-preset"), "应用预设").Clicked() {
			w.applyPreset(w.preset)
		}
		if ui.Button(c.Key("recheck-shortcuts"), "重新检测冲突").Clicked() {
			w.cancelRecording()
			w.warningID = ""
			w.a.shortcuts.Recheck()
			c.Invalidate()
		}
		ui.Spacer(c)
		if ui.Button(c.Key("reset-shortcuts"), "恢复默认").Clicked() {
			w.applyPreset(shortcutPresets[0].name)
		}
	})
	hint(c, "Esc 取消录制，删除键清空。免辅助功能权限，可检测应用内重复、macOS 系统快捷键及独占热键。")
	hint(c, "探测边界：无法检测其他应用共享注册或事件拦截的按键；预留项暂不注册。")
}

func (w *settingsWindow) chooseDirectory() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: w.win, Directory: true})
	if err != nil {
		w.a.fail("无法选择文件夹", err)
		return
	}
	if len(paths) > 0 {
		w.win.Update(func() { w.draft.SaveDir = paths[0]; w.save() })
	}
}

func (w *settingsWindow) export(c *ui.Context) {
	d := &w.draft
	settingRow(c, "保存目录", func() {
		path := d.SaveDir
		if path == "" {
			path = "~/Pictures/InfiShot"
		}
		ui.Text(c, path).FontSize(12).Width(286).MaxLines(1).Ellipsis("…").Tooltip(path)
		if ui.Button(c, "选择…").Clicked() {
			go w.chooseDirectory()
		}
	})
	settingRow(c, "默认导出格式", func() {
		if ui.Select(c, &w.format, []string{"PNG", "JPG", "WebP"}).Width(140).Changed() {
			d.ExportFormat = strings.ToLower(w.format)
			w.save()
		}
	})
	settingRow(c, fmt.Sprintf("导出质量  %d%%", d.ExportQuality), func() {
		if ui.StepSlider(c, &w.quality, 1, 100, 1).Width(240).Changed() {
			d.ExportQuality = int(w.quality)
			w.save()
		}
	})
	w.toggle(c, "Retina 截图从 2× 缩小至 1×", &d.Downsample1x)
	settingRow(c, "文件名模板", func() {
		if ui.TextInput(c.Key("template"), &d.FilenameTemplate).Label("编辑文件名模板").Width(314).Changed() && validTemplate(d.FilenameTemplate) {
			w.save()
		}
	})
	if validTemplate(d.FilenameTemplate) {
		hint(c, "预览  "+d.filenamePreview(time.Now()))
	} else {
		hint(c, "请输入合法文件名，不能包含路径或未知变量。")
	}
	hint(c, "可用变量  {date}  {time}  {datetime}  {w}  {h}  {format}  {seq}")
	w.toggle(c, "记住标注颜色和粗细", &d.RememberAnnotateStyle)
	hint(c, "多格式导出和样式记忆将在对应功能上线后生效。")
}

func (w *settingsWindow) saveOCRMode() {
	w.draft.OCRDisplayMode = modeValues[max(0, slices.Index(modeLabels, w.mode))]
	w.save()
}

func (w *settingsWindow) ocr(c *ui.Context) {
	d := &w.draft
	settingRow(c, "识别语言", func() {
		for i, label := range []string{"简体中文", "繁体中文", "英语"} {
			if ui.Checkbox(c, &w.languages[i], label).Changed() {
				lang := defaultConfig().OCRLanguages[i]
				langs := slices.DeleteFunc(slices.Clone(d.OCRLanguages), func(l string) bool { return l == lang })
				if w.languages[i] {
					langs = append(langs, lang)
				}
				d.OCRLanguages = langs
				w.save()
			}
		}
	})
	w.toggle(c, "识别后自动复制文字", &d.OCRAutoCopy)
	settingRow(c, "小区域识别结果", func() {
		if ui.Select(c, &w.mode, modeLabels).Width(160).Changed() {
			w.saveOCRMode()
		}
	})
	w.toggle(c, "自动识别贴图文字，允许直接选字", &d.PinSelectText)
	w.toggle(c, "智能识别与边缘吸附", &d.Snap)
}
