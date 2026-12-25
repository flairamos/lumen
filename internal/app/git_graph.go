package app

// Commit graph (S5).
//
// git log lists commits in topological order (newest first), so a graph column
// can be laid out in one pass: every row knows which lanes expect its hash from
// above, which lanes its parents occupy below, and which lanes simply pass
// through. The assignment is precomputed once per page load, so drawing a row
// is a handful of line segments and never allocates.
//
// The algorithm is deliberately small and bounded: very wide histories (many
// parallel branches, octopus merges) are clamped to gitGraphMaxLanes columns
// and the extra lines are dropped instead of shrinking the commit subject to
// nothing.

// gitGraphMaxLanes bounds how many graph columns may be reserved for one row.
const gitGraphMaxLanes = 8

// gitGraphRow is the precomputed lane layout of one commit row.
type gitGraphRow struct {
	// Lane is the column the commit node is drawn in.
	Lane int
	// FromTop draws the node-lane line from the row top to the node centre: the
	// commit was already expected by a child from an earlier row.
	FromTop bool
	// Continue draws the node-lane line from the node centre to the row bottom:
	// the first parent stays in the same lane.
	Continue bool
	// In lists other lanes that merge into this node (diagonals from the row
	// top to the node centre). Those lanes end here.
	In []int
	// Out lists the lanes this node connects to below (diagonals from the node
	// centre to the row bottom). A lane that already existed is drawn as a
	// pass-through vertical line as well.
	Out []int
	// Through lists lanes drawn as full-height vertical lines: other branches
	// whose next commit is further down the list.
	Through []int
}

// gitGraph is the lane assignment for one rendered history list.
type gitGraph struct {
	Rows  []gitGraphRow
	Lanes int
}

// buildGitGraph assigns lanes for commits in git-log order. It returns one row
// per commit, in the same order, so callers may index the result by row.
func buildGitGraph(commits []gitCommit) gitGraph {
	return buildGitGraphLimit(commits, gitGraphMaxLanes)
}

// buildGitGraphLimit is buildGitGraph with an explicit lane cap, so the clamp
// can be exercised without constructing nine parallel branches.
func buildGitGraphLimit(commits []gitCommit, maxLanes int) gitGraph {
	if maxLanes < 1 {
		maxLanes = 1
	}
	lanes := make([]string, 0, maxLanes)
	rows := make([]gitGraphRow, 0, len(commits))
	used := 1

	setLane := func(i int, hash string) {
		for len(lanes) <= i {
			lanes = append(lanes, "")
		}
		lanes[i] = hash
	}
	findLane := func(hash string, skip int) int {
		if hash == "" {
			return -1
		}
		for i, h := range lanes {
			if i != skip && h == hash {
				return i
			}
		}
		return -1
	}
	// freeLane returns an empty lane, extending the list while under the cap.
	// It returns -1 once the cap is reached; the caller then drops the edge.
	freeLane := func() int {
		for i, h := range lanes {
			if h == "" {
				return i
			}
		}
		if len(lanes) < maxLanes {
			return len(lanes)
		}
		return -1
	}

	for _, c := range commits {
		row := gitGraphRow{Lane: 0}
		if c.Hash == "" {
			rows = append(rows, row)
			continue
		}
		// Snapshot the lanes that were occupied before this row: only those may
		// be drawn as pass-through verticals. Lanes created by this row's merge
		// parents start at the node instead.
		before := append([]string(nil), lanes...)
		existedBefore := func(i int) bool { return i < len(before) && before[i] != "" }

		lane := -1
		for i, h := range lanes {
			if h != c.Hash {
				continue
			}
			if lane < 0 {
				lane = i
			} else {
				// Several children already expected this commit: those branches
				// converge here.
				row.In = append(row.In, i)
			}
		}
		if lane < 0 {
			// A branch head (or a commit the current page did not anticipate).
			lane = freeLane()
			if lane < 0 {
				// No free lane: the graph is wider than the panel. The commit
				// shares the last column, but it must not take the lane over:
				// the branch that owns it would lose its line.
				lane = maxLanes - 1
			} else {
				setLane(lane, c.Hash)
			}
		} else {
			row.FromTop = true
		}
		row.Lane = lane
		for _, in := range row.In {
			setLane(in, "")
		}

		parents := c.Parents
		if len(parents) > 0 && parents[0] != "" {
			if other := findLane(parents[0], lane); other >= 0 {
				row.Out = append(row.Out, other)
				setLane(lane, "")
			} else {
				setLane(lane, parents[0])
				row.Continue = true
			}
		} else {
			setLane(lane, "")
		}
		for _, parent := range parents[min(1, len(parents)):] {
			if parent == "" {
				continue
			}
			if other := findLane(parent, lane); other >= 0 {
				row.Out = append(row.Out, other)
				continue
			}
			if idx := freeLane(); idx >= 0 {
				setLane(idx, parent)
				row.Out = append(row.Out, idx)
			}
		}

		for i, h := range lanes {
			if i == lane || h == "" || !existedBefore(i) {
				continue
			}
			row.Through = append(row.Through, i)
		}
		used = max(used, lane+1)
		for _, l := range row.In {
			used = max(used, l+1)
		}
		for _, l := range row.Out {
			used = max(used, l+1)
		}
		for _, l := range row.Through {
			used = max(used, l+1)
		}
		rows = append(rows, row)
	}
	return gitGraph{Rows: rows, Lanes: min(used, maxLanes)}
}
