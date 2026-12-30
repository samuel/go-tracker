package s3m

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/samuel/gomod/internal/rendertest"
	"github.com/samuel/gomod/mixer"
)

const testRate = 44100

// testModule returns a stereo module whose channels alternate left and right, with one order
// entry per pattern.
func testModule(channels int, instruments []*Instrument, patterns ...[][]Note) *Module {
	m := &Module{
		GlobalVolume: 64, InitialSpeed: 6, InitialTempo: 125, MasterVolume: 48, Stereo: true,
		Instruments: instruments, Upsampling: 1, FileFormat: 1,
	}
	for i := range channels {
		s := byte(i/2 + 8*(i%2))
		pan := 3
		if i%2 == 1 {
			pan = 12
		}
		m.ChannelSettings = append(m.ChannelSettings, Channel{Setting: s, Pan: pan})
	}
	for i, rows := range patterns {
		pat := emptyRows(channels)
		for r := range rows {
			copy(pat[r], rows[r])
		}
		m.Patterns = append(m.Patterns, pat)
		m.Orders = append(m.Orders, i)
	}
	return m
}

// rampInstrument returns a sample instrument whose value at each frame is frame/length.
func rampInstrument(length int, loop bool) *Instrument {
	s := make([]float32, length)
	for i := range s {
		s[i] = float32(i) / float32(length)
	}
	inst := &Instrument{Type: InstrumentSample, Volume: 64, C2Spd: c2Freq, Length: length, Sample: s}
	if loop {
		inst.Loop, inst.LoopEnd = true, length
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
		if err := p.Tick(); err != nil {
			t.Fatal(err)
		}
	}
}

func note(octave, semitone, inst int) Note {
	return Note{Note: NewNote(octave, semitone), Instrument: inst}
}

func cmd(c byte, info int) Note {
	return Note{Command: int(c - '@'), Info: info}
}

// played records the rows a player reads and the ticks it runs until the song ends.
type played struct {
	rows  [][2]int
	ticks int
}

func playSong(t *testing.T, m *Module, opts *mixer.PlayerOptions, maxTicks int) played {
	t.Helper()
	p := newTestPlayer(t, m, opts)
	var pl played
	p.SetLogger(func(format string, a ...any) {
		if format == rowLogFormat {
			pl.rows = append(pl.rows, [2]int{a[0].(int), a[1].(int)})
		}
	})
	for range maxTicks {
		err := p.Tick()
		pl.ticks++
		if errors.Is(err, mixer.ErrEndOfSong) {
			return pl
		} else if err != nil {
			t.Fatal(err)
		}
	}
	t.Fatalf("song did not end after %d ticks", maxTicks)
	return pl
}

func rowRange(ord, from, to int) [][2]int {
	var rows [][2]int
	for r := from; r <= to; r++ {
		rows = append(rows, [2]int{ord, r})
	}
	return rows
}

func TestNotePeriod(t *testing.T) {
	for _, tt := range []struct {
		note  uint8
		c2spd uint16
		want  uint16
	}{
		{0x40, 8363, 1712}, // C-4
		{0x50, 8363, 856},  // C-5
		{0x49, 8363, 1016}, // A-4
		{0x00, 8363, 27392},
		{0x40, 16726, 856},
		{0x40, 4181, 3424},
		{0x40, 0, maxPeriod}, // C2SPD 0
		{0x10, 100, maxPeriod},
	} {
		p := &Player{}
		ch := &channel{c2spd: tt.c2spd}
		if got := p.scaleC2Spd(ch, notePeriod(tt.note)); got != tt.want {
			t.Errorf("note %#x C2SPD %d: period %d, want %d", tt.note, tt.c2spd, got, tt.want)
		}
	}
}

func TestPitch(t *testing.T) {
	for _, tt := range []struct {
		name  string
		note  Note
		c2spd int
		flags uint16
		hz    uint32
	}{
		{"C-4", note(4, 0, 1), 8363, 0, st3Clock / 1712}, // 8362 Hz
		{"C-5", note(5, 0, 1), 8363, 0, st3Clock / 856},
		{"C-4 at 22050", note(4, 0, 1), 22050, 0, st3Clock / 649},
		{"C-7", note(7, 0, 1), 8363, 0, st3Clock / 214},
		{"C-7 Amiga limits", note(7, 0, 1), 8363, FlagAmigaLimits, st3Clock / minAmigaPeriod},
		{"C-0 Amiga limits", note(0, 0, 1), 8363, FlagAmigaLimits, st3Clock / maxAmigaPeriod},
		{"C-0", note(0, 0, 1), 8363, 0, st3Clock / 27392},
	} {
		t.Run(tt.name, func(t *testing.T) {
			inst := rampInstrument(1000, true)
			inst.C2Spd = tt.c2spd
			m := testModule(1, []*Instrument{inst}, [][]Note{{tt.note}})
			m.Flags = tt.flags
			p := newTestPlayer(t, m, nil)
			tickN(t, p, 1)
			ch := p.channels[0]
			if ch.hz != tt.hz {
				t.Errorf("rate %d Hz, want %d", ch.hz, tt.hz)
			}
			if got, want := ch.voice.Delta(), float64(tt.hz)/testRate; got != want {
				t.Errorf("delta %v, want %v", got, want)
			}
		})
	}
}

// TestRenderedPitch measures the frequency of a rendered sine.
func TestRenderedPitch(t *testing.T) {
	const period = 32
	s := make([]float32, period*64)
	for i := range s {
		s[i] = float32(math.Sin(2 * math.Pi * float64(i) / period))
	}
	inst := &Instrument{Type: InstrumentSample, Volume: 64, C2Spd: c2Freq, Length: len(s), Loop: true,
		LoopEnd: len(s), Sample: s}
	m := testModule(1, []*Instrument{inst}, [][]Note{{note(5, 0, 1)}})
	m.Stereo = false
	p := newTestPlayer(t, m, nil)
	buf := [][]float32{make([]float32, testRate), make([]float32, testRate)}
	if _, err := p.Process(buf); err != nil {
		t.Fatal(err)
	}
	crossings := 0
	for i := 1; i < len(buf[0]); i++ {
		if buf[0][i-1] < 0 && buf[0][i] >= 0 {
			crossings++
		}
	}
	want := float64(st3Clock/856) / period
	if math.Abs(float64(crossings)-want) > 2 {
		t.Errorf("%d cycles per second, want %.1f", crossings, want)
	}
}

func TestFlow(t *testing.T) {
	for _, tt := range []struct {
		name   string
		orders []int
		rows   map[[2]int][]Note // pattern and row
		want   [][2]int
	}{
		{
			name:   "orders skip 254 and end at 255",
			orders: []int{0, OrderSkip, 1, OrderEnd, 0},
			want:   slices.Concat(rowRange(0, 0, 63), rowRange(2, 0, 63)),
		},
		{
			name:   "end of the order list",
			orders: []int{1},
			want:   rowRange(0, 0, 63),
		},
		{
			name:   "Bxx jumps to the order entry",
			orders: []int{0, 1, 1},
			rows:   map[[2]int][]Note{{0, 1}: {cmd('B', 2)}},
			want:   slices.Concat(rowRange(0, 0, 1), rowRange(2, 0, 63)),
		},
		{
			name:   "Cxx breaks to a decimal row",
			orders: []int{0, 1},
			rows:   map[[2]int][]Note{{0, 1}: {cmd('C', 0x12)}},
			want:   slices.Concat(rowRange(0, 0, 1), rowRange(1, 12, 63)),
		},
		{
			name:   "Cxx with a nondecimal digit is ignored",
			orders: []int{0},
			rows:   map[[2]int][]Note{{0, 1}: {cmd('C', 0x1A)}},
			want:   rowRange(0, 0, 63),
		},
		{
			name:   "Cxx past row 63 is ignored",
			orders: []int{0, 1},
			rows:   map[[2]int][]Note{{0, 1}: {cmd('C', 0x64)}, {0, 2}: {cmd('C', 0x99)}, {0, 3}: {cmd('C', 0x63)}},
			want:   slices.Concat(rowRange(0, 0, 3), rowRange(1, 63, 63)),
		},
		{
			name:   "B and C on one row",
			orders: []int{0, 1, 1},
			rows:   map[[2]int][]Note{{0, 0}: {cmd('B', 2), cmd('C', 0x05)}},
			want:   slices.Concat(rowRange(0, 0, 0), rowRange(2, 5, 63)),
		},
		{
			name:   "Bxx past the order list ends the song",
			orders: []int{0},
			rows:   map[[2]int][]Note{{0, 0}: {cmd('B', 9)}},
			want:   rowRange(0, 0, 0),
		},
		{
			name:   "BFF skips reading the next row",
			orders: []int{0, 1},
			rows:   map[[2]int][]Note{{0, 0}: {cmd('B', 0xFF)}},
			want:   slices.Concat(rowRange(0, 0, 0), rowRange(0, 2, 63), rowRange(1, 0, 63)),
		},
		{
			name:   "a jump back to a played row ends the song",
			orders: []int{0, 1},
			rows:   map[[2]int][]Note{{1, 3}: {cmd('B', 0)}},
			want:   slices.Concat(rowRange(0, 0, 63), rowRange(1, 0, 3)),
		},
		{
			name:   "SBx loops rows",
			orders: []int{0},
			rows: map[[2]int][]Note{
				{0, 2}: {cmd('S', 0xB0)},
				{0, 4}: {cmd('S', 0xB2)},
			},
			want: slices.Concat(rowRange(0, 0, 4), rowRange(0, 2, 4), rowRange(0, 2, 63)),
		},
		{
			name:   "SBx without SB0 loops from the start of the pattern",
			orders: []int{0},
			rows:   map[[2]int][]Note{{0, 2}: {cmd('S', 0xB1)}},
			want:   slices.Concat(rowRange(0, 0, 2), rowRange(0, 0, 63)),
		},
		{
			name:   "the loop is shared by all channels",
			orders: []int{0},
			rows: map[[2]int][]Note{
				{0, 1}: {cmd('S', 0xB0)},
				{0, 2}: {cmd('S', 0xB1), cmd('S', 0xB1)},
			},
			// The second SB1 ends the loop the first started, but the jump still happens, so
			// ST3 loops forever. Loop detection ends the song.
			want: rowRange(0, 0, 2),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var pats [][][]Note
			for i := range 2 {
				pat := make([][]Note, RowsPerPattern)
				for r := range pat {
					pat[r] = tt.rows[[2]int{i, r}]
				}
				pats = append(pats, pat)
			}
			m := testModule(2, nil, pats...)
			m.Orders = tt.orders
			m.InitialSpeed = 1
			got := playSong(t, m, nil, 10000).rows
			if !slices.Equal(got, tt.want) {
				t.Errorf("rows played:\n%v\nwant:\n%v", got, tt.want)
			}
		})
	}
}

func TestNilLogger(t *testing.T) {
	p := newTestPlayer(t, testModule(1, nil, [][]Note{}), nil)
	p.SetLogger(nil)
	tickN(t, p, 1)
}

func TestLoopOption(t *testing.T) {
	m := testModule(1, nil, [][]Note{})
	m.InitialSpeed = 1
	p := newTestPlayer(t, m, &mixer.PlayerOptions{Loop: true})
	tickN(t, p, 3*RowsPerPattern)
	if p.ord != 1 || p.row != 0 {
		t.Errorf("order %d row %d after three passes, want 1, 0", p.ord, p.row)
	}
}

func TestSpeedAndDelay(t *testing.T) {
	for _, tt := range []struct {
		name  string
		row0  []Note
		speed int
		ticks int
	}{
		{"default", nil, 6, 64 * 6},
		{"A03", []Note{cmd('A', 3)}, 6, 64 * 3},
		{"A00 is ignored", []Note{cmd('A', 0)}, 6, 64 * 6},
		{"speed 0 in the header", nil, 0, 64 * 6},
		{"speed 255 in the header", nil, 255, 64 * 6},
		{"SE2 repeats the row twice", []Note{cmd('S', 0xE2)}, 6, 66 * 6},
		{"the first SEx on a row wins", []Note{cmd('S', 0xE2), cmd('S', 0xE5)}, 6, 66 * 6},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := testModule(2, nil, [][]Note{tt.row0})
			m.InitialSpeed = tt.speed
			if got := playSong(t, m, nil, 10000).ticks; got != tt.ticks {
				t.Errorf("%d ticks, want %d", got, tt.ticks)
			}
		})
	}
}

func TestPatternDelayKeepsNotes(t *testing.T) {
	// A delayed row's notes aren't read again.
	inst := rampInstrument(100000, false)
	m := testModule(2, []*Instrument{inst}, [][]Note{{note(4, 0, 1), cmd('S', 0xE1)}})
	m.InitialSpeed = 1
	p := newTestPlayer(t, m, nil)
	tickN(t, p, 1)
	advance(t, p, 100)
	pos := p.channels[0].voice.Pos()
	tickN(t, p, 1)
	if got := p.channels[0].voice.Pos(); got != pos {
		t.Errorf("position %v after the delayed row, want %v", got, pos)
	}
	if p.row != 1 {
		t.Errorf("row %d after the delay, want 1", p.row)
	}
}

func TestTempo(t *testing.T) {
	for _, tt := range []struct {
		name  string
		tempo int
		row0  []Note
		bpm   int
	}{
		{"header tempo", 150, nil, 150},
		{"header tempo 0x20 uses 125", 0x20, nil, 125},
		{"T96", 125, []Note{cmd('T', 0x96)}, 0x96},
		{"T20 is ignored", 125, []Note{cmd('T', 0x20)}, 125},
		{"T21", 125, []Note{cmd('T', 0x21)}, 0x21},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := testModule(1, nil, [][]Note{tt.row0})
			m.InitialTempo = tt.tempo
			m.InitialSpeed = 1
			m.Patterns[0][1][0] = cmd('B', 0)
			p := newTestPlayer(t, m, nil)
			buf := [][]float32{make([]float32, testRate*10), make([]float32, testRate*10)}
			n, err := p.Process(buf)
			if !errors.Is(err, mixer.ErrEndOfSong) {
				t.Fatalf("err = %v", err)
			}
			// Row 0 is played at the header tempo, row 1 at the new one.
			header := tt.tempo
			if header <= minTempo {
				header = defaultTempo
			}
			want := testRate*60/(24*header) + testRate*60/(24*tt.bpm)
			if n != want {
				t.Errorf("%d samples, want %d", n, want)
			}
		})
	}
}

func TestGlobalVolume(t *testing.T) {
	inst := rampInstrument(100000, false)
	m := testModule(2, []*Instrument{inst},
		[][]Note{{note(4, 0, 1), cmd('V', 0x20)}, {note(4, 0, 1)}, {Note{}, cmd('V', 0x41)}})
	m.GlobalVolume = 64
	p := newTestPlayer(t, m, nil)
	tickN(t, p, 1)
	if got := p.channels[0].mixVolume; got != 63 {
		t.Errorf("volume %d on tick 0, want 63", got)
	}
	// Vxx applies on tick 1, and only to volumes set after it.
	tickN(t, p, 1)
	if p.globalVolume != 0x20 {
		t.Errorf("global volume %d, want 32", p.globalVolume)
	}
	if got := p.channels[0].mixVolume; got != 63 {
		t.Errorf("volume %d before it is set again, want 63", got)
	}
	tickN(t, p, 5)
	if got := p.channels[0].mixVolume; got != 31 {
		t.Errorf("volume %d after the next note, want 31", got)
	}
	// V41 is out of range.
	tickN(t, p, 7)
	if p.globalVolume != 0x20 {
		t.Errorf("global volume %d after V41, want 32", p.globalVolume)
	}
}

func TestNoteTrigger(t *testing.T) {
	inst := rampInstrument(1000, false)
	inst.Volume = 40
	inst2 := rampInstrument(2000, true)
	inst2.Volume = 64
	inst2.C2Spd = 16726
	m := testModule(1, []*Instrument{inst, inst2}, [][]Note{
		{note(4, 0, 1)}, // instrument defaults
		{Note{Note: NewNote(4, 0)}},
		{Note{Note: NewNote(4, 0), HasVolume: true, Volume: 64}},
		{Note{Instrument: 2}},
		{Note{Note: NoteCut}},
		{Note{Instrument: 1}},
		{Note{Note: NewNote(4, 0), Instrument: 1, HasVolume: true, Volume: 10}},
	})
	m.InitialSpeed = 1
	p := newTestPlayer(t, m, nil)
	ch := p.channels[0]

	tickN(t, p, 1)
	if !ch.voice.Playing() || ch.volume != 40 || ch.hz != st3Clock/1712 || ch.voice.Sample().Left[1] != inst.Sample[1] {
		t.Errorf("row 0: playing %v volume %d hz %d", ch.voice.Playing(), ch.volume, ch.hz)
	}
	advance(t, p, 10)

	// A note without an instrument uses the last one and keeps the volume.
	tickN(t, p, 1)
	if ch.voice.Pos() != 0 || ch.volume != 40 {
		t.Errorf("row 1: position %v volume %d, want 0, 40", ch.voice.Pos(), ch.volume)
	}

	// The volume column is limited to 63.
	tickN(t, p, 1)
	if ch.volume != 63 {
		t.Errorf("row 2: volume %d, want 63", ch.volume)
	}
	advance(t, p, 10)

	// An instrument without a note switches the sample and sets its volume and C2SPD, but
	// keeps the position and pitch.
	pos := ch.voice.Pos()
	tickN(t, p, 1)
	if ch.voice.Pos() != pos || ch.volume != 63 || ch.c2spd != 16726 || ch.hz != st3Clock/1712 ||
		len(ch.voice.Sample().Left) != 2000 {
		t.Errorf("row 3: position %v (was %v) volume %d C2SPD %d hz %d", ch.voice.Pos(), pos, ch.volume,
			ch.c2spd, ch.hz)
	}

	// Note cut stops the voice. ST3 restores the period at the end of the tick, but the
	// voice stays stopped.
	tickN(t, p, 1)
	if ch.voice.Playing() || ch.volume != 0 || ch.target != -1 {
		t.Errorf("row 4: playing %v volume %d target %d", ch.voice.Playing(), ch.volume, ch.target)
	}

	// After a cut the sample position rests at 1, so an instrument alone plays the new sample
	// from there.
	tickN(t, p, 1)
	if !ch.voice.Playing() || ch.voice.Pos() != 1 || ch.volume != 40 || len(ch.voice.Sample().Left) != 1000 {
		t.Errorf("row 5: playing %v position %v volume %d", ch.voice.Playing(), ch.voice.Pos(), ch.volume)
	}

	// The volume column overrides the instrument volume.
	tickN(t, p, 1)
	if !ch.voice.Playing() || ch.volume != 10 || ch.origVolume != 10 {
		t.Errorf("row 6: playing %v volume %d", ch.voice.Playing(), ch.volume)
	}
}

// advance renders n output samples without running a tick.
func advance(t *testing.T, p *Player, n int) {
	t.Helper()
	buf := [][]float32{make([]float32, n), make([]float32, n)}
	if _, err := p.mixer.Process(buf, noTicks{}); err != nil {
		t.Fatal(err)
	}
}

type noTicks struct{}

func (noTicks) Tick() error { return nil }

func TestOffset(t *testing.T) {
	inst := rampInstrument(0x400, false)
	looped := rampInstrument(0x200, true)
	offset := func(n Note, info int) Note {
		n.Command, n.Info = cmdOffset, info
		return n
	}
	m := testModule(1, []*Instrument{inst, looped}, [][]Note{
		{offset(note(4, 0, 1), 2)},
		{offset(note(4, 0, 0), 0)},             // O00 reuses the last offset
		{note(4, 0, 0)},                        // the offset sticks without an instrument
		{note(4, 0, 1)},                        // an instrument clears it
		{offset(note(4, 0, 1), 5)},             // past the end
		{offset(note(4, 0, 2), 3)},             // past the end of a looped sample
		{offset(Note{Instrument: 1}, 1)},       // without a note
		{offset(Note{Note: NewNote(4, 0)}, 0)}, // O00 after the instrument cleared the offset
	})
	m.InitialSpeed = 1
	for _, oversample := range []int{1, 2} {
		mm := *m
		mm.Upsampling = oversample
		mm.Instruments = nil
		for _, in := range m.Instruments {
			c := *in
			c.Sample = slices.Repeat(in.Sample, oversample)
			c.Length *= oversample
			c.LoopEnd *= oversample
			mm.Instruments = append(mm.Instruments, &c)
		}
		p := newTestPlayer(t, &mm, nil)
		ch := p.channels[0]
		for row, want := range []float64{0x200, 0x200, 0x200, 0, -1, -1, -1, 0x100} {
			tickN(t, p, 1)
			if want < 0 {
				if ch.voice.Playing() {
					t.Errorf("oversample %d row %d: playing at %v, want stopped", oversample, row, ch.voice.Pos())
				}
				continue
			}
			if got := ch.voice.Pos(); !ch.voice.Playing() || got != want*float64(oversample) {
				t.Errorf("oversample %d row %d: position %v playing %v, want %v", oversample, row, got,
					ch.voice.Playing(), want*float64(oversample))
			}
		}
	}
}

func TestPanning(t *testing.T) {
	sep := func(v int) *mixer.PlayerOptions { return &mixer.PlayerOptions{DefaultPan: &v} }
	for _, tt := range []struct {
		name   string
		stereo bool
		pans   []int
		opts   *mixer.PlayerOptions
		want   []float32
	}{
		{"default", true, []int{3, 12, 0, 15}, nil, []float32{-0.6, 0.6, -1, 1}},
		{"mono", false, []int{3, 12, 0, 15}, nil, []float32{0, 0, 0, 0}},
		{"half separation", true, []int{3, 12, 0, 15}, sep(128), []float32{-0.3, 0.3, -0.5, 0.5}},
		{"no separation", true, []int{3, 12, 0, 15}, sep(0), []float32{0, 0, 0, 0}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := testModule(len(tt.pans), nil, [][]Note{})
			m.Stereo = tt.stereo
			for i, pan := range tt.pans {
				m.ChannelSettings[i].Pan = pan
			}
			p := newTestPlayer(t, m, tt.opts)
			for i, ch := range p.channels {
				if math.Abs(float64(ch.pan-tt.want[i])) > 1e-6 {
					t.Errorf("channel %d pan %v, want %v", i, ch.pan, tt.want[i])
				}
			}
		})
	}
}

func TestMasterVolume(t *testing.T) {
	for _, tt := range []struct {
		volume     int
		stereo     bool
		ffi        uint16
		wantStereo bool
		want       int
	}{
		{48, true, 2, true, 48},
		{48, false, 2, false, 48},
		{8, true, 2, true, 16},
		{2, false, 2, false, 0x20},
		{18, false, 2, true, 0x20},
		{3, false, 1, false, 0x40},
		{7, false, 1, false, 0x7f},
		{3, true, 1, true, 16},
	} {
		m := &Module{MasterVolume: tt.volume, Stereo: tt.stereo, FileFormat: tt.ffi}
		if stereo, v := masterVolume(m); stereo != tt.wantStereo || v != tt.want {
			t.Errorf("master volume %d stereo %v ffi %d: got %v %d, want %v %d", tt.volume, tt.stereo, tt.ffi,
				stereo, v, tt.wantStereo, tt.want)
		}
	}
}

func TestZeroVolumeCut(t *testing.T) {
	inst := rampInstrument(100000, false)
	silent := Note{Note: NewNote(4, 0), Instrument: 1, HasVolume: true, Volume: 0}
	for _, tt := range []struct {
		flags   uint16
		playing bool
	}{
		{0, true},
		{FlagVolumeOpt, false},
	} {
		m := testModule(1, []*Instrument{inst}, [][]Note{{silent}, {}, {}, {}, {}, {Note{HasVolume: true, Volume: 30}}})
		m.Flags = tt.flags
		m.InitialSpeed = 1
		p := newTestPlayer(t, m, nil)
		tickN(t, p, 6)
		if got := p.channels[0].voice.Playing(); got != tt.playing {
			t.Errorf("flags %#x: playing %v, want %v", tt.flags, got, tt.playing)
		}
	}
}

func TestChannelOrder(t *testing.T) {
	// ST3 processes channels by their setting, so the right channel's jump (setting 8) runs
	// after the left channel's (setting 0) even though it comes first in the pattern.
	m := testModule(2, nil, [][]Note{{cmd('B', 2), cmd('B', 1)}}, [][]Note{}, [][]Note{})
	m.ChannelSettings[0].Setting = 8
	m.ChannelSettings[1].Setting = 0
	m.InitialSpeed = 1
	got := playSong(t, m, nil, 1000).rows
	if want := slices.Concat(rowRange(0, 0, 0), rowRange(2, 0, 63)); !slices.Equal(got, want) {
		t.Errorf("rows played:\n%v\nwant:\n%v", got, want)
	}
}

func TestSeek(t *testing.T) {
	m := testModule(1, nil, [][]Note{}, [][]Note{})
	m.Orders = []int{0, OrderSkip, 1}
	m.InitialSpeed = 1
	p := newTestPlayer(t, m, nil)
	tickN(t, p, 10)
	if err := p.Seek(1, 5); err != nil {
		t.Fatal(err)
	}
	tickN(t, p, 1)
	if p.pattern != 1 || p.ord != 3 || p.row != 6 {
		t.Errorf("pattern %d order %d row %d after seeking to the skip marker, want 1, 3, 6", p.pattern, p.ord, p.row)
	}
	for _, tt := range [][2]int{{-1, 0}, {3, 0}, {0, 64}} {
		if err := p.Seek(tt[0], tt[1]); err == nil {
			t.Errorf("Seek(%d, %d) succeeded", tt[0], tt[1])
		}
	}
}

func TestEmptySong(t *testing.T) {
	m := testModule(1, nil, [][]Note{})
	m.Orders = []int{OrderEnd}
	p := newTestPlayer(t, m, nil)
	buf := [][]float32{make([]float32, 10), make([]float32, 10)}
	if _, err := p.Process(buf); !errors.Is(err, mixer.ErrEndOfSong) {
		t.Errorf("err = %v, want mixer.ErrEndOfSong", err)
	}
}

func TestInvalidModule(t *testing.T) {
	for _, tt := range []struct {
		name   string
		modify func(*Module)
	}{
		{"no channels", func(m *Module) { m.ChannelSettings = nil }},
		{"short pattern", func(m *Module) { m.Patterns[0] = m.Patterns[0][:10] }},
		{"nil instrument", func(m *Module) { m.Instruments[0] = nil }},
		{"sample shorter than length", func(m *Module) { m.Instruments[0].Length = 2000 }},
		{"loop outside the sample", func(m *Module) { m.Instruments[0].LoopEnd = 2000 }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := testModule(2, []*Instrument{rampInstrument(1000, true)}, [][]Note{})
			tt.modify(m)
			if _, err := NewPlayer(m, testRate, nil); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestMusicFilesPlay(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	// The length doesn't depend on the output rate, and a low rate is faster.
	const rate = 8000
	for _, tt := range []struct {
		path    string
		seconds float64 // from xmp
	}{
		{"../music/SATELL.S3M", 108},
		{"../music/2ND_PM.S3M", 405},
		{"../music/2nd_reality.s3m", 470},
	} {
		t.Run(filepath.Base(tt.path), func(t *testing.T) {
			t.Parallel()
			b, err := os.ReadFile(tt.path)
			if errors.Is(err, os.ErrNotExist) {
				t.Skipf("%s not found", tt.path)
			} else if err != nil {
				t.Fatal(err)
			}
			m := decodeBytes(t, b, 1)
			p, err := NewPlayer(m, rate, nil)
			if err != nil {
				t.Fatal(err)
			}
			buf := [][]float32{make([]float32, 8192), make([]float32, 8192)}
			total := 0
			for {
				n, err := p.Process(buf)
				total += n
				if errors.Is(err, mixer.ErrEndOfSong) {
					break
				} else if err != nil {
					t.Fatal(err)
				}
			}
			if got := float64(total) / rate; math.Abs(got-tt.seconds) > 1 {
				t.Errorf("%s: %.1f seconds, want %.0f", tt.path, got, tt.seconds)
			}
		})
	}
}

func TestInstrumentOnStoppedChannel(t *testing.T) {
	inst := rampInstrument(1000, true)
	// A fresh channel's position rests at 0, so a G note with an instrument starts the sample.
	m := testModule(1, []*Instrument{inst}, [][]Note{{with(note(4, 0, 1), 'G', 0x10)}})
	p := newTestPlayer(t, m, nil)
	tickN(t, p, 1)
	if ch := p.channels[0]; !ch.voice.Playing() || ch.voice.Pos() != 0 || ch.hz == 0 {
		t.Errorf("fresh channel: playing %v position %v hz %d", ch.voice.Playing(), ch.voice.Pos(), ch.hz)
	}

	// After a sample ends there's no rest position, so an instrument alone stays silent.
	short := rampInstrument(10, false)
	m = testModule(1, []*Instrument{short}, [][]Note{{note(4, 0, 1)}, {}, {Note{Instrument: 1}}})
	m.InitialSpeed = 1
	p = newTestPlayer(t, m, nil)
	tickN(t, p, 2)
	advance(t, p, 1000)
	tickN(t, p, 1)
	if p.channels[0].voice.Playing() {
		t.Error("ended sample restarted")
	}
}

func TestSeekRestoresState(t *testing.T) {
	inst := &Instrument{Type: InstrumentSample, Volume: 48, C2Spd: 8363, Length: 100, Loop: true, LoopEnd: 100, Sample: make([]float32, 100)}
	m := testModule(2, []*Instrument{inst}, [][]Note{
		{{Note: NewNote(4, 0), Instrument: 1, Command: cmdSpeed, Info: 3}, {Command: cmdTempo, Info: 200}},
		{{}, {Command: cmdGlobalVol, Info: 32}},
	}, [][]Note{{}, {{Note: NewNote(5, 0)}}}, [][]Note{})
	m.Orders = []int{0, 1}
	for _, loop := range []bool{false, true} {
		p := newTestPlayer(t, m, &mixer.PlayerOptions{Loop: loop})
		if err := p.Seek(1, 0); err != nil {
			t.Fatal(err)
		}
		if p.speed != 3 || p.globalVolume != 32 || p.channels[0].volume != 48 {
			t.Errorf("speed %d, global volume %d, channel volume %d, want 3, 32, 48", p.speed, p.globalVolume,
				p.channels[0].volume)
		}
		tickN(t, p, 1)
		if p.channels[0].voice.Playing() {
			t.Error("a voice plays after the seek")
		}
		tickN(t, p, 3)
		if !p.channels[0].voice.Playing() {
			t.Error("the note after the seek doesn't play")
		}
		// The remaining 64 rows at speed 3 and tempo 200.
		if err := p.Seek(1, 0); err != nil {
			t.Fatal(err)
		}
		if !loop {
			buf := [][]float32{make([]float32, 100), make([]float32, 100)}
			n := 0
			for {
				c, err := p.Process(buf)
				n += c
				if errors.Is(err, mixer.ErrEndOfSong) {
					break
				} else if err != nil {
					t.Fatal(err)
				}
			}
			if got, want := float64(n)/44100, 64*3*2.5/200; math.Abs(got-want) > 0.02 {
				t.Errorf("order 1 plays for %v s, want %v", got, want)
			}
		}
	}

	// An order entry that the song doesn't reach starts with the initial state.
	m.Patterns[0][5][0] = Note{Command: cmdJump, Info: 0}
	p := newTestPlayer(t, m, nil)
	if err := p.Seek(1, 2); err != nil {
		t.Fatal(err)
	}
	if p.speed != m.InitialSpeed || p.ord != 2 || p.row != 2 {
		t.Errorf("speed %d order %d row %d, want %d, 2, 2", p.speed, p.ord, p.row, m.InitialSpeed)
	}
}

func TestSincSuppressesAliases(t *testing.T) {
	// Two octaves above C-4 at a C2SPD of 44100, the sample plays at 4 points per output sample.
	// Its tone is above half the output rate.
	inst := rampInstrument(40000, false)
	inst.C2Spd = testRate
	for i := range inst.Sample {
		inst.Sample[i] = float32(0.5 * math.Sin(2*math.Pi*0.3*float64(i)))
	}
	level := func(mode mixer.Interpolation) float64 {
		m := testModule(1, []*Instrument{inst}, [][]Note{{note(6, 0, 1)}})
		p := newTestPlayer(t, m, &mixer.PlayerOptions{Interpolation: mode})
		buf := [][]float32{make([]float32, 8000), make([]float32, 8000)}
		if _, err := p.Process(buf); err != nil {
			t.Fatal(err)
		}
		if d := p.channels[0].voice.Delta(); math.Abs(d-4) > 0.05 {
			t.Fatalf("delta %v, want about 4", d)
		}
		return rendertest.RMS(buf[0][100:])
	}
	if db := 20 * math.Log10(level(mixer.Sinc)/level(mixer.Linear)); db > -55 {
		t.Errorf("alias at %.1f dB of the level with linear interpolation, want at most -55", db)
	}
}

func TestStereoPlayback(t *testing.T) {
	inst := rampInstrument(1000, true)
	inst.Sample = slices.Repeat([]float32{0.5}, 1000)
	inst.RightSample = slices.Repeat([]float32{-0.25}, 1000)
	for _, tt := range []struct {
		name  string
		mono  bool
		pan   *int
		ratio float64 // of the right side to the left
	}{
		{"stereo", false, nil, -0.5},
		{"mono option", false, new(int), 1},
		{"mono file", true, nil, 1},
	} {
		m := testModule(1, []*Instrument{inst}, [][]Note{{note(4, 0, 1)}})
		m.ChannelSettings[0].Pan = 7
		m.Stereo = !tt.mono
		p := newTestPlayer(t, m, &mixer.PlayerOptions{DefaultPan: tt.pan})
		p.channels[0].pan = 0
		buf := [][]float32{make([]float32, 100), make([]float32, 100)}
		if _, err := p.Process(buf); err != nil {
			t.Fatal(err)
		}
		if got := float64(buf[1][50] / buf[0][50]); buf[0][50] == 0 || math.Abs(got-tt.ratio) > 1e-3 {
			t.Errorf("%s: sides %v and %v, want a ratio of %v", tt.name, buf[0][50], buf[1][50], tt.ratio)
		}
	}
}
