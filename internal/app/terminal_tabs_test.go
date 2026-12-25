package app

import (
	"strings"
	"testing"
)

func TestRunnableTerminalCreatesTaskPane(t *testing.T) {
	a := newHeadlessApp()
	p := newTerminalPane(a)
	p.SetCwd(a.root)
	a.terminals = []*terminalPane{p}
	a.terminalPane = p
	// The interactive pane is left alone; the one-shot run gets its own task
	// pane so the resident shell is never hijacked.
	got := a.runnableTerminal()
	if got == nil || got == p {
		t.Fatalf("runnableTerminal returned the interactive pane")
	}
	if !got.taskOnly {
		t.Fatal("the spare pane is not a task pane")
	}
	if len(a.terminals) != 2 || a.terminalPane != got {
		t.Fatalf("terminals=%d active=%p got=%p", len(a.terminals), a.terminalPane, got)
	}
	a.closeAllTerminals()
}

func TestRunnableTerminalReusesIdleTaskPane(t *testing.T) {
	a := newHeadlessApp()
	a.terminals = nil
	a.terminalPane = nil
	task := a.newTaskTerminal()
	if task == nil {
		t.Fatal("could not create task terminal")
	}
	before := len(a.terminals)
	got := a.runnableTerminal()
	if got != task || len(a.terminals) != before {
		t.Fatalf("runnableTerminal = %p, want the existing task pane %p", got, task)
	}
	a.closeAllTerminals()
}

func TestTerminalTitleSelection(t *testing.T) {
	a := &App{settings: Settings{TerminalShell: "cmd.exe"}}
	p := newTerminalPane(a)
	defer p.Close()
	p.SetCwd(`C:\projects\lumen`)
	if got := p.Title(); got != "lumen — cmd.exe" {
		t.Fatalf("fallback title = %q, want %q", got, "lumen — cmd.exe")
	}

	// An OSC window title wins over the fallback.
	p.mu.Lock()
	p.shellView.title = "vim - main.go"
	p.mu.Unlock()
	if got := p.Title(); got != "vim - main.go" {
		t.Fatalf("OSC title = %q", got)
	}

	// conhost's default title is the shell's executable path: it must not
	// replace the useful "directory — shell" label.
	p.mu.Lock()
	p.shellView.title = `C:\Windows\System32\WindowsPowerShell\v1.0\cmd.exe`
	p.mu.Unlock()
	if got := p.Title(); got != "lumen — cmd.exe" {
		t.Fatalf("conhost title leaked into the tab: %q", got)
	}
	if meaningfulOSCTitle("powershell.exe", "powershell.exe") {
		t.Fatal("meaningfulOSCTitle accepted the shell executable name")
	}

	// A user rename wins over both.
	p.mu.Lock()
	p.customTitle = "我的终端"
	p.mu.Unlock()
	if got := p.Title(); got != "我的终端" {
		t.Fatalf("renamed title = %q", got)
	}

	// An exited shell is announced in the title.
	p.mu.Lock()
	p.shellStarted = true
	p.shellExited = true
	p.mu.Unlock()
	if got := p.Title(); !strings.Contains(got, "已退出") {
		t.Fatalf("exited title = %q, want the (已退出) suffix", got)
	}

	// Busy state appears only while a one-shot runs.
	p.mu.Lock()
	p.shellExited = false
	p.oneshotRunning = true
	p.mu.Unlock()
	if got := p.Title(); !strings.Contains(got, "运行中") {
		t.Fatalf("busy title = %q, want the (运行中) suffix", got)
	}
}

func TestTerminalTabMenuEntries(t *testing.T) {
	a := newHeadlessApp()
	p := newTerminalPane(a)
	entries := p.tabMenuEntries(a)
	labels := make([]string, 0, len(entries))
	ids := make(map[string]bool, len(entries))
	for _, e := range entries {
		labels = append(labels, e.label)
		if ids[e.id] {
			t.Fatalf("duplicate menu entry id %q", e.id)
		}
		ids[e.id] = true
	}
	for _, want := range []string{"重命名", "复制标题", "在此目录新建终端", "关闭其他", "关闭右侧"} {
		if !containsString(labels, want) {
			t.Fatalf("menu entries = %v, missing %q", labels, want)
		}
	}
	if containsString(labels, "重新启动") {
		t.Fatalf("running tab offers Restart: %v", labels)
	}

	p.mu.Lock()
	p.shellStarted = true
	p.shellExited = true
	p.hadSession = true
	p.mu.Unlock()
	exitedLabels := make([]string, 0, 6)
	for _, e := range p.tabMenuEntries(a) {
		exitedLabels = append(exitedLabels, e.label)
	}
	if !containsString(exitedLabels, "重新启动") {
		t.Fatalf("exited tab does not offer Restart: %v", exitedLabels)
	}
}

func TestTerminalTabMenuSnapshotsCwd(t *testing.T) {
	a := newHeadlessApp()
	p := newTerminalPane(a)
	p.SetCwd(`C:\one`)
	entries := p.tabMenuEntries(a)
	var newAt *contextMenuEntry
	for i := range entries {
		if entries[i].label == "在此目录新建终端" {
			newAt = &entries[i]
		}
	}
	if newAt == nil {
		t.Fatal("new-terminal entry missing")
	}
	// Changing the pane's cwd after the menu opened must not change where the
	// menu entry creates the terminal.
	p.SetCwd(`C:\two`)
	newAt.run()
	if len(a.terminals) != 1 {
		t.Fatalf("terminals = %d, want the new one", len(a.terminals))
	}
	if got := a.terminals[0].Cwd(); got != `C:\one` {
		t.Fatalf("new terminal cwd = %q, want the snapshotted C:\\one", got)
	}
	a.closeAllTerminals()
}

func TestTerminalTabRename(t *testing.T) {
	a := newHeadlessApp()
	p := newTerminalPane(a)
	a.startTerminalRename(p)
	p.renameInput.SetText("我的终端")
	a.commitTerminalRename(p)
	if got := p.Title(); got != "我的终端" {
		t.Fatalf("title after rename = %q", got)
	}
	if p.renaming {
		t.Fatal("renaming still set after commit")
	}

	// Clearing the rename restores the automatic title.
	a.startTerminalRename(p)
	p.renameInput.SetText("  ")
	a.commitTerminalRename(p)
	if got := p.Title(); got == "" || got == "我的终端" {
		t.Fatalf("automatic title after clearing = %q", got)
	}

	// Escape cancels and keeps the previous title.
	a.startTerminalRename(p)
	p.renameInput.SetText("discarded")
	a.cancelTerminalRename(p)
	if got := p.Title(); got == "discarded" {
		t.Fatalf("cancelled rename was applied: %q", got)
	}
}

func TestCloseTerminalPanesByIdentity(t *testing.T) {
	a := newHeadlessApp()
	a.terminals = nil
	a.terminalPane = nil
	p1 := a.newTaskTerminal()
	p2 := a.newTaskTerminal()
	p3 := a.newTaskTerminal()
	if len(a.terminals) != 3 {
		t.Fatalf("terminals = %d, want 3", len(a.terminals))
	}
	// Close everything to the right of p1; the active pane p2 is removed but the
	// remaining active tab is resolved by pointer, never by stale index.
	a.activateTerminal(p2)
	a.closeTerminalsRightOf(p1, append([]*terminalPane(nil), a.terminals...))
	if len(a.terminals) != 1 || a.terminals[0] != p1 {
		t.Fatalf("terminals after closing right = %v", a.terminals)
	}
	if a.terminalPane != p1 {
		t.Fatalf("active pane = %p, want %p", a.terminalPane, p1)
	}

	// Closing "others" keeps the chosen pane.
	a.terminals = []*terminalPane{p1, p2, p3}
	a.closeOtherTerminals(p3, append([]*terminalPane(nil), a.terminals...))
	if len(a.terminals) != 1 || a.terminals[0] != p3 {
		t.Fatalf("terminals after closing others = %v", a.terminals)
	}
	a.closeAllTerminals()
}

func TestTerminalTabsBarAndMenuLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.showDrawer = true
	a.drawerTab = 2
	p1 := a.newTerminal()
	p2 := a.newTerminalAt(`C:\work\second`)
	if p1 == nil || p2 == nil || len(a.terminals) != 2 {
		t.Fatalf("terminals = %d", len(a.terminals))
	}
	// Task panes never auto-start a real shell in a unit test.
	for _, p := range a.terminals {
		p.mu.Lock()
		p.taskOnly = true
		p.mu.Unlock()
	}

	// The tab strip draws both tabs plus the + button.
	if d := a.terminalTabsBar(headlessContext(900, 240)); d.Size.X != 900 {
		t.Fatalf("tabs bar width = %d", d.Size.X)
	}

	// The tab context menu is layered over the drawer.
	a.openTerminalTabMenu(p2, 140, 30)
	if !p2.contextMenuOpen() {
		t.Fatal("tab menu did not open")
	}
	if d := a.drawerContent(headlessContext(900, 260)); d.Size.Y <= 0 {
		t.Fatalf("drawer with menu size = %v", d.Size)
	}
	p2.closeTabMenu()

	// The inline rename editor draws inside the tab.
	a.startTerminalRename(p2)
	if d := a.terminalTabsBar(headlessContext(900, 240)); d.Size.X != 900 {
		t.Fatalf("tabs bar with rename width = %d", d.Size.X)
	}
	a.cancelTerminalRename(p2)
	a.closeAllTerminals()
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
