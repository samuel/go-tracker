package main

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/samuel/gomod/mixer"
	"samuelks.com/dsp/sampleio"
)

// sinePlayer is a gomod.Player that plays a sine with the given peak.
type sinePlayer struct {
	peak float64
	pos  int
	end  int
}

func (p *sinePlayer) Process(out [][]float32) (int, error) {
	for i := range out[0] {
		if p.pos >= p.end {
			return i, mixer.ErrEndOfSong
		}
		v := float32(p.peak * math.Sin(math.Pi/2*float64(p.pos)))
		out[0][i], out[1][i] = v, -v/2
		p.pos++
	}
	return len(out[0]), nil
}

func (p *sinePlayer) Seek(int, int) error        { return nil }
func (p *sinePlayer) SetLogger(mixer.LoggerFunc) {}

func TestWriteNormalizedWAV(t *testing.T) {
	for _, peak := range []float64{0, 0.1, 1, 3.5} {
		path := filepath.Join(t.TempDir(), "out.wav")
		gain, err := normalizeGain(&sinePlayer{peak: peak, end: 10000})
		if err != nil {
			t.Fatal(err)
		}
		if err := writeWAV(&sinePlayer{peak: peak, end: 10000}, path, gain); err != nil {
			t.Fatal(err)
		}
		r, err := sampleio.Open(path, sampleio.Layout{})
		if err != nil {
			t.Fatal(err)
		}
		buf := [][]float32{make([]float32, 10000), make([]float32, 10000)}
		n, err := r.ReadPlanar(buf)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if n != len(buf[0]) {
			t.Fatalf("peak %v: read %d samples, want %d", peak, n, len(buf[0]))
		}
		var got float64
		for i := range n {
			got = max(got, math.Abs(float64(buf[0][i])), math.Abs(float64(buf[1][i])))
		}
		want := 1.0
		if peak == 0 {
			want = 0
		}
		if math.Abs(got-want) > 1e-4 {
			t.Errorf("peak %v: normalized to %v, want %v", peak, got, want)
		}
	}
}
