package mixer

import (
	"math"
	"slices"
	"testing"
)

var allInterpolations = []Interpolation{ZeroHold, Linear, Hermite, Optimal, Sinc}

// sineSample returns n points of a sine with a period of 8 samples.
func sineSample(n int) []float32 {
	s := make([]float32, n)
	for i := range s {
		s[i] = float32(math.Sin(2 * math.Pi * float64(i) / 8))
	}
	return s
}

func interpolateAt(mode Interpolation, v *Voice, pos, delta float64) float32 {
	v.pos = pos
	v.delta = delta
	return v.interpolate(mode, v.sample.Left, v.loopSample.Left)
}

func TestInterpolateConstant(t *testing.T) {
	const n = 50
	sample := slices.Repeat([]float32{0.5}, n)
	for _, mode := range allInterpolations {
		for _, delta := range []float64{0.37, 1, 1.9, 4.3} {
			v := &Voice{
				sample: Sample{Left: sample}, end: n, looping: true,
				loopSample: Sample{Left: sample}, loopStart: 0, loopEnd: n,
			}
			for _, pos := range []float64{0, 0.1, 0.5, 7.3, 25.77, 48.7, 49.5, 49.99} {
				if got := interpolateAt(mode, v, pos, delta); math.Abs(float64(got)-0.5) > 1e-5 {
					t.Errorf("mode %d delta %v pos %v: got %v, want 0.5", mode, delta, pos, got)
				}
			}
		}
	}
}

func TestInterpolateLoopBoundary(t *testing.T) {
	// The first 32 points are not part of the loop and are set to 1, so reads that fail to wrap
	// show up. The loop holds four periods of a sine, so the reference is a long sine.
	sample := sineSample(64)
	for i := range 32 {
		sample[i] = 1
	}
	ref := &Voice{sample: Sample{Left: sineSample(256)}, end: 256}

	for _, mode := range allInterpolations {
		for _, delta := range []float64{0.5, 2.5} {
			// The loop playing, at its start and end.
			v := &Voice{
				sample: Sample{Left: sample}, end: 64, looping: true,
				loopSample: Sample{Left: sample}, loopStart: 32, loopEnd: 64,
			}
			for _, pos := range []float64{32, 32.3, 33.5, 60.2, 62.5, 63.9} {
				got := interpolateAt(mode, v, pos, delta)
				want := interpolateAt(mode, ref, pos+64, delta)
				if math.Abs(float64(got-want)) > 1e-5 {
					t.Errorf("mode %d delta %v looping pos %v: got %v, want %v", mode, delta, pos, got, want)
				}
			}
			// The first pass reading forward into the loop.
			v = &Voice{
				sample: Sample{Left: sample}, end: 64,
				loopSample: Sample{Left: sample}, loopStart: 32, loopEnd: 64,
			}
			for _, pos := range []float64{58.5, 63.2, 63.9} {
				got := interpolateAt(mode, v, pos, delta)
				want := interpolateAt(mode, ref, pos+64, delta)
				if math.Abs(float64(got-want)) > 1e-5 {
					t.Errorf("mode %d delta %v first pass pos %v: got %v, want %v", mode, delta, pos, got, want)
				}
			}
		}
	}
}

func TestInterpolateSampleEdges(t *testing.T) {
	for _, n := range []int{0, 1, 2, 5} {
		sample := make([]float32, n)
		for i := range sample {
			sample[i] = float32(i + 1)
		}
		for _, mode := range allInterpolations {
			for _, delta := range []float64{0.5, 3} {
				v := &Voice{sample: Sample{Left: sample}, end: float64(n)}
				for _, pos := range []float64{0, 0.25, float64(n) - 0.5, float64(n), float64(n) + 20} {
					got := interpolateAt(mode, v, pos, delta)
					if math.IsNaN(float64(got)) || math.IsInf(float64(got), 0) {
						t.Errorf("length %d mode %d pos %v: got %v", n, mode, pos, got)
					}
					if pos >= float64(n)+sincHalf && got != 0 {
						t.Errorf("length %d mode %d pos %v: got %v past the end, want 0", n, mode, pos, got)
					}
				}
			}
		}
		if n == 0 {
			continue
		}
		// Linear fades to silence past the end instead of holding the last value.
		v := &Voice{sample: Sample{Left: sample}, end: float64(n)}
		if got := interpolateAt(Linear, v, 0, 1); got != sample[0] {
			t.Errorf("length %d: linear at 0 = %v, want %v", n, got, sample[0])
		}
		if got, want := interpolateAt(Linear, v, float64(n)-0.5, 1), sample[n-1]/2; got != want {
			t.Errorf("length %d: linear at end = %v, want %v", n, got, want)
		}
	}
}

func TestSoftClip(t *testing.T) {
	for _, x := range []float32{0, 0.1, -0.5, 0.8, -0.8} {
		if got := softClip(x); got != x {
			t.Errorf("softClip(%v) = %v, want unchanged", x, got)
		}
	}
	prev := softClip(-100)
	for i := range 2001 {
		x := float32(i-1000) / 100
		y := softClip(x)
		if y < prev || y <= -1 || y >= 1 {
			t.Fatalf("softClip(%v) = %v after %v", x, y, prev)
		}
		if softClip(-x) != -y {
			t.Fatalf("softClip(%v) = %v, not odd", -x, softClip(-x))
		}
		prev = y
	}
	// The slope is continuous at the knee.
	const h = 1e-3
	if slope := (softClip(0.8+h) - softClip(0.8)) / h; math.Abs(float64(slope)-1) > 0.01 {
		t.Errorf("slope above the knee = %v, want 1", slope)
	}
	if got := softClip(float32(math.Inf(1))); got != 1 {
		t.Errorf("softClip(+Inf) = %v, want 1", got)
	}
}

func TestContinue(t *testing.T) {
	first, second := Sample{Left: make([]float32, 100)}, Sample{Left: make([]float32, 50)}
	for i := range first.Left {
		first.Left[i] = float32(i) / 256
	}
	for i := range second.Left {
		second.Left[i] = -float32(i) / 256
	}
	left, _ := render(t, 0, 2*960, func(v *Voice, tick int) {
		if tick == 0 {
			v.Trigger(first, 0, 100)
			v.SetLoop(first, 0, 100)
			v.SetDelta(1)
			v.SetVolume(1)
			v.SetGains(1, 1)
			return
		}
		v.Continue(second, 20, 50)
		v.SetLoop(second, 40, 50)
	})
	for i, want := range map[int]float32{959: 59, 960: -20, 989: -49, 990: -40, 1000: -40} {
		if got := left[i] * 256; got != want {
			t.Errorf("sample %d is %v, want %v", i, got, want)
		}
	}
}

// TestBlocks checks that rendering in blocks gives the same output as one sample at a time, which reads each
// point through at.
func TestBlocks(t *testing.T) {
	data, other := make([]float32, 700), make([]float32, 700)
	for i := range data {
		data[i] = float32(math.Sin(float64(i) * 0.37))
		other[i] = float32(math.Cos(float64(i) * 0.61))
	}
	mono, stereo := Sample{Left: data}, Sample{Left: data, Right: other}
	const samples = 1500
	for _, tt := range []struct {
		name               string
		sample, loop       Sample
		end                int
		loopStart, loopEnd int
	}{
		{"no loop", mono, Sample{}, 700, 0, 0},
		{"end past the data", mono, Sample{}, 720, 0, 0},
		{"loop", mono, mono, 700, 300, 700},
		{"short loop", mono, mono, 50, 40, 43},
		{"stereo loop", stereo, stereo, 700, 100, 650},
		{"mono into stereo", mono, stereo, 200, 10, 400},
		{"stereo into mono", stereo, mono, 200, 10, 400},
	} {
		for mode := Linear; mode <= Sinc; mode++ {
			for _, delta := range []float64{0, 0.313, 1, 2.71, 45.5} {
				for _, filter := range []bool{false, true} {
					newTestVoice := func() *Voice {
						v := newVoice(100)
						v.Trigger(tt.sample, 3, tt.end)
						v.SetLoop(tt.loop, tt.loopStart, tt.loopEnd)
						v.SetDelta(delta)
						v.SetVolume(0.7)
						v.SetGains(0.9, 0.4)
						if filter {
							v.SetFilter(Filter{A: 0.1, B: 1.5, C: -0.6})
						}
						v.startTick(samples)
						return v
					}
					v, ref := newTestVoice(), newTestVoice()
					left, right := make([]float32, samples), make([]float32, samples)
					v.mix(left, right, mode, 0.5, &block{})
					for i := range samples {
						var l, r float32
						if ref.playing {
							l, r = ref.interpolateStereo(mode, 0.5)
							if filter {
								one, two := []float32{l}, []float32{r}
								ref.filter.step(&ref.filter.left, one)
								ref.filter.step(&ref.filter.right, two)
								l, r = one[0], two[0]
							}
							gain := min(1, float32(i+1)/100)
							l, r = l*gain*0.7*0.9, r*gain*0.7*0.4
							ref.advance()
						}
						if math.Abs(float64(left[i]-l)) > 1e-5 || math.Abs(float64(right[i]-r)) > 1e-5 {
							t.Fatalf("%s, mode %d, delta %v, filter %v: sample %d is %v, %v, want %v, %v",
								tt.name, mode, delta, filter, i, left[i], right[i], l, r)
						}
					}
					if v.pos != ref.pos || v.playing != ref.playing || v.looping != ref.looping {
						t.Errorf("%s, mode %d, delta %v: position %v, want %v", tt.name, mode, delta, v.pos, ref.pos)
					}
				}
			}
		}
	}
}
