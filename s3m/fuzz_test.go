package s3m

import (
	"errors"
	"math/rand/v2"
	"testing"
	"time"

	"samuelks.com/tracker/internal/rendertest"
	"samuelks.com/tracker/mixer"
)

const (
	fuzzChannels = 4
	fuzzPatterns = 3
	// fuzzNoteSize is the number of input bytes for each note.
	fuzzNoteSize = 7
	// maxFuzzRows is more rows than pattern loops play in a short song.
	maxFuzzRows = 100_000
)

// FuzzPlayer plays songs with arbitrary notes and flags and checks that they end.
func FuzzPlayer(f *testing.F) {
	for seed := range uint64(500) {
		r := rand.New(rand.NewPCG(seed, 0))
		data := make([]byte, 40*fuzzNoteSize)
		for i := range data {
			data[i] = byte(r.Uint32())
		}
		f.Add(uint16(r.Uint32()), data)
	}
	f.Fuzz(func(t *testing.T, flags uint16, data []byte) {
		noRate := rampInstrument(100, false)
		noRate.C2Spd = 0
		m := testModule(fuzzChannels, []*Instrument{
			rampInstrument(100, true), rampInstrument(600, false), noRate, {}, {Type: InstrumentAdLibMelody},
		}, make([][][]Note, fuzzPatterns)...)
		m.Flags = flags
		m.Instruments[1].RightSample = make([]float32, m.Instruments[1].Length)
		m.Orders = []int{0, OrderSkip, 1, 2, fuzzPatterns, OrderEnd, 0}
		for ; len(data) >= fuzzNoteSize; data = data[fuzzNoteSize:] {
			n := Note{
				Instrument: int(data[2] % 7),
				HasVolume:  data[2]&0x80 != 0,
				Volume:     int(data[6] % (MaxVolume + 1)),
				Command:    int(data[4] % 27),
				Info:       int(data[5]),
			}
			switch {
			case data[3] < 96:
				n.Note = NewNote(int(data[3]/12), int(data[3]%12))
			case data[3] < 120:
				n.Note = NoteCut
			}
			// Use more of the commands that change the song flow.
			switch data[4] >> 5 {
			case 0:
				n.Command, n.Info = cmdSpecial, 0xB0|n.Info&0xF
			case 1:
				n.Command, n.Info = cmdJump, n.Info%8
			case 2:
				n.Command = cmdBreak
			}
			m.Patterns[data[0]%fuzzPatterns][data[1]%RowsPerPattern][data[0]>>4%fuzzChannels] = n
		}

		// A low rate has few samples in each tick.
		opts := &mixer.PlayerOptions{Interpolation: mixer.Hermite}
		if flags&1 != 0 {
			ramp := 5 * time.Millisecond
			opts.VolumeRamp = &ramp
		}
		p, err := NewPlayer(m, 500, opts)
		if err != nil {
			t.Fatal(err)
		}
		rows := 0
		p.SetLogger(func(format string, _ ...any) {
			if format == mixer.RowLogFormat {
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
