// Package searchfiles implements workspace-wide text search for the Lumen
// editor (the engine behind Ctrl+Shift+F).
//
// Three engines are tried in order of preference:
//
//  1. ripgrep, when an rg executable can be found;
//  2. git, using `git ls-files` to enumerate candidates when the search root
//     lives inside a git work tree;
//  3. a built-in .gitignore-aware directory walker.
//
// All engines return the same Result shape: hits sorted by path, then line,
// then match offset, with 1-based line numbers, 1-based rune columns, and byte
// offsets into Hit.LineText so the UI can highlight the match without
// re-searching the line.
package searchfiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Engine names reported in Result.Engine.
const (
	engineRipgrep = "ripgrep"
	engineGit     = "git ls-files"
	engineBuiltin = "内置 gitignore"
)

// Limits used when the matching Options field is zero or negative.
const (
	DefaultMaxHits  = 500
	DefaultMaxFiles = 50000
)

const (
	// maxFileBytes is the largest file the git and built-in engines read.
	// Bigger files are skipped instead of stalling the UI.
	maxFileBytes = 4 << 20
	// maxLineBytes bounds a single line that we are willing to match and
	// return. Minified one-line bundles can otherwise produce multi-megabyte
	// hits that are useless in a search result list.
	maxLineBytes = 1 << 20
	// sniffBytes is how much of the head of a file is inspected for NUL
	// bytes when deciding whether a file is binary.
	sniffBytes = 8192
)

// caseInsensitiveFS reports whether path comparisons should ignore case.
var caseInsensitiveFS = runtime.GOOS == "windows"

// errStop is the internal sentinel returned to unwind a scan once a limit
// has been hit. It never escapes the package.
var errStop = errors.New("searchfiles: stopped early")

// Options controls a search.
type Options struct {
	MaxHits       int  // maximum hits to return; <= 0 means DefaultMaxHits
	MaxFiles      int  // maximum candidate files to examine; <= 0 means DefaultMaxFiles
	CaseSensitive bool // match case exactly (default is case-insensitive)
	Regex         bool // interpret the query as a regular expression
}

func (o Options) maxHits() int {
	if o.MaxHits > 0 {
		return o.MaxHits
	}
	return DefaultMaxHits
}

func (o Options) maxFiles() int {
	if o.MaxFiles > 0 {
		return o.MaxFiles
	}
	return DefaultMaxFiles
}

// Hit is a single match: one occurrence inside one line of one file.
type Hit struct {
	// Path is the file path relative to Result.Root, in OS-specific form.
	Path string
	// Line is the 1-based line number.
	Line int
	// Col is the 1-based column of the match start, counted in runes.
	Col int
	// LineText is the matching line without its trailing line ending.
	LineText string
	// MatchStart and MatchEnd are byte offsets of the match inside LineText,
	// suitable for highlighting.
	MatchStart int
	MatchEnd   int
}

// Result is the outcome of a workspace search.
type Result struct {
	Root      string
	Query     string
	Engine    string
	Hits      []Hit
	Truncated bool
}

// Search searches root for query using the best available engine.
func Search(root, query string, opts Options) (Result, error) {
	return SearchWith(root, query, "", opts)
}

// SearchContext is SearchWith with cancellation. Callers that can retype the
// query while a scan is running should use this so the old git/ripgrep child is
// terminated instead of blocking every later search.
func SearchContext(ctx context.Context, root, query string, opts Options) (Result, error) {
	return SearchWithContext(ctx, root, query, "", opts)
}

// SearchWith is like Search but lets the caller pin a ripgrep executable.
//
// When ripgrepPath is empty, rg is discovered with exec.LookPath("rg"). When
// the provided path cannot be resolved (or the process cannot be started),
// the next engine in the priority order is used instead.
func SearchWith(root, query, ripgrepPath string, opts Options) (Result, error) {
	return SearchWithContext(context.Background(), root, query, ripgrepPath, opts)
}

// SearchWithContext is SearchWith with an explicit cancellation context.
func SearchWithContext(ctx context.Context, root, query, ripgrepPath string, opts Options) (Result, error) {
	info, err := os.Stat(root)
	if err != nil {
		return Result{}, fmt.Errorf("searchfiles: search root %q: %w", root, err)
	}
	if !info.IsDir() {
		return Result{}, fmt.Errorf("searchfiles: search root %q is not a directory", root)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return Result{}, fmt.Errorf("searchfiles: resolve search root %q: %w", root, err)
	}

	base := Result{Root: filepath.Clean(root), Query: query}
	if query == "" {
		// Nothing to look for; report the engine the next search would use.
		base.Engine = EngineLabel(root, ripgrepPath)
		return base, nil
	}

	if rgPath, ok := resolveRipgrep(ripgrepPath); ok {
		res, used, err := searchRipgrep(ctx, absRoot, rgPath, query, opts)
		if err != nil {
			return Result{}, err
		}
		if used {
			return mergeResult(base, res), nil
		}
	}

	if gitPath, err := exec.LookPath("git"); err == nil {
		res, used, err := searchGit(ctx, absRoot, gitPath, query, opts)
		if err != nil {
			return Result{}, err
		}
		if used {
			return mergeResult(base, res), nil
		}
	}

	res, err := searchBuiltin(ctx, absRoot, query, opts)
	if err != nil {
		return Result{}, err
	}
	return mergeResult(base, res), nil
}

func mergeResult(base, res Result) Result {
	base.Engine = res.Engine
	base.Hits = res.Hits
	base.Truncated = res.Truncated
	return base
}

// EngineLabel reports which engine Search would use for root:
// "ripgrep", "git ls-files", or the built-in .gitignore walker.
func EngineLabel(root, ripgrepPath string) string {
	if _, ok := resolveRipgrep(ripgrepPath); ok {
		return engineRipgrep
	}
	if _, err := exec.LookPath("git"); err == nil && isGitWorktree(root) {
		return engineGit
	}
	return engineBuiltin
}

// resolveRipgrep turns an explicit or discovered rg path into an executable
// path. An empty ripgrepPath means "look for rg on PATH".
func resolveRipgrep(ripgrepPath string) (string, bool) {
	name := ripgrepPath
	if name == "" {
		name = "rg"
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", false
	}
	return path, true
}

// isGitWorktree reports whether root is inside a git work tree.
func isGitWorktree(root string) bool {
	if root == "" {
		return false
	}
	// Bound the check so a hung repository (network drive, a wedged hook)
	// cannot pin a goroutine forever.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := gitHelperCommand(ctx, "git", root, "rev-parse", "--is-inside-work-tree")
	var out bytes.Buffer
	cmd.Stdout = &out
	wait, err := startProcess(ctx, cmd)
	if err == nil {
		err = wait()
	}
	if err != nil {
		return false
	}
	return strings.TrimSpace(out.String()) == "true"
}

// collector accumulates hits while enforcing the MaxHits/MaxFiles limits.
type collector struct {
	opts      Options
	files     int
	hits      []Hit
	truncated bool
}

func newCollector(opts Options) *collector {
	return &collector{opts: opts}
}

// add records one match. It returns false once MaxHits has been exceeded; the
// caller must then stop scanning.
func (c *collector) add(relPath string, line int, lineText string, start, end int) bool {
	if len(c.hits) >= c.opts.maxHits() {
		c.truncated = true
		return false
	}
	c.hits = append(c.hits, Hit{
		Path:       relPath,
		Line:       line,
		Col:        runeCol(lineText, start),
		LineText:   lineText,
		MatchStart: start,
		MatchEnd:   end,
	})
	return true
}

// nextFile accounts for one more candidate file. It returns false when
// MaxFiles is exhausted.
func (c *collector) nextFile() bool {
	if c.files >= c.opts.maxFiles() {
		c.truncated = true
		return false
	}
	c.files++
	return true
}

func (c *collector) result(engine string) Result {
	hits := c.hits
	if hits == nil {
		hits = []Hit{}
	}
	sortHits(hits)
	return Result{Engine: engine, Hits: hits, Truncated: c.truncated}
}

// sortHits orders hits by file path, then line number, then match offset.
func sortHits(hits []Hit) {
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if c := comparePath(a.Path, b.Path); c != 0 {
			return c < 0
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.MatchStart != b.MatchStart {
			return a.MatchStart < b.MatchStart
		}
		return a.Col < b.Col
	})
}

// comparePath compares two relative paths, ignoring case on case-insensitive
// filesystems and falling back to an exact comparison for a stable order.
func comparePath(a, b string) int {
	if caseInsensitiveFS {
		if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
			return c
		}
	}
	return strings.Compare(a, b)
}

// relativePath returns path relative to root, reporting false when path is not
// strictly inside root.
func relativePath(root, path string) (string, bool) {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil {
		return "", false
	}
	if rel == "." || rel == ".." || filepath.IsAbs(rel) {
		return "", false
	}
	if strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// relativePathFold is relativePath but compares path elements without regard
// to case. It exists as a fallback for tools that may report a path whose
// casing differs from the search root.
func relativePathFold(root, path string) (string, bool) {
	if !caseInsensitiveFS {
		return "", false
	}
	rootSlash := filepath.ToSlash(filepath.Clean(root))
	pathSlash := filepath.ToSlash(filepath.Clean(path))
	prefix := rootSlash + "/"
	if len(pathSlash) <= len(prefix) || !strings.HasPrefix(strings.ToLower(pathSlash), strings.ToLower(prefix)) {
		return "", false
	}
	return filepath.FromSlash(pathSlash[len(prefix):]), true
}
