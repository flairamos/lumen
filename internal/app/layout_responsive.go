package app

import "image"

// Responsive breakpoints, expressed in density-independent pixels so the same
// layout works at 100%, 125% and 200% Windows scaling.
const (
	// breakpointCompactDp: below this width the workbench switches to the
	// compact layout — the sidebar becomes an overlay drawer over the editor,
	// the header drops the center palette beam and secondary status chips
	// collapse so the editing surface keeps the majority of the window.
	breakpointCompactDp = 820
	// breakpointWideDp: from here the header shows the workspace chip, the
	// welcome page switches to its two-column card grid and the palette beam
	// reaches its full width.
	breakpointWideDp = 1080
	// breakpointShortDp: below this height the bottom panel and overlays use
	// tighter vertical budgets.
	breakpointShortDp = 620
)

// layoutMode is the size class of one layout pass. It is pure data so tests
// can pin the breakpoints without building a window.
type layoutMode struct {
	WidthDp  int
	HeightDp int
	Compact  bool
	Wide     bool
	Short    bool
}

func layoutModeFor(wDp, hDp int) layoutMode {
	return layoutMode{
		WidthDp:  wDp,
		HeightDp: hDp,
		Compact:  wDp < breakpointCompactDp,
		Wide:     wDp >= breakpointWideDp,
		Short:    hDp > 0 && hDp < breakpointShortDp,
	}
}

// mode returns the size class for gtx. The metric defaults to 1px per dp in
// headless tests, which keeps those tests pixel-accurate.
func (a *App) mode(gtx C) layoutMode {
	pxPerDp := gtx.Metric.PxPerDp
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	w := int(float32(gtx.Constraints.Max.X) / pxPerDp)
	h := int(float32(gtx.Constraints.Max.Y) / pxPerDp)
	return layoutModeFor(w, h)
}

// compactSidebarWidth returns the overlay drawer width in dp for a compact
// window, keeping the drawer inside the viewport while still showing enough
// of the editor edge on the right for the scrim to read as dismissible.
func compactSidebarWidth(preferredDp, windowDp int) int {
	if preferredDp < 240 {
		preferredDp = 240
	}
	maxW := windowDp * 86 / 100
	if maxW > 360 {
		maxW = 360
	}
	if maxW < 220 {
		// Ultra-narrow windows (e.g. 400dp side-by-side): let the drawer use
		// the full width instead of becoming unusable.
		maxW = windowDp
	}
	if preferredDp > maxW {
		preferredDp = maxW
	}
	return preferredDp
}

// dismissCompactSidebar hides the overlay sidebar after the user picks a file.
// On wide windows the docked sidebar stays open, matching desktop IDEs.
func (a *App) dismissCompactSidebar() {
	if a.layoutCompact && a.showSidebar {
		a.showSidebar = false
	}
}

// maxPanelHeight bounds the bottom drawer so the editor never collapses to
// nothing on short windows. It mirrors the editable clamp in vscodePanel.
func maxPanelHeight(availablePx, minPx, pxPerDp int) int {
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	maxH := availablePx - int(float32(pxPerDp*160))
	if float32(availablePx)/float32(pxPerDp) < float32(breakpointShortDp) {
		// Short windows trade drawer height for editor space.
		maxH = availablePx - (availablePx * 42 / 100)
	}
	if maxH < minPx {
		maxH = minPx
	}
	return maxH
}

// splitAxisFor picks the editor group split axis. Side-by-side panes stop
// being readable in a compact window, so splits stack vertically there.
func splitAxisFor(requestedVertical bool, wDp int) (vertical bool) {
	if wDp > 0 && wDp < breakpointCompactDp {
		return true
	}
	return requestedVertical
}

// sidebarOverlayRect returns the drawer and scrim rectangles (relative to the
// workbench body, starting at the activity bar) for the compact layout.
func sidebarOverlayRect(body image.Rectangle, activityPx, drawerPx int) (drawer, scrim image.Rectangle) {
	left := body.Min.X + activityPx
	right := body.Max.X
	drawerRight := min(left+drawerPx, right)
	drawer = image.Rect(left, body.Min.Y, drawerRight, body.Max.Y)
	scrim = image.Rect(drawerRight, body.Min.Y, right, body.Max.Y)
	return drawer, scrim
}
