package main

import (
	"fmt"
	"log"
	"strconv"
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
func symbolicHotKey(get func(string) (int, bool)) (hotKey, int, bool, bool) {
	enabled, _ := get("kHISymbolicHotKeyEnabled")
	code, hasCode := get("kHISymbolicHotKeyCode")
	mods, hasMods := get("kHISymbolicHotKeyModifiers")
	id, hasID := get("kHISymbolicHotKeyID")
	// Carbon includes the Fn bit (0x20000) on function and arrow keys. Compare
	// only the modifiers expressible in MyGo accelerators.
	key := hotKey{uint32(code), uint32(mods) & (cmdMask | shiftMask | altMask | ctrlMask)}
	return key, id, hasID, enabled == 1 && hasCode && hasMods && code >= 0
}

// cocoaToCarbonMods converts Cocoa NSEventModifierFlags (used in
// com.apple.symbolichotkeys) to Carbon modifier bits.
func cocoaToCarbonMods(cocoa uint32) uint32 {
	var out uint32
	if cocoa&(1<<20) != 0 {
		out |= cmdMask
	}
	if cocoa&(1<<17) != 0 {
		out |= shiftMask
	}
	if cocoa&(1<<19) != 0 {
		out |= altMask
	}
	if cocoa&(1<<18) != 0 {
		out |= ctrlMask
	}
	return out
}

// userDefaultsSymbolicHotKeyNames reads user-customized macOS symbolic hotkey
// IDs from com.apple.symbolichotkeys (best-effort; returns nil on failure).
func userDefaultsSymbolicHotKeyNames() map[hotKey]string {
	ud := macos.Send(macos.Send(macos.Class("NSUserDefaults"), "alloc"), "initWithSuiteName:", macos.String("com.apple.symbolichotkeys"))
	if ud == 0 {
		return nil
	}
	defer macos.Release(ud)
	dict := macos.Send(ud, "dictionaryForKey:", macos.String("AppleSymbolicHotKeys"))
	if dict == 0 {
		return nil
	}
	allKeys := macos.Send(dict, "allKeys")
	if allKeys == 0 {
		return nil
	}
	names := map[hotKey]string{}
	for i := 0; i < macos.Count(allKeys); i++ {
		keyObj := macos.At(allKeys, i)
		idStr := macos.GoString(keyObj)
		id, err := strconv.Atoi(idStr)
		if err != nil {
			continue
		}
		name := symbolicHotKeyName(id)
		if name == "" {
			continue
		}
		entry := macos.Send(dict, "objectForKey:", keyObj)
		if entry == 0 || int(macos.Float(macos.Get(entry, "enabled"))) != 1 {
			continue
		}
		val := macos.Get(entry, "value")
		if val == 0 {
			continue
		}
		params := macos.Get(val, "parameters")
		if macos.Count(params) < 3 {
			continue
		}
		code := int(macos.Float(macos.At(params, 1)))
		cocoaMods := uint32(macos.Float(macos.At(params, 2)))
		if code < 0 || code >= 0xffff {
			continue
		}
		k := hotKey{code: uint32(code), mods: cocoaToCarbonMods(cocoaMods)}
		if names[k] == "" {
			names[k] = name
		}
	}
	return names
}

func systemHotKeys() map[hotKey]string {
	if err := loadCarbon(); err != nil {
		log.Print(err)
		return nil
	}
	keys := map[hotKey]string{}
	macos.WithPool(func() {
		var array objc.ID
		if st := carbon.copyKeys(&array); st != 0 || array == 0 {
			log.Printf("读取系统快捷键失败 (%d)", st)
			return
		}
		defer macos.Release(array)
		udNames := userDefaultsSymbolicHotKeyNames()
		for i := 0; i < macos.Count(array); i++ {
			entry := macos.At(array, i)
			key, id, hasID, enabled := symbolicHotKey(func(name string) (int, bool) {
				n := macos.Get(entry, name)
				return int(macos.Float(n)), n != 0
			})
			if !enabled {
				continue
			}
			var label string
			if hasID {
				label = symbolicHotKeyName(id)
			}
			if label == "" {
				label = udNames[key]
			}
			if label == "" {
				label = defaultSystemHotKeyName(key)
			}
			if prev, exists := keys[key]; !exists || (prev == "" && label != "") {
				keys[key] = label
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
