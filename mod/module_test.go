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

func TestFormat(t *testing.T) {
	for _, tt := range []struct{ typ, want string }{
		{"M.K.", "MOD M.K."},
		{"8CHN", "MOD 8CHN"},
		{"\x00\x12ab", "MOD"},
		{"", "MOD"},
	} {
		if got := (&Mod{Type: tt.typ}).Format(); got != tt.want {
			t.Errorf("Format() with type %q = %q, want %q", tt.typ, got, tt.want)
		}
	}
}
