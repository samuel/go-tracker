package mod

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"

	"github.com/samuel/go-dsp/dsp"
	"github.com/samuel/go-dsp/dsp/encoding"
)

var ErrEndOfSong = errors.New("gomod: end of song")

type Mod struct {
	Type            string
	Name            string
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
	typ := string(buf[:4])
	nChannels, ok := channelsForTag(typ)
	if !ok {
		// Soundtracker: no tag, 15 samples.
		nSamples = 15
		nChannels = 4
	}
	if nChannels < 1 {
		return nil, fmt.Errorf("mod: invalid channel count in type %q", typ)
	}

	mod := &Mod{
		Type:         typ,
		ChannelCount: nChannels,
		Upsampling:   upsample,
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
				for k, c := range oversampleFilter {
					j := i - k + len(oversampleFilter)/2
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
	return mod, nil
}

// channelsForTag returns the channel count for a 31-sample mod type tag. It reports false
// for unknown tags, which are read as 15-sample Soundtracker mods.
func channelsForTag(tag string) (int, bool) {
	switch tag {
	case "M.K.", "M!K!", "FLT4", "EXO4":
		return 4, true
	case "FLT8", "EXO8", "OKTA", "CD81":
		return 8, true
	}
	if len(tag) != 4 {
		return 0, false
	}
	// Fasttracker: "xCHN" or "xxCH".
	var digits string
	switch {
	case tag[1:] == "CHN":
		digits = tag[:1]
	case tag[2:] == "CH":
		digits = tag[:2]
	default:
		return 0, false
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	// A count of 0 is still a tag, so it isn't read as a Soundtracker mod.
	n, _ := strconv.Atoi(digits)
	return n, true
}

const (
	maxSampleBytes = 0xffff * 2 // sample lengths are stored as 16-bit word counts
	// stOffsetTag is the offset of the type tag, which holds pattern data in 15-sample mods.
	stOffsetTag = 1080
	// stHeaderSize is the size of a 15-sample mod's header.
	stHeaderSize = 20 + 15*30 + 130
)

// validateEncode checks that mod can be written in a form that DecodeMod reads back unchanged.
func validateEncode(mod *Mod) error {
	if mod.ChannelCount < 1 {
		return fmt.Errorf("mod: invalid channel count %d", mod.ChannelCount)
	}
	if mod.Upsampling != 1 {
		return fmt.Errorf("mod: can't encode an upsampling ratio of %d", mod.Upsampling)
	}
	if len(mod.Name) > 20 {
		return fmt.Errorf("mod: name %q is longer than 20 bytes", mod.Name)
	}
	switch len(mod.Instruments) {
	case 15:
		if mod.ChannelCount != 4 {
			return fmt.Errorf("mod: 15-sample mods have 4 channels, not %d", mod.ChannelCount)
		}
	case 31:
		n, ok := channelsForTag(mod.Type)
		if !ok {
			return fmt.Errorf("mod: unknown type tag %q", mod.Type)
		}
		if n != mod.ChannelCount {
			return fmt.Errorf("mod: type tag %q is for %d channels, not %d", mod.Type, n, mod.ChannelCount)
		}
	default:
		return fmt.Errorf("mod: instrument count must be 15 or 31, got %d", len(mod.Instruments))
	}
	if mod.RestartPosition < 0 || mod.RestartPosition > 255 {
		return fmt.Errorf("mod: restart position %d is out of range", mod.RestartPosition)
	}

	for i, inst := range mod.Instruments {
		if err := validateEncodeInstrument(inst, len(mod.Instruments)); err != nil {
			return fmt.Errorf("mod: instrument %d: %w", i+1, err)
		}
	}

	if len(mod.PatternTable) < 1 || len(mod.PatternTable) > 128 {
		return fmt.Errorf("mod: pattern table length must be 1 to 128, got %d", len(mod.PatternTable))
	}
	// DecodeMod reads as many patterns as the highest of all 128 table entries. Patterns the song
	// doesn't use are kept by writing the last pattern number in the last, unused entry.
	highest := 0
	for pos, p := range mod.PatternTable {
		if p < 0 || p > 0x7f {
			return fmt.Errorf("mod: pattern table entry %d is out of range: %d", pos, p)
		}
		highest = max(highest, p)
	}
	switch {
	case len(mod.Patterns) <= highest:
		return fmt.Errorf("mod: the pattern table references %d patterns, but there are %d", highest+1, len(mod.Patterns))
	case len(mod.Patterns) > highest+1 && len(mod.PatternTable) == 128:
		return fmt.Errorf("mod: %d patterns are stored but the full pattern table references %d", len(mod.Patterns), highest+1)
	case len(mod.Patterns) > 128:
		return fmt.Errorf("mod: %d patterns is more than 128", len(mod.Patterns))
	}
	for i, pattern := range mod.Patterns {
		if len(pattern) != rowsPerPattern {
			return fmt.Errorf("mod: pattern %d has %d rows, want %d", i, len(pattern), rowsPerPattern)
		}
		for r, row := range pattern {
			if len(row) != mod.ChannelCount {
				return fmt.Errorf("mod: pattern %d row %d has %d notes, want %d", i, r, len(row), mod.ChannelCount)
			}
			for c, n := range row {
				if n.Instrument < 0 || n.Instrument > 0xff || n.Period < 0 || n.Period > 0xfff ||
					n.EffectCmd < 0 || n.EffectCmd > 0xf || n.EffectData < 0 || n.EffectData > 0xff {
					return fmt.Errorf("mod: pattern %d row %d channel %d: note %+v is out of range", i, r, c, n)
				}
			}
		}
	}

	if len(mod.Instruments) == 15 {
		// The tag offset holds pattern data, which must not look like a tag.
		var b [4]byte
		encodeNote(b[:], mod.Patterns[0][(stOffsetTag-stHeaderSize)/16][0])
		if _, ok := channelsForTag(string(b[:])); ok {
			return fmt.Errorf("mod: pattern 0 data reads as type tag %q", b[:])
		}
	}
	return nil
}

func validateEncodeInstrument(inst *Instrument, nInstruments int) error {
	if len(inst.Name) > 22 {
		return fmt.Errorf("name %q is longer than 22 bytes", inst.Name)
	}
	if inst.Length < 0 || inst.Length > maxSampleBytes || inst.Length%2 != 0 {
		return fmt.Errorf("length %d must be even and at most %d", inst.Length, maxSampleBytes)
	}
	if len(inst.Sample) != inst.Length {
		return fmt.Errorf("length is %d but the sample has %d points", inst.Length, len(inst.Sample))
	}
	if inst.Finetune < -8 || inst.Finetune > 7 {
		return fmt.Errorf("finetune %d is out of range", inst.Finetune)
	}
	if inst.Volume < 0 || inst.Volume > 64 {
		return fmt.Errorf("volume %d is out of range", inst.Volume)
	}
	if inst.RepeatStart < 0 || inst.RepeatStart%2 != 0 || inst.RepeatLength < 0 || inst.RepeatLength%2 != 0 {
		return fmt.Errorf("repeat start %d and length %d must be even", inst.RepeatStart, inst.RepeatLength)
	}
	if inst.RepeatLength > 0 && inst.RepeatStart+inst.RepeatLength > inst.Length {
		return fmt.Errorf("loop %d+%d is past the end of the sample", inst.RepeatStart, inst.RepeatLength)
	}
	if inst.RepeatStart != 0 && (inst.RepeatLength == 0 || nInstruments == 15) {
		// DecodeMod drops a repeat start without a loop, and 15-sample mods store it in bytes
		// and drop the data before it.
		return fmt.Errorf("repeat start %d is not supported", inst.RepeatStart)
	}
	for i, v := range inst.Sample {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("sample point %d is %v", i, v)
		}
	}
	return nil
}

// encodeNote writes n in the 4-byte pattern format.
func encodeNote(b []byte, n Note) {
	b[0] = byte(n.Instrument&0xf0) | byte((n.Period>>8)&0xf)
	b[1] = byte(n.Period & 0xff)
	b[2] = byte(n.EffectCmd&0x0f) | byte((n.Instrument<<4)&0xf0)
	b[3] = byte(n.EffectData)
}

// EncodeMod writes mod in the MOD format. Mods with 31 instruments are written with their
// type tag, and mods with 15 instruments as Soundtracker mods. The mod is validated before
// anything is written. Sample values are scaled down if needed to fit in 8 bits.
func EncodeMod(w io.Writer, mod *Mod) error {
	if err := validateEncode(mod); err != nil {
		return err
	}

	buf := make([]byte, max(130+4, rowsPerPattern*mod.ChannelCount*4))
	clear(buf[:20])
	copy(buf, mod.Name)
	if _, err := w.Write(buf[:20]); err != nil {
		return fmt.Errorf("mod: failed to write name: %w", err)
	}

	for _, inst := range mod.Instruments {
		clear(buf[:22])
		copy(buf, inst.Name)
		putWord := func(b []byte, v int) {
			b[0] = byte(v >> 8)
			b[1] = byte(v)
		}
		putWord(buf[22:], inst.Length/2)
		buf[24] = byte(inst.Finetune & 0xf)
		buf[25] = byte(inst.Volume)
		putWord(buf[26:], inst.RepeatStart/2)
		putWord(buf[28:], inst.RepeatLength/2)
		if _, err := w.Write(buf[:30]); err != nil {
			return fmt.Errorf("mod: failed to write sample: %w", err)
		}
	}

	// Unused pattern table entries are 0, apart from the last.
	clear(buf[:130+4])
	buf[0] = byte(len(mod.PatternTable))
	buf[1] = byte(mod.RestartPosition)
	for i, v := range mod.PatternTable {
		buf[2+i] = byte(v)
	}
	if len(mod.PatternTable) < 128 {
		buf[2+127] = byte(len(mod.Patterns) - 1)
	}
	n := 130
	if len(mod.Instruments) == 31 {
		copy(buf[130:130+4], mod.Type)
		n += 4
	}
	if _, err := w.Write(buf[:n]); err != nil {
		return fmt.Errorf("mod: failed to write pattern table: %w", err)
	}
	for _, pattern := range mod.Patterns {
		offset := 0
		for _, row := range pattern {
			for _, note := range row {
				encodeNote(buf[offset:], note)
				offset += 4
			}
		}
		if _, err := w.Write(buf[:offset]); err != nil {
			return fmt.Errorf("mod: failed to write pattern: %w", err)
		}
	}

	for _, inst := range mod.Instruments {
		if inst.Length == 0 {
			continue
		}
		if _, err := w.Write(encodeSample(inst.Sample)); err != nil {
			return fmt.Errorf("mod: failed to write instrument: %w", err)
		}
	}
	return nil
}

// encodeSample converts a sample to signed 8-bit. DecodeMod divides by 128, so values are
// multiplied by 128 unless that would overflow, in which case the sample is scaled to fit.
func encodeSample(sample []float32) []byte {
	mult := float32(128)
	for _, v := range sample {
		if v > 0 {
			mult = min(mult, 127/v)
		} else if v < 0 {
			mult = min(mult, -128/v)
		}
	}
	out := make([]byte, len(sample))
	for i, v := range sample {
		out[i] = byte(int8(min(max(float32(math.Round(float64(v*mult))), -128), 127)))
	}
	return out
}
