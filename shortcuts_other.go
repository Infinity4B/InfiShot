//go:build !darwin

package main

func systemHotKeys() map[hotKey]bool    { return nil }
func probeExclusiveHotKey(hotKey) error { return nil }
