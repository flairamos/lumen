package app

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"lumen/internal/searchfiles"
)

// replaceSummary describes a workspace-wide replace. It is shown after the
// operation and used by tests.
type replaceSummary struct {
	Files        int
	Replacements int
	Errors       []string
}

// buildReplacePattern converts the search switches into one regular expression.
// Literal searches are quoted; whole-word wraps the expression in word
// boundaries. In case-insensitive mode the pattern is anchored with (?i).
func buildReplacePattern(query string, caseSensitive, regex, wholeWord bool) (*regexp.Regexp, error) {
	pattern := query
	if !regex {
		pattern = regexp.QuoteMeta(query)
	}
	if wholeWord {
		pattern = `\b(?:` + pattern + `)\b`
	}
	if !caseSensitive {
		pattern = `(?i)` + pattern
	}
	return regexp.Compile(pattern)
}

// replaceInFiles performs a search with the same engine/options as the search
// sidebar, then replaces every match in the matched files. It writes through
// writeFileAtomic so a failed write cannot leave a truncated source file.
//
// The replacement text follows editor conventions: regular-expression mode
// expands $1/$name; literal and whole-word searches insert the replacement
// verbatim (so a literal `$` is not interpreted as a capture group).
func replaceInFiles(root, query, replacement string, caseSensitive, regex, wholeWord bool) (replaceSummary, error) {
	return replaceInFilesWith(root, query, replacement, "", caseSensitive, regex, wholeWord)
}

// replaceInFilesWith is replaceInFiles with an explicit ripgrep executable, so
// the workspace replace uses the same tool the user configured as the search
// sidebar does.
func replaceInFilesWith(root, query, replacement, ripgrepPath string, caseSensitive, regex, wholeWord bool) (replaceSummary, error) {
	var out replaceSummary
	if strings.TrimSpace(root) == "" || query == "" {
		return out, fmt.Errorf("搜索内容不能为空")
	}
	pattern, err := buildReplacePattern(query, caseSensitive, regex, wholeWord)
	if err != nil {
		return out, fmt.Errorf("正则表达式无效: %w", err)
	}
	literalReplacement := !regex
	searchQuery := query
	searchRegex := regex
	if wholeWord {
		searchQuery = pattern.String()
		searchRegex = true
	}
	result, err := searchfiles.SearchWith(root, searchQuery, ripgrepPath, searchfiles.Options{
		// Workspace replace only needs enough hits to identify the files; it
		// re-scans each matched file. A 200k-hit result kept a full line string
		// per hit and could consume hundreds of MB on generated repos.
		MaxHits:       50000,
		MaxFiles:      20000,
		CaseSensitive: caseSensitive,
		Regex:         searchRegex,
	})
	if err != nil {
		return out, err
	}
	if result.Truncated {
		// Replacing only the returned prefix would silently leave later
		// matches untouched while reporting success. Refuse up front instead.
		return out, fmt.Errorf("匹配结果超过上限（50000 处 / 20000 个文件），未执行替换；请缩小范围后重试")
	}

	seen := make(map[string]bool, len(result.Hits))
	for _, hit := range result.Hits {
		path := hit.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		path = filepath.Clean(path)
		if seen[path] {
			continue
		}
		seen[path] = true
		// This function writes, so it re-checks what the search engine already
		// filtered: a symlink or a path outside the workspace must never be
		// rewritten through.
		if st, lerr := os.Lstat(path); lerr != nil || !st.Mode().IsRegular() {
			continue
		}
		if rel, rerr := filepath.Rel(root, path); rerr != nil || rel == ".." ||
			strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			out.Errors = append(out.Errors, filepath.Base(path)+": 不在工作区内，已跳过")
			continue
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			out.Errors = append(out.Errors, filepath.Base(path)+": "+readErr.Error())
			continue
		}
		if looksBinary(data) {
			continue
		}
		text := string(data)
		matches := pattern.FindAllStringIndex(text, -1)
		if len(matches) == 0 {
			continue
		}
		var updated string
		if literalReplacement {
			updated = pattern.ReplaceAllLiteralString(text, replacement)
		} else {
			updated = pattern.ReplaceAllString(text, replacement)
		}
		if updated == text {
			continue
		}
		if err := writeFileAtomic(path, []byte(updated)); err != nil {
			out.Errors = append(out.Errors, filepath.Base(path)+": "+err.Error())
			continue
		}
		out.Files++
		out.Replacements += len(matches)
	}
	return out, nil
}
