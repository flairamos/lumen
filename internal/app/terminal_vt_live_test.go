package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiveVTAlternateScreen exercises the real ConPTY path: a PowerShell child
// enters the alternate screen, addresses a row, prints styled text, and exits.
// It is skipped unless LUMEN_LIVE=1, matching the existing live terminal tests.
func TestLiveVTAlternateScreen(t *testing.T) {
	requireLiveTerminal(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "vt.ps1")
	body := "$e = [char]27\n" +
		"[Console]::Write(\"$e[?1049h$e[2J$e[H\")\n" +
		"[Console]::Write(\"$e[5;3Hvt-alt-line\")\n" +
		"Start-Sleep -Milliseconds 1200\n" +
		"[Console]::Write(\"$e[?1049l\")\n"
	if err := os.WriteFile(script, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	p := newTerminalPane(nil)
	p.SetSize(80, 24)
	if !p.Run([]string{"powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script}, dir) {
		p.mu.Lock()
		msg := p.err
		p.mu.Unlock()
		t.Skipf("could not start PowerShell: %s", msg)
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		p.mu.Lock()
		alt := p.vtAlt
		p.mu.Unlock()
		if alt {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not enter the alternate screen")
		}
		time.Sleep(20 * time.Millisecond)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		p.vt.Lock()
		var text strings.Builder
		for _, line := range p.vtLinesLocked() {
			text.WriteString(line.text())
			text.WriteByte('\n')
		}
		p.vt.Unlock()
		if strings.Contains(text.String(), "vt-alt-line") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("alternate screen does not contain the expected line: %q", text.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitPaneIdle(t, p, 8*time.Second)
	p.Close()
}
