package main

import (
	"context"
	"sort"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/unit"

	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/addons/completion"
)

// tabCompletion keeps the gvcode completion session and its popup for one tab
// so theme changes can be pushed into the popup without recreating the editor.
type tabCompletion struct {
	completion *completion.DefaultCompletion
	popup      *completion.CompletionPopup
}

// lspCompletion bridges gvcode's completion engine to gopls.
type lspCompletion struct {
	app *App
	tab *Tab

	lastPattern string
	lastLine    int
	lastCol     int
}

func (c *lspCompletion) Trigger() gvcode.Trigger {
	tr := gvcode.Trigger{
		Characters: []string{".", ":"},
	}
	tr.KeyBinding.Name = key.NameSpace
	tr.KeyBinding.Modifiers = key.ModShortcut
	return tr
}

// Suggest performs one gopls completion request. gvcode requests candidates
// once per session; subsequent keystrokes filter the result locally.
func (c *lspCompletion) Suggest(ctx gvcode.CompletionContext) []gvcode.CompletionCandidate {
	a := c.app
	if a.lsp == nil || c.tab == nil || !strings.HasSuffix(c.tab.Path, ".go") {
		return nil
	}
	if !a.lspReady() {
		return nil
	}
	// gvcode triggers completion before it hands the ChangeEvent to the app,
	// so make sure gopls has the latest buffer before asking for candidates.
	if err := a.lsp.ChangeFile(c.tab.Path, c.tab.Editor.Text()); err != nil {
		_ = a.lsp.OpenFile(c.tab.Path, c.tab.Editor.Text())
	}
	reqCtx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	items, err := a.lsp.Completion(reqCtx, c.tab.Path, ctx.Position.Line, ctx.Position.Column)
	if err != nil {
		return nil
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
					Start: gvcode.Position{Line: rng.Start.Line, Column: rng.Start.Character},
					End:   gvcode.Position{Line: rng.End.Line, Column: rng.End.Character},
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

func (c *lspCompletion) FilterAndRank(pattern string, candidates []gvcode.CompletionCandidate) []gvcode.CompletionCandidate {
	if c.app != nil && c.tab != nil && c.tab.Editor != nil && pattern != "" {
		line, col := c.tab.Editor.CaretPos()
		if pattern != c.lastPattern || line != c.lastLine || col != c.lastCol {
			// gopls only computes one candidate list per gvcode session. Ask
			// again for the exact prefix so package names and deeper selectors
			// keep appearing as the user types.
			fresh := c.Suggest(gvcode.CompletionContext{Position: gvcode.Position{Line: line, Column: col}})
			c.lastPattern, c.lastLine, c.lastCol = pattern, line, col
			if len(fresh) > 0 {
				candidates = fresh
			}
		}
	}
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
	for _, tab := range a.tabs {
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
