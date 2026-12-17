//go:build !darwin

package main

import "image"

func nativeJPEG(*image.RGBA, int) []byte { return nil }
