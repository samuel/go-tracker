// Package gomod loads module music (tracker) files and plays them in any supported format.
package gomod

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/samuel/gomod/mixer"
	"github.com/samuel/gomod/mod"
	"github.com/samuel/gomod/s3m"
)

// ErrUnsupportedFormat is returned by Load for module formats that it recognizes but can't play.
var ErrUnsupportedFormat = errors.New("gomod: unsupported format")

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

// Load decodes a MOD or S3M module, detecting its format. Sample data is oversampled by
// oversample (1 or 2). It returns ErrUnsupportedFormat for XM and IT files.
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
	// XM and IT files must not reach the MOD decoder, which also reads files without a signature.
	switch {
	case bytes.HasPrefix(header[:n], []byte("Extended Module: ")):
		return nil, fmt.Errorf("%w: XM", ErrUnsupportedFormat)
	case bytes.HasPrefix(header[:n], []byte("IMPM")):
		return nil, fmt.Errorf("%w: IT", ErrUnsupportedFormat)
	}
	m, err := mod.DecodeMod(r, oversample)
	if err != nil {
		return nil, err
	}
	return m, nil
}
