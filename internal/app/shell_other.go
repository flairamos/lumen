//go:build !windows

package app

// shellOpen is a no-op outside Windows; Lumen's window integration is
// Windows-only, but the package must still compile for tests on other systems.
func shellOpen(target string) { _ = target }

func detectDefaultShell() (shell, label string) { return "cmd.exe", "cmd.exe" }

func detectAvailableShells() []availableShell { return nil }

func shellDisplayName(path string) string { return path }
