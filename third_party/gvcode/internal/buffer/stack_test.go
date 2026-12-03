package buffer

import (
	"fmt"
	"testing"
)

func newTestPieceRange(offset int) *pieceRange {
	return &pieceRange{cursor: CursorPos{Start: offset, End: offset}}
}

func TestPieceRangeStackPushDropsOldestAtCap(t *testing.T) {
	const stackCap = 3
	stack := newPieceRangeStack(stackCap)
	const pushes = 2*stackCap + 4
	for i := 0; i < pushes; i++ {
		stack.push(newTestPieceRange(i))

		want := i + 1
		if want > stackCap {
			want = stackCap
		}
		if got := stack.depth(); got != want {
			t.Fatalf("depth after %d pushes = %d, want %d", i+1, got, want)
		}
	}

	// The most recently pushed entries are retained, in LIFO order; the oldest
	// ones were discarded.
	for want := pushes - 1; want >= pushes-stackCap; want-- {
		if got := stack.peek().cursor.Start; got != want {
			t.Fatalf("peek().cursor.Start = %d, want %d", got, want)
		}
		if got := stack.pop().cursor.Start; got != want {
			t.Fatalf("pop().cursor.Start = %d, want %d", got, want)
		}
	}

	if got := stack.depth(); got != 0 {
		t.Fatalf("depth after popping every entry = %d, want 0", got)
	}
	if rng := stack.peek(); rng != nil {
		t.Fatalf("peek() on an empty stack = %+v, want nil", rng)
	}
	if rng := stack.pop(); rng != nil {
		t.Fatalf("pop() on an empty stack = %+v, want nil", rng)
	}
}

func TestPieceRangeStackClearRetainsCap(t *testing.T) {
	const stackCap = 2
	stack := newPieceRangeStack(stackCap)
	for i := 0; i < stackCap+1; i++ {
		stack.push(newTestPieceRange(i))
	}

	stack.clear()
	if got := stack.depth(); got != 0 {
		t.Fatalf("depth after clear = %d, want 0", got)
	}
	if stack.cap != stackCap {
		t.Fatalf("cap after clear = %d, want %d", stack.cap, stackCap)
	}

	// Clearing must not turn the stack into an unbounded one.
	const pushes = stackCap + 5
	for i := 0; i < pushes; i++ {
		stack.push(newTestPieceRange(i))
	}
	if got := stack.depth(); got != stackCap {
		t.Fatalf("depth after clear and %d pushes = %d, want %d", pushes, got, stackCap)
	}
	if got := stack.peek().cursor.Start; got != pushes-1 {
		t.Fatalf("peek().cursor.Start = %d, want %d", got, pushes-1)
	}
}

func TestPieceRangeStackWithoutCapIsUnbounded(t *testing.T) {
	stack := newPieceRangeStack(0)
	for i := 0; i < 20; i++ {
		stack.push(newTestPieceRange(i))
	}
	if got := stack.depth(); got != 20 {
		t.Fatalf("depth of an unbounded stack = %d, want 20", got)
	}
}

func TestNewPieceTableCapsUndoAndRedoStacks(t *testing.T) {
	if undoStackCap != 500 {
		t.Fatalf("undo stack cap = %d, want 500", undoStackCap)
	}

	pt := NewPieceTable(nil)
	for name, stack := range map[string]*pieceRangeStack{
		"undo": pt.undoStack,
		"redo": pt.redoStack,
	} {
		if stack.cap != undoStackCap {
			t.Errorf("%s stack cap = %d, want %d", name, stack.cap, undoStackCap)
		}
	}
}

// TestPieceTableUndoHistoryCap verifies that the undo history of a piece table
// stays bounded during a long editing session: only the newest operations stay
// undoable and the oldest text remains applied.
func TestPieceTableUndoHistoryCap(t *testing.T) {
	pt := NewPieceTable(nil)
	total := undoStackCap + 100
	for i := 0; i < total; i++ {
		// Every multi-rune insertion creates its own undo entry.
		if !pt.Replace(pt.Len(), pt.Len(), fmt.Sprintf("%03d", i)) {
			t.Fatalf("Replace %d failed", i)
		}
	}

	if got := pt.undoStack.depth(); got != undoStackCap {
		t.Fatalf("undo stack depth = %d, want %d", got, undoStackCap)
	}
	if got := pt.redoStack.depth(); got != 0 {
		t.Fatalf("redo stack depth = %d, want 0", got)
	}

	undos := 0
	for {
		if _, ok := pt.Undo(); !ok {
			break
		}
		undos++
		if undos > undoStackCap {
			t.Fatalf("more than %d undos succeeded, undo history is not capped", undoStackCap)
		}
	}
	if undos != undoStackCap {
		t.Fatalf("undo count = %d, want %d", undos, undoStackCap)
	}
	if got := pt.redoStack.depth(); got != undoStackCap {
		t.Fatalf("redo stack depth after undoing everything = %d, want %d", got, undoStackCap)
	}

	// The oldest 100 insertions stay applied: the 500 newest undo entries were
	// reverted, so the FIFO discard kept the newest ranges and dropped the
	// oldest ones.
	want := ""
	for i := 0; i < total-undoStackCap; i++ {
		want += fmt.Sprintf("%03d", i)
	}
	if got := readTableContent(pt); got != want {
		t.Fatalf("content after capped undo = %q, want %q", got, want)
	}
}
