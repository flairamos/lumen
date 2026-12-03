//go:build !windows

package app

import "errors"

func captureWindowPNG(path string) error {
	return errors.New("screenshots are only implemented on Windows")
}
