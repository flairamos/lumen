package syntax

import (
	"sort"

	"gioui.org/op"
	"github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/internal/layout"
	"github.com/oligo/gvcode/internal/painter"
)

type Token struct {
	// offset of the start rune in the document.
	Start, End int
	// Scope registered in the color scheme.
	Scope StyleScope
}

type TextTokens struct {
	tokens      []TokenStyle
	colorScheme *ColorScheme
	splitter    lineSplitter
	// queryBuf backs the slice QueryRange returns. Split is its only caller
	// and it is done with the result before it queries the next line, so one
	// buffer serves every visible line of a frame instead of allocating one
	// slice per line.
	queryBuf []TokenStyle
	// colorOps caches the encoded op per palette index. The palette hands
	// colours out by value and Color.Op memoises on its receiver, so every
	// styled run memoised on its own copy and none of them ever hit: each
	// one allocated a private op.Ops and recorded into it, on every line of
	// every frame. The cache is bounded by the size of the scheme.
	colorOps   []op.CallOp
	colorOpsOK []bool
}

func NewTextTokens(scheme *ColorScheme) *TextTokens {
	return &TextTokens{
		colorScheme: scheme,
	}
}

// Clear the tokens for reuse.
func (t *TextTokens) Clear() {
	t.tokens = t.tokens[:0]
}

// Set adds all the tokens, replacing the existing ones.
// Caller should insures the tokens are sorted by the range in ascending order .
func (t *TextTokens) Set(tokens ...Token) {
	t.Clear()
	for _, token := range tokens {
		t.add(token.Scope, token.Start, token.End)
	}
}

func (t *TextTokens) add(scope StyleScope, start, end int) {
	style := t.colorScheme.GetTokenStyle(scope)
	if style == 0 {
		return
	}

	t.tokens = append(t.tokens, TokenStyle{
		Start: start,
		End:   end,
		Style: style,
	})
}

func (t *TextTokens) GetColor(colorID int) color.Color {
	return t.colorScheme.GetColor(colorID)
}

// colorOp returns the encoded op for a palette index, encoding it once.
//
// The op is recorded into a private op.Ops that nothing else writes to, so it
// stays valid for the lifetime of this TextTokens and can be handed to every
// run that uses the same colour.
func (t *TextTokens) colorOp(colorID int) op.CallOp {
	if colorID < 0 {
		return op.CallOp{}
	}
	for colorID >= len(t.colorOps) {
		t.colorOps = append(t.colorOps, op.CallOp{})
		t.colorOpsOK = append(t.colorOpsOK, false)
	}
	if !t.colorOpsOK[colorID] {
		c := t.colorScheme.GetColor(colorID)
		t.colorOps[colorID] = c.Op(nil)
		t.colorOpsOK[colorID] = true
	}
	return t.colorOps[colorID]
}

// Query tokens for rune range. start and end are in runes. start is inclusive
// and end is exclusive. This method assumes the tokens are sorted by start or end
// in ascending order.
//
// The returned slice is only valid until the next call: it is backed by a
// buffer the receiver reuses.
func (t *TextTokens) QueryRange(start, end int) []TokenStyle {
	if len(t.tokens) == 0 || start >= end {
		return nil
	}

	// Find the index of the first token whose End is greater than start.
	// Tokens before this index cannot overlap because they end too early.
	firstIdx := sort.Search(len(t.tokens), func(i int) bool {
		return t.tokens[i].End > start
	})

	if firstIdx == len(t.tokens) {
		// All tokens end before start, so no overlap.
		return nil
	}

	result := t.queryBuf[:0]
	for i := firstIdx; i < len(t.tokens); i++ {
		token := t.tokens[i]
		if token.Start < end {
			result = append(result, token)
		} else {
			// This token starts at or after end, no overlap.
			// Since tokens are sorted by Start, we can break early.
			break
		}
	}
	t.queryBuf = result
	return result
}

// AdjustOffsets shifts token positions after a text edit.
// start and end define the old replaced range (in runes), newEnd = start + inserted runes.
// Tokens before the edit are unchanged, tokens after are shifted by delta (newEnd - end),
// and tokens overlapping the edit are clamped. Collapsed tokens (Start >= End) are removed.
func (t *TextTokens) AdjustOffsets(start, end, newEnd int) {
	if len(t.tokens) == 0 {
		return
	}

	delta := newEnd - end
	if delta == 0 && start == end {
		return // no-op edit
	}

	n := 0
	for i := range t.tokens {
		tk := &t.tokens[i]

		// Adjust Start: tokens starting at or after the old end shift;
		// tokens starting inside the replaced range clamp to newEnd.
		switch {
		case tk.Start >= end:
			tk.Start += delta
		case tk.Start > start:
			if tk.Start > newEnd {
				tk.Start = newEnd
			}
		}

		// Adjust End: tokens ending past the old end shift;
		// tokens ending inside the replaced range clamp to newEnd.
		switch {
		case tk.End >= end:
			tk.End += delta
		case tk.End > start:
			if tk.End > newEnd {
				tk.End = newEnd
			}
		}

		// Keep only tokens that still span at least one rune.
		if tk.Start < tk.End {
			t.tokens[n] = *tk
			n++
		}
	}
	t.tokens = t.tokens[:n]
}

// Split implements painter.LineSplitter
func (t *TextTokens) Split(line layout.Line, runs *[]painter.RenderRun) {
	t.splitter.Split(line, t, runs)
}
