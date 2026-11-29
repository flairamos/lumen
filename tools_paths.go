package main

// toolSettingsKey maps a tool binary name to the settings.json field that can
// override its location.
var toolSettingsKey = map[string]string{
	"gopls":       "goplsPath",
	"dlv":         "dlvPath",
	"staticcheck": "staticcheckPath",
	"rg":          "ripgrepPath",
}

// cachedToolPath reports a tool path discovered earlier in this session without
// probing the filesystem or spawning `go env`. Use this on hot paths (searches,
// per-keystroke work) and toolPath for one-off launches.
func (a *App) cachedToolPath(name string) string {
	if p := a.toolPaths[name]; p != "" {
		return p
	}
	for _, t := range a.toolChecks {
		if t.Name == name && t.Found && t.Path != "" {
			a.cacheToolPath(name, t.Path)
			return t.Path
		}
	}
	return ""
}

// toolPath returns the absolute path of an external tool for the code that
// actually launches it. The development-tool panel and the LSP, debugger,
// quality checker and search all go through this single resolver, so a tool
// reported as installed is also a tool that can be started.
//
// Results are cached for the session. Empty results are deliberately not
// cached: a tool installed while Lumen is running is found on the next call.
func (a *App) toolPath(name string) string {
	if p := a.toolPaths[name]; p != "" {
		return p
	}
	for _, t := range a.toolChecks {
		if t.Name == name && t.Found && t.Path != "" {
			a.cacheToolPath(name, t.Path)
			return t.Path
		}
	}
	configured := toolConfiguredPath(a.settings, toolSettingsKey[name])
	p := resolveExternalTool(configured, name)
	if p != "" {
		a.cacheToolPath(name, p)
	}
	return p
}

func (a *App) cacheToolPath(name, path string) {
	if a.toolPaths == nil {
		a.toolPaths = make(map[string]string, 4)
	}
	a.toolPaths[name] = path
}

// invalidateToolPaths drops the cached resolver results after the settings or
// the installed tool set changed.
func (a *App) invalidateToolPaths() {
	a.toolPaths = nil
}
