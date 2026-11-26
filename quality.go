package main

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// qualityMu guards the quality result sets while the runner updates them from a
// background goroutine.
var qualityMu sync.Mutex

var qualityLineRe = regexp.MustCompile(`^(.+?\.go):(\d+):(\d+):\s*(.*)$`)

// runQualityCheck runs go vet (and staticcheck when available) on the
// workspace and merges their findings into the problems list.
func (a *App) runQualityCheck() {
	if a.root == "" {
		return
	}
	if a.qualityRunning {
		return
	}
	a.qualityRunning = true
	a.status = "质量检测中…"
	go func() {
		root := a.root
		var problems []problem
		var outputs []string

		vet := hiddenCommand("go", "vet", "./...")
		vet.Dir = root
		if data, err := vet.CombinedOutput(); err != nil {
			outputs = append(outputs, string(data))
			problems = append(problems, parseQualityOutput(string(data), "go vet")...)
		}

		staticcheck := a.settings.StaticcheckPath
		if strings.TrimSpace(staticcheck) == "" {
			if p, err := exec.LookPath("staticcheck"); err == nil {
				staticcheck = p
			}
		}
		if staticcheck != "" {
			cmd := hiddenCommand(staticcheck, "./...")
			cmd.Dir = root
			if data, err := cmd.CombinedOutput(); err != nil {
				outputs = append(outputs, string(data))
				problems = append(problems, parseQualityOutput(string(data), "staticcheck")...)
			}
		}

		qualityMu.Lock()
		a.qualityProblems = problems
		qualityMu.Unlock()
		a.qualityRunning = false
		a.updateProblems()
		if len(problems) == 0 {
			a.status = "质量检测通过"
		} else {
			a.status = "质量检测: " + strconv.Itoa(len(problems)) + " 个问题"
		}
		_ = outputs
	}()
}

// parseQualityOutput parses `path:line:col: message` tool output.
func parseQualityOutput(out, tool string) []problem {
	var problems []problem
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := qualityLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		lineNo, err1 := strconv.Atoi(m[2])
		colNo, err2 := strconv.Atoi(m[3])
		if err1 != nil || err2 != nil {
			continue
		}
		problems = append(problems, problem{
			Path:     filepath.Clean(m[1]),
			Line:     lineNo,
			Col:      colNo,
			Severity: "warning",
			Message:  tool + ": " + m[4],
		})
	}
	return problems
}

// invalidateQuality drops cached go vet / staticcheck findings: they are
// stale as soon as the buffer changes or is saved.
func (a *App) invalidateQuality() {
	qualityMu.Lock()
	a.qualityProblems = nil
	qualityMu.Unlock()
}

// mergeQualityProblems appends tool findings to the current problem list.
func (a *App) mergeQualityProblems(out []problem) []problem {
	qualityMu.Lock()
	defer qualityMu.Unlock()
	return append(out, a.qualityProblems...)
}

// qualityOnSave runs the check after a successful save when enabled.
func (a *App) qualityOnSave() {
	if a.settings.QualityOnSave {
		time.AfterFunc(300*time.Millisecond, a.runQualityCheck)
	}
}
