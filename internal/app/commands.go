package app

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
)

// Command is the unit of the palette, keymap, menus and the future extension
// API. IDs are stable strings; labels may be translated at render time.
type Command struct {
	ID       string
	Label    string
	Category string
	Keys     []string // default chords, e.g. "Ctrl+S", "Shift+F3"
	Run      func()
}

type commandRegistry struct {
	order []string
	byID  map[string]Command
}

func newCommandRegistry() *commandRegistry {
	return &commandRegistry{byID: map[string]Command{}}
}

var errCommandExists = errors.New("command already registered")

func (r *commandRegistry) add(cmd Command) error {
	if cmd.ID == "" {
		return errors.New("command id is empty")
	}
	if _, ok := r.byID[cmd.ID]; ok {
		return errCommandExists
	}
	r.byID[cmd.ID] = cmd
	r.order = append(r.order, cmd.ID)
	return nil
}

func (r *commandRegistry) get(id string) (Command, bool) {
	cmd, ok := r.byID[id]
	return cmd, ok
}

func (r *commandRegistry) list() []Command {
	out := make([]Command, 0, len(r.order))
	for _, id := range r.order {
		if cmd, ok := r.byID[id]; ok {
			out = append(out, cmd)
		}
	}
	return out
}

// RegisterCommand adds a command to the Lumen command surface. Extensions and
// plugins use this entry point; duplicate IDs are rejected.
func (a *App) RegisterCommand(cmd Command) error {
	if a.cmds == nil {
		a.cmds = newCommandRegistry()
	}
	if err := a.cmds.add(cmd); err != nil {
		return err
	}
	a.rebuildKeymap()
	return nil
}

// ExecuteCommand runs a command by ID. It returns false when the ID is unknown.
func (a *App) ExecuteCommand(id string) bool {
	if a.cmds == nil {
		return false
	}
	cmd, ok := a.cmds.get(id)
	if !ok || cmd.Run == nil {
		return false
	}
	a.showPalette = false
	cmd.Run()
	// The palette input kept the focus when it closed, so the editor neither
	// drew its caret nor received any key. Give the focus back unless the
	// command opened something that wants it.
	a.restoreFocusAfterOverlay()
	return true
}

// restoreFocusAfterOverlay gives the keyboard back to the editor when no
// overlay is open any more. A command that opened a card keeps its own focus.
func (a *App) restoreFocusAfterOverlay() {
	if a.anyOverlay() || a.showImportPopup || a.showLogoMenu {
		return
	}
	a.focusEditor()
}

func (a *App) commandList() []Command {
	if a.cmds == nil {
		return nil
	}
	return a.cmds.list()
}

// --- key chords -----------------------------------------------------------

type keyChord struct {
	name key.Name
	mods key.Modifiers
	text string
}

func (c keyChord) filters() []event.Filter {
	names := []key.Name{c.name}
	if c.name == key.NameEnter {
		// Windows reports Enter as either the Return or Enter key name.
		names = []key.Name{key.NameReturn, key.NameEnter}
	}
	if c.mods.Contain(key.ModShift) {
		if shifted, ok := shiftedPunctuation[c.name]; ok {
			names = append(names, shifted)
		}
	}
	out := make([]event.Filter, 0, len(names))
	for _, name := range names {
		out = append(out, key.Filter{Name: name, Required: c.mods})
	}
	return out
}

// shiftedPunctuation maps a base key to the character a US layout reports when
// Shift is held. Gio names keys by their shifted character, so Ctrl+Shift+[
// arrives as "{" and must still match the bracket binding.
var shiftedPunctuation = map[key.Name]key.Name{
	"[": "{", "]": "}", "\\": "|", ";": ":", "'": "\"", ",": "<", ".": ">",
	"/": "?", "`": "~", "-": "_", "=": "+",
	"1": "!", "2": "@", "3": "#", "4": "$", "5": "%", "6": "^", "7": "&",
	"8": "*", "9": "(", "0": ")",
}

var unshiftedPunctuation = func() map[key.Name]key.Name {
	out := make(map[key.Name]key.Name, len(shiftedPunctuation))
	for base, shifted := range shiftedPunctuation {
		out[shifted] = base
	}
	return out
}()

func parseKeyChord(s string) (keyChord, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return keyChord{}, false
	}
	plusKey := false
	if strings.HasSuffix(s, "++") {
		// A literal plus key is written Ctrl++; a plain Split would produce an
		// empty final part and reject it.
		plusKey = true
		s = strings.TrimSuffix(s, "+")
	}
	parts := strings.Split(s, "+")
	var mods key.Modifiers
	namePart := ""
	for i, raw := range parts {
		part := strings.TrimSpace(raw)
		if part == "" {
			continue
		}
		if i == len(parts)-1 {
			namePart = part
			continue
		}
		switch strings.ToLower(part) {
		case "ctrl", "control":
			mods |= key.ModCtrl
		case "cmd", "command":
			mods |= key.ModCommand
		case "mod", "cmdorctrl":
			mods |= key.ModShortcut
		case "alt", "option", "opt":
			mods |= key.ModAlt
		case "shift":
			mods |= key.ModShift
		case "super", "win", "meta":
			mods |= key.ModSuper
		default:
			return keyChord{}, false
		}
	}
	if plusKey {
		namePart = "+"
	}
	if namePart == "" || isModifierToken(namePart) {
		return keyChord{}, false
	}
	name, ok := normalizeKeyName(namePart)
	if !ok {
		return keyChord{}, false
	}
	return keyChord{name: name, mods: mods, text: modifiersText(mods) + displayKeyName(name)}, true
}

func isModifierToken(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "ctrl", "control", "cmd", "command", "mod", "cmdorctrl",
		"alt", "option", "opt", "shift", "super", "win", "meta":
		return true
	}
	return false
}

func normalizeKeyName(s string) (key.Name, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "esc", "escape":
		return key.NameEscape, true
	case "enter", "return":
		return key.NameEnter, true
	case "up", "uparrow":
		return key.NameUpArrow, true
	case "down", "downarrow":
		return key.NameDownArrow, true
	case "left", "leftarrow":
		return key.NameLeftArrow, true
	case "right", "rightarrow":
		return key.NameRightArrow, true
	case "space":
		return key.NameSpace, true
	case "tab":
		return key.NameTab, true
	case "backspace":
		return key.NameDeleteBackward, true
	case "delete", "del":
		return key.NameDeleteForward, true
	case "home":
		return key.NameHome, true
	case "end":
		return key.NameEnd, true
	case "pageup", "pgup":
		return key.NamePageUp, true
	case "pagedown", "pgdn":
		return key.NamePageDown, true
	case "insert", "ins":
		return key.Name("Insert"), true
	case "plus":
		return "+", true
	}
	if len(s) == 1 {
		return key.Name(strings.ToUpper(s)), true
	}
	upper := strings.ToUpper(strings.TrimSpace(s))
	if len(upper) >= 2 && upper[0] == 'F' {
		digits := true
		for i := 1; i < len(upper); i++ {
			if upper[i] < '0' || upper[i] > '9' {
				digits = false
				break
			}
		}
		if digits {
			return key.Name(upper), true
		}
	}
	return "", false
}

func displayKeyName(name key.Name) string {
	switch name {
	case key.NameReturn, key.NameEnter:
		return "Enter"
	case key.NameEscape:
		return "Esc"
	case key.NameUpArrow:
		return "Up"
	case key.NameDownArrow:
		return "Down"
	case key.NameLeftArrow:
		return "Left"
	case key.NameRightArrow:
		return "Right"
	}
	return string(name)
}

func modifiersText(mods key.Modifiers) string {
	var parts []string
	if mods.Contain(key.ModCtrl) {
		parts = append(parts, "Ctrl")
	}
	if mods.Contain(key.ModCommand) {
		parts = append(parts, "Cmd")
	}
	if mods.Contain(key.ModAlt) {
		parts = append(parts, "Alt")
	}
	if mods.Contain(key.ModShift) {
		parts = append(parts, "Shift")
	}
	if mods.Contain(key.ModSuper) {
		parts = append(parts, "Super")
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "+") + "+"
}

// eventChordCandidates returns the canonical chord for an event plus a
// punctuation fallback when the platform reports the shifted character.
func eventChordCandidates(ke key.Event) []string {
	mods := modifiersText(ke.Modifiers)
	primary := mods + displayKeyName(ke.Name)
	out := []string{primary}
	if ke.Modifiers.Contain(key.ModShift) {
		if base, ok := unshiftedPunctuation[ke.Name]; ok {
			out = append(out, mods+displayKeyName(base))
		}
	}
	return out
}

// --- app keymap -----------------------------------------------------------

// keyConflict records a user binding that was refused because another command
// already owns the chord.
type keyConflict struct {
	Command string
	Chord   string
	Owner   string
}

// resolvedKeymap is the outcome of the command registry and the user's
// overrides.
type resolvedKeymap struct {
	filters    []event.Filter
	filtersEsc []event.Filter
	// filtersNoF holds every chord except the function keys. The terminal
	// claims the F keys itself (F1-F12 are meaningful to a shell), so the
	// global shortcuts step aside while a terminal pane has the focus.
	filtersNoF []event.Filter
	byKey      map[string]string
}

// isFunctionKey reports whether a key name is an F key (F1 ... F24).
func isFunctionKey(name key.Name) bool {
	s := string(name)
	if len(s) < 2 || (s[0] != 'F' && s[0] != 'f') {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (a *App) rebuildKeymap() {
	a.keyConflicts = a.keyConflicts[:0]
	byKey := map[string]string{}
	chords := map[string]keyChord{}

	add := func(id, text string) {
		chord, ok := parseKeyChord(text)
		if !ok {
			return
		}
		byKey[chord.text] = id
		chords[chord.text] = chord
	}
	removeCommand := func(id string) {
		for text, owner := range byKey {
			if owner == id {
				delete(byKey, text)
				delete(chords, text)
			}
		}
	}

	for _, cmd := range a.commandList() {
		for _, text := range cmd.Keys {
			add(cmd.ID, text)
		}
	}
	overrideIDs := make([]string, 0, len(a.settings.Keybindings))
	for id := range a.settings.Keybindings {
		overrideIDs = append(overrideIDs, id)
	}
	sort.Strings(overrideIDs)
	for _, id := range overrideIDs {
		text := a.settings.Keybindings[id]
		if strings.TrimSpace(text) == "" {
			removeCommand(id)
			continue
		}
		chord, ok := parseKeyChord(text)
		if !ok {
			continue
		}
		removeCommand(id)
		if owner, taken := byKey[chord.text]; taken && owner != id {
			// Another command already owns this chord. Keeping the original
			// owner is safer than silently taking the shortcut away from it,
			// and the clash is reported instead of passing unnoticed.
			a.keyConflicts = append(a.keyConflicts, keyConflict{
				Command: id, Chord: chord.text, Owner: owner,
			})
			continue
		}
		byKey[chord.text] = id
		chords[chord.text] = chord
	}
	a.keyConflictCount = len(a.keyConflicts)

	// Alt+Enter opens the import popup and needs the layout context, so it is
	// dispatched specially rather than through a Command.Run closure.
	altEnter := parseMustChord("Alt+Enter")
	filters := make([]event.Filter, 0, len(chords)+2)
	filtersNoF := make([]event.Filter, 0, len(chords)+2)
	for _, chord := range chords {
		cf := chord.filters()
		filters = append(filters, cf...)
		if isFunctionKey(chord.name) {
			// The terminal owns the function keys while it has the focus.
			continue
		}
		filtersNoF = append(filtersNoF, cf...)
	}
	filters = append(filters, altEnter.filters()...)
	filtersNoF = append(filtersNoF, altEnter.filters()...)
	filtersEsc := append(append([]event.Filter{}, filters...), key.Filter{Name: key.NameEscape})
	a.keymap = resolvedKeymap{
		filters:    filters,
		filtersEsc: filtersEsc,
		filtersNoF: filtersNoF,
		byKey:      byKey,
	}
	// The shortcut groups follow the keymap.
	a.keyHelpCache = nil
}

func parseMustChord(s string) keyChord {
	if chord, ok := parseKeyChord(s); ok {
		return chord
	}
	return keyChord{name: key.NameEnter, mods: key.ModAlt, text: "Alt+Enter"}
}

func (a *App) effectiveKeys(id string) []string {
	if a.keymap.byKey == nil {
		return nil
	}
	var out []string
	for text, owner := range a.keymap.byKey {
		if owner == id {
			out = append(out, text)
		}
	}
	sort.Strings(out)
	return out
}

func (a *App) keyHelpGroups() []keyHelpGroup {
	// The groups only change with the keymap, so they are cached: the panel
	// rebuilt ~150 commands and sorted the whole keymap for every frame.
	if a.keyHelpCache != nil {
		return a.keyHelpCache
	}
	order := []string{"文件", "编辑", "转到", "视图", "Go", "Git", "工作区", "外观", "工具", "调试", "帮助"}
	grouped := map[string][]keyHelpRow{}
	for _, cmd := range a.commandList() {
		keys := a.effectiveKeys(cmd.ID)
		label := strings.Join(keys, " / ")
		if label == "" {
			label = "未绑定"
		}
		grouped[cmd.Category] = append(grouped[cmd.Category], keyHelpRow{
			ID: cmd.ID, Label: cmd.Label, Keys: label,
		})
	}
	out := make([]keyHelpGroup, 0, len(order)+1)
	for _, category := range order {
		rows := grouped[category]
		if len(rows) == 0 {
			continue
		}
		out = append(out, keyHelpGroup{Title: category, Rows: rows})
		delete(grouped, category)
	}
	// Categories added by extensions still show up, in registration order.
	var extras []string
	for category := range grouped {
		extras = append(extras, category)
	}
	sort.Strings(extras)
	for _, category := range extras {
		if rows := grouped[category]; len(rows) > 0 {
			out = append(out, keyHelpGroup{Title: category, Rows: rows})
		}
	}
	out = append(out, keyHelpGroup{Title: "其它", Rows: []keyHelpRow{
		{Label: "关闭浮层 / 取消", Keys: "Esc"},
		{Label: "命令面板选择 / 执行", Keys: "↑ ↓ / Enter"},
		{Label: "光标处导入提示", Keys: "Alt+Enter"},
	}})
	a.keyHelpCache = out
	return out
}

// --- built-in commands ----------------------------------------------------

func (a *App) initCommands() {
	a.cmds = newCommandRegistry()
	for _, cmd := range a.builtinCommands() {
		_ = a.cmds.add(cmd)
	}
	a.rebuildKeymap()
}

func (a *App) builtinCommands() []Command {
	return []Command{
		{ID: "file.new", Label: "新建文件…", Category: "文件", Run: a.newFile},
		{ID: "file.open", Label: "打开文件…", Category: "文件", Keys: []string{"Ctrl+O"}, Run: a.pickFileAsync},
		{ID: "file.save", Label: "保存文件", Category: "文件", Keys: []string{"Ctrl+S"}, Run: a.saveActive},
		{ID: "file.saveAll", Label: "保存全部", Category: "文件", Keys: []string{"Ctrl+Alt+S"}, Run: a.saveAll},
		{ID: "file.reload", Label: "从磁盘重新加载", Category: "文件", Run: a.reloadActive},
		{ID: "file.recoverDrafts", Label: "恢复未保存的草稿…", Category: "文件", Run: a.recoverDrafts},
		{ID: "file.discardDrafts", Label: "丢弃未保存的草稿", Category: "文件", Run: a.discardDrafts},
		{ID: "editor.closeTab", Label: "关闭当前标签页", Category: "文件", Keys: []string{"Ctrl+W"}, Run: a.closeActiveTab},
		{ID: "editor.reveal", Label: "在资源管理器中显示", Category: "文件", Run: func() {
			if tab := a.activeTab(); tab != nil {
				a.revealPathInExplorer(tab.Path)
			}
		}},
		{ID: "tab.moveLeft", Label: "向左移动标签页", Category: "视图", Keys: []string{"Ctrl+Shift+PageUp"}, Run: func() { a.moveActiveTab(-1) }},
		{ID: "tab.moveRight", Label: "向右移动标签页", Category: "视图", Keys: []string{"Ctrl+Shift+PageDown"}, Run: func() { a.moveActiveTab(1) }},
		{ID: "edit.extractVariable", Label: "提取变量…", Category: "编辑", Keys: []string{"Ctrl+Alt+V"}, Run: a.extractVariablePrompt},
		{ID: "edit.extractConstant", Label: "提取常量…", Category: "编辑", Keys: []string{"Ctrl+Alt+C"}, Run: a.extractConstantPrompt},
		{ID: "editor.format", Label: "格式化文档", Category: "编辑", Keys: []string{"Alt+Shift+F"}, Run: a.formatActive},
		{ID: "editor.fold", Label: "折叠代码块", Category: "视图", Keys: []string{"Ctrl+Shift+["}, Run: a.foldAtCaret},
		{ID: "editor.unfold", Label: "展开所有代码折叠", Category: "视图", Keys: []string{"Ctrl+Shift+]"}, Run: a.unfoldAllFolds},
		{ID: "editor.rename", Label: "重命名符号", Category: "编辑", Keys: []string{"F2"}, Run: a.openRename},
		{ID: "editor.codeActions", Label: "代码操作（Quick Fix）", Category: "编辑", Keys: []string{"Ctrl+."}, Run: a.openCodeActions},
		{ID: "editor.signature", Label: "函数签名帮助", Category: "编辑", Keys: []string{"Ctrl+Shift+Space"}, Run: a.requestSignatureHelp},
		{ID: "find.open", Label: "在文件中查找", Category: "编辑", Keys: []string{"Ctrl+F"}, Run: func() { a.openFind(false) }},
		{ID: "find.replace", Label: "在文件中替换", Category: "编辑", Keys: []string{"Ctrl+H"}, Run: a.openReplace},
		{ID: "find.replaceWorkspace", Label: "跨文件替换…", Category: "编辑", Keys: []string{"Ctrl+Shift+H"}, Run: a.openWorkspaceReplace},
		{ID: "find.gotoLine", Label: "转到行", Category: "编辑", Keys: []string{"Ctrl+G"}, Run: func() { a.openFind(true) }},
		{ID: "find.next", Label: "下一个查找结果", Category: "编辑", Keys: []string{"F3"}, Run: func() { a.findNext(1) }},
		{ID: "find.prev", Label: "上一个查找结果", Category: "编辑", Keys: []string{"Shift+F3"}, Run: func() { a.findNext(-1) }},
		{ID: "problem.next", Label: "下一个问题", Category: "转到", Keys: []string{"F8"}, Run: func() { a.gotoProblem(1) }},
		{ID: "problem.prev", Label: "上一个问题", Category: "转到", Keys: []string{"Shift+F8"}, Run: func() { a.gotoProblem(-1) }},

		{ID: "view.palette", Label: "命令面板", Category: "视图", Keys: []string{"F1", "Ctrl+P", "Ctrl+Shift+P"}, Run: a.openPalette},
		{ID: "view.explorer", Label: "工作区文件树", Category: "视图", Keys: []string{"Ctrl+Shift+E"}, Run: a.commandExplorer},
		{ID: "view.search", Label: "跨文件搜索", Category: "视图", Keys: []string{"Ctrl+Shift+F"}, Run: a.commandSearch},
		{ID: "view.settings", Label: "打开设置", Category: "视图", Keys: []string{"Ctrl+,"}, Run: a.openSettingsPanel},
		{ID: "view.keys", Label: "键盘快捷键", Category: "视图", Keys: []string{"Ctrl+Alt+K"}, Run: a.openKeysPanel},
		{ID: "view.problems", Label: "问题面板", Category: "视图", Keys: []string{"Ctrl+J", "Ctrl+Shift+J"}, Run: func() { a.togglePanel(0) }},
		{ID: "view.terminal", Label: "终端", Category: "视图", Keys: []string{"Ctrl+`"}, Run: a.commandTerminal},
		{ID: "view.split", Label: "拆分编辑器", Category: "视图", Run: func() { a.splitEditor(false) }},
		{ID: "view.splitDown", Label: "向下拆分编辑器", Category: "视图", Run: func() { a.splitEditor(true) }},
		{ID: "view.splitClose", Label: "关闭分屏", Category: "视图", Run: func() {
			a.ensureGroups()
			a.closeGroup(len(a.groups) - 1)
		}},
		{ID: "go.run", Label: "运行当前包", Category: "Go", Keys: []string{"Ctrl+F5"}, Run: a.runCurrentPackage},
		{ID: "go.test", Label: "测试当前包", Category: "Go", Keys: []string{"Ctrl+Shift+F5"}, Run: a.testCurrentPackage},
		{ID: "go.testAll", Label: "测试全部包", Category: "Go", Run: a.testWorkspace},
		{ID: "go.testStop", Label: "停止测试", Category: "Go", Run: a.stopGoTests},
		{ID: "go.build", Label: "构建全部包", Category: "Go", Keys: []string{"Ctrl+Shift+B"}, Run: a.buildWorkspace},
		{ID: "go.generate", Label: "执行 go generate", Category: "Go", Run: a.generateWorkspace},
		{ID: "go.modTidy", Label: "整理 go.mod（go mod tidy）", Category: "Go", Run: a.tidyModule},
		{ID: "go.restartLSP", Label: "重启 gopls 语言服务器", Category: "Go", Run: a.restartLSP},

		{ID: "git.history.workspace", Label: "Git: 查看仓库历史", Category: "Git", Run: func() { a.openGitHistory("") }},
		{ID: "git.history.file", Label: "Git: 查看当前文件历史", Category: "Git", Run: func() {
			if tab := a.activeTab(); tab != nil {
				a.openGitHistory(tab.Path)
			} else {
				a.status = "没有打开的文件"
			}
		}},
		{ID: "git.blame.open", Label: "Git: 打开当前行提交", Category: "Git", Run: func() {
			if hash := a.blameHashAtCaret(); hash != "" {
				a.openCommitDiff(hash, a.gitBlame.Summary)
			} else {
				a.status = "当前行没有 blame 信息"
			}
		}},
		{ID: "git.blame.copy", Label: "Git: 复制当前行提交哈希", Category: "Git", Run: func() {
			if hash := a.blameHashAtCaret(); hash != "" {
				a.clipboardText = hash
				a.status = "已复制提交哈希 " + hash[:min(8, len(hash))]
			} else {
				a.status = "当前行没有 blame 信息"
			}
		}},
		{ID: "git.fetch", Label: "Git: 获取", Category: "Git", Run: a.gitFetch},
		{ID: "git.pull", Label: "Git: 拉取", Category: "Git", Run: a.gitPull},
		{ID: "git.push", Label: "Git: 推送", Category: "Git", Run: a.gitPush},
		{ID: "git.branch.create", Label: "Git: 新建分支…", Category: "Git", Run: a.openGitNewBranch},
		{ID: "git.branch.switch", Label: "Git: 切换分支…", Category: "Git", Run: func() { a.pickGitBranch("switch") }},
		{ID: "git.branch.delete", Label: "Git: 删除分支…", Category: "Git", Run: func() { a.pickGitBranch("delete") }},
		{ID: "git.merge", Label: "Git: 合并分支…", Category: "Git", Run: func() { a.pickGitBranch("merge") }},
		{ID: "git.mergeEditor", Label: "Git: 打开冲突合并编辑器", Category: "Git", Run: a.openMergeEditorForActive},
		{ID: "git.ignoreSettings", Label: "Git: 忽略工作区 settings.json", Category: "Git", Run: a.ignoreWorkspaceSettings},
		{ID: "git.discardAll", Label: "Git: 放弃全部已跟踪更改", Category: "Git", Run: a.gitDiscardAll},
		{ID: "git.stash.push", Label: "Git: 贮藏当前更改", Category: "Git", Run: a.gitStashPush},
		{ID: "git.stash.pop", Label: "Git: 恢复最近的贮藏", Category: "Git", Run: a.gitStashPopLatest},
		{ID: "git.stash.panel", Label: "Git: 打开贮藏面板", Category: "Git", Run: a.openGitStash},
		{ID: "git.sequencer.continue", Label: "Git: 继续拣选/回退/合并", Category: "Git", Run: func() { a.gitSequencerContinue() }},
		{ID: "git.sequencer.abort", Label: "Git: 中止拣选/回退/合并", Category: "Git", Run: func() { a.gitSequencerAbort() }},
		{ID: "git.blame.file", Label: "Git: 查看当前文件 Blame", Category: "Git", Run: func() {
			if tab := a.activeTab(); tab != nil {
				a.openGitBlame(tab.Path)
			} else {
				a.status = "没有打开的文件"
			}
		}},
		{ID: "git.tag.create", Label: "Git: 新建标签…", Category: "Git", Run: func() { a.openGitCreateTagAt("") }},
		{ID: "git.tag.delete", Label: "Git: 删除标签…", Category: "Git", Run: a.pickGitDeleteTag},
		{ID: "git.reset", Label: "Git: 重置当前分支…", Category: "Git", Run: a.paletteGitReset},
		{ID: "git.revert", Label: "Git: 回退提交…", Category: "Git", Run: a.paletteGitRevert},
		{ID: "git.cherryPick", Label: "Git: 拣选提交…", Category: "Git", Run: a.paletteGitCherryPick},
		{ID: "git.remote.manage", Label: "Git: 管理远端…", Category: "Git", Run: a.openGitRemoteManager},
		{ID: "git.pull.rebase", Label: "Git: 拉取（变基 --rebase）", Category: "Git", Run: func() { a.gitPullWith("--rebase") }},
		{ID: "git.pull.merge", Label: "Git: 拉取（合并 --no-ff）", Category: "Git", Run: func() { a.gitPullWith("--no-ff") }},

		{ID: "workspace.open", Label: "打开文件夹…", Category: "工作区", Run: a.pickFolderAsync},
		{ID: "workspace.switch", Label: "切换工作区…", Category: "工作区", Keys: []string{"Ctrl+Shift+O"}, Run: a.openWorkspacePicker},
		{ID: "workspace.close", Label: "关闭工作区", Category: "工作区", Run: a.closeWorkspace},
		{ID: "workspace.menu", Label: "工作区菜单", Category: "工作区", Run: a.openWorkspacePicker},

		{ID: "appearance.theme", Label: "切换深色/浅色主题", Category: "外观", Run: a.toggleTheme},
		{ID: "keybindings.reset", Label: "重置自定义快捷键", Category: "视图", Run: a.resetKeybindings},

		{ID: "tools.check", Label: "检查开发环境", Category: "工具", Run: func() {
			a.closeAllOverlays()
			a.showSettings = true
			a.refreshToolChecks()
			a.status = "开发环境检查已移到设置 → 工具"
		}},
		{ID: "go.quality", Label: "Go 质量检测", Category: "工具", Keys: []string{"Ctrl+Shift+Q"}, Run: a.commandQuality},
		{ID: "go.hover", Label: "悬停信息", Category: "转到", Keys: []string{"Alt+H"}, Run: a.requestHover},
		{ID: "go.definition", Label: "转到定义", Category: "转到", Keys: []string{"F12"}, Run: a.goToDefinition},
		{ID: "go.references", Label: "查找引用", Category: "转到", Keys: []string{"Shift+F12"}, Run: a.openReferences},
		{ID: "go.symbols", Label: "文件符号列表", Category: "转到", Keys: []string{"Ctrl+F12"}, Run: a.openSymbols},
		{ID: "go.workspaceSymbol", Label: "转到工作区符号…", Category: "转到", Keys: []string{"Ctrl+T"}, Run: a.openWorkspaceSymbols},

		{ID: "debug.start", Label: "启动/继续调试", Category: "调试", Keys: []string{"F5"}, Run: a.startOrContinueDebug},
		{ID: "debug.stop", Label: "停止调试", Category: "调试", Keys: []string{"Shift+F5"}, Run: a.stopDebug},
		{ID: "debug.breakpoint", Label: "切换断点", Category: "调试", Keys: []string{"F9"}, Run: a.debugToggleBreakpoint},
		{ID: "debug.stepOver", Label: "步过", Category: "调试", Keys: []string{"F10"}, Run: func() {
			if a.debug != nil {
				a.debugStep(a.debug.Next)
			}
		}},
		{ID: "debug.stepIn", Label: "步入", Category: "调试", Keys: []string{"F11"}, Run: func() {
			if a.debug != nil {
				a.debugStep(a.debug.StepIn)
			}
		}},
		{ID: "debug.test", Label: "调试当前包的测试…", Category: "调试", Run: a.startDebugTest},
		{ID: "debug.breakpointCondition", Label: "设置断点条件…", Category: "调试", Keys: []string{"Ctrl+Shift+F9"}, Run: a.openBreakpointCondition},
		{ID: "debug.stepOut", Label: "步出", Category: "调试", Keys: []string{"Shift+F11"}, Run: func() {
			if a.debug != nil {
				a.debugStep(a.debug.StepOut)
			}
		}},

		{ID: "help.about", Label: "关于 Lumen", Category: "帮助", Run: func() {
			a.closeAllOverlays()
			a.showAbout = true
		}},
	}
}

func (a *App) commandExplorer() { a.toggleSidebar(0) }

func (a *App) commandSearch() {
	// Global search is an action, not a toggle. Executing it again while the
	// search sidebar is already open must keep it open: key auto-repeat used to
	// run this twice, opening the sidebar and instantly closing it again, which
	// looked like the command box flashing and the workbench jumping.
	a.showSidebar = true
	a.sidebarTab = 1
	a.focusTag = &a.searchInput
}

func (a *App) commandTerminal() {
	if a.showDrawer && a.drawerTab == 2 {
		a.showDrawer = false
		return
	}
	a.showDrawer = true
	a.drawerTab = 2
	if a.terminalPane != nil {
		a.terminalPane.Focus()
	}
}

func (a *App) commandQuality() {
	a.closeAllOverlays()
	a.showDrawer = true
	a.drawerTab = 0
	a.runQualityCheck()
}

func (a *App) togglePanel(tab int) {
	if a.showDrawer && a.drawerTab == tab {
		a.showDrawer = false
		return
	}
	a.showDrawer = true
	a.drawerTab = tab
	if tab == 1 {
		a.gitView = gitViewChanges
		a.gitRequestRefresh()
	}
	if tab == 2 && a.terminalPane != nil {
		a.terminalPane.Focus()
	}
}

func (a *App) resetKeybindings() {
	a.settings.Keybindings = nil
	a.rebuildKeymap()
	a.persistSettings()
	a.status = "已重置自定义快捷键"
}

// --- help view model ------------------------------------------------------

type keyHelpRow struct {
	ID    string
	Label string
	Keys  string
}

type keyHelpGroup struct {
	Title string
	Rows  []keyHelpRow
}

// startKeyCapture records the next chord for one command. Editor focus is
// cleared so the chord can be observed without typing into the document.
func (a *App) startKeyCapture(id string) {
	if a.cmds == nil {
		return
	}
	if _, ok := a.cmds.get(id); !ok {
		return
	}
	a.keyCaptureID = id
	a.clearFocus = true
	a.status = "按下新的快捷键…（Backspace 解绑，Esc 取消）"
	a.invalidateWindow()
}

func (a *App) cancelKeyCapture() {
	a.keyCaptureID = ""
	a.status = "已取消快捷键绑定"
	a.focusEditor()
	a.invalidateWindow()
}

func (a *App) handleKeyCapture(gtx C) {
	// An empty Name with every modifier optional is a catch-all key filter, so
	// the user can record chords that no command currently binds.
	allMods := key.ModCtrl | key.ModCommand | key.ModShift | key.ModAlt | key.ModSuper
	filters := []event.Filter{key.Filter{Optional: allMods}}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		if ke.Name == key.NameEscape {
			a.cancelKeyCapture()
			return
		}
		if ke.Name == key.NameDeleteBackward || ke.Name == key.NameDeleteForward {
			if a.settings.Keybindings == nil {
				a.settings.Keybindings = map[string]string{}
			}
			// An explicit empty value unbinds; deleting the entry would fall
			// back to the command's default chord.
			a.settings.Keybindings[a.keyCaptureID] = ""
			a.finishKeyCapture("已解绑快捷键")
			return
		}
		if isModifierKey(ke.Name) {
			continue
		}
		chord := eventChordText(ke)
		if chord == "" {
			continue
		}
		if a.settings.Keybindings == nil {
			a.settings.Keybindings = map[string]string{}
		}
		// A chord that another command already owns is reported instead of
		// silently taking the shortcut away from it.
		if owner, taken := a.keymap.byKey[chord]; taken && owner != a.keyCaptureID {
			name := owner
			if cmd, ok := a.cmds.get(owner); ok {
				name = cmd.Label
			}
			a.finishKeyCapture(fmt.Sprintf("%s 已被「%s」占用，未绑定", chord, name))
			return
		}
		a.settings.Keybindings[a.keyCaptureID] = chord
		label := a.keyCaptureID
		if cmd, ok := a.cmds.get(a.keyCaptureID); ok {
			label = cmd.Label
		}
		a.finishKeyCapture(fmt.Sprintf("%s：%s", label, chord))
		return
	}
}

func (a *App) finishKeyCapture(status string) {
	a.keyCaptureID = ""
	a.rebuildKeymap()
	a.persistSettings()
	a.status = status
	a.focusEditor()
	a.invalidateWindow()
}

func isModifierKey(name key.Name) bool {
	switch name {
	case key.NameCtrl, key.NameShift, key.NameAlt, key.NameSuper, key.NameCommand:
		return true
	}
	return false
}

// eventChordText prefers the base punctuation chord (Ctrl+Shift+[) over the
// shifted character the platform may report (Ctrl+Shift+{).
func eventChordText(ke key.Event) string {
	candidates := eventChordCandidates(ke)
	if len(candidates) == 0 {
		return ""
	}
	return candidates[len(candidates)-1]
}
