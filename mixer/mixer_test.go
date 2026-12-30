package mixer

import (
	"math"
	"testing"
)

// tickRecorder records the output sample at which each tick runs.
type tickRecorder struct {
	mixer *Mixer
	out   [][]float32
	ticks []int
	n     int
}

func (r *tickRecorder) Tick() error {
	r.ticks = append(r.ticks, r.n)
	return nil
}

func (r *tickRecorder) run(t *testing.T, samples int) {
	t.Helper()
	for range samples {
		if _, err := r.mixer.Process(r.out, r); err != nil {
			t.Fatal(err)
		}
		r.n++
	}
}

func newTickRecorder(t *testing.T, rate int, bpm float64) *tickRecorder {
	t.Helper()
	m, err := NewMixer(rate, 1, bpm, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &tickRecorder{mixer: m, out: [][]float32{make([]float32, 1), make([]float32, 1)}}
}

func TestTickClock(t *testing.T) {
	for _, bpm := range []float64{125, 143, 113.56, 32, 255} {
		r := newTickRecorder(t, 44100, bpm)
		r.run(t, 5*44100)
		for i, got := range r.ticks {
			if want := float64(i) * 44100 * 2.5 / bpm; math.Abs(float64(got)-want) > 1 {
				t.Fatalf("BPM %v: tick %d at sample %d, want %.2f", bpm, i, got, want)
			}
		}
	}
}

func TestResetClock(t *testing.T) {
	r := newTickRecorder(t, 1000, 150) // 16.67 samples per tick
	r.run(t, 20)
	r.mixer.ResetClock()
	r.ticks, r.n = nil, 0
	r.run(t, 40)
	want := []int{0, 16, 33}
	if len(r.ticks) != len(want) {
		t.Fatalf("ticks at %v, want %v", r.ticks, want)
	}
	for i := range want {
		if r.ticks[i] != want[i] {
			t.Errorf("ticks at %v, want %v", r.ticks, want)
			break
		}
	}
}

func TestSetBPMInvalid(t *testing.T) {
	r := newTickRecorder(t, 44100, 125)
	for _, bpm := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if err := r.mixer.SetBPM(bpm); err == nil {
			t.Errorf("SetBPM(%v): expected error", bpm)
		}
	}
}
