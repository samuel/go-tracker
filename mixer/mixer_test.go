package mixer

import (
	"math"
	"slices"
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

func TestVoicePool(t *testing.T) {
	// Voices can start and stop at any tick, and the block size doesn't change the output.
	const samples = 20000
	run := func(block int) []float32 {
		m, err := NewMixer(44100, 64, 125, &PlayerOptions{Interpolation: Hermite})
		if err != nil {
			t.Fatal(err)
		}
		sample := Sample{Left: sineSample(3000)}
		seq := &tickFunc{fn: func(tick int) {
			if tick > 0 {
				m.Voice(tick * 7 % 64).Stop()
			}
			v := m.Voice((tick*7 + 21) % 64)
			v.Trigger(sample, tick, 3000)
			v.SetDelta(0.3 + float64(tick)/10)
			v.SetVolume(0.2)
			v.SetGains(LinearPan(float32(tick%3 - 1)))
		}}
		var res []float32
		for len(res) < 2*samples {
			out := [][]float32{make([]float32, block), make([]float32, block)}
			if _, err := m.Process(out, seq); err != nil {
				t.Fatal(err)
			}
			for i := range block {
				res = append(res, out[0][i], out[1][i])
			}
		}
		return res[:2*samples]
	}
	want := run(samples)
	if slices.Max(want) < 0.1 {
		t.Fatal("no output")
	}
	for _, block := range []int{1, 7, 882, 4096} {
		if !slices.Equal(run(block), want) {
			t.Errorf("blocks of %d samples change the output", block)
		}
	}
}

// TestSkipTick checks that skipping ticks moves voices and the clock as playing them does.
func TestSkipTick(t *testing.T) {
	const tempo = 131 // a tick isn't a whole number of samples
	setUp := func() (*Mixer, *tickFunc) {
		m, err := NewMixer(rampRate, 2, tempo, nil)
		if err != nil {
			t.Fatal(err)
		}
		return m, &tickFunc{fn: func(tick int) {
			if tick == 0 {
				playConstant(m.Voice(0), 1)
				m.Voice(0).SetDelta(0.75)
				playConstant(m.Voice(1), 1)
				m.Voice(1).SetLoop(Sample{}, 0, 0)
				m.Voice(1).SetDelta(0.01)
			}
		}}
	}
	skipped, seq := setUp()
	for range 12 {
		if err := skipped.SkipTick(seq); err != nil {
			t.Fatal(err)
		}
	}
	played, playedSeq := setUp()
	buf := make([]float32, 1)
	for playedSeq.n < 12 || played.samplesToNextTick > 0 {
		if _, err := played.Process([][]float32{buf, make([]float32, 1)}, playedSeq); err != nil {
			t.Fatal(err)
		}
	}
	if seq.n != 12 || skipped.tickFraction != played.tickFraction {
		t.Errorf("%d ticks and fraction %v, want 12 and %v", seq.n, skipped.tickFraction, played.tickFraction)
	}
	for i := range 2 {
		got, want := skipped.Voice(i), played.Voice(i)
		if got.Playing() != want.Playing() || got.Playing() && math.Abs(got.Pos()-want.Pos()) > 1e-6 {
			t.Errorf("voice %d: playing %v at %v, want %v at %v", i, got.Playing(), got.Pos(), want.Playing(), want.Pos())
		}
	}
}
