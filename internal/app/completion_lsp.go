package app

import (
	"context"
	"sort"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/unit"

	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/addons/completion"

	"lumen/internal/lsp"
)

// lspCompletionRequestTimeout bounds one textDocument/completion request. It is
// short on purpose: the popup is speculative UI and the next keystroke asks
// again, so waiting longer only delays fresher candidates.
const lspCompletionRequestTimeout = 1200 * time.Millisecond

// tabCompletion keeps the gvcode completion session and its popup for one tab
// so theme changes can be pushed into the popup without recreating the editor.
type tabCompletion struct {
	completion *completion.DefaultCompletion
	popup      *completion.CompletionPopup
}

// lspCompletion bridges gvcode's completion engine to gopls.
//
// gvcode calls Suggest when a session starts and FilterAndRank on every
// keystroke, both on the UI (frame) goroutine. Waiting for gopls there froze the
// whole window for the length of a round trip on every keystroke, so requests
// now run on a background goroutine: Suggest/FilterAndRank return the previous
// answer filtered locally, and the newest answer is installed from a closure
// posted with a.post, so the next frame shows it.
//
// Every field is touched on the UI goroutine only: Suggest/FilterAndRank run
// there, and so does the reply closure passed to a.post. The worker goroutine
// never touches gvcode or App state; it only talks to lspService and posts.
type lspCompletion struct {
	app *App
	tab *Tab

	// generation identifies the newest request. A reply whose generation is not
	// current is dropped instead of overwriting a fresher answer.
	generation int
	// inFlight reports that a worker is running. queued remembers the newest
	// cursor that arrived meanwhile, so only one follow-up request is needed
	// however fast the user types.
	inFlight bool
	queued   bool

	queuedLine, queuedCol int
	queuedText            string

	// cache is the last converted result; FilterAndRank filters it locally.
	cache []gvcode.CompletionCandidate
	// requested is true once this session issued a request.
	requested bool

	lastPattern       string
	lastLine, lastCol int
}

func (c *lspCompletion) Trigger() gvcode.Trigger {
	tr := gvcode.Trigger{
		Characters: []string{".", ":"},
	}
	tr.KeyBinding.Name = key.NameSpace
	tr.KeyBinding.Modifiers = key.ModShortcut
	return tr
}

// Suggest performs one gopls completion request.
//
// It never waits for the server: the previous result is returned immediately
// and a request for the current cursor runs in the background. gvcode keeps the
// returned slice as the session's candidate set; FilterAndRank prefers the
// newer cache, so candidates that arrive later still show up.
func (c *lspCompletion) Suggest(ctx gvcode.CompletionContext) []gvcode.CompletionCandidate {
	if !c.available() || c.tab == nil || !isGoSource(c.tab.Path) {
		return nil
	}
	text := c.tab.Editor.Text()
	// gvcode triggers completion before it hands the ChangeEvent to the app, so
	// make sure gopls has the latest buffer before asking for candidates. This
	// is a notification write; the slow request itself is asynchronous.
	c.syncBuffer(text)
	c.schedule(ctx.Position.Line, ctx.Position.Column, text)
	return c.cache
}

// FilterAndRank filters the available candidates for pattern and, when the
// caret moved or the prefix changed, asks gopls again in the background.
//
// gopls only computes one candidate list per gvcode session, so the request is
// refreshed on every prefix change; the response is filtered locally in the
// meantime, which keeps typing responsive.
func (c *lspCompletion) FilterAndRank(pattern string, candidates []gvcode.CompletionCandidate) []gvcode.CompletionCandidate {
	base := candidates
	if c.available() {
		line, col := c.tab.Editor.CaretPos()
		if !c.requested || pattern != c.lastPattern || line != c.lastLine || col != c.lastCol {
			// Remember the pattern before scheduling. refreshPopup() calls
			// OnText again with the same prefix; without this assignment every
			// refresh looked like new input and scheduled another request,
			// producing an endless completion-refresh loop (the popup visibly
			// jumped/flickered while typing a single letter).
			c.lastPattern = pattern
			text := c.tab.Editor.Text()
			c.syncBuffer(text)
			c.schedule(line, col, text)
		}
		if len(c.cache) > 0 {
			// The cache may be fresher than the snapshot gvcode took when the
			// session started (it is replaced by a posted reply).
			base = c.cache
		}
	}
	return filterAndRankCandidates(pattern, base)
}

// available reports whether an LSP completion request is worth making for this
// tab. Non-Go files keep gopls out of the picture entirely.
func (c *lspCompletion) available() bool {
	return c.app != nil && c.app.lsp != nil && c.tab != nil && c.tab.Editor != nil &&
		strings.HasSuffix(c.tab.Path, ".go") && c.app.lspReady()
}

// syncBuffer updates gopls with the current buffer before a request. OpenFile
// is the fallback for a document the service has not seen yet (for example a
// tab opened while gopls was starting).
func (c *lspCompletion) syncBuffer(text string) {
	if err := c.app.lsp.ChangeFile(c.tab.Path, text); err != nil {
		_ = c.app.lsp.OpenFile(c.tab.Path, text)
	}
}

// schedule starts a request for line/col unless one is running; in that case it
// records the newest position so the reply triggers exactly one more request.
func (c *lspCompletion) schedule(line, col int, text string) {
	c.requested = true
	c.lastLine, c.lastCol = line, col
	sourceLine := line
	if c.tab != nil {
		sourceLine = sourceLineOf(c.tab, line)
	}
	if c.inFlight {
		c.queued, c.queuedLine, c.queuedCol, c.queuedText = true, line, col, text
		return
	}
	c.inFlight = true
	c.generation++
	generation := c.generation
	path := c.tab.Path
	app := c.app
	service := c.app.lsp
	go func() {
		reqCtx, cancel := context.WithTimeout(context.Background(), lspCompletionRequestTimeout)
		defer cancel()
		items, err := service.Completion(reqCtx, path, sourceLine, col)
		var candidates []gvcode.CompletionCandidate
		if err == nil {
			// Conversion is pure (it only needs the snapshot text), so it can
			// run off the UI goroutine; the cache assignment happens in post.
			candidates = convertCompletionItems(items, text)
		}
		app.post(func() { c.finish(generation, candidates) })
	}()
}

// finish installs a worker's result on the UI goroutine and starts the queued
// follow-up request, if any.
func (c *lspCompletion) finish(generation int, candidates []gvcode.CompletionCandidate) {
	c.inFlight = false
	if c.tab == nil || c.app == nil || c.app.tabByPath(c.tab.Path) != c.tab {
		// The tab was closed while the request was in flight; there is no popup
		// left to refresh and the detached editor must not be touched.
		c.cache = nil
		return
	}
	if generation == c.generation {
		c.cache = candidates
	}
	if c.queued {
		line, col, text := c.queuedLine, c.queuedCol, c.queuedText
		c.queued = false
		c.schedule(line, col, text)
		// Do not repaint the popup with this stale answer. The follow-up request
		// will refresh it once, avoiding the visible candidate-list flicker that
		// happened when every intermediate gopls reply reset the popup.
		return
	}
	c.refreshPopup()
}

// refreshPopup makes gvcode rebuild the popup from the new cache.
//
// DefaultCompletion paints a snapshot that is only refreshed when it is handed
// a completion context, so a result that arrived after the session started
// would otherwise stay invisible until the next keystroke. OnText is the public
// entry point that performs that refresh; it re-runs FilterAndRank, which
// filters the new cache locally. UI goroutine only.
func (c *lspCompletion) refreshPopup() {
	if c.tab == nil || c.tab.compl == nil || c.tab.compl.completion == nil || c.tab.Editor == nil {
		return
	}
	cmp := c.tab.compl.completion
	if !cmp.IsActive() {
		return
	}
	ctx := c.tab.Editor.GetCompletionContext()
	if ctx == (gvcode.CompletionContext{}) {
		return
	}
	// This call is a refresh, not typed input. An empty Input makes the
	// default policy read "nothing was typed" and cancel a session whose prefix
	// is still empty — exactly the state right after the "." trigger — so a
	// harmless non-terminating placeholder is reported instead. Input is not
	// used for anything else while a session is active.
	ctx.Input = "a"
	cmp.OnText(ctx)
}

// filterAndRankCandidates filters candidates by the typed prefix and ranks
// prefix matches first. It is a pure function so it can be tested without an
// editor or a language server.
func filterAndRankCandidates(pattern string, candidates []gvcode.CompletionCandidate) []gvcode.CompletionCandidate {
	if len(candidates) == 0 {
		return nil
	}
	p := strings.ToLower(pattern)
	if p == "" {
		return candidates
	}
	out := make([]gvcode.CompletionCandidate, 0, min(len(candidates), 200))
	for _, cand := range candidates {
		hay := cand.FilterText
		if hay == "" {
			hay = cand.Label
		}
		if strings.Contains(strings.ToLower(hay), p) {
			out = append(out, cand)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		li := strings.ToLower(out[i].Label)
		lj := strings.ToLower(out[j].Label)
		pi := strings.HasPrefix(li, p)
		pj := strings.HasPrefix(lj, p)
		if pi != pj {
			return pi
		}
		if out[i].SortText != out[j].SortText {
			return out[i].SortText < out[j].SortText
		}
		return li < lj
	})
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

// convertCompletionItems turns gopls completion items into gvcode candidates.
//
// LSP positions count UTF-16 code units while gvcode counts runes, so the
// textEdit range is converted against the line it points at; copying the
// UTF-16 column straight into a rune column replaced the wrong text whenever
// the line contained a non-BMP character. text is the buffer snapshot the
// request was made for.
func convertCompletionItems(items []lsp.CompletionItem, text string) []gvcode.CompletionCandidate {
	if len(items) == 0 {
		return nil
	}
	lines := make(map[int]string, 4)
	lineText := func(line int) string {
		if line < 0 {
			return ""
		}
		if cached, ok := lines[line]; ok {
			return cached
		}
		lineText := lspLineAt(text, line)
		lines[line] = lineText
		return lineText
	}

	out := make([]gvcode.CompletionCandidate, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.Label) == "" {
			continue
		}
		newText := it.InsertText
		editRange := gvcode.EditRange{}
		if it.TextEdit != nil {
			if it.TextEdit.NewText != "" {
				newText = it.TextEdit.NewText
			}
			rng := it.TextEdit.Range
			if it.TextEdit.Replace != nil {
				rng = it.TextEdit.Replace
			}
			if rng == nil {
				rng = it.TextEdit.Insert
			}
			if rng != nil {
				editRange = gvcode.EditRange{
					Start: gvcode.Position{
						Line:   rng.Start.Line,
						Column: lsp.UTF16ColumnToRune(lineText(rng.Start.Line), rng.Start.Character),
					},
					End: gvcode.Position{
						Line:   rng.End.Line,
						Column: lsp.UTF16ColumnToRune(lineText(rng.End.Line), rng.End.Character),
					},
				}
			}
		}
		if newText == "" {
			newText = it.Label
		}
		format := "plaintext"
		if it.InsertTextFormat == 2 {
			format = "snippet"
		}
		desc := it.Detail
		if desc == "" {
			desc = firstLine(it.Documentation)
		}
		out = append(out, gvcode.CompletionCandidate{
			Label:       it.Label,
			Description: desc,
			Kind:        lspCompletionKind(it.Kind),
			TextFormat:  format,
			SortText:    it.SortText,
			FilterText:  it.FilterText,
			TextEdit: gvcode.TextEdit{
				NewText:   newText,
				EditRange: editRange,
			},
		})
	}
	return out
}

// setupCompletion attaches the default completion session, its popup and the
// gopls completor to an editor.
func (a *App) setupCompletion(ed *gvcode.Editor, tab *Tab) {
	cmp := &completion.DefaultCompletion{Editor: ed}
	pop := completion.NewCompletionPopup(ed, cmp)
	pop.Theme = a.th
	pop.TextSize = unit.Sp(11.5)
	pop.HighlightColor = a.ui.AccentSoft
	if err := cmp.AddCompletor(&lspCompletion{app: a, tab: tab}, pop); err != nil {
		return
	}
	ed.WithOptions(gvcode.WithAutoCompletion(cmp))
	tab.compl = &tabCompletion{completion: cmp, popup: pop}
}

func (a *App) refreshCompletionTheme() {
	for _, tab := range a.allTabs() {
		if tab.compl == nil || tab.compl.popup == nil {
			continue
		}
		tab.compl.popup.Theme = a.th
		tab.compl.popup.HighlightColor = a.ui.AccentSoft
	}
}

func lspCompletionKind(kind int) string {
	switch kind {
	case 1:
		return "text"
	case 2:
		return "method"
	case 3:
		return "function"
	case 4:
		return "constructor"
	case 5:
		return "field"
	case 6:
		return "variable"
	case 7:
		return "class"
	case 8:
		return "interface"
	case 9:
		return "module"
	case 10:
		return "property"
	case 11:
		return "unit"
	case 12:
		return "value"
	case 13:
		return "enum"
	case 14:
		return "keyword"
	case 15:
		return "snippet"
	case 16:
		return "color"
	case 17:
		return "file"
	case 18:
		return "reference"
	case 19:
		return "folder"
	case 20:
		return "enummember"
	case 21:
		return "constant"
	case 22:
		return "struct"
	case 23:
		return "event"
	case 24:
		return "operator"
	case 25:
		return "type"
	default:
		return ""
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}
