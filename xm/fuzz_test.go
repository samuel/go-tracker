package xm

import (
	"errors"
	"math/rand/v2"
	"testing"

	"github.com/samuel/gomod/internal/rendertest"
	"github.com/samuel/gomod/mixer"
)

const (
	fuzzChannels = 3
	fuzzPatterns = 3
	fuzzRows     = 40
	// fuzzNoteSize is the number of input bytes for each note.
	fuzzNoteSize = 7
	// maxFuzzRows is more rows than pattern loops play in a short song.
	maxFuzzRows = 100_000
)

// FuzzPlayer plays songs with arbitrary notes and envelopes and checks that they end.
func FuzzPlayer(f *testing.F) {
	for seed := range uint64(500) {
		r := rand.New(rand.NewPCG(seed, 0))
		data := make([]byte, 40*fuzzNoteSize)
		for i := range data {
			data[i] = byte(r.Uint32())
		}
		f.Add(r.Uint32(), data)
	}
	f.Fuzz(func(t *testing.T, flags uint32, data []byte) {
		patterns := make([][][]Note, fuzzPatterns)
		for i := range patterns {
			// The patterns have different lengths, so that a break can go past the end.
			patterns[i] = newPattern(fuzzRows>>i, fuzzChannels)
		}
		m := testModule(patterns...)
		m.Orders = []int{0, 1, fuzzPatterns, 2}
		m.LinearPeriods = flags&1 != 0
		short, pingPong, unlooped := testInstrumentWith(1), testInstrumentWith(600), testInstrumentWith(300)
		pingPong.Samples[0].PingPong = true
		unlooped.Samples[0].Loop = false
		unlooped.Samples[0].RelativeNote = int8(flags >> 24)
		envelope := func(seed uint32) Envelope {
			e := Envelope{
				Count: int(seed % (envelopePoints + 1)), Flags: uint8(seed >> 4), Sustain: uint8(seed>>8) % 16,
				LoopStart: uint8(seed>>12) % envelopePoints, LoopEnd: uint8(seed>>16) % envelopePoints,
			}
			for i := range e.Points {
				e.Points[i] = EnvelopePoint{Tick: uint16(seed >> i & 0x1F), Value: uint8(seed>>(i+5)) % 65}
			}
			return e
		}
		short.VolumeEnvelope, short.PanEnvelope = envelope(flags), envelope(flags*7)
		pingPong.PanEnvelope = envelope(flags * 3)
		pingPong.VibratoDepth, pingPong.VibratoRate, pingPong.VibratoSweep = 15, uint8(flags>>3), uint8(flags>>11)
		pingPong.VibratoType = uint8(flags>>1) % 4
		m.Instruments = []*Instrument{short, pingPong, unlooped, {}}
		for ; len(data) >= fuzzNoteSize; data = data[fuzzNoteSize:] {
			n := Note{
				Note: data[2] % (NoteOff + 1), Instrument: data[3] % 8, Volume: data[4],
				Effect: data[5] % (maxEffect + 1), Param: data[6],
			}
			// Use more of the effects that change the song flow.
			switch data[5] >> 5 {
			case 0:
				n.Effect, n.Param = fxExtended, exLoop<<4|n.Param&0xF
			case 1:
				n.Effect, n.Param = fxJump, n.Param%5
			case 2:
				n.Effect = fxBreak
			case 3:
				n.Effect, n.Param = fxExtended, exPatternDelay<<4|n.Param&0xF
			}
			if n.Effect == fxSpeed && n.Param < minTempo {
				n.Param %= 8
			}
			pattern := patterns[data[0]%fuzzPatterns]
			pattern[int(data[1])%len(pattern)][data[0]>>4%fuzzChannels] = n
		}

		// A low rate has few samples in each tick.
		p, err := NewPlayer(m, 500, &mixer.PlayerOptions{Interpolation: mixer.Hermite})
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
