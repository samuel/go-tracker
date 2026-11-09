// Package rendertest renders players for tests and measures the output.
package rendertest

import (
	"errors"
	"math"
	"testing"

	"github.com/samuel/gomod/mixer"
	"samuelks.com/dsp/dsp"
)

// Render renders p to the end of the song and returns the left and right channels. It fails
// the test if the song doesn't end within maxSeconds.
func Render(t testing.TB, p mixer.Player, rate, maxSeconds int) (left, right []float32) {
	t.Helper()
	buf := [][]float32{make([]float32, 4096), make([]float32, 4096)}
	for len(left) < rate*maxSeconds {
		n, err := p.Process(buf)
		left = append(left, buf[0][:n]...)
		right = append(right, buf[1][:n]...)
		if errors.Is(err, mixer.ErrEndOfSong) {
			return left, right
		} else if err != nil {
			t.Fatal(err)
		}
	}
	t.Fatalf("song did not end within %d seconds", maxSeconds)
	return nil, nil
}

// Finite reports whether every sample is finite.
func Finite(samples []float32) bool {
	for _, s := range samples {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			return false
		}
	}
	return true
}

func RMS(samples []float32) float64 {
	var sum float64
	for _, s := range samples {
		sum += float64(s) * float64(s)
	}
	return math.Sqrt(sum / float64(max(len(samples), 1)))
}

func Peak(samples []float32) float64 {
	var p float64
	for _, s := range samples {
		p = max(p, math.Abs(float64(s)))
	}
	return p
}

// Diff returns a - b.
func Diff(a, b []float32) []float32 {
	d := make([]float32, min(len(a), len(b)))
	for i := range d {
		d[i] = a[i] - b[i]
	}
	return d
}

// GateAgreement splits a and b into windows of size samples and returns the fraction of
// windows where both or neither have an RMS above threshold.
func GateAgreement(a, b []float32, size int, threshold float64) float64 {
	n := min(len(a), len(b)) / size
	if n == 0 {
		return 1
	}
	agree := 0
	for i := range n {
		w := i * size
		if (RMS(a[w:w+size]) > threshold) == (RMS(b[w:w+size]) > threshold) {
			agree++
		}
	}
	return float64(agree) / float64(n)
}

// PitchAgreement compares the strongest frequency of a and b in overlapping windows of size
// samples (a power of two), skipping windows where either is quieter than minRMS. It returns
// the number of windows whose peaks are within 3% of each other, and the number compared.
func PitchAgreement(a, b []float32, size int, minRMS float64) (agree, total int) {
	fft, err := dsp.NewFFT[complex128](size)
	if err != nil {
		panic(err)
	}
	window := make([]float64, size)
	dsp.HannWindow(window)
	spec := make([]complex128, size)
	buf := make([]float64, size)
	peakBin := func(x []float32) int {
		for i, v := range x {
			buf[i] = float64(v) * window[i]
		}
		dsp.ForwardReal(fft, spec, buf)
		best, bin := 0.0, 0
		// Skip DC and the lowest bins.
		for k := 3; k <= size/2; k++ {
			if m := real(spec[k])*real(spec[k]) + imag(spec[k])*imag(spec[k]); m > best {
				best, bin = m, k
			}
		}
		return bin
	}
	n := min(len(a), len(b))
	for i := 0; i+size <= n; i += size / 2 {
		x, y := a[i:i+size], b[i:i+size]
		if RMS(x) < minRMS || RMS(y) < minRMS {
			continue
		}
		total++
		bx, by := peakBin(x), peakBin(y)
		if math.Abs(float64(bx-by)) <= max(1, 0.03*float64(by)) {
			agree++
		}
	}
	return agree, total
}
