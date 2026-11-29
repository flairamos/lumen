package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"gioui.org/widget"
)

type workspaceState struct {
	Recent []string `json:"recent,omitempty"`
}

func workspaceStatePath() string {
	return filepath.Join(lumenStateDir(), "state.json")
}

func loadWorkspaceState() workspaceState {
	var st workspaceState
	path := workspaceStatePath()
	data, err := os.ReadFile(path)
	migrated := false
	if err != nil && os.IsNotExist(err) {
		// Migrate the pre-GOPATH location once, so recent workspaces survive the
		// switch to <GOPATH>/lumen.
		if legacy := legacyStateDir(); legacy != "" {
			if old, readErr := os.ReadFile(filepath.Join(legacy, "state.json")); readErr == nil {
				data = old
				migrated = true
			}
		}
	}
	if len(data) == 0 {
		return st
	}
	data = []byte(strings.TrimPrefix(string(data), "\ufeff"))
	_ = json.Unmarshal(data, &st)
	if migrated && len(st.Recent) > 0 {
		// Persist the migrated list in the new location.
		saveWorkspaceState(st)
	}
	return st
}

func saveWorkspaceState(st workspaceState) {
	path := workspaceStatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, append(data, '\n'), 0o644)
}

// rememberWorkspace keeps the recent workspace list newest-first.
func (a *App) rememberWorkspace(root string) {
	if root == "" {
		return
	}
	root = filepath.Clean(root)
	next := []string{root}
	for _, p := range a.recents {
		if !strings.EqualFold(filepath.Clean(p), root) && len(next) < 10 {
			next = append(next, p)
		}
	}
	a.recents = next
	saveWorkspaceState(workspaceState{Recent: next})
}

// pickFolderAsync opens the native folder picker off the render goroutine and
// queues the chosen directory for openWorkspace in the frame loop.
func (a *App) pickFolderAsync() {
	if a.folderPicking {
		return
	}
	a.showLogoMenu = false
	a.showWorkspace = false
	a.showPalette = false
	a.folderPicking = true
	go func() {
		path := pickFolderNative(a.hwnd)
		a.folderPicking = false
		if path == "" {
			return
		}
		select {
		case a.folderCh <- path:
		default:
		}
		if a.win != nil {
			a.win.Invalidate()
		}
	}()
}

func (a *App) openWorkspacePicker() {
	a.closeAllOverlays()
	a.showWorkspace = true
	a.focusTag = &a.wsInput
}

// closeWorkspace detaches the current folder and returns to the welcome screen.
// Dirty tabs block closing so no edits are lost.
func (a *App) closeWorkspace() {
	if a.root == "" {
		return
	}
	for _, tab := range a.tabs {
		if tab.Dirty {
			a.status = "有未保存的文件，请先保存"
			return
		}
	}
	// Shut the services down off the UI thread: a graceful gopls/dlv shutdown
	// can take seconds and must not freeze the frame.
	if a.debug != nil {
		go func() { _ = a.debug.Stop() }()
	}
	if a.lsp != nil {
		a.lsp.StopAsync()
	}
	a.root = ""
	a.setPath = ""
	a.importIndex = nil
	a.importIndexReady = false
	a.importIndexBusy = false
	a.importIndexRoot = ""
	a.importIndexSeq++
	for _, tab := range a.tabs {
		if tab.Large != nil {
			tab.Large.Close()
		}
	}
	a.tabs = nil
	a.active = 0
	a.tabClicks = map[string]*widget.Clickable{}
	a.tabClose = map[string]*widget.Clickable{}
	a.treeClicks = map[string]*widget.Clickable{}
	a.treeExpanded = map[string]bool{}
	a.treeRebuildPending = false
	a.treeSelected = ""
	a.treeMenu = false
	a.treePrompt = false
	a.treeConfirm = false
	a.overlayActs = map[string]*widget.Clickable{}
	a.palClicks = nil
	a.pickerItems = nil
	a.treeRows = nil
	a.searchSeq++
	a.searchHits = nil
	a.searchQuery = ""
	a.searchPending = false
	a.qualityProblems = nil
	a.workspaceFiles = nil
	a.workspaceFileCount = 0
	a.scanSeq++
	a.treeRows = nil
	a.showTree = false
	a.showWorkspace = false
	a.showSearch = false
	a.showHover = false
	a.showDrawer = false
	a.showLogoMenu = false
	a.showKeys = false
	a.showPalette = false
	a.updateProblems()
	a.clearGitStatus()
	a.status = "已关闭工作区"
	if a.terminalPane != nil {
		a.terminalPane.SetCwd("")
	}
}

// openWorkspace switches the editor to another folder. Unsaved tabs are kept
// only if they are clean; dirty tabs are saved first.
func (a *App) openWorkspace(root string) {
	root = strings.TrimSpace(root)
	if root == "" {
		return
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		a.status = "不是文件夹: " + root
		return
	}
	for _, tab := range a.tabs {
		if tab.Dirty {
			a.status = "有未保存的文件，请先保存"
			return
		}
	}
	// The debugger belongs to the previous workspace; leaving it running would
	// keep the old debuggee alive and re-apply its breakpoints to the new folder.
	if a.debug != nil {
		go func() { _ = a.debug.Stop() }()
	}
	if a.lsp != nil {
		a.lsp.StopAsync()
	}
	a.root = root
	a.setPath = filepath.Join(root, "settings.json")
	a.settingsBroken = false
	a.importIndex = nil
	a.importIndexReady = false
	a.importIndexBusy = false
	a.importIndexRoot = ""
	a.importIndexSeq++
	prev := a.settings
	if st, err := loadSettings(a.setPath); err == nil {
		// Appearance is a session-level preference: opening another folder
		// must not silently flip the user back to that folder's old theme.
		st.Theme = prev.Theme
		st.Language = prev.Language
		st.Accent = prev.Accent
		st.FontSize = prev.FontSize
		st.TabSize = prev.TabSize
		a.settings = st
	} else if !os.IsNotExist(err) {
		// A broken file is reported and left untouched instead of being
		// overwritten with defaults on the next preference change.
		a.settingsBroken = true
		a.status = err.Error()
	} else {
		// Fresh workspace without settings.json: inherit the current prefs
		// (not the fixed dark default) and persist them for next launch.
		a.persistSettings()
	}
	if st, err := os.Stat(a.setPath); err == nil {
		a.settingsMtime = st.ModTime()
	}
	a.invalidateToolPaths()
	a.applyTheme()
	for _, tab := range a.tabs {
		if tab.Large != nil {
			tab.Large.Close()
		}
	}
	a.tabs = nil
	a.active = 0
	a.tabClicks = map[string]*widget.Clickable{}
	a.tabClose = map[string]*widget.Clickable{}
	a.treeClicks = map[string]*widget.Clickable{}
	a.treeExpanded = map[string]bool{}
	a.treeRebuildPending = false
	a.treeSelected = ""
	a.treeMenu = false
	a.treePrompt = false
	a.treeConfirm = false
	a.overlayActs = map[string]*widget.Clickable{}
	a.palClicks = nil
	a.pickerItems = nil
	a.treeRows = nil
	a.searchSeq++
	a.searchHits = nil
	a.searchQuery = ""
	a.searchPending = false
	a.qualityProblems = nil
	a.scanSeq++
	a.workspaceFiles = nil
	a.workspaceFileCount = 0
	a.scanTree()
	a.updateProblems()
	a.clearGitStatus()
	a.rememberWorkspace(root)
	a.showWorkspace = false
	a.status = "已打开工作区 " + filepath.Base(root)
	// gopls stays stopped until a Go file is opened; startLSP handles that.
	// Refresh source control for the new folder; the panel may still be closed.
	a.gitRequestRefresh()
	// Typed terminal commands follow the workspace; run-invoked commands keep
	// their own cwd.
	if a.terminalPane != nil {
		a.terminalPane.SetCwd(root)
	}
}
