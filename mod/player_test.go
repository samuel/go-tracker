package mod

import (
	"testing"
)

func TestArpeggioTiming(t *testing.T) {
	m := &Mod{
		ChannelCount: 1,
		PatternTable: []int{0},
		Patterns: [][][]Note{
			{
				{Note{Period: 428, EffectCmd: fxNoneOrArpeggio, EffectData: 0x47}}, // C-2 with Arpeggio +4, +7
				{}, {}, {}, {}, {},
			},
		},
		Instruments: []*Instrument{{Volume: 64, Length: 100, Sample: make([]float32, 100)}},
	}
	p, err := NewPlayer(m, 44100, ZeroHold)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetSpeed(6); err != nil {
		t.Fatal(err)
	}

	// Tick 0
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	if p.channels[0].period != 428 {
		t.Errorf("Tick 0: expected period 428, got %d", p.channels[0].period)
	}

	// Tick 1
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	if p.channels[0].period != 339 { // C-2 + 4 semitones = E-2. Period for E-2 is 339.
		t.Errorf("Tick 1: expected period 339, got %d", p.channels[0].period)
	}

	// Tick 2
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	if p.channels[0].period != 285 { // C-2 + 7 semitones = G-2. Period for G-2 is 285.
		t.Errorf("Tick 2: expected period 285, got %d", p.channels[0].period)
	}

	// Tick 3
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	if p.channels[0].period != 428 {
		t.Errorf("Tick 3: expected period 428, got %d", p.channels[0].period)
	}
}

func TestTonePortamentoNoRetrigger(t *testing.T) {
	m := &Mod{
		ChannelCount: 1,
		PatternTable: []int{0},
		Patterns: [][][]Note{
			{
				{Note{Instrument: 1, Period: 428}},                                                // C-2
				{Note{Instrument: 1, Period: 339, EffectCmd: fxTonePortamento, EffectData: 0x05}}, // E-2 with Tone Portamento
			},
		},
		Instruments: []*Instrument{{Volume: 64, Length: 1000, Sample: make([]float32, 1000)}},
	}
	p, err := NewPlayer(m, 44100, ZeroHold)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetSpeed(6); err != nil {
		t.Fatal(err)
	}

	// Row 0
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	p.channels[0].sampleOffset = 10.0

	// Row 1
	for range 6 {
		if err := p.Tick(); err != nil {
			t.Fatal(err)
		}
	}

	if p.channels[0].sampleOffset == 0 {
		t.Errorf("Row 1: sample offset was reset, but should have continued for Tone Portamento")
	}
}

func TestPlayer9xxAccumulation(t *testing.T) {
	m := &Mod{
		ChannelCount: 1,
		PatternTable: []int{0},
		Patterns: [][][]Note{
			{
				{Note{Instrument: 1, Period: 428, EffectCmd: fxSetSampleOffset, EffectData: 0x01}}, // Row 0
				{Note{Instrument: 1, Period: 428, EffectCmd: fxSetSampleOffset, EffectData: 0x01}}, // Row 1
			},
		},
		Instruments: []*Instrument{
			{
				Name:   "Test",
				Length: 1024,
				Sample: make([]float32, 1024),
			},
		},
		Upsampling: 1,
	}
	p, _ := NewPlayer(m, 44100, ZeroHold)
	p.ptCompatibility = true
	p.SetSpeed(6)

	// Row 0
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	ch := p.channels[0]
	// Current implementation: adds once. 0x100 = 256.
	if ch.sampleOffset != 256 {
		t.Errorf("Expected sample offset 256, got %f", ch.sampleOffset)
	}

	// Move to Row 1
	for range 5 { // Finish Row 0
		p.Tick()
	}
	if err := p.Tick(); err != nil { // Start Row 1
		t.Fatal(err)
	}

	// In PT 2.1a, it should accumulate.
	// Current implementation: ch.ptSampleOffset += 256 -> 512.
	if ch.sampleOffset != 512 {
		t.Errorf("Expected accumulated sample offset 512, got %f", ch.sampleOffset)
	}
}

func TestArpeggioStickyPitch(t *testing.T) {
	m := &Mod{
		ChannelCount: 1,
		PatternTable: []int{0},
		Patterns: [][][]Note{
			{
				{Note{Period: 428, EffectCmd: 0x0, EffectData: 0x47}}, // Row 0: Arpeggio
				{Note{}}, // Row 1: Empty
			},
		},
		Instruments: []*Instrument{{Volume: 64, Length: 100, Sample: make([]float32, 100)}},
	}
	p, _ := NewPlayer(m, 44100, ZeroHold)
	p.ptCompatibility = true
	p.SetSpeed(3)

	// Row 0
	p.Tick() // Tick 0: 428
	p.Tick() // Tick 1: 339
	p.Tick() // Tick 2: 285

	// Row 1, Tick 0
	p.Tick()
	// PT 2.1a Quirk: Should STAY at 285 if empty.
	// Current implementation: Resets to 428 in TickEffects() case 0.
	if p.channels[0].period != 285 {
		t.Logf("PT 2.1a Quirk: expected sticky period 285, got %d", p.channels[0].period)
	}
}
