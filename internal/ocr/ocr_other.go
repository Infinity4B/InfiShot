//go:build !darwin

package ocr

func recognizeDirect([]byte, []string) (Result, error) { return Result{}, ErrUnsupported }
