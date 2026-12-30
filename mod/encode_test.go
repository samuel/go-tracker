package mod

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"
)

// roundTripMod returns a valid mod with every header field and note field in use.
func roundTripMod(channels, nInstruments int, tag string) *Mod {
	m := testMod(channels, nil, make([][][]Note, 3)...)
	m.Type = tag
	m.Name = "round trip"
	m.RestartPosition = 127
	m.PatternTable = []int{0, 2, 1, 2}
	for i := range nInstruments {
		inst := &Instrument{Name: "inst", Finetune: i%16 - 8, Volume: i % 65, Upsampling: 1}
		if i == 0 {
			inst.Name = strings.Repeat("x", 22)
			inst.Length = 256
			inst.Sample = make([]float32, 256)
			for j := range inst.Sample {
				inst.Sample[j] = float32(j-128) / 128
			}
			inst.RepeatStart = 64
			inst.RepeatLength = 128
			if nInstruments == 15 {
				inst.RepeatStart = 0
			}
		}
		m.Instruments = append(m.Instruments, inst)
	}
	for p, pat := range m.Patterns {
		for r, row := range pat {
			for c := range row {
				row[c] = Note{Instrument: (p + r + c) % 256, Period: (r * 67) % 4096, EffectCmd: c % 16, EffectData: (r * 5) % 256}
			}
		}
	}
	return m
}

func TestEncodeModRoundTrip(t *testing.T) {
	tests := []struct {
		name        string
		channels    int
		instruments int
		tag         string
	}{
		{"M.K.", 4, 31, "M.K."},
		{"8CHN", 8, 31, "8CHN"},
		{"32CH", 32, 31, "32CH"},
		{"FLT4", 4, 31, "FLT4"},
		{"FLT8", 8, 31, "FLT8"},
		{"EXO8", 8, 31, "EXO8"},
		{"FA06", 6, 31, "FA06"},
		{"Soundtracker", 4, 15, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := roundTripMod(tt.channels, tt.instruments, tt.tag)
			var buf bytes.Buffer
			if err := EncodeMod(&buf, m); err != nil {
				t.Fatal(err)
			}
			got, err := DecodeMod(bytes.NewReader(buf.Bytes()), 1)
			if err != nil {
				t.Fatal(err)
			}
			if tt.instruments == 15 {
				// The tag offset holds pattern data.
				got.Type = ""
			}
			if !reflect.DeepEqual(got, m) {
				t.Errorf("decoded mod differs:\ngot  %+v\nwant %+v", got, m)
			}
			var buf2 bytes.Buffer
			if err := EncodeMod(&buf2, got); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf.Bytes(), buf2.Bytes()) {
				t.Error("re-encoding changed the file")
			}
		})
	}
}

func TestEncodeModKeepsUnusedPatterns(t *testing.T) {
	for _, tt := range []struct {
		channels int
		tag      string
	}{{4, "M.K."}, {8, "FLT8"}} {
		t.Run(tt.tag, func(t *testing.T) {
			m := roundTripMod(tt.channels, 31, tt.tag)
			m.PatternTable = []int{1}
			var buf bytes.Buffer
			if err := EncodeMod(&buf, m); err != nil {
				t.Fatal(err)
			}
			got, err := DecodeMod(bytes.NewReader(buf.Bytes()), 1)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, m) {
				t.Errorf("decoded mod differs: %d patterns, table %v", len(got.Patterns), got.PatternTable)
			}
		})
	}
}

func TestEncodeModScalesLoudSamples(t *testing.T) {
	m := roundTripMod(4, 31, "M.K.")
	inst := m.Instruments[0]
	for i := range inst.Sample {
		inst.Sample[i] = float32(i-128) / 64 // -2 to 2
	}
	var buf bytes.Buffer
	if err := EncodeMod(&buf, m); err != nil {
		t.Fatal(err)
	}
	got, err := DecodeMod(bytes.NewReader(buf.Bytes()), 1)
	if err != nil {
		t.Fatal(err)
	}
	// Halved to fit, within rounding.
	for i, v := range got.Instruments[0].Sample {
		if want := inst.Sample[i] / 2; math.Abs(float64(v-want)) > 1.0/128 {
			t.Fatalf("sample[%d] = %v, want %v", i, v, want)
		}
	}
}

func TestEncodeModInvalid(t *testing.T) {
	tests := []struct {
		name   string
		modify func(m *Mod)
	}{
		{"instrument count", func(m *Mod) { m.Instruments = m.Instruments[:30] }},
		{"unknown tag", func(m *Mod) { m.Type = "ABCD" }},
		{"short tag", func(m *Mod) { m.Type = "M.K" }},
		{"tag channel mismatch", func(m *Mod) { m.Type = "6CHN" }},
		{"zero channels", func(m *Mod) { m.ChannelCount = 0 }},
		{"upsampled", func(m *Mod) { m.Upsampling = 2 }},
		{"long name", func(m *Mod) { m.Name = strings.Repeat("x", 21) }},
		{"restart position", func(m *Mod) { m.RestartPosition = 256 }},
		{"empty table", func(m *Mod) { m.PatternTable = nil }},
		{"long table", func(m *Mod) { m.PatternTable = make([]int, 129) }},
		{"table value", func(m *Mod) { m.PatternTable[0] = 128 }},
		{"negative table value", func(m *Mod) { m.PatternTable[0] = -1 }},
		{"unreferenced pattern with full table", func(m *Mod) { m.PatternTable = make([]int, 128) }},
		{"missing pattern", func(m *Mod) { m.PatternTable[0] = 3 }},
		{"short pattern", func(m *Mod) { m.Patterns[1] = m.Patterns[1][:63] }},
		{"short row", func(m *Mod) { m.Patterns[1][5] = m.Patterns[1][5][:3] }},
		{"note instrument", func(m *Mod) { m.Patterns[0][0][0].Instrument = 256 }},
		{"note period", func(m *Mod) { m.Patterns[0][0][0].Period = 4096 }},
		{"note effect", func(m *Mod) { m.Patterns[0][0][0].EffectCmd = 16 }},
		{"note effect data", func(m *Mod) { m.Patterns[0][0][0].EffectData = -1 }},
		{"instrument name", func(m *Mod) { m.Instruments[3].Name = strings.Repeat("x", 23) }},
		{"odd length", func(m *Mod) { m.Instruments[0].Length = 255; m.Instruments[0].Sample = m.Instruments[0].Sample[:255] }},
		{"length mismatch", func(m *Mod) { m.Instruments[0].Length = 254 }},
		{"too long", func(m *Mod) {
			m.Instruments[0].Length = 1 << 17
			m.Instruments[0].Sample = make([]float32, 1<<17)
		}},
		{"finetune", func(m *Mod) { m.Instruments[0].Finetune = 8 }},
		{"volume", func(m *Mod) { m.Instruments[0].Volume = 65 }},
		{"odd repeat start", func(m *Mod) { m.Instruments[0].RepeatStart = 63 }},
		{"loop past end", func(m *Mod) { m.Instruments[0].RepeatLength = 256 }},
		{"repeat start without loop", func(m *Mod) { m.Instruments[0].RepeatLength = 0 }},
		{"NaN sample", func(m *Mod) { m.Instruments[0].Sample[3] = float32(math.NaN()) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := roundTripMod(4, 31, "M.K.")
			tt.modify(m)
			var buf bytes.Buffer
			if err := EncodeMod(&buf, m); err == nil {
				t.Fatal("expected error")
			}
			if buf.Len() != 0 {
				t.Errorf("wrote %d bytes before failing", buf.Len())
			}
		})
	}

	t.Run("FLT8 pattern above 63", func(t *testing.T) {
		m := roundTripMod(8, 31, "FLT8")
		for len(m.Patterns) < 65 {
			m.Patterns = append(m.Patterns, m.Patterns[0])
		}
		m.PatternTable[0] = 64
		if err := EncodeMod(&bytes.Buffer{}, m); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("soundtracker repeat start", func(t *testing.T) {
		m := roundTripMod(4, 15, "")
		m.Instruments[0].RepeatStart = 64
		if err := EncodeMod(&bytes.Buffer{}, m); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("soundtracker pattern data reads as a tag", func(t *testing.T) {
		m := roundTripMod(4, 15, "")
		// "M.K." as a note: instrument 0x44, period 0xD2E, effect 0xB, data 0x2E.
		m.Patterns[0][30][0] = Note{Instrument: 0x44, Period: 0xD2E, EffectCmd: 0xB, EffectData: 0x2E}
		if err := EncodeMod(&bytes.Buffer{}, m); err == nil {
			t.Fatal("expected error")
		}
	})
}
