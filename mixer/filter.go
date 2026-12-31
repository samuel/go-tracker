package mixer

// filterLimit is the level where a filter clips, as in Impulse Tracker. A high resonance can reach it.
const filterLimit = 2

// Filter holds the coefficients of a resonant low-pass filter. The output is A times the input, plus B
// and C times the last two outputs.
type Filter struct {
	A, B, C float32
}

// filterState is a voice's filter with the last two outputs of each side.
type filterState struct {
	Filter
	active bool
	left   [2]float32
	right  [2]float32
}

// SetFilter sets the voice's filter, which processes the interpolated sample before the volume. The last
// outputs stay, so a change doesn't click.
func (v *Voice) SetFilter(f Filter) {
	v.filter.Filter = f
	v.filter.active = true
}

// ClearFilter turns the filter off.
func (v *Voice) ClearFilter() {
	v.filter = filterState{}
}

// process filters a block, and returns the slices with the output. Left and right are the same slice for a
// mono voice, which only needs one side unless their last outputs differ.
func (f *filterState) process(left, right []float32, buf *block) (l, r []float32) {
	if len(left) == 0 {
		return left, right
	}
	if &left[0] == &right[0] {
		if f.left == f.right {
			f.step(&f.left, left)
			f.right = f.left
			return left, left
		}
		right = buf.right[:len(left)]
		copy(right, left)
	}
	f.step(&f.left, left)
	f.step(&f.right, right)
	return left, right
}

func (f *filterState) step(last *[2]float32, data []float32) {
	a, b, c := f.A, f.B, f.C
	last0, last1 := last[0], last[1]
	for i, in := range data {
		// The last output is added last, so that the rest doesn't have to wait for it.
		out := in*a + last1*c + last0*b
		// Branches are faster than min and max here, because each output depends on the last.
		if out > filterLimit {
			out = filterLimit
		} else if out < -filterLimit {
			out = -filterLimit
		}
		last0, last1 = out, last0
		data[i] = out
	}
	last[0], last[1] = last0, last1
}
