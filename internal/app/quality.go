package app

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// qualityResult is produced by the background quality runner and applied on
// the UI goroutine in the frame loop.
type qualityResult struct {
	problems []problem
	// note carries a failure that produced no parsable findings (missing go,
	// non-module workspace, build failure). Without it an empty problem list was
	// reported as "passed", hiding a broken tool invocation.
	note string
	seq  int
	root string
}

var qualityLineRe = regexp.MustCompile(`^(.+?\.go):(\d+):(\d+):\s*(.*)$`)

const qualityTimeout = 120 * time.Second

// runQualityCheck runs go vet (and staticcheck when available) on the
// workspace in the background. It must be called from the UI goroutine; the
// results arrive on qualityCh and are merged by handleQualityResult, so the
// worker never touches the editor, the problem list or any widget state.
func (a *App) runQualityCheck() {
	if a.root == "" {
		a.status = "请先打开工作区"
		return
	}
	if a.qualityRunning {
		return
	}
	a.qualityRunning = true
	a.qualityFailed = false
	a.qualityNote = ""
	a.qualitySeq++
	seq := a.qualitySeq
	a.status = "质量检测中…"
	root := a.root
	a.qualityRoot = root
	staticcheck := a.cachedToolPath("staticcheck")
	// The cache is filled by the startup probe; resolve now on the UI thread if
	// it is not there yet so the worker does not shell out to `go env`.
	if staticcheck == "" {
		staticcheck = resolveExternalTool(a.settings.StaticcheckPath, "staticcheck")
		if staticcheck != "" {
			a.cacheToolPath("staticcheck", staticcheck)
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), qualityTimeout)
		defer cancel()
		problems, note := runQualityTools(ctx, root, staticcheck)
		res := qualityResult{problems: problems, note: note, seq: seq, root: root}
		// Keep only the newest result; a second check cannot start while
		// qualityRunning is set, but a result may still be queued.
		select {
		case a.qualityCh <- res:
		default:
			select {
			case <-a.qualityCh:
			default:
			}
			select {
			case a.qualityCh <- res:
			default:
			}
		}
		a.invalidateWindow()
	}()
}

// runQualityTools executes the enabled analyzers and converts their output into
// problems. It is safe to call from any goroutine.
func runQualityTools(ctx context.Context, root, staticcheck string) ([]problem, string) {
	var problems []problem
	var note string

	vet := hiddenCommandContext(ctx, "go", "vet", "./...")
	vet.Dir = root
	if data, err := vet.CombinedOutput(); err != nil {
		if timeoutNote(ctx, "go vet", &note) {
			return problems, note
		}
		parsed := parseQualityOutput(string(data), "go vet", root)
		problems = append(problems, parsed...)
		if len(parsed) == 0 && note == "" {
			note = qualityRunNote("go vet", err, string(data))
		}
	}

	if staticcheck != "" {
		cmd := hiddenCommandContext(ctx, staticcheck, "./...")
		cmd.Dir = root
		if data, err := cmd.CombinedOutput(); err != nil {
			if timeoutNote(ctx, "staticcheck", &note) {
				return problems, note
			}
			parsed := parseQualityOutput(string(data), "staticcheck", root)
			problems = append(problems, parsed...)
			if len(parsed) == 0 && note == "" {
				note = qualityRunNote("staticcheck", err, string(data))
			}
		}
	}
	return problems, note
}

// timeoutNote reports whether the analyzer was cancelled by the quality-check
// deadline; the UI then resets qualityRunning through the normal result path.
func timeoutNote(ctx context.Context, tool string, note *string) bool {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) && !errors.Is(ctx.Err(), context.Canceled) {
		return false
	}
	*note = tool + ": 质量检测超时或已取消（120 秒）"
	return true
}

// qualityRunNote condenses a failed analyzer invocation into one status line.
func qualityRunNote(tool string, err error, output string) string {
	msg := tool + ": " + err.Error()
	if out := strings.TrimSpace(output); out != "" {
		if len([]rune(out)) > 160 {
			out = string([]rune(out)[:160]) + "…"
		}
		msg += " — " + strings.Join(strings.Fields(out), " ")
	}
	return msg
}

// handleQualityResult merges a finished check into the problem list.
func (a *App) handleQualityResult(res qualityResult) {
	if res.seq != a.qualitySeq || !strings.EqualFold(res.root, a.root) {
		// The workspace changed while the analyzers were running; those paths
		// belong to the previous folder and must not pollute the new one.
		return
	}
	a.qualityRunning = false
	a.qualityProblems = res.problems
	a.qualityFailed = res.note != ""
	a.qualityNote = res.note
	a.updateProblems()
	if len(res.problems) == 0 {
		if res.note != "" {
			a.status = "质量检测失败: " + res.note
			return
		}
		a.status = "质量检测通过"
		return
	}
	a.status = "质量检测: " + strconv.Itoa(len(res.problems)) + " 个问题"
}

// parseQualityOutput parses `path:line:col: message` tool output. Paths printed
// by go vet/staticcheck are relative to the workspace root, so they are joined
// with it; otherwise opening a problem would resolve against Lumen's own cwd.
func parseQualityOutput(out, tool, root string) []problem {
	var problems []problem
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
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
		path := filepath.Clean(m[1])
		if !filepath.IsAbs(path) && root != "" {
			path = filepath.Join(root, path)
		}
		problems = append(problems, problem{
			Path:     path,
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
	a.qualityProblems = nil
}

// mergeQualityProblems appends tool findings to the current problem list,
// skipping rows that an LSP diagnostic already reports at the same position.
func (a *App) mergeQualityProblems(out []problem) []problem {
	if len(a.qualityProblems) == 0 {
		return out
	}
	seen := make(map[string]bool, len(out))
	key := func(p problem) string {
		return p.Path + "\x00" + itoa(p.Line) + "\x00" + itoa(p.Col)
	}
	for _, p := range out {
		seen[key(p)] = true
	}
	for _, p := range a.qualityProblems {
		k := key(p)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	return out
}

// qualityOnSave asks the frame loop to run the check after a successful save
// when enabled. The timer only posts a request; it never touches App state.
func (a *App) qualityOnSave() {
	if !a.settings.QualityOnSave {
		return
	}
	time.AfterFunc(300*time.Millisecond, func() {
		select {
		case a.qualityReqCh <- struct{}{}:
		default:
		}
		a.invalidateWindow()
	})
}
