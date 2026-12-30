package mixer

import (
	"math"
	"slices"
	"testing"

	"samuelks.com/dsp"
)

// spectrum returns the level in dB of each bin of a windowed FFT, where 0 dB is a full-scale sine.
func spectrum(t *testing.T, samples []float64) []float64 {
	t.Helper()
	n := len(samples)
	fft, err := dsp.NewFFT[complex128](n)
	if err != nil {
		t.Fatal(err)
	}
	window := make([]float64, n)
	dsp.BlackmanHarrisWindow(window)
	sum, _ := dsp.WindowGain(window)
	buf := make([]float64, n)
	for i, v := range samples {
		buf[i] = v * window[i]
	}
	spec := make([]complex128, n)
	fft.ForwardReal(spec, buf)
	levels := make([]float64, n/2)
	for i := range levels {
		m := math.Hypot(real(spec[i]), imag(spec[i])) * 2 / sum
		levels[i] = 20 * math.Log10(max(m, 1e-12))
	}
	return levels
}

// peakLevel returns the highest level outside of the main lobe around bin skip. Use a negative
// skip to include every bin.
func peakLevel(levels []float64, skip float64) float64 {
	peak := math.Inf(-1)
	for i, l := range levels {
		if skip < 0 || math.Abs(float64(i)-skip) > 8 {
			peak = max(peak, l)
		}
	}
	return peak
}

// playSine plays a sine with freq cycles per sample point at delta points per output sample.
func playSine(mode Interpolation, freq, delta float64) []float64 {
	const n = 4096
	sample := make([]float32, int(n*delta)+100)
	for i := range sample {
		sample[i] = float32(math.Sin(2 * math.Pi * freq * float64(i)))
	}
	v := &Voice{}
	v.Trigger(Sample{Left: sample}, 40, len(sample))
	v.SetDelta(delta)
	out := make([]float64, n)
	for i := range out {
		out[i] = float64(v.interpolate(mode, v.sample.Left, v.loopSample.Left))
		v.advance()
	}
	return out
}

func TestSincImages(t *testing.T) {
	// Playing at a quarter of the output rate leaves images around multiples of the sample rate.
	const delta = 0.25
	for _, freq := range []float64{0.05, 0.1, 0.2, 0.3} {
		levels := spectrum(t, playSine(Sinc, freq, delta))
		bin := freq * delta * float64(2*len(levels))
		if tone := levels[int(math.Round(bin))]; math.Abs(tone) > 1 {
			t.Errorf("tone at %v: level %.1f dB, want 0", freq, tone)
		}
		if images := peakLevel(levels, bin); images > -65 {
			t.Errorf("tone at %v: images at %.1f dB, want at most -65", freq, images)
		}
	}
}

func TestSincDecimation(t *testing.T) {
	// Tones above half the output rate alias. The cutoff follows the output rate.
	const delta = 4
	const cutoff = sincCutoff / delta
	for _, tt := range []struct{ freq, want float64 }{
		{2 * cutoff, -45},
		{2.5 * cutoff, -60},
		{3 * cutoff, -60},
		{3.5 * cutoff, -60},
	} {
		// Move off exact fractions, where the alias would be at 0 Hz.
		freq := tt.freq + 0.003
		if got := peakLevel(spectrum(t, playSine(Sinc, freq, delta)), -1); got > tt.want {
			t.Errorf("tone at %.3f: alias at %.1f dB, want at most %v", freq, got, tt.want)
		}
		if got := peakLevel(spectrum(t, playSine(Linear, freq, delta)), -1); got < -1 {
			t.Errorf("tone at %.3f with linear interpolation: alias at %.1f dB, want about 0", freq, got)
		}
	}
	// A tone well below the cutoff passes.
	if got := peakLevel(spectrum(t, playSine(Sinc, 0.3*cutoff, delta)), -1); math.Abs(got) > 1 {
		t.Errorf("tone below the cutoff at %.1f dB, want 0", got)
	}
}

func TestZeroHold(t *testing.T) {
	v := &Voice{}
	v.Trigger(Sample{Left: []float32{1, 2, 3}}, 0, 3)
	v.SetDelta(0.25)
	for i := range 12 {
		if got, want := v.interpolate(ZeroHold, v.sample.Left, v.loopSample.Left), float32(1+i/4); got != want {
			t.Errorf("output %d = %v, want %v", i, got, want)
		}
		v.advance()
	}
}

// snr returns the signal-to-noise ratio in dB of samples against a cosine with the given period.
func snr(samples []float32, first int, period float64) float64 {
	var signal, noise float64
	for i, v := range samples {
		want := 0.5 * math.Cos(2*math.Pi*float64(first+i)/period)
		signal += want * want
		noise += (float64(v) - want) * (float64(v) - want)
	}
	return 10 * math.Log10(signal/noise)
}

func TestOversampleLoop(t *testing.T) {
	const period = 16
	for _, length := range []int{period, 32, 128, 1024} {
		for _, tt := range []struct {
			name               string
			start, end, extra  int // the loop, and points after it
			firstPassToLoopEnd bool
		}{
			{"whole sample", 0, length, 0, true},
			{"after an intro", 5 * period, 5*period + length, 0, true},
			{"points after the loop", 0, length, 3 * period, true},
			{"whole sample, then a loop at the start", 0, length, 3 * period, false},
		} {
			sample := make([]float32, tt.end+tt.extra)
			for i := range sample {
				sample[i] = float32(0.5 * math.Cos(2*math.Pi*float64(i)/period))
			}
			end := tt.end
			if !tt.firstPassToLoopEnd {
				end = len(sample)
			}
			first, loop := OversampleLoop(sample, 2, end, tt.start, tt.end)
			if len(first) != 2*len(sample) || len(loop) != 2*tt.end {
				t.Fatalf("%s, length %d: %d and %d points", tt.name, length, len(first), len(loop))
			}
			if got := snr(loop[2*tt.start:], 2*tt.start, 2*period); got < 60 {
				t.Errorf("%s, length %d: loop has %.1f dB, want at least 60", tt.name, length, got)
			}
			// The end of the first pass continues into the loop. Its start follows silence.
			from := max(0, 2*end-2*period)
			if from >= 2*oversampleTaps/2 {
				if got := snr(first[from:2*end], from, 2*period); got < 60 {
					t.Errorf("%s, length %d: end of the first pass has %.1f dB, want at least 60", tt.name, length, got)
				}
			}
			for i, v := range sample {
				if math.Abs(float64(first[2*i]-v)) > 1e-4 {
					t.Fatalf("%s, length %d: point %d changed from %v to %v", tt.name, length, i, v, first[2*i])
				}
			}
		}
	}
}

func TestUnrollPingPong(t *testing.T) {
	sample := []float32{1, 2, 3, 4, 5, 6}
	got, end := UnrollPingPong(sample, 2, 5, true)
	if want := []float32{1, 2, 3, 4, 5, 5, 4, 3}; !slices.Equal(got, want) || end != len(want) {
		t.Errorf("got %v, end %d; want %v, end %d", got, end, want, len(want))
	}
	if !slices.Equal(sample, []float32{1, 2, 3, 4, 5, 6}) {
		t.Errorf("the input changed to %v", sample)
	}
	if got, end := UnrollPingPong(sample, 0, 1, true); !slices.Equal(got, []float32{1, 1}) || end != 2 {
		t.Errorf("one point: got %v, end %d", got, end)
	}
	got, end = UnrollPingPong(sample, 2, 5, false)
	if want := []float32{1, 2, 3, 4, 5, 5, 4}; !slices.Equal(got, want) || end != len(want) {
		t.Errorf("first point once: got %v, end %d; want %v, end %d", got, end, want, len(want))
	}
	if got, end := UnrollPingPong(sample, 0, 1, false); !slices.Equal(got, []float32{1}) || end != 1 {
		t.Errorf("one point once: got %v, end %d", got, end)
	}
}

func TestPingPongOversample(t *testing.T) {
	// Half a period of a cosine, sampled between the points where it turns, is a whole cosine when
	// it plays forward and backward.
	const n = 32
	half := make([]float32, n)
	for i := range half {
		half[i] = float32(0.5 * math.Cos(math.Pi*(float64(i)+0.5)/n))
	}
	sample, end := UnrollPingPong(half, 0, n, true)
	_, loop := OversampleLoop(sample, 2, end, 0, end)
	var noise float64
	for i, v := range loop {
		d := float64(v) - 0.5*math.Cos(math.Pi*(float64(i)/2+0.5)/n)
		noise = max(noise, math.Abs(d))
	}
	if noise > 1e-3 {
		t.Errorf("error of %v", noise)
	}
}

func TestSincCache(t *testing.T) {
	// The cache is used across changes of the delta, and gives the same coefficients as without it.
	c := &sincCache{}
	want := make([]float32, sincTaps)
	for _, delta := range []float64{1.5, 1.5, 7, 1.5, 2} {
		for _, phase := range []int{0, 3, 3, sincPhases - 1} {
			sinc.DownsampleCoeffs(want, phase, sincCutoff/delta)
			if got := c.coeffs(delta, phase); !slices.Equal(got, want) {
				t.Fatalf("delta %v phase %d: got %v, want %v", delta, phase, got, want)
			}
		}
	}
}
