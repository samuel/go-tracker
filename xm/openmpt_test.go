package xm

import (
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samuel/gomod/internal/rendertest"
	"github.com/samuel/gomod/mixer"
)

const openMPTDir = "../testdata/xm"

func loadOpenMPT(t *testing.T, name string) *Module {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(openMPTDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return decodeBytes(t, b, 1)
}

// TestFT2State compares the volume, panning, and period of every channel on every tick with ft2play.
// ft2.txt has a checksum of them for each file.
func TestFT2State(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(openMPTDir, "ft2.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		var want uint32
		var ticks int
		var name string
		if _, err := fmt.Sscanf(line, "%x %d %s", &want, &ticks, &name); err != nil {
			t.Fatal(err)
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, err := NewPlayer(loadOpenMPT(t, name), 48000, &mixer.PlayerOptions{Loop: true})
			if err != nil {
				t.Fatal(err)
			}
			var got uint32
			var state []byte
			for range ticks {
				state = fmt.Appendf(state[:0], "%d %d", p.order, p.row)
				if err := p.Tick(); err != nil {
					t.Fatal(err)
				}
				for _, ch := range p.channels {
					state = fmt.Appendf(state, " %d,%d,%d", ch.finalVolume, ch.finalPan, ch.finalPeriod)
				}
				got = crc32.Update(got, crc32.IEEETable, append(state, '\n'))
			}
			if got != want {
				t.Errorf("checksum %08x, want %08x", got, want)
			}
		})
	}
}

// TestOpenMPTAudio renders every file to the end, and checks that the ones where channels cancel out
// are silent.
func TestOpenMPTAudio(t *testing.T) {
	const rate = 22050
	silent := map[string]bool{
		"BidiPrecision.xm": true, "DelayCombination.xm": true, "DelayVolume.xm": true, "E90.xm": true,
		"FineVol-LinkMem.xm": true, "PanSlideMem.xm": true, "PanSustainRelease.xm": true,
		"PortaResetDirection.xm": true, "SamplePortaInInstrument.xm": true, "SetEnvPos.xm": true,
	}
	files, err := filepath.Glob(openMPTDir + "/*.xm")
	if err != nil || len(files) == 0 {
		t.Fatalf("no test files: %v", err)
	}
	for _, path := range files {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, err := NewPlayer(loadOpenMPT(t, name), rate, nil)
			if err != nil {
				t.Fatal(err)
			}
			left, right := rendertest.Render(t, p, rate, 60)
			if !rendertest.Finite(left) || !rendertest.Finite(right) {
				t.Fatal("output is not finite")
			}
			// The samples in some files have a small offset.
			level := max(rendertest.RMS(left), rendertest.RMS(right))
			if quiet := level < 0.004; quiet != silent[name] {
				t.Errorf("RMS %.5f, want silent: %v", level, silent[name])
			}
		})
	}
}
