//go:build !windows

package main

// pickFolderNative is unavailable outside Windows; the workspace overlay still
// accepts a typed path.
func pickFolderNative(owner uintptr) string { return "" }
