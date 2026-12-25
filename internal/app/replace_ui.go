package app

import (
	"fmt"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
)

// openWorkspaceReplace reveals the search sidebar with the replace row open.
// Ctrl+Shift+H uses this; Ctrl+H still replaces inside the current file.
func (a *App) openWorkspaceReplace() {
	if a.root == "" {
		a.status = "请先打开工作区"
		return
	}
	a.closeAllOverlays()
	a.showSidebar = true
	a.sidebarTab = 1
	a.searchReplaceOpen = true
	a.focusTag = &a.searchInput
	a.status = "输入查找与替换内容，点击全部替换"
}

// startWorkspaceReplace validates inputs, saves dirty buffers so the replace
// operates on the latest text, then asks for confirmation before writing.
func (a *App) startWorkspaceReplace() {
	query := strings.TrimSpace(a.searchInput.Text())
	if query == "" {
		a.status = "请先输入要查找的内容"
		return
	}
	if a.searchReplacing {
		a.status = "正在替换，请稍候…"
		return
	}
	if !a.saveBeforeGoTool() {
		return
	}
	replacement := a.searchReplaceInput.Text()
	msg := fmt.Sprintf("将在工作区中替换所有匹配项为「%s」。此操作会直接写入磁盘，且不可撤销。", replacement)
	if a.searchWhole {
		msg += "\n全字匹配已开启。"
	}
	if a.searchCase {
		msg += "\n区分大小写已开启。"
	}
	if a.searchRegex {
		msg += "\n使用正则表达式，替换文本支持 $1 分组。"
	}
	a.openGitConfirm("跨文件替换", msg, true, func() {
		a.performWorkspaceReplace(query, replacement, a.searchCase, a.searchRegex, a.searchWhole)
	})
}

func (a *App) performWorkspaceReplace(query, replacement string, caseSensitive, regex, wholeWord bool) {
	if a.searchReplacing {
		return
	}
	root := a.root
	if root == "" {
		return
	}
	a.searchReplacing = true
	a.status = "正在替换…"
	// Use the same ripgrep the search sidebar uses: a user who configured a
	// private rg.exe would otherwise get a different engine for the replace.
	rg := a.cachedToolPath("rg")
	if rg == "" {
		rg = a.settings.RipgrepPath
	}
	go func() {
		out, err := replaceInFilesWith(root, query, replacement, rg, caseSensitive, regex, wholeWord)
		a.post(func() {
			a.searchReplacing = false
			if err != nil {
				a.status = "跨文件替换失败: " + err.Error()
				return
			}
			for _, tab := range a.allTabs() {
				a.reloadTabIfChanged(tab)
			}
			a.gitRequestRefresh()
			a.scheduleSearch()
			switch {
			case len(out.Errors) > 0:
				a.status = fmt.Sprintf("替换完成：%d 个文件 / %d 处；%d 个文件写入失败", out.Files, out.Replacements, len(out.Errors))
			default:
				a.status = fmt.Sprintf("替换完成：%d 个文件 / %d 处", out.Files, out.Replacements)
			}
		})
	}()
}

// searchReplaceAction is the compact "replace all" button next to the replace
// input. It stays disabled while a previous replace is writing files.
func (a *App) searchReplaceAction(gtx C) D {
	if a.searchReplacing {
		return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx,
			a.txt("替换中…", 10.5, a.ui.TextFaint, 500).Layout)
	}
	return a.settingsSmallAction(gtx, "search.replaceAll", "全部替换", a.startWorkspaceReplace)
}
