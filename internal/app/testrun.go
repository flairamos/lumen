package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
)

// goTestRow is one structured result parsed from `go test -json`.
type goTestRow struct {
	Package string
	Test    string
	Status  string // running | pass | fail | skip
	Elapsed time.Duration
	Output  string
	File    string
	Line    int
}

type goTestJSONEvent struct {
	Action  string  `json:"Action"`
	Package string  `json:"Package"`
	Test    string  `json:"Test"`
	Output  string  `json:"Output"`
	Elapsed float64 `json:"Elapsed"`
}

var goTestLocation = regexp.MustCompile(`([A-Za-z0-9_./\\-]+\.go):(\d+)(?::\d+)?:`)

// startGoTests runs `go test -json` for the given package arguments and fills
// the Testing drawer. Unlike the terminal, failures are clickable rows with
// source locations and the run can be cancelled without killing other panes.
func (a *App) startGoTests(label string, args []string, cwd string) {
	if !a.saveBeforeGoTool() {
		return
	}
	if a.testCancel != nil {
		a.testCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.testSeq++
	seq := a.testSeq
	a.testCancel = cancel
	a.testRunning = true
	a.testLabel = label
	a.testRows = nil
	a.showDrawer = true
	a.drawerTab = 4
	a.status = label + "…"
	go func() {
		argv := append([]string{"test", "-json", "-count=1"}, args...)
		cmd := hiddenCommandContext(ctx, "go", argv...)
		cmd.Dir = cwd
		cmd.Env = goToolEnv()
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			a.post(func() {
				a.testRunning = false
				a.testCancel = nil
				a.status = "无法启动 go test: " + err.Error()
			})
			return
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			a.post(func() {
				a.testRunning = false
				a.testCancel = nil
				a.status = "无法启动 go test: " + err.Error()
			})
			return
		}
		rows := make([]goTestRow, 0, 32)
		index := make(map[string]int, 32)
		update := func(ev goTestJSONEvent) {
			if ev.Test == "" && ev.Package == "" {
				return
			}
			name := ev.Test
			if name == "" {
				name = ev.Package
			}
			key := ev.Package + "\x00" + name
			i, ok := index[key]
			if !ok {
				i = len(rows)
				index[key] = i
				rows = append(rows, goTestRow{Package: ev.Package, Test: ev.Test, Status: "running"})
			}
			row := &rows[i]
			switch ev.Action {
			case "pass":
				row.Status = "pass"
				row.Elapsed = time.Duration(ev.Elapsed * float64(time.Second))
			case "fail":
				row.Status = "fail"
				row.Elapsed = time.Duration(ev.Elapsed * float64(time.Second))
			case "skip":
				row.Status = "skip"
				row.Elapsed = time.Duration(ev.Elapsed * float64(time.Second))
			case "output":
				if ev.Output != "" {
					row.Output += ev.Output
					if len(row.Output) > 8<<10 {
						row.Output = tailUTF8(row.Output, 8<<10)
					}
					if m := goTestLocation.FindStringSubmatch(ev.Output); m != nil {
						row.File = m[1]
						fmt.Sscanf(m[2], "%d", &row.Line)
					}
				}
			}
		}
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64<<10), 4<<20)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || line[0] != '{' {
				// Build errors and panic headers are not always JSON.
				if strings.Contains(line, "FAIL") || strings.Contains(line, "panic:") {
					rows = append(rows, goTestRow{Status: "fail", Output: line})
				}
				continue
			}
			var ev goTestJSONEvent
			if json.Unmarshal([]byte(line), &ev) != nil {
				continue
			}
			update(ev)
			if len(rows)%16 == 0 {
				snapshot := append([]goTestRow(nil), rows...)
				a.post(func() {
					if seq == a.testSeq {
						a.testRows = snapshot
					}
				})
			}
		}
		waitErr := cmd.Wait()
		snapshot := append([]goTestRow(nil), rows...)
		errText := strings.TrimSpace(stderr.String())
		if errText == "" && waitErr != nil {
			errText = waitErr.Error()
		}
		if waitErr != nil && len(snapshot) == 0 {
			snapshot = append(snapshot, goTestRow{Status: "fail", Output: strings.TrimSpace(errText)})
		}
		a.post(func() {
			if seq != a.testSeq {
				return
			}
			a.testRunning = false
			a.testCancel = nil
			a.testRows = snapshot
			passed, failed, skipped := 0, 0, 0
			for _, row := range snapshot {
				switch row.Status {
				case "pass":
					passed++
				case "fail":
					failed++
				case "skip":
					skipped++
				}
			}
			switch {
			case failed > 0:
				a.status = fmt.Sprintf("测试完成：%d 失败 · %d 通过 · %d 跳过", failed, passed, skipped)
			case waitErr != nil:
				a.status = "测试失败: " + strings.TrimSpace(errText)
			default:
				a.status = fmt.Sprintf("测试通过：%d 通过 · %d 跳过", passed, skipped)
			}
		})
	}()
}

func (a *App) stopGoTests() {
	a.testSeq++
	if a.testCancel != nil {
		a.testCancel()
		a.testCancel = nil
	}
	a.testRunning = false
	a.status = "已停止测试"
}

// testPanel is the Testing drawer page.
func (a *App) testPanel(gtx C) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8), Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						label := "测试"
						if a.testRunning {
							label = a.testLabel + "…"
						}
						return a.txt(label, 10.5, a.ui.TextFaint, 600).Layout(gtx)
					}),
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						if a.testRunning {
							return a.settingsSmallAction(gtx, "test.stop", "停止", a.stopGoTests)
						}
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								// Debug the active Go file's package from the test
								// drawer, where users look when a test fails.
								return a.settingsSmallAction(gtx, "test.debug", "调试", a.startDebugTest)
							}),
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
							layout.Rigid(func(gtx C) D {
								return a.settingsSmallAction(gtx, "test.all", "运行全部测试", a.testWorkspace)
							}),
						)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
					layout.Rigid(func(gtx C) D {
						if a.testRunning {
							return D{}
						}
						return a.settingsSmallAction(gtx, "test.clear", "清空", func() { a.testRows = nil })
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, func(gtx C) D {
			if len(a.testRows) == 0 {
				if a.testRunning {
					return a.emptyState(gtx, "dots", "测试运行中…", "go test -json", "", nil)
				}
				return a.emptyState(gtx, "check", "运行测试后在此查看结果", "Ctrl+Shift+F5 测试当前包 · 命令面板测试全部包", "", nil)
			}
			return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, func(gtx C) D {
				return a.testList.Layout(gtx, len(a.testRows), func(gtx C, i int) D {
					row := a.testRows[i]
					clk := a.overlayAction("test.row." + itoa(i))
					return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
						if clickedState(clk) && row.File != "" {
							a.openTestLocation(row)
						}
						bg := a.ui.Surface3
						if !clk.Hovered() {
							bg = a.ui.Surface2
						}
						icon, col := "○", a.ui.TextFaint
						switch row.Status {
						case "pass":
							icon, col = "✓", a.ui.Ok
						case "fail":
							icon, col = "✕", a.ui.Err
						case "skip":
							icon, col = "–", a.ui.TextFaint
						case "running":
							icon, col = "…", a.ui.Accent
						}
						h := gtx.Dp(unit.Dp(29))
						gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
						fillRRect(gtx, image.Rect(2, 1, gtx.Constraints.Max.X-2, h-1), bg, float32(gtx.Dp(unit.Dp(4))))
						return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
							gtx.Constraints.Min.Y = h
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(a.txt(icon, 11, col, 600).Layout),
								layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
								layout.Rigid(func(gtx C) D {
									name := row.Test
									if name == "" {
										name = a.rel(row.Package)
									}
									return a.txt(name, 11.5, a.ui.Text, 400).Layout(gtx)
								}),
								layout.Flexed(1, flexFill),
								layout.Rigid(func(gtx C) D {
									detail := a.rel(row.Package)
									if row.File != "" {
										detail = filepathBase(row.File) + ":" + itoa(row.Line)
									}
									return a.txt(detail, 9.5, a.ui.TextFaint, 400).Layout(gtx)
								}),
								layout.Rigid(func(gtx C) D {
									if row.Elapsed <= 0 {
										return D{}
									}
									return layout.Inset{Left: unit.Dp(10)}.Layout(gtx,
										a.txt(row.Elapsed.Round(time.Millisecond).String(), 9.5, a.ui.TextFaint, 400).Layout)
								}),
							)
						})
					})
				})
			})
		}),
	)
}

func (a *App) openTestLocation(row goTestRow) {
	if row.File == "" {
		return
	}
	path := row.File
	if !filepath.IsAbs(path) {
		// go test prints package-relative paths. Try the workspace root first,
		// then fall back to a basename match in the workspace index.
		candidate := filepath.Join(a.root, path)
		if _, err := os.Stat(candidate); err == nil {
			path = candidate
		} else {
			base := filepath.Base(path)
			for _, f := range a.workspaceFiles {
				if strings.EqualFold(filepath.Base(f), base) {
					path = f
					break
				}
			}
		}
	}
	// Test output is untrusted: a crafted "..\..\secret.go:1" line must not open
	// a file outside the workspace.
	if isNetworkPath(path) || !a.pathInsideRootResolved(path) {
		a.status = "测试输出指向工作区外的文件，已忽略"
		return
	}
	tab := a.openFile(path)
	if tab == nil {
		return
	}
	if row.Line > 0 {
		if off, _ := tab.Editor.ConvertPos(row.Line-1, 0); off >= 0 {
			tab.Editor.SetCaret(off, off)
		}
	}
	a.focusEditor()
}

// tailUTF8 keeps at most max bytes from the end of s without splitting a UTF-8
// rune. Slicing by byte count alone turns CI logs with CJK/emoji into U+FFFD.
func tailUTF8(s string, max int) string {
	if max < 0 {
		max = 0
	}
	if len(s) <= max {
		return s
	}
	cut := len(s) - max
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:]
}
