package searchfiles

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
)

// rgEvent is the envelope of one line of ripgrep's --json stream.
type rgEvent struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// rgTextField is ripgrep's encoding of a possibly non-UTF-8 string: either
// "text" or base64 "bytes".
type rgTextField struct {
	Text  *string `json:"text"`
	Bytes *string `json:"bytes"`
}

func (f rgTextField) decode() (string, bool) {
	if f.Text != nil {
		return *f.Text, true
	}
	if f.Bytes != nil {
		data, err := base64.StdEncoding.DecodeString(*f.Bytes)
		if err != nil {
			return "", false
		}
		return string(data), true
	}
	return "", false
}

// rgMatchData is the data object of a type=match event.
type rgMatchData struct {
	Path       rgTextField  `json:"path"`
	Lines      rgTextField  `json:"lines"`
	LineNumber *int         `json:"line_number"`
	Submatches []rgSubmatch `json:"submatches"`
}

type rgSubmatch struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// searchRipgrep runs ripgrep over absRoot. used reports whether ripgrep could
// be started at all; when it is false the caller falls back to the next
// engine.
func searchRipgrep(ctx context.Context, absRoot, rgPath, query string, opts Options) (Result, bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := ripgrepCommand(ctx, rgPath, absRoot, query, opts)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, false, nil
	}
	wait, err := startProcess(ctx, cmd)
	if err != nil {
		return Result{}, false, nil
	}

	c := newCollector(opts)
	parseErr := parseRipgrepOutput(stdout, absRoot, c)
	limitStop := false
	if parseErr != nil && !errors.Is(parseErr, errStop) {
		// Stop a child that is still producing output after a protocol error.
		cancel()
		_ = wait()
		return Result{}, true, fmt.Errorf("ripgrep: %w", parseErr)
	}
	if parseErr != nil {
		// Stop a child that is still producing output after we hit a limit.
		// Its expected non-zero exit must not turn a successful truncated
		// result into an error.
		limitStop = true
		cancel()
	}
	waitErr := wait()
	if waitErr != nil && !limitStop {
		if ctx.Err() != nil {
			return Result{}, true, ctx.Err()
		}
		// ripgrep exits with 1 when it found nothing. That is a successful
		// search with an empty result, not a failure: reporting it as an error
		// turned "search for a word that does not exist" into "search failed".
		if exit, ok := waitErr.(*exec.ExitError); ok && exit.ExitCode() == 1 {
			return c.result(engineRipgrep), true, nil
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return Result{}, true, fmt.Errorf("ripgrep: %s", msg)
		}
		return Result{}, true, fmt.Errorf("ripgrep: %w", waitErr)
	}
	return c.result(engineRipgrep), true, nil
}

// ripgrepCommand builds the ripgrep child for one search. It is a separate
// builder, rather than an inline exec, so a test can pin it to the hidden
// launch: Lumen is a windowsgui process, and a plain exec made Windows flash a
// command window for every debounced keystroke in the search sidebar.
func ripgrepCommand(ctx context.Context, rgPath, absRoot, query string, opts Options) *exec.Cmd {
	args := []string{
		"--json", "--no-messages", "--no-require-git",
		"-n", "--column", "--color", "never",
	}
	if !opts.CaseSensitive {
		args = append(args, "-i")
	}
	if !opts.Regex {
		args = append(args, "-F")
	}
	args = append(args, "--", query, absRoot)
	return hiddenCommandContext(ctx, rgPath, args...)
}

// parseRipgrepOutput consumes ripgrep's JSON-lines stream and records matches.
// It returns errStop when a limit has been reached.
func parseRipgrepOutput(r io.Reader, absRoot string, c *collector) error {
	reader := bufio.NewReaderSize(r, 64<<10)
	maxFiles := c.opts.maxFiles()
	filesSeen := 0
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			var event rgEvent
			if err := json.Unmarshal(bytes.TrimSpace(line), &event); err == nil {
				switch event.Type {
				case "begin":
					filesSeen++
					if filesSeen > maxFiles {
						c.truncated = true
						return errStop
					}
				case "match":
					if err := handleRgMatch(event.Data, absRoot, c); err != nil {
						return err
					}
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

// handleRgMatch records the hits of one type=match event.
func handleRgMatch(raw json.RawMessage, absRoot string, c *collector) error {
	var data rgMatchData
	if err := json.Unmarshal(raw, &data); err != nil {
		// Skip a malformed event rather than failing the whole search.
		return nil
	}
	pathText, ok := data.Path.decode()
	if !ok {
		return nil
	}
	lineText, ok := data.Lines.decode()
	if !ok {
		return nil
	}
	lineText = trimEOL(lineText)
	if len(lineText) > maxLineBytes {
		return nil
	}
	if data.LineNumber == nil || *data.LineNumber < 1 {
		return nil
	}
	relPath := rgRelPath(absRoot, pathText)
	if relPath == "" {
		return nil
	}
	for _, sub := range data.Submatches {
		if sub.Start < 0 || sub.End <= sub.Start || sub.End > len(lineText) {
			continue
		}
		if !c.add(relPath, *data.LineNumber, lineText, sub.Start, sub.End) {
			return errStop
		}
	}
	return nil
}

// rgRelPath converts a path reported by ripgrep into a path relative to
// absRoot. Paths outside the root are dropped.
func rgRelPath(absRoot, p string) string {
	if p == "" {
		return ""
	}
	cleaned := filepath.Clean(filepath.FromSlash(p))
	if !filepath.IsAbs(cleaned) {
		if cleaned == "." || cleaned == ".." ||
			strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
			return ""
		}
		return cleaned
	}
	rel, ok := relativePath(absRoot, cleaned)
	if !ok {
		rel, ok = relativePathFold(absRoot, cleaned)
	}
	if !ok {
		return ""
	}
	return rel
}
