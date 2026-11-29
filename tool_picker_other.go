//go:build !windows

package main

func pickExecutableNative(owner uintptr) string { return "" }
