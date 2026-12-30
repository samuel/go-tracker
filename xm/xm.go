// Package xm decodes and plays FastTracker 2 Extended Module (XM) files.
package xm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/samuel/gomod/internal/text"
	"github.com/samuel/gomod/mixer"
	"samuelks.com/dsp/pcm"
)

var (
	// ErrInvalidFormat is returned for data that isn't an XM file.
	ErrInvalidFormat = errors.New("xm: invalid format")
	// ErrUnsupportedVersion is returned for XM files older than version 1.04.
	ErrUnsupportedVersion = errors.New("xm: unsupported version")
)

const (
	signature = "Extended Module: "
	version   = 0x0104

	// The offset of the header size, which counts from itself, and the size of the header fields
	// before the order list.
	headerSizeAt = 60
	headerFields = 20
	maxOrders    = 256

	maxChannels    = 128
	maxPatterns    = 256
	maxInstruments = 255
	maxSamples     = 32
	// maxRows is more than the 256 that FT2 supports, since other trackers write longer patterns.
	maxRows     = 1024
	defaultRows = 64
	// maxFileSize limits how much of a file is read.
	maxFileSize = 256 << 20
	// maxSampleFrames limits the length of a sample. The rest is cut off.
	maxSampleFrames = 16 << 20

	instrumentHeaderSize = 263
	sampleHeaderSize     = 40
)

const (
	flagLinear = 1

	sampleForward  = 1
	samplePingPong = 2
	sample16Bit    = 0x10
	sampleStereo   = 0x20 // written by ModPlug Tracker and OpenMPT
)

// Special note values.
const (
	NoteNone = 0
	// NoteMax is B-7. Notes start with C-0 at 1.
	NoteMax = 96
	NoteOff = 97
)

// Module is a decoded XM file.
type Module struct {
	Name    string
	Tracker string
	// Orders has the pattern number for each position.
	Orders []int
	// Restart is the position that follows the last one.
	Restart int
	// LinearPeriods is set for linear frequency slides, and clear for Amiga periods.
	LinearPeriods bool
	InitialSpeed  int // ticks per row
	InitialTempo  int // BPM
	ChannelCount  int
	// Patterns are indexed by pattern, row, and channel. They can have different numbers of rows.
	Patterns    [][][]Note
	Instruments []*Instrument
	// Upsampling is the oversample ratio applied to the sample data.
	Upsampling int
}

// Note is a pattern cell.
type Note struct {
	Note       uint8 // NoteNone, 1 to NoteMax, or NoteOff
	Instrument uint8 // 1-based, or 0 for none
	Volume     uint8 // the volume column: a volume from 0x10 to 0x50, or a command
	Effect     uint8 // 0 to 35, written as 0 to 9 and A to Z
	Param      uint8
}

// Instrument is a set of samples and how to play them.
type Instrument struct {
	Name    string
	Samples []*Sample
	// NoteMap has the sample number for each note.
	NoteMap        [NoteMax]uint8
	VolumeEnvelope Envelope
	PanEnvelope    Envelope
	VibratoType    uint8
	VibratoSweep   uint8
	VibratoDepth   uint8
	VibratoRate    uint8
	Fadeout        uint16
	Muted          bool
}

// Flags for Envelope.
const (
	EnvelopeEnabled = 1
	EnvelopeSustain = 2
	EnvelopeLoop    = 4
)

const envelopePoints = 12

// Envelope changes the volume or panning of a note over time.
type Envelope struct {
	Points [envelopePoints]EnvelopePoint
	Count  int // points used
	// Sustain, LoopStart, and LoopEnd are point numbers.
	Sustain   uint8
	LoopStart uint8
	LoopEnd   uint8
	Flags     uint8
}

// EnvelopePoint is a value from 0 to 64 at a tick.
type EnvelopePoint struct {
	Tick  uint16
	Value uint8
}

// Sample is one sample of an instrument.
type Sample struct {
	Name string
	// Length, LoopStart, and LoopEnd are in sample frames, multiplied by the module's Upsampling.
	Length    int
	Loop      bool
	LoopStart int
	LoopEnd   int
	// PingPong is set if the loop was stored as a ping-pong loop. The data is a forward loop: the
	// original loop, and then the same points in reverse.
	PingPong     bool
	Volume       uint8 // 0 to 64
	Finetune     int8  // in 1/128 of a semitone
	Pan          uint8
	RelativeNote int8 // in semitones
	Bits16       bool
	Data         mixer.Sample
	// LoopData holds the points that play while looping, at the same positions as in Data. If it is
	// empty, they come from Data.
	LoopData mixer.Sample
}

// playEnd returns where the first pass through the sample ends.
func (s *Sample) playEnd() int {
	if s.Loop {
		return s.LoopEnd
	}
	return s.Length
}

// offsetEnd returns the end of the points that a sample offset can start from. It doesn't include the
// reversed half of a ping-pong loop.
func (s *Sample) offsetEnd() int {
	if s.PingPong {
		return (s.LoopStart + s.LoopEnd) / 2
	}
	return s.playEnd()
}

// IsXM reports whether header is the start of an XM file.
func IsXM(header []byte) bool {
	return bytes.HasPrefix(header, []byte(signature))
}

// reader reads fields from the file. Data past the end reads as zeros.
type reader struct {
	b   []byte
	pos int
}

// next returns the next n bytes and moves past them.
func (r *reader) next(n int) []byte {
	b := r.avail(n)
	r.pos += n
	if len(b) < n {
		b = append(slices.Clone(b), make([]byte, n-len(b))...)
	}
	return b
}

// avail returns up to n of the next bytes without moving.
func (r *reader) avail(n int) []byte {
	start := min(r.pos, len(r.b))
	return r.b[start:min(start+n, len(r.b))]
}

func (r *reader) eof() bool {
	return r.pos >= len(r.b)
}

// size returns a 32-bit size limited to the size of the file.
func (r *reader) size(b []byte) int {
	return int(min(binary.LittleEndian.Uint32(b), uint32(len(r.b))))
}

// Decode reads an XM file. Sample data is oversampled by a ratio of 1 or 2 (0 means 1). If the file is
// cut off, the module has what is there.
func Decode(rd io.Reader, oversample int) (*Module, error) {
	if oversample == 0 {
		oversample = 1
	}
	if oversample != 1 && oversample != 2 {
		return nil, fmt.Errorf("xm: unsupported oversample ratio %d", oversample)
	}
	b, err := io.ReadAll(io.LimitReader(rd, maxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("xm: read failed: %w", err)
	}
	if len(b) > maxFileSize {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrInvalidFormat, maxFileSize)
	}
	if !IsXM(b) || len(b) < headerSizeAt+headerFields {
		return nil, ErrInvalidFormat
	}
	le := binary.LittleEndian
	if v := le.Uint16(b[58:]); v != version {
		return nil, fmt.Errorf("%w %x.%02x", ErrUnsupportedVersion, v>>8, v&0xFF)
	}
	r := &reader{b: b, pos: headerSizeAt}
	size := r.size(b[headerSizeAt:])
	// A size that is too small would read the order list as patterns.
	h := r.next(max(size, headerFields))
	orders := int(le.Uint16(h[4:]))
	m := &Module{
		Name:          cString(b[17:37]),
		Tracker:       cString(b[38:58]),
		Restart:       int(le.Uint16(h[6:])),
		ChannelCount:  int(le.Uint16(h[8:])),
		LinearPeriods: le.Uint16(h[14:])&flagLinear != 0,
		InitialSpeed:  int(le.Uint16(h[16:])),
		InitialTempo:  int(le.Uint16(h[18:])),
		Upsampling:    oversample,
	}
	patterns, instruments := int(le.Uint16(h[10:])), int(le.Uint16(h[12:]))
	switch {
	case m.ChannelCount < 1 || m.ChannelCount > maxChannels:
		return nil, fmt.Errorf("%w: %d channels", ErrInvalidFormat, m.ChannelCount)
	case patterns > maxPatterns:
		return nil, fmt.Errorf("%w: %d patterns", ErrInvalidFormat, patterns)
	case instruments > maxInstruments:
		return nil, fmt.Errorf("%w: %d instruments", ErrInvalidFormat, instruments)
	}
	for _, p := range h[headerFields:min(len(h), headerFields+min(orders, maxOrders))] {
		m.Orders = append(m.Orders, int(p))
	}
	if m.Restart >= len(m.Orders) {
		m.Restart = 0
	}
	for range patterns {
		m.Patterns = append(m.Patterns, decodePattern(r, m.ChannelCount))
	}
	for range instruments {
		inst := &Instrument{}
		if !r.eof() {
			inst = decodeInstrument(r, oversample)
		}
		m.Instruments = append(m.Instruments, inst)
	}
	return m, nil
}

func newPattern(rows, channels int) [][]Note {
	cells := make([]Note, rows*channels)
	pattern := make([][]Note, rows)
	for i := range pattern {
		pattern[i] = cells[i*channels : (i+1)*channels : (i+1)*channels]
	}
	return pattern
}

func decodePattern(r *reader, channels int) [][]Note {
	if r.eof() {
		return newPattern(defaultRows, channels)
	}
	le := binary.LittleEndian
	start := r.pos
	h := r.next(9)
	rows, dataSize := int(le.Uint16(h[5:])), int(le.Uint16(h[7:]))
	if size := r.size(h); size > len(h) {
		r.pos = start + size
	}
	data := r.avail(dataSize)
	r.pos += dataSize
	// FT2 gives an empty pattern 64 rows, whatever the header says.
	if len(data) == 0 || rows == 0 {
		return newPattern(defaultRows, channels)
	}
	pattern := newPattern(min(rows, maxRows), channels)
	pos := 0
	next := func() uint8 {
		if pos >= len(data) {
			return 0
		}
		pos++
		return data[pos-1]
	}
	empty := true
	for _, row := range pattern {
		for i := range row {
			if pos >= len(data) {
				break
			}
			mask := next()
			n := &row[i]
			if mask&0x80 == 0 {
				n.Note = mask
				mask = 0x1E
			}
			for bit, field := range [...]*uint8{&n.Note, &n.Instrument, &n.Volume, &n.Effect, &n.Param} {
				if mask&(1<<bit) != 0 {
					*field = next()
				}
			}
			if n.Note > NoteOff {
				n.Note = NoteNone
			}
			empty = empty && *n == Note{}
		}
	}
	if empty {
		return newPattern(defaultRows, channels)
	}
	return pattern
}

func decodeInstrument(r *reader, oversample int) *Instrument {
	le := binary.LittleEndian
	start := r.pos
	size := r.size(r.next(4))
	if size == 0 {
		size = instrumentHeaderSize
	}
	// Fields past the stored size are zero.
	h := make([]byte, instrumentHeaderSize)
	r.pos = start
	copy(h, r.avail(size))
	r.pos = start + max(size, 4)
	inst := &Instrument{Name: cString(h[4:26])}
	samples := int(le.Uint16(h[27:]))
	if samples == 0 || samples > maxSamples {
		return inst
	}
	copy(inst.NoteMap[:], h[33:])
	inst.VolumeEnvelope = decodeEnvelope(h[129:], h[225], h[227:230], h[233])
	inst.PanEnvelope = decodeEnvelope(h[177:], h[226], h[230:233], h[234])
	inst.VibratoType, inst.VibratoSweep, inst.VibratoDepth, inst.VibratoRate = h[235], h[236], h[237], h[238]
	inst.Fadeout = le.Uint16(h[239:])
	inst.Muted = h[247] == 1

	headers := make([][]byte, samples)
	for i := range headers {
		headers[i] = r.next(sampleHeaderSize)
	}
	for _, sh := range headers {
		inst.Samples = append(inst.Samples, decodeSample(r, sh, oversample))
	}
	return inst
}

func decodeEnvelope(points []byte, count uint8, positions []byte, flags uint8) Envelope {
	e := Envelope{
		Count:   min(int(count), envelopePoints),
		Sustain: positions[0], LoopStart: positions[1], LoopEnd: positions[2],
		Flags: flags,
	}
	for i := range e.Points {
		e.Points[i] = EnvelopePoint{
			Tick:  binary.LittleEndian.Uint16(points[4*i:]),
			Value: uint8(min(binary.LittleEndian.Uint16(points[4*i+2:]), 64)),
		}
	}
	if e.Count == 0 {
		e.Flags &^= EnvelopeEnabled
	}
	if e.LoopStart >= envelopePoints || e.LoopEnd >= envelopePoints {
		e.Flags &^= EnvelopeLoop
	}
	return e
}

func decodeSample(r *reader, h []byte, oversample int) *Sample {
	flags := h[14]
	s := &Sample{
		Name:         cString(h[18:40]),
		Volume:       min(h[12], 64),
		Finetune:     int8(h[13]),
		Pan:          h[15],
		RelativeNote: int8(h[16]),
		Bits16:       flags&sample16Bit != 0,
	}
	size := r.size(h)
	data := r.avail(size)
	r.pos += size
	bytesPerFrame := 1
	if s.Bits16 {
		bytesPerFrame = 2
	}
	sides := 1
	if flags&sampleStereo != 0 {
		sides = 2
	}
	bytesPerFrame *= sides
	s.Length = size / bytesPerFrame
	// The right side follows the whole left side.
	sideSize := s.Length * (bytesPerFrame / sides)
	if sides == 1 || len(data) <= sideSize {
		s.Length = min(s.Length, len(data)/(bytesPerFrame/sides))
	}
	s.Length = min(s.Length, maxSampleFrames)
	if s.Length == 0 {
		return s
	}
	s.Data.Left = decodeDelta(data, s.Length, s.Bits16)
	if len(data) > sideSize && sides == 2 {
		s.Data.Right = decodeDelta(data[sideSize:], s.Length, s.Bits16)
	}
	s.LoopStart = min(r.size(h[4:])/bytesPerFrame, s.Length)
	s.LoopEnd = min(s.LoopStart+r.size(h[8:])/bytesPerFrame, s.Length)
	s.Loop = flags&(sampleForward|samplePingPong) != 0 && s.LoopEnd > s.LoopStart
	if !s.Loop {
		s.LoopStart, s.LoopEnd = 0, 0
	}
	// FT2 plays a loop with both flags as ping-pong.
	if s.Loop && flags&samplePingPong != 0 {
		s.unroll()
	}
	s.oversample(oversample)
	return s
}

// decodeDelta decodes n points stored as differences. Points past the end of the data repeat the last.
func decodeDelta(data []byte, n int, bits16 bool) []float32 {
	out := make([]float32, n)
	if bits16 {
		raw := make([]byte, 2*n)
		var v uint16
		for i := range n {
			if 2*i+1 < len(data) {
				v += binary.LittleEndian.Uint16(data[2*i:])
			}
			binary.LittleEndian.PutUint16(raw[2*i:], v)
		}
		pcm.Decode(out, raw, pcm.I16LE)
		return out
	}
	raw := make([]byte, n)
	var v uint8
	for i := range raw {
		if i < len(data) {
			v += data[i]
		}
		raw[i] = v
	}
	pcm.Decode(out, raw, pcm.I8)
	return out
}

// unroll turns a ping-pong loop into a forward loop.
func (s *Sample) unroll() {
	left, end := mixer.UnrollPingPong(s.Data.Left, s.LoopStart, s.LoopEnd)
	s.Data.Left = left
	if s.Data.Right != nil {
		s.Data.Right, _ = mixer.UnrollPingPong(s.Data.Right, s.LoopStart, s.LoopEnd)
	}
	s.PingPong = true
	s.LoopEnd = end
	s.Length = end
}

// oversample raises the rate of the sample data by ratio.
func (s *Sample) oversample(ratio int) {
	if ratio <= 1 {
		return
	}
	side := func(sample []float32) (first, loop []float32) {
		if sample == nil {
			return nil, nil
		}
		if s.Loop {
			return mixer.OversampleLoop(sample, ratio, s.LoopEnd, s.LoopStart, s.LoopEnd)
		}
		return mixer.Oversample(sample, ratio), nil
	}
	s.Data.Left, s.LoopData.Left = side(s.Data.Left)
	s.Data.Right, s.LoopData.Right = side(s.Data.Right)
	s.Length *= ratio
	s.LoopStart *= ratio
	s.LoopEnd *= ratio
}

// cString returns the text up to the first zero byte.
func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// Format returns the format name.
func (m *Module) Format() string { return "XM" }

func (m *Module) Title() string { return text.CP437(m.Name) }

func (m *Module) Channels() int { return m.ChannelCount }

func (m *Module) InstrumentNames() []string {
	names := make([]string, len(m.Instruments))
	for i, inst := range m.Instruments {
		names[i] = text.CP437(inst.Name)
	}
	return names
}

func (m *Module) PatternCount() int { return len(m.Patterns) }

func (m *Module) OrderCount() int { return len(m.Orders) }

func (m *Module) NewPlayer(outputSampleRate int, opts *mixer.PlayerOptions) (mixer.Player, error) {
	p, err := NewPlayer(m, outputSampleRate, opts)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// EffectsUsed returns the effects in the patterns, sorted: the effect's digit or letter, followed by
// the subcommand for E and X, and v and FT2's symbol for commands in the volume column. An arpeggio needs a
// nonzero parameter.
func (m *Module) EffectsUsed() []string {
	seen := map[string]bool{}
	for _, pattern := range m.Patterns {
		for _, row := range pattern {
			for _, n := range row {
				if n.Volume >= 0x60 {
					seen["v"+volumeColumnSymbol(n.Volume)] = true
				}
				if n.Effect == 0 && n.Param == 0 || n.Effect > maxEffect {
					continue
				}
				fx := effectSymbol(n.Effect)
				if n.Effect == fxExtended || n.Effect == fxExtraFinePorta {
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

func effectSymbol(effect uint8) string {
	const symbols = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if int(effect) >= len(symbols) {
		return "?"
	}
	return symbols[effect : effect+1]
}

// volumeColumnSymbol returns FT2's symbol for a command in the volume column.
func volumeColumnSymbol(volume uint8) string {
	const symbols = "      -+DUSVPLRM"
	return symbols[volume>>4 : volume>>4+1]
}

var noteNames = [12]string{"C-", "C#", "D-", "D#", "E-", "F-", "F#", "G-", "G#", "A-", "A#", "B-"}

func (n Note) String() string {
	note, inst, vol, fx := "...", "..", "..", "..."
	switch {
	case n.Note == NoteOff:
		note = "==="
	case n.Note > 0:
		note = fmt.Sprintf("%s%d", noteNames[(n.Note-1)%12], (n.Note-1)/12)
	}
	if n.Instrument > 0 {
		inst = fmt.Sprintf("%02X", n.Instrument)
	}
	switch {
	case n.Volume >= 0x60:
		vol = fmt.Sprintf("%s%X", volumeColumnSymbol(n.Volume), n.Volume&0xF)
	case n.Volume >= 0x10:
		vol = fmt.Sprintf("%02X", n.Volume-0x10)
	}
	if n.Effect != 0 || n.Param != 0 {
		fx = fmt.Sprintf("%s%02X", effectSymbol(n.Effect), n.Param)
	}
	return note + " " + inst + " " + vol + " " + fx
}
