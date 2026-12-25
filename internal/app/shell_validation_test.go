package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNormalizeTerminalShell(t *testing.T) {
	for _, shell := range []string{"powershell.exe", "pwsh", "cmd.exe", "bash"} {
		if got := normalizeTerminalShell(shell); got != shell {
			t.Errorf("normalizeTerminalShell(%q) = %q", shell, got)
		}
	}
	// An absolute path is accepted when it points at an existing executable.
	// Build the fixture in TempDir so the test does not depend on the host's
	// Windows installation path.
	existing := filepath.Join(t.TempDir(), "powershell.exe")
	if err := os.WriteFile(existing, []byte("test"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := normalizeTerminalShell(existing); got != existing {
		t.Errorf("normalizeTerminalShell(%q) = %q", existing, got)
	}
	if runtime.GOOS == "windows" {
		real := `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
		if got := normalizeTerminalShell(real); got != real {
			t.Errorf("normalizeTerminalShell(%q) = %q", real, got)
		}
	}
	for _, shell := range []string{"evil.exe", "C:\\does\\not\\exist.exe", "/tmp/evil", filepath.Join(t.TempDir(), "missing.exe")} {
		if got := normalizeTerminalShell(shell); got != "" {
			t.Errorf("normalizeTerminalShell(%q) = %q, want empty", shell, got)
		}
	}
}

// TestDetectAvailableShells verifies the machine scan offers at least the
// always-present cmd.exe and never invents a shell that is not installed.
func TestDetectAvailableShells(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("detectAvailableShells only scans Windows shell locations")
	}
	shells := detectAvailableShells()
	if len(shells) == 0 {
		t.Fatal("detectAvailableShells found no shells")
	}
	foundCmd := false
	for _, sh := range shells {
		if sh.label == "cmd.exe" {
			foundCmd = true
		}
		if sh.path == "" {
			t.Errorf("shell %q has an empty path", sh.label)
		}
	}
	if !foundCmd {
		t.Errorf("detectAvailableShells = %v, want it to include cmd.exe", shells)
	}
}
