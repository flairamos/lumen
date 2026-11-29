package main

import (
	"path/filepath"
	"strings"
)

// Lumen is a Go editor. Go-specific services (gopls actions, Delve, run
// markers, go vet) are intentionally limited to Go source; other languages get
// syntax highlighting and normal text editing only.

// isGoSource reports whether path is a .go file.
func isGoSource(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".go")
}

// isGoDocument reports whether gopls should track the file. go.mod/go.sum are
// part of the Go toolchain, so they are synchronized too; no other language is.
func isGoDocument(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go", ".mod", ".sum":
		return true
	}
	return false
}

// requireGoTab returns the active tab when it is a Go source file. Otherwise it
// sets a clear status message and returns nil, so callers can simply return.
func (a *App) requireGoTab(action string) *Tab {
	tab := a.activeTab()
	if tab == nil {
		a.status = "没有打开的文件"
		return nil
	}
	if !isGoSource(tab.Path) {
		a.status = action + "仅支持 Go 文件"
		return nil
	}
	return tab
}
