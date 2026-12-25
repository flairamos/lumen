package syntax

import (
	"gioui.org/text"
	"github.com/oligo/gvcode/internal/layout"
	"github.com/oligo/gvcode/internal/painter"
	"golang.org/x/image/math/fixed"
)

// lineSplitter split line into RenderRun on behalf of the TextPainter.
type lineSplitter struct {
	current painter.RenderRun
	// the rune offset while iterating through the line.
	runeOff int
	// the advance offset while iterating through the line.
	advance fixed.Int26_6
	// glyphs and glyphOff walk the line directly. Line.All plus iter.Pull
	// yields the same sequence, but Pull drives it from a coroutine: one
	// goroutine was started and torn down for every visible line of every
	// frame, which showed up in the frame profile.
	glyphs   []*text.Glyph
	glyphOff int
	// spare is the painter's run buffer widened to its full capacity. The
	// painter shares that one buffer between the syntax and decoration
	// passes, and the decoration pass truncates it to zero length after
	// every line — so reading it by length would show an empty slice and
	// every run would grow a fresh glyph slice again. Widening to cap keeps
	// the earlier runs visible, and they are safe to reuse: the painter has
	// already painted them. Growing a fresh slice from nil for every run of
	// every visible line of every frame used to be the editor's single
	// largest allocation.
	spare    []painter.RenderRun
	spareIdx int
}

// takeSpare returns an empty glyph buffer, reusing the one left behind by the
// run that occupied the same slot in the previous split.
func (rb *lineSplitter) takeSpare() []text.Glyph {
	if rb.spareIdx < len(rb.spare) {
		g := rb.spare[rb.spareIdx].Glyphs[:0]
		rb.spareIdx++
		return g
	}
	return nil
}

func (rb *lineSplitter) setup(line layout.Line) {
	rb.glyphs = line.Glyphs
	rb.glyphOff = 0
	rb.current = painter.RenderRun{Glyphs: rb.takeSpare()}
	rb.advance = fixed.I(0)
}

// copyLineGlyphs copies the line's glyphs into a spare buffer when one is big
// enough, so a line with no tokens does not allocate either.
func (rb *lineSplitter) copyLineGlyphs(line layout.Line) []text.Glyph {
	n := len(line.Glyphs)
	if n == 0 {
		return nil
	}
	if g := rb.takeSpare(); cap(g) >= n {
		g = g[:n]
		for i, gl := range line.Glyphs {
			g[i] = *gl
		}
		return g
	}
	return line.GetGlyphs(0, n)
}

func (rb *lineSplitter) commitLast(runs *[]painter.RenderRun) {
	if rb.current.Size() > 0 {
		*runs = append(*runs, rb.current)
		rb.current = painter.RenderRun{
			Offset: rb.advance,
			Glyphs: rb.takeSpare(),
		}
	}
}

func (rb *lineSplitter) Split(line layout.Line, textTokens *TextTokens, runs *[]painter.RenderRun) {
	// Widened to cap so the runs the decoration pass left behind stay
	// visible. Appending over those slots only rewrites the RenderRun
	// headers; the glyph slices handed out are the ones this split fills.
	rb.spare = (*runs)[:cap(*runs)]
	rb.spareIdx = 0
	*runs = (*runs)[:0]
	rb.runeOff = line.RuneOff

	tokens := textTokens.QueryRange(line.RuneOff, line.RuneOff+line.Runes)
	if len(tokens) == 0 {
		run := painter.RenderRun{
			Glyphs: rb.copyLineGlyphs(line),
			Offset: 0,
		}

		*runs = append(*runs, run)
		return
	}

	rb.setup(line)

	for _, token := range tokens {
		// check if there is any glyphs not covered by the token and put them in
		// one run.
		rb.readUntil(token.Start)
		if rb.current.Size() > 0 {
			// no style
			rb.commitLast(runs)
		}

		// next read the entire token range to the current run.
		rb.readUntil(token.End)
		if rb.current.Size() > 0 {
			if token.Style == 0 {
				continue
			}

			// Encoded once per palette index and shared by every run that
			// uses the colour; the op is recorded into a private op.Ops.
			rb.current.Fg = textTokens.colorOp(token.Style.Foreground())
			rb.current.Bg = textTokens.colorOp(token.Style.Background())

			textStyle := token.Style.TextStyle()
			if textStyle.HasStyle(Underline) {
				rb.current.Underline = &painter.UnderlineStyle{}
			}
			if textStyle.HasStyle(Squiggle) {
				rb.current.Squiggle = &painter.SquiggleStyle{}
			}
			if textStyle.HasStyle(Strikethrough) {
				rb.current.Strikethrough = &painter.StrikethroughStyle{}
			}
			if textStyle.HasStyle(Border) {
				rb.current.Border = &painter.BorderStyle{}
			}

			rb.commitLast(runs)
		}
	}

	// check if there is any glyphs left over and put them in one run.
	rb.readUntil(line.RuneOff + line.Runes)
	if rb.current.Size() > 0 {
		// no style
		rb.commitLast(runs)
	}

}

func (rb *lineSplitter) readUntil(runeOff int) {
	for rb.runeOff < runeOff {
		if rb.glyphOff >= len(rb.glyphs) {
			break
		}
		g := rb.glyphs[rb.glyphOff]
		rb.glyphOff++
		rb.advance += g.Advance
		rb.current.Glyphs = append(rb.current.Glyphs, *g)
		rb.runeOff += int(g.Runes)
	}
}
