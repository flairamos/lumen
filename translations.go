package main

import "strings"

// uiLang is "zh" (default) or "en". It is process-wide because every label is
// rendered through the small set of text helpers in widgets.go.
var uiLang = "zh"

func setUILanguage(lang string) {
	if lang == "en" {
		uiLang = "en"
		return
	}
	uiLang = "zh"
}

type trPair struct{ zh, en string }

// trExact translates complete labels/format strings. Keeping the map exact
// (rather than substring replacing freely) avoids corrupting file paths, code
// snippets and search results that may legitimately contain Chinese text.
var trExact = map[string]string{
	"命令":  "Command",
	"视图":  "View",
	"工作区": "Workspace",
	"外观":  "Appearance",
	"工具":  "Tools",
	"配置":  "Config",
	"文件":  "File",
	"搜索":  "Search",
	"调试":  "Debug",
	"设置":  "Settings",
	"编辑器": "Editor",
	"问题":  "Problems",
	"终端":  "Terminal",
	"就绪":  "Ready",
	"未启动": "Not started",
	"启动中": "Starting",
	"停止中": "Stopping",
	"运行中": "Running",
	"已终止": "Terminated",
	"已暂停": "Paused",

	"命令面板":        "Command palette",
	"保存文件":        "Save file",
	"保存":          "Save",
	"关闭标签页":       "Close tab",
	"工作区文件树":      "Workspace files",
	"跨文件搜索":       "Find in files",
	"打开设置":        "Open settings",
	"键盘快捷键":       "Keyboard shortcuts",
	"工作区菜单":       "Workspace menu",
	"切换深色/浅色主题":   "Toggle dark / light theme",
	"切换到浅色主题":     "Switch to light theme",
	"切换到深色主题":     "Switch to dark theme",
	"新建文件…":       "New file…",
	"工作区文件":       "Workspace files",
	"在文件中搜索":      "Find in files",
	"保存全部":        "Save all",
	"关于 Lumen":    "About Lumen",
	"帮助":          "Help",
	"分支":          "Branches",
	"本地分支":        "Local branches",
	"远程分支":        "Remote branches",
	"刷新":          "Refresh",
	"获取":          "Fetch",
	"拉取":          "Pull",
	"推送":          "Push",
	"提交":          "Commit",
	"提交并推送":       "Commit & Push",
	"全部暂存":        "Stage all",
	"全部取消":        "Unstage all",
	"已暂存":         "Staged",
	"更改":          "Changes",
	"工作区干净，可以提交了": "Working tree clean — ready to commit",
	"主题行：一句话概括本次改动（必填）": "Subject (required)",
	"补充说明（可选）":          "Description (optional)",
	"执行中…":              "Working…",
	"问题面板":              "Problems panel",
	"Go 质量检测":           "Go quality check",
	"终端 / 底部面板":         "Terminal / bottom panel",
	"悬停信息":              "Hover info",
	"转到定义":              "Go to definition",
	"打开命令面板":            "Open command palette",
	"打开文件夹":             "Open folder",
	"打开":                "Open",

	"深色":       "Dark",
	"浅色":       "Light",
	"主题":       "Theme",
	"强调色":      "Accent",
	"字体大小":     "Font size",
	"Tab 宽度":   "Tab width",
	"显示行号":     "Line numbers",
	"自动换行":     "Word wrap",
	"保存时格式化":   "Format on save",
	"保存时质量检测":  "Quality check on save",
	"终端 shell": "Terminal shell",
	"自动探测":     "Auto detect",
	"已开启":      "On",
	"已关闭":      "Off",
	"源代码管理":    "Source control",
	"最近工作区":    "Recent workspaces",
	"暂无最近工作区":  "No recent workspaces",
	"打开文件夹…":   "Open folder…",
	"浏览文件夹…":   "Browse folder…",
	"切换工作区…":   "Switch workspace…",
	"关闭工作区":    "Close workspace",
	"关闭当前工作区":  "Close current workspace",

	"搜索文件":              "Search files",
	"搜索文件、命令或跳转…":       "Search files, commands or go to…",
	"输入文件夹路径…":          "Folder path…",
	"输入路径回车打开 · Esc 关闭": "Enter a path and press Enter · Esc closes",
	"输入关键词开始搜索":         "Type a query to search",
	"在所有文件中搜索…":         "Search all files…",
	"没有发现问题":            "No problems found",

	"按 F5 启动调试 / F9 切换断点": "F5 starts debugging / F9 toggles breakpoints",
	"继续 F5":               "Continue F5",
	"暂停":                  "Pause",
	"步过 F10":              "Step over F10",
	"步入 F11":              "Step into F11",
	"步出 ⇧F11":             "Step out ⇧F11",
	"停止 ⇧F5":              "Stop ⇧F5",
	"已暂停（断点）":             "Paused (breakpoint)",
	"已暂停（单步）":             "Paused (step)",
	"已暂停（入口）":             "Paused (entry)",
	"已暂停（异常）":             "Paused (exception)",
	"已暂停（暂停）":             "Paused (user pause)",
	"已暂停（":                "Paused (",
	"没有可调试的文件":            "No file to debug",

	"↑↓ 选择":                 "↑↓ select",
	"Enter 执行":              "Enter runs",
	"Esc 关闭":                "Esc closes",
	"Enter 打开首个结果 · Esc 关闭": "Enter opens the first result · Esc closes",
	"Enter 运行 · ↑↓ 历史 · Ctrl+C 中断 · PgUp/PgDn 回滚": "Enter runs · ↑↓ history · Ctrl+C interrupts · PgUp/PgDn scrolls",
	"Enter 发送 · ↑↓ 历史 · Ctrl+C 中断 · PgUp/PgDn 回滚": "Enter sends · ↑↓ history · Ctrl+C interrupts · PgUp/PgDn scrolls",
	"Enter 发送": "Enter sends",
	"· 自动同步":   "· auto sync",
	"悬停":       "Hover",
	"语言":       "Language",
	"中文":       "Chinese",
	"English":  "English",

	"gopls: 就绪":            "gopls: ready",
	"gopls: 未启动":           "gopls: not started",
	"gopls: 启动中…":          "gopls: starting…",
	"gopls: 已停止":           "gopls: stopped",
	"启动失败":                 "Start failed",
	"停止后显示变量":              "Variables appear when paused",
	"settings.json · 自动同步": "settings.json · auto sync",
	"自动同步":                 "auto sync",
	"无打开的文件":               "No file open",
	"未打开工作区":               "No workspace",

	// Status / problem messages.
	"未检测到 Git 仓库":         "No Git repository found",
	"工作区干净":               "Working tree clean",
	"个更改":                 " changes",
	"折叠代码块":               "Fold block",
	"展开所有代码折叠":            "Unfold all",
	"已折叠代码块":              "Block folded",
	"已展开代码块":              "Block unfolded",
	"已展开所有代码折叠":           "All folds expanded",
	"请先展开代码折叠":            "Unfold blocks first",
	"质量检测中…":              "Quality check running…",
	"质量检测通过":              "Quality check passed",
	"没有悬停信息":              "No hover information",
	"未找到定义":               "Definition not found",
	"settings.json 已重新加载": "settings.json reloaded",
	"文件已在外部修改，已重新加载":      "File changed on disk — reloaded",
	"有未保存的文件，请先保存":        "There are unsaved files — save them first",
	"终端: ConPTY 接入中":      "Terminal: ConPTY starting",
	"搜索失败: ":              "Search failed: ",
	"保存失败: ":              "Save failed: ",
	"格式化失败: ":             "Format failed: ",
	"质量检测: ":              "Quality check: ",
	"调试: ":                "Debug: ",
	"调试启动失败: ":            "Failed to start debugger: ",
	"不是文件夹: ":             "Not a folder: ",
	"已打开 ":                "Opened ",
	"已保存 ":                "Saved ",
	"已格式化 ":               "Formatted ",
	"已打开工作区 ":             "Workspace opened: ",
	"运行测试 ":               "Running test ",
	"运行 ":                 "Running ",
	"启动调试 ":               "Starting debug ",
	"断点 ":                 "Breakpoint ",
	"移除断点 ":               "Removed breakpoint ",
	"跳转到 ":                "Jumped to ",
	"个问题":                 " problems",
	"个结果":                 " results",

	// Terminal status and hints.
	"输入命令后回车运行…":                 "Type a command and press Enter…",
	"lumen terminal · 输入命令后回车运行": "lumen terminal · type a command and press Enter",
	"退出码 %d":        "exit code %d",
	"退出码 0":         "exit code 0",
	"[进程已退出，代码 %d]": "[process exited with code %d]",
	"[进程已退出]":       "[process exited]",
	"[终端已终止]":       "[terminal terminated]",
	"[终端启动失败] ":     "[terminal failed to start] ",
	"关闭浮层":          "Close overlay",

	// Welcome screen.
	"一束光被整形之后，只需要照亮正在发生的那一处。": "Shaped light only needs to illuminate what is happening right now.",
}

// trPrefix handles composed status strings ("已打开 app.go") and formatted
// formats whose prefix is always UI text.
var trPrefix = []trPair{
	{"gopls: 启动失败: ", "gopls: failed to start: "},
	{"启动失败: ", "Start failed: "},
	{"空格 ", "Spaces "},
	{"已退出（code ", "Exited (code "},
	{"已暂停（", "Paused ("},
	{"已打开工作区 ", "Workspace opened: "},
	{"质量检测: ", "Quality check: "},
	{"调试启动失败: ", "Failed to start debugger: "},
	{"启动调试 ", "Starting debug "},
	{"运行测试 ", "Running test "},
	{"移除断点 ", "Removed breakpoint "},
	{"断点 ", "Breakpoint "},
	{"跳转到 ", "Jumped to "},
	{"已新建 ", "Created "},
	{"已打开 ", "Opened "},
	{"已保存 ", "Saved "},
	{"已格式化 ", "Formatted "},
	{"格式化失败: ", "Format failed: "},
	{"保存失败: ", "Save failed: "},
	{"搜索失败: ", "Search failed: "},
	{"不是文件夹: ", "Not a folder: "},
}

// trText translates an exact UI label or a composed status message.
func trText(s string) string {
	if uiLang != "en" || s == "" {
		return s
	}
	if v, ok := trExact[s]; ok {
		return v
	}
	if strings.HasPrefix(s, "已退出（code ") && strings.HasSuffix(s, "）") {
		return "Exited (code " + strings.TrimSuffix(strings.TrimPrefix(s, "已退出（code "), "）") + ")"
	}
	for _, p := range trPrefix {
		if strings.HasPrefix(s, p.zh) {
			return trSuffix(p.en + s[len(p.zh):])
		}
	}
	return trSuffix(s)
}

func trSuffix(s string) string {
	if strings.HasSuffix(s, "个问题") {
		return strings.TrimSuffix(s, "个问题") + " problems"
	}
	if strings.HasSuffix(s, "个结果") {
		return strings.TrimSuffix(s, "个结果") + " results"
	}
	if strings.HasSuffix(s, "个文件") {
		return strings.TrimSuffix(s, "个文件") + " files"
	}
	if strings.HasSuffix(s, "个更改") {
		return strings.TrimSuffix(s, "个更改") + " changes"
	}
	return s
}
