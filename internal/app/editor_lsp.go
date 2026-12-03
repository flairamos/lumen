package app

import (
	"context"
	"errors"
	"fmt"
	"go/format"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"lumen/internal/lsp"
)

const (
	// lspRequestTimeout bounds one interactive request (definition, references,
	// symbols, code actions, rename, formatting). The request runs on a
	// background goroutine, so the budget only decides how long the user waits
	// for an answer, not whether the editor stays responsive.
	lspRequestTimeout = 6 * time.Second
	// lspSaveFormatTimeout is the budget for the save path. Saving runs on the
	// UI goroutine, so this is a hard freeze budget: keep it short and save the
	// unformatted buffer rather than making Ctrl+S feel hung.
	lspSaveFormatTimeout = 900 * time.Millisecond
)

// lspReady reports whether gopls can serve requests.
//
// It asks the service for its lifecycle state instead of looking for "就绪" in
// the status string: the status is a human readable sentence that also contains
// the word in other states (and would break as soon as the text is translated
// or reworded).
func (a *App) lspReady() bool {
	return a.lsp != nil && a.lsp.Ready()
}

// lspUnavailableStatus explains why an LSP action cannot run right now. The
// three "not ready" reasons are distinct on purpose: a start in progress will
// solve itself, a failed start needs a new attempt, and a stopped server needs
// the workspace (or gopls) to be started again.
func (a *App) lspUnavailableStatus(action string) string {
	if a.lsp == nil {
		return action + "失败：gopls 未配置"
	}
	if a.lsp.Starting() {
		return action + "失败：gopls 正在启动，请稍候"
	}
	switch a.lsp.State() {
	case lspStateFailed:
		return action + "失败：gopls 启动失败（可运行 Go: Install/Update Tools 后重试）"
	case lspStateStopped:
		return action + "失败：gopls 已停止"
	default:
		return action + "失败：gopls 未启动"
	}
}

// lspErrorStatus turns a request error into a status message.
//
// A timeout, a closed server, a document the service never opened and a real
// protocol error are different failures; collapsing them into "未找到定义" or
// "没有悬停信息" hides the actual problem from the user.
func lspErrorStatus(action string, err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return action + "超时：gopls 未及时响应"
	case errors.Is(err, context.Canceled):
		return action + "已取消"
	case errors.Is(err, lsp.ErrClosed):
		return action + "失败：gopls 已退出"
	case errors.Is(err, errLSPServiceStopped):
		return action + "失败：gopls 未启动"
	case errors.Is(err, errLSPServiceStarting):
		return action + "失败：gopls 正在启动"
	case errors.Is(err, errLSPDocumentClosed):
		return action + "失败：gopls 尚未同步该文件"
	default:
		return action + "失败: " + err.Error()
	}
}

// syncLSPWhenReady reopens startup documents once gopls finishes initializing.
//
// Documents opened before readiness are queued by the service itself; this pass
// covers tabs that were never announced (for example when the service was still
// stopped at startup) and refreshes buffers that changed meanwhile. The flag is
// cleared whenever the service is not ready, so a server that was restarted
// (tool installation, workspace switch) announces the open documents again
// instead of leaving them silently unsynchronised.
func (a *App) syncLSPWhenReady() {
	if a.lsp == nil {
		return
	}
	if !a.lspReady() {
		a.lspSynced = false
		return
	}
	if a.lspSynced {
		return
	}
	a.lspSynced = true
	for _, tab := range a.allTabs() {
		a.openInLSP(tab)
	}
}

func (a *App) lspStatusText() string {
	if a.lsp == nil {
		return ""
	}
	return a.lsp.Status()
}

// startLSP launches gopls on demand. gopls is a large external process
// (hundreds of MB for a real module); starting it at workspace open even when
// the user only browses Markdown/JSON wasted that memory for the whole session.
func (a *App) startLSP() {
	if a.lsp == nil || a.root == "" {
		return
	}
	if a.lsp.Ready() || a.lsp.Starting() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	a.lsp.StartAsync(ctx)
	time.AfterFunc(25*time.Second, cancel)
}

// hasGoTabs reports whether an editable Go document is open.
func (a *App) hasGoTabs() bool {
	for _, tab := range a.allTabs() {
		if tab != nil && !tab.Preview && isGoDocument(tab.Path) {
			return true
		}
	}
	return false
}

// stopLSPIfNoGoTabs releases gopls when the last editable Go document is
// closed. Without this, browsing a big Go module and then closing every tab
// kept a 200-400MB language server alive for the rest of the session.
func (a *App) stopLSPIfNoGoTabs() {
	if a.lsp == nil || a.hasGoTabs() {
		return
	}
	if a.lsp.Ready() || a.lsp.Starting() {
		a.lsp.StopAsync()
	}
}

// openInLSP opens/refreshes a document in gopls; errors are non-fatal.
func (a *App) openInLSP(tab *Tab) {
	if a.lsp == nil || tab == nil || tab.Preview || !isGoDocument(tab.Path) {
		return
	}
	a.startLSP()
	_ = a.lsp.OpenFile(tab.Path, tab.Editor.Text())
}

func (a *App) changeInLSPText(tab *Tab, text string) {
	if a.lsp == nil || tab == nil || !isGoDocument(tab.Path) {
		return
	}
	_ = a.lsp.ChangeFile(tab.Path, text)
}

func (a *App) saveInLSP(tab *Tab) {
	if a.lsp == nil || tab == nil || !isGoDocument(tab.Path) {
		return
	}
	_ = a.lsp.SaveFile(tab.Path)
}

func (a *App) closeInLSP(tab *Tab) {
	if a.lsp == nil || tab == nil || !isGoDocument(tab.Path) {
		return
	}
	_ = a.lsp.CloseFile(tab.Path)
}

// formatActive requests document formatting for the active tab and applies the
// result when it arrives.
//
// This is the manual (Shift+Alt+F / palette) path: the request runs on a
// background goroutine so a slow or stuck gopls cannot freeze the frame loop.
// The save path must know synchronously whether the buffer now matches the
// formatted text and uses formatActiveSync instead.
func (a *App) formatActive() {
	tab := a.requireGoTab("格式化")
	if tab == nil {
		return
	}
	if tab.Preview {
		a.status = "大文件预览为只读，不能格式化"
		return
	}
	if tab == nil || a.lsp == nil {
		return
	}
	if tab.FoldFull != "" {
		a.status = "请先展开代码折叠"
		return
	}
	if !a.lspReady() {
		if a.formatTabWithGofmt(tab) {
			a.status = "已使用 gofmt 格式化 " + tab.Name()
			return
		}
		a.status = a.lspUnavailableStatus("格式化")
		return
	}
	path, text := tab.Path, tab.Editor.Text()
	tabSize := a.settings.TabSize
	service := a.lsp
	a.status = "正在格式化…"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lspRequestTimeout)
		defer cancel()
		edits, err := service.Format(ctx, path, tabSize)
		a.post(func() {
			if err != nil {
				a.status = lspErrorStatus("格式化", err)
				return
			}
			target := a.tabByPath(path)
			if target == nil {
				a.status = "格式化完成，但文件已关闭"
				return
			}
			// Formatting edits are ranges into the text that was formatted. A
			// buffer that changed during the request must not receive them.
			if target.Editor.Text() != text {
				a.status = "文件在格式化期间已被修改，未应用格式化结果"
				return
			}
			a.applyFormatEdits(target, edits)
		})
	}()
}

// formatActiveSync formats the active tab synchronously and reports whether the
// buffer was changed.
//
// The save path uses this: it has to write the formatted text to disk in the
// same breath, so it cannot post the edits to a later frame. The timeout is
// short so Ctrl+S never hangs on gopls for long.
func (a *App) formatActiveSync() bool {
	tab := a.activeTab()
	if tab == nil || a.lsp == nil || tab.FoldFull != "" || !isGoSource(tab.Path) || tab.Preview {
		return false
	}
	if !a.lspReady() {
		// gopls is still starting (or was stopped). gofmt needs no language
		// server and keeps Format-on-Save useful from the first keystroke.
		return a.formatTabWithGofmt(tab)
	}
	text := tab.Editor.Text()
	ctx, cancel := context.WithTimeout(context.Background(), lspSaveFormatTimeout)
	defer cancel()
	edits, err := a.lsp.Format(ctx, tab.Path, a.settings.TabSize)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			// A cold gopls must not turn Ctrl+S into a two-second freeze; save
			// the current buffer and let the next save format it.
			return false
		}
		a.status = lspErrorStatus("格式化", err)
		return false
	}
	if len(edits) == 0 || tab.Editor.Text() != text {
		return false
	}
	newText := applyLSPEdits(text, edits)
	if newText == text {
		return false
	}
	a.applyFormatEdits(tab, edits)
	return true
}

// applyFormatEdits applies formatting edits to tab and keeps gopls, the problem
// list and the syntax colours in sync with the new buffer. UI goroutine only.
func (a *App) applyFormatEdits(tab *Tab, edits []lsp.TextEdit) {
	if tab == nil || tab.Editor == nil {
		return
	}
	if tab.FoldFull != "" {
		// Formatting a folded view would either reformat the fold stub or be
		// applied to the wrong text; the caller asks the user to unfold first.
		a.status = "请先展开代码折叠"
		return
	}
	text := tab.Editor.Text()
	newText := applyLSPEdits(text, edits)
	if newText == text {
		return
	}
	line, col := tab.Editor.CaretPos()
	tab.Editor.SetText(newText)
	// onEditorChange marks the tab dirty and sends the didChange for the new
	// text; a programmatic SetText does not emit a gvcode event on its own.
	a.onEditorChange(tab)
	if off, _ := tab.Editor.ConvertPos(line, col); off >= 0 {
		tab.Editor.SetCaret(off, off)
	}
	a.status = "已格式化 " + tab.Name()
}

// applyLSPEdits applies non-overlapping LSP text edits to src.
func applyLSPEdits(src string, edits []lsp.TextEdit) string {
	r := []rune(src)
	// Convert positions to rune offsets, then replace from the end so earlier
	// offsets stay valid.
	type re struct {
		start, end int
		text       string
	}
	converted := make([]re, 0, len(edits))
	for _, e := range edits {
		start := lspPositionToRuneOffset(src, e.Range.Start)
		end := lspPositionToRuneOffset(src, e.Range.End)
		if start < 0 || end < 0 || end < start || end > len(r) {
			continue
		}
		converted = append(converted, re{start: start, end: end, text: e.NewText})
	}
	sort.Slice(converted, func(i, j int) bool { return converted[i].start > converted[j].start })
	for _, e := range converted {
		r = append(r[:e.start], append([]rune(e.text), r[e.end:]...)...)
	}
	return string(r)
}

// lspPositionToRuneOffset converts a 0-based LSP position to a rune offset.
func lspPositionToRuneOffset(src string, pos lsp.Position) int {
	off, _ := lspPositionToRuneOffsetAndLine(src, pos)
	return off
}

// lspPositionToRuneOffsetAndLine is a single linear pass: the old
// strings.SplitAfter + []rune-per-line approach allocated the whole file for
// every diagnostic and every LSP edit.
func lspPositionToRuneOffsetAndLine(src string, pos lsp.Position) (int, string) {
	if pos.Line < 0 || pos.Character < 0 {
		return -1, ""
	}
	runeOffset, lineIdx, lineStart := 0, 0, 0
	for i := 0; i <= len(src); i++ {
		if i < len(src) && src[i] != '\n' {
			continue
		}
		lineText := strings.TrimSuffix(src[lineStart:i], "\r")
		if lineIdx == pos.Line {
			return runeOffset + lsp.UTF16ColumnToRune(lineText, pos.Character), lineText
		}
		runeOffset += utf8.RuneCountInString(src[lineStart:i])
		if i < len(src) {
			runeOffset++ // the newline itself is a rune
		}
		lineIdx++
		lineStart = i + 1
	}
	return -1, ""
}

// goToDefinition jumps to the primary definition of the symbol at the caret.
//
// The request is sent from a background goroutine and the jump happens in a
// posted closure, so a cold gopls cannot stall the UI for the whole request
// timeout.
func (a *App) goToDefinition() {
	tab := a.requireGoTab("转到定义")
	if tab == nil || a.lsp == nil {
		return
	}
	if !a.lspReady() {
		a.status = a.lspUnavailableStatus("转到定义")
		return
	}
	path := tab.Path
	line, col := cursorSourcePos(tab)
	service := a.lsp
	a.status = "正在转到定义…"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lspRequestTimeout)
		defer cancel()
		locs, err := service.Definition(ctx, path, line, col)
		a.post(func() {
			if err != nil {
				a.status = lspErrorStatus("转到定义", err)
				return
			}
			if len(locs) == 0 {
				a.status = "未找到定义"
				return
			}
			if len(locs) == 1 {
				a.openLocation(locs[0])
				return
			}
			// Build tags, generated code and interface implementations often
			// answer with several definitions; let the user choose instead of
			// silently jumping to the first one.
			a.openPicker(fmt.Sprintf("定义 · %d 处", len(locs)), a.referenceItems(locs))
		})
	}()
}

// openLocation opens loc's file and places the caret on the start of its range.
// UI goroutine only.
func (a *App) openLocation(loc lsp.Location) {
	target := lsp.URIToPath(loc.URI)
	if target == "" {
		a.status = "该位置不是文件"
		return
	}
	tab := a.openFile(target)
	if tab == nil {
		return
	}
	off := lspPositionToRuneOffset(tab.Editor.Text(), loc.Range.Start)
	if off < 0 {
		off = 0
	}
	tab.Editor.SetCaret(off, off)
	a.status = "跳转到 " + tab.Name()
}

// formatTabWithGofmt is the no-LSP fallback for Go formatting. go/format is
// fast enough to run inside the save path and never blocks on a subprocess.
func (a *App) formatTabWithGofmt(tab *Tab) bool {
	if tab == nil || tab.Editor == nil || tab.Preview || tab.FoldFull != "" || !isGoSource(tab.Path) {
		return false
	}
	text := tab.Editor.Text()
	out, err := format.Source([]byte(text))
	if err != nil || string(out) == text {
		return false
	}
	line, col := tab.Editor.CaretPos()
	tab.Editor.SetText(string(out))
	a.onEditorChange(tab)
	if off, _ := tab.Editor.ConvertPos(line, col); off >= 0 {
		tab.Editor.SetCaret(off, off)
	}
	return true
}
