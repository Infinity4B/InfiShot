//go:build !darwin

package main

import "github.com/egoist/mygo/ui"

func currentModifiers() ui.Modifiers { return 0 }
