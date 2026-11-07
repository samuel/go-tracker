package mod

import "math"

const (
	oversampleTaps = 143 // odd, so the filter is centered on a tap
	oversampleBeta = 9.0 // Kaiser window shape (~90 dB stopband)
)

// oversampleFilter is the 2x interpolation filter applied to zero-stuffed samples: a
// Kaiser-windowed half-band low-pass with its cutoff at the original Nyquist frequency and
// a DC gain of 2, so the zero-stuffed signal keeps its level. Every second tap is zero, so
// the original sample values pass through unchanged.
var oversampleFilter = func() []float64 {
	halfLen := float64(oversampleTaps-1) / 2
	coeffs := make([]float64, oversampleTaps)
	for k := range coeffs {
		t := float64(k) - halfLen
		coeffs[k] = sincFunc(t/2) * kaiserWindow(t, oversampleBeta, halfLen+1)
	}
	return normalizeFIR(coeffs, 2)
}()

// sincTable is the polyphase windowed-sinc interpolation table, indexed [phase][tap].
// Phase p is the fractional offset p/sincPhases. Each phase has a DC gain of 1.
var sincTable [sincPhases][sincTaps]float32

// sincWindow is the Kaiser window for each phase and tap, used to build downsampling filters.
var sincWindow [sincPhases][sincTaps]float64

func init() {
	halfLen := float64(sincTaps-1) / 2.0
	for p := range sincPhases {
		alpha := float64(p) / float64(sincPhases)
		var sum float64
		var taps [sincTaps]float64
		for k := range sincTaps {
			t := float64(k) - float64(sincHalf-1) - alpha
			if math.Abs(t) < halfLen {
				sincWindow[p][k] = kaiserWindow(t, sincBeta, halfLen)
			}
			taps[k] = sincFunc(2*sincCutoff*t) * sincWindow[p][k]
			sum += taps[k]
		}
		for k, v := range taps {
			sincTable[p][k] = float32(v / sum)
		}
	}
}

// sincDownCoeffs builds the filter for phase with cutoff fc (cycles per input sample),
// normalized to a DC gain of 1.
func sincDownCoeffs(out *[sincTaps]float32, phase int, fc float64) {
	// sin(w*t) for consecutive taps is computed by rotation from the first tap.
	w := 2 * math.Pi * fc
	t := -float64(sincHalf-1) - float64(phase)/float64(sincPhases)
	sin, cos := math.Sincos(w * t)
	stepSin, stepCos := math.Sincos(w)
	var taps [sincTaps]float64
	var sum float64
	for k := range sincTaps {
		v := 1.0
		if wt := w * t; math.Abs(wt) > 1e-9 {
			v = sin / wt
		}
		taps[k] = v * sincWindow[phase][k]
		sum += taps[k]
		sin, cos = sin*stepCos+cos*stepSin, cos*stepCos-sin*stepSin
		t++
	}
	for k, v := range taps {
		out[k] = float32(v / sum)
	}
}

// normalizeFIR returns coeffs scaled so they sum to gain.
func normalizeFIR(coeffs []float64, gain float64) []float64 {
	var sum float64
	for _, c := range coeffs {
		sum += c
	}
	out := make([]float64, len(coeffs))
	for i, c := range coeffs {
		out[i] = c * gain / sum
	}
	return out
}

func sincFunc(x float64) float64 {
	if x == 0 {
		return 1
	}
	return math.Sin(math.Pi*x) / (math.Pi * x)
}

func kaiserWindow(t, beta, halfLen float64) float64 {
	r := t / halfLen
	return bessel0(beta*math.Sqrt(1-r*r)) / bessel0(beta)
}

// bessel0 computes the zeroth-order modified Bessel function of the first kind I0(x).
func bessel0(x float64) float64 {
	sum := 1.0
	term := 1.0
	for k := 1; k <= 25; k++ {
		term *= x / 2.0 / float64(k)
		sum += term * term
	}
	return sum
}
