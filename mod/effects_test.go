package mod

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/samuel/gomod/internal/rendertest"
	"github.com/samuel/gomod/mixer"
)

// loopedInstrument returns a looped instrument whose sample value at each index is the index.
func loopedInstrument(length int) *Instrument {
	s := make([]float32, length)
	for i := range s {
		s[i] = float32(i)
	}
	return &Instrument{Volume: 64, Length: length, RepeatLength: length, Sample: s}
}

type noTicks struct{}

func (noTicks) Tick() error { return nil }

// advanceVoices renders one output sample without running a tick.
func advanceVoices(t *testing.T, p *Player) {
	t.Helper()
	buf := [][]float32{make([]float32, 1), make([]float32, 1)}
	if _, err := p.mixer.Process(buf, noTicks{}); err != nil {
		t.Fatal(err)
	}
}

func fx(cmd, data int) Note {
	return Note{EffectCmd: cmd, EffectData: data}
}

func ext(x, y int) Note {
	return fx(fxExtendedEffects, x<<4|y)
}

// tickN calls Tick n times, failing the test on error.
func tickN(t *testing.T, p *Player, n int) {
	t.Helper()
	for range n {
		if err := p.Tick(); err != nil {
			t.Fatal(err)
		}
	}
}

// rowsPlayed returns the rows played in song position order until the song ends.
func rowsPlayed(t *testing.T, m *Mod) [][2]int {
	t.Helper()
	p := newTestPlayer(t, m, nil)
	if err := p.SetSpeed(1); err != nil {
		t.Fatal(err)
	}
	rows, err := tickRows(p, 1000)
	if !errors.Is(err, mixer.ErrEndOfSong) {
		t.Fatalf("err = %v, want mixer.ErrEndOfSong", err)
	}
	return rows
}

func rowRange(pos, from, to int) [][2]int {
	var rows [][2]int
	for r := from; r <= to; r++ {
		rows = append(rows, [2]int{pos, r})
	}
	return rows
}

func TestFlowEffects(t *testing.T) {
	tests := []struct {
		name string
		row  []Note // row 0 of position 0
		want [][2]int
	}{
		{
			// Bxx resets the row of a Dxx to its left.
			name: "D then B",
			row:  []Note{fx(fxPatternBreak, 0x10), fx(fxPositionJump, 2)},
			want: slices.Concat(rowRange(0, 0, 0), rowRange(2, 0, 63)),
		},
		{
			name: "B then D",
			row:  []Note{fx(fxPositionJump, 2), fx(fxPatternBreak, 0x10)},
			want: slices.Concat(rowRange(0, 0, 0), rowRange(2, 10, 63)),
		},
		{
			name: "two breaks",
			row:  []Note{fx(fxPatternBreak, 0x10), fx(fxPatternBreak, 0x20)},
			want: slices.Concat(rowRange(0, 0, 0), rowRange(1, 20, 63), rowRange(2, 0, 63)),
		},
		{
			// With a pattern delay the break's target row is skipped.
			name: "break and pattern delay",
			row:  []Note{fx(fxPatternBreak, 0x10), ext(0xE, 2)},
			want: slices.Concat(rowRange(0, 0, 0), rowRange(1, 11, 63), rowRange(2, 0, 63)),
		},
		{
			name: "jump past the end",
			row:  []Note{fx(fxPositionJump, 3)},
			want: rowRange(0, 0, 0),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := testMod(2, nil, [][]Note{tt.row}, nil, nil)
			if got := rowsPlayed(t, m); !slices.Equal(got, tt.want) {
				t.Errorf("rows = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPatternLoopNestedChannels(t *testing.T) {
	m := testMod(2, nil, [][]Note{
		{ext(6, 0), {}},
		{{}, ext(6, 0)},
		{{}, ext(6, 2)},
		{ext(6, 1), {}},
	})
	inner := slices.Concat(rowRange(0, 1, 2), rowRange(0, 1, 2), rowRange(0, 1, 2))
	pass := slices.Concat(rowRange(0, 0, 0), inner, rowRange(0, 3, 3))
	want := slices.Concat(pass, pass, rowRange(0, 4, 63))
	if got := rowsPlayed(t, m); !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
}

func TestPatternLoopAtPatternEnd(t *testing.T) {
	rows := make([][]Note, rowsPerPattern)
	rows[62] = []Note{ext(6, 0)}
	rows[63] = []Note{ext(6, 1)}
	m := testMod(1, nil, rows, nil)
	want := slices.Concat(rowRange(0, 0, 63), rowRange(0, 62, 63), rowRange(1, 0, 63))
	if got := rowsPlayed(t, m); !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
}

func TestNoteDelay(t *testing.T) {
	note := func(delay int) Note {
		return Note{Instrument: 1, Period: 428, EffectCmd: fxExtendedEffects, EffectData: 0xD0 | delay}
	}
	tests := []struct {
		name string
		note Note
		// wantTick is the tick the note starts on, or -1 if it doesn't start on the row.
		wantTick int
	}{
		{"ED0 plays immediately", note(0), 0},
		{"ED3", note(3), 3},
		{"delay past the row", note(8), -1},
		{"instrument without a note", Note{Instrument: 1, EffectCmd: fxExtendedEffects, EffectData: 0xD2}, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := testMod(1, []*Instrument{loopedInstrument(1000)}, [][]Note{{tt.note}})
			p := newTestPlayer(t, m, nil)
			ch := p.channels[0]
			start := -1
			for tick := range DefaultSpeed {
				tickN(t, p, 1)
				if ch.voice.Playing() && start < 0 {
					start = tick
				}
			}
			if start != tt.wantTick {
				t.Errorf("note started on tick %d, want %d", start, tt.wantTick)
			}
			// The instrument applies on tick 0 regardless of the delay.
			if ch.volume != 64 {
				t.Errorf("volume = %d, want 64", ch.volume)
			}
		})
	}
}

func TestNoteDelayKeepsCurrentSample(t *testing.T) {
	m := testMod(1, []*Instrument{loopedInstrument(1000)}, [][]Note{
		{{Instrument: 1, Period: 428}},
		{{Period: 214, EffectCmd: fxExtendedEffects, EffectData: 0xD3}},
	})
	p := newTestPlayer(t, m, nil)
	ch := p.channels[0]
	tickN(t, p, DefaultSpeed)
	ch.voice.SetPos(500)
	tickN(t, p, 1)
	if ch.voice.Pos() != 500 || ch.outPeriod != 428 {
		t.Errorf("tick 0: pos = %v, period = %d; want the previous note to continue", ch.voice.Pos(), ch.outPeriod)
	}
	tickN(t, p, 3)
	if ch.voice.Pos() != 0 || ch.outPeriod != 214 {
		t.Errorf("tick 3: pos = %v, period = %d; want the delayed note to start", ch.voice.Pos(), ch.outPeriod)
	}
}

func TestNoteCut(t *testing.T) {
	for _, tick := range []int{0, 2} {
		t.Run(fmt.Sprintf("EC%d", tick), func(t *testing.T) {
			m := testMod(1, []*Instrument{loopedInstrument(1000)}, [][]Note{
				{{Instrument: 1, Period: 428, EffectCmd: fxExtendedEffects, EffectData: 0xC0 | tick}},
			})
			p := newTestPlayer(t, m, nil)
			for i := range DefaultSpeed {
				tickN(t, p, 1)
				if want := 64 * min(1, max(0, tick-i)); p.channels[0].outVolume != want {
					t.Errorf("tick %d: volume = %d, want %d", i, p.channels[0].outVolume, want)
				}
			}
		})
	}
}

func TestRetrigger(t *testing.T) {
	m := testMod(1, []*Instrument{loopedInstrument(1000)}, [][]Note{
		{{Instrument: 1, Period: 428, EffectCmd: fxExtendedEffects, EffectData: 0x93}},
	})
	p := newTestPlayer(t, m, nil)
	ch := p.channels[0]
	var restarts []int
	for tick := range DefaultSpeed {
		ch.voice.SetPos(100)
		tickN(t, p, 1)
		if ch.voice.Pos() == 0 {
			restarts = append(restarts, tick)
		}
	}
	if want := []int{0, 3}; !slices.Equal(restarts, want) {
		t.Errorf("note restarted on ticks %v, want %v", restarts, want)
	}
}

func TestArpeggioEndsWithEffect(t *testing.T) {
	m := testMod(1, []*Instrument{loopedInstrument(1000)}, [][]Note{
		{{Instrument: 1, Period: 428, EffectCmd: fxNoneOrArpeggio, EffectData: 0x47}},
		{fx(fxVolumeSlide, 0x01)},
	})
	p := newTestPlayer(t, m, nil)
	tickN(t, p, DefaultSpeed)
	if p.channels[0].outPeriod != 285 {
		t.Fatalf("arpeggio period = %d, want 285", p.channels[0].outPeriod)
	}
	for tick := range DefaultSpeed {
		tickN(t, p, 1)
		if p.channels[0].outPeriod != 428 {
			t.Errorf("row 1 tick %d: period = %d, want 428", tick, p.channels[0].outPeriod)
		}
	}
}

func TestTonePortamentoVolumeSlideWithNote(t *testing.T) {
	m := testMod(1, []*Instrument{loopedInstrument(1000)}, [][]Note{
		{{Instrument: 1, Period: 428}},
		{{Period: 404, EffectCmd: fxTonePortamento, EffectData: 8}},
		{{Period: 214, EffectCmd: fxTonePortamentoVolumeSlide, EffectData: 0x01}},
	})
	p := newTestPlayer(t, m, nil)
	ch := p.channels[0]
	tickN(t, p, 2*DefaultSpeed)
	if ch.period != 404 {
		t.Fatalf("period after 3xx = %d, want 404", ch.period)
	}
	ch.voice.SetPos(500)
	tickN(t, p, 1)
	if ch.outPeriod != 404 || ch.voice.Pos() != 500 {
		t.Errorf("5xy tick 0: period = %d, pos = %v; want the note to slide, not restart", ch.outPeriod, ch.voice.Pos())
	}
	tickN(t, p, DefaultSpeed-1)
	if want := 404 - 8*(DefaultSpeed-1); ch.period != want {
		t.Errorf("period = %d, want %d", ch.period, want)
	}
	if want := 64 - (DefaultSpeed - 1); ch.volume != want {
		t.Errorf("volume = %d, want %d", ch.volume, want)
	}
}

func TestTonePortamentoTarget(t *testing.T) {
	// A new note doesn't reset the target, but reaching the target does.
	m := testMod(1, []*Instrument{loopedInstrument(1000)}, [][]Note{
		{{Instrument: 1, Period: 428}},
		{{Period: 404, EffectCmd: fxTonePortamento, EffectData: 1}},
		{{Period: 428}},
		{fx(fxTonePortamento, 0)},
		{{Period: 381, EffectCmd: fxTonePortamento, EffectData: 0xff}},
		{{Period: 428}},
		{fx(fxTonePortamento, 0)},
	})
	p := newTestPlayer(t, m, nil)
	ch := p.channels[0]
	periods := make([]int, 7)
	for i := range periods {
		tickN(t, p, DefaultSpeed)
		periods[i] = ch.period
	}
	want := []int{428, 423, 428, 423, 381, 428, 428}
	if !slices.Equal(periods, want) {
		t.Errorf("periods = %v, want %v", periods, want)
	}
}

func TestGlissando(t *testing.T) {
	m := testMod(1, []*Instrument{loopedInstrument(1000)}, [][]Note{
		{{Instrument: 1, Period: 428, EffectCmd: fxExtendedEffects, EffectData: 0x31}},
		{{Period: 381, EffectCmd: fxTonePortamento, EffectData: 5}},
	})
	p := newTestPlayer(t, m, nil)
	tickN(t, p, DefaultSpeed+3)
	ch := p.channels[0]
	if ch.period != 418 || ch.outPeriod != 404 {
		t.Errorf("period = %d, output period = %d; want 418 and 404", ch.period, ch.outPeriod)
	}
}

func TestEffectMemory(t *testing.T) {
	tests := []struct {
		name       string
		rows       [][]Note
		wantPeriod int
		wantVolume int
	}{
		{"100 is a no-op", [][]Note{{fx(fxSlideUp, 2)}, {fx(fxSlideUp, 0)}}, 428 - 2*(DefaultSpeed-1), 64},
		{"200 is a no-op", [][]Note{{fx(fxSlideDown, 2)}, {fx(fxSlideDown, 0)}}, 428 + 2*(DefaultSpeed-1), 64},
		{"E10 is a no-op", [][]Note{{ext(1, 2)}, {ext(1, 0)}}, 426, 64},
		{"E20 is a no-op", [][]Note{{ext(2, 2)}, {ext(2, 0)}}, 430, 64},
		{"A00 is a no-op", [][]Note{{fx(fxVolumeSlide, 1)}, {fx(fxVolumeSlide, 0)}}, 428, 64 - (DefaultSpeed - 1)},
		{"300 uses the last speed", [][]Note{{{Period: 214, EffectCmd: fxTonePortamento, EffectData: 1}}, {fx(fxTonePortamento, 0)}}, 428 - 2*(DefaultSpeed-1), 64},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := slices.Concat([][]Note{{{Instrument: 1, Period: 428}}}, tt.rows)
			p := newTestPlayer(t, testMod(1, []*Instrument{loopedInstrument(1000)}, rows), nil)
			tickN(t, p, len(rows)*DefaultSpeed)
			if ch := p.channels[0]; ch.period != tt.wantPeriod || ch.volume != tt.wantVolume {
				t.Errorf("period = %d, volume = %d; want %d and %d", ch.period, ch.volume, tt.wantPeriod, tt.wantVolume)
			}
		})
	}
}

func TestSampleOffset(t *testing.T) {
	// ProTracker adds the offset when the row is read and again after the note starts, so a
	// later note without an instrument starts at twice the offset. 900 reuses the last offset.
	m := testMod(1, []*Instrument{loopedInstrument(0x1000)}, [][]Note{
		{{Instrument: 1, Period: 428, EffectCmd: fxSetSampleOffset, EffectData: 2}},
		{{Period: 428}},
		{{Instrument: 1, Period: 428, EffectCmd: fxSetSampleOffset, EffectData: 0}},
		{{Instrument: 1, Period: 428}},
		{{Instrument: 1, Period: 428, EffectCmd: fxSetSampleOffset, EffectData: 0x20}},
	})
	p := newTestPlayer(t, m, nil)
	ch := p.channels[0]
	var starts []float64
	for range 5 {
		tickN(t, p, 1)
		starts = append(starts, ch.voice.Pos())
		tickN(t, p, DefaultSpeed-1)
	}
	want := []float64{0x200, 0x400, 0x200, 0, 0}
	if !slices.Equal(starts, want) {
		t.Errorf("note starts = %v, want %v", starts, want)
	}
	// An offset past the end plays one word before the loop.
	if ch.voice.End() != 2 {
		t.Errorf("offset past the end: range ends at %v, want 2", ch.voice.End())
	}
}

func TestVibratoAndTremoloSkipTickZero(t *testing.T) {
	inst := loopedInstrument(1000)
	inst.Volume = 32
	m := testMod(1, []*Instrument{inst}, [][]Note{
		{{Instrument: 1, Period: 428, EffectCmd: fxVibrato, EffectData: 0x8f}},
		{fx(fxVibrato, 0)},
		{{Instrument: 1, Period: 428, EffectCmd: fxTremolo, EffectData: 0x8f}},
		{fx(fxTremolo, 0)},
	})
	p := newTestPlayer(t, m, nil)
	ch := p.channels[0]
	for row := range 4 {
		for tick := range DefaultSpeed {
			tickN(t, p, 1)
			modulated := ch.outPeriod != 428 || ch.outVolume != 32
			if tick == 0 && modulated {
				t.Errorf("row %d tick 0: period %d volume %d, want no modulation", row, ch.outPeriod, ch.outVolume)
			}
			// The waveform starts at 0, so modulation shows from tick 2.
			if tick == 2 && !modulated {
				t.Errorf("row %d tick 2: no modulation", row)
			}
		}
	}
}

func TestInstrumentSwap(t *testing.T) {
	// An instrument number without a note applies the volume at once, and the new sample
	// starts from its loop when the current loop ends.
	first, second := loopedInstrument(100), loopedInstrument(200)
	second.Volume = 32
	second.RepeatStart = 50
	second.RepeatLength = 150
	m := testMod(1, []*Instrument{first, second}, [][]Note{
		{{Instrument: 1, Period: 428}},
		{{Instrument: 2}},
	})
	p := newTestPlayer(t, m, nil)
	ch := p.channels[0]
	tickN(t, p, DefaultSpeed+1)
	if ch.volume != 32 {
		t.Errorf("volume = %d, want 32", ch.volume)
	}
	if !slices.Equal(ch.voice.Sample().Left, first.Sample) {
		t.Fatal("sample switched before the loop ended")
	}
	ch.voice.SetPos(99.9)
	advanceVoices(t, p)
	if !slices.Equal(ch.voice.Sample().Left, second.Sample) || ch.voice.Pos() < 50 || ch.voice.End() != 200 {
		t.Errorf("after the loop: sample len %d, pos %v, end %v; want the second sample's loop", len(ch.voice.Sample().Left), ch.voice.Pos(), ch.voice.End())
	}
}

func TestInstrumentSwapAfterSampleEnds(t *testing.T) {
	// Swapping to a looped sample on a channel whose sample ended starts the loop at once.
	oneShot := testInstrument()
	m := testMod(1, []*Instrument{oneShot, loopedInstrument(100)}, [][]Note{
		{{Instrument: 1, Period: 428}},
		{{Instrument: 2}},
	})
	p := newTestPlayer(t, m, nil)
	ch := p.channels[0]
	tickN(t, p, 1)
	ch.voice.SetPos(200)
	advanceVoices(t, p)
	if ch.voice.Playing() {
		t.Fatal("one-shot sample still playing after its end")
	}
	tickN(t, p, DefaultSpeed)
	if !ch.voice.Playing() || ch.voice.Pos() != 0 {
		t.Errorf("playing = %v, pos = %v; want the new loop to start", ch.voice.Playing(), ch.voice.Pos())
	}
}

func TestZeroVolumeKeepsPosition(t *testing.T) {
	m := testMod(1, []*Instrument{loopedInstrument(100000)}, [][]Note{
		{{Instrument: 1, Period: 428, EffectCmd: fxSetVolume, EffectData: 0}},
	})
	p := newTestPlayer(t, m, nil)
	buf := [][]float32{make([]float32, 1000), make([]float32, 1000)}
	if _, err := p.Process(buf); err != nil {
		t.Fatal(err)
	}
	if ch := p.channels[0]; ch.voice.Pos() == 0 {
		t.Error("position didn't advance at volume 0")
	}
}

func TestFinishedSampleIsSilent(t *testing.T) {
	// A one-shot sample ending on a non-zero value must not leave a DC offset.
	inst := &Instrument{Volume: 64, Length: 100, Sample: slices.Repeat([]float32{1}, 100)}
	m := testMod(1, []*Instrument{inst}, [][]Note{{{Instrument: 1, Period: 428}}})
	for name, interp := range mixer.InterpolationFromName {
		t.Run(name, func(t *testing.T) {
			p := newTestPlayer(t, m, &mixer.PlayerOptions{Interpolation: interp})
			buf := [][]float32{make([]float32, 44100), make([]float32, 44100)}
			if _, err := p.Process(buf); err != nil {
				t.Fatal(err)
			}
			if pk := rendertest.Peak(buf[0][40000:]); pk > 1e-4 {
				t.Errorf("output after the sample ended = %v, want silence", pk)
			}
		})
	}
}

// renderConstant renders a looped constant sample on one channel and returns the final left
// and right output values.
func renderConstant(t *testing.T, channels int, value float32, opts *mixer.PlayerOptions) (left, right float32) {
	t.Helper()
	inst := &Instrument{Volume: 64, Length: 100, RepeatLength: 100, Sample: slices.Repeat([]float32{value}, 100)}
	notes := make([]Note, channels)
	notes[0] = Note{Instrument: 1, Period: 428}
	p := newTestPlayer(t, testMod(channels, []*Instrument{inst}, [][]Note{notes}), opts)
	buf := [][]float32{make([]float32, 20000), make([]float32, 20000)}
	if _, err := p.Process(buf); err != nil {
		t.Fatal(err)
	}
	return buf[0][len(buf[0])-1], buf[1][len(buf[1])-1]
}

func TestPanning(t *testing.T) {
	ptr := func(v int) *int { return &v }
	tests := []struct {
		pan             *int
		wantL, wantR    float64
		wantSignByIndex []int
	}{
		{nil, 0.75, 0.25, nil},
		{ptr(0), 0.5, 0.5, nil},
		{ptr(256), 1, 0, nil},
		{ptr(1000), 1, 0, nil},
	}
	for _, tt := range tests {
		// Channel 0 of 2 has a mix gain of 1.
		l, r := renderConstant(t, 2, 0.5, &mixer.PlayerOptions{DefaultPan: tt.pan})
		if math.Abs(float64(l)-tt.wantL*0.5) > 1e-3 || math.Abs(float64(r)-tt.wantR*0.5) > 1e-3 {
			t.Errorf("pan %v: output = %v, %v; want %v, %v", tt.pan, l, r, tt.wantL*0.5, tt.wantR*0.5)
		}
	}

	p := newTestPlayer(t, testMod(12, nil, nil), nil)
	for i, ch := range p.channels {
		left := i%4 == 0 || i%4 == 3
		if (ch.panning < 0) != left {
			t.Errorf("channel %d panning = %d", i, ch.panning)
		}
	}
}

func TestGainLimit(t *testing.T) {
	// With one of two channels at full scale, hard panned, the mixed output is 2.
	pan := 256
	l, _ := renderConstant(t, 2, 1, &mixer.PlayerOptions{DefaultPan: &pan, NoGainLimit: true})
	if math.Abs(float64(l)-1) > 1e-3 {
		t.Errorf("NoGainLimit output = %v, want 1", l)
	}
	l, _ = renderConstant(t, 2, 1, &mixer.PlayerOptions{DefaultPan: &pan})
	// The soft clip maps 1 to 0.9.
	if want := float32(0.9); math.Abs(float64(l-want)) > 1e-3 {
		t.Errorf("output = %v, want %v", l, want)
	}
}
