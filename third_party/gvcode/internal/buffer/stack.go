package buffer

// undoStackCap is the maximum number of ranges retained on the undo stack and
// on the redo stack of a NewPieceTable. Bounding the history keeps the memory
// used by long editing sessions finite; the oldest operations are discarded
// first.
const undoStackCap = 500

// pieceRangeStack for undo & redo.
type pieceRangeStack struct {
	ranges []*pieceRange
	// cap is the maximum number of ranges retained. A non-positive value means
	// the stack is unbounded.
	cap int
}

func newPieceRangeStack(cap int) *pieceRangeStack {
	return &pieceRangeStack{cap: cap}
}

func (s *pieceRangeStack) push(rng *pieceRange) {
	if s.cap > 0 && len(s.ranges) >= s.cap {
		// Drop the oldest entry (FIFO) and keep the newest one so recent
		// operations stay undoable. Only the stack is trimmed; the piece ranges
		// themselves are untouched and remain consistent with the piece table.
		copy(s.ranges, s.ranges[1:])
		s.ranges[len(s.ranges)-1] = rng
		return
	}

	s.ranges = append(s.ranges, rng)
}

func (s *pieceRangeStack) peek() *pieceRange {
	if len(s.ranges) <= 0 {
		return nil
	}

	return s.ranges[len(s.ranges)-1]
}

func (s *pieceRangeStack) pop() *pieceRange {
	if len(s.ranges) <= 0 {
		return nil
	}

	rng := s.ranges[len(s.ranges)-1]
	s.ranges = s.ranges[:len(s.ranges)-1]
	return rng
}

func (s *pieceRangeStack) depth() int {
	return len(s.ranges)
}

func (s *pieceRangeStack) clear() {
	s.ranges = s.ranges[:0]
}
