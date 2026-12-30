package xm

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

func decodeBytes(t *testing.T, b []byte, oversample int) *Module {
	t.Helper()
	m, err := Decode(bytes.NewReader(b), oversample)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDecode(t *testing.T) {
	f := newTestFile()
	f.orders = []byte{1, 0, 2}
	f.restart = 1
	f.speed, f.tempo = 3, 140
	f.patterns = []testPattern{
		{rows: 2, extra: 5, data: []byte{
			49, 1, 0x20, 0xA, 0x0F, // all fields
			0x80, // empty
			0x83, NoteOff, 2,
			0x98, 0xE, 0x91,
		}},
		{rows: 100},
		{rows: 1, data: []byte{0x81, 200, 0x84, 0xC5}},
	}
	f.instruments = []testInstrument{
		{name: "first", noteMap: []byte{0, 1}, fadeout: 512, points: [][2]int{{0, 64}, {10, 32}}, flags: EnvelopeEnabled, samples: []testSample{
			{volume: 40, finetune: -16, relative: 12, pan: 200, data: []byte{64, 0, 0x80}},
			{volume: 99, flags: sample16Bit | sampleForward, loopStart: 2, loopLength: 100, data: []byte{0, 0x40, 0, 0x80, 0, 0}},
		}},
		{name: "empty", size: 29},
		{name: "ping-pong", size: 300, samples: []testSample{
			{flags: samplePingPong | sampleForward, loopStart: 1, loopLength: 2, data: []byte{32, 32, 32, 0}},
		}},
	}
	m := decodeBytes(t, f.encode(), 1)
	if m.Name != "title" || m.Tracker != "tracker" || m.Restart != 1 || m.InitialSpeed != 3 || m.InitialTempo != 140 ||
		!m.LinearPeriods || m.ChannelCount != 2 || !slices.Equal(m.Orders, []int{1, 0, 2}) {
		t.Errorf("wrong header: %+v", m)
	}
	want := [][]Note{
		{{Note: 49, Instrument: 1, Volume: 0x20, Effect: 0xA, Param: 0x0F}, {}},
		{{Note: NoteOff, Instrument: 2}, {Effect: 0xE, Param: 0x91}},
	}
	if len(m.Patterns[0]) != 2 || !slices.Equal(m.Patterns[0][0], want[0]) || !slices.Equal(m.Patterns[0][1], want[1]) {
		t.Errorf("pattern 0 is %v, want %v", m.Patterns[0], want)
	}
	if n := len(m.Patterns[1]); n != defaultRows {
		t.Errorf("the empty pattern has %d rows, want %d", n, defaultRows)
	}
	// Notes above key off are dropped.
	if row := m.Patterns[2][0]; row[0] != (Note{}) || row[1] != (Note{Volume: 0xC5}) {
		t.Errorf("pattern 2 has %v", row)
	}
	if got := m.EffectsUsed(); !slices.Equal(got, []string{"A", "E9", "vP"}) {
		t.Errorf("effects %q", got)
	}
	if got := m.InstrumentNames(); !slices.Equal(got, []string{"first", "empty", "ping-pong"}) {
		t.Errorf("instrument names %q", got)
	}

	inst := m.Instruments[0]
	if inst.Fadeout != 512 || inst.NoteMap[1] != 1 || inst.VolumeEnvelope.Count != 2 ||
		inst.VolumeEnvelope.Points[1] != (EnvelopePoint{Tick: 10, Value: 32}) {
		t.Errorf("wrong instrument: %+v", inst)
	}
	s := inst.Samples[0]
	if s.Volume != 40 || s.Finetune != -16 || s.RelativeNote != 12 || s.Pan != 200 || s.Loop ||
		!slices.Equal(s.Data.Left, []float32{0.5, 0.5, -0.5}) {
		t.Errorf("wrong sample: %+v", s)
	}
	s = inst.Samples[1]
	if s.Volume != maxVolume || !s.Loop || s.LoopStart != 1 || s.LoopEnd != 3 ||
		!slices.Equal(s.Data.Left, []float32{0.5, -0.5, -0.5}) {
		t.Errorf("wrong 16-bit sample: %+v", s)
	}
	s = m.Instruments[2].Samples[0]
	if !s.PingPong || s.LoopStart != 1 || s.LoopEnd != 5 || s.offsetEnd() != 3 ||
		!slices.Equal(s.Data.Left, []float32{0.25, 0.5, 0.75, 0.75, 0.5}) {
		t.Errorf("wrong ping-pong sample: %+v", s)
	}
	s = decodeBytes(t, f.encode(), 2).Instruments[2].Samples[0]
	if s.LoopStart != 2 || s.LoopEnd != 10 || s.offsetEnd() != 6 || len(s.LoopData.Left) < 10 {
		t.Errorf("wrong oversampled sample: %+v", s)
	}
}

func TestDecodeStereo(t *testing.T) {
	f := newTestFile()
	f.instruments = []testInstrument{{samples: []testSample{
		{flags: sampleStereo | sampleForward, loopStart: 2, loopLength: 2, data: []byte{64, 0, 0xC0, 0}},
	}}}
	s := decodeBytes(t, f.encode(), 1).Instruments[0].Samples[0]
	if s.Length != 2 || s.LoopStart != 1 || s.LoopEnd != 2 || !slices.Equal(s.Data.Left, []float32{0.5, 0.5}) ||
		!slices.Equal(s.Data.Right, []float32{-0.5, -0.5}) {
		t.Errorf("wrong sample: %+v", s)
	}
}

// Every way to cut off a file decodes to a module that plays.
func TestDecodeTruncated(t *testing.T) {
	f := newTestFile()
	f.patterns = []testPattern{{rows: 4, data: []byte{49, 1, 0x20, 1, 1, 0x80, 0x81, 50}}}
	f.instruments = []testInstrument{{samples: []testSample{
		{volume: 64, data: make([]byte, 20)}, {volume: 64, flags: sampleStereo | sample16Bit, data: make([]byte, 20)},
	}}}
	b := f.encode()
	for n := range len(b) {
		m, err := Decode(bytes.NewReader(b[:n]), 2)
		if n < headerSizeAt+headerFields {
			if !errors.Is(err, ErrInvalidFormat) {
				t.Fatalf("%d bytes: error %v, want ErrInvalidFormat", n, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
		if len(m.Patterns) != 1 || len(m.Instruments) != 1 {
			t.Fatalf("%d bytes: %d patterns, %d instruments", n, len(m.Patterns), len(m.Instruments))
		}
		if _, err := NewPlayer(m, 8000, nil); err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
	}
	// The part of a sample that is there plays.
	m := decodeBytes(t, b[:len(b)-30], 1)
	if n := m.Instruments[0].Samples[0].Length; n != 10 {
		t.Errorf("sample length %d, want 10", n)
	}
}

func TestDecodeInvalid(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(*testFile)
		want   error
	}{
		"version":     {func(f *testFile) { f.version = 0x0103 }, ErrUnsupportedVersion},
		"no channels": {func(f *testFile) { f.channels = 0 }, ErrInvalidFormat},
		"channels":    {func(f *testFile) { f.channels = 200 }, ErrInvalidFormat},
		"patterns":    {func(f *testFile) { f.patterns = make([]testPattern, 257) }, ErrInvalidFormat},
	} {
		f := newTestFile()
		tt.change(f)
		if _, err := Decode(bytes.NewReader(f.encode()), 1); !errors.Is(err, tt.want) {
			t.Errorf("%s: error %v, want %v", name, err, tt.want)
		}
	}
	if _, err := Decode(bytes.NewReader(newTestFile().encode()), 3); err == nil {
		t.Error("oversample ratio 3 is accepted")
	}
}

func TestNoteString(t *testing.T) {
	for want, n := range map[string]Note{
		"... .. .. ...": {},
		"C-4 01 40 A0F": {Note: 49, Instrument: 1, Volume: 0x50, Effect: 0xA, Param: 0xF},
		"=== .. P8 K03": {Note: NoteOff, Volume: 0xC8, Effect: fxKeyOff, Param: 3},
	} {
		if got := n.String(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
