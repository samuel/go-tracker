package mixer

import (
	"math"
	"testing"
)

// onePole returns a filter without resonance.
func onePole(a float32) Filter { return Filter{A: a, B: 1 - a} }

func TestFilter(t *testing.T) {
	left, right := render(t, 0, 2000, func(v *Voice, tick int) {
		switch tick {
		case 0:
			playConstant(v, 0.5)
			v.SetGains(1, 0.5)
			v.SetFilter(onePole(0.01))
		case 1:
			// The new sound starts without a filter.
			playConstant(v, 0.25)
		}
	})
	for i := range 960 {
		want := 0.5 * (1 - math.Pow(0.99, float64(i+1)))
		if math.Abs(float64(left[i])-want) > 1e-4 || math.Abs(float64(right[i])-want/2) > 1e-4 {
			t.Fatalf("sample %d: %v and %v, want %v and %v", i, left[i], right[i], want, want/2)
		}
	}
	if left[960] != 0.25 {
		t.Errorf("the next sound starts at %v, want 0.25", left[960])
	}
}

func TestFilterRunsWhileSilent(t *testing.T) {
	left, _ := render(t, 0, 3*960, func(v *Voice, tick int) {
		switch tick {
		case 0:
			playConstant(v, 0.5)
			v.SetFilter(onePole(0.01))
			v.SetVolume(0)
		case 1:
			v.SetVolume(1)
		case 2:
			v.ClearFilter()
		}
	})
	if left[959] != 0 || math.Abs(float64(left[960])-0.5) > 1e-3 || left[2*960] != 0.5 {
		t.Errorf("got %v, %v, and %v, want 0, 0.5, and 0.5", left[959], left[960], left[2*960])
	}
}

func TestFilterLimit(t *testing.T) {
	left, _ := render(t, 0, 960, func(v *Voice, _ int) {
		playConstant(v, 1)
		// The filter is unstable.
		v.SetFilter(Filter{A: 1, B: 3, C: -1})
	})
	if got := left[959]; got != filterLimit {
		t.Errorf("output %v, want %v", got, filterLimit)
	}
}
