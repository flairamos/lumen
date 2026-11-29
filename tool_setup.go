package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"
)

// devTool describes one development tool Lumen relies on. Go tools use
// `go install`; Portable downloads a prebuilt binary into GOPATH/bin.
type devTool struct {
	Key         string // matching settings.json field, empty for diagnostic only
	Name        string
	Purpose     string
	Binary      string
	Module      string
	Portable    bool
	Hint        string
	Found       bool
	Path        string
	Issue       string
	Version     string
	Latest      string
	UpdateAvail bool
}

type toolVersionResult struct {
	Name    string
	Version string
	Latest  string
}

type toolPickResult struct {
	Key  string
	Path string
}

type toolInstallResult struct {
	Name   string
	Path   string
	Err    error
	Output string
	Note   string // non-fatal: installer complained but a usable binary exists
}

func devToolSpecs() []devTool {
	return []devTool{
		{
			Name: "go", Binary: "go",
			Purpose: "Go 工具链（编译、运行、测试）",
			Hint:    "请从 go.dev/dl 下载安装，并重启 Lumen",
		},
		{
			Key: "goplsPath", Name: "gopls", Binary: "gopls",
			Purpose: "补全、诊断、格式化、重命名、跳转定义",
			Module:  "golang.org/x/tools/gopls@latest",
		},
		{
			Key: "dlvPath", Name: "dlv", Binary: "dlv",
			Purpose: "图形化断点调试",
			Module:  "github.com/go-delve/delve/cmd/dlv@latest",
		},
		{
			Key: "staticcheckPath", Name: "staticcheck", Binary: "staticcheck",
			Purpose: "保存时静态检查（可选）",
			Module:  "honnef.co/go/tools/cmd/staticcheck@latest",
		},
		{
			Key: "ripgrepPath", Name: "rg", Binary: "rg",
			Purpose: "快速跨文件搜索", Portable: true,
			Hint: "将下载 Windows 便携版并安装到 GOBIN",
		},
	}
}

func toolConfiguredPath(s Settings, key string) string {
	switch key {
	case "goplsPath":
		return s.GoplsPath
	case "dlvPath":
		return s.DlvPath
	case "staticcheckPath":
		return s.StaticcheckPath
	case "ripgrepPath":
		return s.RipgrepPath
	}
	return ""
}

func setToolConfiguredPath(s *Settings, key, path string) {
	switch key {
	case "goplsPath":
		s.GoplsPath = path
	case "dlvPath":
		s.DlvPath = path
	case "staticcheckPath":
		s.StaticcheckPath = path
	case "ripgrepPath":
		s.RipgrepPath = path
	}
}

// resolveExternalTool finds an external executable without side effects. It is
// the single source of truth for both the development-tool panel and the
// services that actually launch gopls/dlv/staticcheck/rg: previously the panel
// searched GOPATH/GOBIN/well-known directories while the launchers only read
// settings or PATH, so the UI could claim a tool was installed while the LSP
// refused to start.
//
// Order: configured path (verbatim), GOPATH/bin + GOBIN + common Windows install
// dirs, PATH, then a bounded walk of the GOPATH tree. GOPATH/bin precedes PATH
// because `go install` writes there while a GUI process often inherits a stale
// PATH from Explorer.
func resolveExternalTool(configured, binary string) string {
	configured = strings.Trim(strings.TrimSpace(configured), `"'`)
	if configured != "" {
		if p, err := exec.LookPath(configured); err == nil {
			return p
		}
		if executableFile(configured) {
			return configured
		}
		if st, err := os.Stat(configured); err == nil && st.IsDir() {
			// A stale settings file may point at the bin directory rather than
			// the executable itself.
			for _, name := range []string{binary, binary + ".exe"} {
				if candidate := filepath.Join(configured, name); executableFile(candidate) {
					return candidate
				}
			}
		}
	}
	for _, candidate := range candidateToolPaths(devTool{Binary: binary}, toolSearchRoots()) {
		if executableFile(candidate) {
			return candidate
		}
	}
	if p, err := exec.LookPath(binary); err == nil {
		return p
	}
	for _, tree := range toolSearchTrees() {
		if p := findExecutableInTree(tree, binary); p != "" {
			return p
		}
	}
	return ""
}

// checkDevTools probes every tool with the shared resolver. It never installs
// anything and never mutates the settings: writing discovered absolute paths
// back made the file machine-specific and was lost whenever a workspace switch
// replaced Settings.
func checkDevTools(s *Settings) []devTool {
	tools := devToolSpecs()
	for i := range tools {
		t := &tools[i]
		configured := strings.Trim(strings.TrimSpace(toolConfiguredPath(*s, t.Key)), `"`)
		if path := resolveExternalTool(configured, t.Binary); path != "" {
			t.Found, t.Path = true, path
			continue
		}
		if configured != "" {
			t.Issue = fmt.Sprintf("配置的路径不可用：%s", configured)
		} else {
			t.Issue = "未在 PATH 或常见安装目录中找到"
		}
	}
	return tools
}

// refreshToolChecks starts an asynchronous tool probe. Detection shells out to
// `go env` and may walk the GOPATH tree, so it must never run inside a layout
// callback; results arrive on toolCheckCh and are applied by handleToolChecks.
func (a *App) refreshToolChecks() {
	if a.toolChecking {
		return
	}
	a.toolChecking = true
	s := a.settings
	go func() {
		checks := checkDevTools(&s)
		select {
		case a.toolCheckCh <- checks:
		default:
			// Replace a stale queued result with the fresh one.
			select {
			case <-a.toolCheckCh:
			default:
			}
			select {
			case a.toolCheckCh <- checks:
			default:
			}
		}
		a.invalidateWindow()
	}()
}

// handleToolChecks applies async detection results on the UI goroutine.
func (a *App) handleToolChecks(checks []devTool) {
	a.toolChecking = false
	a.toolChecks = checks
	a.invalidateToolPaths()
	a.toolVersionChecked = false
	startup := a.toolCheckStartup
	if a.toolCheckStartup {
		a.toolCheckStartup = false
		if a.hasMissingTools() {
			a.showToolSetup = true
		}
	}
	if startup && a.settings.AutoInstall {
		a.autoInstallMissing()
	}
	if a.toolCheckRecheck {
		a.toolCheckRecheck = false
		found, missing := 0, []string{}
		for _, t := range checks {
			if t.Found {
				found++
			} else {
				missing = append(missing, t.Name)
			}
		}
		if len(missing) == 0 {
			a.toolInstallLog = "检测完成：全部工具已就绪"
		} else {
			a.toolInstallLog = fmt.Sprintf("检测完成：找到 %d 个工具，仍缺少 %s", found, strings.Join(missing, "、"))
		}
		a.status = a.toolInstallLog
	}
	// A tool found by this recheck should revive the feature that needs it
	// without an application restart.
	if a.hasGoTabs() && a.root != "" && a.lsp != nil && !a.lspReady() && a.cachedToolPath("gopls") != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		a.lsp.StartAsync(ctx)
		time.AfterFunc(25*time.Second, cancel)
	}
	a.startToolVersionCheck()
}

func (a *App) recheckDevTools() {
	a.toolInstallLog = "正在重新检测开发环境…"
	a.status = a.toolInstallLog
	a.toolCheckRecheck = true
	a.refreshToolChecks()
}

// pickToolExecutable opens a native file dialog so tools installed in a
// non-standard directory can be registered without editing JSON by hand.
func (a *App) pickToolExecutable(key string) {
	a.pendingToolKey = key
	a.status = "请选择程序…"
	owner := a.hwnd
	go func() {
		path := pickExecutableNative(owner)
		select {
		case a.toolPickCh <- toolPickResult{Key: key, Path: path}:
		default:
		}
	}()
}

func (a *App) handleToolPickResult(res toolPickResult) {
	a.pendingToolKey = ""
	if res.Path == "" {
		a.status = "已取消选择程序"
		return
	}
	setToolConfiguredPath(&a.settings, res.Key, res.Path)
	a.persistSettings()
	a.refreshToolChecks()
	a.toolInstallLog = "已选择程序：" + res.Path
	a.status = a.toolInstallLog
}

// toolSearchRoots returns the directories where `go install` may have placed a
// tool: GOBIN first, then every GOPATH/bin, then the conventional ~/go/bin.
func toolSearchRoots() []string {
	seen := map[string]bool{}
	var roots []string
	add := func(dir string) {
		dir = filepath.Clean(strings.TrimSpace(dir))
		if dir == "" || dir == "." || seen[strings.ToLower(dir)] {
			return
		}
		seen[strings.ToLower(dir)] = true
		roots = append(roots, dir)
	}
	add(goBinDir())
	for _, root := range goPathList() {
		add(filepath.Join(root, "bin"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, "go", "bin"))
	}
	return roots
}

// toolSearchTrees returns the small set of trees worth a bounded recursive
// search when the binary is not in bin/PATH. Module caches are skipped.
func toolSearchTrees() []string {
	var trees []string
	seen := map[string]bool{}
	for _, root := range goPathList() {
		if root == "" || seen[strings.ToLower(root)] {
			continue
		}
		seen[strings.ToLower(root)] = true
		trees = append(trees, root)
	}
	if root := goPathRoot(); root != "" && !seen[strings.ToLower(root)] {
		trees = append(trees, root)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		fallback := filepath.Join(home, "go")
		if !seen[strings.ToLower(fallback)] {
			trees = append(trees, fallback)
		}
	}
	return trees
}

func findExecutableInTree(root, binary string) string {
	if root == "" {
		return ""
	}
	names := map[string]bool{binary: true, binary + ".exe": true}
	want := map[string]bool{"pkg": true, "mod": true, "vendor": true, ".git": true, "node_modules": true, "testdata": true}
	found := ""
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || found != "" {
			return nil
		}
		if d.IsDir() {
			name := strings.ToLower(d.Name())
			if path != root && want[name] {
				return filepath.SkipDir
			}
			if runtime.GOOS == "windows" && (strings.HasPrefix(name, "linux_") ||
				strings.HasPrefix(name, "darwin_") || strings.HasPrefix(name, "freebsd_") ||
				strings.HasPrefix(name, "openbsd_") || strings.HasPrefix(name, "netbsd_") ||
				strings.HasPrefix(name, "android_")) {
				return filepath.SkipDir
			}
			rel, _ := filepath.Rel(root, path)
			if rel != "." && strings.Count(rel, string(filepath.Separator)) >= 4 {
				return filepath.SkipDir
			}
			return nil
		}
		if names[strings.ToLower(d.Name())] && executableFile(path) {
			found = path
		}
		return nil
	})
	return found
}

func candidateToolPaths(t devTool, roots []string) []string {
	var candidates []string
	for _, root := range roots {
		for _, name := range []string{t.Binary, t.Binary + ".exe"} {
			candidates = append(candidates, filepath.Join(root, name))
		}
	}
	if runtime.GOOS == "windows" {
		for _, base := range []string{
			os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ChocolateyInstall"),
		} {
			if base == "" {
				continue
			}
			for _, rel := range []string{
				filepath.Join("Microsoft", "WinGet", "Links"),
				filepath.Join("Programs", "gopls"),
				filepath.Join("ripgrep"),
				"bin",
			} {
				for _, name := range []string{t.Binary, t.Binary + ".exe"} {
					candidates = append(candidates, filepath.Join(base, rel, name))
				}
			}
		}
		if home := os.Getenv("USERPROFILE"); home != "" {
			for _, rel := range []string{
				filepath.Join("scoop", "shims"), filepath.Join("scoop", "apps", "ripgrep", "current"),
				"Downloads", "Desktop",
			} {
				for _, name := range []string{t.Binary, t.Binary + ".exe"} {
					candidates = append(candidates, filepath.Join(home, rel, name))
				}
			}
		}
		if publicDir := os.Getenv("PUBLIC"); publicDir != "" {
			for _, name := range []string{t.Binary, t.Binary + ".exe"} {
				candidates = append(candidates, filepath.Join(publicDir, "Downloads", name))
			}
		}
	}
	return candidates
}

func executableFile(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || st.Mode()&0o111 != 0
}

func (a *App) hasMissingTools() bool {
	for _, t := range a.toolChecks {
		if !t.Found {
			return true
		}
	}
	return false
}

func (a *App) toolByIndex(i int) *devTool {
	if i < 0 || i >= len(a.toolChecks) {
		return nil
	}
	return &a.toolChecks[i]
}

func (a *App) isToolQueued(name string) bool {
	for _, t := range a.toolQueue {
		if t.Name == name {
			return true
		}
	}
	return false
}

// installDevTool queues installs so clicking several tools never drops a
// request. One `go install` runs at a time to avoid build-cache contention.
func (a *App) installDevTool(t devTool) {
	if t.Module == "" && !t.Portable || (t.Found && !t.UpdateAvail) {
		return
	}
	if a.toolInstalling == t.Name || a.isToolQueued(t.Name) {
		return
	}
	if a.toolInstalling != "" || len(a.toolQueue) > 0 {
		a.toolQueue = append(a.toolQueue, t)
		a.toolInstallLog = "已加入安装队列: " + t.Name
		a.status = a.toolInstallLog
		return
	}
	a.startToolInstall(t)
}

// toolInstallDir is GOBIN, or GOPATH/bin when GOBIN is unset — exactly where
// `go install` puts binaries. Every Lumen-managed Go tool lives there.
func toolInstallDir() (string, error) {
	if dir := goBinDir(); dir != "" {
		return dir, nil
	}
	return "", fmt.Errorf("无法确定 GOBIN/GOPATH/bin 目录（请检查 go env）")
}

// envWithGOBIN pins both GOPATH and GOBIN for a child go command so the
// install location matches the directory Lumen searches afterwards.
func envWithGOBIN(dir string) []string {
	env := os.Environ()
	env = setEnvValue(env, "GOBIN", dir)
	env = setEnvValue(env, "GOPATH", goPathRoot())
	return env
}

func managedToolPath(t devTool) string {
	dir, err := toolInstallDir()
	if err != nil {
		return ""
	}
	for _, name := range []string{t.Binary, t.Binary + ".exe"} {
		path := filepath.Join(dir, name)
		if executableFile(path) {
			return path
		}
	}
	return ""
}

// installRipgrepPortable downloads the official Windows release and extracts
// rg.exe directly into GOBIN, avoiding winget/scoop install locations.
func installRipgrepPortable(dir string) (string, error) {
	client := &http.Client{Timeout: 60 * time.Second}
	req, err := http.NewRequest(http.MethodGet, "https://api.github.com/repos/BurntSushi/ripgrep/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "lumen-editor")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("获取 ripgrep 版本失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("获取 ripgrep 版本失败: HTTP %d", resp.StatusCode)
	}
	var release struct {
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return "", fmt.Errorf("解析 ripgrep 版本失败: %w", err)
	}
	arch := "x86_64"
	switch runtime.GOARCH {
	case "arm64":
		arch = "aarch64"
	case "386":
		arch = "i686"
	}
	preferred := arch + "-pc-windows-msvc.zip"
	fallback := arch + "-pc-windows-gnu.zip"
	assetURL := ""
	for _, want := range []string{preferred, fallback} {
		for _, asset := range release.Assets {
			if strings.EqualFold(asset.Name, want) {
				assetURL = asset.URL
				break
			}
		}
		if assetURL != "" {
			break
		}
	}
	if assetURL == "" {
		return "", fmt.Errorf("最新版 ripgrep 没有 Windows %s 便携包", arch)
	}
	dl, err := client.Get(assetURL)
	if err != nil {
		return "", fmt.Errorf("下载 ripgrep 失败: %w", err)
	}
	defer dl.Body.Close()
	if dl.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 ripgrep 失败: HTTP %d", dl.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(dl.Body, 32<<20))
	if err != nil {
		return "", fmt.Errorf("读取 ripgrep 下载失败: %w", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("ripgrep 压缩包无效: %w", err)
	}
	var entry *zip.File
	for _, f := range zr.File {
		if strings.EqualFold(filepath.Base(f.Name), "rg.exe") {
			entry = f
			break
		}
	}
	if entry == nil {
		return "", fmt.Errorf("ripgrep 压缩包中未找到 rg.exe")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp := filepath.Join(dir, "rg.exe.tmp")
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	src, err := entry.Open()
	if err != nil {
		out.Close()
		return "", err
	}
	_, copyErr := io.Copy(out, src)
	closeErr := out.Close()
	src.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	path := filepath.Join(dir, "rg.exe")
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

// startToolInstall runs one installation in the background. Results are
// delivered through a channel so the UI is never touched from the goroutine.
func (a *App) startToolInstall(t devTool) {
	a.toolInstalling = t.Name
	a.toolInstallLog = "正在安装 " + t.Name + "…"
	a.status = a.toolInstallLog
	installCtx, installCancel := context.WithCancel(context.Background())
	a.toolInstallCancel = installCancel
	go func() {
		defer installCancel()
		res := toolInstallResult{Name: t.Name}
		var out []byte
		var err error
		run := func(cmd *exec.Cmd) ([]byte, error) {
			hideToolWindow(cmd)
			return cmd.CombinedOutput()
		}
		if t.Module != "" {
			ctx, cancel := context.WithTimeout(installCtx, 15*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, "go", "install", t.Module)
			if dir, dirErr := toolInstallDir(); dirErr == nil {
				if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
					err = mkErr
				} else {
					// A private GOBIN makes the output location deterministic;
					// `go install` cannot silently place dlv somewhere the GUI
					// process cannot discover.
					cmd.Env = envWithGOBIN(dir)
					out, err = run(cmd)
				}
			} else {
				err = dirErr
			}
		} else if t.Portable {
			if dir, dirErr := toolInstallDir(); dirErr == nil {
				_, err = installRipgrepPortable(dir)
			} else {
				err = dirErr
			}
		}
		res.Output = string(out)
		if err != nil {
			// Go's "found existing package, attempting to upgrade" is often
			// followed by the real error; keep both ends of the output.
			res.Err = fmt.Errorf("%w: %s", err, headTail(strings.TrimSpace(res.Output), 160, 320))
		}
		res.Path = locateInstalledBinary(t)
		if res.Path == "" && err == nil {
			dir, _ := toolInstallDir()
			res.Err = fmt.Errorf("安装命令已完成，但未找到 %s；预期目录：%s。请点“选择…”手动指定程序", t.Binary, dir)
		}
		if res.Path != "" && err != nil {
			// The binary is usable even though the installer complained
			// (already installed / locked by another process / source change).
			res.Note = headTail(strings.TrimSpace(res.Output), 80, 160)
			res.Err = nil
		}
		select {
		case a.toolInstallCh <- res:
		default:
		}
	}()
}

// installNextTool drains the "install all" queue one tool at a time; running
// several `go install` commands concurrently only contends on the build cache.
func (a *App) installNextTool() {
	if a.toolInstalling != "" || len(a.toolQueue) == 0 {
		return
	}
	next := a.toolQueue[0]
	a.toolQueue = a.toolQueue[1:]
	a.startToolInstall(next)
}

func (a *App) installAllMissing() {
	for _, t := range a.toolChecks {
		if t.Found || (t.Module == "" && !t.Portable) {
			continue
		}
		a.installDevTool(t)
	}
}

// missingInstallableTools returns the tools Lumen can install by itself
// (`go install` or the portable ripgrep download). The Go toolchain itself is
// excluded: without it nothing can be downloaded.
func missingInstallableTools(checks []devTool) []devTool {
	var out []devTool
	for _, t := range checks {
		if t.Found {
			continue
		}
		if t.Module == "" && !t.Portable {
			continue
		}
		out = append(out, t)
	}
	return out
}

// autoInstallMissing downloads every missing gopls/dlv/staticcheck/rg in the
// background. It is the "it just works" path for a fresh machine: the tool card
// stays visible with progress, and failures fall back to the manual buttons.
func (a *App) autoInstallMissing() {
	missing := missingInstallableTools(a.toolChecks)
	if len(missing) == 0 {
		return
	}
	goMissing := false
	for _, t := range a.toolChecks {
		if t.Name == "go" && !t.Found {
			goMissing = true
		}
	}
	if goMissing {
		a.toolInstallLog = "未检测到 Go 工具链，无法自动安装 gopls/dlv/staticcheck；请先安装 Go"
		a.status = a.toolInstallLog
		return
	}
	a.showToolSetup = true
	a.autoInstallActive = true
	names := make([]string, 0, len(missing))
	for _, t := range missing {
		names = append(names, t.Name)
	}
	a.toolInstallLog = fmt.Sprintf("检测到缺少 %s，正在自动下载到 GOBIN…", strings.Join(names, "、"))
	a.status = a.toolInstallLog
	for _, t := range missing {
		a.installDevTool(t)
	}
}

func (a *App) handleToolInstallResult(res toolInstallResult) {
	a.toolInstalling = ""
	if res.Err != nil {
		a.autoInstallActive = false
		a.toolInstallLog = "安装失败: " + res.Name + "：" + res.Err.Error()
		a.status = a.toolInstallLog
		if a.toolInstalling == "" && len(a.toolQueue) == 0 {
			a.toolVersionChecked = false
		}
		a.installNextTool()
		return
	}
	for i := range a.toolChecks {
		if a.toolChecks[i].Name != res.Name {
			continue
		}
		a.toolChecks[i].Found = true
		a.toolChecks[i].Path = res.Path
		a.toolChecks[i].Issue = ""
		a.cacheToolPath(res.Name, res.Path)
		if a.toolChecks[i].Key != "" {
			setToolConfiguredPath(&a.settings, a.toolChecks[i].Key, res.Path)
		}
		break
	}
	a.persistSettings()
	a.toolInstallLog = "已安装 " + res.Name + "：" + res.Path
	if res.Note != "" {
		a.toolInstallLog += "（安装命令提示：" + res.Note + "）"
	}
	a.status = a.toolInstallLog
	if res.Name == "gopls" && a.hasGoTabs() && a.lsp != nil && !a.lspReady() && a.root != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		a.lsp.StartAsync(ctx)
		time.AfterFunc(25*time.Second, cancel)
	}
	if a.toolInstalling == "" && len(a.toolQueue) == 0 {
		// Freshly installed tools need their versions re-read the next time
		// the settings panel is shown.
		a.toolVersionChecked = false
		if a.autoInstallActive && len(missingInstallableTools(a.toolChecks)) == 0 {
			a.autoInstallActive = false
			a.showToolSetup = false
			a.toolInstallLog = "开发工具已自动安装完成（GOBIN：" + goBinDir() + "）"
			a.status = "开发工具已自动安装完成"
		}
	}
	a.installNextTool()
}

func locateInstalledBinary(t devTool) string {
	if path := managedToolPath(t); path != "" {
		return path
	}
	if path, err := exec.LookPath(t.Binary); err == nil {
		return path
	}
	for _, root := range toolSearchRoots() {
		for _, name := range []string{t.Binary, t.Binary + ".exe"} {
			full := filepath.Join(root, name)
			if executableFile(full) {
				return full
			}
		}
	}
	for _, tree := range toolSearchTrees() {
		if path := findExecutableInTree(tree, t.Binary); path != "" {
			return path
		}
	}
	// winget installs on Windows may not refresh PATH in the current process.
	for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
		if base == "" {
			continue
		}
		for _, name := range []string{t.Binary, t.Binary + ".exe"} {
			for _, rel := range []string{filepath.Join("ripgrep", name), filepath.Join("Microsoft", "WinGet", "Links", name)} {
				full := filepath.Join(base, rel)
				if st, statErr := os.Stat(full); statErr == nil && !st.IsDir() {
					return full
				}
			}
		}
	}
	return ""
}

func tailText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

func headTail(s string, head, tail int) string {
	s = strings.TrimSpace(s)
	if len(s) <= head+tail+1 {
		return s
	}
	return s[:head] + " … " + s[len(s)-tail:]
}

// startToolVersionCheck fetches installed and latest versions in the
// background. It never touches App state from the worker goroutine: results go
// through a channel that the frame loop drains.
func (a *App) startToolVersionCheck() {
	if a.toolVersionChecking || a.toolVersionChecked {
		return
	}
	var targets []devTool
	for _, t := range a.toolChecks {
		if t.Found && t.Name != "go" {
			targets = append(targets, t)
		}
	}
	if len(targets) == 0 {
		a.toolVersionChecked = true
		return
	}
	a.toolVersionChecking = true
	a.toolVersionPending = len(targets)
	go func() {
		for _, t := range targets {
			a.toolVersionCh <- toolVersionResult{
				Name:    t.Name,
				Version: installedToolVersion(t),
				Latest:  latestToolVersion(t),
			}
		}
	}()
}

func (a *App) handleToolVersionResult(res toolVersionResult) {
	for i := range a.toolChecks {
		if a.toolChecks[i].Name != res.Name {
			continue
		}
		a.toolChecks[i].Version = res.Version
		a.toolChecks[i].Latest = res.Latest
		a.toolChecks[i].UpdateAvail = res.Version != "" && res.Latest != "" && versionNewer(res.Latest, res.Version)
		break
	}
	if a.toolVersionPending > 0 {
		a.toolVersionPending--
	}
	if a.toolVersionPending == 0 {
		a.toolVersionChecking = false
		a.toolVersionChecked = true
	}
}

// settingsToolRow renders one tool with its install/update state.
func (a *App) settingsToolRow(i int) layout.Widget {
	return func(gtx C) D {
		if i >= len(a.toolChecks) {
			return D{Size: image.Pt(0, 0)}
		}
		t := a.toolChecks[i]
		installable := t.Module != "" || t.Portable
		statusText, statusCol := "未安装", a.ui.Warn
		action, actionCol := "", a.ui.Accent
		onClick := func() {}
		if t.Found {
			statusText, statusCol = "已安装", a.ui.Ok
			if t.Version != "" {
				statusText += "  v" + t.Version
			}
			if t.UpdateAvail {
				statusText = fmt.Sprintf("v%s → v%s", t.Version, t.Latest)
				statusCol = a.ui.Warn
				if installable {
					action, actionCol = "更新", a.ui.Warn
					onClick = func() { a.installDevTool(t) }
				}
			}
		} else if installable {
			action = "安装"
			onClick = func() { a.installDevTool(t) }
		} else {
			statusText = "请手动安装"
		}
		if action != "" {
			switch {
			case a.toolInstalling == t.Name:
				if !strings.HasSuffix(action, "…") {
					action += "中…"
				}
			case a.isToolQueued(t.Name):
				action = "排队中…"
			}
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, a.txt(statusText, 11, statusCol, 400).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, a.txt(t.Purpose, 10, a.ui.TextFaint, 400).Layout)
			}),
			layout.Flexed(1, flexFill),
			layout.Rigid(func(gtx C) D {
				if t.Key == "" {
					return D{Size: image.Pt(0, 0)}
				}
				return a.toolActionButton(gtx, fmt.Sprintf("settings.tool.pick.%d", i), "选择…", func() {
					a.pickToolExecutable(t.Key)
				})
			}),
			layout.Rigid(func(gtx C) D {
				if action == "" {
					return D{Size: image.Pt(0, 0)}
				}
				return a.iconButton(gtx, a.overlayAction(fmt.Sprintf("settings.tool.%d", i)), action, 11, actionCol, onClick)
			}),
		)
	}
}

var versionRE = regexp.MustCompile(`v?(\d+(?:\.\d+){1,3})`)

func parseVersion(s string) string {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return m[1]
}

func installedToolVersion(t devTool) string {
	var args []string
	switch t.Name {
	case "gopls", "dlv":
		args = []string{"version"}
	case "staticcheck":
		args = []string{"-version"}
	case "rg":
		args = []string{"--version"}
	}
	if len(args) == 0 || t.Path == "" {
		return ""
	}
	cmd := exec.Command(t.Path, args...)
	hideToolWindow(cmd)
	// A wedged tool must not leave the update check pending forever.
	done := make(chan struct{})
	var out []byte
	var err error
	go func() {
		out, err = cmd.CombinedOutput()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(6 * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return ""
	}
	if err != nil {
		return ""
	}
	s := string(out)
	// staticcheck prints "staticcheck 2025.1.1 (v0.6.1)": the parenthesised
	// module version is what the module proxy reports.
	if idx := strings.LastIndex(s, "(v"); idx >= 0 {
		if v := parseVersion(s[idx+1:]); v != "" {
			return v
		}
	}
	return parseVersion(s)
}

func latestToolVersion(t devTool) string {
	var urls []string
	field := "Version"
	switch t.Name {
	case "gopls":
		urls = []string{
			"https://proxy.golang.org/golang.org/x/tools/gopls/@latest",
			"https://goproxy.cn/golang.org/x/tools/gopls/@latest",
		}
	case "dlv":
		urls = []string{
			"https://proxy.golang.org/github.com/go-delve/delve/@latest",
			"https://goproxy.cn/github.com/go-delve/delve/@latest",
		}
	case "staticcheck":
		urls = []string{
			"https://proxy.golang.org/honnef.co/go/tools/@latest",
			"https://goproxy.cn/honnef.co/go/tools/@latest",
		}
	case "rg":
		urls = []string{"https://api.github.com/repos/BurntSushi/ripgrep/releases/latest"}
		field = "tag_name"
	}
	client := &http.Client{Timeout: 5 * time.Second}
	for _, url := range urls {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "lumen-editor")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			continue
		}
		var payload map[string]any
		decodeErr := json.NewDecoder(resp.Body).Decode(&payload)
		resp.Body.Close()
		if decodeErr != nil {
			continue
		}
		value, _ := payload[field].(string)
		if value != "" {
			return parseVersion(value)
		}
	}
	return ""
}

// versionNewer compares dot-separated numeric version components.
func versionNewer(latest, current string) bool {
	parse := func(s string) []int {
		parts := strings.Split(s, ".")
		out := make([]int, 0, len(parts))
		for _, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil {
				break
			}
			out = append(out, n)
		}
		return out
	}
	a, b := parse(latest), parse(current)
	for i := 0; i < len(a) || i < len(b); i++ {
		av, bv := 0, 0
		if i < len(a) {
			av = a[i]
		}
		if i < len(b) {
			bv = b[i]
		}
		if av > bv {
			return true
		}
		if av < bv {
			return false
		}
	}
	return false
}

// toolActionButton keeps the install/update column the same width for every
// row, so long labels such as "安装中…" never shift the card alignment.
func (a *App) toolActionButton(gtx C, id, label string, fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && fn != nil {
			fn()
		}
		sz := image.Pt(gtx.Dp(unit.Dp(86)), gtx.Dp(unit.Dp(30)))
		gtx.Constraints = layout.Exact(sz)
		if clk.Hovered() {
			fillRRect(gtx, image.Rect(4, 1, sz.X-4, sz.Y-1), a.ui.AccentSoft, float32(gtx.Dp(unit.Dp(6))))
		}
		return layout.Center.Layout(gtx, a.txtRaw(label, 11, a.ui.Accent, 500).Layout)
	})
}

// toolSetupOverlay is shown once at startup when tools are missing.
func (a *App) toolSetupOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(720)), sz.X-gtx.Dp(unit.Dp(40)))
	missing := 0
	for _, t := range a.toolChecks {
		if !t.Found {
			missing++
		}
	}
	rowH := gtx.Dp(unit.Dp(38))
	h := gtx.Dp(unit.Dp(118)) + rowH*len(a.toolChecks)
	if h > sz.Y-gtx.Dp(unit.Dp(80)) {
		h = sz.Y - gtx.Dp(unit.Dp(80))
	}
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(8), Top: unit.Dp(12), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("开发环境检查", 14, a.ui.Text, 600).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, a.overlayAction("tools.close"), "×", 14, a.ui.TextFaint, func() { a.showToolSetup = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				msg := fmt.Sprintf("已检测到 %d 项缺失，安装后即可使用对应功能：", missing)
				if missing == 0 {
					msg = "开发环境已就绪。"
				}
				if a.toolInstallLog != "" {
					msg = a.toolInstallLog
				}
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(8)}.Layout(gtx,
					a.txt(msg, 11.5, a.ui.TextDim, 400).Layout)
			}),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
					return a.toolList.Layout(gtx, len(a.toolChecks), func(gtx C, i int) D {
						t := a.toolChecks[i]
						gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, rowH))
						status := "已安装"
						statusCol := a.ui.Ok
						if !t.Found {
							status = t.Issue
							statusCol = a.ui.Warn
						}
						installable := t.Module != "" || t.Portable
						nameW, actionW := gtx.Dp(unit.Dp(96)), gtx.Dp(unit.Dp(86))
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								gtx.Constraints.Min.X = nameW
								return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(8)}.Layout(gtx,
									a.txt(t.Name, 12, a.ui.Text, 600).Layout)
							}),
							layout.Flexed(1, func(gtx C) D {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(a.txt(t.Purpose, 10.5, a.ui.TextDim, 400).Layout),
									layout.Rigid(a.txt(status, 10, statusCol, 400).Layout),
								)
							}),
							layout.Rigid(func(gtx C) D {
								if t.Found || !installable {
									return D{Size: image.Pt(actionW, 0)}
								}
								label := "安装"
								if a.toolInstalling == t.Name {
									label = "安装中…"
								} else if a.isToolQueued(t.Name) {
									label = "排队中…"
								}
								return a.toolActionButton(gtx, fmt.Sprintf("tools.install.%d", i), label, func() {
									if tool := a.toolByIndex(i); tool != nil {
										a.installDevTool(*tool)
									}
								})
							}),
						)
					})
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Top: unit.Dp(4), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, a.overlayAction("tools.installAll"), "一键安装全部", 11, a.ui.Text, a.installAllMissing)
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, a.overlayAction("tools.recheck"), "重新检测", 11, a.ui.TextDim, a.recheckDevTools)
						}),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, a.overlayAction("tools.later"), "稍后", 11, a.ui.TextDim, func() { a.showToolSetup = false })
						}),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, a.overlayAction("tools.disable"), "不再提示", 11, a.ui.TextDim, func() {
								a.settings.CheckTools = false
								a.persistSettings()
								a.showToolSetup = false
							})
						}),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}
