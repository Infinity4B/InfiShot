package main

import (
	"image"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Each process owns only its private child, even when multiple instances run.
func cacheDir(name string) (string, error) {
	root := filepath.Join(os.TempDir(), name)
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, "session-")
}

func removeCacheDir(dir string) {
	if dir == "" {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Print(err)
	}
	_ = os.Remove(filepath.Dir(dir)) // only if no other sessions remain
}

var dragFiles = dragCache{limit: 16, ttl: 10 * time.Minute}

type dragCache struct {
	mu     sync.Mutex
	dir    string
	limit  int
	ttl    time.Duration
	files  []dragFile
	closed bool
}
type dragFile struct {
	path  string
	timer *time.Timer
}

func prepareDragPNG(img *image.RGBA, nameHint string) (string, error) {
	return dragFiles.prepare(img, nameHint)
}

func (c *dragCache) prepare(img *image.RGBA, hint string) (string, error) {
	data, err := encodePNG(img, png.BestSpeed)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return "", os.ErrClosed
	}
	if c.dir == "" {
		c.dir, err = cacheDir("infishot-drag")
		if err != nil {
			return "", err
		}
	}
	if ext := filepath.Ext(hint); strings.EqualFold(ext, ".png") {
		hint = strings.TrimSuffix(hint, ext)
	}
	path, err := writeExport(c.dir, hint, "png", "", data)
	if err != nil {
		return "", err
	}
	f := dragFile{path: path}
	f.timer = time.AfterFunc(c.ttl, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i, file := range c.files {
			if file.timer == f.timer {
				c.remove(i)
				break
			}
		}
	})
	c.files = append(c.files, f)
	if len(c.files) > c.limit {
		c.remove(0)
	}
	return path, nil
}

func (c *dragCache) remove(i int) {
	c.files[i].timer.Stop()
	if err := os.Remove(c.files[i].path); err != nil && !os.IsNotExist(err) {
		log.Print(err)
	}
	c.files = slices.Delete(c.files, i, i+1)
}

func (c *dragCache) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for _, f := range c.files {
		f.timer.Stop()
	}
	c.files = nil
	removeCacheDir(c.dir)
	c.dir = ""
}
