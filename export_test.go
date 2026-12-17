package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/webp"
)

func TestExportFormats(t *testing.T) {
	img := image.NewRGBA(image.Rect(4, 6, 84, 46))
	want := color.RGBA{12, 34, 56, 255}
	for y := 6; y < 46; y++ {
		for x := 44; x < 84; x++ {
			img.SetRGBA(x, y, want)
		}
	}
	encode := func(f string, q int, small bool) []byte {
		t.Helper()
		data, ext, err := encodeImage(img, exportOptions{Format: f, Quality: q, DisplayScale: 2, Downsample1x: small})
		if err != nil || ext != f {
			t.Fatalf("%s: %v / %s", f, err, ext)
		}
		return data
	}
	for _, small := range []bool{false, true} {
		data := encode("png", 0, small)
		back, err := png.Decode(bytes.NewReader(data))
		size := img.Rect.Size()
		if small {
			size = size.Div(2)
		}
		if err != nil || back.Bounds().Size() != size || !bytes.Contains(data, []byte("sRGB")) {
			t.Fatalf("PNG downsample=%v: %v", small, err)
		}
	}
	back, err := webp.Decode(bytes.NewReader(encode("webp", 0, false)))
	if err != nil {
		t.Fatal(err)
	}
	if back.Bounds().Size() != img.Rect.Size() || color.RGBAModel.Convert(back.At(60, 20)) != want {
		t.Fatalf("WebP %v %v", back.Bounds(), back.At(60, 20))
	}
	low, high := encode("jpg", 1, false), encode("jpg", 100, false)
	// ImageIO may signal standard sRGB with EXIF ColorSpace (0xa001,
	// SHORT, count 1, value 1) instead of embedding an ICC profile.
	if runtime.GOOS == "darwin" && !bytes.Contains(high, []byte("ICC_PROFILE")) &&
		!bytes.Contains(high, []byte{0xa0, 1, 0, 3, 0, 0, 0, 1, 0, 1, 0, 0}) &&
		!bytes.Contains(high, []byte{1, 0xa0, 3, 0, 1, 0, 0, 0, 1, 0, 0, 0}) {
		t.Fatal("missing ImageIO sRGB metadata")
	}
	if bytes.Equal(low, high) || !bytes.Equal(encode("jpg", 0, false), encode("jpg", 90, false)) {
		t.Fatal("JPEG quality or default")
	}
	back, err = jpeg.Decode(bytes.NewReader(high))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := back.At(10, 20).RGBA()
	if min(r, g, b) < 250*257 || back.Bounds().Size() != img.Rect.Size() {
		t.Fatalf("JPEG white matte: %v", back.At(10, 20))
	}
	if img.RGBAAt(14, 26).A != 0 {
		t.Fatal("modified source")
	}
}

func TestFilenameAndUniquePath(t *testing.T) {
	m := exportMeta{Time: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Width: 88, Height: 44, Seq: 7, Format: "jpg"}
	if got := renderFilename("{date}-{time}-{datetime}-{w}x{h}-{format}-{seq}", m); got != "20260102-030405-20260102_030405-88x44-jpg-7" {
		t.Fatal(got)
	}
	dir := t.TempDir()
	for _, bad := range []string{"../../tmp/a\\..:*?\"<>|\n\x00", ".", "..", "/tmp/foo", strings.Repeat("图", 200)} {
		stem := renderFilename(bad, m)
		if stem == "" || strings.Contains(stem, "..") || strings.ContainsAny(stem, "/\\:*?\"<>|\n\x00") || filepath.Dir(uniquePath(dir, bad, "../../foo")) != dir {
			t.Fatal(stem)
		}
	}
	for _, n := range []string{"shot.jpg", "shot_1.jpg", "shot_2.jpg"} {
		p, err := writeExport(dir, "shot", "jpg", "", []byte(n))
		if err != nil || p != filepath.Join(dir, n) {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "shot.jpg")); string(b) != "shot.jpg" {
		t.Fatal("overwrote first file")
	}
}
