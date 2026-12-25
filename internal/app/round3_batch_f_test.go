package app

import (
	"strings"
	"testing"
)

// TestVisibleStringsAreTranslated guards the English UI. Every string in this
// list is shown to the user, so each one needs an entry in the translation
// table: a missing entry leaves Chinese text in the English interface.
func TestVisibleStringsAreTranslated(t *testing.T) {
	setUILanguage("en")
	defer setUILanguage("zh")

	visible := []string{
		"搜索文件或命令…",
		"没有匹配的设置",
		"保存文件或按 Ctrl+Shift+Q 运行质量检测",
		"%s 尚未保存，确定要关闭吗？",
		"搜索文件、命令或设置…",
		"没有匹配结果",
		"搜索中…",
		"正在替换…",
		"工作区文件树",
		"跨文件搜索",
		"键盘快捷键",
		"关闭当前标签页",
		"没有发现问题",
		"终端 shell",
	}
	for _, s := range visible {
		got := trText(s)
		if got == s {
			t.Errorf("visible string %q has no translation", s)
			continue
		}
		if strings.ContainsAny(got, "搜索设置尚未保存确定关闭质量检测") {
			t.Errorf("visible string %q still contains Chinese after translation: %q", s, got)
		}
	}
}
