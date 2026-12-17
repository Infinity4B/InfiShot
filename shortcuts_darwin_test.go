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
	entry := map[string]int{"kHISymbolicHotKeyEnabled": 1, "kHISymbolicHotKeyCode": 0, "kHISymbolicHotKeyModifiers": 0x1100}
	read := func(k string) (int, bool) { v, ok := entry[k]; return v, ok }
	want, _ := parseHotKey("Ctrl+Cmd+A")
	if got, ok := symbolicHotKey(read); !ok || got != want {
		t.Fatal(got)
	}
	entry["kHISymbolicHotKeyEnabled"] = 0
	if _, ok := symbolicHotKey(read); ok {
		t.Fatal("disabled")
	}
	entry["kHISymbolicHotKeyEnabled"] = 1
	delete(entry, "kHISymbolicHotKeyCode")
	if _, ok := symbolicHotKey(read); ok {
		t.Fatal("missing code treated as A")
	}
}

func TestSymbolicHotKeyFnMask(t *testing.T) {
	for _, tc := range []struct {
		acc        string
		code, mods int
	}{
		{"F11", 103, 131072},
		{"Ctrl+F2", 120, 135168},
		{"Ctrl+Shift+Up", 126, 135680},
	} {
		t.Run(tc.acc, func(t *testing.T) {
			entry := map[string]int{
				"kHISymbolicHotKeyEnabled":   1,
				"kHISymbolicHotKeyCode":      tc.code,
				"kHISymbolicHotKeyModifiers": tc.mods,
			}
			key, enabled := symbolicHotKey(func(k string) (int, bool) { v, ok := entry[k]; return v, ok })
			m := testShortcuts(&testRegistrar{})
			m.system = func() map[hotKey]bool { return map[hotKey]bool{key: enabled} }
			if st := m.CheckAccelerator("captureShortcut", tc.acc); st.state != conflictSystem {
				t.Fatalf("key %+v: %+v", key, st)
			}
			if st := m.CheckAccelerator("captureShortcut", "Alt+"+tc.acc); st.state != shortcutOK {
				t.Fatalf("distinct modifiers should not conflict: %+v", st)
			}
		})
	}
}
