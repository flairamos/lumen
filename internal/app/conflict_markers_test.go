package app

import "testing"

func TestConflictMarkerRanges(t *testing.T) {
	text := "package main\n\n<<<<<<< HEAD\nfunc A() {}\n=======\nfunc B() {}\n>>>>>>> feature\n"
	ranges := conflictMarkerRanges(text)
	if len(ranges) != 3 {
		t.Fatalf("ranges = %+v, want 3", ranges)
	}
	// The first marker starts after "package main\n\n" (14 runes).
	if ranges[0].Start != 14 || ranges[0].End != 26 {
		t.Fatalf("first range = %+v", ranges[0])
	}
	if !hasConflictMarker(text) {
		t.Fatal("conflict text not detected")
	}
	if hasConflictMarker("package main\n") || len(conflictMarkerRanges("normal\n")) != 0 {
		t.Fatal("normal text treated as a conflict")
	}
}
