package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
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
	"gioui.org/unit"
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
	Panel      string
	Search     string
	Exec       string
	DrawerTab  int
	Width      int
	Height     int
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
	GoplsPath       string   `json:"goplsPath"`
	DlvPath         string   `json:"dlvPath"`
	StaticcheckPath string   `json:"staticcheckPath"`
	RipgrepPath     string   `json:"ripgrepPath"`
	TerminalShell   string   `json:"terminalShell"`
	RecentFiles     []string `json:"recentFiles"`
}

func defaultSettings() Settings {
	return Settings{
		Theme: "dark", Language: "zh", Accent: "#f0b03c", FontSize: 13, TabSize: 4,
		LineNumbers: true, WordWrap: false, FormatOnSave: true,
		QualityOnSave: false, TerminalShell: "cmd.exe",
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
	if s.FontSize < 9 || s.FontSize > 32 {
		s.FontSize = 13
	}
	if s.TabSize < 1 || s.TabSize > 8 {
		s.TabSize = 4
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
	return os.WriteFile(path, data, 0o644)
}

// Tab is one open file.
type Tab struct {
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
	drawerTab     int // 0 problems, 1 git, 2 terminal

	// tree
	treeExpanded       map[string]bool
	treeQuery          string
	treeInput          widget.Editor
	treeList           layout.List
	treeRows           []treeRow
	workspaceFiles     []string
	workspaceFileCount int

	// palette
	palInput     widget.Editor
	palQuery     string
	palSel       int
	palItems     []palItem
	palList      layout.List
	settingsList layout.List
	keysList     layout.List

	// search overlay
	searchInput  widget.Editor
	searchQuery  string
	searchEngine string
	searchHits   []searchHit
	searchList   layout.List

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

	lsp       *lspService
	lspSynced bool

	debug             *debugController
	debugRefreshing   bool
	debugStartPending bool

	qualityRunning      bool
	qualityStartPending bool
	hoverStartPending   bool
	qualityProblems     []problem

	recents      []string
	wsInput      widget.Editor
	terminalPane *terminalPane

	gitMu           sync.Mutex
	gitRepo         bool
	gitRoot         string
	gitBranch       string
	gitChanges      []gitChange
	gitLocal        []gitBranch
	gitRemote       []gitBranch
	gitErr          string
	gitLoading      bool
	gitLoaded       bool
	gitAhead        int
	gitBehind       int
	gitBusy         bool
	gitFeedback     string
	gitClearPending bool
	gitSubject      widget.Editor
	gitBody         widget.Editor
	gitList         layout.List
	gitBranchList   layout.List
}

// problem is one diagnostic row shown in the drawer and counted in the header.
type problem struct {
	Path      string
	Line, Col int
	Severity  string // error | warning
	Message   string
}

// NewApp initializes the workspace, settings and UI tokens.
func NewApp(opts Options) *App {
	a := &App{opts: opts, tabClicks: map[string]*widget.Clickable{}, tabClose: map[string]*widget.Clickable{}, treeClicks: map[string]*widget.Clickable{}, overlayActs: map[string]*widget.Clickable{}, treeExpanded: map[string]bool{}}
	// layout.List defaults to a horizontal axis; every list in lumen scrolls
	// vertically.
	a.treeList.Axis = layout.Vertical
	a.palList.Axis = layout.Vertical
	a.searchList.Axis = layout.Vertical
	a.settingsList.Axis = layout.Vertical
	a.keysList.Axis = layout.Vertical
	a.gitList.Axis = layout.Vertical
	a.gitBranchList.Axis = layout.Vertical
	a.folderCh = make(chan string, 1)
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
	a.gitSubject.SingleLine = true
	a.gitBody.SingleLine = false
	if a.root == "" {
		a.status = "请选择工作区文件夹"
	} else {
		a.status = "就绪"
	}
	a.debug = newDebugController()
	a.debug.SetOnEvent(func(msg string) {
		if a.win != nil {
			a.win.Invalidate()
		}
	})
	a.terminalPane = newTerminalPane(a)
	a.lsp = newLSPService(a)
	if a.root != "" {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			if err := a.lsp.Start(ctx); err != nil {
				// Status() exposes the failure in the status bar; keep the editor usable.
				_ = err
			}
		}()
		a.scanTree()
		if opts.Open != "" {
			p := opts.Open
			if !filepath.IsAbs(p) {
				p = filepath.Join(root, p)
			}
			a.openFile(p)
		} else {
			a.openFirstFile()
		}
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
			a.runSearch()
		}
	case "settings":
		a.showSettings = true
	case "keys":
		a.showKeys = true
	case "workspace":
		a.showWorkspace = true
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

func (a *App) applyTheme() {
	setUILanguage(a.settings.Language)
	a.dark = a.settings.Theme != "light"
	a.ui, a.syn = newUI(a.dark, a.settings.Accent)
	a.th = newMaterialTheme(a.ui)
	a.applyEditorSettings()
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
			if a.frames == 0 {
				mt := fmt.Sprintf("constraints=%v pxPerDp=%v pxPerSp=%v frameSize=%v\n",
					gtx.Constraints.Max, gtx.Metric.PxPerDp, gtx.Metric.PxPerSp, e.Size)
				_ = os.WriteFile(os.TempDir()+"/lumen-metrics.txt", []byte(mt), 0o644)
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
		if tab := a.activeTab(); tab != nil {
			text := tab.Editor.Text()
			if idx := strings.Index(text, "Greet("); idx >= 0 {
				line := strings.Count(text[:idx], "\n")
				lineStart := strings.LastIndex(text[:idx], "\n") + 1
				col := len([]rune(text[lineStart:idx]))
				if off, _ := tab.Editor.ConvertPos(line, col); off >= 0 {
					tab.Editor.SetCaret(off, off)
				}
			}
		}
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
						return
					}
					a.settings = st2
					a.applyTheme()
					a.status = "settings.json 已重新加载"
				}
			}
		}
	}
	tab := a.activeTab()
	if tab == nil || tab.Dirty || tab.FoldFull != "" {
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
		tab.Scan = goScanDiagnostics(text)
		a.updateTabSyntax(tab)
		tab.loadedMtime = st.ModTime()
		off, _ := tab.Editor.ConvertPos(line, col)
		tab.Editor.SetCaret(off, off)
		a.status = "文件已在外部修改，已重新加载"
	}
}

// handleOverlayKeys drives list navigation for the palette and search panels.
// It runs before the focused text widget sees the event, so Up/Down/Enter do
// not scroll inside the single-line input.
func (a *App) handleOverlayKeys(gtx C) {
	if a.showPalette {
		filters := []event.Filter{
			key.Filter{Name: key.NameUpArrow},
			key.Filter{Name: key.NameDownArrow},
			key.Filter{Name: key.NameReturn},
			key.Filter{Name: key.NameEnter},
		}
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
		filters := []event.Filter{key.Filter{Name: key.NameReturn}, key.Filter{Name: key.NameEnter}}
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
		filters := []event.Filter{key.Filter{Name: key.NameReturn}, key.Filter{Name: key.NameEnter}}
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
	filters := []event.Filter{
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: "F1"},
		key.Filter{Name: "S", Required: key.ModShortcut},
		key.Filter{Name: "W", Required: key.ModShortcut},
		key.Filter{Name: "E", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "J", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "F", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "O", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "K", Required: key.ModShortcutAlt, Optional: key.ModShift},
		key.Filter{Name: "`", Required: key.ModShortcut},
		key.Filter{Name: ",", Required: key.ModShortcut},
		key.Filter{Name: "P", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "Q", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "H", Required: key.ModAlt},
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
		case ke.Name == "S" && ke.Modifiers.Contain(key.ModShortcut):
			a.saveActive()
		case ke.Name == "W" && ke.Modifiers.Contain(key.ModShortcut):
			a.closeActiveTab()
		case ke.Name == "E" && ke.Modifiers.Contain(key.ModShortcut) && shift:
			a.showTree = !a.showTree
			if a.showTree {
				a.focusTag = &a.treeInput
			}
		case ke.Name == "J" && ke.Modifiers.Contain(key.ModShortcut):
			if shift {
				a.showDrawer = !a.showDrawer
			} else {
				a.showDrawer = !a.showDrawer
			}
		case ke.Name == "F" && ke.Modifiers.Contain(key.ModShortcut) && shift:
			a.showSearch = !a.showSearch
			if a.showSearch {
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
			if shift {
				a.openPalette()
			}
		case ke.Name == "H" && ke.Modifiers.Contain(key.ModAlt):
			a.requestHover()
		case ke.Name == "Q" && ke.Modifiers.Contain(key.ModShortcut):
			a.runQualityCheck()
			a.showDrawer = true
			a.drawerTab = 0
		case ke.Name == "[" && ke.Modifiers.Contain(key.ModShortcut) && shift:
			a.foldAtCaret()
		case ke.Name == "]" && ke.Modifiers.Contain(key.ModShortcut) && shift:
			a.unfoldAllFolds()
		case ke.Name == "F12":
			a.goToDefinition()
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
	_ = saveSettings(a.setPath, a.settings)
}

func (a *App) closeTopOverlay() {
	if a.showLogoMenu {
		a.showLogoMenu = false
		return
	}
	switch {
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
	}
}

func (a *App) openPalette() {
	a.showPalette = true
	a.palInput.SetText("")
	a.palSel = 0
	a.refreshPalette()
	a.focusTag = &a.palInput
}

// --- top-level layout -----------------------------------------------------

func (a *App) layout(gtx C) D {
	fillMax(gtx, a.ui.Bg)
	// a subtle dot grid, like the prototype's background texture
	a.paintGrid(gtx)

	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D { return a.mainColumn(gtx) }),
		layout.Stacked(func(gtx C) D { return a.overlayLayer(gtx) }),
		layout.Stacked(func(gtx C) D { return a.logoMenuLayer(gtx) }),
	)
}

func (a *App) paintGrid(gtx C) {
	// Sparse dot grid: draw a handful of faint dots; cheap enough for now.
	step := gtx.Dp(unit.Dp(26))
	if step < 8 {
		return
	}
	sz := gtx.Constraints.Max
	col := a.ui.Grid
	cl := clipRect(sz)
	_ = cl
	for y := step; y < sz.Y; y += step {
		for x := step; x < sz.X; x += step {
			// Deferred: painting thousands of dots would be slow at 4K.
			_ = x
			break
		}
		_ = y
	}
	_ = col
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

func clipRect(sz image.Point) image.Point { return sz }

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
