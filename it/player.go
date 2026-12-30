package it

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/samuel/gomod/mixer"
)

// The replayer is a port of it2play (Copyright (c) 2022-2025 Olav Sørensen, BSD 3-Clause License), a C port
// of the Impulse Tracker 2 replayer. It follows version 2.14 with a driver that has volume ramping, stereo
// samples, and filters (it2play's "HQ" driver). Notes with a MIDI channel play their sample.

const (
	numSlots     = 256
	defaultRamp  = 5 * time.Millisecond
	defaultSpeed = 6
	minTempo     = 31
	maxFadeout   = 1024
	// periodBase is the frequency of C-5 times its Amiga period.
	periodBase = 1712 * 8363
	// maxFrequency is the lowest frequency that stops a note, in Hz.
	maxFrequency = math.MaxInt32 / 2
	// disowned is added to the host of a note that its channel doesn't control anymore.
	disowned = 128
	// jumpRow ends the pattern.
	jumpRow = 0xFFFE
	// maxSeekTicks limits how much of a song Seek runs, about a day at 50 ticks per second.
	maxSeekTicks = 5_000_000
	// rowLogFormat is the logger format for the start of a row, with the position and row.
	rowLogFormat = "%3d %3d"
)

// noteMask has the parts of the row that a channel is processing. Repeats of a row by a pattern delay only
// have the command.
type noteMask uint8

const (
	maskNote noteMask = 1 << iota
	maskInstrument
	maskVolume
	maskCommand
)

// channelFlags are the state of a pattern channel.
type channelFlags uint8

const (
	// channelUpdate runs the command on each tick while the channel has a note, and channelUpdateAlways
	// also without one. channelUpdateVolume does the same for the volume column.
	channelUpdate channelFlags = 1 << iota
	channelUpdateAlways
	channelUpdateVolume
	// channelOn is set while the channel controls a note.
	channelOn
	channelPorta
	channelRowRead
	channelRandom // apply the random volume and panning
)

// channel is a pattern channel.
type channel struct {
	index uint8
	flags channelFlags
	mask  noteMask
	slot  *slot // the last note, or nil

	// The last values in the pattern. The note is 0 to 119, or a special note.
	note, instrument uint8
	volumeColumn     uint8
	command, param   uint8
	// The note and sample from the instrument's map. The sample is 1-based.
	mappedNote uint8
	sample     uint8

	volumeCommand, volumeParam uint8

	lastVolSlide  uint8
	lastPitch     uint8
	lastPorta     uint8 // for FlagCompatGxx
	lastOffset    uint8
	lastTremor    uint8
	lastArpeggio  uint8
	lastChanSlide uint8
	lastPanSlide  uint8
	lastRetrig    uint8
	lastTempo     uint8
	lastSpecial   uint8
	lastGlobal    uint8
	macro         uint8
	highOffset    uint8

	volumeSet         uint8
	pan, volume       uint8
	cutoff, resonance uint8
	loopRow           uint16
	loopCount         uint8
	volSlide          int8
	tremorCount       uint8
	tremorOn          uint8
	retrigCount       uint8
	portaTarget       int32
	vibratoOsc        oscillator
	tremoloOsc        oscillator
	panbrelloOsc      oscillator
	lastVibrato       int8
	lastTremolo       int8
	lastPanbrello     int8
	// work holds values of the command in progress. As in Impulse Tracker, commands share it, so one in the
	// volume column can change the values of the other.
	work [6]uint8
}

type oscillator struct {
	wave, pos, speed, depth uint8
}

// slotFlags are the state of a note and what a tick changed.
type slotFlags uint16

const (
	slotOn slotFlags = 1 << iota
	slotNoteOff
	slotFadeout
	slotStop // stop at the start of this tick
	slotNew
	slotMoved // the position changed
	slotMuted
	slotRecalcVolume
	slotRecalcPan
	slotUpdateMix
	slotFrequency
	slotVolumeEnvelope
	slotPanEnvelope
	slotPitchEnvelope
)

// loopKind is the loop that a note plays.
type loopKind uint8

const (
	loopNone loopKind = iota
	loopNormal
	loopSustain
)

// slot is a playing note. A channel controls its last note, and the earlier ones play on by themselves.
type slot struct {
	index int
	flags slotFlags
	host  uint8 // the channel, plus disowned
	owner *channel

	note, instrument uint8 // the instrument is 1-based
	inst             *Instrument
	sampleNumber     uint8 // from 0
	sample           *Sample
	newNote          NewNoteAction
	action           DuplicateAction

	// The set values last, and the other ones change for a tick.
	volume, volumeSet       uint8
	pan, panSet             uint8
	frequency, frequencySet int32
	channelVolume           uint8
	sampleVolume            uint8 // 0 to 128
	fadeout                 uint16
	vibratoPos              uint8
	vibratoDepth            uint16
	volumeEnvelope          envelopeState
	panEnvelope             envelopeState
	pitchEnvelope           envelopeState
	filterEnvelope          uint8
	cutoff, resonance       uint8 // the last ones of the channel

	loop        loopKind
	playingLoop loopKind // the one that the voice has
	start       int      // the position for slotMoved, in frames of the file
	// startBackward is set if the note goes on in the direction that a ping-pong loop was playing in.
	startBackward bool
	playing       bool // the voice is playing
	finalPan      uint8
	// finalVolume is 0 to 32768.
	finalVolume uint16
}

func (s *slot) finalVolume128() uint8 { return uint8(s.finalVolume >> 8) }

// envelopeState is a note's position in an envelope.
type envelopeState struct {
	value    int32 // in 1/65536
	delta    int32
	tick     int16
	nextTick int16
	point    uint8
}

// Player plays an IT module.
type Player struct {
	module     *Module
	mixer      *mixer.Mixer
	outputRate int
	opts       mixer.PlayerOptions
	channels   []*channel
	slots      [numSlots]slot
	// lastSlot is the note whose envelopes the next one can continue.
	lastSlot *slot
	logf     mixer.LoggerFunc
	loops    *mixer.LoopDetector
	// loopState is a buffer for songLooped.
	loopState []byte
	ended     bool
	// seeking runs the song without output. It ignores the Loop option.
	seeking    bool
	separation float32
	midi       midiState
	seed       [2]uint16

	globalVolume uint8
	speed        uint16 // ticks per row
	ticksLeft    uint16 // in the row, with the current tick
	tempo        uint8
	// order and row lead to the next row. Commands change them to jump.
	order        uint16
	row          uint16
	currentOrder uint16
	currentRow   uint16
	rows         int // in the current pattern
	breakRow     uint16
	// readPattern and readRow are the last row that was read.
	pattern      int
	readPattern  int
	readRow      uint16
	rowDelay     uint8 // passes through the row that are left, with the current one
	rowDelaySet  bool
	patternLoops bool // SBx jumps back
}

// noSample plays for sample numbers that the module doesn't have, and noInstrument for instruments.
var (
	noSample     = &Sample{}
	noInstrument = &Instrument{}
)

// NewPlayer returns a player for the module. A nil DefaultPan option uses the file's panning;
// otherwise the panning is scaled by DefaultPan/256. A nil VolumeRamp option is 5 ms.
func NewPlayer(m *Module, outputSampleRate int, opt *mixer.PlayerOptions) (*Player, error) {
	if err := validateModule(m); err != nil {
		return nil, err
	}
	if outputSampleRate <= 0 {
		return nil, fmt.Errorf("it: invalid output sample rate %d", outputSampleRate)
	}
	var opts mixer.PlayerOptions
	if opt != nil {
		opts = *opt
	}
	if opts.VolumeRamp == nil {
		ramp := defaultRamp
		opts.VolumeRamp = &ramp
	}
	mx, err := mixer.NewMixer(outputSampleRate, numSlots, minTempo, &opts)
	if err != nil {
		return nil, err
	}
	p := &Player{
		module:     m,
		mixer:      mx,
		outputRate: outputSampleRate,
		opts:       opts,
		logf:       func(string, ...any) {},
		separation: 1,
	}
	if opts.DefaultPan != nil {
		p.separation = float32(max(0, min(256, *opts.DefaultPan))) / 256
	}
	mx.SetGain(float32(m.MixVolume) / 128 * m.preAmp())
	mx.SetStereoWidth(p.separation)
	mx.SetImmediateTempo(true)
	rows := make([]int, len(m.Orders))
	for i, n := range m.Orders {
		if n < OrderSkip {
			rows[i] = p.patternRows(n)
		}
	}
	p.loops = mixer.NewLoopDetector(rows)
	for i := range m.ChannelCount {
		p.channels = append(p.channels, &channel{index: uint8(i)})
	}
	p.reset()
	p.start(0, 0)
	return p, nil
}

// preAmp returns the gain that old versions of ModPlug Tracker apply, which depends on the number of channels.
func (m *Module) preAmp() float32 {
	if (m.Version != 0x0214 || m.CompatibleVersion != 0x0202) && (m.Version != 0x0217 || m.CompatibleVersion != 0x0200) {
		return 1
	}
	table := [...]float32{
		0x60, 0x60, 0x60, 0x70, 0x80, 0x88, 0x90, 0x98, 0xA0, 0xA4, 0xA8, 0xAC, 0xB0, 0xB4, 0xB8, 0xBC,
	}
	return 0x40 / table[min((m.ChannelCount-1)/2, len(table)-1)]
}

func validateModule(m *Module) error {
	if m == nil {
		return errors.New("it: nil module")
	}
	if m.ChannelCount < 1 || m.ChannelCount > maxChannels {
		return fmt.Errorf("it: invalid channel count %d", m.ChannelCount)
	}
	if m.Upsampling < 1 {
		return fmt.Errorf("it: invalid upsampling %d", m.Upsampling)
	}
	if len(m.Orders) > maxOrders || len(m.Instruments) > maxInstruments || len(m.Samples) > maxSamples {
		return errors.New("it: too many orders, instruments, or samples")
	}
	for i, order := range m.Orders {
		if order < 0 || order > OrderEnd {
			return fmt.Errorf("it: order %d has the invalid pattern %d", i, order)
		}
	}
	for i, pattern := range m.Patterns {
		if len(pattern) == 0 {
			return fmt.Errorf("it: pattern %d has no rows", i)
		}
		for r, row := range pattern {
			if len(row) != m.ChannelCount {
				return fmt.Errorf("it: pattern %d row %d has %d notes, want %d", i, r, len(row), m.ChannelCount)
			}
		}
	}
	for i, inst := range m.Instruments {
		if inst == nil {
			return fmt.Errorf("it: instrument %d is nil", i+1)
		}
		for _, n := range inst.NoteMap {
			if n.Note >= numNotes {
				return fmt.Errorf("it: instrument %d maps to the invalid note %d", i+1, n.Note)
			}
		}
		for _, e := range []*Envelope{&inst.VolumeEnvelope, &inst.PanEnvelope, &inst.PitchEnvelope} {
			if e.Count < 0 || e.Count > envelopePoints || e.LoopStart >= envelopePoints && e.Flags&EnvelopeLoop != 0 ||
				e.SustainStart >= envelopePoints && e.Flags&EnvelopeSustain != 0 {
				return fmt.Errorf("it: instrument %d has an invalid envelope", i+1)
			}
		}
	}
	for i, s := range m.Samples {
		if s == nil {
			return fmt.Errorf("it: sample %d is nil", i+1)
		}
		if s.Length < 0 || s.Length > len(s.Data.Left) || (s.Data.Right != nil && len(s.Data.Right) != len(s.Data.Left)) {
			return fmt.Errorf("it: sample %d length %d doesn't match its data", i+1, s.Length)
		}
		for _, l := range []*Loop{s.Loop, s.SustainLoop} {
			if l != nil && (l.Start < 0 || l.Start >= l.End || l.End > l.PlayEnd || l.PlayEnd > len(l.Data.Left) ||
				l.PlayEnd > len(l.LoopData.Left)) {
				return fmt.Errorf("it: sample %d loop %d-%d is outside the sample", i+1, l.Start, l.End)
			}
		}
	}
	return nil
}

// reset restores the initial state of the song, its channels, and its notes.
func (p *Player) reset() {
	m := p.module
	p.speed = uint16(m.InitialSpeed)
	if p.speed == 0 {
		p.speed = defaultSpeed
	}
	p.setTempo(max(m.InitialTempo, minTempo))
	p.globalVolume = m.GlobalVolume
	p.midi = midiState{}
	p.seed = [2]uint16{0x1234, 0x5678}
	p.lastSlot = nil
	for i, ch := range p.channels {
		set := m.ChannelSettings[i]
		*ch = channel{index: ch.index, pan: set.Pan, volume: set.Volume}
	}
	p.resetFilters()
	for i := range p.slots {
		p.mixer.Voice(i).Reset()
		p.slots[i] = slot{index: i, sample: noSample, inst: noInstrument}
	}
}

// start positions playback so that the next tick starts the row. The position can be past the last one.
func (p *Player) start(order, row int) {
	p.ticksLeft = 1
	p.order = uint16(order - 1)
	p.row = jumpRow
	p.breakRow = uint16(row)
	p.rows = 0
	p.readPattern = -1
	p.rowDelay = 1
	p.rowDelaySet = false
	p.ended = false
	p.loops.Reset()
	p.mixer.ResetClock()
}

// patternRows returns the number of rows of a pattern. One that the module doesn't have is empty.
func (p *Player) patternRows(n int) int {
	if n < len(p.module.Patterns) {
		return len(p.module.Patterns[n])
	}
	return defaultRows
}

// Seek moves playback to a row of a position in the order list. It runs the song up to there to restore
// its state, such as the tempo and volumes. Notes from before the row don't sound. A row that the song
// doesn't play starts with the initial state.
func (p *Player) Seek(order, row int) error {
	orders := p.module.Orders
	if order < 0 || order >= len(orders) {
		return fmt.Errorf("it: seek order %d out of range [0,%d)", order, len(orders))
	}
	if orders[order] >= maxPatternOrder {
		return fmt.Errorf("it: seek order %d has no pattern", order)
	}
	if rows := p.patternRows(orders[order]); row < 0 || row >= rows {
		return fmt.Errorf("it: seek row %d out of range [0,%d)", row, rows)
	}
	found, err := p.run(order, row)
	if err != nil {
		return err
	}
	if !found {
		p.reset()
		p.start(order, row)
	}
	for i := range p.slots {
		p.mixer.Voice(i).Stop()
	}
	p.mixer.ResetClock()
	return nil
}

// run plays the song from the start without output until the next tick reads the row. It reports false
// if the song ends first.
func (p *Player) run(order, row int) (bool, error) {
	p.seeking = true
	logf := p.logf
	p.logf = func(string, ...any) {}
	defer func() {
		p.seeking = false
		p.logf = logf
	}()
	p.reset()
	p.start(0, 0)
	for range maxSeekTicks {
		if p.ticksLeft == 1 && p.rowDelay == 1 {
			if o, r, ok := p.nextRow(); !ok {
				return false, nil
			} else if int(o) == order && p.rowInPattern(o, r) == row {
				return true, nil
			}
		}
		if err := p.mixer.SkipTick(p); errors.Is(err, mixer.ErrEndOfSong) {
			return false, nil
		} else if err != nil {
			return false, err
		}
	}
	return false, nil
}

// looping reports whether the song repeats at its end.
func (p *Player) looping() bool {
	return p.opts.Loop && !p.seeking
}

// SetLogger sets the function that logs rows as they play. Nil turns logging off.
func (p *Player) SetLogger(fn mixer.LoggerFunc) {
	if fn == nil {
		fn = func(string, ...any) {}
	}
	p.logf = fn
}

// Process fills the two output buffers with the next samples of the song.
func (p *Player) Process(out [][]float32) (int, error) {
	if p.ended {
		return 0, mixer.ErrEndOfSong
	}
	return p.mixer.Process(out, p)
}

// Tick plays one tick.
func (p *Player) Tick() error {
	if p.ended {
		return mixer.ErrEndOfSong
	}
	for i := range p.slots {
		s := &p.slots[i]
		if s.flags&slotOn == 0 {
			continue
		}
		// The sample ended during the last tick.
		if s.playing && !p.mixer.Voice(i).Playing() {
			s.release()
			continue
		}
		if s.volume != s.volumeSet {
			s.volume = s.volumeSet
			s.flags |= slotRecalcVolume
		}
		if s.frequency != s.frequencySet {
			s.frequency = s.frequencySet
			s.flags |= slotFrequency
		}
	}
	if err := p.updateRow(); err != nil {
		p.ended = true
		return err
	}
	for i := range p.slots {
		s := &p.slots[i]
		if s.flags&slotOn != 0 {
			p.updateNote(s)
		}
		p.syncVoice(s)
	}
	return nil
}

// release ends the note, which frees the slot.
func (s *slot) release() {
	s.flags = 0
	if s.host&disowned == 0 && s.owner != nil {
		s.owner.flags &^= channelOn
	}
}

// updateRow starts the next row or runs the commands of the current one.
func (p *Player) updateRow() error {
	p.ticksLeft--
	if p.ticksLeft > 0 {
		for _, ch := range p.channels {
			if ch.flags&channelOn != 0 && ch.flags&channelUpdateVolume != 0 {
				p.tickVolumeCommand(ch)
			}
			if ch.flags&channelUpdateAlways != 0 || ch.flags&channelUpdate != 0 && ch.flags&channelOn != 0 {
				p.tickCommand(ch)
			}
		}
		return nil
	}
	p.ticksLeft = p.speed
	p.rowDelay--
	if p.rowDelay > 0 {
		for _, ch := range p.channels {
			if ch.flags&channelRowRead == 0 || ch.mask&maskCommand == 0 {
				continue
			}
			mask := ch.mask
			ch.mask = maskCommand
			p.startCommand(ch)
			ch.mask = mask
		}
		return nil
	}
	p.rowDelay = 1
	p.rowDelaySet = false
	order, row, ok := p.nextRow()
	if !ok {
		return mixer.ErrEndOfSong
	}
	// With a jump to a position and a pattern loop on the same row, the loop plays first.
	if int(p.row+1) >= p.rows {
		p.breakRow = 0
		p.order, p.currentOrder = order, order
		p.pattern = p.module.Orders[order]
	}
	p.row = row
	return p.readNotes()
}

// maxPatternOrder is the first number in the order list that isn't a pattern.
const maxPatternOrder = 200

// nextRow returns the position and row that follow the current ones. The row can be past the end of the
// pattern. It returns false at the end of the song.
func (p *Player) nextRow() (order, row uint16, ok bool) {
	row = p.row + 1
	if int(row) < p.rows {
		return p.currentOrder, row, true
	}
	order = p.order + 1
	orders := p.module.Orders
	wrapped := false
	for {
		switch {
		case int(order) < len(orders) && orders[order] < maxPatternOrder:
			return order, p.breakRow, true
		case int(order) < len(orders) && orders[order] == OrderSkip:
			order++
		case wrapped || !p.looping():
			return 0, 0, false
		default:
			order = 0
			wrapped = true
		}
	}
}

// rowInPattern returns the row that plays for a row that can be past the end of the pattern.
func (p *Player) rowInPattern(order, row uint16) int {
	if int(row) >= p.patternRows(p.module.Orders[order]) {
		return 0
	}
	return int(row)
}

// readNotes reads the row and starts its notes and commands.
func (p *Player) readNotes() error {
	p.patternLoops = false
	var pattern [][]Note
	if p.pattern < len(p.module.Patterns) {
		pattern = p.module.Patterns[p.pattern]
	}
	p.readRow++
	if p.pattern != p.readPattern || p.readRow != p.row {
		p.rows = p.patternRows(p.pattern)
		if int(p.row) >= p.rows {
			p.row = 0
		}
		p.readPattern, p.readRow = p.pattern, p.row
		// After a jump, Impulse Tracker unpacks the pattern up to the row, so the channels remember the
		// notes from there.
		for _, row := range pattern[:min(len(pattern), int(p.row))] {
			for i, ch := range p.channels {
				ch.read(row[i])
			}
		}
	}
	p.currentRow = p.row
	if !p.looping() && p.songLooped() {
		return mixer.ErrEndOfSong
	}
	p.logf(rowLogFormat, int(p.currentOrder), int(p.row))
	for _, ch := range p.channels {
		ch.flags &^= channelUpdate | channelUpdateAlways | channelRowRead | channelUpdateVolume
	}
	row := int(p.row)
	for i, ch := range p.channels {
		var n Note
		if pattern != nil {
			n = pattern[row][i]
		}
		p.logf(" | %s", n)
		if n == (Note{}) {
			continue
		}
		ch.mask = ch.read(n)
		ch.command, ch.param = n.Command, n.Param
		p.startNote(ch)
	}
	p.logf("\n")
	return nil
}

// read remembers the values of a note, and returns which ones it has.
func (ch *channel) read(n Note) noteMask {
	var mask noteMask
	if n.Note != NoteNone {
		mask |= maskNote
		ch.note = n.Note
		if n.Note <= NoteMax {
			ch.note = n.Note - 1
		}
	}
	if n.Instrument != 0 {
		mask |= maskInstrument
		ch.instrument = n.Instrument
	}
	if n.HasVolume {
		mask |= maskVolume
		ch.volumeColumn = n.Volume
	}
	if n.Command != 0 {
		mask |= maskCommand
	}
	return mask
}

// songLooped records the row about to play and reports whether the song repeats from here. Rows
// replayed by a pattern loop aren't a song loop. A jump out of a loop can leave its count set, so while a
// loop is active the song repeats once the whole sequencing state is the same as before.
func (p *Player) songLooped() bool {
	visited := p.loops.Visit(int(p.currentOrder), int(p.row))
	active := p.breakRow != 0 || p.order != p.currentOrder
	for _, ch := range p.channels {
		active = active || ch.loopCount > 0
	}
	if !active {
		return visited
	}
	le := binary.LittleEndian
	p.loopState = le.AppendUint16(p.loopState[:0], p.order)
	p.loopState = le.AppendUint16(p.loopState, p.currentOrder)
	p.loopState = le.AppendUint16(p.loopState, p.row)
	p.loopState = le.AppendUint16(p.loopState, p.breakRow)
	for _, ch := range p.channels {
		p.loopState = append(le.AppendUint16(p.loopState, ch.loopRow), ch.loopCount)
	}
	return p.loops.VisitState(p.loopState)
}

func (p *Player) setTempo(bpm uint8) {
	p.tempo = bpm
	if err := p.mixer.SetBPM(float64(bpm)); err != nil {
		p.logf("%s\n", err)
	}
}

// random is Impulse Tracker's random number generator.
func (p *Player) random() uint8 {
	r1, r2 := p.seed[0], p.seed[1]
	r3, r4 := r2, r2
	r1 += r2
	r1 = r1<<(r3&15) | r1>>((16-r3)&15)
	r1 ^= r4
	r3 = r3>>8 | r3<<8
	r2 += r3
	r4 += r2
	r1 -= r4 + r2&1
	p.seed = [2]uint16{r1, r4}
	return uint8(r1)
}

// randomWave returns a value for waveRandom.
func (p *Player) randomWave() int8 {
	return int8(p.random()&127) - 64
}

func (p *Player) sampleAt(n uint8) *Sample {
	if n == 0 || int(n) > len(p.module.Samples) {
		return noSample
	}
	return p.module.Samples[n-1]
}

func (p *Player) instrumentAt(n uint8) *Instrument {
	if n == 0 || int(n) > len(p.module.Instruments) {
		return noInstrument
	}
	return p.module.Instruments[n-1]
}

func (p *Player) hasFlag(flag uint16) bool {
	return p.module.Flags&flag != 0
}

// loopOf returns a loop of the note's sample, or nil.
func (s *slot) loopOf(kind loopKind) *Loop {
	switch kind {
	case loopNormal:
		return s.sample.Loop
	case loopSustain:
		return s.sample.SustainLoop
	case loopNone:
	}
	return nil
}

// updateLoop chooses the loop, which changes with a note off.
func (s *slot) updateLoop() {
	last := s.loop
	defer func() {
		if s.loop != last {
			s.flags |= slotUpdateMix
		}
	}()
	switch {
	case s.sample.SustainLoop != nil && s.flags&slotNoteOff == 0:
		s.loop = loopSustain
	case s.sample.Loop != nil:
		s.loop = loopNormal
	default:
		s.loop = loopNone
	}
}

// loopEnd returns the end of the loop or sample that the note plays, in frames of the file.
func (p *Player) loopEnd(s *slot) int {
	end := s.sample.Length
	if l := s.loopOf(s.loop); l != nil {
		end = l.End
	}
	return end / p.module.Upsampling
}

// loopsBackward reports whether the note is playing a ping-pong loop backward.
func (p *Player) loopsBackward(s *slot) bool {
	if !s.playing {
		return false
	}
	_, backward := s.samplePosition(p.mixer.Voice(s.index).Pos())
	return backward
}

// updateNote applies the envelopes, fadeout, and auto-vibrato, and calculates the volume and panning.
func (p *Player) updateNote(s *slot) {
	instruments := p.hasFlag(FlagInstruments)
	if instruments {
		p.updateEnvelopes(s)
	}
	if s.flags&slotRecalcVolume != 0 {
		s.flags = s.flags&^slotRecalcVolume | slotUpdateMix
		if instruments {
			v := uint32(s.volume) * uint32(s.channelVolume) * uint32(s.fadeout) >> 7
			v = v * uint32(s.sampleVolume) >> 7
			v = v * uint32(uint16(s.volumeEnvelope.value>>8)) >> 14
			s.finalVolume = uint16(v * uint32(p.globalVolume) >> 7)
		} else {
			v := uint32(s.volume) * uint32(s.channelVolume) * uint32(s.sampleVolume) >> 4
			s.finalVolume = uint16(v * uint32(p.globalVolume) >> 7)
		}
	}
	if s.flags&slotRecalcPan != 0 {
		s.flags = s.flags&^slotRecalcPan | slotUpdateMix
		s.finalPan = s.pan
		if s.pan != PanSurround {
			pan := int(s.pan)
			if instruments {
				// The range of the envelope is the distance to the nearest side.
				room := panCenter - max(pan-panCenter, panCenter-pan)
				pan += room * int(int8(s.panEnvelope.value>>16)) >> 5
			}
			s.finalPan = uint8((pan-panCenter)*int(p.module.Separation>>1)>>6 + panCenter)
		}
	}
	p.autoVibrato(s)
}

// updateEnvelopes moves the envelopes and the fadeout by a tick.
func (p *Player) updateEnvelopes(s *slot) {
	inst := s.inst
	released := s.flags&slotNoteOff != 0
	if s.flags&slotPitchEnvelope != 0 && s.pitchEnvelope.advance(&inst.PitchEnvelope, released) {
		s.flags &^= slotPitchEnvelope
	}
	value := int(int16(s.pitchEnvelope.value >> 8))
	if inst.PitchEnvelope.Flags&EnvelopeFilter == 0 {
		if slide := value >> 3; slide != 0 {
			p.slideLinear(s, slide)
		}
	} else {
		s.filterEnvelope = uint8(min(value>>6+128, maxFilterEnvelope))
		s.flags |= slotUpdateMix
	}

	if s.flags&slotPanEnvelope != 0 {
		s.flags |= slotRecalcPan
		if s.panEnvelope.advance(&inst.PanEnvelope, released) {
			s.flags &^= slotPanEnvelope
		}
	}

	end := false
	if s.flags&slotVolumeEnvelope != 0 {
		s.flags |= slotRecalcVolume
		if s.volumeEnvelope.advance(&inst.VolumeEnvelope, released) {
			s.flags &^= slotVolumeEnvelope
			if s.volumeEnvelope.value&0xFF0000 == 0 {
				end = true
			} else {
				s.flags |= slotFadeout
			}
		} else if released && inst.VolumeEnvelope.Flags&EnvelopeLoop != 0 {
			s.flags |= slotFadeout
		}
	} else if released {
		s.flags |= slotFadeout
	}
	if s.flags&slotFadeout != 0 && !end {
		s.fadeout -= inst.Fadeout
		if int16(s.fadeout) <= 0 {
			s.fadeout = 0
			end = true
		}
		s.flags |= slotRecalcVolume
	}
	if end {
		s.disown()
		s.flags |= slotRecalcVolume | slotStop
	}
}

// disown makes the note play on without its channel, which has no note then.
func (s *slot) disown() {
	if s.host&disowned == 0 {
		s.host |= disowned
		s.owner.flags &^= channelOn
	}
}

// advance moves the envelope by a tick and reports whether it is at the last point.
func (st *envelopeState) advance(e *Envelope, released bool) bool {
	if st.tick < st.nextTick {
		st.tick++
		st.value += st.delta
		return false
	}
	point := int(st.point)
	st.value = int32(e.Points[point].Value) << 16
	next := point + 1
	loop, start, end := e.Flags&EnvelopeLoop != 0, e.LoopStart, e.LoopEnd
	if e.Flags&EnvelopeSustain != 0 && !released {
		loop, start, end = true, e.SustainStart, e.SustainEnd
	}
	if loop && next > int(end) {
		st.point = start
		st.tick = int16(e.Points[start].Tick)
		st.nextTick = st.tick
		return false
	}
	if next >= e.Count {
		return true
	}
	from, to := e.Points[point], e.Points[next]
	st.nextTick = int16(to.Tick)
	st.tick = int16(from.Tick) + 1
	ticks := int32(int16(to.Tick - from.Tick))
	if ticks == 0 {
		ticks = 1
	}
	st.delta = (int32(to.Value) - int32(from.Value)) << 16 / ticks
	st.point = uint8(next)
	return false
}

// autoVibrato applies the vibrato of the sample.
func (p *Player) autoVibrato(s *slot) {
	smp := s.sample
	if smp.VibratoDepth == 0 {
		return
	}
	s.vibratoDepth += uint16(smp.VibratoRate)
	if s.vibratoDepth>>8 > uint16(smp.VibratoDepth) {
		s.vibratoDepth = uint16(smp.VibratoDepth)<<8 | s.vibratoDepth&0xFF
	}
	if smp.VibratoSpeed == 0 {
		return
	}
	var v int8
	if smp.VibratoType == waveRandom {
		v = p.randomWave()
	} else {
		s.vibratoPos += smp.VibratoSpeed
		v = waveform(smp.VibratoType, s.vibratoPos)
	}
	if slide := int(v) * int(s.vibratoDepth>>8) >> 6; slide != 0 {
		p.slideLinear(s, slide)
	}
}

// slideLinear raises the frequency by slide in 1/64 of a semitone.
func (p *Player) slideLinear(s *slot, slide int) {
	s.flags |= slotFrequency
	freq := uint64(int64(s.frequency))
	switch {
	case slide < 0:
		ratio := uint64(0)
		if slide >= -15 {
			ratio = uint64(fineSlideDown[-slide])
		} else {
			ratio = uint64(slideDown[min(-slide>>2, len(slideDown)-1)])
		}
		s.frequency = int32(freq * ratio >> 16)
		return
	case slide <= 15:
		freq = freq * uint64(fineSlideUp[slide]) >> 16
	default:
		freq = freq * uint64(slideUp[min(slide>>2, len(slideUp)-1)]) >> 16
	}
	if freq > math.MaxUint32 {
		p.tooHigh(s)
		return
	}
	s.frequency = int32(uint32(freq))
}

// slidePitch raises the frequency by slide in 1/64 of a semitone, or in Amiga periods.
func (p *Player) slidePitch(s *slot, slide int) {
	if p.hasFlag(FlagLinear) {
		p.slideLinear(s, slide)
		return
	}
	s.flags |= slotFrequency
	freq := uint64(int64(s.frequency))
	change := freq * uint64(max(slide, -slide))
	if change > math.MaxUint32 {
		p.tooHigh(s)
		return
	}
	product := freq * periodBase
	var divisor uint64
	if slide < 0 {
		divisor = change + periodBase
		for divisor > math.MaxUint32 {
			divisor >>= 1
			product >>= 1
		}
	} else {
		if change >= periodBase {
			p.tooHigh(s)
			return
		}
		divisor = periodBase - change
	}
	if divisor <= product>>32 {
		p.tooHigh(s)
		return
	}
	s.frequency = int32(uint32(product / divisor))
}

// tooHigh stops a note that slides out of range.
func (p *Player) tooHigh(s *slot) {
	s.flags |= slotStop
	if s.owner != nil {
		s.owner.flags &^= channelOn
	}
}

// syncVoice passes what the tick changed to the note's voice.
func (p *Player) syncVoice(s *slot) {
	v := p.mixer.Voice(s.index)
	if s.flags&slotOn == 0 || s.flags&slotStop != 0 {
		s.flags &^= slotOn | slotStop
		s.playing = false
		if v.Playing() {
			v.Stop()
		}
		return
	}
	if s.frequency < 0 || s.frequency >= maxFrequency {
		s.release()
		s.playing = false
		v.Stop()
		return
	}
	p.syncPosition(s, v)
	if s.flags&slotFrequency != 0 {
		// The delta has 32 bits of fraction, rounded as in it2play, so samples end on the same tick.
		reciprocal := uint64(math.Round((1 << 46) / float64(p.outputRate)))
		delta := float64(uint64(s.frequency)*reciprocal>>14) / (1 << 32)
		v.SetDelta(delta * float64(p.module.Upsampling))
	}
	if s.flags&slotUpdateMix != 0 {
		p.syncFilter(s, v)
	}
	if s.flags&(slotUpdateMix|slotFrequency) != 0 {
		p.syncVolume(s, v)
	}
	s.flags &^= slotNew | slotMoved | slotFrequency | slotUpdateMix
}

// syncPosition starts the sample, or moves it to the position and loop that the tick changed to.
func (p *Player) syncPosition(s *slot, v *mixer.Voice) {
	data, playEnd := s.sample.Data, s.sample.Length
	loop := s.loopOf(s.loop)
	if loop != nil {
		data, playEnd = loop.Data, loop.PlayEnd
	}
	setLoop := func() {
		if loop != nil {
			v.SetLoop(loop.LoopData, loop.Start, loop.PlayEnd)
		} else {
			v.SetLoop(mixer.Sample{}, 0, 0)
		}
	}
	start := s.start * p.module.Upsampling
	if s.startBackward {
		start = int(loopPosition(float64(start), true, loop))
	}
	switch {
	case s.flags&slotMoved != 0 && s.flags&slotNew != 0:
		v.Trigger(data, start, playEnd)
		setLoop()
		s.playing = v.Playing()
	case s.flags&slotMoved != 0:
		v.Continue(data, float64(start), playEnd)
		setLoop()
		s.playing = v.Playing()
	default:
		if s.flags&slotNew != 0 {
			v.ClearFilter()
		}
		if s.playing && s.loop != s.playingLoop {
			pos, backward := s.samplePosition(v.Pos())
			v.Continue(data, loopPosition(pos, backward, loop), playEnd)
			setLoop()
			s.playing = v.Playing()
		}
	}
	s.playingLoop = s.loop
}

// samplePosition converts the position of the voice to one in the sample, and reports whether the note is
// playing a ping-pong loop backward.
func (s *slot) samplePosition(pos float64) (float64, bool) {
	if old := s.loopOf(s.playingLoop); old != nil && pos >= float64(old.End) {
		// The reversed points follow the end, where the last point repeats.
		return max(mirror(pos, old.End), 0), true
	}
	return pos, false
}

// mirror converts between a position in a ping-pong loop and its place among the reversed points. As in Impulse
// Tracker's drivers, both are in the same point.
func mirror(pos float64, end int) float64 {
	point, frac := math.Modf(pos)
	if frac > 0 {
		frac = 1 - frac
	}
	return float64(2*end-1) - point + frac
}

// loopPosition converts a position in the sample to one in the data of the loop, or of the whole sample if
// loop is nil.
func loopPosition(pos float64, backward bool, loop *Loop) float64 {
	if loop == nil {
		return pos
	}
	start, end := float64(loop.Start), float64(loop.End)
	length := end - start
	switch {
	case !loop.PingPong:
		if pos >= end {
			return start + math.Mod(pos-end, length)
		}
	case backward && pos >= start+1:
		return mirror(min(pos, end-1), loop.End)
	case backward:
		// It turns around at the start.
		pos = start + math.Mod(math.Abs(start-pos), 2*length)
	case pos >= end:
		// The reversed points follow the end.
		pos = end + math.Mod(pos-end, 2*length)
		if pos >= end+length {
			pos -= 2 * length
		}
	}
	return min(pos, float64(loop.PlayEnd-1))
}

// syncFilter sets the voice's filter. A filter that is fully open changes nothing, so the last one stays.
func (p *Player) syncFilter(s *slot, v *mixer.Voice) {
	if s.host&disowned == 0 {
		s.cutoff, s.resonance = s.owner.cutoff, s.owner.resonance
	}
	if cutoff := int(s.filterEnvelope) * int(s.cutoff); cutoff != maxCutoff*maxFilterEnvelope || s.resonance != 0 {
		v.SetFilter(p.filterCoefficients(cutoff, s.resonance))
	}
}

func (p *Player) syncVolume(s *slot, v *mixer.Voice) {
	volume := float32(s.finalVolume) / 32768
	// A sample that doesn't move is silent.
	if s.flags&slotMuted != 0 || s.frequency == 0 {
		volume = 0
	}
	v.SetVolume(volume)
	switch {
	case !p.hasFlag(FlagStereo):
		v.SetGains(1, 1)
	case s.finalPan == PanSurround && p.separation > 0:
		v.SetGains(0.5, -0.5)
	case s.finalPan == PanSurround:
		v.SetGains(0.5, 0.5)
	default:
		v.SetGains(mixer.LinearPan((float32(s.finalPan) - panCenter) / panCenter * p.separation))
	}
}
