package it

import (
	"math"

	"github.com/samuel/gomod/mixer"
)

const (
	// The cutoff times the envelope changes the frequency by an octave for each 24*256, and the highest
	// resonance is 24 dB. ModPlug Tracker's extended range has 20 instead.
	filterRange         = 24
	filterRangeExtended = 20
	// filterBase is the lowest cutoff frequency divided by 2^0.25, in Hz.
	filterBase = 110
)

// filterCoefficients returns the filter for a cutoff of 0 to maxCutoff*maxFilterEnvelope and a resonance of
// 0 to 127. They match it2play's floating-point driver.
func (p *Player) filterCoefficients(cutoff int, resonance uint8) mixer.Filter {
	step := float64(filterRange)
	if p.module.Flags&FlagExtendedFilter != 0 {
		step = filterRangeExtended
	}
	r := float64(p.outputRate) / (2 * math.Pi * filterBase * math.Exp2(0.25)) * math.Exp2(-float64(cutoff)/(step*256))
	damping := math.Pow(10, -float64(resonance)*step/(128*20))
	d := damping*r + damping - 1
	e := r * r
	a := 1 / (1 + d + e)
	b := (d + 2*e) * a
	return mixer.Filter{A: float32(a), B: float32(b), C: float32(1 - a - b)}
}
