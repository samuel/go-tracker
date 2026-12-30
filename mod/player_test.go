package mod

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/samuel/gomod/mixer"
)

// testMod builds a mod with one 64-row pattern per entry in patterns, played in order.
// Each pattern lists its leading rows; the remaining rows are empty.
func testMod(channels int, instruments []*Instrument, patterns ...[][]Note) *Mod {
	m := &Mod{
		ChannelCount: channels,
		Instruments:  instruments,
		Upsampling:   1,
	}
	for i, rows := range patterns {
		pat := make([][]Note, rowsPerPattern)
		for r := range pat {
			pat[r] = make([]Note, channels)
			if r < len(rows) {
				copy(pat[r], rows[r])
			}
		}
		m.Patterns = append(m.Patterns, pat)
		m.PatternTable = append(m.PatternTable, i)
	}
	return m
}

func testInstrument() *Instrument {
	return &Instrument{Volume: 64, Length: 100, Sample: make([]float32, 100)}
}

func newTestPlayer(t *testing.T, m *Mod, opts *mixer.PlayerOptions) *Player {
	t.Helper()
	p, err := NewPlayer(m, 44100, opts)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// tickRows calls Tick n times and returns the (position, row) pairs started, recorded before
// effects such as jumps modify the row. It stops at the first error.
func tickRows(p *Player, n int) ([][2]int, error) {
	var rows [][2]int
	p.SetLogger(func(format string, args ...any) {
		if format == rowLogFormat {
			rows = append(rows, [2]int{args[0].(int), args[1].(int)})
		}
	})
	defer p.SetLogger(func(string, ...any) {})
	for range n {
		if err := p.Tick(); err != nil {
			return rows, err
		}
	}
	return rows, nil
}

func TestArpeggioTiming(t *testing.T) {
	m := testMod(1, []*Instrument{{Volume: 64, Length: 100, Sample: make([]float32, 100)}},
		[][]Note{
			{{Period: 428, EffectCmd: fxNoneOrArpeggio, EffectData: 0x47}}, // C-2 with Arpeggio +4, +7
		},
	)
	p, err := NewPlayer(m, 44100, &mixer.PlayerOptions{Interpolation: mixer.ZeroHold})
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
	if p.channels[0].outPeriod != 428 {
		t.Errorf("Tick 0: expected period 428, got %d", p.channels[0].outPeriod)
	}

	// Tick 1
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	if p.channels[0].outPeriod != 339 { // C-2 + 4 semitones = E-2. Period for E-2 is 339.
		t.Errorf("Tick 1: expected period 339, got %d", p.channels[0].outPeriod)
	}

	// Tick 2
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	if p.channels[0].outPeriod != 285 { // C-2 + 7 semitones = G-2. Period for G-2 is 285.
		t.Errorf("Tick 2: expected period 285, got %d", p.channels[0].outPeriod)
	}

	// Tick 3
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	if p.channels[0].outPeriod != 428 {
		t.Errorf("Tick 3: expected period 428, got %d", p.channels[0].outPeriod)
	}
}

func TestTonePortamentoNoRetrigger(t *testing.T) {
	m := testMod(1, []*Instrument{{Volume: 64, Length: 1000, Sample: make([]float32, 1000)}},
		[][]Note{
			{{Instrument: 1, Period: 428}}, // C-2
			{{Instrument: 1, Period: 339, EffectCmd: fxTonePortamento, EffectData: 0x05}}, // E-2 with Tone Portamento
		},
	)
	p, err := NewPlayer(m, 44100, &mixer.PlayerOptions{Interpolation: mixer.ZeroHold})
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
	p.channels[0].voice.SetPos(10.0)

	// Row 1
	for range 6 {
		if err := p.Tick(); err != nil {
			t.Fatal(err)
		}
	}

	if p.channels[0].voice.Pos() == 0 {
		t.Errorf("Row 1: sample offset was reset, but should have continued for Tone Portamento")
	}
}

func TestNewPlayerValidation(t *testing.T) {
	valid := func() *Mod { return testMod(1, []*Instrument{testInstrument()}, nil) }
	tests := []struct {
		name   string
		mod    func() *Mod
		rate   int
		wantOK bool
	}{
		{"valid", valid, 44100, true},
		{"nil mod", func() *Mod { return nil }, 44100, false},
		{"zero rate", valid, 0, false},
		{"negative rate", valid, -1, false},
		{"zero channels", func() *Mod { m := valid(); m.ChannelCount = 0; return m }, 44100, false},
		{"empty table", func() *Mod { m := valid(); m.PatternTable = nil; return m }, 44100, false},
		{"missing pattern", func() *Mod { m := valid(); m.PatternTable = []int{1}; return m }, 44100, false},
		{"short pattern", func() *Mod { m := valid(); m.Patterns[0] = m.Patterns[0][:10]; return m }, 44100, false},
		{"short row", func() *Mod { m := valid(); m.Patterns[0][3] = nil; return m }, 44100, false},
		{"nil instrument", func() *Mod { m := valid(); m.Instruments = append(m.Instruments, nil); return m }, 44100, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewPlayer(tt.mod(), tt.rate, nil)
			if tt.wantOK && err != nil {
				t.Fatalf("unexpected error: %v", err)
			} else if !tt.wantOK && err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestNewPlayerOptions(t *testing.T) {
	m := testMod(1, []*Instrument{testInstrument()}, nil)
	opts := &mixer.PlayerOptions{NoGainLimit: true, Loop: true}
	p := newTestPlayer(t, m, opts)
	if opts.DefaultPan != nil {
		t.Errorf("caller options modified: DefaultPan = %d", *opts.DefaultPan)
	}
	if !p.opts.NoGainLimit || !p.opts.Loop {
		t.Errorf("options not stored: %+v", p.opts)
	}
	if *p.opts.DefaultPan != defaultPan {
		t.Errorf("DefaultPan = %d, want %d", *p.opts.DefaultPan, defaultPan)
	}
}

func TestSetSpeedAndBPMValidation(t *testing.T) {
	p := newTestPlayer(t, testMod(1, []*Instrument{testInstrument()}, nil), nil)
	for _, v := range []int{0, -1} {
		if err := p.SetSpeed(v); err == nil {
			t.Errorf("SetSpeed(%d): expected error", v)
		}
		if err := p.SetBPM(v); err == nil {
			t.Errorf("SetBPM(%d): expected error", v)
		}
	}
	if p.speed != DefaultSpeed || p.bpm != DefaultBPM {
		t.Errorf("invalid values changed state: speed=%d bpm=%d", p.speed, p.bpm)
	}
}

func TestSetSpeedZeroEndsSong(t *testing.T) {
	m := testMod(1, []*Instrument{testInstrument()}, [][]Note{{}, {{EffectCmd: fxSetSpeed, EffectData: 0}}})
	p := newTestPlayer(t, m, &mixer.PlayerOptions{Loop: true})
	if err := p.SetSpeed(1); err != nil {
		t.Fatal(err)
	}
	rows, err := tickRows(p, 10)
	if !errors.Is(err, mixer.ErrEndOfSong) {
		t.Fatalf("err = %v, want mixer.ErrEndOfSong", err)
	}
	if len(rows) != 2 {
		t.Errorf("played rows %v, want 2 rows", rows)
	}
	if p.speed != 1 {
		t.Errorf("speed = %d, want 1", p.speed)
	}
}

func TestPatternBreakOutOfRange(t *testing.T) {
	for _, data := range []int{0x64, 0x70, 0xFF} {
		m := testMod(1, []*Instrument{testInstrument()},
			[][]Note{{{EffectCmd: fxPatternBreak, EffectData: data}}},
			nil,
		)
		p := newTestPlayer(t, m, nil)
		if err := p.SetSpeed(1); err != nil {
			t.Fatal(err)
		}
		rows, err := tickRows(p, 2)
		if err != nil {
			t.Fatalf("D%02X: %v", data, err)
		}
		if want := [2]int{1, 0}; rows[1] != want {
			t.Errorf("D%02X: next row = %v, want %v", data, rows[1], want)
		}
	}
}

func TestInvalidInstrumentIgnored(t *testing.T) {
	m := testMod(2, []*Instrument{testInstrument()},
		[][]Note{
			{
				{Instrument: 5, Period: 428},
				{Instrument: 9, Period: 428, EffectCmd: fxExtendedEffects, EffectData: 0xD9},
			},
			{{Instrument: 1, Period: 428}},
		},
	)
	p := newTestPlayer(t, m, nil)
	for range 2 * DefaultSpeed {
		if err := p.Tick(); err != nil {
			t.Fatal(err)
		}
	}
	if p.channels[1].instrument != nil {
		t.Error("channel 1 picked up an invalid instrument")
	}
	if p.channels[0].instrument != m.Instruments[0] {
		t.Error("channel 0 did not play the valid instrument on the second row")
	}
}

func TestSongLoopDetection(t *testing.T) {
	m := testMod(1, []*Instrument{testInstrument()},
		[][]Note{{}, {{EffectCmd: fxPositionJump, EffectData: 0}}},
	)
	p := newTestPlayer(t, m, nil)
	if err := p.SetSpeed(1); err != nil {
		t.Fatal(err)
	}
	rows, err := tickRows(p, 10)
	if !errors.Is(err, mixer.ErrEndOfSong) {
		t.Fatalf("err = %v, want mixer.ErrEndOfSong", err)
	}
	if len(rows) != 2 {
		t.Errorf("played rows %v, want 2 rows", rows)
	}
	buf := [][]float32{make([]float32, 16), make([]float32, 16)}
	if n, err := p.Process(buf); n != 0 || !errors.Is(err, mixer.ErrEndOfSong) {
		t.Errorf("Process after end = %d, %v", n, err)
	}

	p = newTestPlayer(t, m, &mixer.PlayerOptions{Loop: true})
	if err := p.SetSpeed(1); err != nil {
		t.Fatal(err)
	}
	if _, err := tickRows(p, 10); err != nil {
		t.Errorf("Loop option: unexpected error %v", err)
	}
}

func TestPatternLoopIsNotSongLoop(t *testing.T) {
	m := testMod(1, []*Instrument{testInstrument()},
		[][]Note{
			{{EffectCmd: fxExtendedEffects, EffectData: 0x60}},
			{{EffectCmd: fxExtendedEffects, EffectData: 0x62}},
			{{EffectCmd: fxPositionJump, EffectData: 0}},
		},
	)
	p := newTestPlayer(t, m, nil)
	if err := p.SetSpeed(1); err != nil {
		t.Fatal(err)
	}
	rows, err := tickRows(p, 20)
	if !errors.Is(err, mixer.ErrEndOfSong) {
		t.Fatalf("err = %v, want mixer.ErrEndOfSong", err)
	}
	var got []int
	for _, r := range rows {
		got = append(got, r[1])
	}
	want := []int{0, 1, 0, 1, 0, 1, 2}
	if len(got) != len(want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rows = %v, want %v", got, want)
		}
	}
}

func TestSeek(t *testing.T) {
	m := testMod(1, []*Instrument{testInstrument()}, nil, nil)
	p := newTestPlayer(t, m, nil)

	for _, pos := range [][2]int{{-1, 0}, {2, 0}, {0, -1}, {0, 64}} {
		if err := p.Seek(pos[0], pos[1]); err == nil {
			t.Errorf("Seek(%d, %d): expected error", pos[0], pos[1])
		}
	}

	for _, pos := range [][2]int{{1, 0}, {0, 5}, {1, 63}} {
		if err := p.Seek(pos[0], pos[1]); err != nil {
			t.Fatalf("Seek(%d, %d): %v", pos[0], pos[1], err)
		}
		if err := p.Tick(); err != nil {
			t.Fatal(err)
		}
		if got := [2]int{p.playPosition, p.playRow}; got != pos {
			t.Errorf("after Seek(%d, %d) playing %v", pos[0], pos[1], got)
		}
	}

	// Seeking after the end of the song restarts playback.
	if err := p.Seek(1, 63); err != nil {
		t.Fatal(err)
	}
	if err := p.SetSpeed(1); err != nil {
		t.Fatal(err)
	}
	if _, err := tickRows(p, 3); !errors.Is(err, mixer.ErrEndOfSong) {
		t.Fatalf("err = %v, want mixer.ErrEndOfSong", err)
	}
	if err := p.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if err := p.Tick(); err != nil {
		t.Errorf("Tick after Seek: %v", err)
	}
}

func TestProcessMismatchedBuffers(t *testing.T) {
	p := newTestPlayer(t, testMod(1, []*Instrument{testInstrument()}, nil), nil)
	if _, err := p.Process([][]float32{make([]float32, 8), make([]float32, 4)}); err == nil {
		t.Error("expected error for mismatched buffer lengths")
	}
}

// measureFrequency estimates the frequency of a periodic signal from the time between its
// first and last rising zero crossings, interpolated between samples.
func measureFrequency(samples []float32, sampleRate int) float64 {
	var first, last float64
	crossings := 0
	for i := 1; i < len(samples); i++ {
		a, b := samples[i-1], samples[i]
		if a < 0 && b >= 0 {
			t := float64(i-1) + float64(-a/(b-a))
			if crossings == 0 {
				first = t
			}
			last = t
			crossings++
		}
	}
	if crossings < 2 {
		return 0
	}
	return float64(crossings-1) * float64(sampleRate) / (last - first)
}

func TestPitchAndFinetune(t *testing.T) {
	// One cycle every 32 samples at the Amiga sample rate for middle C.
	const samplesPerCycle = 32
	sample := make([]float32, 2*samplesPerCycle)
	for i := range sample {
		sample[i] = float32(0.5 * math.Sin(2*math.Pi*float64(i)/samplesPerCycle))
	}
	// wantPeriod is the finetuned period from the ProTracker 2.1A period table.
	tests := []struct {
		period     int
		finetune   int
		wantPeriod int
	}{
		{428, 0, 428}, {428, 2, 422}, {428, 7, 407}, {428, -1, 431}, {428, -8, 453},
		{856, 0, 856}, {856, 3, 838}, {214, 0, 214}, {214, -4, 220}, {113, 5, 109},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("period %d finetune %d", tt.period, tt.finetune), func(t *testing.T) {
			inst := &Instrument{
				Volume:       64,
				Finetune:     tt.finetune,
				Length:       len(sample),
				RepeatLength: len(sample),
				Sample:       sample,
			}
			m := testMod(1, []*Instrument{inst}, [][]Note{{{Instrument: 1, Period: tt.period}}})
			const rate = 44100
			p, err := NewPlayer(m, rate, nil)
			if err != nil {
				t.Fatal(err)
			}
			out := [][]float32{make([]float32, rate), make([]float32, rate)}
			if _, err := p.Process(out); err != nil {
				t.Fatal(err)
			}
			// Skip the silent first tick and the output filter settling.
			got := measureFrequency(out[0][rate/10:], rate)
			want := float64(DefaultModSamplerate) / samplesPerCycle * float64(middleC) / float64(tt.wantPeriod)
			if math.Abs(got-want)/want > 0.001 {
				t.Errorf("frequency = %.3f Hz, want %.3f Hz (period %d)", got, want, tt.wantPeriod)
			}
		})
	}
}

func TestPatternLoopAcrossPositions(t *testing.T) {
	// The loop body breaks to position 1, which jumps back into position 0. The second
	// pass through position 1 is part of the loop, not a song loop.
	m := testMod(2, []*Instrument{testInstrument()},
		[][]Note{
			{{EffectCmd: fxExtendedEffects, EffectData: 0x60}},
			{{EffectCmd: fxPatternBreak, EffectData: 0}},
			{},
			{{EffectCmd: fxExtendedEffects, EffectData: 0x61}},
			{},
			{{EffectCmd: fxPositionJump, EffectData: 0}},
		},
		[][]Note{{{EffectCmd: fxPositionJump, EffectData: 0}, {EffectCmd: fxPatternBreak, EffectData: 2}}},
	)
	p := newTestPlayer(t, m, nil)
	if err := p.SetSpeed(1); err != nil {
		t.Fatal(err)
	}
	rows, err := tickRows(p, 30)
	if !errors.Is(err, mixer.ErrEndOfSong) {
		t.Fatalf("err = %v, want mixer.ErrEndOfSong", err)
	}
	want := [][2]int{{0, 0}, {0, 1}, {1, 0}, {0, 2}, {0, 3}, {0, 0}, {0, 1}, {1, 0}, {0, 2}, {0, 3}, {0, 4}, {0, 5}}
	if fmt.Sprint(rows) != fmt.Sprint(want) {
		t.Errorf("rows = %v, want %v", rows, want)
	}
}

func TestSongLoopAfterPatternLoop(t *testing.T) {
	// A song loop back to rows before a pattern loop must still be detected.
	m := testMod(1, []*Instrument{testInstrument()},
		[][]Note{
			{}, {},
			{{EffectCmd: fxExtendedEffects, EffectData: 0x60}},
			{{EffectCmd: fxExtendedEffects, EffectData: 0x62}},
			{{EffectCmd: fxPositionJump, EffectData: 0}},
		},
	)
	p := newTestPlayer(t, m, nil)
	if err := p.SetSpeed(1); err != nil {
		t.Fatal(err)
	}
	if _, err := tickRows(p, 100); !errors.Is(err, mixer.ErrEndOfSong) {
		t.Fatalf("err = %v, want mixer.ErrEndOfSong", err)
	}
}

func TestSongLoopAfterLeavingPatternLoop(t *testing.T) {
	loop := Note{EffectCmd: fxExtendedEffects, EffectData: 0x62}
	jump := func(pos int) Note { return Note{EffectCmd: fxPositionJump, EffectData: pos} }
	for _, tt := range []struct {
		name     string
		patterns [][][]Note
		want     [][2]int
	}{
		{
			// The unfinished loop's row is never played again.
			name: "loop row not in the song loop",
			patterns: [][][]Note{
				{{loop, {EffectCmd: fxPatternBreak}}},
				{{}, {jump(1)}},
			},
			want: [][2]int{{0, 0}, {1, 0}, {1, 1}},
		},
		{
			// Each pass counts the unfinished loop down until it ends.
			name: "loop row in the song loop",
			patterns: [][][]Note{
				{{loop, {EffectCmd: fxPatternBreak}}},
				{{jump(0)}},
			},
			want: [][2]int{{0, 0}, {1, 0}, {0, 0}, {1, 0}, {0, 0}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := testMod(2, []*Instrument{testInstrument()}, tt.patterns...)
			p := newTestPlayer(t, m, nil)
			if err := p.SetSpeed(1); err != nil {
				t.Fatal(err)
			}
			rows, err := tickRows(p, 100)
			if !errors.Is(err, mixer.ErrEndOfSong) {
				t.Fatalf("err = %v, want mixer.ErrEndOfSong", err)
			}
			if !slices.Equal(rows, tt.want) {
				t.Errorf("rows = %v, want %v", rows, tt.want)
			}
		})
	}
}

func TestNilLogger(t *testing.T) {
	p := newTestPlayer(t, testMod(1, nil, nil), nil)
	p.SetLogger(nil)
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
}
