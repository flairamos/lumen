package app

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// openMergeEditor loads the working file plus the base/ours/theirs stages and
// shows the three-way merge UI. The file read is small enough to do on a
// goroutine; UI state is updated through a.post.
func (a *App) openMergeEditor(ch gitChange) {
	if ch.Path == "" {
		return
	}
	repo := a.gitRepoRoot()
	if repo == "" {
		// The Git status worker may not have finished the first poll yet (e.g.
		// a CLI startup deep-link); the workspace root is the right fallback
		// for a repository opened directly.
		repo = a.root
	}
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	path := filepath.Join(repo, filepath.FromSlash(ch.Path))
	a.closeAllOverlays()
	a.mergeSeq++
	seq := a.mergeSeq
	a.mergeStatus = "读取冲突内容…"
	a.showDrawer = false
	go func() {
		data, err := os.ReadFile(path)
		if err != nil {
			a.post(func() {
				if a.mergeSeq == seq {
					a.status = "合并编辑器读取失败: " + err.Error()
				}
			})
			return
		}
		if looksBinary(data) {
			a.post(func() {
				if a.mergeSeq == seq {
					a.status = "二进制冲突不能使用文本合并编辑器: " + ch.Path
				}
			})
			return
		}
		ours, _ := gitShowStage(repo, 2, ch.Path)
		theirs, _ := gitShowStage(repo, 3, ch.Path)
		base, _ := gitShowStage(repo, 1, ch.Path)
		a.post(func() {
			if a.mergeSeq != seq || a.mergeBusy {
				return
			}
			a.mergeSource = string(data)
			a.mergeCRLF = bytes.Contains(data, []byte("\r\n"))
			// Remember what the file looked like when the merge was opened:
			// saving over a file that changed in the meantime would drop the
			// newer content without a word.
			a.mergeBaseHash = fileContentHash(data)
			a.mergeBaseAvail = strings.TrimSpace(base) != ""
			a.mergePath = path
			a.mergeTitle = ch.DisplayPath()
			a.mergeOurs.SetText(ours)
			a.mergeTheirs.SetText(theirs)
			a.mergeResult.SetText(string(data))
			a.mergeResult.SingleLine = false
			a.mergeOurs.SingleLine = false
			a.mergeTheirs.SingleLine = false
			a.mergeOurs.ReadOnly = true
			a.mergeTheirs.ReadOnly = true
			a.mergeBusy = false
			a.mergeStatus = fmt.Sprintf("%d 个冲突块 · 选择一侧或直接编辑结果后保存", countConflictHunks(string(data)))
			a.mergeOpen = true
			a.focusTag = &a.mergeResult
		})
	}()
}

// gitShowStage reads one merge stage (:1 base, :2 ours, :3 theirs). A missing
// stage (add/add or delete conflicts) is not fatal: the merge editor simply
// shows an empty reference pane.
func gitShowStage(repo string, stage int, path string) (string, error) {
	out, err := runGitTimeout(repo, 10*time.Second, "show", fmt.Sprintf(":%d:%s", stage, path))
	if err != nil {
		return "", err
	}
	return out, nil
}

func (a *App) closeMergeEditor() {
	a.mergeSeq++
	a.mergeOpen = false
	a.mergeBusy = false
	a.mergeStatus = ""
	a.mergeCRLF = false
	a.focusEditor()
}

func (a *App) applyMergeChoice(mode string) {
	if a.mergeSource == "" {
		return
	}
	resolved, err := resolveConflictText(a.mergeSource, mode)
	if err != nil {
		a.mergeStatus = "解决冲突失败: " + err.Error()
		return
	}
	a.mergeResult.SetText(resolved)
	label := map[string]string{"ours": "本地版本", "theirs": "远程版本", "both": "两边内容"}[mode]
	a.mergeStatus = "已应用" + label + "，可继续编辑结果"
	a.focusTag = &a.mergeResult
}

// saveMergeEditor writes the result atomically and stages it. Saving with
// conflict markers left in the file is refused so a broken merge cannot be
// committed accidentally. The target path is re-validated against the
// workspace before anything is written, and the `git add` runs through the
// trust-gated gitAction pipeline so an untrusted repository cannot stage
// via a hostile merge result.
func (a *App) saveMergeEditor() {
	if a.mergeBusy {
		return
	}
	result := a.mergeResult.Text()
	if countConflictHunks(result) > 0 {
		a.mergeStatus = "结果中仍有冲突标记，请先选择一侧或手动删除"
		return
	}
	if strings.TrimSpace(result) == "" {
		a.mergeStatus = "结果为空；如果确实要删除文件，请使用“删除文件”操作"
		return
	}
	path := a.mergePath
	if path == "" || isNetworkPath(path) || !a.pathInsideRootResolved(path) {
		a.mergeStatus = "合并目标不在工作区内，已拒绝保存"
		return
	}
	repo := a.gitRepoRoot()
	if repo == "" {
		return
	}
	a.mergeBusy = true
	a.mergeStatus = "保存并暂存…"
	// The file may have changed on disk since the merge was opened. Writing
	// over it would drop the newer content, so the merge is refused first.
	if disk, derr := os.ReadFile(path); derr == nil {
		if a.mergeBaseHash != [32]byte{} && fileContentHash(disk) != a.mergeBaseHash {
			a.mergeBusy = false
			a.mergeStatus = "文件在合并期间被外部修改，已拒绝保存；请重新打开合并编辑器"
			a.status = "合并目标已被外部修改，未覆盖"
			return
		}
	}
	// Snapshot the line ending on the UI thread: the background goroutine must
	// not read an App field the UI thread can change while it runs.
	crlf := a.mergeCRLF
	go func() {
		err := writeFileAtomic(path, textWithLineEnding(result, crlf))
		a.post(func() {
			if err != nil {
				a.mergeBusy = false
				a.mergeStatus = "保存失败: " + err.Error()
				a.status = "合并保存失败: " + err.Error()
				return
			}
			// The file is on disk; staging goes through the trust-gated pipeline
			// on the UI thread. mergeBusy is released first: an untrusted repo
			// opens the trust card, which closes this editor, so a cancelled
			// card must not leave the next merge editor disabled. Trusting the
			// repo continues straight into the stage.
			a.mergeBusy = false
			a.mergeStatus = "等待暂存…"
			a.gitAction("合并保存…", "已保存并暂存", false, func() error {
				a.post(func() { a.mergeBusy = true; a.mergeStatus = "保存并暂存…" })
				_, e := runGitTimeout(repo, 20*time.Second, "--literal-pathspecs", "add", "--", path)
				a.post(func() {
					a.mergeBusy = false
					if e != nil {
						a.mergeStatus = "文件已保存，但暂存失败: " + e.Error()
						return
					}
					for _, tab := range a.allTabs() {
						a.reloadTabIfChanged(tab)
					}
					a.mergeOpen = false
					a.mergeStatus = ""
					a.gitRequestRefresh()
					a.status = "冲突已解决并暂存: " + filepath.Base(path)
					a.focusEditor()
				})
				return e
			})
		})
	}()
}

// mergePane renders one read-only/reference or editable pane.
func (a *App) mergePane(gtx C, title, subtitle string, ed *widget.Editor, editable bool) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			h := gtx.Dp(unit.Dp(28))
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
			fillMax(gtx, a.ui.Surface3)
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.Y = h
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.txt(title, 10.5, a.ui.TextDim, 600).Layout),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
					layout.Flexed(1, flexFill),
					layout.Rigid(a.txt(subtitle, 9.5, a.ui.TextFaint, 400).Layout),
				)
			})
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(6), Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
				fillRRect(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, gtx.Constraints.Max.Y), a.ui.Bg, float32(gtx.Dp(unit.Dp(5))))
				return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
					st := material.Editor(a.th, ed, "")
					st.TextSize = unit.Sp(11)
					st.Font = font.Font{Typeface: "JetBrains Mono"}
					st.LineHeight = unit.Sp(16)
					st.Editor = ed
					if editable {
						st.Editor.ReadOnly = false
					}
					return st.Layout(gtx)
				})
			})
		}),
	)
}

func (a *App) mergeEditorOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(1480)), sz.X-gtx.Dp(unit.Dp(40)))
	h := min(int(float32(sz.Y)*0.9), gtx.Dp(unit.Dp(920)))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(8), Top: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("合并冲突", 13, a.ui.Text, 600).Layout),
						layout.Rigid(func(gtx C) D {
							if !a.mergeBaseAvail {
								return D{}
							}
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
								a.txt("BASE", 9, a.ui.TextFaint, 500).Layout)
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
						layout.Flexed(1, func(gtx C) D {
							l := a.txt(a.mergeTitle, 10.5, a.ui.TextFaint, 400)
							l.MaxLines = 1
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, a.overlayAction("merge.close"), "×", 16, a.ui.TextDim, a.closeMergeEditor)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(12), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.gitActionButton(gtx, "merge.ours", "采用本地", false, !a.mergeBusy, func() { a.applyMergeChoice("ours") })
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.gitActionButton(gtx, "merge.theirs", "采用远程", false, !a.mergeBusy, func() { a.applyMergeChoice("theirs") })
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.gitActionButton(gtx, "merge.both", "两边保留", false, !a.mergeBusy, func() { a.applyMergeChoice("both") })
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.gitActionButton(gtx, "merge.save", "保存并标记解决", true, !a.mergeBusy, a.saveMergeEditor)
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.gitSmallButton(gtx, "merge.cancel", "取消", !a.mergeBusy, a.closeMergeEditor)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return a.mergePane(gtx, "本地 OURS", "远端分支的当前版本", &a.mergeOurs, false)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)} }),
					layout.Flexed(1, func(gtx C) D {
						return a.mergePane(gtx, "远程 THEIRS", "被合并分支的版本", &a.mergeTheirs, false)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)} }),
					layout.Flexed(1.2, func(gtx C) D {
						return a.mergePane(gtx, "结果 RESULT", "编辑后可保存并暂存", &a.mergeResult, true)
					}),
				)
			}),
			layout.Rigid(func(gtx C) D {
				if a.mergeStatus == "" {
					return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(8)))}
				}
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(12), Top: unit.Dp(3), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
					return a.txt(a.mergeStatus, 10, a.ui.TextFaint, 400).Layout(gtx)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// openMergeEditorForActive opens the merge UI for the active document when it
// still contains conflict markers. The command palette and the startup QA
// panel use this; the Git sidebar passes the exact change directly.
func (a *App) openMergeEditorForActive() {
	tab := a.activeTab()
	if tab == nil {
		a.status = "没有可合并的文件"
		return
	}
	data, err := os.ReadFile(tab.Path)
	if err != nil {
		a.status = "读取文件失败: " + err.Error()
		return
	}
	if !hasConflictMarker(string(data)) {
		a.status = "当前文件没有冲突标记"
		return
	}
	repo := a.gitRepoRoot()
	if repo == "" {
		repo = a.root
	}
	rel, err := filepath.Rel(repo, tab.Path)
	if err != nil || strings.HasPrefix(rel, "..") {
		a.status = "文件不在当前仓库内"
		return
	}
	a.openMergeEditor(gitChange{Path: filepath.ToSlash(rel), Worktree: 'U', Index: 'U'})
}
