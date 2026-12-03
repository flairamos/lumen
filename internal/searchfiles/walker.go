package searchfiles

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// searchBuiltin is the fallback engine: it walks the tree itself, honouring
// the .gitignore file found in each directory.
func searchBuiltin(ctx context.Context, absRoot, query string, opts Options) (Result, error) {
	m, err := newMatcher(query, opts)
	if err != nil {
		return Result{}, err
	}
	c := newCollector(opts)
	if err := walkTree(ctx, c, m, absRoot, "", nil); err != nil && !errors.Is(err, errStop) {
		return Result{}, err
	}
	return c.result(engineBuiltin), nil
}

// walkTree recursively visits absDir, carrying the ignore rules inherited from
// its ancestors. relDir is slash-separated and relative to the search root.
func walkTree(ctx context.Context, c *collector, m *matcher, absDir, relDir string, rules []ignoreRule) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(absDir)
	if err != nil {
		// Unreadable directory: skip it rather than failing the whole search.
		return nil
	}
	if local := readGitignoreRules(absDir, relDir); len(local) > 0 {
		merged := make([]ignoreRule, 0, len(rules)+len(local))
		merged = append(merged, rules...)
		merged = append(merged, local...)
		rules = merged
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if name == ".git" {
			// Never search git's own database.
			continue
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			// Do not follow symlinks: avoids cycles and escaping the root.
			continue
		}
		relPath := joinSlash(relDir, name)
		isDir := entry.IsDir()
		if isIgnored(rules, relPath, name, isDir) {
			continue
		}
		absPath := filepath.Join(absDir, name)
		if isDir {
			if err := walkTree(ctx, c, m, absPath, relPath, rules); err != nil {
				return err
			}
			continue
		}
		if err := scanFile(c, m, absPath, filepath.FromSlash(relPath)); err != nil {
			return err
		}
	}
	return nil
}

// readGitignoreRules parses the .gitignore file in absDir, if any.
func readGitignoreRules(absDir, relDir string) []ignoreRule {
	data, err := os.ReadFile(filepath.Join(absDir, ".gitignore"))
	if err != nil || len(data) > 1<<20 {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	rules := make([]ignoreRule, 0, len(lines))
	for _, line := range lines {
		if rule, ok := parseIgnoreRule(line, relDir); ok {
			rules = append(rules, rule)
		}
	}
	return rules
}

// joinSlash joins two slash-separated relative path fragments.
func joinSlash(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}
