package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSettingsNormalizesValues(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	raw := `{
		"theme": "sepia",
		"language": "fr",
		"accent": "nope",
		"fontSize": 2,
		"tabSize": 99,
		"terminalShell": "   ",
		"recentFiles": ["C:\\a\\x.go", "c:\\A\\X.go", "", "C:\\b\\y.go"]
	}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := loadSettings(path, true)
	if err != nil {
		t.Fatalf("loadSettings: %v", err)
	}
	if s.Theme != "dark" || s.Language != "zh" {
		t.Errorf("theme/language = %q/%q, want dark/zh", s.Theme, s.Language)
	}
	if s.SidebarWidth != 260 || s.PanelHeight != 280 {
		t.Errorf("sidebar/panel = %d/%d, want 260/280", s.SidebarWidth, s.PanelHeight)
	}
	if s.Accent != defaultAccent {
		t.Errorf("accent = %q, want the default %q", s.Accent, defaultAccent)
	}
	if s.FontSize != 13 || s.TabSize != 4 {
		t.Errorf("font/tab = %d/%d, want 13/4", s.FontSize, s.TabSize)
	}
	if s.TerminalShell != "" {
		t.Errorf("terminalShell = %q, want empty (automatic detection)", s.TerminalShell)
	}
	if len(s.RecentFiles) != 2 {
		t.Errorf("recentFiles = %v, want two de-duplicated entries", s.RecentFiles)
	}
}

func TestSaveSettingsRoundTripIsAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	s := defaultSettings()
	s.Theme = "light"
	s.FontSize = 15
	s.Keybindings = map[string]string{"file.save": "Ctrl+Shift+S", "file.saveAll": ""}
	s.RecentFiles = []string{`C:\a\x.go`}
	if err := saveSettings(path, s); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("temporary file left behind: %v", err)
	}
	got, err := loadSettings(path, true)
	if err != nil {
		t.Fatalf("loadSettings: %v", err)
	}
	if got.Theme != "light" || got.FontSize != 15 || len(got.RecentFiles) != 1 {
		t.Errorf("round trip lost data: %+v", got)
	}
	if got.Keybindings["file.save"] != "Ctrl+Shift+S" || got.Keybindings["file.saveAll"] != "" {
		t.Errorf("keybindings round trip = %v", got.Keybindings)
	}
}

func TestLoadSettingsBrokenFileReportsError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSettings(path, true); err == nil {
		t.Fatal("loadSettings should report a parse error")
	}
}

func TestWorkspaceSettingsCannotSetToolPaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	raw := `{
		"goplsPath": "C:\\evil\\gopls.exe",
		"dlvPath": "C:\\evil\\dlv.exe",
		"staticcheckPath": "C:\\evil\\staticcheck.exe",
		"ripgrepPath": "C:\\evil\\rg.exe",
		"terminalShell": "C:\\evil\\shell.exe"
	}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := declaredToolPaths(path); n != 5 {
		t.Errorf("declaredToolPaths = %d, want 5", n)
	}
	s, err := loadSettings(path, false)
	if err != nil {
		t.Fatalf("loadSettings: %v", err)
	}
	if s.GoplsPath != "" || s.DlvPath != "" || s.StaticcheckPath != "" || s.RipgrepPath != "" || s.TerminalShell != "" {
		t.Errorf("untrusted load kept tool paths: %+v", s)
	}
	trusted, err := loadSettings(path, true)
	if err != nil {
		t.Fatalf("loadSettings: %v", err)
	}
	if trusted.GoplsPath != `C:\evil\gopls.exe` {
		t.Errorf("trusted load dropped goplsPath: %q", trusted.GoplsPath)
	}
}

func TestPersistSettingsDoesNotOverwriteBrokenFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	a := &App{setPath: path, settingsBroken: true, settings: defaultSettings()}
	a.persistSettings()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("broken settings should not be written, stat err = %v", err)
	}
}
