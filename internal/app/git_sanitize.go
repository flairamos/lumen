package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A cloned repository controls .git/config and .gitattributes. Together they can
// define a clean/smudge/process filter or a diff driver whose command git runs
// while it merely *reads* status or a diff — `git status` hashes worktree files
// through the clean filter, and `git diff` runs textconv — so an untrusted
// checkout could execute code the moment Lumen refreshes the panel. Filters have
// no "off" flag, so every filter the repository defines is overridden with an
// empty command until the user trusts the repository. Textconv is switched off
// per command with --no-textconv (see loadGitDiff/loadCommitDiff).

// gitTrustedRepos mirrors the user-level trust list for the package-level git
// helpers, which have no App receiver.
var gitTrustedRepos struct {
	mu  sync.Mutex
	set map[string]bool
}

// setTrustedGitRepos publishes the trust list and drops the cached overrides,
// because trusting a repository makes its filters usable again.
func setTrustedGitRepos(repos []string) {
	set := make(map[string]bool, len(repos))
	for _, repo := range repos {
		if repo != "" {
			set[trustKey(repo)] = true
		}
	}
	gitTrustedRepos.mu.Lock()
	gitTrustedRepos.set = set
	gitTrustedRepos.mu.Unlock()

	gitFilterArgs.mu.Lock()
	gitFilterArgs.cache = map[string][]string{}
	gitFilterArgs.stamps = map[string]string{}
	gitFilterArgs.mu.Unlock()
}

func gitRepoTrustedPath(root string) bool {
	gitTrustedRepos.mu.Lock()
	defer gitTrustedRepos.mu.Unlock()
	return gitTrustedRepos.set[trustKey(root)]
}

var gitFilterArgs struct {
	mu    sync.Mutex
	cache map[string][]string
	// stamps records the configuration files (and their mtimes) the cached
	// arguments were built from. A filter that appears later must not stay
	// active, so the cache is dropped when the configuration changes.
	stamps map[string]string
}

// gitFilterOverrides returns the -c arguments that neutralize every filter the
// repository can reach. The result is cached per repository and invalidated
// when any configuration file it was built from changes. An enumeration
// failure is returned as an error and never cached: running git without the
// overrides would let an untrusted checkout execute its own filter commands.
func gitFilterOverrides(root string) ([]string, error) {
	if root == "" || gitRepoTrustedPath(root) {
		return nil, nil
	}
	stamp, cacheable := gitConfigStamp(root)
	if cacheable {
		gitFilterArgs.mu.Lock()
		cached, ok := gitFilterArgs.cache[root]
		cachedStamp, hasStamp := gitFilterArgs.stamps[root]
		gitFilterArgs.mu.Unlock()
		if ok && hasStamp && cachedStamp == stamp {
			return cached, nil
		}
	}
	args, err := enumerateFilterOverrides(root)
	if err != nil {
		return nil, err
	}
	if cacheable {
		gitFilterArgs.mu.Lock()
		if gitFilterArgs.cache == nil {
			gitFilterArgs.cache = map[string][]string{}
		}
		if gitFilterArgs.stamps == nil {
			gitFilterArgs.stamps = map[string]string{}
		}
		gitFilterArgs.cache[root] = args
		gitFilterArgs.stamps[root] = stamp
		gitFilterArgs.mu.Unlock()
	}
	return args, nil
}

// resolveGitDirs resolves the per-worktree git directory and the common git
// directory of root. A linked worktree or submodule stores `.git` as a file
// containing "gitdir: <path>", and a linked worktree keeps a `commondir` file
// pointing back at the main repository's .git.
func resolveGitDirs(root string) (gitDir, commonDir string, ok bool) {
	if root == "" {
		return "", "", false
	}
	dotGit := filepath.Join(root, ".git")
	fi, err := os.Stat(dotGit)
	if err != nil {
		return "", "", false
	}
	gitDir = dotGit
	if !fi.IsDir() {
		data, rerr := os.ReadFile(dotGit)
		if rerr != nil {
			return "", "", false
		}
		line := strings.TrimSpace(string(data))
		if !strings.HasPrefix(strings.ToLower(line), "gitdir:") {
			return "", "", false
		}
		dir := strings.TrimSpace(line[len("gitdir:"):])
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		gitDir = filepath.Clean(dir)
	}
	commonDir = gitDir
	if data, rerr := os.ReadFile(filepath.Join(gitDir, "commondir")); rerr == nil {
		dir := strings.TrimSpace(string(data))
		if dir != "" {
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(gitDir, dir)
			}
			commonDir = filepath.Clean(dir)
		}
	}
	return gitDir, commonDir, true
}

// gitConfigFiles lists the configuration files that can contribute a filter:
// the repository's common config, a worktree's config.worktree, the global and
// system files and any files pulled in through [include]/[includeIf]. A
// linked worktree or submodule stores `.git` as a file pointing at the real
// git dir, so the directory is resolved instead of assuming `<root>/.git`.
func gitConfigFiles(root string) ([]string, bool) {
	gitDir, commonDir, ok := resolveGitDirs(root)
	if !ok {
		return nil, false
	}
	var files []string
	add := func(path string) {
		if path == "" {
			return
		}
		files = append(files, path)
	}
	add(filepath.Join(commonDir, "config"))
	add(filepath.Join(gitDir, "config.worktree"))
	if p := os.Getenv("GIT_CONFIG_GLOBAL"); p != "" {
		add(p)
	} else {
		if home, herr := os.UserHomeDir(); herr == nil && home != "" {
			add(filepath.Join(home, ".gitconfig"))
			xdg := os.Getenv("XDG_CONFIG_HOME")
			if xdg == "" {
				xdg = filepath.Join(home, ".config")
			}
			add(filepath.Join(xdg, "git", "config"))
		}
	}
	if p := os.Getenv("GIT_CONFIG_SYSTEM"); p != "" {
		add(p)
	}
	add("/etc/gitconfig")
	// Follow simple [include] / [includeIf] path entries so a filter added
	// through an include file still invalidates the cache.
	seen := map[string]bool{}
	for i := 0; i < len(files); i++ {
		path := files[i]
		if seen[path] {
			continue
		}
		seen[path] = true
		base := filepath.Dir(path)
		for _, inc := range gitIncludePaths(path) {
			if strings.HasPrefix(inc, "~/") || strings.HasPrefix(inc, `~\`) {
				if home, herr := os.UserHomeDir(); herr == nil {
					inc = filepath.Join(home, inc[2:])
				}
			} else if !filepath.IsAbs(inc) {
				inc = filepath.Join(base, inc)
			}
			add(filepath.Clean(inc))
		}
	}
	return files, true
}

// gitIncludePaths extracts path values from [include] and [includeIf]
// sections of one config file. Unknown syntax is ignored; the caller still
// re-enumerates when the file's own mtime changes.
func gitIncludePaths(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	inInclude := false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			low := strings.ToLower(line)
			inInclude = strings.HasPrefix(low, "[include]") || strings.HasPrefix(low, "[includeif")
			continue
		}
		if !inInclude {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		if key != "path" {
			continue
		}
		val := strings.TrimSpace(line[eq+1:])
		val = strings.Trim(val, `"`)
		if val != "" {
			out = append(out, val)
		}
	}
	return out
}

// gitConfigStamp builds a cache key from every configuration file that can
// feed the filter list. ok is false when the repository layout could not be
// resolved, in which case the overrides are recomputed on every call.
func gitConfigStamp(root string) (stamp string, ok bool) {
	files, ok := gitConfigFiles(root)
	if !ok {
		return "", false
	}
	var b strings.Builder
	for _, path := range files {
		fi, err := os.Stat(path)
		if err != nil {
			// Include files may legitimately be absent; still record the path
			// so creating it later changes the stamp.
			b.WriteString(path)
			b.WriteString(":missing\n")
			continue
		}
		b.WriteString(path)
		b.WriteByte(':')
		b.WriteString(fi.ModTime().UTC().String())
		b.WriteByte(':')
		b.WriteString(strconv.FormatInt(fi.Size(), 10))
		b.WriteByte('\n')
	}
	return b.String(), true
}

// enumerateFilterOverrides asks git for the filter keys in the whole
// configuration chain (system, global and the repository's own). Only the
// repository's own scope was enumerated before, so a filter defined in the
// user's global configuration could still run for an untrusted repository: the
// repository only has to name it in .gitattributes.
//
// Reading configuration never runs a filter, and the empty value we pass back
// disables the command without breaking the query: git then compares raw
// content.
func enumerateFilterOverrides(root string) ([]string, error) {
	out, err := runGitRaw(root, 5*time.Second, "config", "-z", "--name-only",
		"--get-regexp", `^filter\..*\.(clean|smudge|process)$`)
	if err != nil {
		// git config exits 1 with no output when no key matches. That is the
		// common case for a repository (and user) without filters, not an
		// enumeration failure; only a real error must block git entirely.
		if gitExitCode(err, 1) && strings.TrimSpace(out) == "" {
			return nil, nil
		}
		return nil, err
	}
	var args []string
	seen := make(map[string]bool)
	for _, raw := range strings.Split(out, "\x00") {
		name := strings.TrimSpace(raw)
		if !strings.HasPrefix(name, "filter.") || seen[name] {
			continue
		}
		seen[name] = true
		args = append(args, "-c", name+"=")
	}
	return args, nil
}
