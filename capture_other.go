//go:build !windows

package main

import "errors"

func captureWindowPNG(path string) error {
	return errors.New("screenshots are only implemented on Windows")
}
