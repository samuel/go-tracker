package mixer

// LoopDetector records the rows played in each order entry, to detect when a song loops.
type LoopDetector struct {
	visited [][]uint64
	rows    []int
	states  map[string]struct{}
}

// NewLoopDetector returns a detector for a song with rows[i] rows at order entry i.
func NewLoopDetector(rows []int) *LoopDetector {
	d := &LoopDetector{visited: make([][]uint64, len(rows)), rows: rows, states: map[string]struct{}{}}
	for i, n := range rows {
		d.visited[i] = make([]uint64, (max(n, 0)+63)/64)
	}
	return d
}

// Visit records the row and reports whether it was already played. Rows out of range are
// never reported as played.
func (d *LoopDetector) Visit(order, row int) bool {
	if order < 0 || order >= len(d.visited) || row < 0 || row >= d.rows[order] {
		return false
	}
	v := &d.visited[order][row/64]
	bit := uint64(1) << uint(row%64)
	seen := *v&bit != 0
	*v |= bit
	return seen
}

// VisitState records state and reports whether it was already recorded. Use it while a pattern
// loop replays rows: state must hold everything that decides which rows play next, so that the
// same state means the song repeats forever.
func (d *LoopDetector) VisitState(state []byte) bool {
	if _, ok := d.states[string(state)]; ok {
		return true
	}
	d.states[string(state)] = struct{}{}
	return false
}

// Reset forgets all played rows and states.
func (d *LoopDetector) Reset() {
	for _, v := range d.visited {
		clear(v)
	}
	clear(d.states)
}
