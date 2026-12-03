package app

import (
	"os"
	"path/filepath"
	"strings"
)

// goPackageTarget resolves the working directory and package expression used
// by Go tools for a source file. Tools run from the module root so project
// relative paths (configs/, migrations/, testdata/) resolve the same way they
// do when the user runs `go run ./cmd/...` in a terminal.
func goPackageTarget(path string) (dir, pkg string) {
	pkgDir := filepath.Dir(path)
	dir = pkgDir
	for {
		if st, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !st.IsDir() {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return pkgDir, "."
		}
		dir = parent
	}
	rel, err := filepath.Rel(dir, pkgDir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return pkgDir, "."
	}
	return dir, "./" + filepath.ToSlash(rel)
}

// goWorkspaceTarget resolves the module root for commands that operate on the
// whole module. It falls back to the workspace root.
func (a *App) goWorkspaceTarget() string {
	if tab := a.activeTab(); tab != nil && tab.Path != "" {
		dir, _ := goPackageTarget(tab.Path)
		return dir
	}
	if a.root != "" {
		return a.root
	}
	return ""
}

// saveBeforeGoTool flushes every dirty document before a run/debug/test
// command. The Go toolchain and Delve read from disk, so an unsaved buffer
// would execute stale code.
func (a *App) saveBeforeGoTool() bool {
	if !a.anyDirty() {
		return true
	}
	a.saveAll()
	for _, tab := range a.allTabs() {
		if tab != nil && tab.Dirty {
			a.status = "有文件未能保存，已取消运行"
			return false
		}
	}
	return true
}

// runInTerminal starts argv in the shared terminal and switches the bottom
// panel to it. The bool reports whether the process actually started.
func (a *App) runInTerminal(label string, argv []string, cwd string) bool {
	if !a.saveBeforeGoTool() {
		return false
	}
	pane := a.runnableTerminal()
	if pane == nil {
		a.status = "终端不可用"
		return false
	}
	a.showDrawer = true
	a.drawerTab = 2
	if !pane.Run(argv, cwd) {
		return false
	}
	pane.Focus()
	a.status = label
	return true
}

// runCurrentPackage runs the active Go package from the module root.
func (a *App) runCurrentPackage() {
	tab := a.activeTab()
	if tab == nil || !isGoSource(tab.Path) {
		a.status = "请先打开 Go 文件"
		return
	}
	cwd, pkg := goPackageTarget(tab.Path)
	a.runInTerminal("运行 "+pkg, []string{"go", "run", pkg}, cwd)
}

// testCurrentPackage runs tests in the active file's package.
func (a *App) testCurrentPackage() {
	tab := a.activeTab()
	if tab == nil || !isGoSource(tab.Path) {
		a.status = "请先打开 Go 文件"
		return
	}
	cwd, pkg := goPackageTarget(tab.Path)
	a.startGoTests("测试 "+pkg, []string{pkg}, cwd)
}

// testWorkspace runs every package in the module/workspace.
func (a *App) testWorkspace() {
	cwd := a.goWorkspaceTarget()
	if cwd == "" {
		a.status = "请先打开工作区"
		return
	}
	a.startGoTests("测试全部包", []string{"./..."}, cwd)
}

// buildWorkspace builds every package in the module/workspace.
func (a *App) buildWorkspace() {
	cwd := a.goWorkspaceTarget()
	if cwd == "" {
		a.status = "请先打开工作区"
		return
	}
	a.runInTerminal("构建全部包", []string{"go", "build", "./..."}, cwd)
}

// generateWorkspace runs go generate for the module/workspace.
func (a *App) generateWorkspace() {
	cwd := a.goWorkspaceTarget()
	if cwd == "" {
		a.status = "请先打开工作区"
		return
	}
	a.runInTerminal("执行 go generate", []string{"go", "generate", "./..."}, cwd)
}

// tidyModule runs go mod tidy at the active module root.
func (a *App) tidyModule() {
	cwd := a.goWorkspaceTarget()
	if cwd == "" {
		a.status = "请先打开工作区"
		return
	}
	a.runInTerminal("整理 go.mod", []string{"go", "mod", "tidy"}, cwd)
}
