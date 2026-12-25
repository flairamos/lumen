package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/widget"
)

type workspaceState struct {
	Recent  []string        `json:"recent,omitempty"`
	Window  *windowGeometry `json:"window,omitempty"`
	Session *sessionState   `json:"session,omitempty"`
	// TrustedRepos are the repository roots whose Git hooks, filters and
	// config may run. Anything else is read-only until the user trusts it.
	TrustedRepos []string `json:"trustedRepos,omitempty"`
}

// sessionState is the last workspace and its open files. Only cleaned, existing
// files are restored; dirty buffers still go through the draft-recovery path so
// a crash cannot silently replace user edits.
type sessionState struct {
	Root   string   `json:"root,omitempty"`
	Tabs   []string `json:"tabs,omitempty"`
	Active string   `json:"active,omitempty"`
}

// windowGeometry is the last usable window size in dp. Position is intentionally
// not persisted: monitor layouts and DPI can change between launches, and a
// stale coordinate is worse than centering the restored size on the primary
// monitor.
type windowGeometry struct {
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximized bool `json:"maximized,omitempty"`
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
	_ = writeFileAtomic(path, append(data, '\n'))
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
	a.state.Recent = next
	saveWorkspaceState(a.state)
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
	owner := a.hwnd
	go func() {
		path := pickFolderNative(owner)
		a.post(func() {
			a.folderPicking = false
			if path != "" {
				a.openWorkspace(path)
			}
		})
	}()
}

// pickFileAsync opens a single file without requiring a workspace. It is
// separate from the folder picker: Ctrl+O in a code editor means "open file".
func (a *App) pickFileAsync() {
	if a.filePicking {
		return
	}
	a.closeAllOverlays()
	a.showLogoMenu = false
	a.filePicking = true
	owner := a.hwnd
	dir := a.root
	if tab := a.activeTab(); tab != nil {
		dir = filepath.Dir(tab.Path)
	}
	go func() {
		path := pickFileNative(owner, dir)
		a.post(func() {
			a.filePicking = false
			if path != "" {
				a.openFile(path)
				a.focusEditor()
			}
		})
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
	for _, tab := range a.allTabs() {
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
	a.syncLSPConfig()
	a.importIndex = nil
	a.importIndexReady = false
	a.importIndexBusy = false
	a.importIndexRoot = ""
	a.importIndexSeq++
	// Read-only large-file views are not workspace edits; keep them open so a
	// folder switch does not destroy the user's reference document.
	var preserved []*Tab
	for _, tab := range a.allTabs() {
		if tab != nil && tab.Large != nil {
			preserved = append(preserved, tab)
		}
	}
	a.tabs = preserved
	a.active = 0
	a.groups = nil
	a.activeGroup = 0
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
	a.keyCaptureID = ""
	a.clearFocus = false
	a.palClicks = nil
	a.pickerItems = nil
	a.treeRows = nil
	a.searchSeq++
	a.searchHits = nil
	a.searchQuery = ""
	a.searchPending = false
	a.qualityProblems = nil
	a.qualityRunning = false
	a.qualityFailed = false
	a.qualityNote = ""
	a.qualitySeq++
	a.qualityRoot = ""
	a.workspaceFiles = nil
	a.workspaceFileCount = 0
	a.scanSeq++
	a.treeRows = nil
	a.showWorkspace = false
	a.showHover = false
	a.showDrawer = false
	a.showSidebar = false
	a.showLogoMenu = false
	a.showKeys = false
	a.showPalette = false
	a.updateProblems()
	a.clearGitStatus()
	a.state.Session = nil
	saveWorkspaceState(a.state)
	a.status = "已关闭工作区"
	a.terminalsSetCwd("")
}

// openWorkspace switches the editor to another folder. Dirty buffers are not
// silently discarded: the user gets save-all / discard / cancel first.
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
	if a.anyDirty() {
		a.pendingWorkspace = root
		a.showWorkspaceConfirm = true
		return
	}
	a.openWorkspaceNow(root)
}

func (a *App) openWorkspaceNow(root string) {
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
	for _, tab := range a.allTabs() {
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
	if st, err := loadSettings(a.setPath, false); err == nil {
		// Appearance is a session-level preference: opening another folder
		// must not silently flip the user back to that folder's old theme.
		st.Theme = prev.Theme
		st.Language = prev.Language
		st.Accent = prev.Accent
		st.FontSize = prev.FontSize
		st.TabSize = prev.TabSize
		a.settings = withUserToolPaths(st)
		if n := declaredToolPaths(a.setPath); n > 0 {
			a.status = fmt.Sprintf("已忽略工作区 settings.json 中的 %d 个工具路径，请在设置中重新选择", n)
		}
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
	a.showSidebar = true
	a.panelHeightDp = float32(a.settings.PanelHeight)
	if a.panelHeightDp <= 0 {
		a.panelHeightDp = 280
	}
	a.rebuildKeymap()
	// Read-only large-file views are not workspace edits; keep them open so a
	// folder switch does not destroy the user's reference document.
	var preserved []*Tab
	for _, tab := range a.allTabs() {
		if tab != nil && tab.Large != nil {
			preserved = append(preserved, tab)
		}
	}
	a.tabs = preserved
	a.active = 0
	a.groups = nil
	a.activeGroup = 0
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
	a.keyCaptureID = ""
	a.clearFocus = false
	a.palClicks = nil
	a.pickerItems = nil
	a.treeRows = nil
	a.searchSeq++
	a.searchHits = nil
	a.searchQuery = ""
	a.searchPending = false
	a.qualityProblems = nil
	a.qualityRunning = false
	a.qualityFailed = false
	a.qualityNote = ""
	a.qualitySeq++
	a.qualityRoot = ""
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
	a.terminalsSetCwd(root)
	a.syncLSPConfig()
	a.setupWorkspaceGitIgnore(root)
}

// userSettingsPath is the global fallback used when no workspace is open. The
// welcome screen must remember theme/language/font changes too; previously
// persistSettings silently did nothing until a folder was opened.
func userSettingsPath() string {
	return filepath.Join(lumenStateDir(), "settings.json")
}

func loadUserSettings() Settings {
	if st, err := loadSettings(userSettingsPath(), true); err == nil {
		return st
	}
	return defaultSettings()
}

// currentSettingsPath is the file the settings overlay edits: the workspace
// settings.json when a folder is open, otherwise the user-level fallback.
func (a *App) currentSettingsPath() string {
	if a.setPath != "" {
		return a.setPath
	}
	return userSettingsPath()
}

func (a *App) openSettingsFile() {
	path := a.currentSettingsPath()
	if _, err := os.Stat(path); err != nil {
		_ = saveSettings(path, a.settings)
	}
	a.showSettings = false
	a.openFile(path)
}

// pollGoModule watches go.mod for external edits (go get, go mod tidy, a git
// checkout). gopls caches module metadata, so a changed go.mod means its view
// of the workspace is stale; restart it once instead of leaving completion and
// imports broken until the user closes every Go tab.
func (a *App) pollGoModule() {
	path := ""
	if tab := a.activeTab(); tab != nil && isGoSource(tab.Path) {
		dir, _ := goPackageTarget(tab.Path)
		path = filepath.Join(dir, "go.mod")
	} else if a.root != "" {
		path = filepath.Join(a.root, "go.mod")
	}
	if path == "" {
		return
	}
	if path != a.goModPath {
		a.goModPath = path
		a.goModMtime = time.Time{}
	}
	st, err := os.Stat(path)
	if err != nil {
		return
	}
	if a.goModMtime.IsZero() {
		a.goModMtime = st.ModTime()
		return
	}
	if !st.ModTime().After(a.goModMtime) {
		return
	}
	a.goModMtime = st.ModTime()
	a.gitRequestRefresh()
	if a.lsp != nil && (a.lsp.Ready() || a.lsp.Starting()) {
		a.status = "go.mod 已变化，正在重启 gopls…"
		a.restartLSP()
	}
}

// restoreSessionTabs reopens the previous workspace's files after NewApp has
// scanned the tree. Missing or non-regular files are skipped; if nothing can be
// restored the normal first-file fallback still runs.
func (a *App) restoreSessionTabs() {
	st := a.restoreSession
	a.restoreSession = nil
	if st == nil {
		return
	}
	opened := 0
	for _, path := range st.Tabs {
		if opened >= 24 {
			break
		}
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if tab := a.openFile(path); tab != nil {
			opened++
		}
	}
	if opened == 0 {
		a.openFirstPending = !a.openFirstFile()
	}
	if st.Active != "" {
		if tab, gi, ti := a.findTab(st.Active); tab != nil {
			a.ensureGroups()
			if gi >= 0 && gi < len(a.groups) {
				a.groups[gi].active = ti
				a.activeGroup = gi
				a.syncGroups()
			}
			a.focusEditor()
		}
	}
}

// saveSessionState persists the current workspace and clean open files for the
// next launch. Preview/virtual large-file tabs are omitted: restoring them is
// cheap but they are not editing targets.
func (a *App) saveSessionState() {
	if a.root == "" {
		a.state.Session = nil
		saveWorkspaceState(a.state)
		return
	}
	tabs := make([]string, 0, len(a.tabs))
	for _, tab := range a.allTabs() {
		if tab == nil || tab.Path == "" || tab.Preview || tab.Large != nil {
			continue
		}
		tabs = append(tabs, tab.Path)
		if len(tabs) >= 24 {
			break
		}
	}
	active := ""
	if tab := a.activeTab(); tab != nil && tab.Path != "" && !tab.Preview {
		active = tab.Path
	}
	a.state.Session = &sessionState{Root: a.root, Tabs: tabs, Active: active}
	saveWorkspaceState(a.state)
}

// confirmWorkspaceSwitchSave saves every dirty buffer before switching.
func (a *App) confirmWorkspaceSwitchSave() {
	root := a.pendingWorkspace
	a.showWorkspaceConfirm = false
	a.saveAll()
	if a.anyDirty() {
		// Keep pendingWorkspace: a save conflict interrupted the switch and the
		// target must not be forgotten before the buffers are actually saved.
		a.status = "仍有未保存文件，工作区未切换"
		return
	}
	a.pendingWorkspace = ""
	if root != "" {
		a.openWorkspaceNow(root)
	}
}

// confirmWorkspaceSwitchDiscard drops unsaved buffers after explicit consent.
func (a *App) confirmWorkspaceSwitchDiscard() {
	root := a.pendingWorkspace
	a.showWorkspaceConfirm = false
	a.pendingWorkspace = ""
	for _, tab := range a.allTabs() {
		if tab != nil {
			tab.Dirty = false
		}
	}
	if root != "" {
		a.openWorkspaceNow(root)
	}
}

func (a *App) cancelWorkspaceSwitch() {
	a.showWorkspaceConfirm = false
	a.pendingWorkspace = ""
	a.focusEditor()
}
