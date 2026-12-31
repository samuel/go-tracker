// Package it decodes and plays Impulse Tracker (IT) modules.
package it

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"samuelks.com/dsp/pcm"
	"samuelks.com/tracker/internal/text"
	"samuelks.com/tracker/mixer"
)

// ErrInvalidFormat is returned for data that isn't an IT file.
var ErrInvalidFormat = errors.New("it: invalid format")

const (
	signature  = "IMPM"
	headerSize = 0xC0

	maxOrders      = 256
	maxInstruments = 255
	maxSamples     = 255
	maxPatterns    = 256
	maxChannels    = 64
	// maxRows is more than the 200 that Impulse Tracker supports, since other trackers write longer
	// patterns.
	maxRows     = 1024
	defaultRows = 64
	// maxFileSize limits how much of a file is read.
	maxFileSize = 256 << 20
	// maxSampleFrames limits the length of a sample. The rest is cut off.
	maxSampleFrames = 16 << 20

	instrumentSize = 554
	sampleSize     = 80
	envelopeSize   = 82

	numNotes  = 120
	maxVolume = 64
	// PanSurround plays the right side inverted.
	PanSurround = 100
	panCenter   = 32
)

// Header flags.
const (
	FlagStereo      = 0x01
	FlagInstruments = 0x04
	FlagLinear      = 0x08
	FlagOldEffects  = 0x10
	FlagCompatGxx   = 0x20
	// FlagExtendedFilter is ModPlug Tracker's extended filter range.
	FlagExtendedFilter = 0x1000
)

// Flags in the special field of the header, for optional data.
const (
	specialMessage     = 0x01
	specialEditHistory = 0x02
	specialMacros      = 0x08
)

// Sample flags.
const (
	sampleHasData         = 0x01
	sample16Bit           = 0x02
	sampleStereo          = 0x04
	sampleCompressed      = 0x08
	sampleLoop            = 0x10
	sampleSustainLoop     = 0x20
	samplePingPong        = 0x40
	samplePingPongSustain = 0x80
)

// Bits of a sample's convert field.
const (
	convertSigned = 0x01
	// convertDelta is set for the compression of version 2.15.
	convertDelta = 0x04
)

// Order list markers.
const (
	OrderSkip = 254 // skipped during playback
	OrderEnd  = 255 // end of the song
)

// Special note values.
const (
	NoteNone = 0
	// NoteMax is B-9. Notes start with C-0 at 1.
	NoteMax  = numNotes
	NoteFade = 253
	NoteCut  = 254
	NoteOff  = 255
)

// Values of the volume column.
const (
	volFineUp    = 65
	volFineDown  = 75
	volUp        = 85
	volDown      = 95
	volPitchDown = 105
	volPitchUp   = 115
	volPan       = 128
	volPorta     = 193
	volVibrato   = 203
	volMax       = 212
)

// Module is a decoded IT file.
type Module struct {
	Name string
	// Message is the text that the author attached to the song, as stored. MessageLines returns it as printable text.
	Message string
	// Version is the tracker (high nibble) and its version, and CompatibleVersion the version of the format.
	Version           uint16
	CompatibleVersion uint16
	Flags             uint16
	GlobalVolume      uint8 // 0 to 128
	MixVolume         uint8 // 0 to 128
	InitialSpeed      uint8 // ticks per row
	InitialTempo      uint8 // BPM
	Separation        uint8 // of the panning, 0 to 128
	// ChannelSettings has the settings of every channel, including unused ones.
	ChannelSettings [maxChannels]Channel
	// ChannelCount is the number of channels in the patterns.
	ChannelCount int
	// Orders holds pattern numbers, OrderSkip, and OrderEnd.
	Orders []int
	// Patterns are indexed by pattern, row, and channel. They can have different numbers of rows.
	Patterns    [][][]Note
	Instruments []*Instrument
	Samples     []*Sample
	Macros      Macros
	// Upsampling is the oversample ratio applied to the sample data.
	Upsampling int
}

// Channel is a channel's setting from the header.
type Channel struct {
	Pan    uint8 // 0 to 64, or PanSurround
	Volume uint8 // 0 to 64
	Muted  bool
}

// Note is one pattern cell. The zero value is empty.
type Note struct {
	Note       uint8 // NoteNone, 1 to NoteMax, NoteFade, NoteCut, or NoteOff
	Instrument uint8 // 1-based, or 0 for none. It is a sample number if the module has no instruments.
	HasVolume  bool
	Volume     uint8 // the volume column: a volume up to 64, or a command
	// Command is 0 for none, or 1 to 26 for A to Z.
	Command uint8
	Param   uint8
}

// NewNoteAction is what happens to a playing note when its channel plays another.
type NewNoteAction uint8

const (
	NewNoteCut NewNoteAction = iota
	NewNoteContinue
	NewNoteOff
	NewNoteFade
)

// DuplicateCheck is what makes a note a duplicate of an earlier note of its channel.
type DuplicateCheck uint8

const (
	DuplicateNone DuplicateCheck = iota
	DuplicateNote
	DuplicateSample
	DuplicateInstrument
)

// DuplicateAction is what happens to the earlier note.
type DuplicateAction uint8

const (
	DuplicateCut DuplicateAction = iota
	DuplicateOff
	DuplicateFade
)

// Instrument is a set of samples and how to play them.
type Instrument struct {
	Name           string
	NewNote        NewNoteAction
	Check          DuplicateCheck
	Action         DuplicateAction
	Fadeout        uint16 // the note's fadeout volume of 1024 decreases by this
	PitchPan       int8   // panning change per semitone, in 1/8
	PitchPanCenter uint8  // the note where the change is 0
	GlobalVolume   uint8  // 0 to 128
	HasPan         bool
	Pan            uint8
	RandomVolume   uint8 // 0 to 100
	RandomPan      uint8 // 0 to 64
	HasCutoff      bool
	Cutoff         uint8 // 0 to 127
	HasResonance   bool
	Resonance      uint8 // 0 to 127
	// NoteMap has the note and sample to play for each note.
	NoteMap [numNotes]MappedNote
	// Envelopes for the volume, panning, and pitch. The last one changes the filter cutoff with
	// EnvelopeFilter.
	VolumeEnvelope Envelope
	PanEnvelope    Envelope
	PitchEnvelope  Envelope
}

// MappedNote is a note from 0 and a sample number, where 0 is none.
type MappedNote struct {
	Note, Sample uint8
}

// Flags for Envelope.
const (
	EnvelopeEnabled = 0x01
	EnvelopeLoop    = 0x02
	EnvelopeSustain = 0x04
	// EnvelopeCarry continues the envelope of the last note.
	EnvelopeCarry  = 0x08
	EnvelopeFilter = 0x80
)

const envelopePoints = 25

// Envelope changes a value of a note over time.
type Envelope struct {
	Flags  uint8
	Points [envelopePoints]EnvelopePoint
	Count  int // points used
	// The loops go from one point number to another.
	LoopStart, LoopEnd       uint8
	SustainStart, SustainEnd uint8
}

// EnvelopePoint is a value at a tick: 0 to 64 for the volume, and otherwise -32 to 32.
type EnvelopePoint struct {
	Tick  uint16
	Value int8
}

// Sample is the data of a sample and how to play it.
type Sample struct {
	Name         string
	GlobalVolume uint8 // 0 to 64
	Volume       uint8 // 0 to 64
	HasPan       bool
	Pan          uint8
	C5Speed      uint32 // playback rate of C-5 in Hz
	Bits16       bool
	// Length is in sample frames, multiplied by the module's Upsampling.
	Length int
	Data   mixer.Sample
	// Loop and SustainLoop are nil if the sample doesn't have them. The sustain loop plays until note off.
	Loop         *Loop
	SustainLoop  *Loop
	VibratoSpeed uint8
	VibratoDepth uint8
	VibratoRate  uint8 // how fast the vibrato reaches its depth
	VibratoType  uint8
}

// Loop is a loop of a sample. The positions are in sample frames, multiplied by the module's Upsampling.
type Loop struct {
	Start, End int
	PingPong   bool
	// Data has the points up to PlayEnd. A ping-pong loop is stored as a forward loop: the points of the loop,
	// and then the same points in reverse.
	Data    mixer.Sample
	PlayEnd int
	// LoopData holds the points that play while looping, at the same positions as in Data.
	LoopData mixer.Sample
}

// IsIT reports whether header is the start of an IT file.
func IsIT(header []byte) bool {
	return bytes.HasPrefix(header, []byte(signature))
}

// Decode reads an IT file. Sample data is oversampled by a ratio of 1 or 2 (0 means 1). Instruments,
// samples, and patterns outside the file are empty, and those cut off by its end keep what is there.
func Decode(r io.Reader, oversample int) (*Module, error) {
	if oversample == 0 {
		oversample = 1
	}
	if oversample != 1 && oversample != 2 {
		return nil, fmt.Errorf("it: unsupported oversample ratio %d", oversample)
	}
	b, err := io.ReadAll(io.LimitReader(r, maxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("it: read failed: %w", err)
	}
	if len(b) > maxFileSize {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrInvalidFormat, maxFileSize)
	}
	if !IsIT(b) || len(b) < headerSize {
		return nil, ErrInvalidFormat
	}
	le := binary.LittleEndian
	orders, instruments := int(le.Uint16(b[0x20:])), int(le.Uint16(b[0x22:]))
	samples, patterns := int(le.Uint16(b[0x24:])), int(le.Uint16(b[0x26:]))
	// Impulse Tracker writes an end marker after the last of 256 orders.
	if orders > maxOrders+1 || instruments > maxInstruments || samples > maxSamples || patterns > maxPatterns {
		return nil, fmt.Errorf("%w: %d orders, %d instruments, %d samples, and %d patterns",
			ErrInvalidFormat, orders, instruments, samples, patterns)
	}
	m := &Module{
		Name:              text.CString(b[4:30]),
		Version:           le.Uint16(b[0x28:]),
		CompatibleVersion: le.Uint16(b[0x2A:]),
		Flags:             le.Uint16(b[0x2C:]),
		GlobalVolume:      min(b[0x30], 128),
		MixVolume:         min(b[0x31], 128),
		InitialSpeed:      b[0x32],
		InitialTempo:      b[0x33],
		Separation:        min(b[0x34], 128),
		Macros:            defaultMacros,
		Upsampling:        oversample,
	}
	for i := range m.ChannelSettings {
		pan := b[0x40+i]
		m.ChannelSettings[i] = Channel{Pan: limitPan(pan & 0x7F), Volume: min(b[0x80+i], maxVolume), Muted: pan&0x80 != 0}
	}

	if le.Uint16(b[0x2E:])&specialMessage != 0 {
		m.Message = text.CString(section(b, int(le.Uint32(b[0x38:])), int(le.Uint16(b[0x36:]))))
	}

	list := section(b, headerSize, orders)
	for _, order := range list[:min(len(list), maxOrders)] {
		m.Orders = append(m.Orders, int(order))
	}
	for len(m.Orders) > 0 && m.Orders[len(m.Orders)-1] == OrderEnd {
		m.Orders = m.Orders[:len(m.Orders)-1]
	}

	pointersAt := headerSize + orders
	pointer := func(i int) int { return int(le.Uint32(section(b, pointersAt+4*i, 4))) }
	m.decodeMacros(b, pointersAt+4*(instruments+samples+patterns), le.Uint16(b[0x2E:]))
	for i := range instruments {
		m.Instruments = append(m.Instruments, decodeInstrument(b, pointer(i), m.CompatibleVersion))
	}
	for i := range samples {
		m.Samples = append(m.Samples, decodeSample(b, pointer(instruments+i), oversample))
	}
	m.ChannelCount = 1
	cells := make([][][]packedNote, patterns)
	rows := make([]int, patterns)
	for i := range patterns {
		var channels int
		cells[i], rows[i], channels = unpackPattern(b, pointer(instruments+samples+i))
		m.ChannelCount = max(m.ChannelCount, channels)
	}
	for i := range patterns {
		pattern := newPattern(rows[i], m.ChannelCount)
		for r, row := range cells[i] {
			for _, n := range row {
				pattern[r][n.channel] = n.Note
			}
		}
		m.Patterns = append(m.Patterns, pattern)
	}
	return m, nil
}

// section returns size bytes at offset. Bytes outside the file are zeros.
func section(b []byte, offset, size int) []byte {
	if offset >= 0 && offset <= len(b)-size {
		return b[offset : offset+size]
	}
	s := make([]byte, size)
	if offset >= 0 && offset < len(b) {
		copy(s, b[offset:])
	}
	return s
}

func limitPan(pan uint8) uint8 {
	if pan == PanSurround {
		return pan
	}
	return min(pan, 64)
}

// decodeMacros reads the MIDI macros of the file, if it has them, from the data after the pointers.
func (m *Module) decodeMacros(b []byte, offset int, special uint16) {
	if special&specialMacros == 0 {
		return
	}
	if special&specialEditHistory != 0 {
		offset += 2 + 8*int(binary.LittleEndian.Uint16(section(b, offset, 2)))
	}
	if offset+len(m.Macros) <= len(b) {
		copy(m.Macros[:], b[offset:])
	}
}

func decodeInstrument(b []byte, offset int, version uint16) *Instrument {
	if offset == 0 || offset >= len(b) {
		return &Instrument{}
	}
	h := section(b, offset, instrumentSize)
	if version < 0x200 {
		return decodeOldInstrument(h)
	}
	inst := &Instrument{
		Name:           text.CString(h[32:58]),
		NewNote:        NewNoteAction(h[17]),
		Check:          DuplicateCheck(h[18]),
		Action:         DuplicateAction(h[19]),
		Fadeout:        min(binary.LittleEndian.Uint16(h[20:]), 1<<15-1),
		PitchPan:       int8(h[22]),
		PitchPanCenter: h[23],
		GlobalVolume:   min(h[24], 128),
		HasPan:         h[25]&0x80 == 0,
		Pan:            limitPan(h[25] & 0x7F),
		RandomVolume:   min(h[26], 100),
		RandomPan:      min(h[27], 64),
		HasCutoff:      h[58]&0x80 != 0,
		Cutoff:         h[58] & 0x7F,
		HasResonance:   h[59]&0x80 != 0,
		Resonance:      h[59] & 0x7F,
		VolumeEnvelope: decodeEnvelope(h[304:], 0, 64),
		PanEnvelope:    decodeEnvelope(h[304+envelopeSize:], -32, 32),
		PitchEnvelope:  decodeEnvelope(h[304+2*envelopeSize:], -32, 32),
	}
	inst.decodeNoteMap(h[64:])
	return inst
}

// decodeOldInstrument reads an instrument of the versions before 2.00, which only have a volume envelope.
func decodeOldInstrument(h []byte) *Instrument {
	inst := &Instrument{
		Name:           text.CString(h[32:58]),
		NewNote:        NewNoteAction(h[26]),
		Fadeout:        min(binary.LittleEndian.Uint16(h[24:]), 1<<14-1) * 2,
		PitchPanCenter: 60,
		GlobalVolume:   128,
		Pan:            panCenter,
		VolumeEnvelope: Envelope{
			Flags: h[17], LoopStart: h[18], LoopEnd: h[19], SustainStart: h[20], SustainEnd: h[21],
		},
	}
	// The duplicate note check is on or off.
	if h[27] != 0 {
		inst.Check = DuplicateNote
	}
	inst.decodeNoteMap(h[64:])
	e := &inst.VolumeEnvelope
	for i := range e.Points {
		tick, value := h[504+2*i], h[505+2*i]
		if tick == 0xFF && value == 0xFF {
			break
		}
		e.Points[i] = EnvelopePoint{Tick: uint16(tick), Value: int8(min(value, 64))}
		e.Count = i + 1
	}
	e.checkLoops()
	return inst
}

func (inst *Instrument) decodeNoteMap(b []byte) {
	for i := range inst.NoteMap {
		inst.NoteMap[i] = MappedNote{Note: min(b[2*i], numNotes-1), Sample: b[2*i+1]}
	}
}

func decodeEnvelope(b []byte, low, high int8) Envelope {
	e := Envelope{
		Flags: b[0], Count: min(int(b[1]), envelopePoints),
		LoopStart: b[2], LoopEnd: b[3], SustainStart: b[4], SustainEnd: b[5],
	}
	for i := range e.Points {
		p := b[6+3*i:]
		e.Points[i] = EnvelopePoint{Tick: binary.LittleEndian.Uint16(p[1:]), Value: max(low, min(high, int8(p[0])))}
	}
	e.checkLoops()
	return e
}

// checkLoops turns off loops to points that don't exist.
func (e *Envelope) checkLoops() {
	if e.LoopStart >= envelopePoints {
		e.Flags &^= EnvelopeLoop
	}
	if e.SustainStart >= envelopePoints {
		e.Flags &^= EnvelopeSustain
	}
}

func decodeSample(b []byte, offset, oversample int) *Sample {
	if offset == 0 || offset >= len(b) {
		return &Sample{}
	}
	h := section(b, offset, sampleSize)
	le := binary.LittleEndian
	flags, convert := h[18], h[46]
	s := &Sample{
		Name:         text.CString(h[20:46]),
		GlobalVolume: min(h[17], 64),
		Volume:       min(h[19], maxVolume),
		HasPan:       h[47]&0x80 != 0,
		Pan:          limitPan(h[47] & 0x7F),
		C5Speed:      le.Uint32(h[60:]),
		Bits16:       flags&sample16Bit != 0,
		VibratoSpeed: h[76],
		VibratoDepth: h[77],
		VibratoRate:  h[78],
		VibratoType:  h[79] & 3,
	}
	dataAt := int(le.Uint32(h[72:]))
	length := int(min(le.Uint32(h[48:]), maxSampleFrames))
	if flags&sampleHasData == 0 || length == 0 || dataAt == 0 || dataAt >= len(b) {
		return s
	}
	stereo := flags&sampleStereo != 0
	if flags&sampleCompressed != 0 {
		s.Data = decompressSample(b[dataAt:], length, s.Bits16, stereo, convert&convertDelta != 0)
		s.Length = len(s.Data.Left)
	} else {
		s.Data, s.Length = decodePCM(b[dataAt:], int(le.Uint32(h[48:])), length, s.Bits16, stereo, convert&convertSigned != 0)
	}
	if s.Length == 0 {
		return s
	}
	loop := func(on, pingPong uint8, positions []byte) *Loop {
		if flags&on == 0 {
			return nil
		}
		start := int(min(le.Uint32(positions), uint32(s.Length)))
		end := int(min(le.Uint32(positions[4:]), uint32(s.Length)))
		if start >= end {
			return nil
		}
		return newLoop(s.Data, start, end, flags&pingPong != 0, oversample)
	}
	s.Loop = loop(sampleLoop, samplePingPong, h[52:])
	s.SustainLoop = loop(sampleSustainLoop, samplePingPongSustain, h[64:])
	if oversample > 1 {
		s.Data.Left = mixer.Oversample(s.Data.Left, oversample)
		if s.Data.Right != nil {
			s.Data.Right = mixer.Oversample(s.Data.Right, oversample)
		}
		s.Length *= oversample
	}
	return s
}

// decodePCM decodes a sample without compression. The right side of a stereo sample follows the whole left
// side, which has stored points. It returns up to length points.
func decodePCM(b []byte, stored, length int, bits16, stereo, signed bool) (mixer.Sample, int) {
	pointSize := 1
	if bits16 {
		pointSize = 2
	}
	length = min(length, len(b)/pointSize)
	side := func(b []byte) []float32 {
		out := make([]float32, length)
		n := min(length, len(b)/pointSize)
		b = b[:n*pointSize]
		switch {
		case bits16 && signed:
			pcm.Decode(out[:n], b, pcm.I16LE)
		case bits16:
			// pcm has no unsigned 16-bit format.
			for i := range n {
				out[i] = float32(int(binary.LittleEndian.Uint16(b[2*i:]))-1<<15) / (1 << 15)
			}
		case signed:
			pcm.Decode(out[:n], b, pcm.I8)
		default:
			pcm.Decode(out[:n], b, pcm.U8)
		}
		return out
	}
	s := mixer.Sample{Left: side(b)}
	if right := stored * pointSize; stereo && right < len(b) {
		s.Right = side(b[right:])
	}
	return s, length
}

// newLoop returns the loop with its data at oversample times the rate of the sample.
func newLoop(sample mixer.Sample, start, end int, pingPong bool, oversample int) *Loop {
	l := &Loop{Start: start * oversample, End: end * oversample, PingPong: pingPong, PlayEnd: end * oversample}
	side := func(data []float32) (first, loop []float32) {
		if data == nil {
			return nil, nil
		}
		playEnd := end
		if pingPong {
			data, playEnd = mixer.UnrollPingPong(data, start, end, false)
			l.PlayEnd = playEnd * oversample
		}
		if oversample == 1 {
			return data, data
		}
		return mixer.OversampleLoop(data, oversample, playEnd, start, playEnd)
	}
	l.Data.Left, l.LoopData.Left = side(sample.Left)
	l.Data.Right, l.LoopData.Right = side(sample.Right)
	return l
}

func newPattern(rows, channels int) [][]Note {
	cells := make([]Note, rows*channels)
	pattern := make([][]Note, rows)
	for i := range pattern {
		pattern[i] = cells[i*channels : (i+1)*channels : (i+1)*channels]
	}
	return pattern
}

// packedNote is a note with its channel.
type packedNote struct {
	Note
	channel int
}

// unpackPattern reads the pattern at offset. It returns the notes of each row, the number of rows, and the
// number of channels that have notes. An absent pattern has 64 empty rows.
func unpackPattern(b []byte, offset int) (notes [][]packedNote, rows, channels int) {
	if offset == 0 || offset+8 > len(b) {
		return nil, defaultRows, 0
	}
	le := binary.LittleEndian
	size, rows := int(le.Uint16(b[offset:])), int(le.Uint16(b[offset+2:]))
	if size == 0 || rows == 0 {
		return nil, defaultRows, 0
	}
	rows = min(rows, maxRows)
	data := b[offset+8 : min(offset+8+size, len(b))]
	notes = make([][]packedNote, rows)
	pos := 0
	next := func() uint8 {
		if pos >= len(data) {
			return 0
		}
		pos++
		return data[pos-1]
	}
	// A channel can repeat its last mask and values.
	var masks [maxChannels]uint8
	var last [maxChannels]Note
	for row := 0; row < rows && pos < len(data); {
		what := next()
		if what == 0 {
			row++
			continue
		}
		ch := int(what-1) & (maxChannels - 1)
		if what&0x80 != 0 {
			masks[ch] = next()
		}
		mask, l := masks[ch], &last[ch]
		if mask&0x01 != 0 {
			l.Note = noteFromFile(next())
		}
		if mask&0x02 != 0 {
			l.Instrument = next()
		}
		if mask&0x04 != 0 {
			l.Volume = next()
			l.HasVolume = l.Volume < volFineUp+60 || l.Volume >= volPan && l.Volume <= volMax
		}
		if mask&0x08 != 0 {
			l.Command, l.Param = next(), next()
			if l.Command > 26 {
				l.Command, l.Param = 0, 0
			}
		}
		var n Note
		if mask&0x11 != 0 {
			n.Note = l.Note
		}
		if mask&0x22 != 0 {
			n.Instrument = l.Instrument
		}
		if mask&0x44 != 0 && l.HasVolume {
			n.HasVolume, n.Volume = true, l.Volume
		}
		if mask&0x88 != 0 && l.Command != 0 {
			n.Command, n.Param = l.Command, l.Param
		}
		if n != (Note{}) {
			notes[row] = append(notes[row], packedNote{n, ch})
			channels = max(channels, ch+1)
		}
	}
	return notes, rows, channels
}

func noteFromFile(note uint8) uint8 {
	switch {
	case note < numNotes:
		return note + 1
	case note >= NoteCut:
		return note
	}
	return NoteFade
}

// Format returns "IT".
func (m *Module) Format() string { return "IT" }

func (m *Module) Title() string { return text.CP437(m.Name) }

// MessageLines returns the lines of the message as printable text, without empty lines at the end. It's empty if the
// song has no message.
func (m *Module) MessageLines() []string {
	// Impulse Tracker ends lines with a carriage return.
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(m.Message), "\n")
	for i, line := range lines {
		lines[i] = text.CP437(line)
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func (m *Module) Channels() int { return m.ChannelCount }

// InstrumentNames returns the names of the samples if the module has no instruments.
func (m *Module) InstrumentNames() []string {
	var names []string
	if m.Flags&FlagInstruments == 0 {
		for _, s := range m.Samples {
			names = append(names, text.CP437(s.Name))
		}
		return names
	}
	for _, inst := range m.Instruments {
		names = append(names, text.CP437(inst.Name))
	}
	return names
}

func (m *Module) PatternCount() int { return len(m.Patterns) }

func (m *Module) OrderCount() int { return len(m.Orders) }

// NewPlayer returns a player for the module. It is NewPlayer for callers that only know the
// mixer.Player interface.
func (m *Module) NewPlayer(outputSampleRate int, opts *mixer.PlayerOptions) (mixer.Player, error) {
	p, err := NewPlayer(m, outputSampleRate, opts)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// EffectsUsed returns the effects in the patterns, sorted: the command letter, followed by the subcommand
// for S, and v and the letter for commands in the volume column.
func (m *Module) EffectsUsed() []string {
	seen := map[string]bool{}
	for _, pattern := range m.Patterns {
		for _, row := range pattern {
			for _, n := range row {
				if letter, _ := n.volumeCommand(); letter != 0 {
					seen["v"+string(letter)] = true
				}
				if n.Command == 0 {
					continue
				}
				fx := string(rune('A' + n.Command - 1))
				if n.Command == cmdSpecial {
					fx += fmt.Sprintf("%X", n.Param>>4)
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

// volumeCommand returns the letter and parameter of a command in the volume column. The letter is 0 for a
// volume, and p for a panning.
func (n Note) volumeCommand() (letter rune, param uint8) {
	v := n.Volume
	switch {
	case !n.HasVolume || v < volFineUp:
		return 0, v
	case v >= volVibrato:
		return 'h', v - volVibrato
	case v >= volPorta:
		return 'g', v - volPorta
	case v >= volPan:
		return 'p', v - volPan
	}
	return rune('a' + (v-volFineUp)/10), (v - volFineUp) % 10
}

var noteNames = [12]string{"C-", "C#", "D-", "D#", "E-", "F-", "F#", "G-", "G#", "A-", "A#", "B-"}

func (n Note) String() string {
	note, inst, vol, fx := "...", "..", "...", "..."
	switch {
	case n.Note == NoteOff:
		note = "==="
	case n.Note == NoteCut:
		note = "^^^"
	case n.Note == NoteFade:
		note = "~~~"
	case n.Note > 0:
		note = fmt.Sprintf("%s%d", noteNames[(n.Note-1)%12], (n.Note-1)/12)
	}
	if n.Instrument > 0 {
		inst = fmt.Sprintf("%02d", n.Instrument)
	}
	if n.HasVolume {
		letter, param := n.volumeCommand()
		if letter == 0 {
			letter = 'v'
		}
		vol = fmt.Sprintf("%c%02d", letter, param)
	}
	if n.Command != 0 {
		fx = fmt.Sprintf("%c%02X", 'A'+n.Command-1, n.Param)
	}
	return note + " " + inst + " " + vol + " " + fx
}
