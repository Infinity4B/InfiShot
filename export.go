package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/HugoSmits86/nativewebp"
	"golang.org/x/image/draw"
)

type exportOptions struct {
	Format       string
	Quality      int
	Downsample1x bool
	DisplayScale float64
}

func (o exportOptions) size(s image.Point) image.Point {
	if o.Downsample1x && o.DisplayScale > 1 {
		reduce := func(n int) int { return max(1, int(math.Round(float64(n)/o.DisplayScale))) }
		return image.Pt(reduce(s.X), reduce(s.Y))
	}
	return s
}

func encodeImage(img *image.RGBA, opts exportOptions) ([]byte, string, error) {
	if img == nil || img.Rect.Empty() {
		return nil, "", errors.New("图片为空")
	}
	if size := opts.size(img.Rect.Size()); size != img.Rect.Size() {
		small := image.NewRGBA(image.Rectangle{Max: size})
		draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = small
	}
	var buf bytes.Buffer
	switch strings.ToLower(opts.Format) {
	case "", "png":
		data, err := encodePNG(img, png.DefaultCompression)
		return data, "png", err
	case "jpg", "jpeg":
		q := opts.Quality
		if q == 0 {
			q = 90
		}
		q = clampInt(q, 1, 100)
		if !img.Opaque() {
			flat := image.NewRGBA(img.Bounds())
			draw.Draw(flat, flat.Rect, image.White, image.Point{}, draw.Src)
			draw.Draw(flat, flat.Rect, img, img.Rect.Min, draw.Over)
			img = flat
		}
		if data := nativeJPEG(img, q); len(data) > 0 {
			return data, "jpg", nil
		}
		err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q})
		return buf.Bytes(), "jpg", err
	case "webp":
		if max(img.Rect.Dx(), img.Rect.Dy()) > 16384 {
			return nil, "", errors.New("WebP 最长边不能超过 16384 像素")
		}
		err := nativewebp.Encode(&buf, img, nil)
		return buf.Bytes(), "webp", err
	default:
		return nil, "", fmt.Errorf("不支持的导出格式 %q", opts.Format)
	}
}

type exportMeta struct {
	Time               time.Time
	Width, Height, Seq int
	Format             string
}

func renderFilename(tmpl string, m exportMeta) string {
	if tmpl == "" {
		tmpl = defaultTemplate
	}
	return safeStem(strings.NewReplacer(
		"{date}", m.Time.Format("20060102"), "{time}", m.Time.Format("150405"),
		"{datetime}", m.Time.Format("20060102_150405"),
		"{w}", strconv.Itoa(m.Width), "{h}", strconv.Itoa(m.Height),
		"{format}", m.Format, "{seq}", strconv.Itoa(m.Seq),
	).Replace(tmpl))
}

func safeStem(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune("/\\:*?\"<>|", r) {
			return '_'
		}
		return r
	}, name)
	name = strings.ReplaceAll(name, "..", "_")
	if len(name) > 200 {
		name = name[:200]
		for !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
	}
	name = strings.Trim(name, " .")
	if name == "" {
		return "InfiShot"
	}
	return name
}

func ensureExt(path, ext string) string {
	ext = strings.TrimPrefix(ext, ".")
	got := strings.TrimPrefix(filepath.Ext(path), ".")
	if path == "" || strings.EqualFold(got, ext) || (strings.EqualFold(ext, "jpg") && strings.EqualFold(got, "jpeg")) {
		return path
	}
	return path + "." + ext
}

func uniquePath(dir, name, ext string) string {
	name, ext = safeStem(name), safeStem(ext)
	for i := 0; ; i++ {
		stem := name
		if i > 0 {
			stem += "_" + strconv.Itoa(i)
		}
		path := filepath.Join(dir, stem+"."+ext)
		if _, err := os.Lstat(path); err != nil {
			return path
		}
	}
}

// Publish a complete file. Only a save panel can authorize replacement.
// A hard link claims the quick-save name atomically even across processes.
func writeExport(dir, name, ext, chosen string, data []byte) (string, error) {
	if chosen != "" {
		dir = filepath.Dir(chosen)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".infishot-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if chosen != "" {
		return chosen, os.Rename(f.Name(), chosen)
	}
	for {
		path := uniquePath(dir, name, ext)
		err = os.Link(f.Name(), path)
		if !errors.Is(err, os.ErrExist) {
			return path, err
		}
	}
}
