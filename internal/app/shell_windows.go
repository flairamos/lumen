//go:build windows

package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// shellOpen reveals a file, folder or URL with the Windows shell (Explorer for
// folders, the default browser for http/https, the associated app for files).
// It is used by the settings/about panels for "open" affordances.
func shellOpen(target string) {
	if target == "" {
		return
	}
	// rundll32's FileProtocolHandler handles URLs; explorer.exe handles paths
	// without a console flash. Start is fire-and-forget; failures are silent
	// because there is nothing actionable to tell the user in that case.
	lower := strings.ToLower(target)
	var cmd *exec.Cmd
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	} else {
		cmd = exec.Command("explorer.exe", target)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err == nil && cmd.Process != nil {
		// Start is fire-and-forget: release the handle so a long-lived app does
		// not accumulate process handles for every opened path/URL.
		_ = cmd.Process.Release()
	}
}

// detectDefaultShell chooses the shell a new terminal tab starts when nothing
// is configured: Windows PowerShell -> PowerShell 7 -> Git Bash -> cmd.exe.
// Shells are started as interactive children (never with -Command), so a normal
// PowerShell banner and prompt appear.
//
// LUMEN_SHELL and an explicit terminalShell setting are applied by the caller
// (resolveTerminalShell) ahead of this detection, both through
// normalizeTerminalShell. This function must not read the environment itself:
// a value that check refused would otherwise come back here unchecked.
// Workspace settings never reach it because loadSettings strips tool paths.
func detectDefaultShell() (shell, label string) {
	// Windows PowerShell 5.1 ships with every supported Windows install.
	if path := findShell("powershell.exe",
		filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"),
	); path != "" {
		return path, "PowerShell"
	}
	// PowerShell 7+ is an optional install.
	if path := findShell("pwsh.exe",
		filepath.Join(os.Getenv("ProgramFiles"), "PowerShell", "7", "pwsh.exe"),
	); path != "" {
		return path, "PowerShell"
	}
	// Git for Windows ships bash.exe one directory over from git.exe.
	for _, candidate := range gitBashCandidates() {
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate, "Git Bash"
		}
	}
	return "cmd.exe", "cmd.exe"
}

// detectAvailableShells scans this machine for the shells Lumen can start and
// returns them in display order: Windows PowerShell, PowerShell 7, Git Bash,
// then cmd.exe. Only shells whose executable really exists are listed, so the
// switch buttons never offer something that would fail to launch.
func detectAvailableShells() []availableShell {
	var out []availableShell
	add := func(path, label string) bool {
		if path == "" {
			return false
		}
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			out = append(out, availableShell{path: path, label: label})
			return true
		}
		return false
	}
	if p := findShell("powershell.exe",
		filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"),
	); p != "" {
		add(p, "PowerShell")
	}
	if p := findShell("pwsh.exe",
		filepath.Join(os.Getenv("ProgramFiles"), "PowerShell", "7", "pwsh.exe"),
	); p != "" {
		add(p, "PowerShell 7")
	}
	for _, candidate := range gitBashCandidates() {
		if candidate != "" && add(candidate, "Git Bash") {
			break
		}
	}
	if !add(os.Getenv("COMSPEC"), "cmd.exe") {
		if p, err := exec.LookPath("cmd.exe"); err == nil {
			add(p, "cmd.exe")
		}
	}
	return out
}

// gitBashCandidates lists the bash.exe locations Git for Windows can install in,
// deriving two of them from git.exe on PATH so a custom install prefix works.
func gitBashCandidates() []string {
	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Git", "usr", "bin", "bash.exe"),
		filepath.Join(os.Getenv("LocalAppData"), "Programs", "Git", "bin", "bash.exe"),
	}
	if git, err := exec.LookPath("git"); err == nil {
		root := filepath.Dir(filepath.Dir(git))
		candidates = append(candidates,
			filepath.Join(root, "bin", "bash.exe"),
			filepath.Join(root, "usr", "bin", "bash.exe"),
		)
	}
	return candidates
}

// findShell resolves name through PATH and then checks explicit install
// locations, so a shell that is installed but missing from PATH still works.
func findShell(name string, candidates ...string) string {
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate
		}
	}
	return ""
}

// shellDisplayName is the short status label for a shell path.
func shellDisplayName(path string) string {
	base := strings.ToLower(filepath.Base(path))
	switch {
	case strings.Contains(base, "bash"):
		return "Git Bash"
	case strings.Contains(base, "powershell"), strings.Contains(base, "pwsh"):
		return "PowerShell"
	case strings.Contains(base, "cmd"):
		return "cmd.exe"
	default:
		return filepath.Base(path)
	}
}
