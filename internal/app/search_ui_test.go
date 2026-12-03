package app

import "testing"

func TestSearchResultRowsGroupAndCollapse(t *testing.T) {
	a := newHeadlessApp()
	a.searchHits = []searchHit{
		{Path: "a.go", Line: 1, Text: "one"},
		{Path: "a.go", Line: 2, Text: "two"},
		{Path: "b.go", Line: 3, Text: "three"},
	}
	rows := a.searchResultRows()
	if len(rows) != 5 || !rows[0].Group || rows[0].Count != 2 || rows[1].Hit.Path != "a.go" || !rows[3].Group {
		t.Fatalf("rows = %+v", rows)
	}
	a.searchExpanded = map[string]bool{"a.go": false}
	rows = a.searchResultRows()
	if len(rows) != 3 || !rows[0].Group || !rows[1].Group {
		t.Fatalf("collapsed rows = %+v", rows)
	}
	if rows[0].Expanded {
		t.Fatal("collapsed group still expanded")
	}
}
