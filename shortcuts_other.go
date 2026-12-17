//go:build !darwin

package main

func systemHotKeys() map[hotKey]string  { return nil }
func probeExclusiveHotKey(hotKey) error { return nil }
