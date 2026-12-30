package s3m

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/samuel/gomod/internal/rendertest"
	"github.com/samuel/gomod/mixer"
)

// Tests using the OpenMPT S3M test cases in testdata/s3m. See testdata/s3m/README.md.

const (
	openMPTDir        = "../testdata/s3m"
	openMPTSampleRate = 44100
	// openMPTMaxSeconds bounds rendering in case a song never ends.
	openMPTMaxSeconds = 120
)

func loadOpenMPTCase(t *testing.T, name string) *Module {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(openMPTDir, name))
	if err != nil {
		t.Fatal(err)
	}
	m, err := Decode(bytes.NewReader(b), 1)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func renderOpenMPTCase(t *testing.T, m *Module, opts *mixer.PlayerOptions) (left, right []float32) {
	t.Helper()
	p, err := NewPlayer(m, openMPTSampleRate, opts)
	if err != nil {
		t.Fatal(err)
	}
	return rendertest.Render(t, p, openMPTSampleRate, openMPTMaxSeconds)
}

// TestOpenMPTCasesRender checks that every test case decodes and renders to the end with
// finite output.
func TestOpenMPTCasesRender(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join(openMPTDir, "*.s3m"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no test cases found")
	}
	for _, path := range files {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			left, right := renderOpenMPTCase(t, loadOpenMPTCase(t, name), nil)
			if !rendertest.Finite(left) || !rendertest.Finite(right) {
				t.Fatal("non-finite output")
			}
		})
	}
}

// TestOpenMPTSilent checks the cases that play a sample against its negation, or otherwise
// stay silent when played correctly. Each also renders with a change that makes it audible,
// so the silence comes from correct playback rather than nothing playing.
func TestOpenMPTSilent(t *testing.T) {
	t.Parallel()
	muteChannel1 := func(m *Module) {
		for _, pat := range m.Patterns {
			for _, row := range pat {
				row[1] = Note{}
			}
		}
	}
	for _, tt := range []struct {
		name    string
		audible func(*Module)
	}{
		// Offsets are remembered but don't add up, so every note starts in the sample's
		// silent part.
		{"OxxMemory.s3m", func(m *Module) {
			for _, pat := range m.Patterns {
				for _, row := range pat {
					for i := range row {
						if row[i].Command == cmdOffset {
							row[i].Command, row[i].Info = 0, 0
						}
					}
				}
			}
		}},
		// Kxy and Lxy don't run on tick 0.
		{"NoCombinedSlidesOnFirstTick-Fast.s3m", muteChannel1},
		{"NoCombinedSlidesOnFirstTick-Normal.s3m", muteChannel1},
		// H and U share vibrato memory, so K plays a normal vibrato after U.
		{"VibratoTypeChange.s3m", muteChannel1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			left, right := renderOpenMPTCase(t, loadOpenMPTCase(t, tt.name), nil)
			if pk := max(rendertest.Peak(left), rendertest.Peak(right)); pk > 0.01 {
				t.Errorf("peak %.4f, want silence", pk)
			}
			m := loadOpenMPTCase(t, tt.name)
			tt.audible(m)
			left, right = renderOpenMPTCase(t, m, nil)
			if pk := max(rendertest.Peak(left), rendertest.Peak(right)); pk < 0.05 {
				t.Errorf("changed module: peak %.4f, want audible", pk)
			}
		})
	}
}

// TestOpenMPTLeftEqualsRight checks the cases where the left channel plays the effect and the
// right channel the expected result.
func TestOpenMPTLeftEqualsRight(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"OxxMemoryWithRetrig.s3m", // Oxx memory with and without instruments, and Qxy
		"PeriodLimit.s3m",         // periods clamp to 64, and period 0 stops the channel
		"RetrigAfterNoteCut.s3m",  // Qxy doesn't retrigger a cut note
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			left, right := renderOpenMPTCase(t, loadOpenMPTCase(t, name), nil)
			ref := rendertest.RMS(right)
			if ref < 0.01 {
				t.Fatalf("right channel RMS %.4f, want audible", ref)
			}
			if d := rendertest.RMS(rendertest.Diff(left, right)); d > 0.01*ref {
				t.Errorf("RMS of left minus right %.4f, want under 1%% of the right channel's %.4f", d, ref)
			}
		})
	}
}

// TestOpenMPTReferenceRenders compares the left channel with an ST3 render stored as a sample
// on the right channel. The renders differ in resampling, so the test compares the strongest
// frequency and when sound plays.
func TestOpenMPTReferenceRenders(t *testing.T) {
	t.Parallel()
	const tick125 = openMPTSampleRate * 60 / (24 * 125)
	for _, tt := range []struct {
		name string
		opts *mixer.PlayerOptions
		// samples limits the comparison to the part the reference covers.
		samples   int
		pitch     bool
		gateRatio float64
	}{
		// Portamento after an arpeggio slides from the last arpeggio note.
		{"PortaAfterArp.s3m", nil, 0, true, 0.95},
		// Periods clamp to 32767. The first sample is meant to play without interpolation, and
		// the references cover rows 0 to 39 at tempo 48.
		{"PeriodLimitUpper.s3m", &mixer.PlayerOptions{Interpolation: mixer.ZeroHold}, 40 * 6 * (openMPTSampleRate * 60 / (24 * 48)), true, 0},
		// Only the first SEx on a row counts. The reference covers rows 0 to 5 (54 ticks); the
		// rest is an Impulse Tracker reference for S6x, which ST3 doesn't have.
		{"PatternDelays.s3m", nil, 54 * tick125, false, 0.95},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			left, right := renderOpenMPTCase(t, loadOpenMPTCase(t, tt.name), tt.opts)
			if tt.samples > 0 {
				left, right = left[:min(len(left), tt.samples)], right[:min(len(right), tt.samples)]
			}
			if tt.pitch {
				agree, total := rendertest.PitchAgreement(left, right, 4096, 0.02)
				if total < 10 || float64(agree) < 0.9*float64(total) {
					t.Errorf("strongest frequency agrees in %d of %d windows, want at least 90%%", agree, total)
				}
			}
			if tt.gateRatio > 0 {
				if got := rendertest.GateAgreement(left, right, openMPTSampleRate/50, 0.05); got < tt.gateRatio {
					t.Errorf("sound plays in the same 20 ms windows %.0f%% of the time, want %.0f%%", got*100, tt.gateRatio*100)
				}
			}
		})
	}
}

// TestOpenMPTParamMemory: each command with a parameter of 00 on channel 0 matches channel 1,
// which spells out the remembered parameter. D, E, F, I, J, K, L, Q, R, and S share one
// memory; H and U have their own, and H's parameter also feeds R's. In ST3.21 only H's speed
// comes from memory, so H80 (pattern 1, row 9) is a vibrato of depth 0 unlike H88, and the
// pitch differs until the next note.
func TestOpenMPTParamMemory(t *testing.T) {
	t.Parallel()
	p, err := NewPlayer(loadOpenMPTCase(t, "ParamMemory.s3m"), openMPTSampleRate, nil)
	if err != nil {
		t.Fatal(err)
	}
	for tick := 0; ; tick++ {
		err := p.Tick()
		if errors.Is(err, mixer.ErrEndOfSong) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		a, b := p.channels[0], p.channels[1]
		pitchDiffers := p.pattern == 1 && p.row >= 9 && p.row < 19
		if (!pitchDiffers && (a.period != b.period || a.hz != b.hz)) || a.volume != b.volume || a.voice.Pos() != b.voice.Pos() {
			t.Fatalf("tick %d (order %d row %d): channel 0 period %d volume %d pos %v, channel 1 period %d volume %d pos %v",
				tick, p.ord-1, p.row, a.period, a.volume, a.voice.Pos(), b.period, b.volume, b.voice.Pos())
		}
	}
}

// TestOpenMPTNOP: an empty command with a nonzero parameter still sets the parameter memory,
// so the J00 that follows plays a J37 arpeggio. The channel is AdLib, so the test checks the
// state rather than the output.
func TestOpenMPTNOP(t *testing.T) {
	t.Parallel()
	m := loadOpenMPTCase(t, "NOP.s3m")
	p, err := NewPlayer(m, openMPTSampleRate, nil)
	if err != nil {
		t.Fatal(err)
	}
	tickN(t, p, m.InitialSpeed+1)
	if ch := p.channels[0]; ch.cmd != cmdArpeggio || ch.info != 0x37 {
		t.Errorf("row 1: command %d parameter %#x, want J37", ch.cmd, ch.info)
	}
}

// TestOpenMPTFreqLimits: sliding the period up to 0 stops the note, but sliding it down stops
// at the maximum period and keeps playing.
func TestOpenMPTFreqLimits(t *testing.T) {
	t.Parallel()
	m := loadOpenMPTCase(t, "FreqLimits.s3m")
	p, err := NewPlayer(m, openMPTSampleRate, nil)
	if err != nil {
		t.Fatal(err)
	}
	ticks := m.InitialSpeed
	tickN(t, p, 16*ticks)
	if ch := p.channels[0]; ch.hz != 0 {
		t.Errorf("after F10: rate %d Hz, want 0", ch.hz)
	}
	tickN(t, p, 48*ticks-1)
	if ch := p.channels[0]; ch.period != maxPeriod || ch.hz != st3Clock/maxPeriod {
		t.Errorf("after E40: period %d rate %d Hz, want %d, %d", ch.period, ch.hz, maxPeriod, st3Clock/maxPeriod)
	}
}

// TestOpenMPTLoopReset: each new pattern resets the pattern loop start, so each time pattern
// 1 plays its SB3 loops from row 0 and seven notes play.
func TestOpenMPTLoopReset(t *testing.T) {
	t.Parallel()
	m := loadOpenMPTCase(t, "LoopReset.s3m")
	notes := map[int]int{}
	for _, row := range playSong(t, m, nil, 100000).rows {
		ord, r := row[0], row[1]
		if m.Orders[ord] == 1 && m.Patterns[1][r][0].Note != NoteNone {
			notes[ord]++
		}
	}
	for _, ord := range []int{1, 3} {
		if notes[ord] != 7 {
			t.Errorf("order %d: %d notes, want 7", ord, notes[ord])
		}
	}
}
