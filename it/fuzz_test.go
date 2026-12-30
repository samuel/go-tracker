package it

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

// FuzzPlayer plays songs with arbitrary notes and instruments and checks that they end.
func FuzzPlayer(f *testing.F) {
	for seed := range uint64(500) {
		r := rand.New(rand.NewPCG(seed, 0))
		data := make([]byte, 40*fuzzNoteSize)
		for i := range data {
			data[i] = byte(r.Uint32())
		}
		f.Add(r.Uint32(), data)
	}
	f.Fuzz(func(t *testing.T, seed uint32, data []byte) {
		patterns := make([][][]Note, fuzzPatterns)
		for i := range patterns {
			// The patterns have different lengths, so that a break can go past the end.
			patterns[i] = newPattern(fuzzRows>>i, fuzzChannels)
		}
		m := testModule(patterns...)
		m.Orders = []int{0, 1, OrderSkip, 2}
		m.Flags = uint16(seed)&(FlagLinear|FlagInstruments|FlagOldEffects|FlagCompatGxx|FlagExtendedFilter) | FlagStereo
		m.Samples = fuzzSamples(seed)
		envelope := func(seed uint32) Envelope {
			e := Envelope{
				Count: int(seed % (envelopePoints + 1)), Flags: uint8(seed >> 4),
				LoopStart: uint8(seed>>12) % envelopePoints, LoopEnd: uint8(seed >> 16),
				SustainStart: uint8(seed>>8) % envelopePoints, SustainEnd: uint8(seed >> 20),
			}
			for i := range e.Points {
				e.Points[i] = EnvelopePoint{Tick: uint16(seed >> (i % 27) & 0x1F), Value: int8(seed>>(i%25)) % 33}
			}
			return e
		}
		for i := range uint32(3) {
			inst := testInstrument()
			for n := range inst.NoteMap {
				inst.NoteMap[n].Sample = uint8((uint32(n)/12 + i) % 6)
			}
			s := seed * (2*i + 1)
			inst.NewNote, inst.Check, inst.Action = NewNoteAction(s>>3&3), DuplicateCheck(s>>5&3), DuplicateAction(s>>7%3)
			inst.Fadeout, inst.PitchPan = uint16(s>>9&0x7FF), int8(s>>12)
			inst.RandomVolume, inst.RandomPan = uint8(s>>16)%101, uint8(s>>18)%65
			inst.HasCutoff, inst.Cutoff = s&1 != 0, uint8(s>>20)&0x7F
			inst.HasResonance, inst.Resonance = s&2 != 0, uint8(s>>22)&0x7F
			inst.VolumeEnvelope, inst.PanEnvelope, inst.PitchEnvelope = envelope(s), envelope(s*7), envelope(s*3)
			m.Instruments = append(m.Instruments, inst)
		}
		for ; len(data) >= fuzzNoteSize; data = data[fuzzNoteSize:] {
			n := Note{
				Note: data[2], Instrument: data[3] % 8, HasVolume: data[4]&1 != 0, Volume: data[4] % (volMax + 1),
				Command: data[5] % 27, Param: data[6],
			}
			if n.Note > NoteMax && n.Note < NoteFade {
				n.Note = NoteNone
			}
			// Use more of the effects that change the song flow.
			switch data[5] >> 5 {
			case 0:
				n.Command, n.Param = cmdSpecial, specialLoop<<4|n.Param&0xF
			case 1:
				n.Command, n.Param = cmdJump, n.Param%5
			case 2:
				n.Command = cmdBreak
			case 3:
				n.Command, n.Param = cmdSpecial, specialRowDelay<<4|n.Param&0xF
			}
			if n.Command == cmdSpeed {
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

// fuzzSamples returns samples with each kind of loop, and one without data.
func fuzzSamples(seed uint32) []*Sample {
	short, pingPong, unlooped, sustain := testSampleWith(1), testSampleWith(600), testSampleWith(300), testSampleWith(500)
	pingPong.Loop = newLoop(pingPong.Data, 100, 600, true, 1)
	pingPong.VibratoSpeed, pingPong.VibratoDepth = uint8(seed>>3), 64
	pingPong.VibratoRate, pingPong.VibratoType = uint8(seed>>11), uint8(seed>>1)&3
	unlooped.Loop = nil
	unlooped.C5Speed = seed >> (seed & 31)
	sustain.SustainLoop = newLoop(sustain.Data, 400, 450, seed&1 != 0, 1)
	sustain.Loop = newLoop(sustain.Data, 10, 200, seed&2 != 0, 1)
	return []*Sample{short, pingPong, unlooped, sustain, {}}
}
