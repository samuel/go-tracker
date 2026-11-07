package mod

import (
	"bytes"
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
		"sample data":   len(data) - 1,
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
	m := testMod(4, nil, nil)
	m.Instruments = []*Instrument{{Volume: 64, Length: len(sample), RepeatLength: 4, Sample: sample}}
	for range 14 {
		m.Instruments = append(m.Instruments, &Instrument{})
	}
	var buf bytes.Buffer
	if err := EncodeMod(&buf, m); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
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
