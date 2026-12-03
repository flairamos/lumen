package app

import (
	"fmt"
	"go/token"
	"strings"

	"github.com/oligo/gvcode"
)

// declarationExtraction describes one edit that extracts the selected
// expression into a local declaration immediately above its line.
type declarationExtraction struct {
	LineStart int
	SelStart  int
	SelEnd    int
	Insert    string
	Prefix    string
	Name      string
}

// buildExtraction prepares the edit. declaration is "var" or "const". The
// returned Insert is the new declaration line (including indentation and
// trailing newline); Prefix is the text between the start of the line and the
// selection, and Name is what the selected expression becomes. Applying one
// replacement from LineStart to SelEnd to Insert+Prefix+Name keeps the
// operation a single undo step.
func buildExtraction(text string, start, end int, name, declaration string) (declarationExtraction, error) {
	runes := []rune(text)
	if start < 0 {
		start = 0
	}
	if end > len(runes) {
		end = len(runes)
	}
	if start > end {
		start, end = end, start
	}
	if start == end {
		return declarationExtraction{}, fmt.Errorf("请先选中要提取的表达式")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return declarationExtraction{}, fmt.Errorf("名称不能为空")
	}
	if !token.IsIdentifier(name) || name == "_" {
		return declarationExtraction{}, fmt.Errorf("不是可用的 Go 名称: %s", name)
	}
	expr := strings.TrimSpace(string(runes[start:end]))
	if expr == "" {
		return declarationExtraction{}, fmt.Errorf("选中的内容是空白")
	}
	lineStart := start
	for lineStart > 0 && runes[lineStart-1] != '\n' {
		lineStart--
	}
	indentEnd := lineStart
	for indentEnd < len(runes) && (runes[indentEnd] == ' ' || runes[indentEnd] == '\t') {
		indentEnd++
	}
	indent := string(runes[lineStart:indentEnd])
	value := expr
	if strings.Contains(expr, "\n") {
		// A raw multiline expression is not automatically a single Go
		// expression; wrapping it in parentheses preserves the common case and
		// makes syntax errors obvious instead of producing a broken
		// declaration.
		value = "(\n" + indent + "\t" + strings.ReplaceAll(expr, "\n", "\n"+indent+"\t") + "\n" + indent + ")"
	}
	line := indent + name + " := " + value + "\n"
	if declaration == "const" {
		line = indent + "const " + name + " = " + value + "\n"
	}
	return declarationExtraction{
		LineStart: lineStart,
		SelStart:  start,
		SelEnd:    end,
		Insert:    line,
		Prefix:    string(runes[lineStart:start]),
		Name:      name,
	}, nil
}

// buildVariableExtraction is the variable-specific wrapper used by tests and
// the UI.
func buildVariableExtraction(text string, start, end int, name string) (declarationExtraction, error) {
	return buildExtraction(text, start, end, name, "var")
}

// buildConstExtraction is the constant-specific wrapper.
func buildConstExtraction(text string, start, end int, name string) (declarationExtraction, error) {
	return buildExtraction(text, start, end, name, "const")
}

// extractVariablePrompt asks for a name and extracts the active selection into
// a local variable.
func (a *App) extractVariablePrompt() {
	a.extractDeclarationPrompt("var")
}

// extractConstantPrompt asks for a name and extracts the active selection into
// a local constant.
func (a *App) extractConstantPrompt() {
	a.extractDeclarationPrompt("const")
}

// extractDeclarationPrompt applies either extraction. The edit goes through the
// editor buffer so it is one undo step and marks the tab dirty through the
// normal changed-text path.
func (a *App) extractDeclarationPrompt(kind string) {
	tab := a.activeTab()
	if tab == nil {
		a.status = "没有可编辑的文件"
		return
	}
	if !isGoSource(tab.Path) {
		a.status = "重构仅支持 Go 文件"
		return
	}
	if tab.Editor.Mode() == gvcode.ModeReadOnly {
		a.status = "当前文件为只读"
		return
	}
	start, end := tab.Editor.Selection()
	if start == end {
		a.status = "请先选中要提取的表达式"
		return
	}
	// The prompt is modal but the buffer can still change through a queued LSP
	// format, undo, auto-import, or a tab switch. Validate the snapshot before
	// applying old rune offsets so we never rewrite unrelated code.
	snapshot := tab.Editor.Text()
	title, hint, noun, build := "提取变量", "变量名", "变量", buildVariableExtraction
	if kind == "const" {
		title, hint, noun, build = "提取常量", "常量名", "常量", buildConstExtraction
	}
	a.openGitPrompt(title, hint, "value", func(name string) {
		if tab.Editor.Text() != snapshot {
			a.status = "文件已变更，请重新选择表达式后再提取"
			return
		}
		ex, err := build(tab.Editor.Text(), start, end, name)
		if err != nil {
			a.status = title + "失败: " + err.Error()
			return
		}
		replacement := ex.Insert + ex.Prefix + ex.Name
		tab.Editor.ReplaceAll([]gvcode.TextRange{{Start: ex.LineStart, End: ex.SelEnd}}, replacement)
		caret := ex.LineStart + len([]rune(ex.Insert+ex.Prefix+ex.Name))
		tab.Editor.SetCaret(caret, caret)
		a.onEditorChange(tab)
		a.status = "已提取" + noun + " " + ex.Name
	})
}
