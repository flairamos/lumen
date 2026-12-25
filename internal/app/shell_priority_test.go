package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --- B2: the shell priority never lets an unvalidated executable through ----

// TestResolveTerminalShellPriority checks the order LUMEN_SHELL > setting >
// detection, and that a value the validation refuses is dropped from both
// explicit sources instead of coming back through the fallback.
func TestResolveTerminalShellPriority(t *testing.T) {
	t.Setenv("LUMEN_SHELL", "")
	detectedShell, detectedLabel := detectDefaultShell()
	if shell, label := resolveTerminalShell(""); shell != detectedShell || label != detectedLabel {
		t.Fatalf("nothing configured: resolve = %q/%q, want detection %q/%q",
			shell, label, detectedShell, detectedLabel)
	}
	if shell, label := resolveTerminalShell("cmd.exe"); shell != "cmd.exe" || label == "" {
		t.Fatalf("setting: resolve = %q/%q, want cmd.exe and a label", shell, label)
	}
	t.Setenv("LUMEN_SHELL", "powershell.exe")
	if shell, label := resolveTerminalShell("cmd.exe"); shell != "powershell.exe" || label == "" {
		t.Fatalf("LUMEN_SHELL must win over the setting: %q/%q", shell, label)
	}

	// A bare unknown name is refused from both sources; detection is used.
	for _, tc := range []struct{ env, setting string }{
		{"evil.exe", ""},
		{"", "evil.exe"},
		{"evil.exe", "evil.exe"},
	} {
		t.Setenv("LUMEN_SHELL", tc.env)
		shell, _ := resolveTerminalShell(tc.setting)
		if shell != detectedShell {
			t.Fatalf("resolve(setting %q, env %q) = %q, want the detected %q",
				tc.setting, tc.env, shell, detectedShell)
		}
	}
}

// TestDetectDefaultShellIgnoresEnvironment pins the fix for the hole that let
// a refused LUMEN_SHELL return through the detection fallback: detection used
// to read the variable itself and hand the raw value to the resolver.
func TestDetectDefaultShellIgnoresEnvironment(t *testing.T) {
	t.Setenv("LUMEN_SHELL", "evil.exe")
	shell, _ := detectDefaultShell()
	if strings.EqualFold(filepath.Base(shell), "evil.exe") {
		t.Fatalf("detectDefaultShell returned the raw LUMEN_SHELL value %q", shell)
	}
}

// TestNormalizeTerminalShellRefusesRelativePaths checks that an executable
// which really exists is still refused through a relative path (it would
// resolve against whatever directory Lumen was started from), and through a
// well-known name that is not installed at the given location. The absolute
// path to the existing file is accepted.
func TestNormalizeTerminalShellRefusesRelativePaths(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "shells", "wrapper.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	relative := []string{
		"wrapper.exe",
		`.\shells\wrapper.exe`,
		`shells\wrapper.exe`,
		"shells/wrapper.exe",
		filepath.Join("shells", "..", "shells", "wrapper.exe"),
	}
	for _, shell := range relative {
		if got := normalizeTerminalShell(shell); got != "" {
			t.Errorf("normalizeTerminalShell(%q) = %q, want empty", shell, got)
		}
	}
	if got := normalizeTerminalShell(`C:\does\not\exist\cmd.exe`); got != "" {
		t.Errorf("normalizeTerminalShell(known name at a missing path) = %q, want empty", got)
	}
	if got := normalizeTerminalShell(exe); got != exe {
		t.Errorf("normalizeTerminalShell(absolute existing path) = %q, want %q", got, exe)
	}
}

// TestLoadSettingsDropsUnknownShell covers the settings-file source: a trusted
// file keeps a known shell and loses an unknown executable.
func TestLoadSettingsDropsUnknownShell(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{`{"terminalShell":"powershell.exe"}`, "powershell.exe"},
		{`{"terminalShell":"evil.exe"}`, ""},
	} {
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(path, []byte(tc.raw), 0o644); err != nil {
			t.Fatal(err)
		}
		s, err := loadSettings(path, true)
		if err != nil {
			t.Fatalf("loadSettings(%s): %v", tc.raw, err)
		}
		if s.TerminalShell != tc.want {
			t.Errorf("loadSettings(%s).TerminalShell = %q, want %q", tc.raw, s.TerminalShell, tc.want)
		}
	}
}

// TestTerminalShellRefusalsEverywhere checks the three remaining ways a shell
// reaches a process: the per-terminal pin, the pane reload and the one-click
// settings action. None of them may carry an unknown executable through.
func TestTerminalShellRefusalsEverywhere(t *testing.T) {
	t.Setenv("LUMEN_SHELL", "")
	a := &App{settings: Settings{TerminalShell: "cmd.exe"}}
	p := newTerminalPane(a)
	defer p.Close()
	p.SetShell("evil.exe")
	if got := p.Shell(); got != "cmd.exe" {
		t.Fatalf("SetShell(evil.exe) left the pane on %q", got)
	}
	p.Reload("evil.exe")
	if got := p.Shell(); strings.EqualFold(filepath.Base(got), "evil.exe") {
		t.Fatalf("Reload(evil.exe) left the pane on %q", got)
	}

	// The settings action reports the refusal and returns before it persists
	// anything, so the stored setting is left as it was.
	a.settings.TerminalShell = "powershell.exe"
	a.status = ""
	a.setTerminalShell("evil.exe")
	if a.settings.TerminalShell != "powershell.exe" {
		t.Fatalf("setTerminalShell stored %q", a.settings.TerminalShell)
	}
	if !strings.Contains(a.status, "evil.exe") {
		t.Fatalf("setTerminalShell did not explain the refusal: %q", a.status)
	}
}

// TestInvalidShellSettingMessage checks the status-bar hint that explains a
// fallback: a valid LUMEN_SHELL or setting stays silent, a refused one names
// the offending value, and a new pane surfaces it.
func TestInvalidShellSettingMessage(t *testing.T) {
	t.Setenv("LUMEN_SHELL", "")
	if got := invalidShellSetting(""); got != "" {
		t.Fatalf("nothing configured: %q", got)
	}
	if got := invalidShellSetting("cmd.exe"); got != "" {
		t.Fatalf("valid setting: %q", got)
	}
	if got := invalidShellSetting("evil.exe"); !strings.Contains(got, "evil.exe") {
		t.Fatalf("refused setting: %q", got)
	}
	t.Setenv("LUMEN_SHELL", "pwsh.exe")
	if got := invalidShellSetting(""); got != "" {
		t.Fatalf("valid LUMEN_SHELL: %q", got)
	}
	t.Setenv("LUMEN_SHELL", "evil.exe")
	got := invalidShellSetting("cmd.exe")
	if !strings.Contains(got, "LUMEN_SHELL") || !strings.Contains(got, "evil.exe") {
		t.Fatalf("refused LUMEN_SHELL: %q", got)
	}

	owner := &App{}
	p := newTerminalPane(owner)
	p.Close()
	if !strings.Contains(owner.status, "evil.exe") {
		t.Fatalf("a new pane did not surface the refused LUMEN_SHELL: %q", owner.status)
	}
}
