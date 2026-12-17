package main

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type fakeSaveHandle struct {
	opts       saveOptions
	done       func(path string, err error)
	focusCalls int
}

func (h *fakeSaveHandle) focus() { h.focusCalls++ }

type fakeSavePanel struct {
	handles []*fakeSaveHandle
	syncErr error
}

func (f *fakeSavePanel) show(opts saveOptions, done func(path string, err error)) saveHandle {
	if f.syncErr != nil {
		done("", f.syncErr)
		return nil
	}
	h := &fakeSaveHandle{opts: opts, done: done}
	f.handles = append(f.handles, h)
	return h
}

func TestEnsurePNGExt(t *testing.T) {
	cases := map[string]string{
		"":              "",
		"shot":          "shot.png",
		"shot.png":      "shot.png",
		"shot.PNG":      "shot.PNG",
		"/tmp/a.b/shot": "/tmp/a.b/shot.png",
		"/tmp/shot.jpg": "/tmp/shot.jpg.png",
	}
	for in, want := range cases {
		if got := ensurePNGExt(in); got != want {
			t.Errorf("ensurePNGExt(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSavePerImagePanels(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeSavePanel{}
	a := &app{
		cfg:       config{SaveDir: dir},
		savePanel: fake,
	}
	imgA := image.NewRGBA(image.Rect(0, 0, 2, 2))
	imgB := image.NewRGBA(image.Rect(0, 0, 3, 3))

	// First save opens a panel for imgA.
	a.saveOnMain(imgA)
	if !a.saveOpen() {
		t.Fatal("a.saveOpen() = false, want true while panel A is open")
	}
	if len(fake.handles) != 1 {
		t.Fatalf("show count = %d, want 1", len(fake.handles))
	}
	hA := fake.handles[0]
	if hA.opts.title != "保存截图" || hA.opts.dir != dir {
		t.Fatalf("opts = %+v, want title=保存截图 dir=%q", hA.opts, dir)
	}
	if !strings.HasPrefix(hA.opts.name, "InfiShot_") || !strings.HasSuffix(hA.opts.name, ".png") {
		t.Fatalf("opts.name = %q, want InfiShot_*.png", hA.opts.name)
	}

	// Repeating save for the same image focuses its panel instead of opening another.
	a.saveOnMain(imgA)
	if len(fake.handles) != 1 || hA.focusCalls != 1 {
		t.Fatalf("same image: shows=%d focusA=%d, want 1, 1", len(fake.handles), hA.focusCalls)
	}

	// Saving a different image while panel A is open opens a second panel.
	a.saveOnMain(imgB)
	if len(fake.handles) != 2 {
		t.Fatalf("different image: shows=%d, want 2", len(fake.handles))
	}
	hB := fake.handles[1]
	if hA.focusCalls != 1 || hB.focusCalls != 0 {
		t.Fatalf("focuses after B opens: A=%d B=%d, want 1, 0", hA.focusCalls, hB.focusCalls)
	}

	// Repeating save for imgB focuses panel B, not panel A.
	a.saveOnMain(imgB)
	if len(fake.handles) != 2 || hA.focusCalls != 1 || hB.focusCalls != 1 {
		t.Fatalf("repeat B: shows=%d focusA=%d focusB=%d, want 2, 1, 1", len(fake.handles), hA.focusCalls, hB.focusCalls)
	}

	// Closing panel A keeps saveOpen true (pins stay lowered) while panel B is open.
	hA.done("", nil)
	if !a.saveOpen() {
		t.Fatal("a.saveOpen() = false with panel B still open, want true")
	}

	// Closing panel B clears saveOpen (pins can be raised again).
	hB.done("", nil)
	if a.saveOpen() {
		t.Fatal("a.saveOpen() = true after all panels closed, want false")
	}

	// Once closed, imgA can open a fresh panel.
	a.saveOnMain(imgA)
	if len(fake.handles) != 3 || !a.saveOpen() {
		t.Fatalf("reopen A: shows=%d saveOpen=%v, want 3, true", len(fake.handles), a.saveOpen())
	}
	fake.handles[2].done("", nil)
	if a.saveOpen() {
		t.Fatal("a.saveOpen() = true after reopened panel closed")
	}
}

func TestSavePanelSyncErrorResetsState(t *testing.T) {
	fake := &fakeSavePanel{syncErr: errors.New("panel failed")}
	a := &app{
		cfg:       config{SaveDir: t.TempDir()},
		notifyFn:  func(string, string) {},
		savePanel: fake,
	}
	imgA := image.NewRGBA(image.Rect(0, 0, 1, 1))
	imgB := image.NewRGBA(image.Rect(0, 0, 1, 1))

	a.saveOnMain(imgA)
	if a.saveOpen() {
		t.Fatal("a.saveOpen() = true after synchronous error, want false")
	}

	// A sync error on a second image must not clear an already-open first panel.
	fake.syncErr = nil
	a.saveOnMain(imgA)
	if !a.saveOpen() {
		t.Fatal("a.saveOpen() = false after opening panel A")
	}
	fake.syncErr = errors.New("panel B failed")
	a.saveOnMain(imgB)
	if !a.saveOpen() {
		t.Fatal("a.saveOpen() = false while panel A is still open")
	}
	fake.handles[0].done("", nil)
	if a.saveOpen() {
		t.Fatal("a.saveOpen() = true after panel A closed")
	}
}

func TestWriteSavedPNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Pix[0], img.Pix[1], img.Pix[2], img.Pix[3] = 12, 34, 56, 255

	path := ensurePNGExt(filepath.Join(t.TempDir(), "capture"))
	if err := writeSavedPNG(path, img); err != nil {
		t.Fatalf("writeSavedPNG: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	if !bytes.Contains(data, []byte("sRGB")) {
		t.Fatal("saved PNG missing sRGB chunk")
	}
	back, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	r, g, b, _ := back.At(0, 0).RGBA()
	if r>>8 != 12 || g>>8 != 34 || b>>8 != 56 {
		t.Fatalf("decoded pixel = (%d,%d,%d), want (12,34,56)", r>>8, g>>8, b>>8)
	}
}

func TestEnsureExt(t *testing.T) {
	for _, tc := range [][3]string{{"shot", "jpg", "shot.jpg"}, {"shot.JPEG", "jpg", "shot.JPEG"}, {"shot.WEBP", ".webp", "shot.WEBP"}, {"a.png", "webp", "a.png.webp"}, {"", "jpg", ""}} {
		if got := ensureExt(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%q: %q", tc, got)
		}
	}
}

func TestOverlaySaveShortcuts(t *testing.T) {
	for _, ask := range []bool{false, true} {
		o, tt := testOverlay()
		fake := &fakeSavePanel{}
		dir := filepath.Join(t.TempDir(), "new")
		a := o.a
		a.cfg = defaultConfig()
		a.cfg.SaveDir = dir
		a.cfg.FilenameTemplate = "shot_{w}x{h}"
		a.cfg.Downsample1x = true
		a.cfg.ExportFormat = "jpg"
		a.savePanel = fake
		a.history.setLimit(2)
		defer a.history.clear()
		updates := make(chan func(), 2)
		a.dispatch = func(fn func()) { updates <- fn }
		done := make(chan string, 1)
		a.notifyFn = func(title, detail string) { done <- title + " " + detail }
		tt.ClickAt(100, 60)
		if _, ok := tt.Find("保存选项"); !ok {
			t.Fatal("missing save menu")
		}
		name := "shot_200x100.jpg"
		if ask {
			tt.Key(ui.Cmd|ui.Shift, ui.KeyS)
			if len(fake.handles) != 1 {
				t.Fatal("missing panel")
			}
			h := fake.handles[0]
			if h.opts.name != name || h.opts.ext != "jpg" || h.opts.format != "jpg" {
				t.Fatal(h.opts)
			}
			a.cfg.ExportFormat = "webp"
			h.done(filepath.Join(dir, "chosen"), nil)
			name = "chosen.jpg"
		} else {
			tt.Key(ui.Cmd, ui.KeyS)
			if len(fake.handles) != 0 {
				t.Fatal("unexpected panel")
			}
		}
		for range 2 {
			select {
			case fn := <-updates:
				fn()
			case <-time.After(5 * time.Second):
				t.Fatal("missing save or tray refresh")
			}
		}
		shots := a.history.snapshot()
		if len(shots) != 1 || shots[0].scale != 2 || shots[0].width != 400 || shots[0].height != 200 {
			t.Fatal("history must keep the Retina original")
		}
		original, err := os.ReadFile(shots[0].path)
		if err != nil {
			t.Fatal(err)
		}
		size, err := png.DecodeConfig(bytes.NewReader(original))
		if err != nil || size.Width != 400 || size.Height != 200 {
			t.Fatal(size, err)
		}
		select {
		case msg := <-done:
			if msg != "已保存截图 "+name {
				t.Fatal(msg)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("save timed out")
		}
		if len(a.recentDirs) != 1 || a.recentDirs[0] != dir {
			t.Fatal(a.recentDirs)
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || format != "jpeg" || cfg.Width != 200 || cfg.Height != 100 {
			t.Fatal(cfg, format, err)
		}
	}
}

func TestSaveMenuFormatAndRecentDirs(t *testing.T) {
	a := &app{cfg: defaultConfig(), cfgPath: filepath.Join(t.TempDir(), "config.json"), notifyFn: func(string, string) {}}
	o := &overlay{a: a}
	for _, d := range []string{"one", "two", "three", "four", "five", "six", "three"} {
		a.saved(filepath.Join(d, "shot.png"))
	}
	if got := strings.Join(a.recentDirs, ","); got != "three,six,five,four,two" {
		t.Fatal(got)
	}
	for _, item := range o.saveMenu().Items() {
		if item.Label == "WebP" {
			item.Click(item, nil)
		}
	}
	cfg, _, err := loadConfig(a.cfgPath)
	if err != nil || cfg.ExportFormat != "webp" || a.cfg.ExportFormat != cfg.ExportFormat {
		t.Fatal(cfg, err)
	}
}
