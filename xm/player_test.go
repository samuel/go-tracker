package xm

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"samuelks.com/tracker/internal/rendertest"
	"samuelks.com/tracker/mixer"
)

const testRate = 48000

// testModule returns a module that plays the patterns in order, with speed 6 and tempo 125.
func testModule(patterns ...[][]Note) *Module {
	m := &Module{
		LinearPeriods: true, InitialSpeed: 6, InitialTempo: 125, ChannelCount: len(patterns[0][0]),
		Patterns: patterns, Instruments: []*Instrument{testInstrumentWith(1000)}, Upsampling: 1,
	}
	for i := range patterns {
		m.Orders = append(m.Orders, i)
	}
	return m
}

// testInstrumentWith returns an instrument with a constant looped sample.
func testInstrumentWith(length int) *Instrument {
	s := &Sample{Length: length, Loop: true, LoopEnd: length, Volume: 64, Pan: defaultPan}
	s.Data.Left = make([]float32, length)
	for i := range s.Data.Left {
		s.Data.Left[i] = 1
	}
	return &Instrument{Samples: []*Sample{s}}
}

func newTestPlayer(t *testing.T, m *Module, opts *mixer.PlayerOptions) *Player {
	t.Helper()
	p, err := NewPlayer(m, testRate, opts)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func tickN(t *testing.T, p *Player, n int) {
	t.Helper()
	for range n {
		if err := p.Tick(); err != nil {
			t.Fatal(err)
		}
	}
}

// playedRows returns the position and row of every row until the song ends.
func playedRows(t *testing.T, p *Player) [][2]int {
	t.Helper()
	var rows [][2]int
	p.SetLogger(func(format string, args ...any) {
		if format == mixer.RowLogFormat {
			rows = append(rows, [2]int{args[0].(int), args[1].(int)})
		}
	})
	for range 100_000 {
		if err := p.Tick(); errors.Is(err, mixer.ErrEndOfSong) {
			return rows
		} else if err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("song did not end")
	return nil
}

func TestFlow(t *testing.T) {
	loop := func(x uint8) Note { return Note{Effect: fxExtended, Param: exLoop<<4 | x} }
	jump := func(x uint8) Note { return Note{Effect: fxJump, Param: x} }
	breakTo := func(x uint8) Note { return Note{Effect: fxBreak, Param: x} }
	row := func(n Note) []Note { return []Note{n} }
	none := row(Note{})
	for name, tt := range map[string]struct {
		patterns [][][]Note
		want     [][2]int
	}{
		"end":        {[][][]Note{{none, none}, {none}}, [][2]int{{0, 0}, {0, 1}, {1, 0}}},
		"break":      {[][][]Note{{row(breakTo(1)), none}, {none, none}}, [][2]int{{0, 0}, {1, 1}}},
		"jump back":  {[][][]Note{{none}, {row(jump(0)), none}}, [][2]int{{0, 0}, {1, 0}}},
		"jump ahead": {[][][]Note{{row(jump(2)), none}, {none}, {none}}, [][2]int{{0, 0}, {2, 0}}},
		"loop": {
			[][][]Note{{none, row(loop(0)), row(loop(2)), none}},
			[][2]int{{0, 0}, {0, 1}, {0, 2}, {0, 1}, {0, 2}, {0, 1}, {0, 2}, {0, 3}},
		},
		// The next pattern starts at the row of the loop.
		"loop start is kept": {
			[][][]Note{{none, row(loop(0)), row(loop(1))}, {none, none}},
			[][2]int{{0, 0}, {0, 1}, {0, 2}, {0, 1}, {0, 2}, {1, 1}},
		},
		"row past the pattern": {
			[][][]Note{{none, none, row(loop(0)), row(loop(1))}, {none}, {none}},
			[][2]int{{0, 0}, {0, 1}, {0, 2}, {0, 3}, {0, 2}, {0, 3}, {1, 2}, {2, 0}},
		},
	} {
		got := playedRows(t, newTestPlayer(t, testModule(tt.patterns...), nil))
		if len(got) != len(tt.want) {
			t.Errorf("%s: rows %v, want %v", name, got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("%s: rows %v, want %v", name, got, tt.want)
				break
			}
		}
	}
}

func TestLength(t *testing.T) {
	const tick = testRate / 50
	for name, tt := range map[string]struct {
		note Note
		want int
	}{
		"plain":         {Note{}, 12 * tick},
		"speed":         {Note{Effect: fxSpeed, Param: 3}, 6 * tick},
		"stop":          {Note{Effect: fxSpeed, Param: 0}, tick},
		"pattern delay": {Note{Effect: fxExtended, Param: exPatternDelay<<4 | 2}, 24 * tick},
		// The tempo applies to the tick that sets it.
		"tempo": {Note{Effect: fxSpeed, Param: 250}, 6 * tick},
	} {
		p := newTestPlayer(t, testModule([][]Note{{tt.note}, {{}}}), nil)
		left, _ := rendertest.Render(t, p, testRate, 10)
		if len(left) != tt.want {
			t.Errorf("%s: %d samples, want %d", name, len(left), tt.want)
		}
	}
}

func TestLoopOption(t *testing.T) {
	m := testModule([][]Note{{{}}}, [][]Note{{{}}}, [][]Note{{{}}})
	m.Restart = 1
	p := newTestPlayer(t, m, &mixer.PlayerOptions{Loop: true})
	tickN(t, p, 3*6)
	if p.order != 1 {
		t.Errorf("position %d after the end, want the restart position 1", p.order)
	}
	tickN(t, p, 1000)
}

func TestFrequency(t *testing.T) {
	m := testModule([][]Note{{{}}})
	for _, linear := range []bool{true, false} {
		m.LinearPeriods = linear
		p := newTestPlayer(t, m, nil)
		for _, tt := range []struct {
			note     int
			finetune int8
			want     float64
		}{
			{49, 0, 8363}, {61, 0, 16726}, {37, 0, 4181.5}, {49, 64, 8363 * math.Exp2(0.5/12)}, {52, 0, 8363 * math.Exp2(3.0/12)},
		} {
			got := p.frequency(p.periods[periodIndex(tt.note, tt.finetune)])
			if math.Abs(got/tt.want-1) > 0.003 {
				t.Errorf("linear %v, note %d, finetune %d: %.1f Hz, want %.1f", linear, tt.note, tt.finetune, got, tt.want)
			}
		}
		if got := p.frequency(0); got != 0 {
			t.Errorf("period 0 plays at %v Hz", got)
		}
	}
}

func TestEnvelope(t *testing.T) {
	e := &Envelope{Count: 4, Flags: EnvelopeEnabled | EnvelopeSustain, Sustain: 1}
	copy(e.Points[:], []EnvelopePoint{{0, 0}, {4, 64}, {8, 32}, {10, 0}})
	s := envelopeState{tick: math.MaxUint16}
	check := func(sustained bool, want ...int) {
		t.Helper()
		for i, w := range want {
			if got := int(s.advance(e, sustained) >> 8); got != w {
				t.Errorf("tick %d: %d, want %d", i, got, w)
			}
		}
	}
	check(true, 0, 16, 32, 48, 64, 64, 64)
	s.release(e)
	check(false, 64, 56, 48, 40, 32, 16, 0, 0)
	s.seek(e, 7)
	check(false, 40, 32)

	e.Flags = EnvelopeEnabled | EnvelopeLoop
	e.LoopStart, e.LoopEnd = 1, 2
	s = envelopeState{tick: math.MaxUint16}
	check(true, 0, 16, 32, 48, 64, 56, 48, 40, 64, 56, 48, 40, 64)
}

func TestKeyOff(t *testing.T) {
	m := testModule([][]Note{{{Note: 49, Instrument: 1}}, {{Note: NoteOff}}, {{}}})
	p := newTestPlayer(t, m, nil)
	tickN(t, p, 7)
	if v := p.channels[0].finalVolume; v != 0 {
		t.Errorf("volume %d after key off without an envelope, want 0", v)
	}

	inst := m.Instruments[0]
	inst.VolumeEnvelope = Envelope{Count: 1, Flags: EnvelopeEnabled}
	inst.VolumeEnvelope.Points[0].Value = 64
	inst.Fadeout = maxFadeout / 4
	p = newTestPlayer(t, m, nil)
	tickN(t, p, 6)
	for i, want := range []uint16{192, 128, 64, 0, 0} {
		tickN(t, p, 1)
		if got := p.channels[0].finalVolume; got != want {
			t.Errorf("volume %d on tick %d of the fadeout, want %d", got, i, want)
		}
	}
}

func TestOffset(t *testing.T) {
	for _, upsampling := range []int{1, 2} {
		m := testModule([][]Note{{{Note: 49, Instrument: 1, Effect: fxOffset, Param: 2}}, {{Note: 49, Effect: fxOffset, Param: 4}}})
		m.Upsampling = upsampling
		m.Instruments = []*Instrument{testInstrumentWith(1000 * upsampling)}
		p := newTestPlayer(t, m, nil)
		tickN(t, p, 1)
		if got := p.channels[0].voice.Pos(); got != float64(512*upsampling) {
			t.Errorf("position %v, want %d", got, 512*upsampling)
		}
		// An offset past the end stops the note.
		tickN(t, p, 6)
		if p.channels[0].voice.Playing() {
			t.Error("a note with an offset past the end plays")
		}
	}
}

func TestPanning(t *testing.T) {
	m := testModule([][]Note{{{Note: 49, Instrument: 1, Effect: fxPan, Param: 0}}})
	zero := 0
	for _, tt := range []struct {
		pan         *int
		left, right float64
	}{{nil, 1, 0}, {&zero, math.Sqrt(0.5), math.Sqrt(0.5)}} {
		p := newTestPlayer(t, m, &mixer.PlayerOptions{DefaultPan: tt.pan})
		tickN(t, p, 1)
		left, right := p.channels[0].voice.Gains()
		if math.Abs(float64(left)-tt.left) > 1e-6 || math.Abs(float64(right)-tt.right) > 1e-6 {
			t.Errorf("gains %v and %v, want %v and %v", left, right, tt.left, tt.right)
		}
	}
}

// By default a note fades in over 5 ms, and a volume slide moves over the whole tick.
func TestRamp(t *testing.T) {
	m := testModule([][]Note{{{Note: 49, Instrument: 1, Effect: fxVolSlide, Param: 0x08}}})
	const tick, quick = testRate / 50, testRate / 200
	render := func(opts *mixer.PlayerOptions) []float32 {
		left, _ := rendertest.Render(t, newTestPlayer(t, m, opts), testRate, 1)
		return left
	}
	full := float32(math.Sqrt(0.5) * mixGain * 255 / 256)
	out := render(nil)
	for i, want := range map[int]float32{
		quick/2 - 1: full / 2, quick: full, tick - 1: full,
		tick + tick/2 - 1: full * (255 + 223) / 2 / 255, 2*tick - 1: full * 223 / 255,
	} {
		if math.Abs(float64(out[i]/want-1)) > 0.01 {
			t.Errorf("sample %d is %v, want %v", i, out[i], want)
		}
	}
	var off time.Duration
	if out := render(&mixer.PlayerOptions{VolumeRamp: &off}); math.Abs(float64(out[0]/full-1)) > 0.01 {
		t.Errorf("the first sample without a ramp is %v, want %v", out[0], full)
	}
}

func TestSeek(t *testing.T) {
	m := testModule(
		[][]Note{{{Note: 49, Instrument: 1, Effect: fxSpeed, Param: 3}}, {{Effect: fxGlobalVolume, Param: 32}}},
		[][]Note{{{}}, {{Note: 50}}},
		[][]Note{{{Effect: fxJump, Param: 0}}},
		[][]Note{{{}}, {{}}},
	)
	p := newTestPlayer(t, m, &mixer.PlayerOptions{Loop: true})
	if err := p.Seek(1, 1); err != nil {
		t.Fatal(err)
	}
	if p.speed != 3 || p.globalVolume != 32 || p.order != 1 || p.row != 1 {
		t.Errorf("speed %d, global volume %d, position %d, row %d", p.speed, p.globalVolume, p.order, p.row)
	}
	if p.channels[0].voice.Playing() {
		t.Error("a note from before the row plays")
	}
	tickN(t, p, 1)
	if !p.channels[0].voice.Playing() {
		t.Error("the row's note doesn't play")
	}
	// The song doesn't reach position 3.
	if err := p.Seek(3, 1); err != nil {
		t.Fatal(err)
	}
	if p.speed != 6 || p.order != 3 || p.row != 1 {
		t.Errorf("speed %d, position %d, row %d, want 6, 3, 1", p.speed, p.order, p.row)
	}
	for _, tt := range [][2]int{{-1, 0}, {4, 0}, {0, 2}, {0, -1}} {
		if err := p.Seek(tt[0], tt[1]); err == nil {
			t.Errorf("Seek(%d, %d) succeeded", tt[0], tt[1])
		}
	}
}

func TestEmptySong(t *testing.T) {
	m := testModule([][]Note{{{}}})
	m.Orders = nil
	p := newTestPlayer(t, m, &mixer.PlayerOptions{Loop: true})
	if n, err := p.Process([][]float32{make([]float32, 10), make([]float32, 10)}); n != 0 || !errors.Is(err, mixer.ErrEndOfSong) {
		t.Errorf("%d samples and error %v, want ErrEndOfSong", n, err)
	}
}

func TestInvalidModule(t *testing.T) {
	for name, change := range map[string]func(*Module){
		"channels":   func(m *Module) { m.ChannelCount = 0 },
		"row":        func(m *Module) { m.Patterns[0][0] = nil },
		"pattern":    func(m *Module) { m.Patterns[0] = nil },
		"instrument": func(m *Module) { m.Instruments[0] = nil },
		"sample":     func(m *Module) { m.Instruments[0].Samples[0] = nil },
		"length":     func(m *Module) { m.Instruments[0].Samples[0].Length = 2000 },
		"loop":       func(m *Module) { m.Instruments[0].Samples[0].LoopEnd = 0 },
		"envelope":   func(m *Module) { m.Instruments[0].PanEnvelope.Count = 13 },
		"restart":    func(m *Module) { m.Restart = 1 },
		"upsampling": func(m *Module) { m.Upsampling = 0 },
	} {
		m := testModule([][]Note{{{}}})
		change(m)
		if _, err := NewPlayer(m, testRate, nil); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := NewPlayer(nil, testRate, nil); err == nil {
		t.Error("nil module: no error")
	}
}

func TestMusicFilesPlay(t *testing.T) {
	for _, tt := range []struct {
		path    string
		seconds float64 // from xmp
	}{
		{"../music/fall.xm", 186},
		{"../music/autumn_in_budapest.xm", 241},
		{"../music/DEADLOCK.XM", 259},
	} {
		t.Run(filepath.Base(tt.path), func(t *testing.T) {
			t.Parallel()
			b, err := os.ReadFile(tt.path)
			if errors.Is(err, os.ErrNotExist) {
				t.Skipf("%s not found", tt.path)
			} else if err != nil {
				t.Fatal(err)
			}
			const rate = 8000
			p, err := NewPlayer(decodeBytes(t, b, 1), rate, nil)
			if err != nil {
				t.Fatal(err)
			}
			left, _ := rendertest.Render(t, p, rate, 600)
			if got := float64(len(left)) / rate; math.Abs(got-tt.seconds) > 1 {
				t.Errorf("%.1f seconds, want %.0f", got, tt.seconds)
			}
		})
	}
}
