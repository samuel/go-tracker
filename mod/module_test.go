package mod

import (
	"slices"
	"testing"
)

func TestEffectsUsed(t *testing.T) {
	m := testMod(4, []*Instrument{testInstrument()}, [][]Note{
		{{EffectCmd: 0}, {EffectCmd: 0, EffectData: 0x37}, {EffectCmd: 0xf, EffectData: 6}, {EffectCmd: 0xe, EffectData: 0x92}},
		{{EffectCmd: 0xa, EffectData: 1}, {EffectCmd: 0xe, EffectData: 0x01}, {EffectCmd: 0xf, EffectData: 3}},
	})
	if got, want := m.EffectsUsed(), []string{"0", "A", "E0", "E9", "F"}; !slices.Equal(got, want) {
		t.Errorf("EffectsUsed() = %q, want %q", got, want)
	}
}
