package main

import "testing"

func TestExclusiveProbe(t *testing.T) {
	var status int32
	var releases int
	api := carbonAPI{
		target: func() uintptr { return 23 },
		register: func(code, mods uint32, _ eventHotKeyID, target uintptr, options uint32, ref *uintptr) int32 {
			if code != 20 || mods != 0x300 || target != 23 || options != 1 {
				t.Fatal(code, mods, target, options)
			}
			*ref = 42
			return status
		},
		unregister: func(ref uintptr) int32 {
			if ref != 42 {
				t.Fatal(ref)
			}
			releases++
			return 0
		},
	}
	key, _ := parseHotKey("Cmd+Shift+3")
	if err := api.probe(key); err != nil || releases != 1 {
		t.Fatal(err, releases)
	}
	status = -9878
	if err := api.probe(key); err != errExclusive || releases != 1 {
		t.Fatal(err, releases)
	}
	status = -50
	if err := api.probe(key); err == nil || err == errExclusive || releases != 1 {
		t.Fatal(err, releases)
	}
}

func TestSymbolicHotKey(t *testing.T) {
	entry := map[string]int{
		"kHISymbolicHotKeyEnabled":   1,
		"kHISymbolicHotKeyCode":      0,
		"kHISymbolicHotKeyModifiers": 0x1100,
		"kHISymbolicHotKeyID":        64,
	}
	read := func(k string) (int, bool) { v, ok := entry[k]; return v, ok }
	want, _ := parseHotKey("Ctrl+Cmd+A")
	if got, id, hasID, ok := symbolicHotKey(read); !ok || got != want || !hasID || id != 64 {
		t.Fatalf("got=%+v id=%d hasID=%v ok=%v", got, id, hasID, ok)
	}
	delete(entry, "kHISymbolicHotKeyID")
	if got, _, hasID, ok := symbolicHotKey(read); !ok || got != want || hasID {
		t.Fatalf("without ID: got=%+v hasID=%v ok=%v", got, hasID, ok)
	}
	entry["kHISymbolicHotKeyEnabled"] = 0
	if _, _, _, ok := symbolicHotKey(read); ok {
		t.Fatal("disabled")
	}
	entry["kHISymbolicHotKeyEnabled"] = 1
	delete(entry, "kHISymbolicHotKeyCode")
	if _, _, _, ok := symbolicHotKey(read); ok {
		t.Fatal("missing code treated as A")
	}
}

func TestSymbolicHotKeyFnMask(t *testing.T) {
	for _, tc := range []struct {
		acc        string
		code, mods int
		id         int
		wantName   string
	}{
		{"F11", 103, 131072, 36, "显示桌面"},
		{"Ctrl+F2", 120, 135168, 0, ""},
		{"Ctrl+Shift+Up", 126, 135680, 32, "调度中心"},
	} {
		t.Run(tc.acc, func(t *testing.T) {
			entry := map[string]int{
				"kHISymbolicHotKeyEnabled":   1,
				"kHISymbolicHotKeyCode":      tc.code,
				"kHISymbolicHotKeyModifiers": tc.mods,
			}
			if tc.id != 0 {
				entry["kHISymbolicHotKeyID"] = tc.id
			}
			key, id, hasID, enabled := symbolicHotKey(func(k string) (int, bool) { v, ok := entry[k]; return v, ok })
			if !enabled {
				t.Fatalf("expected enabled hotkey for %s", tc.acc)
			}
			var label string
			if hasID {
				label = symbolicHotKeyName(id)
			}
			if label != tc.wantName {
				t.Fatalf("label = %q, want %q", label, tc.wantName)
			}
			m := testShortcuts(&testRegistrar{})
			m.system = func() map[hotKey]string { return map[hotKey]string{key: label} }
			if st := m.CheckAccelerator("captureShortcut", tc.acc); st.state != conflictSystem {
				t.Fatalf("key %+v: %+v", key, st)
			}
			if st := m.CheckAccelerator("captureShortcut", "Alt+"+tc.acc); st.state != shortcutOK {
				t.Fatalf("distinct modifiers should not conflict: %+v", st)
			}
		})
	}
}

func TestCocoaToCarbonMods(t *testing.T) {
	cases := []struct {
		cocoa uint32
		want  uint32
	}{
		{1 << 20, cmdMask},
		{1 << 17, shiftMask},
		{1 << 19, altMask},
		{1 << 18, ctrlMask},
		{(1 << 20) | (1 << 17) | (1 << 23), cmdMask | shiftMask}, // extra Fn/unknown bit ignored
	}
	for _, tc := range cases {
		if got := cocoaToCarbonMods(tc.cocoa); got != tc.want {
			t.Errorf("cocoaToCarbonMods(0x%x) = 0x%x, want 0x%x", tc.cocoa, got, tc.want)
		}
	}
}

func TestSystemHotKeysSmoke(t *testing.T) {
	keys := systemHotKeys()
	if keys == nil {
		t.Fatal("systemHotKeys returned nil on darwin")
	}
	t.Logf("detected %d active macOS symbolic hotkeys", len(keys))
}
