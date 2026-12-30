package it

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

const openMPTDir = "../testdata/it"

func loadOpenMPT(t *testing.T, name string) *Module {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(openMPTDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return decodeBytes(t, b, 1)
}

// TestIT2State compares the state of every note on every tick with it2play. it2play.txt has a checksum of it
// for each file.
func TestIT2State(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(openMPTDir, "it2play.txt"))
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
				if err := p.mixer.SkipTick(p); err != nil {
					t.Fatal(err)
				}
				state = fmt.Appendf(state[:0], "%d %d %d %d", p.pattern, p.currentRow, p.tempo, p.globalVolume)
				for i := range p.slots {
					s := &p.slots[i]
					if s.flags&slotOn == 0 {
						continue
					}
					muted := 0
					if s.flags&slotMuted != 0 {
						muted = 1
					}
					state = fmt.Appendf(state, " %d:%d,%d,%d,%d,%d,%d",
						i, s.host, s.sampleNumber+1, s.finalVolume, s.finalPan, s.frequency, muted)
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
	const rate = 44100
	silent := map[string]bool{
		"EnvOffLength.it": true, "globalvol-invalid.it": true, "InitialNoteMemory.it": true,
		"InitialNoteMemoryInstrMode.it": true, "macro-lastnote.it": true, "MacroExtendedParam.it": true,
		"MultisampleVolumeSwitch.it": true, "MultiZxx.it": true, "NoteOffInstr.it": true, "OffsetWithInstr.it": true,
		"PanbrelloHold.it": true, "PanReset.it": true, "PanResetInstr.it": true, "PitchPanReset.it": true,
		"PortaResetAfterRetrigger.it": true, "S7B_StillAppliesFilter.it": true, "SlideDelay.it": true,
		"StoppedInstrSwap.it": true, "SwapNNA.it": true, "swing2.it": true, "VibratoSweep0.it": true,
		"VolColMemory.it": true, "VolColNoSlideMemoryPropagation.it": true, "Volume-Macro-Letters.it": true,
	}
	files, err := filepath.Glob(openMPTDir + "/*.it")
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
			left, right := rendertest.Render(t, p, rate, 120)
			if !rendertest.Finite(left) || !rendertest.Finite(right) {
				t.Fatal("output is not finite")
			}
			level := max(rendertest.RMS(left), rendertest.RMS(right))
			if quiet := level < 0.004; quiet != silent[name] {
				t.Errorf("RMS %.5f, want silent: %v", level, silent[name])
			}
		})
	}
}
