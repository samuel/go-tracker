package s3m

import (
	"math"
	"slices"
	"testing"

	"github.com/samuel/gomod/mixer"
)

// channelTrace records channel 0's period, volume, and rate after each tick.
type channelTrace struct {
	periods []int16
	volumes []int8
	hz      []uint32
}

func traceChannel(t *testing.T, m *Module, ticks int) channelTrace {
	t.Helper()
	p := newTestPlayer(t, m, nil)
	var tr channelTrace
	for range ticks {
		tickN(t, p, 1)
		ch := p.channels[0]
		tr.periods = append(tr.periods, ch.period)
		tr.volumes = append(tr.volumes, ch.volume)
		tr.hz = append(tr.hz, ch.hz)
	}
	return tr
}

// effectModule returns a one-channel module at the given speed with a looped 8363 Hz
// instrument and the given rows.
func effectModule(speed int, rows ...Note) *Module {
	pat := make([][]Note, len(rows))
	for i, n := range rows {
		pat[i] = []Note{n}
	}
	m := testModule(1, []*Instrument{rampInstrument(100000, true)}, pat)
	m.InitialSpeed = speed
	return m
}

// with returns n with a command.
func with(n Note, c byte, info int) Note {
	n.Command, n.Info = int(c-'@'), info
	return n
}

func withVolume(n Note, v int) Note {
	n.HasVolume, n.Volume = true, v
	return n
}

// c4 is C-4 with instrument 1, period 1712.
var c4 = note(4, 0, 1)

func TestVolumeSlide(t *testing.T) {
	for _, tt := range []struct {
		name    string
		info    int
		volume  int
		version uint16
		want    []int8 // volume after each tick at speed 3
	}{
		{"D04 slides down after tick 0", 0x04, 32, 0, []int8{32, 28, 24}},
		{"D40 slides up", 0x40, 32, 0, []int8{32, 36, 40}},
		{"D0F slides down on every tick", 0x0F, 50, 0, []int8{35, 20, 5}},
		{"DF0 slides up on every tick", 0xF0, 32, 0, []int8{47, 62, 63}},
		{"D2F is fine up", 0x2F, 32, 0, []int8{34, 34, 34}},
		{"DF2 is fine down", 0xF2, 32, 0, []int8{30, 30, 30}},
		{"DFF is fine up", 0xFF, 32, 0, []int8{47, 47, 47}},
		{"D44 slides down, but not on tick 0", 0x44, 32, 0, []int8{32, 28, 24}},
		{"D44 with ST3.00 slides takes the low nibble", 0x44, 32, 0x1300, []int8{28, 24, 20}},
		{"ST3.00 slides run on tick 0", 0x04, 32, 0x1300, []int8{28, 24, 20}},
		{"down to 0", 0x0A, 10, 0, []int8{10, 0, 0}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := effectModule(3, with(withVolume(c4, tt.volume), 'D', tt.info))
			m.Version = tt.version
			if got := traceChannel(t, m, 3).volumes; !slices.Equal(got, tt.want) {
				t.Errorf("volumes %v, want %v", got, tt.want)
			}
		})
	}
	// The ST3.00 slides flag works like the version.
	m := effectModule(3, with(withVolume(c4, 32), 'D', 0x04))
	m.Flags = FlagST300Slides
	if got, want := traceChannel(t, m, 3).volumes, []int8{28, 24, 20}; !slices.Equal(got, want) {
		t.Errorf("flag 64: volumes %v, want %v", got, want)
	}
}

func TestPortamento(t *testing.T) {
	for _, tt := range []struct {
		name  string
		note  Note
		c2spd int
		flags uint16
		cmd   byte
		info  int
		want  []int16 // period after each tick at speed 3
	}{
		{"E10", c4, 8363, 0, 'E', 0x10, []int16{1712, 1776, 1840}},
		{"F10", c4, 8363, 0, 'F', 0x10, []int16{1712, 1648, 1584}},
		{"EF2 is fine", c4, 8363, 0, 'E', 0xF2, []int16{1720, 1720, 1720}},
		{"EE2 is extra fine", c4, 8363, 0, 'E', 0xE2, []int16{1714, 1714, 1714}},
		{"EE0 does nothing", c4, 8363, 0, 'E', 0xE0, []int16{1712, 1712, 1712}},
		{"FF2 is fine", c4, 8363, 0, 'F', 0xF2, []int16{1704, 1704, 1704}},
		{"FE2 is extra fine", c4, 8363, 0, 'F', 0xE2, []int16{1710, 1710, 1710}},
		{"F up to period 0", note(7, 0, 1), 8363, 0, 'F', 0xDF, []int16{214, 0, 0}},
		{"F clamps to the Amiga limit", note(6, 0, 1), 8363, FlagAmigaLimits, 'F', 0x20, []int16{453, 453, 453}},
		{"E wraps to the maximum period", note(0, 0, 1), 7000, 0, 'E', 0x10, []int16{32725, maxPeriod, maxPeriod}},
		{"E clamps to the Amiga limit", note(3, 0, 1), 8363, FlagAmigaLimits, 'E', 0x20, []int16{3424, 3424, 3424}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := effectModule(3, with(tt.note, tt.cmd, tt.info))
			m.Instruments[0].C2Spd = tt.c2spd
			m.Flags = tt.flags
			if got := traceChannel(t, m, 3).periods; !slices.Equal(got, tt.want) {
				t.Errorf("periods %v, want %v", got, tt.want)
			}
		})
	}
	// Without a note there's nothing to slide.
	m := effectModule(3, cmd('E', 0x10))
	if got := traceChannel(t, m, 3).periods; !slices.Equal(got, []int16{0, 0, 0}) {
		t.Errorf("periods %v without a note", got)
	}
}

func TestEffectMemory(t *testing.T) {
	// D04 followed by E00 slides the pitch down by 4.
	m := effectModule(3, with(c4, 'D', 0x04), cmd('E', 0))
	tr := traceChannel(t, m, 6)
	if got, want := tr.periods[3:], []int16{1712, 1728, 1744}; !slices.Equal(got, want) {
		t.Errorf("E00 after D04: periods %v, want %v", got, want)
	}
	// G and H keep their own memory.
	m = effectModule(3, c4, with(note(4, 2, 0), 'G', 0x10), cmd('D', 0x01), cmd('G', 0))
	tr = traceChannel(t, m, 12)
	if got, want := tr.periods[9:], []int16{1584, 1524, 1524}; !slices.Equal(got, want) {
		t.Errorf("G00 after D01: periods %v, want %v", got, want)
	}
}

func TestTonePorta(t *testing.T) {
	m := effectModule(3, c4, with(note(4, 2, 0), 'G', 0x10), cmd('G', 0))
	tr := traceChannel(t, m, 9)
	// The note doesn't restart, and the slide stops at D-4 (1524).
	if got, want := tr.periods[3:], []int16{1712, 1648, 1584, 1584, 1524, 1524}; !slices.Equal(got, want) {
		t.Errorf("periods %v, want %v", got, want)
	}

	// With glissando the period rounds to semitones.
	m = effectModule(3, with(c4, 'S', 0x11), with(note(4, 2, 0), 'G', 0x10))
	p := newTestPlayer(t, m, nil)
	tickN(t, p, 5)
	if ch := p.channels[0]; ch.origPeriod != 1648 || ch.period != 1616 {
		t.Errorf("glissando: period %d (unrounded %d), want 1616 (1648)", ch.period, ch.origPeriod)
	}
}

func TestVibrato(t *testing.T) {
	for _, tt := range []struct {
		name  string
		row   Note
		flags uint16
		want  []int16 // period after each tick at speed 4
	}{
		{"H44", with(c4, 'H', 0x44), 0, []int16{1712, 1712, 1724, 1734}},
		{"old vibrato is twice as deep", with(c4, 'H', 0x44), FlagST2Vibrato, []int16{1712, 1712, 1736, 1757}},
		{"U44 is a quarter as deep", with(c4, 'U', 0x44), 0, []int16{1712, 1712, 1715, 1717}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := effectModule(4, tt.row, Note{})
			m.Flags = tt.flags
			tr := traceChannel(t, m, 5)
			if got := tr.periods[:4]; !slices.Equal(got, tt.want) {
				t.Errorf("periods %v, want %v", got, tt.want)
			}
			// The next row without a command restores the period.
			if tr.periods[4] != 1712 {
				t.Errorf("period %d on the next row, want 1712", tr.periods[4])
			}
		})
	}

	// Another command restarts the vibrato for waveforms 0–3 but not 4–7.
	for _, tt := range []struct {
		wave int
		want int16 // period on tick 1 of the second H row
	}{
		{0, 1712},
		{4, 1741},
	} {
		m := effectModule(4, with(Note{}, 'S', 0x30+tt.wave), with(c4, 'H', 0x44), cmd('A', 4), cmd('H', 0x44))
		tr := traceChannel(t, m, 14)
		if got := tr.periods[13]; got != tt.want {
			t.Errorf("waveform %d: period %d, want %d", tt.wave, got, tt.want)
		}
	}
}

func TestTremolo(t *testing.T) {
	m := effectModule(4, with(withVolume(c4, 32), 'R', 0x44))
	if got, want := traceChannel(t, m, 4).volumes, []int8{32, 32, 35, 37}; !slices.Equal(got, want) {
		t.Errorf("volumes %v, want %v", got, want)
	}
}

func TestTremor(t *testing.T) {
	m := effectModule(8, with(withVolume(c4, 32), 'I', 0x21))
	if got, want := traceChannel(t, m, 8).volumes, []int8{32, 32, 32, 0, 0, 32, 32, 32}; !slices.Equal(got, want) {
		t.Errorf("volumes %v, want %v", got, want)
	}
}

func TestArpeggio(t *testing.T) {
	m := effectModule(6, with(c4, 'J', 0x47), Note{})
	tr := traceChannel(t, m, 7)
	if got, want := tr.periods, []int16{1712, 1356, 1140, 1712, 1356, 1140, 1712}; !slices.Equal(got, want) {
		t.Errorf("periods %v, want %v", got, want)
	}
	// B-4 plus one semitone wraps to C-5.
	m = effectModule(6, with(note(4, 11, 1), 'J', 0x10))
	if got := traceChannel(t, m, 2).periods[1]; got != 856 {
		t.Errorf("B-4 + 1: period %d, want 856", got)
	}
}

func TestRetrigger(t *testing.T) {
	for _, tt := range []struct {
		info int
		want []int8 // volume after each tick at speed 6
	}{
		{0x02, []int8{32, 32, 32, 32, 32, 32}},
		{0x22, []int8{32, 32, 30, 30, 28, 28}},
		{0x62, []int8{32, 32, 20, 20, 12, 12}},
		{0xA2, []int8{32, 32, 34, 34, 36, 36}},
		{0xE2, []int8{32, 32, 48, 48, 63, 63}},
	} {
		m := effectModule(6, with(withVolume(c4, 32), 'Q', tt.info))
		if got := traceChannel(t, m, 6).volumes; !slices.Equal(got, tt.want) {
			t.Errorf("Q%02X: volumes %v, want %v", tt.info, got, tt.want)
		}
	}

	m := effectModule(6, with(c4, 'Q', 0x02))
	p := newTestPlayer(t, m, nil)
	tickN(t, p, 2)
	advance(t, p, 100)
	if p.channels[0].voice.Pos() == 0 {
		t.Fatal("voice didn't advance")
	}
	tickN(t, p, 1)
	if got := p.channels[0].voice.Pos(); got != 0 {
		t.Errorf("position %v after the retrigger, want 0", got)
	}
}

func TestNoteCutAndDelay(t *testing.T) {
	m := effectModule(6, with(c4, 'S', 0xC2))
	tr := traceChannel(t, m, 6)
	if got, want := tr.hz, []uint32{8362, 8362, 0, 0, 0, 0}; !slices.Equal(got, want) {
		t.Errorf("SC2: rates %v, want %v", got, want)
	}
	m = effectModule(6, with(c4, 'S', 0xC0))
	if got := traceChannel(t, m, 6).hz[5]; got == 0 {
		t.Error("SC0 cut the note")
	}

	for _, tt := range []struct {
		info    int
		playing []bool
	}{
		{0xD2, []bool{false, false, true, true}},
		{0xD0, []bool{false, false, false, false}}, // SD0 never plays the note
	} {
		m := effectModule(6, with(c4, 'S', tt.info))
		p := newTestPlayer(t, m, nil)
		for i, want := range tt.playing {
			tickN(t, p, 1)
			if got := p.channels[0].voice.Playing(); got != want {
				t.Errorf("S%02X tick %d: playing %v, want %v", tt.info, i, got, want)
			}
		}
	}
}

func TestFinetune(t *testing.T) {
	// S2x changes the C2SPD for the next note without an instrument, not the playing one.
	m := effectModule(1, with(c4, 'S', 0x28), Note{Note: NewNote(4, 0)}, c4)
	tr := traceChannel(t, m, 3)
	if got, want := tr.periods, []int16{1712, 1813, 1712}; !slices.Equal(got, want) {
		t.Errorf("periods %v, want %v", got, want)
	}
}

func TestPanCommands(t *testing.T) {
	for _, tt := range []struct {
		name   string
		row    Note
		stereo bool
		want   float32
	}{
		{"S80", cmd('S', 0x80), true, -1},
		{"S8F", cmd('S', 0x8F), true, 1},
		{"X00", cmd('X', 0x00), true, -1},
		{"X40", cmd('X', 0x40), true, 0},
		{"X80", cmd('X', 0x80), true, 1},
		{"XA4 is ignored", cmd('X', 0xA4), true, -0.6},
		{"mono", cmd('X', 0x80), false, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := effectModule(1, tt.row)
			m.Stereo = tt.stereo
			p := newTestPlayer(t, m, nil)
			tickN(t, p, 1)
			if got := p.channels[0].pan; math.Abs(float64(got-tt.want)) > 1e-6 {
				t.Errorf("pan %v, want %v", got, tt.want)
			}
		})
	}
	// The separation scales pan commands.
	m := effectModule(1, cmd('X', 0x80))
	half := 128
	p := newTestPlayer(t, m, &mixer.PlayerOptions{DefaultPan: &half})
	tickN(t, p, 1)
	if got := p.channels[0].pan; got != 0.5 {
		t.Errorf("half separation: pan %v, want 0.5", got)
	}
}

func TestVibratoAndPortaVolumeSlides(t *testing.T) {
	// Kxy continues H's vibrato and slides the volume.
	m := effectModule(4, with(withVolume(c4, 32), 'H', 0x44), cmd('K', 0x01))
	tr := traceChannel(t, m, 8)
	// Tick 0 keeps the last vibrato period: only rows without a command or with D restore it.
	if got, want := tr.periods[4:], []int16{1734, 1741, 1743, 1741}; !slices.Equal(got, want) {
		t.Errorf("K01: periods %v, want %v", got, want)
	}
	if got, want := tr.volumes[4:], []int8{32, 31, 30, 29}; !slices.Equal(got, want) {
		t.Errorf("K01: volumes %v, want %v", got, want)
	}

	// Lxy continues G's portamento and slides the volume.
	m = effectModule(3, withVolume(c4, 32), with(note(4, 2, 0), 'G', 0x10), cmd('L', 0x01))
	tr = traceChannel(t, m, 9)
	if got, want := tr.periods[6:], []int16{1584, 1524, 1524}; !slices.Equal(got, want) {
		t.Errorf("L01: periods %v, want %v", got, want)
	}
	if got, want := tr.volumes[6:], []int8{32, 31, 30}; !slices.Equal(got, want) {
		t.Errorf("L01: volumes %v, want %v", got, want)
	}
}
