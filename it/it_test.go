package it

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"reflect"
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
	f.orders = []byte{0, OrderSkip, 1, OrderEnd, OrderEnd}
	f.samples = []testSample{{
		flags: sampleHasData | sampleLoop | sampleSustainLoop | samplePingPongSustain, convert: convertSigned,
		length: 4, loopStart: 1, loopEnd: 3, susStart: 0, susEnd: 4, volume: 50, global: 40, pan: 0x80 | 10,
		data: []byte{0, 64, 0x80, 32}, vibrato: [4]byte{1, 2, 3, 2},
	}}
	f.patterns = []testPattern{{rows: 4, data: []byte{
		// Channel 1: every value, then the last ones again. Channel 3: a note, then the last one again.
		0x81, 0x0F, 60, 1, 32, 4, 0x81, 0,
		0x81, 0xF0, 0x83, 0x01, NoteCut, 0,
		0x01, 0x83, 0x10, 0,
	}}, {rows: 200}}
	m := decodeBytes(t, f.encode(), 1)
	if m.Format() != "IT" || m.Title() != "title" || m.Channels() != 3 || m.PatternCount() != 2 {
		t.Errorf("format %q, title %q, %d channels, %d patterns", m.Format(), m.Title(), m.Channels(), m.PatternCount())
	}
	if want := []int{0, OrderSkip, 1}; !slices.Equal(m.Orders, want) {
		t.Errorf("orders %v, want %v", m.Orders, want)
	}
	if want := (Channel{Pan: PanSurround, Volume: 64, Muted: true}); m.ChannelSettings[1] != want {
		t.Errorf("channel 2 is %+v, want %+v", m.ChannelSettings[1], want)
	}
	note := Note{Note: 61, Instrument: 1, HasVolume: true, Volume: 32, Command: 4, Param: 0x81}
	for _, tt := range []struct {
		row, channel int
		want         Note
	}{
		{0, 0, note}, {1, 0, note}, {2, 0, note}, {1, 2, Note{Note: NoteCut}}, {2, 2, Note{Note: NoteCut}}, {3, 0, Note{}},
	} {
		if got := m.Patterns[0][tt.row][tt.channel]; got != tt.want {
			t.Errorf("row %d channel %d: %+v, want %+v", tt.row, tt.channel, got, tt.want)
		}
	}
	// A pattern without data has 64 rows.
	if got := len(m.Patterns[1]); got != defaultRows {
		t.Errorf("%d rows in the empty pattern", got)
	}
	s := m.Samples[0]
	if want := []float32{0, 0.5, -1, 0.25}; !slices.Equal(s.Data.Left, want) {
		t.Errorf("sample data %v, want %v", s.Data.Left, want)
	}
	if s.Volume != 50 || s.GlobalVolume != 40 || !s.HasPan || s.Pan != 10 || s.C5Speed != 8363 || s.VibratoRate != 3 {
		t.Errorf("sample %+v", s)
	}
	if s.Loop == nil || s.Loop.Start != 1 || s.Loop.End != 3 || s.Loop.PingPong {
		t.Errorf("loop %+v", s.Loop)
	}
	if l := s.SustainLoop; l == nil || !l.PingPong || l.PlayEnd != 7 {
		t.Errorf("sustain loop %+v", l)
	}
	if names := m.InstrumentNames(); !slices.Equal(names, []string{"sample"}) {
		t.Errorf("names %q", names)
	}
}

func TestMessage(t *testing.T) {
	for _, tt := range []struct {
		name, message string
		special       uint16
		cut           int // bytes missing at the end of the file
		want          []string
	}{
		{"none", "", 0, 0, nil},
		{"empty", "\x00", specialMessage, 0, nil},
		{"without the flag", "text\x00", 0, 0, nil},
		{"lines", "\r  one\r\rtwo \r\r\x00rest", specialMessage, 0, []string{"", "  one", "", "two"}},
		{"other line endings", "one\r\ntwo\nthree", specialMessage, 0, []string{"one", "two", "three"}},
		{"characters", "\x84\x1b[1m\t\xf9", specialMessage, 0, []string{"ä [1m ∙"}},
		{"cut off", "one\rtwo\rthree", specialMessage, 3, []string{"one", "two", "th"}},
		{"outside the file", "text", specialMessage, 5, nil},
	} {
		f := newTestFile()
		f.message, f.special = tt.message, tt.special
		b := f.encode()
		m := decodeBytes(t, b[:len(b)-tt.cut], 1)
		if got := m.MessageLines(); !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestDecodeSampleFormats(t *testing.T) {
	for _, tt := range []struct {
		name           string
		flags, convert byte
		data           []byte
		left, right    []float32
	}{
		{"signed 8", 0, convertSigned, []byte{0x40, 0xC0}, []float32{0.5, -0.5}, nil},
		{"unsigned 8", 0, 0, []byte{0xC0, 0x40}, []float32{0.5, -0.5}, nil},
		{"signed 16", sample16Bit, convertSigned, []byte{0, 0x40, 0, 0xC0}, []float32{0.5, -0.5}, nil},
		{"unsigned 16", sample16Bit, 0, []byte{0, 0xC0, 0, 0x40}, []float32{0.5, -0.5}, nil},
		{"stereo", sampleStereo, convertSigned, []byte{0x40, 0xC0, 0x20, 0xE0}, []float32{0.5, -0.5}, []float32{0.25, -0.25}},
	} {
		f := newTestFile()
		f.samples = []testSample{{flags: sampleHasData | tt.flags, convert: tt.convert, length: 2, data: tt.data}}
		s := decodeBytes(t, f.encode(), 1).Samples[0]
		if !slices.Equal(s.Data.Left, tt.left) || !slices.Equal(s.Data.Right, tt.right) || s.Length != 2 {
			t.Errorf("%s: %v, want %v and %v", tt.name, s.Data, tt.left, tt.right)
		}
	}
}

func TestCompression(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, width := range []int{8, 16} {
		for _, delta := range []bool{false, true} {
			// More than one block, with steps of every size and all numbers of bits.
			points := make([]int, blockSize+5000)
			limit := 1 << (width - 1)
			for i := 1; i < len(points); i++ {
				step := 1 << r.IntN(width)
				points[i] = max(-limit, min(limit-1, points[i-1]+r.IntN(2*step+1)-step))
			}
			sizes := r.Perm(width + 1)
			for i := range sizes {
				sizes[i]++
			}
			b := compress(points, width, delta, sizes)
			b = append(b, compress(points, width, delta, sizes[:1])...)
			f := newTestFile()
			s := testSample{flags: sampleHasData | sampleCompressed | sampleStereo, length: uint32(len(points)), data: b}
			if width == 16 {
				s.flags |= sample16Bit
			}
			if delta {
				s.convert = convertDelta
			}
			f.samples = []testSample{s}
			got := decodeBytes(t, f.encode(), 1).Samples[0].Data
			for side, data := range [][]float32{got.Left, got.Right} {
				if len(data) != len(points) {
					t.Fatalf("width %d delta %v: %d points on side %d, want %d", width, delta, len(data), side, len(points))
				}
				for i, v := range data {
					if want := float32(points[i]) / float32(limit); v != want {
						t.Fatalf("width %d delta %v side %d: point %d is %v, want %v", width, delta, side, i, v, want)
					}
				}
			}
		}
	}
}

func FuzzDecompress(f *testing.F) {
	points := []int{0, 1, 5, -20, 100, -100, 3, 3, 2}
	f.Add(compress(points, 8, false, []int{1, 7, 9, 4}), uint16(9), false, false, false)
	f.Add(compress(points, 16, true, []int{1, 17, 9, 4}), uint16(9), true, false, true)
	f.Add([]byte{255, 255, 0, 0, 0}, uint16(60000), true, true, true)
	f.Fuzz(func(t *testing.T, b []byte, length uint16, bits16, stereo, delta bool) {
		s := decompressSample(b, int(length), bits16, stereo, delta)
		if len(s.Left) > int(length) || s.Right != nil && len(s.Right) != len(s.Left) {
			t.Fatalf("%d and %d points, want up to %d", len(s.Left), len(s.Right), length)
		}
		for _, v := range slices.Concat(s.Left, s.Right) {
			if v < -1 || v >= 1 {
				t.Fatalf("point %v is out of range", v)
			}
		}
	})
}

func TestDecodeInstrument(t *testing.T) {
	inst := make([]byte, instrumentSize)
	copy(inst, "IMPI")
	inst[17], inst[18], inst[19] = 2, 1, 1
	binary.LittleEndian.PutUint16(inst[20:], 256)
	inst[24], inst[25] = 100, 0x80|32
	copy(inst[32:], "name")
	inst[58], inst[59] = 0x80|64, 5
	inst[64+2*60], inst[64+2*60+1] = 48, 3
	copy(inst[304:], []byte{EnvelopeEnabled | EnvelopeLoop, 2, 0, 1, 30, 0, 64, 0, 0, 10, 100, 0})
	f := newTestFile()
	f.flags |= FlagInstruments
	f.instruments = [][]byte{inst}
	m := decodeBytes(t, f.encode(), 1)
	got := m.Instruments[0]
	if got.NewNote != NewNoteOff || got.Check != DuplicateNote || got.Action != DuplicateOff || got.Fadeout != 256 ||
		got.GlobalVolume != 100 || got.HasPan || !got.HasCutoff || got.Cutoff != 64 || got.HasResonance {
		t.Errorf("instrument %+v", got)
	}
	if want := (MappedNote{Note: 48, Sample: 3}); got.NoteMap[60] != want {
		t.Errorf("note map has %+v, want %+v", got.NoteMap[60], want)
	}
	e := got.VolumeEnvelope
	if e.Count != 2 || e.Points[0].Value != 64 || e.Points[1] != (EnvelopePoint{Tick: 100, Value: 10}) {
		t.Errorf("envelope %+v", e)
	}
	if names := m.InstrumentNames(); !slices.Equal(names, []string{"name"}) {
		t.Errorf("names %q", names)
	}

	// The layout before version 2.00.
	old := make([]byte, instrumentSize)
	old[17], old[26], old[27] = EnvelopeEnabled, 3, 1
	binary.LittleEndian.PutUint16(old[24:], 32)
	copy(old[504:], []byte{0, 64, 20, 0, 0xFF, 0xFF})
	f.version, f.instruments = 0x100, [][]byte{old}
	got = decodeBytes(t, f.encode(), 1).Instruments[0]
	if got.NewNote != NewNoteFade || got.Check != DuplicateNote || got.Fadeout != 64 || got.GlobalVolume != 128 ||
		got.VolumeEnvelope.Count != 2 || got.VolumeEnvelope.Points[1] != (EnvelopePoint{Tick: 20}) {
		t.Errorf("old instrument %+v", got)
	}
}

func TestDecodeMacros(t *testing.T) {
	f := newTestFile()
	f.special = specialMacros | specialEditHistory
	f.extra = make([]byte, 2+8+len(Macros{}))
	f.extra[0] = 1
	copy(f.extra[10:], "F0F000z")
	if m := decodeBytes(t, f.encode(), 1); string(m.Macros[:7]) != "F0F000z" {
		t.Errorf("macros start with %q", m.Macros[:7])
	}
	f.special = 0
	if m := decodeBytes(t, f.encode(), 1); m.Macros != defaultMacros {
		t.Error("a file without macros doesn't have the default ones")
	}
}

func TestDecodeTruncated(t *testing.T) {
	f := newTestFile()
	f.flags |= FlagInstruments
	f.instruments = [][]byte{make([]byte, instrumentSize)}
	f.samples = []testSample{{flags: sampleHasData | sampleLoop, loopEnd: 1000, length: 1000, data: make([]byte, 1000)}}
	f.patterns = []testPattern{{rows: 2, data: []byte{0x81, 1, 60, 0, 0}}}
	b := f.encode()
	for n := range b {
		m, err := Decode(bytes.NewReader(b[:n]), 1)
		if n < headerSize {
			if !errors.Is(err, ErrInvalidFormat) {
				t.Fatalf("%d bytes: error %v, want ErrInvalidFormat", n, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
		if _, err := NewPlayer(m, 8000, nil); err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
	}
}

func TestDecodeInvalid(t *testing.T) {
	b := newTestFile().encode()
	binary.LittleEndian.PutUint16(b[0x24:], 5000)
	for name, data := range map[string][]byte{"signature": make([]byte, 1000), "samples": b} {
		if _, err := Decode(bytes.NewReader(data), 1); !errors.Is(err, ErrInvalidFormat) {
			t.Errorf("%s: error %v, want ErrInvalidFormat", name, err)
		}
	}
	if _, err := Decode(bytes.NewReader(nil), 3); err == nil {
		t.Error("oversample 3: no error")
	}
}

func TestEffectsUsed(t *testing.T) {
	m := testModule([][]Note{{
		{Command: cmdSpecial, Param: 0xB2}, {Command: cmdSpeed, Param: 3}, {HasVolume: true, Volume: volPorta + 2},
		{HasVolume: true, Volume: 64},
	}})
	if got, want := m.EffectsUsed(), []string{"A", "SB", "vg"}; !reflect.DeepEqual(got, want) {
		t.Errorf("effects %q, want %q", got, want)
	}
}
