//go:build !windows

package main

// shellOpen is a no-op outside Windows; Lumen's window integration is
// Windows-only, but the package must still compile for tests on other systems.
func shellOpen(target string) { _ = target }
