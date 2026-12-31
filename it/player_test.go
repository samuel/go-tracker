package it

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"samuelks.com/tracker/internal/rendertest"
	"samuelks.com/tracker/mixer"
)

const testRate = 48000

// middleC is the note that plays a sample at its C5Speed.
const middleC = 61

// testModule returns a module that plays the patterns in order, with speed 6 and tempo 125.
func testModule(patterns ...[][]Note) *Module {
	m := &Module{
		Flags: FlagStereo | FlagLinear, GlobalVolume: 128, MixVolume: 128, InitialSpeed: 6, InitialTempo: 125,
		Separation: 128, ChannelCount: len(patterns[0][0]), Patterns: patterns, Samples: []*Sample{testSampleWith(1000)},
		Macros: defaultMacros, Upsampling: 1,
	}
	for i := range m.ChannelSettings {
		m.ChannelSettings[i] = Channel{Pan: panCenter, Volume: maxVolume}
	}
	for i := range patterns {
		m.Orders = append(m.Orders, i)
	}
	return m
}

// testSampleWith returns a looped sample with a constant value.
func testSampleWith(length int) *Sample {
	s := &Sample{Length: length, GlobalVolume: 64, Volume: 64, C5Speed: 8363}
	s.Data.Left = slices.Repeat([]float32{0.5}, length)
	s.Loop = newLoop(s.Data, 0, length, false, 1)
	return s
}

// testInstrument returns an instrument that plays sample 1.
func testInstrument() *Instrument {
	inst := &Instrument{GlobalVolume: 128, PitchPanCenter: 60}
	for i := range inst.NoteMap {
		inst.NoteMap[i] = MappedNote{Note: uint8(i), Sample: 1}
	}
	return inst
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
		if err := p.mixer.SkipTick(p); err != nil {
			t.Fatal(err)
		}
	}
}

// playing returns the notes that are playing.
func (p *Player) playing() []*slot {
	var on []*slot
	for i := range p.slots {
		if p.slots[i].flags&slotOn != 0 {
			on = append(on, &p.slots[i])
		}
	}
	return on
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

func special(command, value uint8) Note {
	return Note{Command: cmdSpecial, Param: command<<4 | value}
}

func TestFlow(t *testing.T) {
	jump := func(order uint8) Note { return Note{Command: cmdJump, Param: order} }
	brk := func(row uint8) Note { return Note{Command: cmdBreak, Param: row} }
	empty := [][]Note{{{}}, {{}}}
	for _, tt := range []struct {
		name     string
		patterns [][][]Note
		want     [][2]int
	}{
		{"end", [][][]Note{empty, empty}, [][2]int{{0, 0}, {0, 1}, {1, 0}, {1, 1}}},
		{"break", [][][]Note{{{brk(1)}, {{}}}, empty}, [][2]int{{0, 0}, {1, 1}}},
		{"break past the end", [][][]Note{{{brk(9)}, {{}}}, empty}, [][2]int{{0, 0}, {1, 0}, {1, 1}}},
		{"jump back", [][][]Note{empty, {{jump(0)}, {{}}}}, [][2]int{{0, 0}, {0, 1}, {1, 0}}},
		{"loop", [][][]Note{{{special(specialLoop, 0)}, {special(specialLoop, 2)}}},
			[][2]int{{0, 0}, {0, 1}, {0, 0}, {0, 1}, {0, 0}, {0, 1}}},
		// The loop on the right of a jump plays first.
		{"jump and loop", [][][]Note{{{{}, {}}, {jump(2), special(specialLoop, 1)}}, {{{}, {}}}, {{{}, {}}}},
			[][2]int{{0, 0}, {0, 1}, {0, 0}, {0, 1}, {2, 0}}},
	} {
		if got := playedRows(t, newTestPlayer(t, testModule(tt.patterns...), nil)); !slices.Equal(got, tt.want) {
			t.Errorf("%s: rows %v, want %v", tt.name, got, tt.want)
		}
	}
	m := testModule(empty, empty)
	m.Orders = []int{1, OrderSkip, 0, OrderEnd, 1}
	want := [][2]int{{0, 0}, {0, 1}, {2, 0}, {2, 1}}
	if got := playedRows(t, newTestPlayer(t, m, nil)); !slices.Equal(got, want) {
		t.Errorf("order markers: rows %v, want %v", got, want)
	}
}

func TestLength(t *testing.T) {
	for _, tt := range []struct {
		name  string
		row   []Note
		ticks int
	}{
		{"speed 6", []Note{{}, {}}, 6},
		{"speed 3", []Note{{Command: cmdSpeed, Param: 3}, {}}, 3},
		{"tick delays", []Note{special(specialTickDelay, 2), special(specialTickDelay, 3)}, 11},
		{"row delays", []Note{special(specialRowDelay, 2), special(specialRowDelay, 5)}, 18},
	} {
		p := newTestPlayer(t, testModule([][]Note{tt.row}), nil)
		ticks := 0
		for p.Tick() == nil {
			ticks++
		}
		if ticks != tt.ticks {
			t.Errorf("%s: %d ticks, want %d", tt.name, ticks, tt.ticks)
		}
	}
}

func TestLoopOption(t *testing.T) {
	p := newTestPlayer(t, testModule([][]Note{{{}}}), &mixer.PlayerOptions{Loop: true})
	tickN(t, p, 100)
	p = newTestPlayer(t, testModule([][]Note{{{}}}), nil)
	tickN(t, p, 6)
	for range 2 {
		if err := p.Tick(); !errors.Is(err, mixer.ErrEndOfSong) {
			t.Errorf("error %v, want ErrEndOfSong", err)
		}
	}
}

func TestFrequency(t *testing.T) {
	for _, tt := range []struct {
		note uint8
		want float64
	}{{middleC, 8363}, {middleC + 12, 16726}, {middleC - 12, 4181.5}, {middleC + 7, 8363 * math.Pow(2, 7.0/12)}} {
		p := newTestPlayer(t, testModule([][]Note{{{Note: tt.note, Instrument: 1}}}), nil)
		tickN(t, p, 1)
		if got := p.mixer.Voice(0).Delta() * testRate; math.Abs(got-tt.want) > 1 {
			t.Errorf("note %d: %.1f Hz, want %.1f", tt.note, got, tt.want)
		}
	}
}

// TestNewNoteActions checks how many notes play after a second one, and what happens to the first.
func TestNewNoteActions(t *testing.T) {
	for action, want := range map[NewNoteAction]slotFlags{
		// Without a volume envelope, a note off also fades.
		NewNoteCut: 0, NewNoteContinue: 0, NewNoteOff: slotNoteOff | slotFadeout, NewNoteFade: slotFadeout,
	} {
		m := testModule([][]Note{{{Note: middleC, Instrument: 1}}, {{Note: middleC + 1, Instrument: 1}}, {{}}})
		m.Flags |= FlagInstruments
		inst := testInstrument()
		inst.NewNote = action
		inst.Fadeout = 1
		m.Instruments = []*Instrument{inst}
		p := newTestPlayer(t, m, nil)
		tickN(t, p, 8)
		on := p.playing()
		if action == NewNoteCut {
			if len(on) != 1 {
				t.Errorf("cut: %d notes play", len(on))
			}
			continue
		}
		if len(on) != 2 {
			t.Errorf("action %d: %d notes play, want 2", action, len(on))
			continue
		}
		if got := on[0].flags & (slotNoteOff | slotFadeout); got != want {
			t.Errorf("action %d: flags %b, want %b", action, got, want)
		}
	}
}

// TestManyNotes plays more notes at once than there are voices.
func TestManyNotes(t *testing.T) {
	pattern := make([][]Note, 12)
	for r := range pattern {
		for ch := range maxChannels {
			pattern[r] = append(pattern[r], Note{Note: uint8(1 + ch), Instrument: 1})
		}
	}
	m := testModule(pattern)
	m.Flags |= FlagInstruments
	inst := testInstrument()
	inst.NewNote = NewNoteContinue
	m.Instruments = []*Instrument{inst}
	p := newTestPlayer(t, m, nil)
	tickN(t, p, 12*6)
	if got := len(p.playing()); got != numSlots {
		t.Errorf("%d notes play, want %d", got, numSlots)
	}
}

func TestFilter(t *testing.T) {
	m := testModule([][]Note{{{Note: middleC, Instrument: 1, Command: cmdMacro, Param: 0x20}}, {{Command: cmdMacro, Param: 0x7F}}})
	r := func(m *Module) float64 {
		s := m.Samples[0]
		for i := range s.Data.Left {
			// The highest frequency of the sample.
			s.Data.Left[i] = float32(i%2) - 0.5
		}
		s.C5Speed = 24000
		p := newTestPlayer(t, m, nil)
		left := make([]float32, 5*960)
		if _, err := p.Process([][]float32{left, make([]float32, len(left))}); err != nil {
			t.Fatal(err)
		}
		return rendertest.RMS(left[960:])
	}
	filtered := r(m)
	m.Patterns[0][0][0].Command = 0
	if open := r(m); filtered > open/50 {
		t.Errorf("RMS %v with a low cutoff and %v without a filter", filtered, open)
	}
}

func TestPanning(t *testing.T) {
	half := 128
	for _, tt := range []struct {
		name        string
		flags       uint16
		pan         uint8
		opts        *mixer.PlayerOptions
		left, right float32 // relative to the sum
	}{
		{"center", FlagStereo, 32, nil, 0.5, 0.5},
		{"left", FlagStereo, 0, nil, 1, 0},
		{"right, scaled", FlagStereo, 64, &mixer.PlayerOptions{DefaultPan: &half}, 0.25, 0.75},
		{"surround", FlagStereo, PanSurround, nil, 0.5, -0.5},
	} {
		m := testModule([][]Note{{{Note: middleC, Instrument: 1}}})
		m.Flags = tt.flags
		m.ChannelSettings[0].Pan = tt.pan
		p := newTestPlayer(t, m, tt.opts)
		tickN(t, p, 1)
		left, right := p.mixer.Voice(0).Gains()
		if math.Abs(float64(left-tt.left)) > 0.001 || math.Abs(float64(right-tt.right)) > 0.001 {
			t.Errorf("%s: gains %v and %v, want %v and %v", tt.name, left, right, tt.left, tt.right)
		}
	}
}

func TestSeek(t *testing.T) {
	m := testModule(
		[][]Note{{{Note: middleC, Instrument: 1, Command: cmdSpeed, Param: 3}}, {{Command: cmdGlobalVolume, Param: 32}}},
		[][]Note{{{}}, {{Note: middleC + 1, Instrument: 1}}},
		[][]Note{{{Command: cmdJump}}},
		[][]Note{{{}}, {{}}},
	)
	p := newTestPlayer(t, m, &mixer.PlayerOptions{Loop: true})
	if err := p.Seek(1, 1); err != nil {
		t.Fatal(err)
	}
	if p.speed != 3 || p.globalVolume != 32 {
		t.Errorf("speed %d, global volume %d", p.speed, p.globalVolume)
	}
	if p.mixer.Voice(0).Playing() {
		t.Error("a note from before the row plays")
	}
	tickN(t, p, 1)
	if p.currentOrder != 1 || p.currentRow != 1 || !p.mixer.Voice(0).Playing() {
		t.Errorf("position %d, row %d, note plays: %v", p.currentOrder, p.currentRow, p.mixer.Voice(0).Playing())
	}
	// The song doesn't reach position 3.
	if err := p.Seek(3, 1); err != nil {
		t.Fatal(err)
	}
	tickN(t, p, 1)
	if p.speed != 6 || p.currentOrder != 3 || p.currentRow != 1 {
		t.Errorf("speed %d, position %d, row %d, want 6, 3, 1", p.speed, p.currentOrder, p.currentRow)
	}
	for _, tt := range [][2]int{{-1, 0}, {4, 0}, {0, 2}, {0, -1}} {
		if err := p.Seek(tt[0], tt[1]); err == nil {
			t.Errorf("Seek(%d, %d) succeeded", tt[0], tt[1])
		}
	}
}

func TestOversample(t *testing.T) {
	// Oversampling doesn't change the position in the song or the pitch.
	for _, name := range []string{"Bidi-Loops.it", "porta-offset.it", "SusAfterLoop.it"} {
		b, err := os.ReadFile(filepath.Join(openMPTDir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		opts := &mixer.PlayerOptions{Interpolation: mixer.Sinc, Loop: true}
		p1, p2 := newTestPlayer(t, decodeBytes(t, b, 1), opts), newTestPlayer(t, decodeBytes(t, b, 2), opts)
		for tick := range 500 {
			tickN(t, p1, 1)
			tickN(t, p2, 1)
			for i, s := range p1.slots {
				v1, v2 := p1.mixer.Voice(i), p2.mixer.Voice(i)
				if v1.Playing() != v2.Playing() || s.frequency != p2.slots[i].frequency {
					t.Fatalf("%s: tick %d voice %d differs", name, tick, i)
				}
				if d := v1.Pos() - v2.Pos()/2; v1.Playing() && math.Abs(d) > 1 {
					t.Fatalf("%s: tick %d voice %d: positions %v and %v", name, tick, i, v1.Pos(), v2.Pos()/2)
				}
			}
		}
	}
}

func TestEmptySong(t *testing.T) {
	m := testModule([][]Note{{{}}})
	for _, orders := range [][]int{nil, {OrderSkip, OrderSkip}, {OrderEnd}} {
		m.Orders = orders
		p := newTestPlayer(t, m, &mixer.PlayerOptions{Loop: true})
		if n, err := p.Process([][]float32{make([]float32, 10), make([]float32, 10)}); n != 0 || !errors.Is(err, mixer.ErrEndOfSong) {
			t.Errorf("orders %v: %d samples and error %v, want ErrEndOfSong", orders, n, err)
		}
	}
}

func TestInvalidModule(t *testing.T) {
	for name, change := range map[string]func(*Module){
		"channels":   func(m *Module) { m.ChannelCount = 0 },
		"order":      func(m *Module) { m.Orders[0] = 256 },
		"row":        func(m *Module) { m.Patterns[0][0] = nil },
		"pattern":    func(m *Module) { m.Patterns[0] = nil },
		"instrument": func(m *Module) { m.Instruments = []*Instrument{nil} },
		"sample":     func(m *Module) { m.Samples[0] = nil },
		"length":     func(m *Module) { m.Samples[0].Length = 2000 },
		"loop":       func(m *Module) { m.Samples[0].Loop.End = 0 },
		"envelope":   func(m *Module) { m.Instruments = []*Instrument{{PanEnvelope: Envelope{Count: 26}}} },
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
		// xmp skips the two orders at the end with a pattern that the file doesn't have.
		{"../music/ZeroHard.it", 406 + 11},
		{"../music/alphacentauri-roguegrooves.it", 328},
		{"../music/secretly.it", 150},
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

func TestPanCommand(t *testing.T) {
	for value, want := range map[uint8]uint8{0: 0, 8: 34, 0xF: 64} {
		p := newTestPlayer(t, testModule([][]Note{{{Note: middleC, Instrument: 1, Command: cmdSpecial, Param: specialPan<<4 | value}}}), nil)
		tickN(t, p, 1)
		if got := p.slots[0].finalPan; got != want {
			t.Errorf("S8%X: panning %d, want %d", value, got, want)
		}
	}
}

// TestRetriggerBackward checks that a note that plays a ping-pong loop backward turns around at the start of
// the loop after a retrigger.
func TestRetriggerBackward(t *testing.T) {
	m := testModule([][]Note{{{Note: middleC, Instrument: 1, Command: cmdRetrigger, Param: 3}}})
	s := testSampleWith(1000)
	s.C5Speed = 24000 // 480 points for each tick
	s.Loop = newLoop(s.Data, 200, 1000, true, 1)
	m.Samples[0] = s
	p := newTestPlayer(t, m, nil)
	tickN(t, p, 3)
	if !p.loopsBackward(&p.slots[0]) {
		t.Fatal("the note doesn't play backward")
	}
	tickN(t, p, 1)
	if got, want := p.mixer.Voice(0).Pos(), 400.0+480; got != want {
		t.Errorf("position %v, want %v", got, want)
	}
}

func TestLoopPosition(t *testing.T) {
	const start, end = 10, 20
	forward := &Loop{Start: start, End: end, PlayEnd: end}
	pingPong := &Loop{Start: start, End: end, PingPong: true, PlayEnd: 2*end - start - 1}
	for _, tt := range []struct {
		pos      float64
		backward bool
		loop     *Loop
		want     float64
	}{
		{25, false, nil, 25},
		{5, false, forward, 5},
		{33, true, forward, 13},
		{15, false, pingPong, 15},
		{23, false, pingPong, 23}, // point 16
		{32, false, pingPong, 12},
		{15, true, pingPong, 24},
		{15.25, true, pingPong, 24.75},
		{7, true, pingPong, 13},
		{30, true, pingPong, 20},
	} {
		if got := loopPosition(tt.pos, tt.backward, tt.loop); got != tt.want {
			t.Errorf("loopPosition(%v, %v, %+v) = %v, want %v", tt.pos, tt.backward, tt.loop, got, tt.want)
		}
	}
	for pos := range 200 {
		for _, backward := range []bool{false, true} {
			if got := loopPosition(float64(pos)/4, backward, pingPong); got < 0 || got >= float64(pingPong.PlayEnd) {
				t.Errorf("position %v, backward %v: %v is outside the data", float64(pos)/4, backward, got)
			}
		}
	}
}
