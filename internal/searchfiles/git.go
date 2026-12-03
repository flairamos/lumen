package searchfiles

import (
	"bytes"
	"context"
	"io"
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
	cmd := exec.CommandContext(ctx, gitPath, "-C", absRoot,
		"ls-files", "-z", "--cached", "--others", "--exclude-standard")
	cmd.Stderr = io.Discard
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, true, ctx.Err()
		}
		// Not a git work tree (or git refused for another reason): fall back.
		return Result{}, false, nil
	}
	paths := parseGitLsFiles(out)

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
