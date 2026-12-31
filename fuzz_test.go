package tracker

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"samuelks.com/tracker/internal/rendertest"
	"samuelks.com/tracker/it"
	"samuelks.com/tracker/mixer"
)

// FuzzLoad checks that any input decodes or returns an error, and that decoded songs play.
func FuzzLoad(f *testing.F) {
	files, err := filepath.Glob("testdata/*/*.*")
	if err != nil {
		f.Fatal(err)
	}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b, false)
		f.Add(b[:len(b)/2], true)
	}
	f.Fuzz(func(t *testing.T, b []byte, oversample bool) {
		ratio := 1
		if oversample {
			ratio = 2
		}
		m, err := Load(bytes.NewReader(b), ratio)
		if err != nil {
			return
		}
		m.EffectsUsed()
		m.InstrumentNames()
		if m, ok := m.(*it.Module); ok {
			m.MessageLines()
		}
		p, err := m.NewPlayer(1000, &mixer.PlayerOptions{Interpolation: mixer.Sinc})
		if err != nil {
			return
		}
		// Valid songs can be very long, so only the start is played.
		buf := [][]float32{make([]float32, 1000), make([]float32, 1000)}
		for range 60 {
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
	})
}
