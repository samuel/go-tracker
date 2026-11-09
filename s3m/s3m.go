// Package s3m decodes Scream Tracker 3 (S3M) modules.
package s3m

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/samuel/gomod/mixer"
	"samuelks.com/dsp/dsp"
	"samuelks.com/dsp/dsp/encoding"
)

var ErrInvalidFormat = errors.New("s3m: invalid format")

const (
	headerSize      = 0x60
	instrumentSize  = 0x50
	maxOrders       = 256
	maxInstruments  = 256
	maxPatterns     = 256
	maxChannels     = 32
	maxSampleFrames = 16 << 20
	maxFileSize     = 256 << 20
	// RowsPerPattern is the number of rows in every S3M pattern.
	RowsPerPattern = 64
	// MaxVolume is the largest sample, volume column, and global volume value.
	MaxVolume = 64
	// panTableMarker in the header means a channel pan table follows the parapointers.
	panTableMarker = 252
)

// Order list markers.
const (
	OrderSkip = 254 // skipped during playback
	OrderEnd  = 255 // end of the song
)

// Header flags.
const (
	FlagST2Vibrato  = 0x01
	FlagST2Tempo    = 0x02
	FlagAmigaSlides = 0x04
	FlagVolumeOpt   = 0x08
	FlagAmigaLimits = 0x10
	FlagSBFilter    = 0x20
	FlagST300Slides = 0x40
	FlagCustomData  = 0x80
)

// Instrument types.
const (
	InstrumentEmpty  = 0
	InstrumentSample = 1
	// Types 2 to 7 are AdLib melody and percussion instruments.
	InstrumentAdLibMelody = 2
	InstrumentAdLibHiHat  = 7
)

// Sample flags.
const (
	sampleLoop   = 0x01
	sampleStereo = 0x02
	sample16Bit  = 0x04
)

// Module is a decoded S3M file.
type Module struct {
	Name string
	// Version is the Cwt/v field: the tracker (high nibble) and its version.
	Version uint16
	Flags   uint16
	// FileFormat is the ffi field: 1 for signed samples, 2 for unsigned.
	FileFormat   uint16
	GlobalVolume int // 0–64
	InitialSpeed int
	InitialTempo int
	// MasterVolume is the master volume without the stereo bit.
	MasterVolume int
	Stereo       bool
	// ChannelSettings holds the settings of each channel, up to the last enabled one.
	ChannelSettings []Channel
	// Orders holds pattern numbers, OrderSkip, and OrderEnd.
	Orders      []int
	Instruments []*Instrument // instrument n is Instruments[n-1]
	Patterns    [][][]Note    // pattern, row, channel
	// Upsampling is the oversample ratio applied to the sample data.
	Upsampling int
}

// Channel is a channel's setting from the header.
type Channel struct {
	// Setting is the raw channel setting: 0–7 left, 8–15 right, and 16–31 AdLib, with bit 7
	// set when the channel is disabled.
	Setting  byte
	Disabled bool
	// Pan is the default pan from 0 (left) to 15 (right).
	Pan int
}

// AdLib reports whether the channel plays AdLib instruments.
func (c Channel) AdLib() bool { return c.Setting&0x7f >= 16 }

// Instrument is a sample or AdLib instrument.
type Instrument struct {
	Type     int
	Filename string
	Name     string
	Volume   int // 0–64
	C2Spd    int // playback rate of C-4 in Hz
	// Length, LoopStart, and LoopEnd are in sample frames, multiplied by the module's
	// Upsampling. Loop is false when the file's loop points are invalid.
	Length    int
	Loop      bool
	LoopStart int
	LoopEnd   int
	// Stereo and Bits16 describe the stored data. Only the left channel of a stereo sample
	// is kept.
	Stereo bool
	Bits16 bool
	Sample []float32
	// AdLib holds the 12 OPL register bytes of an AdLib instrument.
	AdLib [12]byte
}

// IsAdLib reports whether the instrument is an AdLib instrument.
func (inst *Instrument) IsAdLib() bool {
	return inst.Type >= InstrumentAdLibMelody && inst.Type <= InstrumentAdLibHiHat
}

// Special note values.
const (
	NoteNone = 0
	NoteCut  = 255
)

// Note is one pattern cell. The zero value is empty.
type Note struct {
	// Note is NoteNone, NoteCut, or 1 + octave*12 + semitone.
	Note       int
	Instrument int // 0 for none
	HasVolume  bool
	Volume     int // 0–64
	// Command is 0 for none, or 1 to 26 for A to Z.
	Command int
	Info    int
}

// NewNote returns the note value for octave (0–7) and semitone (0–11).
func NewNote(octave, semitone int) int { return 1 + octave*12 + semitone }

// Octave returns the octave of a note value.
func (n Note) Octave() int { return (n.Note - 1) / 12 }

// Semitone returns the semitone (0–11) of a note value.
func (n Note) Semitone() int { return (n.Note - 1) % 12 }

func (n Note) String() string {
	var note string
	switch n.Note {
	case NoteNone:
		note = "..."
	case NoteCut:
		note = "^^^"
	default:
		note = fmt.Sprintf("%s%d", noteNames[n.Semitone()], n.Octave())
	}
	inst := ".."
	if n.Instrument != 0 {
		inst = fmt.Sprintf("%02d", n.Instrument)
	}
	vol := ".."
	if n.HasVolume {
		vol = fmt.Sprintf("%02d", n.Volume)
	}
	fx := "..."
	if n.Command != 0 {
		fx = fmt.Sprintf("%c%02X", 'A'+n.Command-1, n.Info)
	}
	return note + " " + inst + " " + vol + " " + fx
}

var noteNames = [12]string{"C-", "C#", "D-", "D#", "E-", "F-", "F#", "G-", "G#", "A-", "A#", "B-"}

// Decode reads an S3M file. Sample data is oversampled by a ratio of 1 or 2 (0 means 1). On an
// error the partly decoded module is returned with it.
func Decode(r io.ReadSeeker, oversample int) (*Module, error) {
	if oversample == 0 {
		oversample = 1
	}
	if oversample != 1 && oversample != 2 {
		return nil, fmt.Errorf("s3m: unsupported oversample ratio %d", oversample)
	}
	size, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("s3m: seek failed: %w", err)
	}
	if size < headerSize {
		return nil, ErrInvalidFormat
	}
	if size > maxFileSize {
		return nil, fmt.Errorf("s3m: file size %d is over the limit of %d bytes", size, maxFileSize)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("s3m: seek failed: %w", err)
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, fmt.Errorf("s3m: read failed: %w", err)
	}
	return decode(b, oversample)
}

// IsS3M reports whether header, the start of a file, has the S3M signature.
func IsS3M(header []byte) bool {
	return len(header) >= headerSize && string(header[0x2c:0x30]) == "SCRM" && header[0x1d] == 16
}

func decode(b []byte, oversample int) (*Module, error) {
	if !IsS3M(b) {
		return nil, ErrInvalidFormat
	}
	le := binary.LittleEndian
	numOrders := int(le.Uint16(b[0x20:]))
	numInstruments := int(le.Uint16(b[0x22:]))
	numPatterns := int(le.Uint16(b[0x24:]))
	if numOrders > maxOrders || numInstruments > maxInstruments || numPatterns > maxPatterns {
		return nil, fmt.Errorf("s3m: too many orders (%d), instruments (%d), or patterns (%d)",
			numOrders, numInstruments, numPatterns)
	}
	m := &Module{
		Name:         cString(b[:28]),
		Flags:        le.Uint16(b[0x26:]),
		Version:      le.Uint16(b[0x28:]),
		GlobalVolume: min(int(b[0x30]), MaxVolume),
		InitialSpeed: int(b[0x31]),
		InitialTempo: int(b[0x32]),
		MasterVolume: int(b[0x33] & 0x7f),
		Stereo:       b[0x33]&0x80 != 0,
		FileFormat:   le.Uint16(b[0x2a:]),
		Upsampling:   oversample,
	}
	// ffi 1 is signed; ST3 reads anything else as unsigned.
	signed := m.FileFormat == 1

	ordersAt := headerSize
	insPtrsAt := ordersAt + numOrders
	patPtrsAt := insPtrsAt + 2*numInstruments
	panAt := patPtrsAt + 2*numPatterns
	end := panAt
	hasPanTable := b[0x35] == panTableMarker
	if hasPanTable {
		end += maxChannels
	}
	if end > len(b) {
		return m, fmt.Errorf("s3m: header tables end at %d, past the end of the file (%d)", end, len(b))
	}

	settings := b[0x40 : 0x40+maxChannels]
	count := 0
	for i, s := range settings {
		if s&0x80 == 0 {
			count = i + 1
		}
	}
	m.ChannelSettings = make([]Channel, count)
	for i := range m.ChannelSettings {
		s := settings[i]
		c := Channel{Setting: s, Disabled: s&0x80 != 0, Pan: 8}
		switch ch := s & 0x7f; {
		case ch < 8:
			c.Pan = 0x3
		case ch < 16:
			c.Pan = 0xc
		}
		if hasPanTable && b[panAt+i]&0x20 != 0 {
			c.Pan = int(b[panAt+i] & 0xf)
		}
		m.ChannelSettings[i] = c
	}

	m.Orders = make([]int, numOrders)
	for i := range m.Orders {
		m.Orders[i] = int(b[ordersAt+i])
	}

	m.Instruments = make([]*Instrument, numInstruments)
	for i := range m.Instruments {
		inst, err := decodeInstrument(b, 16*int(le.Uint16(b[insPtrsAt+2*i:])), signed, oversample)
		if inst != nil {
			m.Instruments[i] = inst
		}
		if err != nil {
			m.Instruments = m.Instruments[:i]
			return m, fmt.Errorf("s3m: instrument %d: %w", i+1, err)
		}
	}

	m.Patterns = make([][][]Note, numPatterns)
	for i := range m.Patterns {
		p, err := m.decodePattern(b, 16*int(le.Uint16(b[patPtrsAt+2*i:])))
		if err != nil {
			m.Patterns = m.Patterns[:i]
			return m, fmt.Errorf("s3m: pattern %d: %w", i, err)
		}
		m.Patterns[i] = p
	}
	return m, nil
}

func decodeInstrument(b []byte, offset int, signed bool, oversample int) (*Instrument, error) {
	if offset == 0 {
		return &Instrument{}, nil
	}
	if offset+instrumentSize > len(b) {
		return nil, fmt.Errorf("header at %d is past the end of the file", offset)
	}
	h := b[offset : offset+instrumentSize]
	le := binary.LittleEndian
	inst := &Instrument{
		Type:     int(h[0]),
		Filename: cString(h[1:13]),
		Name:     cString(h[0x30:0x4c]),
		Volume:   min(int(h[0x1c]), MaxVolume),
		C2Spd:    int(le.Uint16(h[0x20:])),
	}
	tag := string(h[0x4c:0x50])
	switch {
	case inst.Type == InstrumentEmpty:
		return inst, nil
	case inst.IsAdLib():
		if tag != "SCRI" {
			return nil, fmt.Errorf("AdLib instrument tag %q, want SCRI", tag)
		}
		copy(inst.AdLib[:], h[0x10:0x1c])
		return inst, nil
	case inst.Type != InstrumentSample:
		return nil, fmt.Errorf("unknown instrument type %d", inst.Type)
	case tag != "SCRS":
		return nil, fmt.Errorf("sample instrument tag %q, want SCRS", tag)
	}

	flags := h[0x1f]
	inst.Stereo = flags&sampleStereo != 0
	inst.Bits16 = flags&sample16Bit != 0
	length := int(le.Uint32(h[0x10:]))
	if length > maxSampleFrames {
		return nil, fmt.Errorf("sample length %d is over the limit of %d frames", length, maxSampleFrames)
	}
	loopStart := int(le.Uint32(h[0x14:]))
	loopEnd := int(le.Uint32(h[0x18:]))

	// The data pointer is a 24-bit paragraph number: the high byte, then a 16-bit word.
	dataAt := 16 * (int(h[0x0d])<<16 | int(le.Uint16(h[0x0e:])))
	bytesPerFrame := 1
	if inst.Bits16 {
		bytesPerFrame = 2
	}
	// Truncated sample data is common, so keep what is there. The left channel of a stereo
	// sample comes first.
	avail := 0
	if dataAt < len(b) {
		avail = (len(b) - dataAt) / bytesPerFrame
	}
	length = min(length, avail)
	inst.Length = length
	inst.Loop = flags&sampleLoop != 0 && loopStart < loopEnd && loopEnd <= length
	if inst.Loop {
		inst.LoopStart, inst.LoopEnd = loopStart, loopEnd
	}
	if length == 0 {
		return inst, nil
	}

	data := b[dataAt : dataAt+length*bytesPerFrame]
	inst.Sample = make([]float32, length)
	scale := float32(1.0 / 128)
	switch {
	case inst.Bits16 && signed:
		encoding.I16LEToF32(inst.Sample, data)
		scale = 1.0 / 32768
	case inst.Bits16:
		encoding.U16LEToF32(inst.Sample, data)
		scale = 1.0 / 32768
	case signed:
		encoding.I8ToF32(inst.Sample, data)
	default:
		encoding.U8ToF32(inst.Sample, data)
	}
	dsp.VScale(inst.Sample, inst.Sample, scale)
	if oversample > 1 {
		inst.Sample = mixer.Oversample(inst.Sample, oversample)
		inst.Length *= oversample
		inst.LoopStart *= oversample
		inst.LoopEnd *= oversample
	}
	return inst, nil
}

func (m *Module) decodePattern(b []byte, offset int) ([][]Note, error) {
	rows := make([][]Note, RowsPerPattern)
	for i := range rows {
		rows[i] = make([]Note, len(m.ChannelSettings))
	}
	if offset == 0 {
		return rows, nil
	}
	if offset+2 > len(b) {
		return nil, fmt.Errorf("data at %d is past the end of the file", offset)
	}
	length := int(binary.LittleEndian.Uint16(b[offset:]))
	if offset+length > len(b) {
		return nil, fmt.Errorf("packed length %d at %d is past the end of the file", length, offset)
	}
	// The packed length includes its own two bytes. If the data ends early, the rest of the
	// pattern stays empty.
	data := b[offset+2 : offset+max(length, 2)]
	pos := 0
	next := func() (int, bool) {
		if pos >= len(data) {
			return 0, false
		}
		pos++
		return int(data[pos-1]), true
	}
	for row := 0; row < RowsPerPattern; {
		what, ok := next()
		if !ok {
			break
		}
		if what == 0 {
			row++
			continue
		}
		var n Note
		if what&0x20 != 0 {
			note, ok1 := next()
			inst, ok2 := next()
			if !ok1 || !ok2 {
				break
			}
			switch {
			case note == 254:
				n.Note = NoteCut
			case note < 255 && note&0xf < 12:
				n.Note = NewNote(note>>4, note&0xf)
			}
			if inst <= len(m.Instruments) {
				n.Instrument = inst
			}
		}
		if what&0x40 != 0 {
			vol, ok := next()
			if !ok {
				break
			}
			n.HasVolume = true
			n.Volume = min(vol, MaxVolume)
		}
		if what&0x80 != 0 {
			cmd, ok1 := next()
			info, ok2 := next()
			if !ok1 || !ok2 {
				break
			}
			// Commands above Z are dropped, but ST3 still keeps their parameter in memory.
			n.Info = info
			if cmd <= 26 {
				n.Command = cmd
			}
		}
		if ch := what & 0x1f; ch < len(m.ChannelSettings) && !m.ChannelSettings[ch].Disabled {
			rows[row][ch] = n
		}
	}
	return rows, nil
}

func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return strings.TrimRight(string(b), " ")
}

// Format returns "S3M".
func (m *Module) Format() string { return "S3M" }

func (m *Module) Title() string { return m.Name }

func (m *Module) Channels() int { return len(m.ChannelSettings) }

func (m *Module) InstrumentNames() []string {
	names := make([]string, len(m.Instruments))
	for i, inst := range m.Instruments {
		names[i] = inst.Name
	}
	return names
}

func (m *Module) PatternCount() int { return len(m.Patterns) }

func (m *Module) OrderCount() int { return len(m.Orders) }

// EffectsUsed returns the commands in the patterns, sorted: the command letter, or S followed
// by the subcommand.
func (m *Module) EffectsUsed() []string {
	seen := map[string]bool{}
	for _, rows := range m.Patterns {
		for _, row := range rows {
			for _, n := range row {
				if n.Command == 0 {
					continue
				}
				fx := string(rune('A' + n.Command - 1))
				if fx == "S" {
					fx += fmt.Sprintf("%X", n.Info>>4)
				}
				seen[fx] = true
			}
		}
	}
	effects := make([]string, 0, len(seen))
	for fx := range seen {
		effects = append(effects, fx)
	}
	slices.Sort(effects)
	return effects
}

// NewPlayer returns a player for the module. It is NewPlayer for callers that only know the
// mixer.Player interface.
func (m *Module) NewPlayer(outputSampleRate int, opts *mixer.PlayerOptions) (mixer.Player, error) {
	p, err := NewPlayer(m, outputSampleRate, opts)
	if err != nil {
		return nil, err
	}
	return p, nil
}
