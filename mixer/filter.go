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

func (f *filterState) apply(left, right float32) (float32, float32) {
	return f.step(&f.left, left), f.step(&f.right, right)
}

func (f *filterState) step(last *[2]float32, in float32) float32 {
	out := in*f.A + last[0]*f.B + last[1]*f.C
	out = max(-filterLimit, min(filterLimit, out))
	last[1], last[0] = last[0], out
	return out
}
