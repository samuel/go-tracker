package mixer

import (
	"slices"

	"samuelks.com/dsp/dsp"
)

type Interpolation int

const (
	Linear Interpolation = iota
	ZeroHold
	Hermite
	Optimal
	Sinc
)

var InterpolationFromName = map[string]Interpolation{
	"zerohold": ZeroHold,
	"linear":   Linear,
	"hermite":  Hermite,
	"optimal":  Optimal,
	"sinc":     Sinc,
}

const (
	sincTaps   = 16 // FIR taps per polyphase phase
	sincHalf   = sincTaps / 2
	sincPhases = 512   // number of polyphase sub-sample phases
	sincBeta   = 6.0   // Kaiser window shape parameter (~80 dB stopband)
	sincCutoff = 0.454 // cutoff in cycles per sample (0.5 = Nyquist)
)

const (
	oversampleTaps = 143 // odd, so the filter is centered on a tap
	oversampleBeta = 9.0 // Kaiser window shape (~90 dB stopband)
)

// sinc is the polyphase Kaiser-windowed sinc interpolator, with a DC gain of 1 per phase.
var sinc = func() *dsp.SincInterpolator[float32] {
	s, err := dsp.NewSincInterpolator[float32](sincTaps, sincPhases, sincCutoff, sincBeta)
	if err != nil {
		panic(err)
	}
	return s
}()

// oversampleFilter is the 2x interpolation filter applied to zero-stuffed samples: a
// Kaiser-windowed half-band low-pass with a DC gain of 2, so the zero-stuffed signal keeps its
// level. Every second tap is zero, so the original sample values pass through unchanged.
var oversampleFilter = func() []float64 {
	taps, err := dsp.LowPassFIR[float64](oversampleTaps, 0.25, oversampleBeta)
	if err != nil {
		panic(err)
	}
	if err := dsp.NormalizeTaps(taps, 2); err != nil {
		panic(err)
	}
	return taps
}()

// Oversample returns the sample at ratio times its rate (1 or 2), interpolated with a
// half-band low-pass filter. The original points pass through unchanged.
func Oversample(sample []float32, ratio int) []float32 {
	if ratio <= 1 {
		return slices.Clone(sample)
	}
	in := make([]float64, len(sample))
	for i, v := range sample {
		in[i] = float64(v)
	}
	out := make([]float64, len(in)*ratio)
	if err := dsp.Upsample(out, in, ratio, oversampleFilter); err != nil {
		panic(err)
	}
	res := make([]float32, len(out))
	for i, v := range out {
		res[i] = float32(v)
	}
	return res
}
