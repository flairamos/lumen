package app

// overlayEntry is one member of the single ordered overlay stack. Drawing,
// scrim/modal ownership, Esc handling and "close everything" all read this
// table, so they can no longer disagree about which card is on top.
//
// Order is top-to-bottom: the first open entry is the one drawn and the one Esc
// closes. Keep this list in sync by editing it in one place only.
type overlayEntry struct {
	id    string
	open  func() bool
	draw  func(C) D
	close func()
	modal bool
}

func (a *App) overlayStack() []overlayEntry {
	return []overlayEntry{
		{
			id: "workspace.switch", modal: true,
			open:  func() bool { return a.showWorkspaceConfirm },
			draw:  a.workspaceConfirmOverlay,
			close: func() { a.showWorkspaceConfirm = false; a.pendingWorkspace = "" },
		},
		{
			id: "save.conflict", modal: true,
			open: func() bool { return a.showSaveConflict },
			draw: a.saveConflictOverlay,
			close: func() {
				a.showSaveConflict = false
				a.saveConflictTab = nil
				a.saveConflictAll = false
			},
		},
		{
			id: "diff", modal: true,
			open:  func() bool { return a.showDiff },
			draw:  a.diffOverlay,
			close: func() { a.showDiff = false },
		},
		{
			id: "app.close", modal: true,
			open:  func() bool { return a.showAppCloseConfirm },
			draw:  a.appCloseConfirmOverlay,
			close: func() { a.showAppCloseConfirm = false },
		},
		{
			id: "tab.close", modal: true,
			open:  func() bool { return a.showCloseConfirm },
			draw:  a.closeConfirmOverlay,
			close: func() { a.showCloseConfirm = false },
		},
		{
			id: "rename", modal: true,
			open:  func() bool { return a.showRename },
			draw:  a.renameOverlay,
			close: func() { a.showRename = false },
		},
		{
			id: "tree.prompt", modal: true,
			open:  func() bool { return a.treePrompt },
			draw:  a.treePromptOverlay,
			close: func() { a.treePrompt = false; a.focusTag = nil; a.focusEditor() },
		},
		{
			id: "tree.confirm", modal: true,
			open:  func() bool { return a.treeConfirm },
			draw:  a.treeConfirmOverlay,
			close: func() { a.treeConfirm = false; a.focusEditor() },
		},
		{
			id: "picker", modal: true,
			open:  func() bool { return a.showPicker },
			draw:  a.pickerOverlay,
			close: func() { a.showPicker = false },
		},
		{
			id: "merge", modal: true,
			open:  func() bool { return a.mergeOpen },
			draw:  a.mergeEditorOverlay,
			close: func() { a.mergeOpen = false; a.focusEditor() },
		},
		{
			id: "git.confirm", modal: true,
			open:  func() bool { return a.showGitConfirm },
			draw:  a.gitConfirmOverlay,
			close: func() { a.showGitConfirm = false },
		},
		{
			id: "git.prompt", modal: true,
			open:  func() bool { return a.showGitPrompt },
			draw:  a.gitPromptOverlay,
			close: func() { a.showGitPrompt = false },
		},
		{
			id: "find", modal: false,
			open:  func() bool { return a.showFind },
			draw:  a.findOverlay,
			close: a.closeFind,
		},
		{
			id: "palette", modal: true,
			open:  func() bool { return a.showPalette },
			draw:  a.paletteOverlay,
			close: func() { a.showPalette = false },
		},
		{
			id: "settings", modal: true,
			open:  func() bool { return a.showSettings },
			draw:  a.settingsOverlay,
			close: func() { a.showSettings = false },
		},
		{
			id: "keys", modal: true,
			open: func() bool { return a.showKeys },
			draw: a.keysOverlay,
			close: func() {
				a.showKeys = false
				if a.keyCaptureID != "" {
					a.keyCaptureID = ""
					a.focusEditor()
				}
			},
		},
		{
			id: "workspace", modal: true,
			open:  func() bool { return a.showWorkspace },
			draw:  a.workspaceOverlay,
			close: func() { a.showWorkspace = false },
		},
		{
			id: "about", modal: true,
			open:  func() bool { return a.showAbout },
			draw:  a.aboutOverlay,
			close: func() { a.showAbout = false },
		},
		{
			id: "hover", modal: false,
			open:  func() bool { return a.showHover },
			draw:  a.hoverOverlayView,
			close: func() { a.showHover = false },
		},
		{
			id: "signature", modal: false,
			open:  func() bool { return a.showSignature },
			draw:  a.signatureOverlay,
			close: func() { a.showSignature = false },
		},
	}
}
