package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/oligo/gvcode"
)

// Options are the command-line startup options.
type Options struct {
	Root       string
	BreakLine  int
	Open       string
	Screenshot string
	ShotDelay  int
	Panel      string
	Search     string
	Exec       string
	DrawerTab  int
	Width      int
	Height     int
	Line       int
	Col        int
}

// Settings mirrors settings.json.
type Settings struct {
	Theme           string   `json:"theme"`
	Language        string   `json:"language,omitempty"`
	Accent          string   `json:"accent"`
	FontSize        int      `json:"fontSize"`
	TabSize         int      `json:"tabSize"`
	LineNumbers     bool     `json:"lineNumbers"`
	WordWrap        bool     `json:"wordWrap"`
	FormatOnSave    bool     `json:"formatOnSave"`
	QualityOnSave   bool     `json:"qualityOnSave"`
	CheckTools      bool     `json:"checkTools"`
	GoplsPath       string   `json:"goplsPath"`
	DlvPath         string   `json:"dlvPath"`
	StaticcheckPath string   `json:"staticcheckPath"`
	RipgrepPath     string   `json:"ripgrepPath"`
	TerminalShell   string   `json:"terminalShell"`
	AutoInstall     bool     `json:"autoInstallTools"`
	RecentFiles     []string `json:"recentFiles"`
	// DebugArgs/DebugEnv are passed to the debugged program (Delve launch
	// request). Optional; empty means "no arguments / inherit the environment".
	DebugArgs []string          `json:"debugArgs,omitempty"`
	DebugEnv  map[string]string `json:"debugEnv,omitempty"`
}

func defaultSettings() Settings {
	return Settings{
		Theme: "dark", Language: "zh", Accent: "#f0b03c", FontSize: 13, TabSize: 4,
		LineNumbers: true, WordWrap: false, FormatOnSave: true,
		QualityOnSave: false, CheckTools: true, AutoInstall: true,
		TerminalShell: "cmd.exe",
	}
}

func loadSettings(path string) (Settings, error) {
	s := defaultSettings()
	data, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	data = []byte(strings.TrimPrefix(string(data), "\ufeff"))
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("settings.json: %w", err)
	}
	if s.Language != "en" {
		s.Language = "zh"
	}
	if s.Theme != "light" {
		s.Theme = "dark"
	}
	if _, _, _, ok := parseAccent(s.Accent); !ok {
		s.Accent = "#f0b03c"
	}
	if s.FontSize < 9 || s.FontSize > 32 {
		s.FontSize = 13
	}
	if s.TabSize < 1 || s.TabSize > 8 {
		s.TabSize = 4
	}
	if strings.TrimSpace(s.TerminalShell) == "" {
		s.TerminalShell = "cmd.exe"
	}
	// Recent lists can be hand-edited; keep them bounded and duplicate-free so
	// the workspace menu and palette stay sane.
	seen := make(map[string]bool, len(s.RecentFiles))
	recent := s.RecentFiles[:0]
	for _, p := range s.RecentFiles {
		p = strings.TrimSpace(p)
		if p == "" || seen[strings.ToLower(p)] {
			continue
		}
		seen[strings.ToLower(p)] = true
		recent = append(recent, p)
		if len(recent) >= 12 {
			break
		}
	}
	s.RecentFiles = recent
	return s, nil
}

func saveSettings(path string, s Settings) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	// Write-then-rename keeps the file valid if the process is killed mid-save.
	// The temp name includes the pid: two editor instances on the same folder
	// (or an antivirus scan) must not collide on a shared ".tmp" path.
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	writeErr := os.WriteFile(tmp, data, 0o644)
	if writeErr == nil {
		if err := os.Rename(tmp, path); err == nil {
			return nil
		}
		// Windows can transiently refuse the replace while another process has
		// the destination open (indexer, backup). Retry once before falling back.
		time.Sleep(30 * time.Millisecond)
		if err := os.Rename(tmp, path); err == nil {
			return nil
		}
		_ = os.Remove(tmp)
	} else {
		_ = os.Remove(tmp)
	}
	// Last resort: in-place write. It is not atomic, but losing the save
	// entirely is worse than a tiny window where the file is truncated.
	if err := os.WriteFile(path, data, 0o644); err != nil {
		if writeErr != nil {
			return fmt.Errorf("%v (direct write: %w)", writeErr, err)
		}
		return err
	}
	return nil
}

// persistSettings saves the in-memory settings, unless settings.json could not
// be parsed at startup: silently overwriting a hand-edited (broken) file would
// destroy the user's comments/edits.
func (a *App) persistSettings() {
	if a.settingsBroken {
		a.status = "settings.json 解析失败，已保留原文件"
		return
	}
	if err := saveSettings(a.setPath, a.settings); err != nil {
		a.status = "保存设置失败: " + err.Error()
	}
}

// Tab is one open file.
type Tab struct {
	Preview    bool
	TotalLines int
	TotalBytes int64
	Large      *largeFileView

	// Import affordances, refreshed with the syntax snapshot rather than
	// re-parsing in every frame.
	importTargets   []missingSelector
	importClickTags map[int]*struct{}

	Path                  string
	Editor                *gvcode.Editor
	Dirty                 bool
	Markers               map[int]runMarker
	Scan                  []scanDiagnostic
	CursorLine, CursorCol int
	loadedMtime           time.Time
	compl                 *tabCompletion
	FoldFull              string
	Folds                 []foldRange
	FoldOrigLines         []int
	FoldBlocksText        string
	FoldBlocks            []foldRange
	layoutReleased        bool
	inactiveSince         time.Time
}

func (t *Tab) Name() string { return filepath.Base(t.Path) }

// App is the editor state and event loop state.
type App struct {
	opts Options

	ui   UI
	syn  Syntax
	th   *material.Theme
	dark bool

	settings Settings
	setPath  string
	root     string
	status   string

	// settingsBroken is set when settings.json exists but cannot be parsed; it
	// suppresses writes so the user's file is not silently overwritten.
	settingsBroken bool

	// Import index used by the package picker (third-party/collision choices).
	importIndex      map[string][]importCandidate
	importIndexReady bool
	importIndexBusy  bool
	importIndexRoot  string
	importIndexSeq   int

	// Inline import affordance: a small + badge after an unresolved package
	// qualifier and the compact picker it opens.
	showImportPopup   bool
	importPopupTab    *Tab
	importPopupName   string
	importPopupCands  []importCandidate
	importPopupX      int
	importPopupY      int
	importPopupClicks []widget.Clickable
	importPopupClose  widget.Clickable

	tabs   []*Tab
	active int

	win *app.Window

	// overlays
	showTree      bool
	showPalette   bool
	showSearch    bool
	showSettings  bool
	showKeys      bool
	showWorkspace bool
	showAbout     bool
	showDrawer    bool
	showHover     bool
	showLogoMenu  bool
	hoverText     string
	drawerTab     int // 0 problems, 1 git, 2 terminal, 3 debug

	// Bottom drawer sizing. All tabs share one height; the top edge is a drag
	// handle so the user can make the terminal/git/debug sheet as tall as they
	// like without switching tabs.
	drawerHeightDp   float32
	drawerResizeTag  struct{}
	drawerResizeFrom int
	drawerResizeH    int
	drawerResizing   bool
	drawerSurfaceClk widget.Clickable

	// tree
	treeExpanded       map[string]bool
	treeQuery          string
	treeInput          widget.Editor
	treeList           layout.List
	treeRows           []treeRow
	treeListTag        struct{}
	treeSelected       string
	treeRebuildPending bool
	treeMenu           bool
	treeMenuPath       string
	treeMenuDir        bool
	treePrompt         bool
	treePromptKind     string
	treePromptParent   string
	treePromptOld      string
	treePromptInput    widget.Editor
	treeConfirm        bool
	treeConfirmPath    string
	treeConfirmDir     bool
	workspaceFiles     []string
	workspaceFileCount int
	scanSeq            int
	scanCh             chan workspaceScan
	largeCh            chan largeIndexResult

	// palette
	palInput     widget.Editor
	palQuery     string
	palSel       int
	palItems     []palItem
	palList      layout.List
	settingsList layout.List
	keysList     layout.List

	// search overlay
	searchInput   widget.Editor
	searchQuery   string
	searchRaw     string
	searchEngine  string
	searchHits    []searchHit
	searchList    layout.List
	searchSeq     int
	searchPending bool
	searchReqCh   chan searchRequest
	searchResCh   chan searchResult

	// problems drawer list (separate from the tree so their scroll offsets do
	// not fight each other)
	problemList layout.List
	recentsList layout.List

	// find / replace bar (also hosts Ctrl+G go-to-line)
	showFind      bool
	findGoto      bool
	findQuery     string
	findCase      bool
	findRegex     bool
	findWhole     bool
	findMatches   []gvcode.TextRange
	findCursor    int
	findInput     widget.Editor
	findReplaceIn widget.Editor

	// generic LSP result picker (references, symbols, code actions)
	showPicker  bool
	pickerTitle string
	pickerItems []pickerItem
	pickerSel   int
	pickerList  layout.List
	pickerInput widget.Editor
	showRename  bool
	renameInput widget.Editor
	renameLine  int
	renameCol   int

	// diagnostics refresh from the gopls read loop
	diagCh chan struct{}

	// uiTasks carries closures produced by background work (LSP requests, git
	// diffs, quality runs, tool checks) back to the frame loop. Gio widgets and
	// App state must only be touched on the UI goroutine, so workers post a
	// closure here instead of mutating state themselves.
	uiTasks chan func()

	// unsaved tab close confirmation
	showCloseConfirm bool
	closeConfirmIdx  int

	// git diff overlay
	showDiff  bool
	diffTitle string
	diffLines []diffLine
	diffList  layout.List

	// startup development-tool check
	showToolSetup       bool
	toolChecks          []devTool
	toolChecking        bool
	toolCheckStartup    bool
	toolCheckRecheck    bool
	toolCheckCh         chan []devTool
	toolInstalling      string
	toolInstallCancel   context.CancelFunc
	autoInstallActive   bool
	toastText           string
	toastAt             time.Time
	toolInstallCh       chan toolInstallResult
	toolInstallLog      string
	toolQueue           []devTool
	toolList            layout.List
	toolVersionCh       chan toolVersionResult
	toolVersionChecking bool
	toolVersionChecked  bool
	toolVersionPending  int
	toolPickCh          chan toolPickResult
	pendingToolKey      string

	// focus management
	focusTag event.Tag

	// shared clickables
	clkBackdrop     widget.Clickable
	clkMenuBackdrop widget.Clickable
	clkBrand        widget.Clickable
	clkWorkspace    widget.Clickable
	clkBeam         widget.Clickable
	clkProblems     widget.Clickable
	clkGit          widget.Clickable
	clkSettings     widget.Clickable
	clkTreeToggle   widget.Clickable
	clkWinMin       widget.Clickable
	clkWinMax       widget.Clickable
	clkWinClose     widget.Clickable

	maximized          bool
	restoreX, restoreY int
	restoreW, restoreH int
	clkTreeClose       widget.Clickable
	clkThemeDark       widget.Clickable
	clkThemeLight      widget.Clickable
	clkKeysClose       widget.Clickable
	clkAboutClose      widget.Clickable
	clkSettingsClose   widget.Clickable
	clkWorkspaceClose  widget.Clickable
	clkSearchClose     widget.Clickable
	clkHoverClose      widget.Clickable

	tabClicks     map[string]*widget.Clickable
	tabClose      map[string]*widget.Clickable
	tabList       layout.List
	treeClicks    map[string]*widget.Clickable
	palClicks     []widget.Clickable
	overlayActs   map[string]*widget.Clickable
	folderCh      chan string
	folderPicking bool

	screenshotPath    string
	hwnd              uintptr
	screenshotStarted bool
	frames            int
	lastCrash         error
	lastWatch         time.Time
	settingsMtime     time.Time

	problems []problem

	// caret placement requested on the command line (-line/-col), applied once
	// the editor has a shaped buffer
	startupLine int
	startupCol  int

	// openFirstPending remembers that startup should open the first plausible
	// file once the background workspace scan has populated workspaceFiles.
	openFirstPending bool

	// diagTab is the tab whose diagnostics were last painted, so switching
	// tabs repaints the new buffer's squiggles without rebuilding them per frame.
	diagTab *Tab

	lsp       *lspService
	lspSynced bool

	debug             *debugController
	debugStartPending bool

	qualityRunning      bool
	qualityStartPending bool
	qualityReqCh        chan struct{}
	qualityCh           chan qualityResult
	hoverStartPending   bool
	qualityProblems     []problem

	// external tool paths resolved for this session (gopls, dlv, staticcheck, rg)
	toolPaths map[string]string

	recents      []string
	wsInput      widget.Editor
	terminalPane *terminalPane

	gitMu             sync.Mutex
	gitRepo           bool
	gitRoot           string
	gitBranch         string
	gitChanges        []gitChange
	gitLocal          []gitBranch
	gitRemote         []gitBranch
	gitErr            string
	gitLoading        bool
	gitLoaded         bool
	gitAhead          int
	gitBehind         int
	gitBusy           bool
	gitFeedback       string
	gitClearPending   bool
	gitSubject        widget.Editor
	gitBody           widget.Editor
	gitList           layout.List
	gitBranchList     layout.List
	gitRefreshPending bool

	// debug panel lists (kept separate so the call stack and the variables pane
	// scroll independently instead of sharing one offset)
	debugFrameList layout.List
	debugVarList   layout.List
}

// problem is one diagnostic row shown in the drawer and counted in the header.
type problem struct {
	Path      string
	Line, Col int    // 1-based line and rune column
	Offset    int    // 1-based rune offset when known, else 0
	Severity  string // error | warning | info
	Message   string
}

// NewApp initializes the workspace, settings and UI tokens.
func NewApp(opts Options) *App {
	a := &App{opts: opts, tabClicks: map[string]*widget.Clickable{}, tabClose: map[string]*widget.Clickable{}, treeClicks: map[string]*widget.Clickable{}, overlayActs: map[string]*widget.Clickable{}, treeExpanded: map[string]bool{}}
	// layout.List defaults to a horizontal axis; every list in lumen scrolls
	// vertically.
	a.treeList.Axis = layout.Vertical
	a.palList.Axis = layout.Vertical
	a.pickerList.Axis = layout.Vertical
	a.diffList.Axis = layout.Vertical
	a.toolList.Axis = layout.Vertical
	a.searchList.Axis = layout.Vertical
	a.settingsList.Axis = layout.Vertical
	a.keysList.Axis = layout.Vertical
	a.gitList.Axis = layout.Vertical
	a.gitBranchList.Axis = layout.Vertical
	a.problemList.Axis = layout.Vertical
	a.recentsList.Axis = layout.Vertical
	a.debugFrameList.Axis = layout.Vertical
	a.debugVarList.Axis = layout.Vertical
	a.folderCh = make(chan string, 1)
	a.diagCh = make(chan struct{}, 1)
	a.uiTasks = make(chan func(), 64)
	a.qualityReqCh = make(chan struct{}, 1)
	a.qualityCh = make(chan qualityResult, 1)
	a.searchReqCh = make(chan searchRequest, 8)
	a.searchResCh = make(chan searchResult, 8)
	a.toolPaths = make(map[string]string, 4)
	a.scanCh = make(chan workspaceScan, 1)
	a.largeCh = make(chan largeIndexResult, 4)
	go a.searchWorker()
	a.toolInstallCh = make(chan toolInstallResult, 8)
	a.toolVersionCh = make(chan toolVersionResult, 8)
	a.toolPickCh = make(chan toolPickResult, 1)
	a.toolCheckCh = make(chan []devTool, 1)
	root := strings.TrimSpace(opts.Root)
	if root == "" && opts.Open != "" {
		p := opts.Open
		if !filepath.IsAbs(p) {
			p, _ = filepath.Abs(p)
		}
		root = filepath.Dir(p)
	}
	a.recents = loadWorkspaceState().Recent
	if root != "" {
		root = filepath.Clean(root)
		a.root = root
		a.setPath = filepath.Join(root, "settings.json")
		st, err := loadSettings(a.setPath)
		if err != nil && !os.IsNotExist(err) {
			a.status = err.Error()
			a.settingsBroken = true
		}
		if os.IsNotExist(err) {
			_ = saveSettings(a.setPath, st)
		}
		a.settings = st
		a.rememberWorkspace(root)
	} else {
		a.settings = defaultSettings()
	}
	a.applyTheme()
	a.wsInput.SingleLine = true
	a.findInput.SingleLine = true
	a.findReplaceIn.SingleLine = true
	a.pickerInput.SingleLine = true
	a.renameInput.SingleLine = true
	a.treePromptInput.SingleLine = true
	a.gitSubject.SingleLine = true
	a.gitBody.SingleLine = false
	if a.drawerHeightDp <= 0 {
		a.drawerHeightDp = 400
	}
	if a.root == "" {
		// The welcome screen explains how to start; a "choose a folder" status
		// implied an open dialog that is not there.
		a.status = ""
	} else {
		a.status = "就绪"
	}
	if a.settings.CheckTools {
		// Detection shells out to `go env` and walks GOPATH, so run it in the
		// background; the startup card appears when the results arrive.
		a.toolCheckStartup = true
		a.refreshToolChecks()
	}
	a.debug = newDebugController()
	a.debug.SetOnEvent(func(msg string) {
		if a.win != nil {
			a.win.Invalidate()
		}
	})
	a.terminalPane = newTerminalPane(a)
	a.lsp = newLSPService(a)
	// Diagnostics arrive on the LSP read loop. Never touch UI state there:
	// queue a redraw and let the frame loop rebuild problems and squiggles.
	a.lsp.SetOnDiagnostics(func(string) {
		select {
		case a.diagCh <- struct{}{}:
		default:
		}
		a.invalidateWindow()
	})
	if a.root != "" {
		// gopls is started lazily when the first Go document opens (see
		// startLSP); merely opening a workspace must not pay for a 300MB
		// language server until it is needed.
		a.scanTree()
		if opts.Open != "" {
			p := opts.Open
			if !filepath.IsAbs(p) {
				p = filepath.Join(root, p)
			}
			a.openFile(p)
		} else {
			a.openFirstPending = !a.openFirstFile()
		}
		if tab := a.activeTab(); tab != nil && opts.Line > 0 {
			// The caret is applied on the second frame: gvcode normalizes the
			// selection during the first layout, which would discard a caret set
			// before the buffer has been shaped.
			a.startupLine, a.startupCol = opts.Line, opts.Col
		}
		a.focusEditor()
	}
	// Startup panel switches for screenshots / deep links.
	switch opts.Panel {
	case "tree":
		if a.root == "" {
			a.showWorkspace = true
		} else {
			a.showTree = true
		}
	case "palette":
		a.openPalette()
	case "search":
		a.showSearch = true
		if opts.Search != "" {
			a.searchInput.SetText(opts.Search)
			a.scheduleSearch()
		}
	case "settings":
		a.showSettings = true
	case "keys":
		a.showKeys = true
	case "workspace":
		a.showWorkspace = true
	case "about":
		a.showAbout = true
	case "menu":
		a.showLogoMenu = true
	case "debug":
		a.showDrawer = true
		a.drawerTab = 3
		a.debugStartPending = true
	case "quality":
		a.showDrawer = true
		a.drawerTab = 0
		a.qualityStartPending = true
	case "hover":
		a.hoverStartPending = true
	case "find", "replace", "goto":
		a.showSearch = false
		switch opts.Panel {
		case "replace":
			a.openReplace()
		case "goto":
			a.openFind(true)
		default:
			a.openFind(false)
		}
		if opts.Search != "" {
			a.findInput.SetText(opts.Search)
			if opts.Panel == "goto" {
				a.gotoLineInput()
			} else {
				a.findQuery = opts.Search
				a.refreshFind()
				a.selectFindMatch(0)
			}
		}
		if opts.Panel == "replace" {
			a.focusTag = &a.findReplaceIn
		} else {
			a.focusTag = &a.findInput
		}
	case "drawer", "terminal":
		a.showDrawer = true
		a.drawerTab = opts.DrawerTab
		if opts.Panel == "terminal" {
			a.drawerTab = 2
			if a.terminalPane != nil {
				a.terminalPane.Focus()
			}
		}
	}
	if opts.Exec != "" && a.terminalPane != nil {
		a.showDrawer = true
		a.drawerTab = 2
		a.terminalPane.RunShell(opts.Exec)
	}
	return a
}

// post queues fn to run on the UI goroutine. Background workers must use this
// instead of touching widgets or App state directly.
func (a *App) post(fn func()) {
	if fn == nil {
		return
	}
	select {
	case a.uiTasks <- fn:
	default:
		// The frame loop drains this channel on every event; a full queue means
		// many workers finished at once. Never block a background goroutine on
		// the UI, but do not drop the update either.
		go func() { a.uiTasks <- fn }()
	}
	a.invalidateWindow()
}

// invalidateWindow wakes the frame loop. Safe to call from any goroutine.
func (a *App) invalidateWindow() {
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) applyTheme() {
	setUILanguage(a.settings.Language)
	a.dark = a.settings.Theme != "light"
	a.ui, a.syn = newUI(a.dark, a.settings.Accent)
	a.th = newMaterialTheme(a.ui)
	a.applyEditorSettings()
	if a.terminalPane != nil {
		// A shell change in settings.json takes effect on the next command.
		a.terminalPane.Reload(a.settings.TerminalShell)
	}
	// Re-tokenize open documents so a live theme switch repaints syntax colors
	// even if the editor kept cached shaped text from the previous palette.
	for _, tab := range a.tabs {
		a.updateTabSyntax(tab)
	}
}

func (a *App) run(w *app.Window) error {
	a.win = w
	// The first swap-chain present can be skipped while Windows is still
	// moving/showing the frameless window. Nudge one extra frame after startup
	// so the editor is never left showing an empty surface.
	time.AfterFunc(1200*time.Millisecond, w.Invalidate)
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			if a.toolInstallCancel != nil {
				a.toolInstallCancel()
			}
			if a.terminalPane != nil {
				a.terminalPane.Close()
			}
			if a.debug != nil {
				_ = a.debug.Stop()
			}
			if a.lsp != nil {
				_ = a.lsp.Stop()
			}
			return e.Err
		case app.Win32ViewEvent:
			if e.Valid() {
				a.hwnd = e.HWND
				go a.fitNativeWindow(e.HWND)
				go installWindowIcon(e.HWND)
			}
		case app.FrameEvent:
			select {
			case path := <-a.folderCh:
				if path != "" {
					a.openWorkspace(path)
				}
			default:
			}
			gtx := app.NewContext(&ops, e)
			// Callbacks queued by background work (LSP requests, git, quality,
			// search) always run here, on the UI goroutine, before layout.
			for n := 0; n < 64; n++ {
				select {
				case fn := <-a.uiTasks:
					if fn != nil {
						fn()
					}
				default:
					n = 64
				}
			}
			select {
			case <-a.qualityReqCh:
				a.runQualityCheck()
			default:
			}
			select {
			case res := <-a.qualityCh:
				a.handleQualityResult(res)
			default:
			}
			for n := 0; n < 8; n++ {
				select {
				case res := <-a.searchResCh:
					a.handleSearchResult(res)
				default:
					n = 8
				}
			}
			select {
			case <-a.diagCh:
				a.updateProblems()
			default:
			}
			if a.startupLine > 0 && a.frames >= 1 {
				if tab := a.activeTab(); tab != nil {
					line := a.startupLine - 1
					col := max(0, a.startupCol-1)
					if off, _ := tab.Editor.ConvertPos(line, col); off >= 0 {
						tab.Editor.SetCaret(off, off)
					}
				}
				a.startupLine = 0
			}
			select {
			case res := <-a.toolInstallCh:
				a.handleToolInstallResult(res)
			default:
			}
			select {
			case res := <-a.toolVersionCh:
				a.handleToolVersionResult(res)
			default:
			}
			select {
			case checks := <-a.toolCheckCh:
				a.handleToolChecks(checks)
			default:
			}
			select {
			case scan := <-a.scanCh:
				a.handleWorkspaceScan(scan)
			default:
			}
			select {
			case res := <-a.largeCh:
				a.handleLargeIndexResult(res)
			default:
			}
			select {
			case res := <-a.toolPickCh:
				a.handleToolPickResult(res)
			default:
			}
			if a.focusTag != nil {
				gtx.Execute(key.FocusCmd{Tag: a.focusTag})
				a.focusTag = nil
			}
			a.handleShortcuts(gtx)
			a.handleOverlayKeys(gtx)
			if gtx.Now.Sub(a.lastWatch) > 800*time.Millisecond {
				a.lastWatch = gtx.Now
				a.pollExternalChanges()
			}
			a.layout(gtx)
			e.Frame(gtx.Ops)
			a.frames++
			if a.qualityStartPending && a.frames == 5 {
				a.qualityStartPending = false
				a.runQualityCheck()
			}
			if a.debugStartPending && a.frames == 5 {
				a.debugStartPending = false
				if tab := a.activeTab(); tab != nil {
					if a.opts.BreakLine > 0 {
						_, _ = a.debug.ToggleBreakpoint(tab.Path, a.opts.BreakLine)
					}
				}
				a.startOrContinueDebug()
			}
			if a.screenshotPath != "" && !a.screenshotStarted {
				a.screenshotStarted = true
				path := a.screenshotPath
				go func() {
					delay := 900 * time.Millisecond
					if a.opts.Panel == "debug" {
						delay = 6 * time.Second
					}
					if a.opts.ShotDelay > 0 {
						delay = time.Duration(a.opts.ShotDelay) * time.Millisecond
					}
					time.Sleep(delay)
					if err := captureWindowPNG(path); err != nil {
						a.lastCrash = err
					}
					time.Sleep(200 * time.Millisecond)
					// app.Main keeps waiting for events after the window closes,
					// so screenshot mode exits the process directly.
					os.Exit(0)
				}()
			}
		}
	}
}

// fitNativeWindow places the OS window on the cursor monitor and sizes it to
// that monitor work area with Gio size hints (maximizing when the requested
// size cannot fit). Moving first lets Windows deliver WM_DPICHANGED so the
// logical size is converted with the target monitor DPI.
func (a *App) fitNativeWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	moveWindowToMonitor(hwnd)
	// Gio's own resizes race with the WM_DPICHANGED the move triggers, so the
	// final geometry is applied with SetWindowPos after the monitor move has
	// fully settled. This keeps the window inside the work area even when the
	// cursor monitor and the creation monitor have different DPI.
	time.AfterFunc(1100*time.Millisecond, func() {
		d := currentDisplay()
		if !d.Valid || hwnd == 0 {
			return
		}
		if isZoomed(hwnd) {
			return
		}
		_, _, lw, lh := d.logical()
		if lw <= 0 || lh <= 0 {
			return
		}
		scale := d.Scale
		if scale < 0.5 {
			scale = 1
		}
		dw, dh := a.opts.Width, a.opts.Height
		if dw > lw-24 {
			dw = lw - 24
		}
		if dh > lh-60 {
			dh = lh - 60
		}
		if dw < 360 {
			dw = 360
		}
		if dh < 260 {
			dh = 260
		}
		clientW := int(float32(dw) * scale)
		clientH := int(float32(dh) * scale)
		outer, client, ok := windowRects(hwnd)
		if !ok {
			return
		}
		frameW := int((outer.Right - outer.Left) - (client.Right - client.Left))
		frameH := int((outer.Bottom - outer.Top) - (client.Bottom - client.Top))
		outerW := clientW + frameW
		outerH := clientH + frameH
		if outerW > d.WorkW || outerH > d.WorkH {
			maximizeWindow(hwnd)
			return
		}
		x := d.WorkX + (d.WorkW-outerW)/2
		y := d.WorkY + (d.WorkH-outerH)/2
		if x < d.WorkX {
			x = d.WorkX
		}
		if y < d.WorkY {
			y = d.WorkY
		}
		resizeWindow(hwnd, x, y, outerW, outerH)
	})
}

// pollExternalChanges reloads settings.json and the active file when another
// editor (or the user) changed them on disk.
func (a *App) pollExternalChanges() {
	a.syncLSPWhenReady()
	if a.hoverStartPending && a.lspReady() {
		a.hoverStartPending = false
		a.requestHover()
	}
	if a.setPath != "" {
		if st, err := os.Stat(a.setPath); err == nil {
			if a.settingsMtime.IsZero() {
				a.settingsMtime = st.ModTime()
			} else if st.ModTime().After(a.settingsMtime) {
				a.settingsMtime = st.ModTime()
				if st2, err := loadSettings(a.setPath); err == nil {
					// Ignore the echo of our own writes: only re-apply when the
					// file really differs from the in-memory settings.
					if reflect.DeepEqual(st2, a.settings) {
						a.settingsMtime = st.ModTime()
					} else {
						a.settings = st2
						a.invalidateToolPaths()
						a.applyTheme()
						a.status = "settings.json 已重新加载"
						a.refreshToolChecks()
					}
				}
			}
		}
	}
	tab := a.activeTab()
	if tab == nil || tab.Dirty || tab.FoldFull != "" || tab.Preview {
		return
	}
	if st, err := os.Stat(tab.Path); err == nil && st.ModTime().After(tab.loadedMtime) {
		data, err := os.ReadFile(tab.Path)
		if err != nil {
			return
		}
		text := string(data)
		if text == tab.Editor.Text() {
			tab.loadedMtime = st.ModTime()
			return
		}
		line, col := tab.Editor.CaretPos()
		tab.Editor.SetText(text)
		if isGoSource(tab.Path) {
			tab.Scan = goScanDiagnostics(text)
		} else {
			tab.Scan = nil
		}
		a.updateTabSyntax(tab)
		tab.loadedMtime = st.ModTime()
		off, _ := tab.Editor.ConvertPos(line, col)
		tab.Editor.SetCaret(off, off)
		// Keep gopls in sync with the externally reloaded buffer, and refresh
		// the problem list/squiggles that were computed from the old text.
		a.changeInLSPText(tab, text)
		a.updateProblems()
		if a.showFind {
			a.refreshFind()
		}
		a.gitRequestRefresh()
		a.status = "文件已在外部修改，已重新加载"
	}
}

// Static key filters are shared across frames; rebuilding these slices every
// frame was pure GC churn in the hot event loop.
var (
	enterKeyFilters = []event.Filter{
		key.Filter{Name: key.NameReturn}, key.Filter{Name: key.NameEnter},
	}
	listKeyFilters = []event.Filter{
		key.Filter{Name: key.NameUpArrow}, key.Filter{Name: key.NameDownArrow},
		key.Filter{Name: key.NameReturn}, key.Filter{Name: key.NameEnter},
	}
	shortcutKeyFilters = []event.Filter{
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: "F1"},
		key.Filter{Name: "S", Required: key.ModShortcut},
		key.Filter{Name: "S", Required: key.ModShortcutAlt},
		key.Filter{Name: "W", Required: key.ModShortcut},
		key.Filter{Name: "E", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "J", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "F", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "H", Required: key.ModShortcut},
		key.Filter{Name: "G", Required: key.ModShortcut},
		key.Filter{Name: "F3", Optional: key.ModShift},
		key.Filter{Name: "F8", Optional: key.ModShift},
		key.Filter{Name: "F2"},
		key.Filter{Name: "F12", Optional: key.ModShift},
		key.Filter{Name: "F12", Required: key.ModShortcut},
		key.Filter{Name: ".", Required: key.ModShortcut},
		key.Filter{Name: "O", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "K", Required: key.ModShortcutAlt, Optional: key.ModShift},
		key.Filter{Name: "`", Required: key.ModShortcut},
		key.Filter{Name: ",", Required: key.ModShortcut},
		key.Filter{Name: "P", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "Q", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "H", Required: key.ModAlt},
		key.Filter{Name: key.NameEnter, Required: key.ModAlt},
		key.Filter{Name: "[", Required: key.ModShortcut | key.ModShift},
		key.Filter{Name: "]", Required: key.ModShortcut | key.ModShift},
		key.Filter{Name: "F12"},
		key.Filter{Name: "F", Required: key.ModShift | key.ModAlt},
		key.Filter{Name: "F5"},
		key.Filter{Name: "F5", Required: key.ModShift},
		key.Filter{Name: "F9"},
		key.Filter{Name: "F10"},
		key.Filter{Name: "F11"},
		key.Filter{Name: "F11", Required: key.ModShift},
	}
)

// shortcutKeyFiltersNoEsc is the global shortcut filter without Escape, used
// while no overlay is visible so Esc still reaches the completion popup.
var shortcutKeyFiltersNoEsc = shortcutKeyFilters[1:]

// handleOverlayKeys drives list navigation for the palette and search panels.
// It runs before the focused text widget sees the event, so Up/Down/Enter do
// not scroll inside the single-line input.
func (a *App) handleOverlayKeys(gtx C) {
	if a.showPicker {
		filters := listKeyFilters
		for {
			ev, ok := gtx.Event(filters...)
			if !ok {
				break
			}
			ke, ok := ev.(key.Event)
			if !ok || ke.State != key.Press {
				continue
			}
			items := a.filteredPickerItems()
			switch ke.Name {
			case key.NameUpArrow:
				if a.pickerSel > 0 {
					a.pickerSel--
				}
			case key.NameDownArrow:
				if a.pickerSel < len(items)-1 {
					a.pickerSel++
				}
			case key.NameReturn, key.NameEnter:
				a.runPickerSelection()
			}
		}
	}
	if a.treePrompt {
		filters := append(append([]event.Filter{}, enterKeyFilters...), key.Filter{Name: key.NameEscape})
		for {
			ev, ok := gtx.Event(filters...)
			if !ok {
				break
			}
			ke, ok := ev.(key.Event)
			if !ok || ke.State != key.Press {
				continue
			}
			if ke.Name == key.NameEscape {
				a.treePrompt = false
				a.focusTag = nil
				a.focusEditor()
				continue
			}
			a.applyTreePrompt()
		}
	}
	if a.showRename {
		filters := enterKeyFilters
		for {
			ev, ok := gtx.Event(filters...)
			if !ok {
				break
			}
			ke, ok := ev.(key.Event)
			if ok && ke.State == key.Press {
				a.applyRename()
			}
		}
	}
	if a.showFind {
		filters := enterKeyFilters
		for {
			ev, ok := gtx.Event(filters...)
			if !ok {
				break
			}
			ke, ok := ev.(key.Event)
			if !ok || ke.State != key.Press {
				continue
			}
			if a.findGoto {
				a.gotoLineInput()
				continue
			}
			// Enter in the replace field replaces the current match; Enter in
			// the query field advances to the next one.
			if gtx.Focused(&a.findReplaceIn) {
				if ke.Modifiers.Contain(key.ModShift) {
					a.replaceFind(true)
				} else {
					a.replaceFind(false)
				}
				continue
			}
			d := 1
			if ke.Modifiers.Contain(key.ModShift) {
				d = -1
			}
			a.findNext(d)
		}
	}
	if a.showPalette {
		filters := listKeyFilters
		for {
			ev, ok := gtx.Event(filters...)
			if !ok {
				break
			}
			ke, ok := ev.(key.Event)
			if !ok || ke.State != key.Press {
				continue
			}
			switch ke.Name {
			case key.NameUpArrow:
				if a.palSel > 0 {
					a.palSel--
				}
			case key.NameDownArrow:
				if a.palSel < len(a.palItems)-1 {
					a.palSel++
				}
			case key.NameReturn, key.NameEnter:
				a.runPaletteSelection()
			}
		}
	}
	if a.showWorkspace {
		filters := enterKeyFilters
		for {
			ev, ok := gtx.Event(filters...)
			if !ok {
				break
			}
			ke, ok := ev.(key.Event)
			if !ok || ke.State != key.Press {
				continue
			}
			path := strings.TrimSpace(a.wsInput.Text())
			if path != "" {
				a.openWorkspace(path)
				a.wsInput.SetText("")
			}
		}
	}
	if a.showSearch {
		filters := enterKeyFilters
		for {
			ev, ok := gtx.Event(filters...)
			if !ok {
				break
			}
			ke, ok := ev.(key.Event)
			if !ok || ke.State != key.Press {
				continue
			}
			if len(a.searchHits) > 0 {
				a.openSearchHit(a.searchHits[0])
			}
		}
	}
}

// --- shortcuts ------------------------------------------------------------

func (a *App) handleShortcuts(gtx C) {
	filters := shortcutKeyFilters
	// Escape belongs to the completion popup and the editor when no overlay is
	// visible; claiming it unconditionally made Esc in the popup do nothing.
	if !a.anyOverlay() && !a.showLogoMenu {
		filters = shortcutKeyFiltersNoEsc
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		shift := ke.Modifiers.Contain(key.ModShift)
		switch {
		case ke.Name == key.NameEscape:
			a.closeTopOverlay()
		case ke.Name == "F1":
			a.openPalette()
		case ke.Name == "S" && ke.Modifiers.Contain(key.ModShortcutAlt):
			a.saveAll()
		case ke.Name == "S" && ke.Modifiers.Contain(key.ModShortcut):
			a.saveActive()
		case ke.Name == "F" && ke.Modifiers.Contain(key.ModShortcut) && !shift:
			a.openFind(false)
		case ke.Name == "H" && ke.Modifiers.Contain(key.ModShortcut):
			a.openReplace()
		case ke.Name == "G" && ke.Modifiers.Contain(key.ModShortcut):
			a.openFind(true)
		case ke.Name == "F3":
			d := 1
			if shift {
				d = -1
			}
			a.findNext(d)
		case ke.Name == "F8":
			d := 1
			if shift {
				d = -1
			}
			a.gotoProblem(d)
		case ke.Name == "W" && ke.Modifiers.Contain(key.ModShortcut):
			a.closeActiveTab()
		case ke.Name == "E" && ke.Modifiers.Contain(key.ModShortcut) && shift:
			if a.showTree {
				a.showTree = false
			} else {
				a.closeAllOverlays()
				a.showTree = true
				a.treeQuery = ""
				a.treeInput.SetText("")
				a.rebuildTreeRows()
				a.focusTag = &a.treeInput
			}
		case ke.Name == "J" && ke.Modifiers.Contain(key.ModShortcut):
			if a.showDrawer && a.drawerTab == 0 {
				a.showDrawer = false
			} else {
				a.closeAllOverlays()
				a.showDrawer = true
				a.drawerTab = 0
			}
		case ke.Name == "F" && ke.Modifiers.Contain(key.ModShortcut) && shift:
			if a.showSearch {
				a.showSearch = false
			} else {
				a.closeAllOverlays()
				a.showSearch = true
				a.searchInput.SetText("")
				a.focusTag = &a.searchInput
			}
		case ke.Name == "O" && ke.Modifiers.Contain(key.ModShortcut):
			if shift {
				a.openWorkspacePicker()
			} else {
				a.pickFolderAsync()
			}
		case ke.Name == "K" && ke.Modifiers.Contain(key.ModShortcutAlt):
			a.showKeys = !a.showKeys
		case ke.Name == "`" && ke.Modifiers.Contain(key.ModShortcut):
			a.showDrawer = !a.showDrawer
			a.drawerTab = 2
			if a.showDrawer && a.terminalPane != nil {
				a.terminalPane.Focus()
			}
		case ke.Name == "," && ke.Modifiers.Contain(key.ModShortcut):
			a.showSettings = !a.showSettings
		case ke.Name == "P" && ke.Modifiers.Contain(key.ModShortcut):
			a.openPalette()
		case ke.Name == "H" && ke.Modifiers.Contain(key.ModAlt):
			a.requestHover()
		case ke.Name == key.NameEnter && ke.Modifiers.Contain(key.ModAlt):
			a.openImportAtCaret(gtx)
		case ke.Name == "Q" && ke.Modifiers.Contain(key.ModShortcut):
			a.closeAllOverlays()
			a.showDrawer = true
			a.drawerTab = 0
			a.runQualityCheck()
		case ke.Name == "[" && ke.Modifiers.Contain(key.ModShortcut) && shift:
			a.foldAtCaret()
		case ke.Name == "]" && ke.Modifiers.Contain(key.ModShortcut) && shift:
			a.unfoldAllFolds()
		case ke.Name == "F2":
			a.openRename()
		case ke.Name == "F12" && ke.Modifiers.Contain(key.ModShift):
			a.openReferences()
		case ke.Name == "F12" && ke.Modifiers.Contain(key.ModShortcut):
			a.openSymbols()
		case ke.Name == "F12":
			a.goToDefinition()
		case ke.Name == "." && ke.Modifiers.Contain(key.ModShortcut):
			a.openCodeActions()
		case ke.Name == "F" && ke.Modifiers.Contain(key.ModShift) && ke.Modifiers.Contain(key.ModAlt):
			a.formatActive()
		case ke.Name == "F5" && ke.Modifiers.Contain(key.ModShift):
			a.stopDebug()
		case ke.Name == "F5":
			a.startOrContinueDebug()
		case ke.Name == "F9":
			a.debugToggleBreakpoint()
		case ke.Name == "F10":
			a.debugStep(a.debug.Next)
		case ke.Name == "F11" && ke.Modifiers.Contain(key.ModShift):
			a.debugStep(a.debug.StepOut)
		case ke.Name == "F11":
			a.debugStep(a.debug.StepIn)
		}
	}
}

func (a *App) toggleTheme() {
	if a.settings.Theme == "light" {
		a.settings.Theme = "dark"
	} else {
		a.settings.Theme = "light"
	}
	a.applyTheme()
	a.persistSettings()
}

func (a *App) closeTopOverlay() {
	if a.showImportPopup {
		a.closeImportPopup()
		return
	}
	if a.treePrompt {
		a.treePrompt = false
		a.focusTag = nil
		a.focusEditor()
		return
	}
	if a.treeConfirm {
		a.treeConfirm = false
		a.focusEditor()
		return
	}
	if a.treeMenu {
		a.treeMenu = false
		return
	}
	if a.showLogoMenu {
		a.showLogoMenu = false
		return
	}
	// Match the drawing precedence in overlayCards: close the card that is
	// actually on top, not whichever flag happens to be checked first.
	switch {
	case a.showToolSetup:
		a.showToolSetup = false
	case a.showDiff:
		a.showDiff = false
	case a.showCloseConfirm:
		a.showCloseConfirm = false
	case a.showRename:
		a.showRename = false
	case a.showPicker:
		a.showPicker = false
	case a.showFind:
		a.closeFind()
	case a.showPalette:
		a.showPalette = false
	case a.showTree:
		a.showTree = false
	case a.showSearch:
		a.showSearch = false
	case a.showSettings:
		a.showSettings = false
	case a.showKeys:
		a.showKeys = false
	case a.showWorkspace:
		a.showWorkspace = false
	case a.showAbout:
		a.showAbout = false
	case a.showHover:
		a.showHover = false
	case a.showDrawer:
		a.showDrawer = false
	default:
		return
	}
	if !a.anyOverlay() {
		a.focusEditor()
	}
}

// focusEditor returns keyboard focus to the active document. Gio's key input
// follows focus, so after closing an overlay the editor must own it again or
// typing appears dead until the user clicks in the buffer.
func (a *App) focusEditor() {
	tab := a.activeTab()
	if tab == nil {
		return
	}
	if tab.Large != nil {
		a.focusTag = &tab.Large.keyTag
		return
	}
	if tab.Editor != nil {
		a.focusTag = tab.Editor
	}
}

func (a *App) openPalette() {
	a.closeAllOverlays()
	a.showPalette = true
	a.palInput.SetText("")
	a.palSel = 0
	a.palList.ScrollTo(0)
	a.refreshPalette()
	a.focusTag = &a.palInput
}

// --- top-level layout -----------------------------------------------------

func (a *App) layout(gtx C) D {
	fillMax(gtx, a.ui.Bg)
	a.tickFeedback(gtx)
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D { return a.mainColumn(gtx) }),
		layout.Stacked(func(gtx C) D { return a.overlayLayer(gtx) }),
		layout.Stacked(func(gtx C) D { return a.logoMenuLayer(gtx) }),
		layout.Stacked(func(gtx C) D { return a.toastLayer(gtx) }),
	)
}

func (a *App) mainColumn(gtx C) D {
	sz := gtx.Constraints.Max
	gtx.Constraints = layout.Exact(sz)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.header(gtx) }),
		layout.Rigid(func(gtx C) D { return a.tabBar(gtx) }),
		layout.Flexed(1, func(gtx C) D { return a.editorArea(gtx) }),
		layout.Rigid(func(gtx C) D { return a.statusBar(gtx) }),
	)
}

// --- palette model --------------------------------------------------------

type palItem struct {
	Label    string
	Detail   string
	Category string
	SortKey  string
	Run      func()
}

// --- tree model -----------------------------------------------------------

type treeRow struct {
	Path     string
	Name     string
	Depth    int
	Dir      bool
	Expanded bool
}

// --- small helpers --------------------------------------------------------

func (a *App) activeTab() *Tab {
	if a.active >= 0 && a.active < len(a.tabs) {
		return a.tabs[a.active]
	}
	return nil
}

func (a *App) rel(p string) string {
	if r, err := filepath.Rel(a.root, p); err == nil && !strings.HasPrefix(r, "..") {
		return filepath.ToSlash(r)
	}
	return p
}

func (a *App) clickableMap(m map[string]*widget.Clickable, key string) *widget.Clickable {
	if m[key] == nil {
		m[key] = &widget.Clickable{}
	}
	return m[key]
}

func (a *App) overlayAction(key string) *widget.Clickable {
	return a.clickableMap(a.overlayActs, key)
}

func (a *App) ensureTabMaps(t *Tab) (*widget.Clickable, *widget.Clickable) {
	if a.tabClicks[t.Path] == nil {
		a.tabClicks[t.Path] = &widget.Clickable{}
	}
	if a.tabClose[t.Path] == nil {
		a.tabClose[t.Path] = &widget.Clickable{}
	}
	return a.tabClicks[t.Path], a.tabClose[t.Path]
}

func (a *App) treeClick(p string) *widget.Clickable {
	if a.treeClicks[p] == nil {
		a.treeClicks[p] = &widget.Clickable{}
	}
	return a.treeClicks[p]
}
