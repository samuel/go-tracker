package mod

import (
	"bytes"
	"fmt"
	"slices"
)

type Interpolation int

const (
	Linear Interpolation = iota
	ZeroHold
	Hermite
	Optimal
	Sinc
)

const (
	sincTaps   = 16 // FIR taps per polyphase phase
	sincHalf   = sincTaps / 2
	sincPhases = 512   // number of polyphase sub-sample phases
	sincBeta   = 6.0   // Kaiser window shape parameter (~80 dB stopband)
	sincCutoff = 0.454 // normalised cutoff (1.0 = Nyquist)
)

var (
	InterpolationFromName = map[string]Interpolation{
		"zerohold": ZeroHold,
		"linear":   Linear,
		"hermite":  Hermite,
		"optimal":  Optimal,
		"sinc":     Sinc,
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
	for i, v := range slices.Backward(input) {
		j := i * ratio
		output[j] = v
		copy(output[j+1:], zeros)
	}
}

// lfoSineTable is the 64-entry ProTracker sine LFO table. Values are in [-255, 255].
var lfoSineTable = [64]int{
	0, 24, 49, 74, 97, 120, 141, 161, 180, 197, 212, 224,
	235, 244, 250, 253, 255, 253, 250, 244, 235, 224, 212, 197,
	180, 161, 141, 120, 97, 74, 49, 24, 0, -24, -49, -74,
	-97, -120, -141, -161, -180, -197, -212, -224, -235, -244, -250, -253,
	-255, -253, -250, -244, -235, -224, -212, -197, -180, -161, -141, -120,
	-97, -74, -49, -24,
}

// lfoValue returns the LFO output for the given integer phase (0–63) and waveform type.
// Waveform: 0=sine, 1=ramp-down, 2=square, 3=random (not implemented, falls back to sine).
// Bit 2 of waveform is the "no phase retrig" flag and is masked out.
func lfoValue(phase, waveform int) int {
	switch waveform & 3 {
	case 1: // ramp down: 255 at phase 0, falling to -249 at phase 63
		return 255 - (phase << 3)
	case 2: // square
		if phase < 32 {
			return 255
		}
		return -255
	default: // sine (also used for random waveform type 3 as fallback)
		return lfoSineTable[phase]
	}
}

// ptPeriodTable is the ProTracker V2.1A period table.
// 16 finetune rows × 36 notes (C-1 to B-3).
// Row indices: 0–7 = finetune +0 to +7, 8–15 = finetune −8 to −1.
var ptPeriodTable = [16][36]int{
	{856, 808, 762, 720, 678, 640, 604, 570, 538, 508, 480, 453, 428, 404, 381, 360, 339, 320, 302, 285, 269, 254, 240, 226, 214, 202, 190, 180, 170, 160, 151, 143, 135, 127, 120, 113},
	{850, 802, 757, 715, 674, 637, 601, 567, 535, 505, 477, 450, 425, 401, 379, 357, 337, 318, 300, 284, 268, 253, 239, 225, 213, 201, 189, 179, 169, 159, 150, 142, 134, 126, 119, 113},
	{844, 796, 752, 709, 670, 632, 597, 563, 532, 502, 474, 447, 422, 398, 376, 355, 335, 316, 298, 282, 266, 251, 237, 224, 211, 199, 188, 177, 167, 158, 149, 141, 133, 125, 118, 112},
	{838, 791, 746, 704, 665, 628, 592, 559, 528, 498, 470, 444, 419, 395, 373, 352, 332, 314, 296, 280, 264, 249, 235, 222, 209, 198, 187, 176, 166, 157, 148, 140, 132, 125, 118, 111},
	{832, 785, 741, 699, 660, 623, 588, 555, 524, 495, 467, 441, 416, 392, 370, 350, 330, 312, 294, 278, 262, 247, 233, 220, 208, 196, 185, 175, 165, 156, 147, 139, 131, 124, 117, 110},
	{826, 779, 736, 694, 655, 619, 584, 551, 520, 491, 463, 437, 413, 390, 368, 347, 328, 309, 292, 276, 260, 245, 232, 219, 206, 195, 184, 174, 164, 155, 146, 138, 130, 123, 116, 109},
	{820, 774, 730, 689, 651, 614, 580, 547, 516, 487, 460, 434, 410, 387, 365, 345, 325, 307, 290, 274, 258, 244, 230, 217, 205, 193, 183, 172, 163, 154, 145, 137, 129, 122, 115, 109},
	{814, 768, 725, 684, 646, 610, 575, 543, 513, 484, 457, 431, 407, 384, 363, 342, 323, 305, 288, 272, 256, 242, 228, 216, 204, 192, 181, 171, 161, 152, 144, 136, 128, 121, 114, 108},
	{907, 856, 808, 762, 720, 678, 640, 604, 570, 538, 508, 480, 453, 428, 404, 381, 360, 339, 320, 302, 285, 269, 254, 240, 226, 214, 202, 190, 180, 170, 160, 151, 143, 135, 127, 120},
	{900, 850, 802, 757, 715, 675, 636, 601, 567, 535, 505, 477, 450, 425, 401, 379, 357, 337, 318, 300, 284, 268, 253, 238, 225, 212, 200, 189, 179, 169, 159, 150, 142, 134, 126, 119},
	{894, 844, 796, 752, 709, 670, 632, 597, 563, 532, 502, 474, 447, 422, 398, 376, 355, 335, 316, 298, 282, 266, 251, 237, 223, 211, 199, 188, 177, 167, 158, 149, 141, 133, 125, 118},
	{887, 838, 791, 746, 704, 665, 628, 592, 559, 528, 498, 470, 444, 419, 395, 373, 352, 332, 314, 296, 280, 264, 249, 235, 222, 209, 198, 187, 176, 166, 157, 148, 140, 132, 125, 118},
	{881, 832, 785, 741, 699, 660, 623, 588, 555, 524, 494, 467, 441, 416, 392, 370, 350, 330, 312, 294, 278, 262, 247, 233, 220, 208, 196, 185, 175, 165, 156, 147, 139, 131, 123, 117},
	{875, 826, 779, 736, 694, 655, 619, 584, 551, 520, 491, 463, 437, 413, 390, 368, 347, 328, 309, 292, 276, 260, 245, 232, 219, 206, 195, 184, 174, 164, 155, 146, 138, 130, 123, 116},
	{868, 820, 774, 730, 689, 651, 614, 580, 547, 516, 487, 460, 434, 410, 387, 365, 345, 325, 307, 290, 274, 258, 244, 230, 217, 205, 193, 183, 172, 163, 154, 145, 137, 129, 122, 115},
	{862, 814, 768, 725, 684, 646, 610, 575, 543, 513, 484, 457, 431, 407, 384, 363, 342, 323, 305, 288, 272, 256, 242, 228, 216, 203, 192, 181, 171, 161, 152, 144, 136, 128, 121, 114},
}

// ptFinetuneRowIndex maps a finetune value (−8 to +7) to a ptPeriodTable row index.
func ptFinetuneRowIndex(finetune int) int {
	if finetune >= 0 {
		return finetune
	}
	return 16 + finetune // −8 → 8, −1 → 15
}

// ptNoteIndexForPeriod returns the ProTracker note index (0–35, C-1 to B-3) that
// most closely matches the given Amiga period, or -1 if the period is clearly
// outside the ProTracker 3-octave range.
func ptNoteIndexForPeriod(period int) int {
	if period < 100 || period > 920 {
		return -1
	}
	best, bestDiff := 0, 1<<30
	for i, p := range ptPeriodTable[0] {
		d := p - period
		if d < 0 {
			d = -d
		}
		if d < bestDiff {
			bestDiff = d
			best = i
		}
	}
	return best
}

// ptPeriodForNote returns the Amiga period for the given ProTracker note index (0–35)
// and finetune (−8 to +7).
func ptPeriodForNote(noteIdx, finetune int) int {
	if noteIdx < 0 {
		noteIdx = 0
	} else if noteIdx >= 36 {
		noteIdx = 35
	}
	return ptPeriodTable[ptFinetuneRowIndex(finetune)][noteIdx]
}

// ptPeriodMin returns the minimum Amiga period (highest pitch, B-3) for a finetune value.
func ptPeriodMin(finetune int) int {
	return ptPeriodTable[ptFinetuneRowIndex(finetune)][35]
}

// ptPeriodMax returns the maximum Amiga period (lowest pitch, C-1) for a finetune value.
func ptPeriodMax(finetune int) int {
	return ptPeriodTable[ptFinetuneRowIndex(finetune)][0]
}
