package main

import (
	"fmt"
	"log"
	"sync"

	"github.com/Infinity4B/infishot/internal/macos"
	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type eventHotKeyID struct{ Signature, ID uint32 }

type carbonAPI struct {
	copyKeys   func(*objc.ID) int32
	target     func() uintptr
	register   func(uint32, uint32, eventHotKeyID, uintptr, uint32, *uintptr) int32
	unregister func(uintptr) int32
}

var carbon carbonAPI

var loadCarbon = sync.OnceValue(func() error {
	if err := macos.Load(); err != nil {
		return err
	}
	lib, err := macos.Dlopen("/System/Library/Frameworks/Carbon.framework/Carbon")
	if err != nil {
		return err
	}
	for name, fn := range map[string]any{
		"CopySymbolicHotKeys":       &carbon.copyKeys,
		"GetApplicationEventTarget": &carbon.target,
		"RegisterEventHotKey":       &carbon.register,
		"UnregisterEventHotKey":     &carbon.unregister,
	} {
		addr, err := purego.Dlsym(lib, name)
		if err != nil {
			return err
		}
		purego.RegisterFunc(fn, addr)
	}
	return nil
})

// A missing key code must not be read as zero (ANSI A).
func symbolicHotKey(get func(string) (int, bool)) (hotKey, bool) {
	enabled, _ := get("kHISymbolicHotKeyEnabled")
	code, hasCode := get("kHISymbolicHotKeyCode")
	mods, hasMods := get("kHISymbolicHotKeyModifiers")
	// Carbon includes the Fn bit on function and arrow keys. Compare only
	// the modifiers expressible in MyGo accelerators.
	key := hotKey{uint32(code), uint32(mods) & (cmdMask | shiftMask | altMask | ctrlMask)}
	return key, enabled == 1 && hasCode && hasMods && code >= 0
}

func systemHotKeys() map[hotKey]bool {
	if err := loadCarbon(); err != nil {
		log.Print(err)
		return nil
	}
	keys := map[hotKey]bool{}
	macos.WithPool(func() {
		var array objc.ID
		if st := carbon.copyKeys(&array); st != 0 || array == 0 {
			log.Printf("读取系统快捷键失败 (%d)", st)
			return
		}
		defer macos.Release(array)
		for i := 0; i < macos.Count(array); i++ {
			entry := macos.At(array, i)
			key, enabled := symbolicHotKey(func(name string) (int, bool) {
				n := macos.Get(entry, name)
				return int(macos.Float(n)), n != 0
			})
			if enabled {
				keys[key] = true
			}
		}
	})
	return keys
}

func probeExclusiveHotKey(key hotKey) error {
	if err := loadCarbon(); err != nil {
		return err
	}
	return carbon.probe(key)
}

func (api carbonAPI) probe(key hotKey) error {
	const exclusive = 1
	var ref uintptr
	st := api.register(key.code, key.mods, eventHotKeyID{0x49665368, 1}, api.target(), exclusive, &ref)
	switch st {
	case -9878:
		return errExclusive
	case 0:
		if st := api.unregister(ref); st != 0 {
			return fmt.Errorf("取消试注册失败 (%d)", st)
		}
		return nil
	default:
		return fmt.Errorf("试注册失败 (%d)", st)
	}
}
