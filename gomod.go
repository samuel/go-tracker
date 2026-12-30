// Package gomod loads module music (tracker) files and plays them in any supported format.
package gomod

import (
	"errors"
	"fmt"
	"io"

	"github.com/samuel/gomod/it"
	"github.com/samuel/gomod/mixer"
	"github.com/samuel/gomod/mod"
	"github.com/samuel/gomod/s3m"
	"github.com/samuel/gomod/xm"
)

// Module is a decoded song in any format.
type Module interface {
	// Format names the format and its variant, such as "MOD M.K.".
	Format() string
	// Title and InstrumentNames return printable text, without control characters.
	Title() string
	InstrumentNames() []string
	Channels() int
	PatternCount() int
	OrderCount() int
	// EffectsUsed returns the effects in the patterns in the format's own notation.
	EffectsUsed() []string
	NewPlayer(outputSampleRate int, opts *mixer.PlayerOptions) (mixer.Player, error)
}

// Player renders a song.
type Player = mixer.Player

// Load decodes a MOD, S3M, XM, or IT module, detecting its format. Sample data is oversampled by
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
	if xm.IsXM(header[:n]) {
		m, err := xm.Decode(r, oversample)
		if err != nil {
			return nil, err
		}
		return m, nil
	}
	if it.IsIT(header[:n]) {
		m, err := it.Decode(r, oversample)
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
