package mod

import (
	"errors"
	"math"
	"testing"

	"github.com/samuel/gomod/mixer"
)

// constantInstrument returns a looped instrument with a constant value.
func constantInstrument() *Instrument {
	inst := loopedInstrument(100)
	for i := range inst.Sample {
		inst.Sample[i] = 0.5
	}
	return inst
}

// songSeconds returns the time to the end of the song at its tempo, up to an hour.
func songSeconds(t *testing.T, p *Player) float64 {
	t.Helper()
	var seconds float64
	for seconds < 3600 {
		if err := p.Tick(); errors.Is(err, mixer.ErrEndOfSong) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		seconds += 2.5 / p.bpm
	}
	return seconds
}

func TestStartsWithoutDelay(t *testing.T) {
	m := testMod(1, []*Instrument{constantInstrument()}, [][]Note{{{Instrument: 1, Period: 428}}})
	p := newTestPlayer(t, m, nil)
	buf := [][]float32{make([]float32, 10), make([]float32, 10)}
	if _, err := p.Process(buf); err != nil {
		t.Fatal(err)
	}
	if buf[0][0] == 0 {
		t.Errorf("output starts with %v", buf[0])
	}
}

func TestLoopOption(t *testing.T) {
	for _, tt := range []struct {
		name string
		last Note // on the last row of position 1
		want [][2]int
	}{
		{"end of the order list", Note{}, [][2]int{{1, 63}, {0, 0}, {0, 1}}},
		{"jump past the end", fx(fxPositionJump, 0x20), [][2]int{{1, 63}, {0, 0}, {0, 1}}},
		{"break in the last position", fx(fxPatternBreak, 0x05), [][2]int{{1, 63}, {0, 5}, {0, 6}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := testMod(1, nil, nil, nil)
			m.Patterns[1][63][0] = tt.last
			p := newTestPlayer(t, m, &mixer.PlayerOptions{Loop: true})
			if err := p.Seek(1, 63); err != nil {
				t.Fatal(err)
			}
			rows, err := tickRows(p, 3*DefaultSpeed)
			if err != nil {
				t.Fatal(err)
			}
			for i, want := range tt.want {
				if i >= len(rows) || rows[i] != want {
					t.Fatalf("rows = %v, want %v", rows, tt.want)
				}
			}
			p = newTestPlayer(t, m, nil)
			if s := songSeconds(t, p); s > 2*64*6*0.02+0.01 {
				t.Errorf("without Loop the song plays for %v s", s)
			}
		})
	}
}

func TestSeekRestoresState(t *testing.T) {
	inst := constantInstrument()
	inst.Volume = 48
	m := testMod(2, []*Instrument{inst}, [][]Note{
		{{Instrument: 1, Period: 428, EffectCmd: fxSetSpeed, EffectData: 3}, fx(fxSetSpeed, 200)},
		{fx(fxSetPanningPosition, 0x40), ext(0, 0)},
	}, [][]Note{{{}, {}}, {{Period: 214}, {}}})
	for _, loop := range []bool{false, true} {
		p := newTestPlayer(t, m, &mixer.PlayerOptions{Loop: loop})
		if err := p.Seek(1, 0); err != nil {
			t.Fatal(err)
		}
		if p.speed != 3 || p.bpm != 200 || !p.amigaFilter.led {
			t.Errorf("speed %d, BPM %v, LED filter %v, want 3, 200, true", p.speed, p.bpm, p.amigaFilter.led)
		}
		ch := p.channels[0]
		if ch.volume != 48 || ch.panning != 0x40*2-panningRange || ch.instrument != inst {
			t.Errorf("volume %d, panning %d, instrument %p", ch.volume, ch.panning, ch.instrument)
		}
		// Notes from before the target don't sound, and a later note uses the instrument.
		tickN(t, p, 1)
		if ch.voice.Playing() {
			t.Error("a voice plays after the seek")
		}
		tickN(t, p, 3)
		if !ch.voice.Playing() || p.playPosition != 1 || p.playRow != 1 {
			t.Errorf("position %d row %d, playing %v", p.playPosition, p.playRow, ch.voice.Playing())
		}
	}
}

func TestSeekKeepsLength(t *testing.T) {
	m := testMod(1, nil, nil, nil)
	m.Patterns[0][0][0] = fx(fxSetSpeed, 3)
	p := newTestPlayer(t, m, nil)
	if err := p.Seek(1, 0); err != nil {
		t.Fatal(err)
	}
	if got, want := songSeconds(t, p), 64*3*0.02; math.Abs(got-want) > 1e-6 {
		t.Errorf("position 1 plays for %v s, want %v", got, want)
	}
}

func TestSeekToUnreachedPosition(t *testing.T) {
	// Position 0 repeats, so position 1 is never played.
	m := testMod(1, nil, [][]Note{{fx(fxSetSpeed, 3)}, {fx(fxPositionJump, 0)}}, nil)
	for _, loop := range []bool{false, true} {
		p := newTestPlayer(t, m, &mixer.PlayerOptions{Loop: loop})
		if err := p.Seek(1, 2); err != nil {
			t.Fatal(err)
		}
		tickN(t, p, 1)
		if p.playPosition != 1 || p.playRow != 2 || p.speed != DefaultSpeed {
			t.Errorf("position %d row %d speed %d, want 1, 2, %d", p.playPosition, p.playRow, p.speed, DefaultSpeed)
		}
	}
}

func TestPanCommandsScaled(t *testing.T) {
	for _, tt := range []struct {
		note Note
		sep  int
		want float32
	}{
		{fx(fxSetPanningPosition, 0), 256, -1},
		{fx(fxSetPanningPosition, 0), 64, -0.25},
		{fx(fxSetPanningPosition, 0), 0, 0},
		{ext(8, 0), 128, -0.5},
		{ext(8, 0), 0, 0},
	} {
		m := testMod(2, nil, [][]Note{{{}, tt.note}})
		p := newTestPlayer(t, m, &mixer.PlayerOptions{DefaultPan: &tt.sep})
		tickN(t, p, 1)
		left, right := p.channels[1].voice.Gains()
		if got := right - left; got != tt.want {
			t.Errorf("%v at separation %d: pan %v, want %v", tt.note, tt.sep, got, tt.want)
		}
	}
}

func TestPeriodRange(t *testing.T) {
	for _, tt := range []struct {
		name     string
		tag      string
		finetune int
		rows     []Note
		ticks    int
		want     int
	}{
		{"M.K. slide up stops at B-3", "M.K.", 0, []Note{{Period: 120, EffectCmd: fxSlideUp, EffectData: 4}}, 6, 113},
		{"8CHN slide up", "8CHN", 0, []Note{{Period: 120, EffectCmd: fxSlideUp, EffectData: 4}}, 6, 100},
		{"8CHN slide up limit", "8CHN", 0, []Note{{Period: 113, EffectCmd: fxSlideUp, EffectData: 0xff}}, 6, 14},
		{"M.K. slide down stops at C-1", "M.K.", 0, []Note{{Period: 856, EffectCmd: fxSlideDown, EffectData: 4}}, 6, 856},
		{"28CH slide down", "28CH", 0, []Note{{Period: 856, EffectCmd: fxSlideDown, EffectData: 4}}, 6, 876},
		{"28CH slide down limit", "28CH", 0, []Note{{Period: 3400, EffectCmd: fxSlideDown, EffectData: 0xff}}, 6, 3424},
		{"finetuned low note", "8CHN", 1, []Note{{Instrument: 1, Period: 1712}}, 1, 1700},
		{"finetuned high note", "8CHN", -8, []Note{{Instrument: 1, Period: 107}}, 1, 113},
		{"arpeggio above B-3", "8CHN", 0, []Note{{Period: 113, EffectData: 0x10}}, 2, 107},
		{"tone portamento above B-3", "8CHN", 0, []Note{{Period: 113}, {Period: 85, EffectCmd: fxTonePortamento, EffectData: 0x20}}, 8, 85},
		{"tone portamento below C-1", "8CHN", 0, []Note{{Period: 856}, {Period: 1016, EffectCmd: fxTonePortamento, EffectData: 0xff}}, 8, 1016},
	} {
		t.Run(tt.name, func(t *testing.T) {
			inst := loopedInstrument(100)
			inst.Finetune = tt.finetune
			var rows [][]Note
			for _, n := range tt.rows {
				rows = append(rows, []Note{n})
			}
			m := testMod(1, []*Instrument{inst}, rows)
			m.Type = tt.tag
			p := newTestPlayer(t, m, nil)
			tickN(t, p, tt.ticks)
			if got := p.channels[0].outPeriod; got != tt.want {
				t.Errorf("period = %d, want %d", got, tt.want)
			}
		})
	}
}

// longMod returns an M.K. mod that has F30 on row 0 and plays for the given number of positions.
func longMod(positions int) *Mod {
	m := testMod(4, nil, [][]Note{{fx(fxSetSpeed, 0x30)}, {fx(fxSetSpeed, 6)}})
	m.Type = "M.K."
	for len(m.PatternTable) < positions {
		m.PatternTable = append(m.PatternTable, 0)
	}
	// Not a NoiseTracker command.
	m.Patterns[0][2][0] = ext(9, 1)
	return m
}

func TestTiming(t *testing.T) {
	noiseTracker := func(tag string) *Mod {
		m := testMod(4, nil, [][]Note{{{Period: 428}, fx(fxSetSpeed, 5)}, {fx(fxSetSpeed, 0)}})
		m.Type = tag
		return m
	}
	with := func(m *Mod, n Note) *Mod {
		m.Patterns[0][10][2] = n
		return m
	}
	soundtracker := func(tempo int) *Mod {
		m := testMod(4, nil, nil)
		for range 15 {
			m.Instruments = append(m.Instruments, &Instrument{})
		}
		m.RestartPosition = tempo
		return m
	}
	for _, tt := range []struct {
		name   string
		mod    *Mod
		timing mixer.Timing
		want   float64 // seconds
	}{
		{"F00 in NoiseTracker", noiseTracker("M.K."), mixer.TimingAuto, 64 * 5 * 0.02},
		{"F00 in ProTracker: newer effects", with(with(noiseTracker("M.K."), ext(9, 2)), Note{EffectCmd: 9, EffectData: 1}), mixer.TimingAuto, 0.1},
		{"F00 in ProTracker: high note", with(noiseTracker("M.K."), Note{Period: 100}), mixer.TimingAuto, 0.1},
		{"F00 with another tag", noiseTracker("M!K!"), mixer.TimingAuto, 0.1},
		{"F00 with N.T.", noiseTracker("N.T."), mixer.TimingAuto, 64 * 5 * 0.02},
		{"F00 with CIA timing", noiseTracker("N.T."), mixer.TimingCIA, 0.1},
		{"F00 with vblank timing", noiseTracker("M!K!"), mixer.TimingVBlank, 64 * 5 * 0.02},
		{"F30 in a short song", longMod(1), mixer.TimingAuto, (6 + 63*6) * 2.5 / 48},
		{"F30 in a long song", longMod(40), mixer.TimingAuto, 40 * (48 + 63*6) * 0.02},
		{"F30 with vblank timing", longMod(1), mixer.TimingVBlank, (48 + 63*6) * 0.02},
		{"F30 with CIA timing", longMod(40), mixer.TimingCIA, 40 * 64 * 6 * 2.5 / 48},
		{"F30 in StarTrekker", func() *Mod { m := longMod(1); m.Type = "FLT4"; return m }(), mixer.TimingAuto, (31 + 63*6) * 0.02},
		{"Soundtracker default tempo", soundtracker(120), mixer.TimingAuto, 64 * 6 * 0.02},
		{"Soundtracker tempo 0", soundtracker(0), mixer.TimingAuto, 64 * 6 * 0.02},
		{"Soundtracker tempo out of range", soundtracker(240), mixer.TimingAuto, 64 * 6 * 0.02},
		// The CIA timer counts (240-tempo)*122 at 709379 Hz.
		{"Soundtracker tempo 112", soundtracker(112), mixer.TimingAuto, 64 * 6 * 128 * 122 / 709379.0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := newTestPlayer(t, tt.mod, &mixer.PlayerOptions{Timing: tt.timing})
			if got := songSeconds(t, p); math.Abs(got-tt.want) > 0.03 {
				t.Errorf("song plays for %.3f s, want %.3f", got, tt.want)
			}
		})
	}
}
