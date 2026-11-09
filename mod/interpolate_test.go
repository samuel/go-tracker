package mod

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/samuel/gomod/mixer"
)

var allInterpolations = []mixer.Interpolation{mixer.ZeroHold, mixer.Linear, mixer.Hermite, mixer.Optimal, mixer.Sinc}

func TestOversampleFilter(t *testing.T) {
	// A constant followed by a sine with a period of 5 samples.
	sample := slices.Repeat([]float32{0.5}, 256)
	for i := range 256 {
		sample = append(sample, float32(0.9*math.Sin(2*math.Pi*float64(i)/5)))
	}
	inst := Instrument{Volume: 64, Length: len(sample), Sample: sample}
	data := encodeTestMod(t, 1, inst)
	m1, err := DecodeMod(bytes.NewReader(data), 1)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := DecodeMod(bytes.NewReader(data), 2)
	if err != nil {
		t.Fatal(err)
	}
	s1, s2 := m1.Instruments[0].Sample, m2.Instruments[0].Sample
	// The constant keeps its level away from the edges.
	for i := 100; i < 412; i++ {
		if math.Abs(float64(s2[i]-s1[0])) > 1e-4 {
			t.Fatalf("constant: sample[%d] = %v, want %v", i, s2[i], s1[0])
		}
	}
	// The original samples pass through unchanged.
	for i := 300; i < 450; i++ {
		if math.Abs(float64(s2[2*i]-s1[i])) > 1e-4 {
			t.Fatalf("sine: sample[%d] = %v, want %v", 2*i, s2[2*i], s1[i])
		}
	}
}

func TestManyChannelsFullScale(t *testing.T) {
	const channels = 32
	inst := &Instrument{Volume: 64, Length: 100, RepeatLength: 100, Sample: slices.Repeat([]float32{1}, 100)}
	notes := make([]Note, channels)
	for i := range notes {
		notes[i] = Note{Instrument: 1, Period: 113}
	}
	for _, mode := range allInterpolations {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			p := newTestPlayer(t, testMod(channels, []*Instrument{inst}, [][]Note{notes}), &mixer.PlayerOptions{Interpolation: mode})
			buf := [][]float32{make([]float32, 10000), make([]float32, 10000)}
			if _, err := p.Process(buf); err != nil {
				t.Fatal(err)
			}
			for _, b := range buf {
				for i, v := range b {
					if math.IsNaN(float64(v)) || math.Abs(float64(v)) >= 1 {
						t.Fatalf("sample %d = %v", i, v)
					}
				}
			}
		})
	}
}
