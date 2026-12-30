package mixer

import (
	"math"
	"slices"
	"testing"
	"time"
)

const (
	rampRate = 48000
	rampLen  = 240 // samples in 5 ms
)

// tickFunc is a sequencer that calls a function with the number of each tick.
type tickFunc struct {
	n  int
	fn func(tick int)
}

func (s *tickFunc) Tick() error {
	s.fn(s.n)
	s.n++
	return nil
}

// render returns the output of a mixer with one voice, at 960 samples per tick.
func render(t *testing.T, ramp time.Duration, samples int, tick func(v *Voice, tick int)) (left, right []float32) {
	t.Helper()
	m, err := NewMixer(rampRate, 1, 125, &PlayerOptions{NoGainLimit: true, VolumeRamp: &ramp})
	if err != nil {
		t.Fatal(err)
	}
	left, right = make([]float32, samples), make([]float32, samples)
	seq := &tickFunc{fn: func(n int) { tick(m.Voice(0), n) }}
	if _, err := m.Process([][]float32{left, right}, seq); err != nil {
		t.Fatal(err)
	}
	return left, right
}

// playConstant starts a looped sample with a constant value at full volume.
func playConstant(v *Voice, value float32) {
	s := Sample{Left: slices.Repeat([]float32{value}, 100)}
	v.Trigger(s, 0, 100)
	v.SetLoop(s, 0, 100)
	v.SetDelta(1)
	v.SetVolume(1)
	v.SetGains(1, 1)
}

func maxStep(samples []float32) float64 {
	var step float64
	for i := range samples[1:] {
		step = max(step, math.Abs(float64(samples[i+1]-samples[i])))
	}
	return step
}

func TestRampVolume(t *testing.T) {
	out, right := render(t, 5*time.Millisecond, 3*960, func(v *Voice, tick int) {
		switch tick {
		case 0:
			playConstant(v, 1)
		case 1:
			v.SetVolume(0.25)
		case 2:
			v.SetVolume(0.5)
			v.SetGains(1, 0)
		}
	})
	for i := range rampLen - 1 {
		if want := float64(i+1) / rampLen; math.Abs(float64(out[i])-want) > 1e-4 {
			t.Fatalf("fade in: sample %d = %v, want %v", i, out[i], want)
		}
	}
	for tick, want := range []float32{1, 0.25, 0.5} {
		first := tick*960 + rampLen - 1
		if out[first-1] == want {
			t.Errorf("tick %d: ramp ends early", tick)
		}
		for i := first; i < (tick+1)*960; i++ {
			if out[i] != want {
				t.Fatalf("tick %d: sample %d = %v, want %v", tick, i, out[i], want)
			}
		}
	}
	if got := right[len(right)-1]; got != 0 {
		t.Errorf("right side = %v after panning left, want 0", got)
	}
}

func TestRampCuts(t *testing.T) {
	for _, tt := range []struct {
		name string
		tick func(v *Voice)
		end  float32 // value after the ramp
	}{
		{"stop", func(v *Voice) { v.Stop() }, 0},
		{"new sample", func(v *Voice) { playConstant(v, -1) }, -1},
		{"same sample", func(v *Voice) { playConstant(v, 1) }, 1},
		{"two triggers in a tick", func(v *Voice) { playConstant(v, 0.5); playConstant(v, -1) }, -1},
		{"stop and trigger", func(v *Voice) { v.Stop(); playConstant(v, -1) }, -1},
		{"trigger and stop", func(v *Voice) { playConstant(v, -1); v.Stop() }, 0},
		{"offset past the end", func(v *Voice) { v.Trigger(Sample{Left: make([]float32, 10)}, 20, 10) }, 0},
	} {
		cut := func(ramp time.Duration) []float32 {
			out, _ := render(t, ramp, 3*960, func(v *Voice, tick int) {
				switch tick {
				case 0:
					playConstant(v, 1)
				case 1:
					tt.tick(v)
				}
			})
			return out
		}
		out := cut(5 * time.Millisecond)
		// A sound that fades out while another of the opposite sign fades in moves by 2.
		if got := maxStep(out); got > 2.01/rampLen {
			t.Errorf("%s: step of %v, want at most %v", tt.name, got, 2.0/rampLen)
		}
		for i := 960 + rampLen; i < len(out); i++ {
			if out[i] != tt.end {
				t.Errorf("%s: sample %d = %v, want %v", tt.name, i, out[i], tt.end)
				break
			}
		}
		out = cut(0)
		if out[0] != 1 || out[959] != 1 || out[960] != tt.end {
			t.Errorf("%s without ramping: %v, %v, then %v; want 1, 1, %v", tt.name, out[0], out[959], out[960], tt.end)
		}
	}
}

func TestRampKeepsSampleEnd(t *testing.T) {
	// A sample that ends isn't faded, and what follows starts from silence.
	out, _ := render(t, 5*time.Millisecond, 2*960, func(v *Voice, tick int) {
		if tick == 0 {
			playConstant(v, 1)
			v.Trigger(Sample{Left: slices.Repeat([]float32{1}, 500)}, 0, 500)
			v.SetLoop(Sample{}, 0, 0)
		} else {
			v.SetLoop(Sample{Left: slices.Repeat([]float32{1}, 10)}, 0, 10)
			v.PlayLoop()
		}
	})
	if out[499] != 1 || out[500] != 0 || out[959] != 0 {
		t.Errorf("around the end: %v, %v, %v; want 1, 0, 0", out[499], out[500], out[959])
	}
	if got := maxStep(out[501:]); got > 1.01/rampLen {
		t.Errorf("step of %v when the loop starts", got)
	}
}

func TestRampReset(t *testing.T) {
	out, _ := render(t, 5*time.Millisecond, 2*960, func(v *Voice, tick int) {
		if tick == 0 {
			playConstant(v, 1)
		} else {
			v.Stop()
			v.Reset()
		}
	})
	if out[960] != 0 {
		t.Errorf("got %v after Reset, want 0", out[960])
	}
}

func TestRampInvalid(t *testing.T) {
	for _, d := range []time.Duration{-1, MaxVolumeRamp + 1} {
		if _, err := NewMixer(rampRate, 1, 125, &PlayerOptions{VolumeRamp: &d}); err == nil {
			t.Errorf("ramp %v: expected an error", d)
		}
	}
}
