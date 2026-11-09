// Package gomod loads module music (tracker) files and plays them in any supported format.
package gomod

import (
	"errors"
	"fmt"
	"io"

	"github.com/samuel/gomod/mixer"
	"github.com/samuel/gomod/mod"
	"github.com/samuel/gomod/s3m"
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

// Load decodes a MOD or S3M module, detecting its format. Sample data is oversampled by
// oversample (1 or 2).
func Load(r io.ReadSeeker, oversample int) (Module, error) {
	header := make([]byte, 0x60)
	n, err := io.ReadFull(r, header)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("gomod: read failed: %w", err)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("gomod: seek failed: %w", err)
	}
	if s3m.IsS3M(header[:n]) {
		m, err := s3m.Decode(r, oversample)
		if err != nil {
			return nil, err
		}
		return m, nil
	}
	m, err := mod.DecodeMod(r, oversample)
	if err != nil {
		return nil, err
	}
	return m, nil
}
