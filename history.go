package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
)

type historyEntry struct {
	id            uint64
	createdAt     time.Time
	width, height int
	scale         float64
	thumbPNG      []byte // released once MyGo owns its copy
	icon          *mygo.MenuIcon
	path          string
}

// Reserve IDs before encoding so slow encodes cannot reorder captures or
// restore a screenshot after Clear. Only metadata survives publication.
type screenshotHistory struct {
	mu            sync.Mutex
	head, count   int
	dir           string
	next, cleared uint64
	entries       []historyEntry // ring, newest at head
}

func (h *screenshotHistory) reserve(img *image.RGBA, scale float64) historyEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.entries) == 0 {
		return historyEntry{}
	}
	h.next++
	return historyEntry{id: h.next, createdAt: time.Now(), width: img.Rect.Dx(), height: img.Rect.Dy(), scale: scale}
}

func thumbnail(img *image.RGBA) ([]byte, error) {
	s := img.Rect.Size()
	k := 32 / float64(max(s.X, s.Y))
	dst := image.NewRGBA(image.Rect(0, 0, max(1, int(math.Round(float64(s.X)*k))), max(1, int(math.Round(float64(s.Y)*k)))))
	draw.ApproxBiLinear.Scale(dst, dst.Rect, img, img.Rect, draw.Src, nil)
	return encodePNG(dst, png.DefaultCompression)
}

func (h *screenshotHistory) add(e historyEntry, img *image.RGBA, data []byte) error {
	var err error
	if data == nil {
		data, err = encodePNG(img, png.BestSpeed)
		if err != nil {
			return err
		}
	}
	e.thumbPNG, err = thumbnail(img)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.id <= h.cleared || len(h.entries) == 0 {
		return nil
	}
	if h.count == len(h.entries) && e.id <= h.at(h.count-1).id {
		return nil
	}
	if h.dir == "" {
		h.dir, err = cacheDir("infishot-history")
		if err != nil {
			return err
		}
	}
	e.path = filepath.Join(h.dir, fmt.Sprintf("%d.png", e.id))
	if err = os.WriteFile(e.path, data, 0600); err != nil {
		os.Remove(e.path)
		return err
	}
	if h.count == len(h.entries) {
		h.evict()
	}
	h.head = (h.head + len(h.entries) - 1) % len(h.entries)
	h.count++
	// Usually O(1). Only delayed encodes need to move past newer entries.
	i := 0
	for i+1 < h.count && h.at(i+1).id > e.id {
		*h.at(i) = *h.at(i + 1)
		i++
	}
	*h.at(i) = e
	return nil
}

func (h *screenshotHistory) at(i int) *historyEntry {
	return &h.entries[(h.head+i)%len(h.entries)]
}

func (h *screenshotHistory) evict() {
	h.count--
	last := h.at(h.count)
	if err := os.Remove(last.path); err != nil && !os.IsNotExist(err) {
		log.Print(err)
	}
	*last = historyEntry{}
}

func (h *screenshotHistory) setLimit(n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n = clampInt(n, 0, 1000)
	if n == len(h.entries) {
		return
	}
	if n == 0 {
		h.clearLocked()
		h.entries = nil
		return
	}
	for h.count > n {
		h.evict()
	}
	entries := make([]historyEntry, n)
	for i := range h.count {
		entries[i] = *h.at(i)
	}
	h.entries, h.head = entries, 0
}

func (h *screenshotHistory) clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clearLocked()
}

func (h *screenshotHistory) clearLocked() {
	h.cleared = h.next
	clear(h.entries)
	h.head, h.count = 0, 0
	removeCacheDir(h.dir)
	h.dir = ""
}

func (h *screenshotHistory) snapshot() []historyEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	// Build native menu resources only on the main thread.
	shots := make([]historyEntry, h.count)
	for i := range shots {
		e := h.at(i)
		if e.icon == nil {
			e.icon, _ = mygo.NewMenuIcon(e.thumbPNG, false)
			e.thumbPNG = nil
		}
		shots[i] = *e
	}
	return shots
}

// Called off the UI thread after a successful output. Reuse full-size PNG
// bytes when available, even if the configured export is a different format.
func (a *app) record(e historyEntry, img *image.RGBA, data []byte) {
	if e.id == 0 {
		return
	}
	if err := a.history.add(e, img, data); err != nil {
		a.fail("无法缓存截图", err)
		return
	}
	a.onMain(a.rebuildTray)
}

func (a *app) rebuildTray() {
	if a.tray != nil {
		a.tray.SetMenu(a.trayMenu())
	}
}

func (a *app) historyMenu() *mygo.MenuItem {
	shots := a.history.snapshot()
	items := []*mygo.MenuItem{{Label: "点击复制 · ⌘ 贴图 · ⇧ 识别文字", Disabled: true}, mygo.Separator()}
	for _, e := range shots {
		items = append(items, &mygo.MenuItem{Label: fmt.Sprintf("截图 %d", e.id), Icon: e.icon,
			Subtitle: fmt.Sprintf("%d×%d · %s", e.width, e.height, e.createdAt.Format("15:04")),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				mods := currentModifiers()
				go a.recall(e, mods)
			}})
	}
	items = append(items, mygo.Separator(), &mygo.MenuItem{Label: "清空历史", Click: func(*mygo.MenuItem, *mygo.Window) {
		a.history.clear()
		a.rebuildTray()
	}})
	return &mygo.MenuItem{Label: "最近截图", Disabled: len(shots) == 0, Submenu: items}
}

func (a *app) recall(e historyEntry, mods ui.Modifiers) {
	data, err := os.ReadFile(e.path)
	if err != nil {
		a.fail("读取截图失败", err)
		return
	}
	if mods&(ui.Cmd|ui.Shift) == 0 {
		a.copyPNG(data)
		return
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		a.fail("读取截图失败", err)
		return
	}
	rgba, ok := img.(*image.RGBA)
	if !ok {
		rgba = image.NewRGBA(img.Bounds())
		draw.Draw(rgba, rgba.Rect, img, img.Bounds().Min, draw.Src)
	}
	mygo.RunOnMain(func() {
		if a.hud.closed {
			return
		}
		at := imagePlacement(rgba, e.scale)
		if mods&ui.Cmd != 0 {
			a.pins = append(a.pins, newPin(a, rgba, at))
		} else {
			a.startOCR(rgba, at, false)
		}
	})
}
