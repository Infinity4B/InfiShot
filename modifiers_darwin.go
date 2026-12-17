//go:build darwin

package main

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo/ui"

	"github.com/Infinity4B/infishot/internal/macos"
)

func currentModifiers() ui.Modifiers {
	flags := objc.Send[uint](macos.Class("NSEvent"), macos.Sel("modifierFlags"))
	var m ui.Modifiers
	if flags&(1<<20) != 0 {
		m |= ui.Cmd
	}
	if flags&(1<<17) != 0 {
		m |= ui.Shift
	}
	return m
}
