package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// goEnvSnapshot is the subset of `go env` Lumen manages.
//
// The editor is Go-only, so all Go tooling lives in one place:
//   - GOBIN (or GOBIN's Go default GOPATH/bin) owns gopls, dlv, staticcheck and
//     the portable ripgrep binary;
//   - GOPATH owns the module cache and Lumen's own state/cache directory
//     (<GOPATH>/lumen), instead of scattering files through %AppData%.
type goEnvSnapshot struct {
	GOPATHs []string
	GOBIN   string
	loaded  bool
	at      time.Time
	// key fingerprints the environment variables the snapshot came from, so a
	// test (or a future preference) that changes GOPATH/GOBIN refreshes it.
	key string
}

var (
	goEnvMu    sync.Mutex
	goEnvCache goEnvSnapshot
)

const goEnvTTL = 30 * time.Second

func currentGoEnvKey() string {
	return os.Getenv("GOPATH") + "\x00" + os.Getenv("GOBIN")
}

// resetGoEnvCache forces the next lookup to re-read `go env`. Tests use it
// after t.Setenv; runtime code rarely needs it.
func resetGoEnvCache() {
	goEnvMu.Lock()
	goEnvCache.loaded = false
	goEnvMu.Unlock()
}

// lookupGoEnv reads GOPATH/GOBIN from the environment, falling back to
// `go env`. Results are cached briefly: the values never change while Lumen
// runs, but a fresh toolchain install can appear later in the session.
func lookupGoEnv(force bool) goEnvSnapshot {
	key := currentGoEnvKey()
	goEnvMu.Lock()
	if !force && goEnvCache.loaded && goEnvCache.key == key && time.Since(goEnvCache.at) < goEnvTTL {
		snap := goEnvCache
		goEnvMu.Unlock()
		return snap
	}
	goEnvMu.Unlock()

	// Do not hold the cache lock while spawning `go env`: a cold toolchain can
	// take hundreds of milliseconds, and other goroutines must not queue behind
	// the subprocess.
	snap := readGoEnv()
	snap.loaded = true
	snap.at = time.Now()
	snap.key = key
	goEnvMu.Lock()
	goEnvCache = snap
	goEnvMu.Unlock()
	return snap
}

// readGoEnv prefers the process environment and asks `go env` only when a value
// is missing. The command is hidden so it never flashes a console window.
func readGoEnv() goEnvSnapshot {
	snap := goEnvSnapshot{
		GOPATHs: splitGoPath(os.Getenv("GOPATH")),
		GOBIN:   strings.TrimSpace(os.Getenv("GOBIN")),
	}
	if len(snap.GOPATHs) > 0 && snap.GOBIN != "" {
		return snap
	}
	cmd := exec.Command("go", "env", "GOPATH", "GOBIN")
	hideToolWindow(cmd)
	out, err := cmd.Output()
	if err == nil {
		lines := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
		if len(lines) > 0 && strings.TrimSpace(lines[0]) != "" {
			snap.GOPATHs = splitGoPath(lines[0])
		}
		if len(lines) > 1 && strings.TrimSpace(lines[1]) != "" {
			snap.GOBIN = strings.TrimSpace(lines[1])
		}
	}
	if len(snap.GOPATHs) == 0 {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			snap.GOPATHs = []string{filepath.Join(home, "go")}
		}
	}
	return snap
}

func splitGoPath(raw string) []string {
	var out []string
	for _, p := range filepath.SplitList(strings.TrimSpace(raw)) {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, filepath.Clean(p))
		}
	}
	return out
}

// resolveGoBin implements Go's own rule: GOBIN wins, otherwise the first
// GOPATH entry's bin directory.
func resolveGoBin(gobin string, gopaths []string) string {
	if gobin = strings.TrimSpace(gobin); gobin != "" {
		return filepath.Clean(gobin)
	}
	if len(gopaths) > 0 {
		return filepath.Join(gopaths[0], "bin")
	}
	return ""
}

// goBinDir is the managed tool directory (GOBIN, else GOPATH/bin).
func goBinDir() string {
	s := lookupGoEnv(false)
	if dir := resolveGoBin(s.GOBIN, s.GOPATHs); dir != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "go", "bin")
	}
	return ""
}

// goPathRoot is the first GOPATH entry, used for the module cache and Lumen's
// state directory.
func goPathRoot() string {
	s := lookupGoEnv(false)
	if len(s.GOPATHs) > 0 {
		return s.GOPATHs[0]
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "go")
	}
	return ""
}

// goPathList returns every GOPATH entry (Go supports a list).
func goPathList() []string {
	return lookupGoEnv(false).GOPATHs
}

// lumenStateDir is <GOPATH>/lumen (created on demand). If GOPATH is not
// writable it falls back to the platform config directory, then temp.
func lumenStateDir() string {
	if root := goPathRoot(); root != "" {
		dir := filepath.Join(root, "lumen")
		if err := os.MkdirAll(dir, 0o755); err == nil {
			return dir
		}
	}
	if base, err := os.UserConfigDir(); err == nil && base != "" {
		dir := filepath.Join(base, "lumen")
		if err := os.MkdirAll(dir, 0o755); err == nil {
			return dir
		}
	}
	dir := filepath.Join(os.TempDir(), "lumen")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

// legacyStateDir is the pre-GOPATH location, kept only for migration.
func legacyStateDir() string {
	if base, err := os.UserConfigDir(); err == nil && base != "" {
		return filepath.Join(base, "lumen")
	}
	return ""
}

// goToolEnv returns the process environment with GOPATH and GOBIN pinned to the
// directories Lumen manages. Child tools (go install, go vet, gopls) then agree
// with the path resolver instead of relying on inherited defaults.
func goToolEnv() []string {
	env := os.Environ()
	root := goPathRoot()
	bin := goBinDir()
	env = setEnvValue(env, "GOPATH", root)
	env = setEnvValue(env, "GOBIN", bin)
	return env
}

func setEnvValue(env []string, key, value string) []string {
	if value == "" {
		return env
	}
	prefix := key + "="
	out := env[:0]
	for _, kv := range env {
		if !strings.HasPrefix(strings.ToUpper(kv), strings.ToUpper(prefix)) {
			out = append(out, kv)
		}
	}
	return append(out, prefix+value)
}
