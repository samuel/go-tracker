package mod

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

const (
	testHeaderSize      = 20 + 31*30 // name + instrument headers
	testPatternTableOff = testHeaderSize + 2
	testTypeOff         = 1080
	testPatternsOff     = 1084
	testPatternSize     = 64 * 4 * 4
	// Offsets of instrument 1's volume, repeat start, and repeat length.
	testVolumeOff      = 20 + 25
	testRepeatStartOff = 20 + 26
	testRepeatLenOff   = 20 + 28
)

var testSample = []float32{0.5, -0.5, 0.25, 0}

// encodeTestMod returns a 4-channel M.K. mod with nPatterns patterns played in order, and a
// single sample in instrument 1.
func encodeTestMod(t *testing.T, nPatterns int, inst Instrument) []byte {
	t.Helper()
	m := testMod(4, nil, make([][][]Note, nPatterns)...)
	m.Type = "M.K."
	m.Name = "test"
	m.Instruments = []*Instrument{&inst}
	for range 30 {
		m.Instruments = append(m.Instruments, &Instrument{})
	}
	var buf bytes.Buffer
	if err := EncodeMod(&buf, m); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func defaultTestInstrument() Instrument {
	return Instrument{Volume: 64, Length: len(testSample), RepeatLength: 2, Sample: testSample}
}

func checkTestSample(t *testing.T, m *Mod) {
	t.Helper()
	got := m.Instruments[0].Sample
	if len(got) != len(testSample) {
		t.Fatalf("sample length = %d, want %d", len(got), len(testSample))
	}
	for i := range testSample {
		if got[i] != testSample[i] {
			t.Fatalf("sample = %v, want %v", got, testSample)
		}
	}
}

func TestDecodeModRoundTrip(t *testing.T) {
	data := encodeTestMod(t, 1, defaultTestInstrument())
	m, err := DecodeMod(bytes.NewReader(data), 1)
	if err != nil {
		t.Fatal(err)
	}
	if m.ChannelCount != 4 || len(m.Patterns) != 1 || len(m.Instruments) != 31 {
		t.Fatalf("decoded %d channels, %d patterns, %d instruments", m.ChannelCount, len(m.Patterns), len(m.Instruments))
	}
	checkTestSample(t, m)
}

func TestDecodeModTruncated(t *testing.T) {
	data := encodeTestMod(t, 1, defaultTestInstrument())
	cases := map[string]int{
		"empty":         0,
		"header":        500,
		"type tag":      testTypeOff + 2,
		"pattern table": testPatternTableOff + 10,
		"pattern data":  testPatternsOff + testPatternSize/2,
	}
	for name, n := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeMod(bytes.NewReader(data[:n]), 1); err == nil {
				t.Errorf("truncated at %d: expected error", n)
			}
		})
	}
}

func TestDecodeModUpsampleRatio(t *testing.T) {
	data := encodeTestMod(t, 1, defaultTestInstrument())
	for _, ratio := range []int{-1, 3, 4} {
		if _, err := DecodeMod(bytes.NewReader(data), ratio); err == nil {
			t.Errorf("ratio %d: expected error", ratio)
		}
	}
	m, err := DecodeMod(bytes.NewReader(data), 0)
	if err != nil {
		t.Fatal(err)
	}
	if m.Upsampling != 1 {
		t.Errorf("ratio 0: Upsampling = %d, want 1", m.Upsampling)
	}
	m, err = DecodeMod(bytes.NewReader(data), 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(m.Instruments[0].Sample); got != 2*len(testSample) {
		t.Errorf("ratio 2: sample length = %d, want %d", got, 2*len(testSample))
	}
}

func TestDecodeModZeroChannels(t *testing.T) {
	for _, tag := range []string{"0CHN", "00CH"} {
		data := encodeTestMod(t, 1, defaultTestInstrument())
		copy(data[testTypeOff:], tag)
		if _, err := DecodeMod(bytes.NewReader(data), 1); err == nil {
			t.Errorf("%s: expected error", tag)
		}
	}
}

func TestDecodeModPatternCountScansFullTable(t *testing.T) {
	// The song uses only pattern 0, but an unused table entry references pattern 1,
	// which is stored in the file before the sample data.
	data := encodeTestMod(t, 2, defaultTestInstrument())
	data[testHeaderSize] = 1 // song length
	clear(data[testPatternTableOff : testPatternTableOff+2])
	data[testPatternTableOff+5] = 1
	m, err := DecodeMod(bytes.NewReader(data), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Patterns) != 2 {
		t.Errorf("patterns = %d, want 2", len(m.Patterns))
	}
	if len(m.PatternTable) != 1 {
		t.Errorf("song length = %d, want 1", len(m.PatternTable))
	}
	checkTestSample(t, m)
}

func TestDecodeModPatternTableGarbage(t *testing.T) {
	// Values above 0x7F end the scan, so later entries are ignored.
	data := encodeTestMod(t, 1, defaultTestInstrument())
	data[testPatternTableOff+1] = 0x80
	data[testPatternTableOff+2] = 5
	m, err := DecodeMod(bytes.NewReader(data), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Patterns) != 1 {
		t.Errorf("patterns = %d, want 1", len(m.Patterns))
	}
	checkTestSample(t, m)
}

func TestDecodeModClampsInstrument(t *testing.T) {
	tests := []struct {
		name                string
		repeatStart, repLen int
		wantStart, wantLen  int
	}{
		{"valid loop", 0, 4, 0, 4},
		{"loop past end", 2, 10, 2, 2},
		{"start past end", 6, 4, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := encodeTestMod(t, 1, defaultTestInstrument())
			data[testVolumeOff] = 100
			data[testRepeatStartOff+1] = byte(tt.repeatStart / 2)
			data[testRepeatLenOff+1] = byte(tt.repLen / 2)
			m, err := DecodeMod(bytes.NewReader(data), 1)
			if err != nil {
				t.Fatal(err)
			}
			got := m.Instruments[0]
			if got.Volume != 64 {
				t.Errorf("volume = %d, want 64", got.Volume)
			}
			if got.RepeatStart != tt.wantStart || got.RepeatLength != tt.wantLen {
				t.Errorf("loop = (%d, %d), want (%d, %d)", got.RepeatStart, got.RepeatLength, tt.wantStart, tt.wantLen)
			}
		})
	}
}

func TestDecodeModSoundtrackerRepeatStart(t *testing.T) {
	// 15-sample files store the repeat start in bytes and skip the data before it.
	sample := []float32{0.5, -0.5, 0.25, 0, 0.125, -0.125, 0.375, -0.25}
	data := encodeSoundtracker(t, Instrument{Volume: 64, Length: len(sample), RepeatLength: 4, Sample: sample})
	data[testRepeatStartOff+1] = 4 // bytes
	got, err := DecodeMod(bytes.NewReader(data), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Instruments) != 15 {
		t.Fatalf("instruments = %d, want 15", len(got.Instruments))
	}
	inst := got.Instruments[0]
	if inst.Length != 4 || inst.RepeatStart != 0 || inst.RepeatLength != 4 {
		t.Errorf("length, loop = %d, (%d, %d), want 4, (0, 4)", inst.Length, inst.RepeatStart, inst.RepeatLength)
	}
	want := sample[4:]
	for i := range want {
		if i >= len(inst.Sample) || inst.Sample[i] != want[i] {
			t.Fatalf("sample = %v, want %v", inst.Sample, want)
		}
	}
}

// encodeSoundtracker returns a 15-sample mod with one pattern and a sample in instrument 1.
func encodeSoundtracker(t *testing.T, inst Instrument) []byte {
	t.Helper()
	m := testMod(4, nil, nil)
	m.Instruments = []*Instrument{&inst}
	for range 14 {
		m.Instruments = append(m.Instruments, &Instrument{})
	}
	var buf bytes.Buffer
	if err := EncodeMod(&buf, m); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodeModPairedPatterns(t *testing.T) {
	// StarTrekker stores channels 1 to 4 of a pattern, then channels 5 to 8.
	for _, tag := range []string{"FLT8", "EXO8"} {
		t.Run(tag, func(t *testing.T) {
			// Four stored patterns, with their number in the first note's parameter.
			data := encodeTestMod(t, 4, defaultTestInstrument())
			copy(data[testTypeOff:], tag)
			for i := range 4 {
				data[testPatternsOff+i*testPatternSize+3] = byte(i + 1)
				data[testPatternsOff+(i+1)*testPatternSize-1] = byte(i + 0x11)
			}
			// The song plays patterns 1 and 0. The highest number is even.
			data[testHeaderSize] = 2
			clear(data[testPatternTableOff : testPatternTableOff+128])
			data[testPatternTableOff] = 2
			m, err := DecodeMod(bytes.NewReader(data), 1)
			if err != nil {
				t.Fatal(err)
			}
			if m.ChannelCount != 8 || len(m.Patterns) != 2 || !slices.Equal(m.PatternTable, []int{1, 0}) {
				t.Fatalf("%d channels, %d patterns, table %v", m.ChannelCount, len(m.Patterns), m.PatternTable)
			}
			for i, pattern := range m.Patterns {
				for _, half := range []int{0, 1} {
					if got, want := pattern[0][4*half].EffectData, 2*i+half+1; got != want {
						t.Errorf("pattern %d half %d first note = %#x, want %#x", i, half, got, want)
					}
					if got, want := pattern[63][4*half+3].EffectData, 2*i+half+0x11; got != want {
						t.Errorf("pattern %d half %d last note = %#x, want %#x", i, half, got, want)
					}
				}
			}
			checkTestSample(t, m)
		})
	}
}

func TestDecodeModTruncatedSample(t *testing.T) {
	inst := Instrument{Volume: 64, Length: 16, RepeatStart: 4, RepeatLength: 8, Sample: make([]float32, 16)}
	for i := range inst.Sample {
		inst.Sample[i] = float32(i) / 128
	}
	data := encodeTestMod(t, 1, inst)
	for _, tt := range []struct {
		name                       string
		missing                    int
		length, loopStart, loopLen int
	}{
		{"after the loop", 2, 14, 4, 8},
		{"odd size", 1, 14, 4, 8},
		{"inside the loop", 6, 10, 4, 6},
		{"before the loop", 12, 4, 0, 0},
		{"no data", 16, 0, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, ratio := range []int{1, 2} {
				m, err := DecodeMod(bytes.NewReader(data[:len(data)-tt.missing]), ratio)
				if err != nil {
					t.Fatal(err)
				}
				got := m.Instruments[0]
				if got.Length != ratio*tt.length || got.RepeatStart != ratio*tt.loopStart ||
					got.RepeatLength != ratio*tt.loopLen || len(got.Sample) != got.Length {
					t.Errorf("ratio %d: length %d (%d points), loop (%d, %d), want %d, (%d, %d)", ratio, got.Length,
						len(got.Sample), got.RepeatStart, got.RepeatLength, tt.length, tt.loopStart, tt.loopLen)
				}
				if ratio == 1 && !slices.Equal(got.Sample, inst.Sample[:tt.length]) {
					t.Errorf("sample = %v", got.Sample)
				}
				if _, err := NewPlayer(m, 44100, nil); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestDecodeModTruncatedSoundtracker(t *testing.T) {
	sample := []float32{0.5, -0.5, 0.25, 0, 0.125, -0.125, 0.375, -0.25}
	data := encodeSoundtracker(t, Instrument{Volume: 64, Length: len(sample), RepeatLength: 4, Sample: sample})
	data[testRepeatStartOff+1] = 4 // bytes, which are dropped
	for _, tt := range []struct{ missing, length int }{{2, 2}, {4, 0}, {6, 0}} {
		m, err := DecodeMod(bytes.NewReader(data[:len(data)-tt.missing]), 1)
		if err != nil {
			t.Fatal(err)
		}
		inst := m.Instruments[0]
		if inst.Length != tt.length || inst.RepeatLength != tt.length || !slices.Equal(inst.Sample, sample[4:4+tt.length]) {
			t.Errorf("missing %d: length %d, loop length %d, sample %v", tt.missing, inst.Length, inst.RepeatLength, inst.Sample)
		}
	}
}

func TestDecodeModTags(t *testing.T) {
	for tag, channels := range map[string]int{
		"M.K.": 4, "M!K!": 4, "M&K!": 4, "FEST": 4, "N.T.": 4, "NSMS": 4, "LARD": 4, "PATT": 4,
		"FLT4": 4, "EXO4": 4, "OKTA": 8, "OCTA": 8, "CD61": 6, "CD81": 8, "WARD": 8,
		"TDZ1": 1, "TDZ4": 4, "FA04": 4, "FA06": 6, "FA08": 8,
		"6CHN": 6, "28CH": 28, "12CN": 12,
	} {
		t.Run(tag, func(t *testing.T) {
			data := make([]byte, testPatternsOff)
			data[testHeaderSize] = 1
			copy(data[testTypeOff:], tag)
			if tag[:2] == "FA" {
				data = append(data, 0, 0x40, 0, 0)
			}
			pattern := make([]byte, 64*4*channels)
			pattern[3] = 0x42
			data = append(data, pattern...)
			m, err := DecodeMod(bytes.NewReader(data), 1)
			if err != nil {
				t.Fatal(err)
			}
			if m.ChannelCount != channels || len(m.Instruments) != 31 {
				t.Errorf("%d channels, %d instruments, want %d, 31", m.ChannelCount, len(m.Instruments), channels)
			}
			if got := m.Patterns[0][0][0].EffectData; got != 0x42 {
				t.Errorf("first note parameter = %#x, want 0x42", got)
			}
			if got, want := m.Format(), "MOD "+tag; got != want {
				t.Errorf("Format() = %q, want %q", got, want)
			}
		})
	}
}

func TestDecodeModNotAModule(t *testing.T) {
	const songLength = 20 + 15*30
	valid := encodeSoundtracker(t, defaultTestInstrument())
	if _, err := DecodeMod(bytes.NewReader(valid), 1); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		modify func(b []byte) []byte
	}{
		{"too short", func(b []byte) []byte { return b[:1000] }},
		{"volume", func(b []byte) []byte { b[testVolumeOff+14*30] = 65; return b }},
		{"no positions", func(b []byte) []byte { b[songLength] = 0; return b }},
		{"too many positions", func(b []byte) []byte { b[songLength] = 129; return b }},
		{"pattern number", func(b []byte) []byte { b[songLength+2+127] = 0x80; return b }},
		{"zeros", func(b []byte) []byte { clear(b); return b }},
		{"text", func([]byte) []byte { return bytes.Repeat([]byte("The quick brown fox. "), 200) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecodeMod(bytes.NewReader(tt.modify(bytes.Clone(valid))), 1)
			if !errors.Is(err, ErrInvalidFormat) {
				t.Errorf("error %v, want ErrInvalidFormat", err)
			}
		})
	}
}
