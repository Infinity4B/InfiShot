package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/Infinity4B/infishot/internal/capture"
	"github.com/Infinity4B/infishot/internal/ocr"
)

// Native callbacks and views run on the main thread. Background encoders
// use snapshots of export settings and synchronize history separately.
type app struct {
	cfg        config
	cfgPath    string
	tray       *mygo.Tray
	screenshot *captureSession
	pins       []*pin
	ocrs       []*ocrWindow
	shortcuts  *shortcutManager
	settings   *settingsWindow
	configMu   sync.Mutex // serializes style changes, timer and settings writes
	configErr  error
	styleTimer *time.Timer
	welcome    *welcome
	// saves tracks open save panels keyed by image, so repeated ⇧⌘S on the same
	// image focuses its panel while a different image opens its own panel.
	// Open pins stay lowered whenever len(saves) > 0.
	saves       map[*image.RGBA]saveHandle
	savePanel   savePanel // nil uses platformSavePanel
	hud         toastHUD
	qa          *quickAccessCard
	history     screenshotHistory
	recentDirs  []string
	exportSeq   int
	dispatch    func(func()) // main-thread dispatcher in headless tests
	delay       *delayBadge
	lastSel     lastSelection
	urlMu       sync.Mutex
	isReady     bool
	pendingURLs []string
	// Optional hooks for deterministic unit tests; nil uses production behavior.
	toastFn         func(req toastReq)
	notifyFn        func(title, body string)
	ocrRecognize    func(img []byte, langs ...string) (ocr.Result, error)
	clipboardText   func(text string)
	openOCR         func(img *image.RGBA, near mygo.Rectangle, prefilled *ocrOutcome)
	displaysFn      func() []mygo.Display
	cursorFn        func() mygo.Point
	takeRegionFn    func(capture.Rect) (*image.RGBA, error)
	useFn           func(act action, img *image.RGBA, at mygo.Rectangle, invertOCR bool, scale float64)
	startCaptureFn  func(ocrOnly bool)
	mayCaptureFn    func() bool
	hasOwnPopupMenu func() bool
	urlDispatchFn   func(act urlAction)
	togglePinsFn    func()
	newPinFn        func(img *image.RGBA, at mygo.Rectangle) *pin
	enterAnnotateFn func(p *pin)
	// grantedAtStart is whether the app had the Screen Recording
	// permission when it started: macOS lets it capture only then.
	grantedAtStart bool
}

func (a *app) ready() {
	path, err := configPath()
	a.cfg, a.cfgPath = defaultConfig(), path
	if err == nil {
		var warnings []string
		a.cfg, warnings, err = loadConfig(path)
		for _, msg := range warnings {
			log.Printf("配置文件 %s: %s", path, msg)
		}
	}
	a.configErr = err
	if err != nil {
		log.Printf("暂停写入配置 %s: %v", path, err)
	}
	a.history.setLimit(a.cfg.HistoryLimit)
	a.hud.avoidBounds = func() mygo.Rectangle { return a.qa.currentBounds() }
	a.grantedAtStart = screenGranted()
	a.shortcuts = newShortcutManager(mygo.GlobalShortcut, map[string]func(){
		"captureShortcut":      func() { a.capture(false) },
		"ocrShortcut":          func() { a.capture(true) },
		"pinClipboardShortcut": a.pinClipboard,
		"togglePinsShortcut":   a.toggleAllPinsVisible,
		"fullscreenShortcut":   a.captureFullscreen,
		"lastRegionShortcut":   a.captureLastRegion,
		"delayCaptureShortcut": a.triggerDelayCapture,
	})
	a.shortcuts.Reconcile(a.cfg)

	a.tray, err = mygo.NewTray(mygo.TrayOptions{
		ID:             "infishot",
		Icon:           trayIcon(),
		IconIsTemplate: true,
		ToolTip:        "InfiShot 截图",
		Menu:           a.trayMenu(),
	})
	if err != nil {
		log.Fatal("托盘图标: ", err)
	}
	a.tray.OnClick(func() {
		if a.cfg.TrayClickCapture {
			a.capture(false)
		}
	})
	a.tray.OnRightClick(func() {
		if a.cfg.TrayClickCapture {
			a.tray.SetMenu(a.menu())
			a.tray.PopUpMenu()
			a.tray.SetMenu(a.trayMenu())
		}
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		a.flushAnnotationStyle()
		ocr.CloseWorker()
		if a.delay != nil {
			a.delay.close()
		}
		a.hud.close()
		a.closeQuickAccess()
		a.history.setLimit(0)
		dragFiles.close()
		a.tray.Destroy()
		a.tray = nil
	})

	// Set up before the first capture: the permission, then the shortcuts.
	if !a.grantedAtStart || !a.welcomed() {
		a.openWelcome()
	}

	var failed []string
	for _, s := range shortcutSpecs {
		if st := a.shortcuts.status[s.id]; st.detail != "" {
			failed = append(failed, s.label+" · "+st.detail)
		}
	}
	if len(failed) > 0 {
		a.notify("部分快捷键不可用", strings.Join(failed, "\n")+"\n请在「设置 → 快捷键」中修改。")
	}
	a.markReadyAndFlushURLs()
}

// MyGo delivers OnClick only when no menu is attached.
func (a *app) trayMenu() *mygo.Menu {
	if a.cfg.TrayClickCapture {
		return nil
	}
	return a.menu()
}

func (a *app) configSnapshot() config {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	return a.cfg
}

// Called on the main thread with configMu held so a concurrent style
// update cannot be lost between copying and replacing the configuration.
func (a *app) applyConfig(next config) {
	next.normalize()
	a.cfg = next
	a.history.setLimit(next.HistoryLimit)
	if !next.QuickAccessEnabled {
		a.hideQuickAccess()
	}
	if a.shortcuts != nil {
		a.shortcuts.Reconcile(next)
	}
	a.rebuildTray()
}

func (a *app) updateConfig(edit func(*config)) error {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	next := a.cfg
	edit(&next)
	a.applyConfig(next)
	return a.persistLocked()
}

func (a *app) persistLocked() error {
	if a.configErr != nil {
		return a.configErr
	}
	return saveConfig(a.cfgPath, a.cfg)
}

func (a *app) rememberAnnotationStyle(colorIdx, sizeIdx int) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if !a.cfg.RememberAnnotateStyle {
		return
	}
	a.cfg.LastAnnotateColor = clampInt(colorIdx, 0, len(palette)-1)
	a.cfg.LastAnnotateSize = clampInt(sizeIdx, 0, len(sizes[toolRect])-1)
	if a.styleTimer != nil {
		a.styleTimer.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(350*time.Millisecond, func() {
		a.configMu.Lock()
		defer a.configMu.Unlock()
		if a.styleTimer == timer {
			a.flushStyleLocked()
		}
	})
	a.styleTimer = timer
}

func (a *app) flushAnnotationStyle() {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.flushStyleLocked()
}
func (a *app) flushStyleLocked() {
	if a.styleTimer == nil {
		return
	}
	a.styleTimer.Stop()
	a.styleTimer = nil
	if err := a.persistLocked(); err != nil {
		log.Printf("保存标注样式: %v", err)
	}
}

func (a *app) openConfig() {
	if err := mygo.Shell.OpenPath(a.cfgPath); err != nil {
		a.fail("无法打开配置文件", err)
	}
}

const (
	menuClosePollInterval = 15 * time.Millisecond
	menuCloseTimeout      = 250 * time.Millisecond
)

// afterMenuClosed waits until the app's popup menu window disappears (polling
// every 15ms with a 250ms safety cap) and then runs fn on the main thread.
func (a *app) afterMenuClosed(fn func()) {
	hasPopup := a.hasOwnPopupMenu
	if hasPopup == nil {
		hasPopup = capture.HasOwnPopupMenu
	}
	go func() {
		waitMenuClosed(hasPopup, menuClosePollInterval, menuCloseTimeout)
		mygo.RunOnMain(fn)
	}()
}

func (a *app) menu() *mygo.Menu {
	later := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		// Let the menu close before the screen is captured.
		return func(*mygo.MenuItem, *mygo.Window) {
			a.afterMenuClosed(fn)
		}
	}
	items := []*mygo.MenuItem{
		{Label: "截图", Accelerator: a.cfg.CaptureShortcut, Click: later(func() { a.capture(false) })},
		{Label: "全屏截图", Accelerator: a.cfg.FullscreenShortcut, Click: later(a.captureFullscreen)},
		{Label: "复截上次区域", Accelerator: a.cfg.LastRegionShortcut, Click: later(a.captureLastRegion)},
		{Label: "延时截图", Submenu: []*mygo.MenuItem{
			{Label: "3 秒后截图", Click: func(*mygo.MenuItem, *mygo.Window) { a.startDelayCapture(3) }},
			{Label: "5 秒后截图", Click: func(*mygo.MenuItem, *mygo.Window) { a.startDelayCapture(5) }},
			{Label: "10 秒后截图", Click: func(*mygo.MenuItem, *mygo.Window) { a.startDelayCapture(10) }},
		}},
		{Label: "截图并识别文字", Accelerator: a.cfg.OCRShortcut, Click: later(func() { a.capture(true) })},
		mygo.Separator(),
		{Label: "从剪贴板贴图", Accelerator: a.cfg.PinClipboardShortcut, Click: func(*mygo.MenuItem, *mygo.Window) { a.pinClipboard() }},
		a.historyMenu(),
		{Label: a.togglePinsLabel(), Accelerator: a.cfg.TogglePinsShortcut, Click: func(*mygo.MenuItem, *mygo.Window) { a.toggleAllPinsVisible() }},
		{Label: "关闭所有贴图", Click: func(*mygo.MenuItem, *mygo.Window) { a.closePins() }},
		mygo.Separator(),
		{Label: "设置…", Accelerator: "Cmd+,", Click: func(*mygo.MenuItem, *mygo.Window) { a.openSettings() }},
		{Label: "打开配置文件…", Click: func(*mygo.MenuItem, *mygo.Window) { a.openConfig() }},
		{Label: "打开截图文件夹", Click: func(*mygo.MenuItem, *mygo.Window) {
			dir := a.configSnapshot().saveDir()
			_ = os.MkdirAll(dir, 0o755)
			if err := mygo.Shell.OpenPath(dir); err != nil {
				a.fail("无法打开文件夹", err)
			}
		}},
		mygo.Separator(),
		{Label: "退出 InfiShot", Role: mygo.RoleQuit},
	}
	if n := a.ghostCount(); n > 0 {
		items = append([]*mygo.MenuItem{{Label: fmt.Sprintf("恢复所有穿透贴图 (%d)", n), Click: func(*mygo.MenuItem, *mygo.Window) {
			for _, p := range a.pins {
				p.setGhost(false)
			}
			a.notify("已恢复所有穿透贴图", "")
		}}, mygo.Separator()}, items...)
	}
	return mygo.NewMenu(items)
}

func (a *app) displays() []mygo.Display {
	if a.displaysFn != nil {
		return a.displaysFn()
	}
	return mygo.Screen.Displays()
}

func (a *app) cursorPoint() mygo.Point {
	if a.cursorFn != nil {
		return a.cursorFn()
	}
	return mygo.Screen.CursorScreenPoint()
}

func (a *app) takeRegion() func(capture.Rect) (*image.RGBA, error) {
	if a.takeRegionFn != nil {
		return a.takeRegionFn
	}
	return capture.Region
}

func (a *app) startInteractiveCapture(ocrOnly bool) {
	if a.startCaptureFn != nil {
		a.startCaptureFn(ocrOnly)
		return
	}
	a.capture(ocrOnly)
}

func (a *app) cancelDelayCapture() bool {
	if a.delay == nil {
		return false
	}
	return a.delay.cancel()
}

// triggerDelayCapture starts a delayed capture with cfg.DelaySeconds, or
// cancels an active countdown when triggered again.
func (a *app) triggerDelayCapture() {
	if a.delay != nil && a.delay.active() {
		a.delay.cancel()
		a.notify("已取消延时截图", "")
		return
	}
	a.startDelayCapture(a.configSnapshot().DelaySeconds)
}

func (a *app) startDelayCapture(seconds int) {
	a.startDelayCaptureWith(seconds, func() {
		a.startInteractiveCapture(false)
	})
}

func (a *app) startDelayCaptureWith(seconds int, onCapture func()) {
	if a.screenshot != nil {
		a.screenshot.focus(a.cursorPoint())
		return
	}
	if !a.mayCapture() {
		return
	}
	a.hideQuickAccess()
	if a.delay == nil {
		a.delay = &delayBadge{a: a}
	}
	a.delay.start(seconds, onCapture)
}

func (a *app) recordLastSelection(displayBounds mygo.Rectangle, sel rect) {
	if displayBounds.Width <= 0 || displayBounds.Height <= 0 || sel.W < minSelectionSize || sel.H < minSelectionSize {
		return
	}
	a.lastSel = lastSelection{
		displayBounds: displayBounds,
		sel:           sel,
		valid:         true,
	}
}

// captureFullscreen snapshots the display under the cursor and copies it.
func (a *app) captureFullscreen() {
	a.cancelDelayCapture()
	if a.screenshot != nil {
		a.screenshot.focus(a.cursorPoint())
		return
	}
	if !a.mayCapture() {
		return
	}
	a.hud.hide()
	a.hideQuickAccess()
	shot, err := captureFullscreenDisplay(a.displays(), a.cursorPoint(), a.takeRegion())
	if err != nil {
		a.fail("全屏截图失败", err)
		return
	}
	a.useWith(actCopy, shot.img, shot.display.Bounds, false, displayScale(shot.display, shot.img))
	a.notify("已复制全屏截图", fmt.Sprintf("%d × %d", shot.img.Bounds().Dx(), shot.img.Bounds().Dy()))
}

// captureLastRegion re-captures the last completed overlay selection on the
// same display, or falls back to interactive capture if unavailable.
func (a *app) captureLastRegion() {
	a.cancelDelayCapture()
	if a.screenshot != nil {
		a.screenshot.focus(a.cursorPoint())
		return
	}
	if !a.mayCapture() {
		return
	}
	a.hud.hide()
	a.hideQuickAccess()
	shot, at, scale, reason, err := captureLastRegionFrom(a.lastSel, a.displays(), a.takeRegion())
	if err != nil {
		a.fail("复截上次区域失败", err)
		return
	}
	if reason != "" {
		a.notify("已切换为常规截图", reason)
		a.startInteractiveCapture(false)
		return
	}
	a.useWith(actCopy, shot, at, false, scale)
	a.notify("已复截上次区域", fmt.Sprintf("%d × %d", shot.Bounds().Dx(), shot.Bounds().Dy()))
}

// capture snapshots the available displays and starts one selection session.
func (a *app) capture(ocrOnly bool) {
	a.cancelDelayCapture()
	if a.screenshot != nil {
		a.screenshot.focus(a.cursorPoint())
		return
	}
	if !a.mayCapture() {
		return
	}
	a.hud.hide()
	a.hideQuickAccess()
	// Get the windows and take all snapshots before any overlay is shown.
	wins, err := capture.Windows()
	if err != nil {
		log.Printf("窗口列表: %v", err)
	}
	shots, err := captureDisplays(a.displays(), a.takeRegion())
	if len(shots) == 0 {
		if err == nil {
			err = errors.New("没有可截图的显示器")
		}
		a.fail("截图失败", err)
		return
	}
	if err != nil {
		log.Printf("部分显示器截图失败: %v", err)
	}
	s := &captureSession{app: a}
	a.screenshot = s
	for _, shot := range shots {
		s.overlays = append(s.overlays, newOverlay(a, s, shot.display, shot.img, wins, ocrOnly))
	}
	s.focus(a.cursorPoint())
}

// mayCapture reports whether the app may capture the screen, and otherwise
// opens the welcome window to set it up. Without the Screen Recording
// permission macOS captures the wallpaper and nothing else, and an app
// that got it after it started must start again.
func (a *app) mayCapture() bool {
	if a.mayCaptureFn != nil {
		return a.mayCaptureFn()
	}
	if a.grantedAtStart && screenGranted() {
		return true
	}
	a.openWelcome()
	return false
}

// use does what the user chose with a captured image. at is where the
// image is on screen, in desktop points, for those that place a window
// by it.
func (a *app) use(act action, img *image.RGBA, at mygo.Rectangle) {
	a.useWith(act, img, at, false, 1)
}

func (a *app) useWith(act action, img *image.RGBA, at mygo.Rectangle, invertOCR bool, scale float64) {
	if a.useFn != nil {
		a.useFn(act, img, at, invertOCR, scale)
		return
	}
	switch act {
	case actCopy:
		e := a.history.reserve(img, scale)
		go func() {
			data, err := encodePNG(img, png.BestSpeed)
			if err != nil {
				a.fail("复制失败", err)
				return
			}
			if a.copyPNG(data) {
				a.record(e, img, data)
				a.presentQuickAccess(img, scale, at, "", e.id)
			}
		}()
	case actQuickSave:
		a.exportAt(img, scale, at, false)
	case actSaveAs:
		a.exportAt(img, scale, at, true)
	case actPin:
		a.pins = append(a.pins, newPin(a, img, at))
		go a.record(a.history.reserve(img, scale), img, nil)
	case actOCR:
		a.startOCR(img, at, invertOCR)
	}
}

func (a *app) copyPNG(data []byte) bool {
	if err := mygo.Clipboard.Write(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, data)))); err != nil {
		a.fail("复制失败", err)
		return false
	}
	a.notify("已复制到剪贴板", "")
	return true
}

type saveOptions struct {
	ext, format string
	title       string
	dir         string
	name        string
}

// savePanel presents the native save dialog without blocking the main thread.
// Platform files provide platformSavePanel.
type savePanel interface {
	// show opens a save panel and returns a handle that brings it forward
	// while open. It calls done on the main thread when the panel closes with
	// the chosen path, or "" if cancelled. If done is invoked synchronously
	// (e.g. on setup failure), show may return nil.
	show(opts saveOptions, done func(path string, err error)) saveHandle
}

// saveHandle refers to an open save panel on the main thread.
type saveHandle interface {
	focus()
}

// saveOpen reports whether any save panel is currently open.
func (a *app) saveOpen() bool { return len(a.saves) > 0 }

func (a *app) saveOnMain(img *image.RGBA) { a.export(img, 1, true) }

// Snapshot format, scale and template before showing a modeless panel.
func (a *app) export(img *image.RGBA, scale float64, ask bool) {
	a.exportAt(img, scale, mygo.Rectangle{}, ask)
}

func (a *app) exportAt(img *image.RGBA, scale float64, at mygo.Rectangle, ask bool) {
	if h, ok := a.saves[img]; ask && ok {
		if h != nil {
			h.focus()
		}
		return
	}
	cfg := a.configSnapshot()
	if cfg.ExportFormat == "" {
		cfg.ExportFormat = "png"
	}
	opt := exportOptions{Format: cfg.ExportFormat, Quality: cfg.ExportQuality, Downsample1x: cfg.Downsample1x, DisplayScale: scale}
	size := opt.size(img.Rect.Size())
	a.exportSeq++
	name := renderFilename(cfg.FilenameTemplate, exportMeta{Time: time.Now(), Width: size.X, Height: size.Y, Seq: a.exportSeq, Format: opt.Format})
	dir := cfg.saveDir()
	save := func(chosen string) {
		e := a.history.reserve(img, scale)
		go a.writeScreenshot(img, e, opt, dir, name, chosen, at, !ask)
	}
	if !ask {
		save("")
		return
	}
	panel := a.savePanel
	if panel == nil {
		panel = platformSavePanel
	}
	if a.saves == nil {
		a.saves = map[*image.RGBA]saveHandle{}
	}
	first := len(a.saves) == 0
	// Reserve the slot before show so a synchronous done callback deletes it
	// cleanly without leaving a stale entry behind.
	var closed bool
	a.saves[img] = nil
	if first {
		a.lowerPins()
	}

	_ = os.MkdirAll(dir, 0o755)
	opts := saveOptions{
		title:  "保存截图",
		dir:    dir,
		name:   name + "." + opt.Format,
		ext:    opt.Format,
		format: opt.Format,
	}
	h := panel.show(opts, func(path string, err error) {
		closed = true
		delete(a.saves, img)
		if len(a.saves) == 0 {
			a.raisePins()
		}
		if err != nil {
			a.fail("保存截图", err)
			return
		}
		if path == "" {
			return
		}
		save(ensureExt(path, opts.ext))
	})
	if !closed {
		a.saves[img] = h
	}
}

func (a *app) onMain(fn func()) {
	if a.dispatch != nil {
		a.dispatch(fn)
		return
	}
	mygo.RunOnMain(fn)
}

func (a *app) writeScreenshot(img *image.RGBA, e historyEntry, opt exportOptions, dir, name, chosen string, at mygo.Rectangle, quickAccess bool) {
	data, ext, err := encodeImage(img, opt)
	if err != nil {
		a.fail("保存失败", err)
		return
	}
	path, err := writeExport(dir, name, ext, chosen, data)
	if err != nil {
		a.fail("保存失败", err)
		return
	}
	a.onMain(func() { a.saved(path) })
	if ext != "png" || opt.size(img.Rect.Size()) != img.Rect.Size() {
		data = nil
	}
	a.record(e, img, data)
	if quickAccess {
		a.presentQuickAccess(img, opt.DisplayScale, at, path, e.id)
	}
}

func (a *app) saved(path string) {
	if a.hud.closed {
		return
	}
	dir := filepath.Dir(path)
	a.recentDirs = slices.DeleteFunc(a.recentDirs, func(d string) bool { return d == dir })
	a.recentDirs = append([]string{dir}, a.recentDirs...)
	a.recentDirs = a.recentDirs[:min(5, len(a.recentDirs))]
	a.toast(toastReq{
		Text: "已保存截图", Detail: filepath.Base(path),
		ActionLabel: "在访达中显示", OnAction: func() { mygo.Shell.ShowItemInFolder(path) },
	})
}

func (a *app) lowerPins() {
	for _, p := range a.pins {
		if p.win != nil && !p.win.IsDestroyed() {
			p.setLevel(lowerPin)
		}
	}
}

func (a *app) raisePins() {
	for _, p := range a.pins {
		if p.win != nil && !p.win.IsDestroyed() {
			p.setLevel(raisePin)
		}
	}
}

// ensurePNGExt appends ".png" when path does not already end in it.
func ensurePNGExt(path string) string {
	return ensureExt(path, "png")
}

func writeSavedPNG(path string, img image.Image) error {
	data, err := encodePNG(img, png.DefaultCompression)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// pinClipboard pins the image on the clipboard under the pointer.
func (a *app) pinClipboard() {
	data := mygo.Clipboard.ReadImage()
	if len(data) == 0 {
		a.notify("剪贴板中没有图片", "先复制一张图片，再使用「从剪贴板贴图」。")
		return
	}
	// In sRGB, whatever profile the image carries.
	img, err := capture.Decode(data)
	if err != nil {
		a.fail("无法读取剪贴板中的图片", err)
		return
	}
	a.pins = append(a.pins, newPin(a, img, imagePlacement(img, 0)))
}

func imagePlacement(img *image.RGBA, scale float64) mygo.Rectangle {
	cur := mygo.Screen.CursorScreenPoint()
	d := mygo.Screen.DisplayNearestPoint(cur)
	if scale <= 0 {
		scale = d.ScaleFactor
	}
	if scale <= 0 {
		scale = 1
	}
	// At the display's scale, as a screenshot of it would be, and no
	// larger than most of its work area.
	w, h := float64(img.Rect.Dx())/scale, float64(img.Rect.Dy())/scale
	area := d.WorkArea
	if k := min(1, 0.8*float64(area.Width)/w, 0.8*float64(area.Height)/h); k < 1 {
		w, h = w*k, h*k
	}
	at := mygo.Rectangle{Width: max(1, int(w)), Height: max(1, int(h))}
	at.X = clampInt(cur.X-at.Width/2, area.X, area.X+area.Width-at.Width)
	at.Y = clampInt(cur.Y-at.Height/2, area.Y, area.Y+area.Height-at.Height)
	return at
}

func (a *app) ghostCount() int {
	n := 0
	for _, p := range a.pins {
		if p.ghost {
			n++
		}
	}
	return n
}

func (a *app) hasHiddenPins() bool {
	return slices.ContainsFunc(a.pins, func(p *pin) bool { return p.hidden })
}

func (a *app) togglePinsLabel() string {
	if a.hasHiddenPins() {
		return "显示所有贴图"
	}
	return "隐藏所有贴图"
}

func (a *app) toggleAllPinsVisible() {
	// Restore only windows hidden by this command. A new pin may have
	// appeared while the earlier group was hidden.
	restore := a.hasHiddenPins()
	for _, p := range a.pins {
		if p.win == nil || p.win.IsDestroyed() {
			continue
		}
		if restore {
			if !p.hidden {
				continue
			}
			p.hidden = false
			if mygo.App.IsReady() {
				p.restoreLevel()
				p.win.ShowInactive()
			}
			p.win.Invalidate()
			if p.mode != pinView {
				p.showToolbar()
				p.focusWindow()
			}
		} else if !mygo.App.IsReady() || p.win.IsVisible() {
			p.hidden = true
			p.stopGestures()
			p.hideToolbar()
			if mygo.App.IsReady() {
				p.win.Hide()
			}
		}
	}
	a.rebuildTray()
}

func (a *app) closePins() {
	for _, p := range slices.Clone(a.pins) {
		p.close()
	}
}

func (a *app) removePin(p *pin) {
	a.pins = slices.DeleteFunc(a.pins, func(q *pin) bool { return q == p })
	if p.ghost || p.hidden {
		a.rebuildTray()
	}
}

func (a *app) removeOCR(o *ocrWindow) {
	a.ocrs = slices.DeleteFunc(a.ocrs, func(q *ocrWindow) bool { return q == o })
}

func (a *app) notify(title, body string) {
	a.toast(toastReq{Text: title, Detail: body})
}

func (a *app) writeClipboardText(text string) {
	if a.clipboardText != nil {
		a.clipboardText(text)
		return
	}
	mygo.Clipboard.WriteText(text)
}

func (a *app) fail(title string, err error) {
	log.Printf("%s: %v", title, err)
	a.toast(toastReq{Text: title, Detail: err.Error(), Kind: toastError})
}

// encodePNG encodes img, marked as sRGB, which its pixels are in (see
// capture.Decode).
func encodePNG(img image.Image, level png.CompressionLevel) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: level}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("PNG 编码: %w", err)
	}
	return withSRGB(buf.Bytes()), nil
}

// withSRGB adds an sRGB chunk to a PNG after its header (IHDR), for the
// apps that take an image without one to be in another space.
func withSRGB(data []byte) []byte {
	const ihdrEnd = 8 + 8 + 13 + 4 // signature, then IHDR: length and type, data, CRC
	if len(data) < ihdrEnd || string(data[12:16]) != "IHDR" {
		return data
	}
	chunk := []byte{0, 0, 0, 1, 's', 'R', 'G', 'B', 0} // length 1, type, perceptual intent
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	out := make([]byte, 0, len(data)+len(chunk))
	out = append(out, data[:ihdrEnd]...)
	out = append(out, chunk...)
	return append(out, data[ihdrEnd:]...)
}
