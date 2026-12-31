package mixer

import (
	"slices"

	"samuelks.com/dsp"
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

// window returns the points that the interpolation reads: how many are before the one at the position,
// and how many there are in total.
func (mode Interpolation) window() (before, points int) {
	switch mode {
	case ZeroHold:
		return 0, 1
	case Hermite:
		return 1, 4
	case Optimal:
		return 2, 6
	case Sinc:
		return sincHalf - 1, sincTaps
	default:
		return 0, 2
	}
}

const (
	sincTaps   = 16 // FIR taps per polyphase phase
	sincHalf   = sincTaps / 2
	sincPhases = 512   // number of polyphase sub-sample phases
	sincBeta   = 6.0   // Kaiser window shape parameter (~63 dB stopband)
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

// OversampleLoop oversamples a looped sample that plays up to point end and then repeats the points
// from loopStart to loopEnd. It returns the data for each part at ratio times the rate: first is the
// whole sample, where the points up to end continue into the loop, and loop is as long as loopEnd,
// where the points from loopStart repeat without a break. Positions in both are multiplied by ratio.
func OversampleLoop(sample []float32, ratio, end, loopStart, loopEnd int) (first, loop []float32) {
	first = Oversample(sample, ratio)
	loop = slices.Clone(first[:loopEnd*ratio])
	if ratio <= 1 {
		return first, loop
	}
	// Padding by the length of the filter keeps silence out of the points that are used.
	const pad = oversampleTaps
	period := sample[loopStart:loopEnd]
	in := slices.Clone(sample[:end])
	for i := range pad {
		in = append(in, period[i%len(period)])
	}
	copy(first, Oversample(in, ratio)[:end*ratio])

	in = in[:0]
	for i := -pad; i < len(period)+pad; i++ {
		in = append(in, period[(i%len(period)+len(period))%len(period)])
	}
	copy(loop[loopStart*ratio:], Oversample(in, ratio)[pad*ratio:(pad+len(period))*ratio])
	return first, loop
}

// UnrollPingPong turns a loop that plays forward and then backward into a forward loop. It returns the
// points up to loopEnd followed by the points of the loop in reverse, and the end of the new loop,
// which begins at loopStart. The last point of the loop plays twice in a row. The first one also does with
// repeatFirst, as in FastTracker 2, and once without it, as in Impulse Tracker. Positions up to loopEnd stay
// the same.
func UnrollPingPong(sample []float32, loopStart, loopEnd int, repeatFirst bool) (unrolled []float32, end int) {
	first := loopStart
	if !repeatFirst {
		first++
	}
	end = loopEnd + loopEnd - first
	unrolled = make([]float32, 0, end)
	unrolled = append(unrolled, sample[:loopEnd]...)
	unrolled = append(unrolled, sample[first:loopEnd]...)
	slices.Reverse(unrolled[loopEnd:])
	return unrolled, end
}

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
