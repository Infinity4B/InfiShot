//go:build darwin

package main

import (
	"image"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/Infinity4B/infishot/internal/macos"
)

// ImageIO embeds the bitmap's sRGB profile. Return nil for the Go fallback
// if the frameworks or the destination are unavailable.
func nativeJPEG(img *image.RGBA, quality int) (out []byte) {
	if macos.Load() != nil {
		return nil
	}
	cg, err := macos.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
	if err != nil {
		return nil
	}
	io, err := macos.Dlopen("/System/Library/Frameworks/ImageIO.framework/ImageIO")
	if err != nil {
		return nil
	}
	srgb, err := purego.Dlsym(cg, "kCGColorSpaceSRGB")
	if err != nil {
		return nil
	}
	key, err := purego.Dlsym(io, "kCGImageDestinationLossyCompressionQuality")
	if err != nil {
		return nil
	}
	var space func(uintptr) uintptr
	var bitmap func(unsafe.Pointer, int, int, int, int, uintptr, uint32) uintptr
	var snapshot func(uintptr) uintptr
	var dest func(objc.ID, objc.ID, int, uintptr) uintptr
	var add func(uintptr, uintptr, objc.ID)
	var finish func(uintptr) bool
	var release func(uintptr)
	purego.RegisterLibFunc(&space, cg, "CGColorSpaceCreateWithName")
	purego.RegisterLibFunc(&bitmap, cg, "CGBitmapContextCreate")
	purego.RegisterLibFunc(&snapshot, cg, "CGBitmapContextCreateImage")
	purego.RegisterLibFunc(&dest, io, "CGImageDestinationCreateWithData")
	purego.RegisterLibFunc(&add, io, "CGImageDestinationAddImage")
	purego.RegisterLibFunc(&finish, io, "CGImageDestinationFinalize")
	purego.RegisterLibFunc(&release, purego.RTLD_DEFAULT, "CFRelease")
	macos.WithPool(func() {
		cs := space(**(**uintptr)(unsafe.Pointer(&srgb)))
		if cs == 0 {
			return
		}
		defer release(cs)
		var pin runtime.Pinner
		pin.Pin(&img.Pix[0])
		defer pin.Unpin()
		ctx := bitmap(unsafe.Pointer(&img.Pix[0]), img.Rect.Dx(), img.Rect.Dy(), 8, img.Stride, cs, 1) // premultiplied RGBA
		if ctx == 0 {
			return
		}
		defer release(ctx)
		frame := snapshot(ctx)
		if frame == 0 {
			return
		}
		defer release(frame)
		data := macos.Send(macos.Class("NSMutableData"), "data")
		dst := dest(data, macos.String("public.jpeg"), 1, 0)
		if dst == 0 {
			return
		}
		defer release(dst)
		q := macos.Send(macos.Class("NSNumber"), "numberWithDouble:", float64(quality)/100)
		opts := macos.Send(macos.Class("NSDictionary"), "dictionaryWithObject:forKey:", q, **(**objc.ID)(unsafe.Pointer(&key)))
		add(dst, frame, opts)
		if finish(dst) {
			n := objc.Send[int](data, macos.Sel("length"))
			p := objc.Send[*byte](data, macos.Sel("bytes"))
			out = append([]byte(nil), unsafe.Slice(p, n)...)
		}
	})
	return out
}
