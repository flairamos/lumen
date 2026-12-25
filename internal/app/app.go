package app

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/gesture"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/oligo/gvcode"

	"lumen/internal/lsp"
)

// Options are the command-line startup options.
type Options struct {
	Root       string
	Fresh      bool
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
	Theme        string `json:"theme"`
	SidebarWidth int    `json:"sidebarWidth,omitempty"`
	PanelHeight  int    `json:"panelHeight,omitempty"`
	Language     string `json:"language,omitempty"`
	Accent       string `json:"accent"`
	FontSize     int    `json:"fontSize"`
	TabSize      int    `json:"tabSize"`
	// Keybindings overrides command defaults, e.g. {"file.save":"Ctrl+Shift+S"}.
	// An empty string unbinds the command.
	Keybindings     map[string]string `json:"keybindings,omitempty"`
	LineNumbers     bool              `json:"lineNumbers"`
	WordWrap        bool              `json:"wordWrap"`
	FormatOnSave    bool              `json:"formatOnSave"`
	QualityOnSave   bool              `json:"qualityOnSave"`
	CheckTools      bool              `json:"checkTools"`
	GoplsPath       string            `json:"goplsPath"`
	DlvPath         string            `json:"dlvPath"`
	StaticcheckPath string            `json:"staticcheckPath"`
	RipgrepPath     string            `json:"ripgrepPath"`
	TerminalShell   string            `json:"terminalShell"`
	AutoInstall     bool              `json:"autoInstallTools"`
	RecentFiles     []string          `json:"recentFiles"`
	// DebugArgs/DebugEnv are passed to the debugged program (Delve launch
	// request). Optional; empty means "no arguments / inherit the environment".
	DebugArgs []string          `json:"debugArgs,omitempty"`
	DebugEnv  map[string]string `json:"debugEnv,omitempty"`
}

func defaultSettings() Settings {
	return Settings{
		Theme: "dark", SidebarWidth: 260, PanelHeight: 280,
		Language: "zh", Accent: defaultAccent, FontSize: 13, TabSize: 4,
		LineNumbers: true, WordWrap: false, FormatOnSave: true,
		QualityOnSave: false, CheckTools: false, AutoInstall: false,
		TerminalShell: "",
	}
}

// stripToolPaths clears the executables Lumen launches. These paths are
// user-level only: a workspace settings.json ships with the repository, so
// honouring its paths would run an attacker's binary as soon as a Go file is
// opened.
func (s Settings) stripToolPaths() Settings {
	s.GoplsPath = ""
	s.DlvPath = ""
	s.StaticcheckPath = ""
	s.RipgrepPath = ""
	s.TerminalShell = ""
	return s
}

// withUserToolPaths restores the executable paths from the user-level file
// after an untrusted (workspace) load stripped them, so the user's own tool
// paths keep working while a folder is open.
func withUserToolPaths(s Settings) Settings {
	u := loadUserSettings()
	s.GoplsPath = u.GoplsPath
	s.DlvPath = u.DlvPath
	s.StaticcheckPath = u.StaticcheckPath
	s.RipgrepPath = u.RipgrepPath
	s.TerminalShell = u.TerminalShell
	return s
}

// declaredToolPaths counts the executable paths a settings file asks for. The
// workspace loader ignores them; the count drives the notice shown to the user.
func declaredToolPaths(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var raw struct {
		GoplsPath       string `json:"goplsPath"`
		DlvPath         string `json:"dlvPath"`
		StaticcheckPath string `json:"staticcheckPath"`
		RipgrepPath     string `json:"ripgrepPath"`
		TerminalShell   string `json:"terminalShell"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return 0
	}
	n := 0
	for _, v := range []string{raw.GoplsPath, raw.DlvPath, raw.StaticcheckPath, raw.RipgrepPath, raw.TerminalShell} {
		if strings.TrimSpace(v) != "" {
			n++
		}
	}
	return n
}

// normalizeTerminalShell accepts only the shells Lumen knows how to launch: a
// bare well-known name, or an absolute path to an existing executable picked by
// the user. A settings file or an environment variable is not a code execution
// vector: an arbitrary program here would be started on the first frame that
// draws the terminal. A bare unknown name is refused rather than looked up, and
// a relative path is refused because it would resolve against whatever
// directory Lumen happened to be started from.
func normalizeTerminalShell(shell string) string {
	shell = strings.TrimSpace(shell)
	if shell == "" {
		return ""
	}
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(shell), ".exe"))
	if !strings.ContainsAny(shell, `\/`) {
		switch base {
		case "powershell", "pwsh", "cmd", "bash":
			return shell
		}
		return ""
	}
	if !filepath.IsAbs(shell) {
		return ""
	}
	if st, err := os.Stat(shell); err == nil && !st.IsDir() {
		return shell
	}
	return ""
}

// invalidShellSetting returns a status-bar message for a configured shell that
// normalizeTerminalShell refused, or "" when nothing invalid is configured. It
// lets the UI explain the fallback instead of silently starting another shell
// than the one that was asked for.
func invalidShellSetting(setting string) string {
	if env := strings.TrimSpace(os.Getenv("LUMEN_SHELL")); env != "" && normalizeTerminalShell(env) == "" {
		return "LUMEN_SHELL 无效，已回退到自动检测：" + env
	}
	if setting = strings.TrimSpace(setting); setting != "" && normalizeTerminalShell(setting) == "" {
		return "设置的终端 shell 无效，已回退到自动检测：" + setting
	}
	return ""
}

// loadSettings reads and normalises a settings file. trusted must be false for
// a workspace file: its executable paths are dropped rather than applied.
func loadSettings(path string, trusted bool) (Settings, error) {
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
	if s.SidebarWidth < 180 || s.SidebarWidth > 480 {
		s.SidebarWidth = 260
	}
	if s.PanelHeight < 140 || s.PanelHeight > 900 {
		s.PanelHeight = 280
	}
	// Migrate the previous amber default to the Aurora jade default; explicit
	// user-chosen accents are preserved.
	if strings.EqualFold(strings.TrimSpace(s.Accent), legacyDefaultAccent) {
		s.Accent = defaultAccent
	}
	if _, _, _, ok := parseAccent(s.Accent); !ok {
		s.Accent = defaultAccent
	}
	if s.FontSize < 9 || s.FontSize > 32 {
		s.FontSize = 13
	}
	if s.TabSize < 1 || s.TabSize > 8 {
		s.TabSize = 4
	}
	s.TerminalShell = normalizeTerminalShell(s.TerminalShell)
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
	if !trusted {
		s = s.stripToolPaths()
	}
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
func (a *App) syncLSPConfig() {
	if a.lsp != nil {
		a.lsp.setConfig(a.root, a.settings.GoplsPath, a.settings.TabSize)
	}
}

func (a *App) persistSettings() {
	a.syncLSPConfig()
	if a.settingsBroken {
		a.status = "settings.json 解析失败，已保留原文件"
		return
	}
	userPath := userSettingsPath()
	path := a.setPath
	if a.win == nil && path == "" {
		// Headless tests and tools (no window, no workspace settings file)
		// must never rewrite the real user-level settings just by exercising
		// openFile / rememberRecent / settings actions.
		return
	}
	if a.root != "" && path == "" {
		// A workspace is open but has no settings file attached (synthetic
		// roots in tests, or a workspace still loading). Never fall back to the
		// user-level file here: recent files from throwaway workspaces would
		// otherwise overwrite the user's real preferences.
		return
	}
	if a.root == "" || path == "" {
		path = userPath
	}
	out := a.settings
	if path != userPath {
		// Keep executable paths out of the workspace file entirely; they live
		// in the user-level file so opening a folder cannot change what runs.
		out = out.stripToolPaths()
	}
	if err := saveSettings(path, out); err != nil {
		a.status = "保存设置失败: " + err.Error()
		return
	}
	if path != userPath {
		if err := saveToolPaths(a.settings); err != nil {
			a.status = "保存工具路径失败: " + err.Error()
		}
	}
}

// saveToolPaths writes only the executable-path fields into the user-level
// settings file, leaving the rest of that file as it is.
func saveToolPaths(s Settings) error {
	path := userSettingsPath()
	u, err := loadSettings(path, true)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	u.GoplsPath = s.GoplsPath
	u.DlvPath = s.DlvPath
	u.StaticcheckPath = s.StaticcheckPath
	u.RipgrepPath = s.RipgrepPath
	u.TerminalShell = s.TerminalShell
	return saveSettings(path, u)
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
	importClickTags map[int]*eventTag

	Path                  string
	Editor                *gvcode.Editor
	Dirty                 bool
	Markers               map[int]runMarker
	Scan                  []scanDiagnostic
	CursorLine, CursorCol int
	loadedMtime           time.Time
	loadedHash            [32]byte
	hashReady             bool
	importsGen            int
	DraftFile             string
	compl                 *tabCompletion
	FoldFull              string
	Folds                 []foldRange
	FoldOrigLines         []int
	FoldBlocksText        string
	FoldBlocks            []foldRange
	layoutReleased        bool
	inactiveSince         time.Time

	// Breadcrumb document symbols, refreshed lazily by refreshSymbolBreadcrumbs.
	Symbols        []lsp.DocumentSymbol
	SymbolsAt      time.Time
	SymbolsSeq     int
	SymbolsLoading bool
}

func (t *Tab) Name() string { return pathBase(t.Path) }

// editorGroup is one split pane with its own tab strip and active tab. The
// App.tabs/active fields are an alias of the active group so older code paths
// and tests keep working.
type editorGroup struct {
	tabs   []*Tab
	active int
	list   layout.List
}

// App is the editor state and event loop state.
type App struct {
	opts Options

	ui   UI
	syn  Syntax
	th   *material.Theme
	dark bool

	state          workspaceState
	savedWindow    *windowGeometry
	restoreSession *sessionState
	settings       Settings
	setPath        string
	root           string
	status         string

	// settingsBroken is set when settings.json exists but cannot be parsed; it
	// suppresses writes so the user's file is not silently overwritten.
	settingsBroken   bool
	goModPath        string
	goModMtime       time.Time
	externalWarnPath string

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

	tabs            []*Tab
	active          int
	groups          []*editorGroup
	activeGroup     int
	renderingGroup  int
	splitVertical   bool
	tabDrags        map[string]*gesture.Drag
	tabDragPath     string
	tabDragLastX    int
	tabDragSuppress bool
	tabMenu         bool
	tabMenuIdx      int
	tabMenuX        int
	tabMenuY        int
	tabHits         map[int]image.Rectangle
	tabBarTag       eventTag

	// Terminal "+" popover: a lightweight menu anchored under the button,
	// dismissed by a backdrop click or Escape.
	termShellMenu        bool
	termShellMenuX       int
	termShellMenuY       int
	termShellMenuAt      time.Time
	clkTermShellBackdrop widget.Clickable

	// Panel context menus dismiss on an outside press. panelMenuDismissTag is
	// the full-window pass-through area that observes the press; menuCardTag is
	// registered by every context-menu card so a press on the card itself is
	// not mistaken for an outside click. panelMenuSnap is the per-frame
	// snapshot of which menus were already open before the frame laid out.
	panelMenuDismissTag eventTag
	menuCardTag         eventTag
	panelMenuSnap       []panelMenuSnapshot
	panelMenuCache      []panelMenuEntry

	win *app.Window

	// Workbench shell.
	showSidebar       bool
	sidebarTab        int // 0 explorer, 1 search, 2 source control, 3 debug
	sidebarResizeTag  eventTag
	sidebarResizing   bool
	sidebarResizeFrom int
	sidebarResizeW    int
	panelHeightDp     float32
	panelResizeTag    eventTag
	panelResizing     bool
	panelResizeFrom   int
	panelResizeH      int

	// overlays (the bottom panel is persistent chrome, not an overlay)
	showPalette          bool
	showSettings         bool
	showKeys             bool
	showWorkspace        bool
	showWorkspaceConfirm bool
	pendingWorkspace     string
	showAbout            bool
	showDrawer           bool
	showHover            bool
	showSignature        bool
	signatureText        string
	signatureSeq         int
	signatureTimerSeq    int
	showLogoMenu         bool
	hoverText            string
	drawerTab            int // 0 problems, 1 git, 2 terminal, 3 debug, 4 tests

	// tree
	treeExpanded    map[string]bool
	treeQuery       string
	treeInput       widget.Editor
	treeList        layout.List
	sidebarGitList  layout.List
	gitListTag      eventTag
	gitMenu         bool
	gitMenuChange   gitChange
	gitMenuStaged   bool
	gitMenuConflict bool
	gitMenuX        int
	gitMenuY        int
	gitSelectedPath string
	// Multi-selection of the change list (see git_multiselect.go). Like the
	// menu state around them, these are owned by the UI goroutine.
	gitSelRows         map[string]bool // selected rows, by gitRowKey
	gitSelAnchor       int             // index of the last plain/Ctrl-clicked row
	gitSelAnchorKey    string          // its key, or "" once that row is gone
	gitListRows        []gitListRow    // the rows of the current frame, for ranges
	gitHeaderTag       eventTag
	gitHeaderMenu      bool
	gitHeaderMenuX     int
	gitHeaderMenuY     int
	gitHunkMenu        bool
	gitHunkMenuX       int
	gitHunkMenuY       int
	gitHunkPatch       string
	gitHunkLabel       string
	gitHunkStaged      bool
	gitBranchListTag   eventTag
	gitBranchMenu      bool
	gitBranchMenuValue gitBranch
	gitBranchMenuX     int
	gitBranchMenuY     int
	gitHeaderPx        int // measured branch-header height, reused next frame
	gitBranchHeaderPx  int // measured sidebar "分支" header height, reused next frame
	gitBranchSelected  string
	treeRows           []treeRow
	treeListTag        eventTag
	treeSelected       string
	treeRebuildPending bool
	treeMenu           bool
	treeMenuPath       string
	treeMenuDir        bool
	treeMenuX          int
	treeMenuY          int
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
	palInput            widget.Editor
	palQuery            string
	palSel              int
	palItems            []palItem
	palList             layout.List
	settingsList        layout.List
	settingsInput       widget.Editor
	settingsFilter      string
	settingsMatchCount  int
	settingsVisibleRows int
	keysList            layout.List

	// search overlay
	searchInput        widget.Editor
	searchQuery        string
	searchRaw          string
	searchEngine       string
	searchHits         []searchHit
	searchList         layout.List
	searchSeq          int
	searchPending      bool
	searchCase         bool
	searchWhole        bool
	searchRegex        bool
	searchExpanded     map[string]bool
	searchExpandRev    int
	searchReplaceOpen  bool
	searchReplaceInput widget.Editor
	searchReplacing    bool
	// searchRowsCache memoizes the flattened result rows between frames. The
	// search sidebar rebuilds its group map on every paint otherwise, which
	// allocated on each frame while results were visible.
	searchRowsCache []searchRow
	searchRowsKey   searchRowsKey
	searchRowsRev   int

	// structured go test runner (JSON output)
	testRows    []goTestRow
	testList    layout.List
	testRunning bool
	testCancel  context.CancelFunc
	testLabel   string
	testSeq     int
	searchReqCh chan searchRequest
	searchResCh chan searchResult

	// problems drawer list (separate from the tree so their scroll offsets do
	// not fight each other)
	problemList   layout.List
	recentsList   layout.List
	welcomeScroll layout.List
	// Welcome page cache: existence checks are throttled instead of running
	// os.Stat for every row on every frame.
	welcomeFiles      []string
	welcomeWorkspaces []string
	welcomeCacheAt    time.Time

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
	showPicker     bool
	pickerTitle    string
	pickerItems    []pickerItem
	pickerSel      int
	pickerList     layout.List
	pickerInput    widget.Editor
	pickerLive     bool
	pickerQuery    string
	pickerSeq      int
	pickerLoading  bool
	pickerErr      string
	showRename     bool
	renameInput    widget.Editor
	renameLine     int
	renameCol      int
	renameBaseline editBaseline

	// diagnostics refresh from the gopls read loop
	diagCh chan struct{}

	// uiTasks carries closures produced by background work (LSP requests, git
	// diffs, quality runs, tool checks) back to the frame loop. Gio widgets and
	// App state must only be touched on the UI goroutine, so workers post a
	// closure here instead of mutating state themselves.
	uiTasks chan func()

	// unsaved tab close confirmation
	showCloseConfirm    bool
	closeConfirmIdx     int
	showAppCloseConfirm bool
	showSaveConflict    bool
	saveConflictTab     *Tab
	saveConflictTabs    []*Tab
	saveConflictAll     bool
	showGitPrompt       bool
	gitPromptTitle      string
	gitPromptHint       string
	gitPromptInput      widget.Editor
	gitPromptAction     func(string)
	showGitConfirm      bool
	gitConfirmTitle     string
	gitConfirmMessage   string
	gitConfirmDanger    bool
	gitConfirmAction    func()
	drafts              []draftEntry

	// git diff overlay
	showDiff  bool
	diffTitle string
	diffLines []diffLine
	diffList  layout.List

	// Git merge editor overlay.
	mergeOpen bool
	mergeBusy bool
	// mergeSeq guards the async read in openMergeEditor against a second open
	// or a close that happened while git show was still running.
	mergeSeq       uint64
	mergePath      string
	mergeTitle     string
	mergeSource    string
	mergeBaseHash  [32]byte
	mergeCRLF      bool
	mergeBaseAvail bool
	mergeStatus    string
	mergeResult    widget.Editor
	mergeOurs      widget.Editor
	mergeTheirs    widget.Editor
	// startup development-tool check

	toolChecks        []devTool
	toolChecking      bool
	toolCheckStartup  bool
	toolCheckRecheck  bool
	toolCheckCh       chan []devTool
	toolInstalling    string
	toolInstallCancel context.CancelFunc
	autoInstallActive bool
	toastText         string
	toastAt           time.Time
	tipText           string
	tipTab            int
	// layoutCompact mirrors the last workbench frame's width class so actions
	// outside layout (opening a file, revealing a path) know whether the
	// sidebar is an overlay drawer that should close after a selection.
	layoutCompact  bool
	toolInstallCh  chan toolInstallResult
	toolInstallLog string
	toolQueue      []devTool

	toolVersionCh       chan toolVersionResult
	toolVersionChecking bool
	toolVersionChecked  bool
	toolVersionPending  int
	toolPickCh          chan toolPickResult
	pendingToolKey      string

	// command registry and resolved keymap (palette, shortcuts, extensions)
	cmds          *commandRegistry
	keymap        resolvedKeymap
	keyCaptureID  string
	clearFocus    bool
	clipboardText string

	// overlayCache holds the built overlay table and the cached shortcut
	// groups. Both are rebuilt only when their inputs change.
	overlayCache []overlayEntry
	keyHelpCache []keyHelpGroup

	// keyConflicts lists the user bindings that were refused because another
	// command already owns the chord.
	keyConflicts     []keyConflict
	keyConflictCount int

	// focus management
	focusTag event.Tag

	// shared clickables
	clkBackdrop     widget.Clickable
	clkCard         widget.Clickable
	clkMenuBackdrop widget.Clickable
	clkBrand        widget.Clickable
	clkBeam         widget.Clickable
	clkTreeToggle   widget.Clickable
	clkPanelToggle  widget.Clickable
	clkWinMin       widget.Clickable
	clkWinMax       widget.Clickable
	clkWinClose     widget.Clickable

	maximized          bool
	restoreX, restoreY int
	restoreW, restoreH int
	clkThemeDark       widget.Clickable
	clkThemeLight      widget.Clickable
	clkKeysClose       widget.Clickable
	clkAboutClose      widget.Clickable
	clkSettingsClose   widget.Clickable
	clkWorkspaceClose  widget.Clickable
	clkHoverClose      widget.Clickable

	tabClicks     map[string]*widget.Clickable
	tabClose      map[string]*widget.Clickable
	tabList       layout.List
	treeClicks    map[string]*widget.Clickable
	treeClickSeen map[string]struct{}
	tabDragSeen   map[string]struct{}
	palClicks     []widget.Clickable
	overlayActs   map[string]*widget.Clickable
	folderCh      chan string
	folderPicking bool
	fileCh        chan string
	filePicking   bool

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
	qualitySeq          int
	qualityRoot         string
	qualityFailed       bool
	qualityNote         string
	hoverStartPending   bool
	qualityProblems     []problem

	// external tool paths resolved for this session (gopls, dlv, staticcheck, rg)
	toolPaths map[string]string

	recents      []string
	wsInput      widget.Editor
	terminalPane *terminalPane
	terminals    []*terminalPane
	terminalIdx  int

	gitMu sync.Mutex
	// gitGen increments whenever the workspace's git snapshot is cleared, and
	// gitActionGen records the generation the running action belongs to. Stale
	// background results must not touch the new workspace's loading/busy flags.
	gitGen            uint64
	gitActionGen      uint64
	gitRepo           bool
	gitRoot           string
	gitBranch         string
	gitChanges        []gitChange
	gitLocal          []gitBranch
	gitRemote         []gitBranch
	gitErr            string
	gitSequencer      string
	gitLoading        bool
	gitLoaded         bool
	gitAhead          int
	gitBehind         int
	gitBusy           bool
	gitFeedback       string
	gitTruncated      bool
	gitClearPending   bool
	gitSubject        widget.Editor
	gitBody           widget.Editor
	gitList           layout.List
	gitBranchList     layout.List
	gitRefreshPending bool
	// gitView selects the source-control sub-page: gitViewChanges,
	// gitViewHistory or gitViewStash. It replaces the old history-mode bool so
	// the panel switch can offer all three pages from one segmented control.
	gitView int

	// Inline diff preview expanded inside the change list (S1). The raw diff is
	// kept so a hunk can be turned into an exact patch without re-running git.
	gitInlinePath    string
	gitInlineOrig    string
	gitInlineStaged  bool
	gitInlineRaw     string
	gitInlineHunks   []diffPatchHunk
	gitInlineStyled  []styledDiffLine
	gitInlineLoading bool
	gitInlineSeq     int
	gitInlineList    layout.List

	// Amend state (S3). gitAmendSeq invalidates a late `git log -1` result if
	// the checkbox was toggled off while it ran.
	gitAmend    bool
	gitAmendSeq int

	// Stash panel state (S4).
	gitStash        []gitStashEntry
	gitStashErr     string
	gitStashLoading bool
	gitStashAt      time.Time
	gitStashSeq     int
	gitStashList    layout.List
	gitStashListTag eventTag
	gitStashMenu    bool
	gitStashMenuX   int
	gitStashMenuY   int
	gitStashMenuVal gitStashEntry

	// GitLens-style history and blame state.
	gitHistory        []gitCommit
	gitHistoryPath    string
	gitHistoryErr     string
	gitHistoryLoading bool
	gitHistorySeq     int
	gitHistoryAt      time.Time
	gitHistoryList    layout.List
	gitStashSel       string
	gitBlame          gitBlameInfo
	gitBlamePath      string
	gitBlameLine      int
	gitBlameLoading   bool
	gitBlameSeq       int
	gitBlameAt        time.Time
	gitBlameRetryAt   time.Time

	// History filters and paging (S5). The three editors hold the draft; the
	// Ref/Author/Grep strings are the applied filter the visible rows used.
	gitHistoryRef      string
	gitHistoryAuthor   string
	gitHistoryGrep     string
	gitHistoryRefIn    widget.Editor
	gitHistoryAuthorIn widget.Editor
	gitHistoryGrepIn   widget.Editor
	gitHistoryDraft    gitHistoryFilter
	gitHistoryDirty    bool
	gitHistoryFilterAt time.Time
	gitHistoryMore     bool
	gitHistoryPending  bool
	gitHistoryGraph    gitGraph
	gitHistorySel      string
	gitHistoryListTag  eventTag
	gitHistoryMenu     bool
	gitHistoryMenuX    int
	gitHistoryMenuY    int
	gitHistoryMenuVal  gitCommit
	// Commit whose patch the history panel shows in its detail pane, and the
	// request counter that drops a late answer for an earlier selection.
	gitCommitDetail    gitCommitDetail
	gitCommitDetailSeq int
	gitDetailList      layout.List

	// Whole-file blame overlay (S6).
	showBlame      bool
	blameTitle     string
	blameRows      []gitBlameLine
	blameErr       string
	blameLoading   bool
	blameTruncated bool
	blameSeq       int
	blameList      layout.List

	// debug panel lists (kept separate so the call stack and the variables pane
	// scroll independently instead of sharing one offset)
	debugFrameList  layout.List
	debugVarList    layout.List
	debugExpanded   map[int]bool
	debugWatches    []string
	debugWatchVals  map[string]string
	debugWatchSeq   int
	debugEvalInput  widget.Editor
	debugEvalResult string
	debugEvalErr    string
}

// problem is one diagnostic row shown in the drawer and counted in the header.
type problem struct {
	Path      string
	Line, Col int    // 1-based line and rune column
	Offset    int    // 1-based rune offset when known, else 0
	Severity  string // error | warning | info
	Message   string
}

// initListAxes turns every scrolling list vertical. layout.List defaults to a
// horizontal axis, so a zero-value App (headless tests) must call this too or
// its rows are laid out sideways and never sit where a test clicks.
func (a *App) initListAxes() {
	for _, l := range []*layout.List{
		&a.treeList, &a.palList, &a.pickerList, &a.diffList, &a.searchList,
		&a.testList, &a.settingsList, &a.keysList, &a.gitList, &a.gitBranchList,
		&a.gitInlineList, &a.gitStashList, &a.sidebarGitList, &a.gitHistoryList,
		&a.gitDetailList, &a.blameList, &a.problemList, &a.recentsList, &a.welcomeScroll,
		&a.debugFrameList, &a.debugVarList,
	} {
		l.Axis = layout.Vertical
	}
}

// NewApp initializes the workspace, settings and UI tokens.
func NewApp(opts Options) *App {
	a := &App{opts: opts, tabClicks: map[string]*widget.Clickable{}, tabClose: map[string]*widget.Clickable{}, treeClicks: map[string]*widget.Clickable{}, overlayActs: map[string]*widget.Clickable{}, treeExpanded: map[string]bool{}}
	a.initListAxes()
	a.folderCh = make(chan string, 1)
	a.fileCh = make(chan string, 1)
	a.diagCh = make(chan struct{}, 1)
	a.uiTasks = make(chan func(), 256)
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
	a.state = loadWorkspaceState()
	setTrustedGitRepos(a.state.TrustedRepos)
	a.recents = a.state.Recent
	a.savedWindow = a.state.Window
	if root == "" && opts.Open == "" && !opts.Fresh && a.state.Session != nil && a.state.Session.Root != "" {
		if st, err := os.Stat(a.state.Session.Root); err == nil && st.IsDir() {
			root = a.state.Session.Root
			a.restoreSession = a.state.Session
		}
	}
	if root != "" {
		root = filepath.Clean(root)
		a.root = root
		a.setPath = filepath.Join(root, "settings.json")
		st, err := loadSettings(a.setPath, false)
		if err != nil && !os.IsNotExist(err) {
			a.status = err.Error()
			a.settingsBroken = true
		}
		if os.IsNotExist(err) {
			_ = saveSettings(a.setPath, st.stripToolPaths())
		}
		a.settings = withUserToolPaths(st)
		a.rememberWorkspace(root)
	} else {
		a.settings = loadUserSettings()
	}
	a.applyTheme()
	// With no workspace the welcome screen owns the open-folder action; an
	// additional empty explorer column just repeats the same CTA.
	a.showSidebar = a.root != ""
	a.panelHeightDp = float32(a.settings.PanelHeight)
	if a.panelHeightDp <= 0 {
		a.panelHeightDp = 280
	}
	a.initCommands()
	a.debugEvalInput.SingleLine = true
	a.gitPromptInput.SingleLine = true
	a.settingsInput.SingleLine = true
	a.wsInput.SingleLine = true
	a.findInput.SingleLine = true
	a.findReplaceIn.SingleLine = true
	a.searchInput.SingleLine = true
	a.searchReplaceInput.SingleLine = true
	a.mergeOurs.ReadOnly = true
	a.mergeTheirs.ReadOnly = true
	a.treeInput.SingleLine = true
	a.pickerInput.SingleLine = true
	a.renameInput.SingleLine = true
	a.treePromptInput.SingleLine = true
	a.gitSubject.SingleLine = true
	a.gitBody.SingleLine = false
	a.gitHistoryRefIn.SingleLine = true
	a.gitHistoryAuthorIn.SingleLine = true
	a.gitHistoryGrepIn.SingleLine = true
	if a.root == "" {
		// The welcome screen explains how to start; a "choose a folder" status
		// implied an open dialog that is not there.
		a.status = ""
	} else {
		a.status = "就绪"
	}
	a.loadDrafts()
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
		if strings.HasPrefix(msg, "stopped:") {
			a.post(a.refreshDebugWatches)
		} else if msg == "continued" {
			a.post(func() { a.debugWatchVals = nil })
		}
	})
	a.terminalPane = newTerminalPane(a)
	if a.terminalPane != nil {
		a.terminals = []*terminalPane{a.terminalPane}
	}
	a.lsp = newLSPService(a)
	if a.root != "" {
		a.setupWorkspaceGitIgnore(a.root)
	}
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
		if opts.Open == "" && a.restoreSession != nil {
			a.restoreSessionTabs()
		} else if opts.Open != "" {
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
			a.showSidebar = true
			a.sidebarTab = 0
			a.rebuildTreeRows()
		}
	case "palette":
		a.openPalette()
	case "search":
		a.showSidebar = true
		a.sidebarTab = 1
		if opts.Search != "" {
			a.searchInput.SetText(opts.Search)
			a.scheduleSearch()
		}
		a.focusTag = &a.searchInput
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
	case "merge":
		if tab := a.activeTab(); tab != nil {
			if data, err := os.ReadFile(tab.Path); err == nil && hasConflictMarker(string(data)) {
				repo := a.gitRepoRoot()
				if repo == "" {
					repo = a.root
				}
				if rel, err := filepath.Rel(repo, tab.Path); err == nil && !strings.HasPrefix(rel, "..") {
					a.openMergeEditor(gitChange{Path: filepath.ToSlash(rel)})
				}
			}
		}
	case "debugtest":
		a.showDrawer = true
		a.drawerTab = 3
		a.startDebugTest()
	case "replacefiles":
		a.openWorkspaceReplace()
	case "gitbranch":
		a.openGitNewBranch()
	case "test":
		a.testWorkspace()
	case "debug":
		a.showDrawer = true
		a.drawerTab = 3
		a.debugStartPending = true
	case "quality":
		a.showDrawer = true
		a.drawerTab = 0
		a.qualityStartPending = true
	case "history":
		a.openGitHistory("")
	case "tabs":
		if a.root != "" {
			second := filepath.Join(a.root, "README.md")
			if _, err := os.Stat(second); err == nil {
				a.openFile(second)
			}
		}
	case "split":
		if a.root != "" {
			second := filepath.Join(a.root, "README.md")
			if _, err := os.Stat(second); err == nil {
				a.openFile(second)
			} else if len(a.workspaceFiles) > 1 {
				a.openFile(a.workspaceFiles[1])
			}
			a.splitEditor(false)
		}
	case "hover":
		a.hoverStartPending = true
	case "find", "replace", "goto":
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
	if opts.Exec != "" {
		a.showDrawer = true
		a.drawerTab = 2
		// Use a runnable task pane rather than the main interactive shell: a
		// busy shell must not swallow the --exec command, and a task pane keeps
		// its output on screen after the command exits.
		if p := a.runnableTerminal(); p != nil {
			p.RunShell(opts.Exec)
		}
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
		a.invalidateWindow()
		return
	default:
	}
	// A full queue must never drop a closure: many of them release state
	// (completion in-flight, file-picker busy, replace-in-progress) and a
	// dropped cleanup would disable that feature until restart. Hand the task
	// to a goroutine that waits for the frame loop to make room.
	a.invalidateWindow()
	go func() {
		a.uiTasks <- fn
		a.invalidateWindow()
	}()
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
	if len(a.terminals) > 0 {
		// A shell change in settings.json takes effect on the next command.
		a.reloadTerminals(a.settings.TerminalShell)
	}
	// Re-tokenize open documents so a live theme switch repaints syntax colors
	// even if the editor kept cached shaped text from the previous palette.
	for _, tab := range a.allTabs() {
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
		ev := w.Event()
		if a.handlePlatformEvent(ev) {
			continue
		}
		switch e := ev.(type) {
		case app.DestroyEvent:
			// A forced exit (Alt+F4, Task Manager, panic) never reaches the
			// custom close dialog; persist dirty buffers so they can be
			// recovered on the next launch.
			a.saveSessionState()
			a.saveWindowGeometry()
			a.saveOpenDrafts()
			if a.toolInstallCancel != nil {
				a.toolInstallCancel()
			}
			a.closeAllTerminals()
			if a.debug != nil {
				_ = a.debug.Stop()
			}
			if a.lsp != nil {
				_ = a.lsp.Stop()
			}
			return e.Err
		case app.FrameEvent:
			select {
			case path := <-a.folderCh:
				if path != "" {
					a.openWorkspace(path)
				}
			default:
			}
			select {
			case path := <-a.fileCh:
				if path != "" {
					a.openFile(path)
					a.focusEditor()
				}
			default:
			}
			gtx := app.NewContext(&ops, e)
			// Compact windows open with the sidebar collapsed; the explorer is
			// one click away as an overlay drawer and the editor keeps the full
			// width on first paint. A CLI -panel request still wins.
			if a.frames == 0 && a.opts.Panel == "" && e.Size.X > 0 && e.Metric.PxPerDp > 0 {
				if float32(e.Size.X)/e.Metric.PxPerDp < breakpointCompactDp {
					a.showSidebar = false
				}
			}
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
			} else if a.clearFocus {
				// Keybinding capture must stop the editor from consuming the
				// chord the user is recording.
				gtx.Execute(key.FocusCmd{Tag: nil})
				a.clearFocus = false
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
	saved := a.savedWindow
	a.savedWindow = nil
	moveWindowToMonitor(hwnd)
	// Gio's own resizes race with the WM_DPICHANGED the move triggers, so the
	// final geometry is applied with SetWindowPos after the monitor move has
	// fully settled. This keeps the window inside the work area even when the
	// cursor monitor and the creation monitor have different DPI.
	time.AfterFunc(1100*time.Millisecond, func() {
		d := primaryDisplay()
		if !d.Valid || hwnd == 0 {
			return
		}
		if isZoomed(hwnd) {
			return
		}
		// Screenshot/automation runs honour the explicit -width/-height flags
		// instead of restoring the last interactive window geometry.
		useSaved := saved != nil && a.screenshotPath == ""
		if useSaved && saved.Maximized {
			maximizeWindow(hwnd)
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
		if useSaved {
			if saved.Width >= 360 && saved.Width <= 8000 {
				dw = saved.Width
			}
			if saved.Height >= 260 && saved.Height <= 8000 {
				dh = saved.Height
			}
		}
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

// saveWindowGeometry stores the logical size and maximized flag on every normal
// exit. Position is deliberately omitted: a saved physical coordinate can point
// at a disconnected monitor after a dock/undock.
func (a *App) saveWindowGeometry() {
	if a.hwnd == 0 {
		return
	}
	_, client, ok := windowRects(a.hwnd)
	if !ok {
		return
	}
	scale := windowScale(a.hwnd)
	if scale <= 0.1 {
		scale = 1
	}
	// fitNativeWindow treats the stored values as client size in dp and adds
	// the frame itself, so store the client area rather than the outer window.
	w := int(float32(client.Right-client.Left) / scale)
	h := int(float32(client.Bottom-client.Top) / scale)
	if w < 360 || h < 260 {
		return
	}
	a.state.Window = &windowGeometry{Width: w, Height: h, Maximized: isZoomed(a.hwnd)}
	saveWorkspaceState(a.state)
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
				if st2, err := loadSettings(a.setPath, false); err == nil {
					a.settingsBroken = false
					st2 = withUserToolPaths(st2)
					// Ignore the echo of our own writes: only re-apply when the
					// file really differs from the in-memory settings.
					if reflect.DeepEqual(st2, a.settings) {
						a.settingsMtime = st.ModTime()
					} else {
						a.settings = st2
						a.syncLSPConfig()
						a.invalidateToolPaths()
						a.applyTheme()
						a.showSidebar = true
						a.panelHeightDp = float32(a.settings.PanelHeight)
						if a.panelHeightDp <= 0 {
							a.panelHeightDp = 280
						}
						a.rebuildKeymap()
						a.status = "settings.json 已重新加载"
						a.refreshToolChecks()
					}
				} else {
					// A hand-edited file that no longer parses must be preserved,
					// exactly like the startup path: the next preference change
					// must not overwrite it with the stale in-memory settings.
					a.settingsBroken = true
					a.status = "settings.json 解析失败，已保留原文件"
				}
			}
		}
	}
	a.pollGoModule()
	active := a.activeTab()
	for _, tab := range a.allTabs() {
		if tab == nil || tab.Path == "" || tab.FoldFull != "" || tab.Preview {
			continue
		}
		if tab.Dirty {
			if tab == active {
				if st, err := os.Stat(tab.Path); err == nil && st.ModTime().After(tab.loadedMtime) && a.externalWarnPath != tab.Path {
					a.externalWarnPath = tab.Path
					a.status = "文件已在外部修改；保存将覆盖磁盘内容"
				}
			}
			continue
		}
		a.reloadTabIfChanged(tab)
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
)

// handleOverlayKeys drives list navigation for the palette and search panels.
// It runs before the focused text widget sees the event, so Up/Down/Enter do
// not scroll inside the single-line input.
func (a *App) handleOverlayKeys(gtx C) {
	if a.handleGitPromptKeys(gtx) {
		return
	}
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
	if a.showSidebar && a.sidebarTab == 1 && gtx.Focused(&a.searchInput) {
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
	if a.keyCaptureID != "" {
		a.handleKeyCapture(gtx)
		return
	}
	// A modal overlay owns the keyboard. Global chords (Ctrl+W, Ctrl+P, F2,
	// Ctrl+., …) must not act on the workspace behind a dialog or clear the
	// query the user is typing; only Escape is routed to the overlay stack.
	// The overlay itself and its focused input still receive the remaining
	// events from handleOverlayKeys and the text widgets.
	if a.hasModalOverlay() || a.showImportPopup || a.showLogoMenu {
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				return
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
				a.closeTopOverlay()
			}
		}
	}
	// A panel context menu is not modal: the workspace behind it stays usable,
	// so the global shortcuts keep working while it is open. Only Escape is
	// routed to the menu.
	if a.panelMenuOpen() {
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
				a.closePanelMenu()
			}
		}
	}
	filters := a.keymap.filters
	// The function keys belong to the shell: while a terminal pane owns the
	// keyboard, F1-F12 must reach the child instead of starting a debug
	// session or opening the palette.
	if a.terminalFocused(gtx) {
		filters = a.keymap.filtersNoF
	}
	// Escape belongs to the completion popup and the editor when no overlay is
	// visible; claiming it unconditionally made Esc in the popup do nothing.
	if a.anyOverlay() || a.showLogoMenu {
		filters = a.keymap.filtersEsc
	}
	if len(filters) == 0 {
		return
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
		if ke.Name == key.NameEscape {
			a.closeTopOverlay()
			continue
		}
		if ke.Name == key.NameEnter && ke.Modifiers.Contain(key.ModAlt) {
			// Needs the current layout context to place the import popup, so it
			// stays outside the parameterless command registry.
			a.openImportAtCaret(gtx)
			continue
		}
		for _, chord := range eventChordCandidates(ke) {
			id, ok := a.keymap.byKey[chord]
			if !ok {
				continue
			}
			a.ExecuteCommand(id)
			break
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
	// The panel context menus are listed in one place, so a new menu cannot be
	// forgotten here.
	a.closePanelMenu()
	if a.panelMenuOpen() {
		return
	}
	if a.showLogoMenu {
		a.showLogoMenu = false
		return
	}
	for _, entry := range a.overlayStack() {
		if !entry.open() {
			continue
		}
		entry.close()
		if !a.anyOverlay() {
			a.focusEditor()
		}
		return
	}
}

// terminalFocused reports whether a terminal pane owns the keyboard. The
// function keys are the shell's business, so the global shortcuts step aside
// while that is the case.
func (a *App) terminalFocused(gtx C) bool {
	p := a.terminalPane
	if p == nil {
		return false
	}
	return gtx.Focused(&p.vtKeyTag)
}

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
	// In the VSCode shell the bottom panel is persistent chrome, not a modal;
	// opening Quick Open must not collapse the terminal or problems panel.
	keepPanel := a.showDrawer
	a.closeAllOverlays()
	a.showDrawer = keepPanel
	a.showPalette = true
	a.palInput.SetText("")
	a.palSel = 0
	a.palList.ScrollTo(0)
	a.refreshPalette()
	a.focusTag = &a.palInput
}

// --- top-level layout -----------------------------------------------------

func (a *App) layout(gtx C) D {
	if a.clipboardText != "" {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(a.clipboardText))})
		a.clipboardText = ""
	}
	// Taken before anything lays out: the dismiss layer needs to know which
	// panel menus were already up, so a menu opened by this frame's press is
	// not closed by the very press that opened it.
	a.snapshotPanelMenus()
	a.beginClickableFrame()
	a.syncGroups()
	// The canvas carries a subtle vertical gradient; floating islands sit on
	// top of it so panels separate by depth instead of heavy divider lines.
	fillGradient(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, gtx.Constraints.Max.Y), a.ui.BgDeep, a.ui.CanvasEnd, false)
	a.tickFeedback(gtx)
	dims := layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D { return a.workbenchColumn(gtx) }),
		layout.Stacked(func(gtx C) D { return a.activityTipLayer(gtx) }),
		layout.Stacked(func(gtx C) D { return a.overlayLayer(gtx) }),
		layout.Stacked(func(gtx C) D { return a.logoMenuLayer(gtx) }),
		layout.Stacked(func(gtx C) D { return a.toastLayer(gtx) }),
		layout.Stacked(func(gtx C) D { return a.panelMenuDismissLayer(gtx) }),
	)
	a.endClickableFrame()
	return dims
}

// --- palette model --------------------------------------------------------

type palItem struct {
	ID       string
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

// syncActiveTreeSelection keeps the Explorer selection on the active file.
// Without this, clicking a sidebar file and then switching tabs left the old
// sidebar row highlighted alongside the new active row.
func (a *App) syncActiveTreeSelection() {
	if tab := a.activeTab(); tab != nil {
		a.treeSelected = tab.Path
	} else {
		a.treeSelected = ""
	}
}

func (a *App) activeTab() *Tab {
	if a.active >= 0 && a.active < len(a.tabs) {
		return a.tabs[a.active]
	}
	return nil
}

func (a *App) ensureGroups() {
	if len(a.groups) == 0 {
		g := &editorGroup{tabs: a.tabs, active: a.active}
		a.groups = []*editorGroup{g}
		a.activeGroup = 0
	}
	if a.activeGroup < 0 || a.activeGroup >= len(a.groups) {
		a.activeGroup = 0
	}
}

func (a *App) syncGroups() {
	a.ensureGroups()
	g := a.groups[a.activeGroup]
	a.tabs, a.active = g.tabs, g.active
}

func (a *App) currentTabList() *layout.List {
	if len(a.groups) > 0 {
		i := a.activeGroup
		if a.renderingGroup >= 0 && a.renderingGroup < len(a.groups) {
			i = a.renderingGroup
		}
		if i >= 0 && i < len(a.groups) {
			return &a.groups[i].list
		}
	}
	return &a.tabList
}

func (a *App) storeActiveGroup() {
	if len(a.groups) == 0 || a.activeGroup < 0 || a.activeGroup >= len(a.groups) {
		return
	}
	a.groups[a.activeGroup].tabs = a.tabs
	a.groups[a.activeGroup].active = a.active
}

func (a *App) withGroup(i int, fn func() D) D {
	a.ensureGroups()
	if i < 0 || i >= len(a.groups) {
		return D{}
	}
	g := a.groups[i]
	a.tabs, a.active = g.tabs, g.active
	a.renderingGroup = i
	d := fn()
	g.tabs, g.active = a.tabs, a.active
	a.renderingGroup = 0
	a.syncGroups()
	return d
}

func (a *App) allTabs() []*Tab {
	if len(a.groups) == 0 {
		return a.tabs
	}
	var out []*Tab
	for _, g := range a.groups {
		out = append(out, g.tabs...)
	}
	return out
}

func (a *App) findTab(path string) (*Tab, int, int) {
	if len(a.groups) == 0 {
		for i, t := range a.tabs {
			if t.Path == path {
				return t, 0, i
			}
		}
		return nil, -1, -1
	}
	for gi, g := range a.groups {
		for ti, t := range g.tabs {
			if t.Path == path {
				return t, gi, ti
			}
		}
	}
	return nil, -1, -1
}

func (a *App) tabByPathAll(path string) *Tab {
	t, _, _ := a.findTab(path)
	return t
}

// moveActiveTab reorders the flat tab list. Editor groups will reuse this
// helper when splits arrive; for now it powers Move Editor Left/Right and keeps
// the active document selected.
func (a *App) moveActiveTab(delta int) {
	j := a.active + delta
	if a.active < 0 || a.active >= len(a.tabs) || j < 0 || j >= len(a.tabs) {
		return
	}
	a.tabs[a.active], a.tabs[j] = a.tabs[j], a.tabs[a.active]
	a.active = j
	a.storeActiveGroup()
	a.currentTabList().ScrollTo(j)
	a.invalidateWindow()
}

func (a *App) rel(p string) string {
	if r, err := filepath.Rel(a.root, p); err == nil && !strings.HasPrefix(r, "..") {
		return filepath.ToSlash(r)
	}
	return p
}

func (a *App) clickableMap(m map[string]*widget.Clickable, key string) *widget.Clickable {
	if m == nil {
		return &widget.Clickable{}
	}
	if m[key] == nil {
		m[key] = &widget.Clickable{}
	}
	return m[key]
}

func (a *App) overlayAction(key string) *widget.Clickable {
	return a.clickableMap(a.overlayActs, key)
}

func (a *App) ensureTabMaps(t *Tab) (*widget.Clickable, *widget.Clickable) {
	if a.tabClicks == nil {
		a.tabClicks = map[string]*widget.Clickable{}
	}
	if a.tabClose == nil {
		a.tabClose = map[string]*widget.Clickable{}
	}
	if a.tabClicks[t.Path] == nil {
		a.tabClicks[t.Path] = &widget.Clickable{}
	}
	if a.tabClose[t.Path] == nil {
		a.tabClose[t.Path] = &widget.Clickable{}
	}
	return a.tabClicks[t.Path], a.tabClose[t.Path]
}

func (a *App) treeClick(p string) *widget.Clickable {
	if a.treeClickSeen != nil {
		a.treeClickSeen[p] = struct{}{}
	}
	if a.treeClicks == nil {
		a.treeClicks = map[string]*widget.Clickable{}
	}
	if a.treeClicks[p] == nil {
		a.treeClicks[p] = &widget.Clickable{}
	}
	return a.treeClicks[p]
}

// beginClickableFrame starts recording which keyed widget states this frame
// actually draws, so endClickableFrame can drop the rest.
func (a *App) beginClickableFrame() {
	if a.treeClickSeen == nil {
		a.treeClickSeen = map[string]struct{}{}
	}
	if a.tabDragSeen == nil {
		a.tabDragSeen = map[string]struct{}{}
	}
	clear(a.treeClickSeen)
	clear(a.tabDragSeen)
}

// endClickableFrame drops the keyed widget states that were not drawn this
// frame. treeClicks and tabDrags are keyed by file path and were only ever
// added to: browsing a large repository left one widget.Clickable behind for
// every file it had ever shown, and closing a tab left its gesture.Drag
// behind, for the rest of the session. A row that was not drawn cannot be
// hovered, clicked or dragged, so dropping its state changes nothing that is
// visible.
func (a *App) endClickableFrame() {
	for p := range a.treeClicks {
		if _, ok := a.treeClickSeen[p]; !ok {
			delete(a.treeClicks, p)
		}
	}
	for p := range a.tabDrags {
		if _, ok := a.tabDragSeen[p]; !ok {
			delete(a.tabDrags, p)
		}
	}
}

// openSettingsPanel opens the modal settings card and focuses its search box.
// Opening from a shortcut or the gear must not leave focus in the editor, or
// typing would go to the document behind the dialog.
func (a *App) openSettingsPanel() {
	if a.showSettings {
		return
	}
	a.closeAllOverlays()
	a.showSettings = true
	a.settingsInput.SetText("")
	a.settingsFilter = ""
	a.settingsList.Position.First = 0
	a.settingsList.Position.Offset = 0
	a.focusTag = &a.settingsInput
}

// openKeysPanel opens the shortcut reference. It has no text input, so clear
// the editor focus to keep its caret from blinking behind the card.
func (a *App) openKeysPanel() {
	if a.showKeys {
		return
	}
	a.closeAllOverlays()
	a.showKeys = true
	a.clearFocus = true
}
