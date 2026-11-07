package mod

import (
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"

	"github.com/samuel/go-dsp/dsp"
	"github.com/samuel/go-dsp/dsp/encoding"
)

var ErrEndOfSong = errors.New("gomod: end of song")

type Mod struct {
	Type string
	Name string
	// SampleRate      int
	ChannelCount    int
	RestartPosition int // only used by Noisetracker -- generally 127
	// PatternTable is the patterns to play in each song position (0..127)
	// Each byte has a legal value of 0..63 (note the Protracker
	// exception below). The highest value in this table is the
	// highest pattern stored, no patterns above this value are
	// stored.
	PatternTable []int
	Patterns     [][][]Note // nPatterns * nRows * nChannels
	Instruments  []*Instrument
	// Upsampling is the up/oversampling multiplier. It is needed
	// for setting sample offsets.
	Upsampling int
}

type Instrument struct {
	Name     string
	Length   int // in samples
	Finetune int // -8 to 7
	// Volume is the linear
	// difference between sound intensities. 64 is full volume, and
	// the change in decibels can be calculated with 20*log10(Vol/64)
	Volume       int
	RepeatStart  int
	RepeatLength int
	Sample       []float32
	Upsampling   int
}

// DecodeMod reads a Mod file from the provided reader. It optionally upsamples (oversamples) the instruments
// by a ratio of 1 or 2. A ratio of 0 is treated as 1. If an error is encountered then the mod may still be
// returned but is not guaranteed to be complete.
func DecodeMod(rd io.ReadSeeker, upsample int) (*Mod, error) {
	if upsample == 0 {
		upsample = 1
	}
	if upsample != 1 && upsample != 2 {
		return nil, fmt.Errorf("mod: unsupported upsample ratio %d", upsample)
	}
	buf := make([]byte, 4096)

	// Read 4 character initials to determine format

	if _, err := rd.Seek(1080, 0); err != nil {
		return nil, fmt.Errorf("mod: seek to type tag failed: %w", err)
	}
	if _, err := io.ReadFull(rd, buf[:4]); err != nil {
		return nil, fmt.Errorf("mod: type tag read failed: %w", err)
	}
	if _, err := rd.Seek(0, 0); err != nil {
		return nil, fmt.Errorf("mod: seek to beginning failed: %w", err)
	}

	nSamples := 31
	nChannels := 4
	typ := string(buf[:4])
	switch typ {
	default:
		// Fasttracker
		reCh1 := regexp.MustCompile(`^\dCHN$`)
		reCh2 := regexp.MustCompile(`^\d\dCH$`)
		switch {
		case reCh1.MatchString(typ):
			var err error
			nChannels, err = strconv.Atoi(typ[:1])
			if err != nil {
				return nil, fmt.Errorf("mod: failed to parse type %q", typ)
			}
		case reCh2.MatchString(typ):
			var err error
			nChannels, err = strconv.Atoi(typ[:2])
			if err != nil {
				return nil, fmt.Errorf("mod: failed to parse type %q", typ)
			}
		default:
			nSamples = 15
		}
	// Protracker and variants
	case "M.K.", "M!K!":
		nChannels = 4
	// Star Tracker
	case "FLT4", "EXO4":
		nChannels = 4
	case "FLT8", "EXO8":
		nChannels = 8
	// Oktalyzer (Amiga)
	case "OKTA":
		nChannels = 8
	// Oktalyser (Atari)
	case "CD81":
		nChannels = 8
	}
	if nChannels < 1 {
		return nil, fmt.Errorf("mod: invalid channel count in type %q", typ)
	}

	mod := &Mod{
		Type:         typ,
		ChannelCount: nChannels,
		// SampleRate:   DefaultModSamplerate,
		Upsampling: upsample,
	}

	// Read name

	if _, err := io.ReadFull(rd, buf[:20]); err != nil {
		return mod, fmt.Errorf("mod: name read failed: %w", err)
	}
	mod.Name = zeroTermString(buf[:20])

	// Read sample info (not data, that's after the patterns)

	// Soundtracker (15 sample) files store the repeat start in bytes and never play the data
	// before it, so that data is skipped when reading the sample.
	skips := make([]int, nSamples)
	maxSampleLength := cap(buf)
	for i := 0; i < nSamples; i++ {
		if _, err := io.ReadFull(rd, buf[:30]); err != nil {
			return mod, fmt.Errorf("mod: sample %d read failed: %w", i, err)
		}
		instrument := &Instrument{
			Name:         zeroTermString(buf[:22]),
			Length:       (int(buf[22])<<8 | int(buf[23])) * 2,
			Finetune:     int(buf[24] & 0xf),
			Volume:       int(buf[25]),
			RepeatStart:  int(buf[26])<<8 | int(buf[27]),
			RepeatLength: (int(buf[28])<<8 | int(buf[29])) * 2,
			Upsampling:   upsample,
		}
		if instrument.Finetune > 7 {
			instrument.Finetune -= 16
		}
		instrument.Volume = min(instrument.Volume, 64)
		if nSamples == 15 {
			if instrument.RepeatStart < instrument.Length {
				skips[i] = instrument.RepeatStart
				instrument.Length -= instrument.RepeatStart
				instrument.RepeatStart = 0
			}
		} else {
			instrument.RepeatStart *= 2
		}
		if instrument.RepeatStart >= instrument.Length {
			instrument.RepeatStart = 0
			instrument.RepeatLength = 0
		} else if instrument.RepeatStart+instrument.RepeatLength > instrument.Length {
			instrument.RepeatLength = instrument.Length - instrument.RepeatStart
		}
		mod.Instruments = append(mod.Instruments, instrument)
		maxSampleLength = max(maxSampleLength, skips[i]+instrument.Length)
	}

	initials := 0
	if nSamples > 15 {
		initials = 4
	}
	if _, err := io.ReadFull(rd, buf[:130+initials]); err != nil {
		return mod, fmt.Errorf("mod: pattern table read failed: %w", err)
	}
	nSongPositions := int(buf[0])
	mod.RestartPosition = int(buf[1])
	if nSongPositions > 128 {
		return mod, fmt.Errorf("mod: nSongPositions is greater than 128: %d", nSongPositions)
	}
	mod.PatternTable = make([]int, nSongPositions)
	for i := range nSongPositions {
		mod.PatternTable[i] = int(buf[2+i])
	}

	// Find highest pattern number, giving the number of patterns. All 128 entries are
	// scanned since unused entries may reference stored patterns. Values above 0x7F
	// are garbage and end the scan.

	nPatterns := 0
	for _, p := range buf[2:130] {
		if p > 0x7f {
			break
		}
		nPatterns = max(nPatterns, int(p))
	}
	nPatterns++

	// Read and parse patterns

	patternSize := 64 * mod.ChannelCount * 4
	mod.Patterns = make([][][]Note, nPatterns)
	if len(buf) < patternSize {
		buf = make([]byte, patternSize)
	}
	for pattern := 0; pattern < nPatterns; pattern++ {
		if _, err := io.ReadFull(rd, buf[:patternSize]); err != nil {
			return mod, fmt.Errorf("mod: pattern %d read failed: %w", pattern, err)
		}
		mod.Patterns[pattern] = make([][]Note, 64)
		offset := 0
		for row := range 64 {
			mod.Patterns[pattern][row] = make([]Note, nChannels)
			for channel := 0; channel < nChannels; channel++ {
				mod.Patterns[pattern][row][channel] = Note{
					Instrument: int(buf[offset]&0xf0) | int(buf[offset+2]>>4),
					Period:     int(buf[offset]&0x0f)<<8 | int(buf[offset+1]),
					EffectCmd:  int(buf[offset+2] & 0x0f),
					EffectData: int(buf[offset+3]),
				}
				offset += 4
			}
		}
	}

	// Read samples and convert them to 32-bit float

	if cap(buf) < maxSampleLength {
		buf = make([]byte, maxSampleLength)
	}
	for instrumentIndex, instrument := range mod.Instruments {
		if instrument.Length == 0 {
			continue
		}
		skip := skips[instrumentIndex]
		if _, err := io.ReadFull(rd, buf[:skip+instrument.Length]); err != nil {
			return mod, fmt.Errorf("mod: instrument %d read failed: %w", instrumentIndex, err)
		}
		data := buf[skip : skip+instrument.Length]
		if upsample == 1 {
			instrument.Sample = make([]float32, instrument.Length)
			encoding.I8ToF32(instrument.Sample, data)
			dsp.VScale(instrument.Sample, instrument.Sample, 1.0/128.0)
		} else {
			temp := make([]float32, instrument.Length*upsample)
			encoding.I8ToF32(temp, data)
			dsp.VScale(temp, temp, 1.0/128.0)
			zeroStufff32(temp[:instrument.Length], temp, upsample)
			instrument.Sample = make([]float32, instrument.Length*upsample)
			for i := range temp {
				sum := 0.0
				for k, c := range lowPassFilterQuarterCoeff {
					j := i - k + len(lowPassFilterQuarterCoeff)/2
					if j >= 0 && j < len(temp) {
						sum += float64(temp[j]) * c
					}
				}
				instrument.Sample[i] = float32(sum)
			}
			instrument.Length *= upsample
			if instrument.RepeatLength > 2 {
				instrument.RepeatStart *= upsample
				instrument.RepeatLength *= upsample
			}
		}
	}
	// if upsample > 1 {
	// 	mod.SampleRate *= upsample
	// }

	return mod, nil
}

func (inst *Instrument) SampleRate(finetune int) int {
	sr := DefaultModSamplerate
	if finetune != 0 {
		sr = int(float64(sr) * math.Pow(2, float64(finetune)/(12*8)))
	}
	if inst.Upsampling > 1 {
		sr *= inst.Upsampling
	}
	return sr
}

func EncodeMod(w io.Writer, mod *Mod) error {
	buf := make([]byte, 4096)
	n := copy(buf, mod.Name)
	buf[n] = 0
	if _, err := w.Write(buf[:20]); err != nil {
		return fmt.Errorf("mod: failed to write name: %w", err)
	}

	for _, inst := range mod.Instruments {
		n := copy(buf, inst.Name)
		for ; n < 22; n++ {
			buf[n] = 0
		}
		buf[22] = byte((inst.Length / 2) >> 8)
		buf[23] = byte((inst.Length / 2) & 0xff)
		finetune := inst.Finetune
		if finetune < 0 {
			finetune += 16
		}
		buf[24] = byte(finetune)
		buf[25] = byte(inst.Volume)
		buf[26] = byte((inst.RepeatStart / 2) >> 8)
		buf[27] = byte((inst.RepeatStart / 2) & 0xff)
		buf[28] = byte((inst.RepeatLength / 2) >> 8)
		buf[29] = byte((inst.RepeatLength / 2) & 0xff)
		if _, err := w.Write(buf[:30]); err != nil {
			return fmt.Errorf("mod: failed to write sample: %w", err)
		}
	}

	if len(mod.PatternTable) > 128 {
		return fmt.Errorf("mod: pattern table size is greater than 128: %d", len(mod.PatternTable))
	}
	// Make sure to write only 0 in unused pattern table entries
	for i := range buf[:130+4] {
		buf[i] = 0
	}
	buf[0] = byte(len(mod.PatternTable))
	buf[1] = byte(mod.RestartPosition)
	for i, v := range mod.PatternTable {
		buf[2+i] = byte(v)
	}
	n = 130
	if len(mod.Instruments) > 15 {
		copy(buf[130:130+4], []byte(mod.Type))
		n += 4
	}
	if _, err := w.Write(buf[:n]); err != nil {
		return fmt.Errorf("mod: failed to write pattern table: %w", err)
	}
	for _, pattern := range mod.Patterns {
		offset := 0
		for _, row := range pattern {
			for _, channel := range row {
				buf[offset] = byte(channel.Instrument&0xf0) | byte((channel.Period>>8)&0xf)
				buf[offset+1] = byte(channel.Period & 0xff)
				buf[offset+2] = byte(channel.EffectCmd&0x0f) | byte((channel.Instrument<<4)&0xf0)
				buf[offset+3] = byte(channel.EffectData)
				offset += 4
			}
		}
		if _, err := w.Write(buf[:offset]); err != nil {
			return fmt.Errorf("mod: failed to write pattern: %w", err)
		}
	}

	// TODO: handle downsampling if oversampled
	for _, inst := range mod.Instruments {
		if inst.Length == 0 {
			continue
		}
		if mod.Upsampling != 1 {
			return fmt.Errorf("mod: unsupported unsample of %d", mod.Upsampling)
		}
		if cap(buf) < len(inst.Sample) {
			buf = make([]byte, len(inst.Sample))
		}
		// On decoding the samples are divided by 128 so that the range [-128,127] can be fit into [-1,1).
		// However, when encoding, it's possible for samples to use the full range [-1,1] in which case
		// multiplying by 128 would overflow an int8. Try to adapt to whatever the range needs to be to fit
		// while hopefully still maintaining that decode + encode does not change the sample values.
		var maxSample, minSample float32
		for _, v := range inst.Sample {
			if v > maxSample {
				maxSample = v
			}
			if v < minSample {
				minSample = v
			}
		}
		mult := float32(1.0)
		if maxSample != 0.0 {
			mult = 127 / maxSample
		}
		if minSample != 0.0 {
			if m := -128 / minSample; m < mult {
				mult = m
			}
		}
		if mult > 128 {
			mult = 128
		}
		for i, v := range inst.Sample {
			buf[i] = byte(int8(v * mult))
		}
		if _, err := w.Write(buf[:len(inst.Sample)]); err != nil {
			return fmt.Errorf("mod: failed to write instrument: %w", err)
		}
	}

	return nil
}

/*
Finetune to samplign rate
		case  0 : return 8363;
		case  1 : return 8413;
		case  2 : return 8463;
		case  3 : return 8529;
		case  4 : return 8581;
		case  5 : return 8651;
		case  6 : return 8723;
		case  7 : return 8757;
		case  8 : return 7895;
		case  9 : return 7941;
		case 10 : return 7985;
		case 11 : return 8046;
		case 12 : return 8107;
		case 13 : return 8169;
		case 14 : return 8232;
		case 15 : return 8280;
		default : return 8363;
*/
