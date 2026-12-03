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
	var cmd *exec.Cmd
	if len(target) >= 7 && (target[:7] == "http://" || (len(target) >= 8 && target[:8] == "https://")) {
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	} else {
		cmd = exec.Command("explorer.exe", target)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()
}

// detectDefaultShell prefers Git Bash (Git for Windows) and falls back to
// cmd.exe. The returned label is what the terminal status strip shows.
func detectDefaultShell() (shell, label string) {
	if env := strings.TrimSpace(os.Getenv("LUMEN_SHELL")); env != "" {
		return env, shellDisplayName(env)
	}
	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Git", "usr", "bin", "bash.exe"),
		filepath.Join(os.Getenv("LocalAppData"), "Programs", "Git", "bin", "bash.exe"),
	}
	if git, err := exec.LookPath("git"); err == nil {
		// git.exe is usually in <Git>\cmd; bash.exe lives one level over in
		// <Git>\bin.
		root := filepath.Dir(filepath.Dir(git))
		candidates = append(candidates,
			filepath.Join(root, "bin", "bash.exe"),
			filepath.Join(root, "usr", "bin", "bash.exe"),
		)
	}
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate, "Git Bash"
		}
	}
	return "cmd.exe", "cmd.exe"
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
