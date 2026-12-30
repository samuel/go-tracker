package mod

import (
	"errors"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/samuel/gomod/internal/rendertest"
	"github.com/samuel/gomod/mixer"
)

const (
	fuzzChannels = 4
	fuzzPatterns = 3
	// fuzzNoteSize is the number of input bytes for each note.
	fuzzNoteSize = 6
	// maxFuzzRows is more rows than nested pattern loops play in a short song.
	maxFuzzRows = 100_000
)

// FuzzPlayer plays songs with arbitrary notes and checks that they end.
func FuzzPlayer(f *testing.F) {
	for seed := range uint64(500) {
		r := rand.New(rand.NewPCG(seed, 0))
		data := make([]byte, 40*fuzzNoteSize)
		for i := range data {
			data[i] = byte(r.Uint32())
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		m := testMod(fuzzChannels, []*Instrument{
			{Volume: 64, Length: 100, Sample: make([]float32, 100), RepeatLength: 100},
			{Volume: 32, Length: 600, Sample: make([]float32, 600), RepeatStart: 500, RepeatLength: 50},
			{},
		}, make([][][]Note, fuzzPatterns)...)
		for ; len(data) >= fuzzNoteSize; data = data[fuzzNoteSize:] {
			n := Note{
				Instrument: int(data[2] >> 4 % 5),
				Period:     int(data[2]&0xf)<<8 | int(data[3]),
				EffectCmd:  int(data[4] & 0xf),
				EffectData: int(data[5]),
			}
			// Use more of the effects that change the song flow.
			switch data[4] >> 4 {
			case 0, 1, 2:
				n.EffectCmd, n.EffectData = fxExtendedEffects, 0x60|n.EffectData&0xf
			case 3:
				n.EffectCmd, n.EffectData = fxPositionJump, n.EffectData%fuzzPatterns
			case 4:
				n.EffectCmd = fxPatternBreak
			}
			if n.EffectCmd == fxExtendedEffects && n.EffectData>>4 == 0x6 {
				// Nested loops multiply, so large counts make valid songs extremely long.
				n.EffectData = 0x60 | n.EffectData&0xf%3
			}
			m.Patterns[data[0]%fuzzPatterns][data[1]%rowsPerPattern][data[0]>>4%fuzzChannels] = n
		}

		// A low rate has few samples in each tick.
		opts := &mixer.PlayerOptions{Interpolation: mixer.Hermite}
		if len(data)%2 != 0 {
			ramp := 5 * time.Millisecond
			opts.VolumeRamp = &ramp
		}
		p, err := NewPlayer(m, 500, opts)
		if err != nil {
			t.Fatal(err)
		}
		rows := 0
		p.SetLogger(func(format string, _ ...any) {
			if format == rowLogFormat {
				rows++
			}
		})
		buf := [][]float32{make([]float32, 512), make([]float32, 512)}
		for rows < maxFuzzRows {
			n, err := p.Process(buf)
			if !rendertest.Finite(buf[0][:n]) || !rendertest.Finite(buf[1][:n]) {
				t.Fatal("output is not finite")
			}
			if errors.Is(err, mixer.ErrEndOfSong) {
				return
			} else if err != nil {
				t.Fatal(err)
			}
		}
		t.Fatalf("song did not end after %d rows", rows)
	})
}
