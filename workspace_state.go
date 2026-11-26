package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/widget"
)

type workspaceState struct {
	Recent []string `json:"recent,omitempty"`
}

func contextWithTimeout(seconds int) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
}

func workspaceStatePath() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "lumen", "state.json")
}

func loadWorkspaceState() workspaceState {
	var st workspaceState
	data, err := os.ReadFile(workspaceStatePath())
	if err != nil {
		return st
	}
	data = []byte(strings.TrimPrefix(string(data), "\ufeff"))
	_ = json.Unmarshal(data, &st)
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
	if a.debug != nil {
		_ = a.debug.Stop()
	}
	if a.lsp != nil {
		_ = a.lsp.Stop()
	}
	a.root = ""
	a.setPath = ""
	a.tabs = nil
	a.active = 0
	a.tabClicks = map[string]*widget.Clickable{}
	a.tabClose = map[string]*widget.Clickable{}
	a.treeClicks = map[string]*widget.Clickable{}
	a.treeExpanded = map[string]bool{}
	a.treeRows = nil
	a.searchHits = nil
	a.searchQuery = ""
	a.qualityProblems = nil
	a.workspaceFiles = nil
	a.workspaceFileCount = 0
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
	if a.lsp != nil {
		_ = a.lsp.Stop()
	}
	a.root = root
	a.setPath = filepath.Join(root, "settings.json")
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
	} else {
		// Fresh workspace without settings.json: inherit the current prefs
		// (not the fixed dark default) and persist them for next launch.
		_ = saveSettings(a.setPath, a.settings)
	}
	a.applyTheme()
	a.tabs = nil
	a.active = 0
	a.tabClicks = map[string]*widget.Clickable{}
	a.tabClose = map[string]*widget.Clickable{}
	a.treeClicks = map[string]*widget.Clickable{}
	a.treeExpanded = map[string]bool{}
	a.treeRows = nil
	a.searchHits = nil
	a.searchQuery = ""
	a.qualityProblems = nil
	a.scanTree()
	a.updateProblems()
	a.clearGitStatus()
	a.rememberWorkspace(root)
	a.showWorkspace = false
	a.status = "已打开工作区 " + filepath.Base(root)
	if a.lsp != nil {
		ctx, cancel := contextWithTimeout(25)
		defer cancel()
		_ = a.lsp.Start(ctx)
		for _, tab := range a.tabs {
			a.openInLSP(tab)
		}
	}
}
