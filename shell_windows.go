//go:build windows

package main

import (
	"os/exec"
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
