package app

import (
	"testing"

	"gioui.org/io/event"
)

// TestEventTagsAreDistinct guards the invariant that makes Gio's event routing
// work at all: every tag the app registers must have its own address.
//
// Gio keys its handler table by the tag pointer. Go is free to give two
// zero-size variables the same address — two struct{} fields of one struct do,
// and so do two &struct{}{} literals — and colliding tags collapse into a
// single handler: addHandler de-duplicates them, an event is delivered once and
// consumed by the first filter, and every other filter on that address never
// fires. That silently broke "press on a context-menu card must not dismiss
// it", and it would break any future tag the same way, so the tags are checked
// here rather than trusted.
func TestEventTagsAreDistinct(t *testing.T) {
	a := newHeadlessApp()
	term := &terminalPane{}
	lv := &largeFileView{}
	tab := &Tab{importClickTags: map[int]*eventTag{}}
	tab.importClickTags[1] = new(eventTag)
	tab.importClickTags[2] = new(eventTag)

	tags := map[string]event.Tag{
		"app.tabBarTag":           &a.tabBarTag,
		"app.panelMenuDismissTag": &a.panelMenuDismissTag,
		"app.menuCardTag":         &a.menuCardTag,
		"app.sidebarResizeTag":    &a.sidebarResizeTag,
		"app.panelResizeTag":      &a.panelResizeTag,
		"app.gitListTag":          &a.gitListTag,
		"app.gitHeaderTag":        &a.gitHeaderTag,
		"app.gitBranchListTag":    &a.gitBranchListTag,
		"app.treeListTag":         &a.treeListTag,
		"app.gitStashListTag":     &a.gitStashListTag,
		"app.gitHistoryListTag":   &a.gitHistoryListTag,
		"largeFileView.tag":       &lv.tag,
		"largeFileView.keyTag":    &lv.keyTag,
		"terminalPane.vtKeyTag":   &term.vtKeyTag,
		"terminalPane.tabTag":     &term.tabTag,
		"tab.importClickTags[1]":  tab.importClickTags[1],
		"tab.importClickTags[2]":  tab.importClickTags[2],
	}

	seen := make(map[event.Tag][]string, len(tags))
	for name, tag := range tags {
		seen[tag] = append(seen[tag], name)
	}
	for tag, names := range seen {
		if len(names) > 1 {
			t.Errorf("%d tags share address %p: %v — Gio would merge them into one handler", len(names), tag, names)
		}
	}
	if len(seen) != len(tags) {
		t.Errorf("got %d distinct tags for %d fields", len(seen), len(tags))
	}
}
