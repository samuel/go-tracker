package mixer

import (
	"fmt"
	"testing"
)

type nopSequencer struct{}

func (nopSequencer) Tick() error { return nil }

// BenchmarkProcess mixes a second of audio, so 1e9 ns/op is the limit for real-time playback.
func BenchmarkProcess(b *testing.B) {
	const rate = 44100
	for _, bb := range []struct {
		name           string
		voices, active int
		delta          float64
	}{
		{"interpolating", 128, 128, 0.4},
		{"decimating", 64, 64, 2.3},
		{"decimating", 128, 128, 2.3},
		{"idle", 256, 1, 0.4},
	} {
		for _, mode := range []Interpolation{Linear, Sinc} {
			b.Run(fmt.Sprintf("%s/%d voices/mode %d", bb.name, bb.voices, mode), func(b *testing.B) {
				m, err := NewMixer(rate, bb.voices, 125, &PlayerOptions{Interpolation: mode})
				if err != nil {
					b.Fatal(err)
				}
				sample := sineSample(4096)
				for i := range bb.active {
					v := m.Voice(i)
					v.Trigger(Sample{Left: sample}, 0, len(sample))
					v.SetLoop(Sample{Left: sample}, 0, len(sample))
					v.SetDelta(bb.delta + float64(i)*0.013)
					v.SetVolume(0.5)
					v.SetGains(0.5, 0.5)
				}
				out := [][]float32{make([]float32, rate), make([]float32, rate)}
				for b.Loop() {
					if _, err := m.Process(out, nopSequencer{}); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
