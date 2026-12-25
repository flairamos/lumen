package app

import (
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// Design tokens shared by the Aurora shell. Sizes stay in Dp so high-DPI
// scaling is handled by Gio; radii are converted to pixels at paint time.
const (
	radiusSm   = unit.Dp(6)
	radiusMd   = unit.Dp(10)
	radiusLg   = unit.Dp(14)
	radiusXl   = unit.Dp(18)
	radiusPill = unit.Dp(999)

	headerHeight     = unit.Dp(48)
	tabBarHeight     = unit.Dp(38)
	statusBarHeight  = unit.Dp(28)
	breadcrumbHeight = unit.Dp(30)
	activityBarWidth = unit.Dp(52)
	activityRowH     = unit.Dp(44)
	sidebarHeaderH   = unit.Dp(42)
	treeRowHeight    = unit.Dp(26)

	// Floating-island rhythm: gaps between panels and inner card insets.
	islandGap = unit.Dp(6)
	islandPad = unit.Dp(8)
)

// Type scale (sp). One place to tune hierarchy instead of magic numbers in
// every view.
const (
	textMicro = unit.Sp(10)
	textTiny  = unit.Sp(11)
	textSmall = unit.Sp(12)
	textBody  = unit.Sp(13)
	textTitle = unit.Sp(14)
	textHero  = unit.Sp(32)
)

// fileIconTint returns the accent colour used by the file-type badge. Colours
// are paired for dark and light themes so badges stay recognisable on both
// island surfaces.
func fileIconTint(ui UI, path string, active bool) color.NRGBA {
	light := ui.Bg.R > 180
	pick := func(dark, paper color.NRGBA) color.NRGBA {
		if light {
			return paper
		}
		return dark
	}
	var c color.NRGBA
	switch fileIconKind(path) {
	case "go":
		c = pick(rgb(0x6fe0d0), rgb(0x0b8b82))
	case "json":
		c = pick(rgb(0xf3c481), rgb(0xa3621a))
	case "yaml":
		c = pick(rgb(0xc3a8fa), rgb(0x6a4cc7))
	case "md":
		c = pick(rgb(0x8ac9f9), rgb(0x2a5cb3))
	case "image":
		c = pick(rgb(0x8fe0b0), rgb(0x1b7a57))
	default:
		c = ui.TextFaint
	}
	if !active {
		// Inactive tabs read as secondary chrome: blend the tint toward the
		// tab strip surface so the active tab keeps visual priority.
		return mixOpaque(ui.Surface, c, 0.62)
	}
	return c
}

// statusTone classifies a transient status message so the toast can show a
// semantic marker instead of a single accent bar for everything.
type statusTone int

const (
	toneInfo statusTone = iota
	toneOk
	toneWarn
	toneErr
)

func statusToneOf(msg string) statusTone {
	lower := trText(msg)
	has := func(parts ...string) bool {
		for _, p := range parts {
			if containsFold(lower, p) {
				return true
			}
		}
		return false
	}
	switch {
	case has("失败", "错误", "无效", "无法", "取消", "failed", "error", "invalid", "cannot"):
		return toneErr
	case has("警告", "未安装", "不存在", "冲突", "warning", "missing", "conflict"):
		return toneWarn
	case has("已保存", "已打开", "已新建", "已自动", "已格式化", "完成", "成功", "就绪", "已关闭", "saved", "opened", "done", "ready"):
		return toneOk
	default:
		return toneInfo
	}
}

// containsFold is a tiny ASCII-aware case-insensitive substring check. Status
// messages are short; avoiding strings.ToLower keeps the toast path allocation
// free for the common case.
func containsFold(s, sub string) bool {
	if sub == "" {
		return true
	}
	n := len(sub)
	for i := 0; i+len(sub) <= len(s); i++ {
		match := true
		for j := 0; j < n; j++ {
			a, b := s[i+j], sub[j]
			if a >= 'A' && a <= 'Z' {
				a += 'a' - 'A'
			}
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if a != b {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// --- painting helpers: gradients, islands, glow ----------------------------

// fillGradient paints a rectangle with a linear gradient. Horizontal gradients
// run left→right; vertical ones top→bottom.
func fillGradient(gtx C, r image.Rectangle, from, to color.NRGBA, horizontal bool) {
	if r.Empty() {
		return
	}
	p1 := f32.Pt(float32(r.Min.X), float32(r.Min.Y))
	p2 := f32.Pt(float32(r.Max.X), float32(r.Min.Y))
	if !horizontal {
		p2 = f32.Pt(float32(r.Min.X), float32(r.Max.Y))
	}
	stack := clip.Rect(r).Push(gtx.Ops)
	paint.LinearGradientOp{Stop1: p1, Color1: from, Stop2: p2, Color2: to}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	stack.Pop()
}

// fillGradientRRect paints a rounded rectangle with a linear gradient.
func fillGradientRRect(gtx C, r image.Rectangle, radius float32, from, to color.NRGBA, horizontal bool) {
	if r.Empty() {
		return
	}
	rr := clip.UniformRRect(r, int(radius))
	defer rr.Push(gtx.Ops).Pop()
	fillGradient(gtx, r, from, to, horizontal)
}

// fillGlow paints a soft halo behind an element (used under the logo tile and
// primary actions). Gio has no blur, so the halo is built from nested rounded
// rects with decreasing weight.
func fillGlow(gtx C, r image.Rectangle, radius float32, col color.NRGBA, spread int, strength float32) {
	for i := spread; i >= 1; i-- {
		a := uint8(float32(255) * strength * (1 - float32(i-1)/float32(spread+1)) * 0.32)
		if a == 0 {
			continue
		}
		rr := image.Rect(r.Min.X-i, r.Min.Y-i, r.Max.X+i, r.Max.Y+i)
		fillRRect(gtx, rr, withAlpha(col, a), radius+float32(i))
	}
}

// island paints a floating card: an ambient shadow underneath, the surface
// fill, a hairline border and (in the dark theme) a faint top highlight that
// gives the card a glassy, lifted edge.
func (a *App) island(gtx C, r image.Rectangle, radius float32, bg, border color.NRGBA, shadow bool) {
	if shadow {
		sh := a.ui.Shadow
		// Two faint rings read as a soft ambient shadow without a blur pass.
		ring1 := image.Rect(r.Min.X-2, r.Min.Y, r.Max.X+2, r.Max.Y+3)
		ring2 := image.Rect(r.Min.X-1, r.Min.Y, r.Max.X+1, r.Max.Y+2)
		fillRRect(gtx, ring1, withAlpha(sh, uint8(float32(sh.A)*0.28)), radius+2)
		fillRRect(gtx, ring2, withAlpha(sh, uint8(float32(sh.A)*0.5)), radius+1)
	}
	fillRRect(gtx, r, bg, radius)
	if border.A != 0 {
		strokeRRect(gtx, r, border, radius)
	}
	if a.dark && r.Dx() > 2*int(radius) && r.Dy() > 4 {
		// Subtle top inner highlight for the dark glass edge.
		rr := clip.UniformRRect(r, int(radius))
		stack := rr.Push(gtx.Ops)
		hi := mixOpaque(bg, rgb(0xffffff), 0.07)
		paint.FillShape(gtx.Ops, hi, clip.Rect{Min: image.Pt(r.Min.X+int(radius), r.Min.Y), Max: image.Pt(r.Max.X-int(radius), r.Min.Y+1)}.Op())
		stack.Pop()
	}
}
