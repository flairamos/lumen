package searchfiles

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// searchGit enumerates candidate files with git ls-files and scans them. used
// reports whether absRoot is inside a git work tree; when it is false the
// caller falls back to the built-in walker.
func searchGit(ctx context.Context, absRoot, gitPath, query string, opts Options) (Result, bool, error) {
	m, err := newMatcher(query, opts)
	if err != nil {
		return Result{}, false, err
	}
	cmd := gitHelperCommand(ctx, gitPath, absRoot,
		"ls-files", "-z", "--cached", "--others", "--exclude-standard")
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	wait, startErr := startProcess(ctx, cmd)
	if startErr == nil {
		err = wait()
	} else {
		err = startErr
	}
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, true, ctx.Err()
		}
		// Not a git work tree (or git refused for another reason): fall back.
		return Result{}, false, nil
	}
	paths := parseGitLsFiles(outBuf.Bytes())

	c := newCollector(opts)
	if limit := opts.maxFiles(); len(paths) > limit {
		paths = paths[:limit]
		c.truncated = true
	}
	for _, relPath := range paths {
		if err := ctx.Err(); err != nil {
			return Result{}, true, err
		}
		if err := scanFile(c, m, filepath.Join(absRoot, relPath), relPath); err != nil {
			break
		}
	}
	return c.result(engineGit), true, nil
}

// gitHelperCommand builds one read-only git helper for root. It is the only
// place this package launches git, so every caller gets the same isolation
// flags and the hidden console: Lumen is a windowsgui process, and a plain
// exec makes Windows create a command window that vanishes again the moment
// the short-lived helper exits. stderr is dropped because callers only branch
// on the error.
func gitHelperCommand(ctx context.Context, gitPath, root string, args ...string) *exec.Cmd {
	full := append([]string{"-C", root, "-c", "core.fsmonitor=false", "-c", "diff.external="}, args...)
	cmd := hiddenCommandContext(ctx, gitPath, full...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	cmd.Stderr = io.Discard
	return cmd
}

// parseGitLsFiles splits the NUL-separated output of `git ls-files -z` into
// clean, de-duplicated relative paths.
func parseGitLsFiles(out []byte) []string {
	fields := bytes.Split(out, []byte{0})
	seen := make(map[string]struct{}, len(fields))
	paths := make([]string, 0, len(fields))
	for _, field := range fields {
		if len(field) == 0 {
			continue
		}
		// git always reports forward slashes, even on Windows.
		rel := filepath.Clean(filepath.FromSlash(string(field)))
		if rel == "." || rel == ".." || filepath.IsAbs(rel) ||
			filepath.VolumeName(rel) != "" ||
			strings.HasPrefix(rel, string(filepath.Separator)) ||
			strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		key := rel
		if caseInsensitiveFS {
			key = strings.ToLower(rel)
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		paths = append(paths, rel)
	}
	return paths
}
