//go:build golden

package gomod

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/samuel/gomod/mixer"
)

const (
	goldenRate = 44100
	// goldenSeconds limits the length of each render. The many XM and IT files get less.
	goldenSeconds      = 20
	goldenSecondsShort = 5
)

// TestGolden checks that the output for the files in testdata is bit-exact with stored renders.
// GOLDEN_DIR is the directory of the raw float32 renders, and GOLDEN_WRITE=1 writes them
// instead of comparing.
func TestGolden(t *testing.T) {
	dir := os.Getenv("GOLDEN_DIR")
	if dir == "" {
		t.Fatal("GOLDEN_DIR not set")
	}
	write := os.Getenv("GOLDEN_WRITE") == "1"
	if write {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filepath.Glob("testdata/*/*.*")
	if err != nil {
		t.Fatal(err)
	}
	// These files are rendered in every mode and oversampling ratio, and the rest in two
	// combinations that cover both ratios.
	full := map[string]bool{"PortaSwapPT.mod": true, "PortaAfterArp.s3m": true}
	renders := 0
	for _, file := range files {
		base := filepath.Base(file)
		if ext := filepath.Ext(file); ext == ".md" || ext == ".txt" {
			continue
		}
		for name, mode := range mixer.InterpolationFromName {
			for _, oversample := range []int{1, 2} {
				if !full[base] && (name != "linear" || oversample != 1) && (name != "sinc" || oversample != 2) {
					continue
				}
				renders++
				t.Run(fmt.Sprintf("%s/%s/%d", base, name, oversample), func(t *testing.T) {
					t.Parallel()
					out := renderGolden(t, file, mode, oversample)
					path := filepath.Join(dir, fmt.Sprintf("%s.%s.%d.f32", base, name, oversample))
					if write {
						writeGolden(t, path, out)
					} else {
						compareGolden(t, path, out)
					}
				})
			}
		}
	}
	if renders == 0 {
		t.Fatal("no files to render")
	}
}

// renderGolden returns interleaved stereo samples.
func renderGolden(t *testing.T, file string, mode mixer.Interpolation, oversample int) []float32 {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	m, err := Load(bytes.NewReader(b), oversample)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.NewPlayer(goldenRate, &mixer.PlayerOptions{Interpolation: mode})
	if err != nil {
		t.Fatal(err)
	}
	seconds := goldenSeconds
	if format := m.Format(); format == "XM" || format == "IT" {
		seconds = goldenSecondsShort
	}
	var out []float32
	buf := [][]float32{make([]float32, 4096), make([]float32, 4096)}
	for len(out) < 2*goldenRate*seconds {
		n, err := p.Process(buf)
		for i := range n {
			out = append(out, buf[0][i], buf[1][i])
		}
		if errors.Is(err, mixer.ErrEndOfSong) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func writeGolden(t *testing.T, path string, out []float32) {
	t.Helper()
	b := make([]byte, 4*len(out))
	for i, v := range out {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func compareGolden(t *testing.T, path string, out []float32) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 4*len(out) {
		t.Errorf("%d samples, want %d", len(out), len(b)/4)
	}
	first, maxDiff := -1, 0.0
	for i := range min(len(out), len(b)/4) {
		want := math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
		if math.Float32bits(out[i]) != math.Float32bits(want) {
			if first < 0 {
				first = i
			}
			maxDiff = max(maxDiff, math.Abs(float64(out[i]-want)))
		}
	}
	if first >= 0 {
		t.Errorf("not bit-exact from frame %d, max difference %g", first/2, maxDiff)
	}
}
