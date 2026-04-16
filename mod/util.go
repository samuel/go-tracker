package mod

import (
	"bytes"
	"fmt"
)

type Interpolation int

const (
	ZeroHold Interpolation = iota
	Linear
	Hermite
	Optimal
)

var (
	InterpolationFromName = map[string]Interpolation{
		"zerohold": ZeroHold,
		"linear":   Linear,
		"hermite":  Hermite,
		"optimal":  Optimal,
	}
)

// Effects
const (
	fxNoneOrArpeggio            = 0x0
	fxSlideUp                   = 0x1
	fxSlideDown                 = 0x2
	fxTonePortamento            = 0x3
	fxVibrato                   = 0x4
	fxTonePortamentoVolumeSlide = 0x5
	fxVibratoVolumeslide        = 0x6
	fxTremolo                   = 0x7
	fxSetPanningPosition        = 0x8
	fxSetSampleOffset           = 0x9
	fxVolumeSlide               = 0xA
	fxPositionJump              = 0xB
	fxSetVolume                 = 0xC
	fxPatternBreak              = 0xD
	fxExtendedEffects           = 0xE
	fxSetSpeed                  = 0xF
)

type Note struct {
	Instrument int
	Period     int
	EffectCmd  int
	EffectData int
}

func (n Note) String() string {
	var fx string
	if n.EffectCmd == 0 && n.EffectData == 0 {
		fx = "..."
	} else {
		fx = fmt.Sprintf("%X%02X", n.EffectCmd, n.EffectData)
	}
	var sample string
	if n.Instrument == 0 {
		sample = ".."
	} else {
		sample = fmt.Sprintf("%2d", n.Instrument)
	}
	return fmt.Sprintf("%s %s %s", noteName(noteForPeriod(n.Period)), sample, fx)
}

// from C-0 to B-4 - if changing this table need to account for places where note number is used (e.g. arppegios)
var notePeriods = []int{
	1712, 1616, 1524, 1440, 1356, 1280, 1208, 1140, 1076, 1016, 960, 906,
	856, 808, 762, 720, 678, 640, 604, 570, 538, 508, 480, 453,
	428, 404, 381, 360, 339, 320, 302, 285, 269, 254, 240, 226,
	214, 202, 190, 180, 170, 160, 151, 143, 135, 127, 120, 113,
	107, 101, 95, 90, 85, 80, 75, 71, 67, 63, 60, 56,
}

// // from C-1 to B-3 -- protracker compatible
// var notePeriodsProTracker = []int{
// 	856, 808, 762, 720, 678, 640, 604, 570, 538, 508, 480, 453,
// 	428, 404, 381, 360, 339, 320, 302, 285, 269, 254, 240, 226,
// 	214, 202, 190, 180, 170, 160, 151, 143, 135, 127, 120, 113,
// }

var noteNames = [12]string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}

func noteName(note int) string {
	if note < 0 {
		return "..."
	}

	name := noteNames[note%12]
	if len(name) == 1 {
		name += "-"
	}
	return fmt.Sprintf("%s%d", name, note/12+3)
}

func noteForPeriod(period int) int {
	if period == 0 {
		return -1
	}

	// Could do a binary search
	var last int
	for i, p := range notePeriods {
		if p == period {
			return i
		}
		if period > p {
			if i == 0 {
				return 0
			}
			if last-period > period-p {
				return i
			}
			return i - 1
		}
		last = p
	}
	return len(notePeriods) - 1
}

func zeroTermString(b []byte) string {
	if idx := bytes.IndexByte(b, 0x00); idx >= 0 {
		b = b[:idx]
	}
	for len(b) > 0 && b[len(b)-1] <= 0x20 {
		b = b[:len(b)-1]
	}
	return string(b)
}

// zeroStufff32 zero-stuffs the input into the output at the given ratio
func zeroStufff32(input, output []float32, ratio int) {
	zeros := make([]float32, ratio-1)
	// Work backwards in case input and output overlap
	for i := len(input) - 1; i >= 0; i-- {
		j := i * ratio
		output[j] = input[i]
		copy(output[j+1:], zeros)
	}
}
