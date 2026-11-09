// Package gomod loads module music (tracker) files and plays them in any supported format.
package gomod

import (
	"io"

	"github.com/samuel/gomod/mixer"
	"github.com/samuel/gomod/mod"
)

// Module is a decoded song in any format.
type Module interface {
	// Format names the format and its variant, such as "MOD M.K.".
	Format() string
	Title() string
	Channels() int
	InstrumentNames() []string
	PatternCount() int
	OrderCount() int
	// EffectsUsed returns the effects in the patterns in the format's own notation.
	EffectsUsed() []string
	NewPlayer(outputSampleRate int, opts *mixer.PlayerOptions) (mixer.Player, error)
}

// Player renders a song.
type Player = mixer.Player

// Load decodes a module, detecting its format. Sample data is oversampled by oversample (1 or
// 2).
func Load(r io.ReadSeeker, oversample int) (Module, error) {
	m, err := mod.DecodeMod(r, oversample)
	if err != nil {
		return nil, err
	}
	return m, nil
}
