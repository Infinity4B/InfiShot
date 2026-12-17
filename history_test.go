package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestHistoryOrderAndCleanup(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	a := &app{}
	h := &a.history
	if defaultConfig().HistoryLimit != 10 {
		t.Fatal("default limit")
	}
	h.setLimit(2)
	defer h.clear()
	img := image.NewRGBA(image.Rect(0, 0, 120, 60))
	one, two, three := h.reserve(img, 2), h.reserve(img, 2), h.reserve(img, 2)
	add := func(e historyEntry) {
		t.Helper()
		if err := h.add(e, img, nil); err != nil {
			t.Fatal(err)
		}
	}
	add(one)
	first := h.snapshot()[0]
	add(three)
	add(two)
	shots := h.snapshot()
	if len(shots) != 2 || shots[0].id != three.id || shots[1].id != two.id || shots[0].scale != 2 {
		t.Fatal("wrong order")
	}
	missing := func(p string) {
		t.Helper()
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal(p, err)
		}
	}
	missing(first.path)
	item := a.historyMenu().Submenu[2]
	if item.Icon == nil || item.Subtitle != "120×60 · "+three.createdAt.Format("15:04") {
		t.Fatal(item)
	}
	data, err := os.ReadFile(shots[0].path)
	if err != nil {
		t.Fatal(err)
	}
	full, err := png.Decode(bytes.NewReader(data))
	if err != nil || full.Bounds() != img.Bounds() {
		t.Fatal("bad cache", err)
	}
	pending := h.reserve(img, 2)
	h.setLimit(1)
	missing(shots[1].path)
	h.clear()
	add(pending)
	missing(filepath.Dir(shots[0].path))
	if len(h.snapshot()) != 0 {
		t.Fatal("late encode restored history")
	}
	h.setLimit(0)
	if h.reserve(img, 2).id != 0 {
		t.Fatal("history still enabled")
	}
}

func TestThumbnailAspect(t *testing.T) {
	for size, want := range map[image.Point]image.Point{{120, 60}: {32, 16}, {30, 60}: {16, 32}, {1, 4096}: {1, 32}, {4, 4}: {32, 32}} {
		data, err := thumbnail(image.NewRGBA(image.Rectangle{Max: size}))
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil || img.Bounds().Size() != want {
			t.Fatalf("%v: %v", size, err)
		}
	}
}

func TestDragCache(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		c := dragCache{limit: 1, ttl: time.Minute}
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		put := func() string {
			p, err := c.prepare(img, "../shot.png")
			if err != nil || filepath.Dir(p) != c.dir {
				t.Fatal(p, err)
			}
			if _, err := os.Stat(p); err != nil {
				t.Fatal(err)
			}
			return p
		}
		first, second := put(), put()
		if _, err := os.Stat(first); !os.IsNotExist(err) {
			t.Fatal("capacity")
		}
		time.Sleep(time.Minute + time.Second)
		synctest.Wait()
		if _, err := os.Stat(second); !os.IsNotExist(err) {
			t.Fatal("expiry")
		}
		last := put()
		c.close()
		if _, err := os.Stat(filepath.Dir(last)); !os.IsNotExist(err) {
			t.Fatal("quit")
		}
	})
}
