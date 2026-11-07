package mod

import (
	"bytes"
	"fmt"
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

func interpolateAt(mode Interpolation, ch *channel, pos, delta float64) float32 {
	p := &Player{interpolation: mode}
	ch.pos = pos
	ch.sampleDelta = delta
	return p.interpolate(ch)
}

func TestInterpolateConstant(t *testing.T) {
	const n = 50
	sample := slices.Repeat([]float32{0.5}, n)
	for _, mode := range allInterpolations {
		for _, delta := range []float64{0.37, 1, 1.9, 4.3} {
			ch := &channel{
				sample: sample, posEnd: n, looping: true,
				loopSample: sample, loopStart: 0, loopEnd: n,
			}
			for _, pos := range []float64{0, 0.1, 0.5, 7.3, 25.77, 48.7, 49.5, 49.99} {
				if got := interpolateAt(mode, ch, pos, delta); math.Abs(float64(got)-0.5) > 1e-5 {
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
	ref := &channel{sample: sineSample(256), posEnd: 256}

	for _, mode := range allInterpolations {
		for _, delta := range []float64{0.5, 2.5} {
			// The loop playing, at its start and end.
			ch := &channel{
				sample: sample, posEnd: 64, looping: true,
				loopSample: sample, loopStart: 32, loopEnd: 64,
			}
			for _, pos := range []float64{32, 32.3, 33.5, 60.2, 62.5, 63.9} {
				got := interpolateAt(mode, ch, pos, delta)
				want := interpolateAt(mode, ref, pos+64, delta)
				if math.Abs(float64(got-want)) > 1e-5 {
					t.Errorf("mode %d delta %v looping pos %v: got %v, want %v", mode, delta, pos, got, want)
				}
			}
			// The first pass reading forward into the loop.
			ch = &channel{
				sample: sample, posEnd: 64,
				loopSample: sample, loopStart: 32, loopEnd: 64,
			}
			for _, pos := range []float64{58.5, 63.2, 63.9} {
				got := interpolateAt(mode, ch, pos, delta)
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
				ch := &channel{sample: sample, posEnd: float64(n)}
				for _, pos := range []float64{0, 0.25, float64(n) - 0.5, float64(n), float64(n) + 20} {
					got := interpolateAt(mode, ch, pos, delta)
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
		ch := &channel{sample: sample, posEnd: float64(n)}
		if got := interpolateAt(Linear, ch, 0, 1); got != sample[0] {
			t.Errorf("length %d: linear at 0 = %v, want %v", n, got, sample[0])
		}
		if got, want := interpolateAt(Linear, ch, float64(n)-0.5, 1), sample[n-1]/2; got != want {
			t.Errorf("length %d: linear at end = %v, want %v", n, got, want)
		}
	}
}

func TestOversampleFilter(t *testing.T) {
	// A constant followed by a sine with a period of 5 samples.
	sample := slices.Repeat([]float32{0.5}, 256)
	for i := range 256 {
		sample = append(sample, float32(0.9*math.Sin(2*math.Pi*float64(i)/5)))
	}
	inst := Instrument{Volume: 64, Length: len(sample), Sample: sample}
	data := encodeTestMod(t, 1, inst)
	m1, err := DecodeMod(bytes.NewReader(data), 1)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := DecodeMod(bytes.NewReader(data), 2)
	if err != nil {
		t.Fatal(err)
	}
	s1, s2 := m1.Instruments[0].Sample, m2.Instruments[0].Sample
	// The constant keeps its level away from the edges.
	for i := 100; i < 412; i++ {
		if math.Abs(float64(s2[i]-s1[0])) > 1e-4 {
			t.Fatalf("constant: sample[%d] = %v, want %v", i, s2[i], s1[0])
		}
	}
	// The original samples pass through unchanged.
	for i := 300; i < 450; i++ {
		if math.Abs(float64(s2[2*i]-s1[i])) > 1e-4 {
			t.Fatalf("sine: sample[%d] = %v, want %v", 2*i, s2[2*i], s1[i])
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

func TestManyChannelsFullScale(t *testing.T) {
	const channels = 32
	inst := &Instrument{Volume: 64, Length: 100, RepeatLength: 100, Sample: slices.Repeat([]float32{1}, 100)}
	notes := make([]Note, channels)
	for i := range notes {
		notes[i] = Note{Instrument: 1, Period: 113}
	}
	for _, mode := range allInterpolations {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			p := newTestPlayer(t, testMod(channels, []*Instrument{inst}, [][]Note{notes}), &PlayerOptions{Interpolation: mode})
			buf := [][]float32{make([]float32, 10000), make([]float32, 10000)}
			if _, err := p.Process(buf); err != nil {
				t.Fatal(err)
			}
			for _, b := range buf {
				for i, v := range b {
					if math.IsNaN(float64(v)) || math.Abs(float64(v)) >= 1 {
						t.Fatalf("sample %d = %v", i, v)
					}
				}
			}
		})
	}
}
