package mod

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/samuel/gomod/mixer"
)

// Tests using the OpenMPT MOD test cases in testdata/mod. See testdata/mod/README.md.

const (
	openMPTDir        = "../testdata/mod"
	openMPTSampleRate = 44100
	// openMPTMaxSeconds bounds rendering in case a song never ends.
	openMPTMaxSeconds = 300
)

func loadOpenMPTCase(t *testing.T, name string) *Mod {
	t.Helper()
	f, err := os.Open(filepath.Join(openMPTDir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // read-only
	m, err := DecodeMod(f, 1)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// renderOpenMPTCase renders the song to the end and returns the left and right channels.
func renderOpenMPTCase(t *testing.T, p *Player) (left, right []float32) {
	t.Helper()
	buf := [][]float32{make([]float32, 4096), make([]float32, 4096)}
	for len(left) < openMPTSampleRate*openMPTMaxSeconds {
		n, err := p.Process(buf)
		left = append(left, buf[0][:n]...)
		right = append(right, buf[1][:n]...)
		if errors.Is(err, mixer.ErrEndOfSong) {
			return left, right
		} else if err != nil {
			t.Fatal(err)
		}
	}
	t.Fatalf("song did not end within %d seconds", openMPTMaxSeconds)
	return nil, nil
}

func rms(samples []float32) float64 {
	var sum float64
	for _, s := range samples {
		sum += float64(s) * float64(s)
	}
	return math.Sqrt(sum / float64(max(len(samples), 1)))
}

func peak(samples []float32) float64 {
	var p float64
	for _, s := range samples {
		p = max(p, math.Abs(float64(s)))
	}
	return p
}

// TestOpenMPTCasesRender checks that every test case decodes and renders to the end
// with finite output.
func TestOpenMPTCasesRender(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(openMPTDir, "*.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no test cases found")
	}
	for _, path := range files {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			p, err := NewPlayer(loadOpenMPTCase(t, name), openMPTSampleRate, nil)
			if err != nil {
				t.Fatal(err)
			}
			left, right := renderOpenMPTCase(t, p)
			for _, s := range slices.Concat(left, right) {
				if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
					t.Fatal("non-finite output")
				}
			}
		})
	}
}

// playedInstruments returns the names of the instruments playing at the start of each row.
func playedInstruments(t *testing.T, p *Player) [][]string {
	t.Helper()
	var rows [][]string
	p.SetLogger(func(format string, _ ...any) {
		if format != rowLogFormat {
			return
		}
		var names []string
		for _, ch := range p.channels {
			if ch.voice.Playing() && ch.instrument != nil {
				names = append(names, ch.instrument.Name)
			}
		}
		rows = append(rows, names)
	})
	var err error
	for i := 0; err == nil && i < 10000; i++ {
		err = p.Tick()
	}
	if !errors.Is(err, mixer.ErrEndOfSong) {
		t.Fatalf("err = %v, want mixer.ErrEndOfSong", err)
	}
	return rows
}

// TestOpenMPTPatternJump: a Bxx resets the row of a Dxx to its left, so the "success"
// sample plays and the "fail" sample never does.
func TestOpenMPTPatternJump(t *testing.T) {
	p, err := NewPlayer(loadOpenMPTCase(t, "PatternJump.mod"), openMPTSampleRate, nil)
	if err != nil {
		t.Fatal(err)
	}
	var success bool
	for _, names := range playedInstruments(t, p) {
		if slices.Contains(names, "fail") {
			t.Fatal(`"fail" sample played`)
		}
		success = success || slices.Contains(names, "success")
	}
	if !success {
		t.Error(`"success" sample never played`)
	}
}

// TestOpenMPTPatLoopBreak: a pattern break inside a pattern loop doesn't reset the loop
// counter. The loop body plays twice, then playback continues to the "Success" note on row 8.
func TestOpenMPTPatLoopBreak(t *testing.T) {
	p, err := NewPlayer(loadOpenMPTCase(t, "PatLoop-Break.mod"), openMPTSampleRate, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tickRows(p, 100000)
	if !errors.Is(err, mixer.ErrEndOfSong) {
		t.Fatalf("err = %v, want mixer.ErrEndOfSong", err)
	}
	loopBody := [][2]int{{0, 0}, {0, 1}, {0, 2}, {0, 3}, {1, 0}, {0, 4}, {0, 5}}
	want := slices.Concat(loopBody, loopBody)
	for r := 6; r <= 34; r++ {
		want = append(want, [2]int{0, r})
	}
	if !slices.Equal(rows, want) {
		t.Errorf("rows = %v, want %v", rows, want)
	}
}

// TestOpenMPTPTInstrVolume: an instrument number without a note applies the instrument
// and the next note plays it. The left channel mixes a sample with its negation and must be silent.
func TestOpenMPTPTInstrVolume(t *testing.T) {
	p, err := NewPlayer(loadOpenMPTCase(t, "PTInstrVolume.mod"), openMPTSampleRate, nil)
	if err != nil {
		t.Fatal(err)
	}
	left, _ := renderOpenMPTCase(t, p)
	if pk := peak(left); pk > 0.01 {
		t.Errorf("left channel peak = %.4f, want silence", pk)
	}

	// Without channel 3, channel 0 alone must be audible, so the silence above comes from
	// cancellation rather than nothing playing.
	m := loadOpenMPTCase(t, "PTInstrVolume.mod")
	for _, pat := range m.Patterns {
		for _, row := range pat {
			row[3] = Note{}
		}
	}
	p, err = NewPlayer(m, openMPTSampleRate, nil)
	if err != nil {
		t.Fatal(err)
	}
	left, _ = renderOpenMPTCase(t, p)
	if pk := peak(left); pk < 0.1 {
		t.Errorf("channel 0 alone: left channel peak = %.4f, want audible", pk)
	}
}

// TestOpenMPTDelayBreak: with EEx and Dxx on the same row, the break's target row is skipped.
func TestOpenMPTDelayBreak(t *testing.T) {
	p, err := NewPlayer(loadOpenMPTCase(t, "DelayBreak.mod"), openMPTSampleRate, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tickRows(p, 100000)
	if !errors.Is(err, mixer.ErrEndOfSong) {
		t.Fatalf("err = %v, want mixer.ErrEndOfSong", err)
	}
	want := [][2]int{{0, 0}, {0, 1}, {1, 1}, {1, 2}, {1, 3}}
	if !slices.Equal(rows, want) {
		t.Errorf("rows = %v, want %v", rows, want)
	}
}

// TestOpenMPTPTOffset: ProTracker adds the 9xx offset twice. The left channel plays the
// effect and the right channel the expected result, so with hard panning they match.
func TestOpenMPTPTOffset(t *testing.T) {
	pan := panningRange
	p, err := NewPlayer(loadOpenMPTCase(t, "ptoffset.mod"), openMPTSampleRate, &mixer.PlayerOptions{DefaultPan: &pan})
	if err != nil {
		t.Fatal(err)
	}
	left, right := renderOpenMPTCase(t, p)
	diff := make([]float32, len(left))
	for i := range left {
		diff[i] = left[i] - right[i]
	}
	if d, ref := rms(diff), rms(right); d > 0.01*ref {
		t.Errorf("RMS of left minus right = %.4f, want under 1%% of the right channel's %.4f", d, ref)
	}
}
