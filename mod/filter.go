package mod

import (
	"math"

	"github.com/samuel/gomod/mixer"
	"samuelks.com/dsp"
)

// amigaFilter models the analog output filters of an Amiga. The "LED" filter is the same in all
// models, and the E0x command turns it on and off.
type amigaFilter struct {
	led       bool
	ledFilter stereoBiquad
	// model has the filters that are always on.
	model []stereoBiquad
}

// The cutoff frequencies follow from the resistors and capacitors in each model.
const (
	ledCutoffHz     = 3090.533
	ledQ            = 0.660225
	a500LowPassHz   = 4420.971
	a500HighPassHz  = 5.128
	a1200HighPassHz = 5.319
)

// newAmigaFilter returns the filters of an Amiga model with the LED filter off. The A1200 also has a
// low-pass filter at about 34 kHz, which is left out because it is inaudible.
func newAmigaFilter(rate int, model mixer.AmigaModel) *amigaFilter {
	f := &amigaFilter{ledFilter: ledLowPass(rate)}
	switch model {
	case mixer.AmigaA500:
		f.model = []stereoBiquad{onePoleLowPass(rate, a500LowPassHz), onePoleHighPass(rate, a500HighPassHz)}
	case mixer.AmigaA1200:
		f.model = []stereoBiquad{onePoleHighPass(rate, a1200HighPassHz)}
	}
	return f
}

// setLED turns the LED filter on or off.
func (f *amigaFilter) setLED(on bool) {
	if on != f.led {
		f.ledFilter.reset()
	}
	f.led = on
}

// reset clears the filters and turns the LED filter off.
func (f *amigaFilter) reset() {
	f.led = false
	f.ledFilter.reset()
	for _, s := range f.model {
		s.reset()
	}
}

func (f *amigaFilter) Filter(left, right float32) (float32, float32) {
	if f.led {
		left, right = f.ledFilter.process(left, right)
	}
	for _, s := range f.model {
		left, right = s.process(left, right)
	}
	return left, right
}

type stereoBiquad struct {
	left, right *dsp.Biquad[float32]
}

func newStereoBiquad(b0, b1, a1, a2 float64) stereoBiquad {
	var s stereoBiquad
	for _, f := range []**dsp.Biquad[float32]{&s.left, &s.right} {
		var err error
		if *f, err = dsp.NewBiquad[float32](b0, b1, 0, 1, a1, a2); err != nil {
			panic(err)
		}
	}
	return s
}

func (s stereoBiquad) process(left, right float32) (float32, float32) {
	return s.left.ProcessOne(left), s.right.ProcessOne(right)
}

func (s stereoBiquad) reset() {
	s.left.Reset()
	s.right.Reset()
}

// matchedLowPass returns a low-pass filter with the given digital poles, and with the zero placed so
// that the gain is 1 at DC and matches the analog filter's at a quarter of the sample rate. Unlike a
// bilinear transform, this keeps the analog response up to high frequencies, and it is stable for
// any cutoff.
func matchedLowPass(a1, a2, quarterGain float64) stereoBiquad {
	// The numerator's squared gain is sum² at DC and (sum² + diff²)/2 at a quarter of the rate.
	sum := 1 + a1 + a2
	poles := (1-a2)*(1-a2) + a1*a1
	diff := math.Sqrt(max(0, 2*quarterGain*quarterGain*poles-sum*sum))
	return newStereoBiquad((sum+diff)/2, (sum-diff)/2, a1, a2)
}

func onePoleLowPass(rate int, cutoff float64) stereoBiquad {
	w := 2 * math.Pi * cutoff / float64(rate)
	return matchedLowPass(-math.Exp(-w), 0, 1/math.Hypot(1, math.Pi/2/w))
}

// ledLowPass returns the two-pole Sallen-Key low-pass filter.
func ledLowPass(rate int) stereoBiquad {
	w := 2 * math.Pi * ledCutoffHz / float64(rate)
	damping := 1 / (2 * ledQ)
	decay := math.Exp(-damping * w)
	r := math.Pi / 2 / w
	return matchedLowPass(-2*decay*math.Cos(math.Sqrt(1-damping*damping)*w), decay*decay,
		1/math.Hypot(1-r*r, r/ledQ))
}

func onePoleHighPass(rate int, cutoff float64) stereoBiquad {
	k := math.Tan(math.Pi * cutoff / float64(rate))
	b := 1 / (1 + k)
	return newStereoBiquad(b, -b, -(1-k)/(1+k), 0)
}
