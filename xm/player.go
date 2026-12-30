package xm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/samuel/gomod/mixer"
)

// The replayer is a port of ft2play (Copyright (c) 2020-2025 Olav Sørensen, BSD 3-Clause License), a C
// port of the FastTracker 2.09 replay routine. Note triggering, envelopes, effects, volume ramping, and
// the order in which rows and positions advance match it, including its quirks.

const (
	// c4Freq is the rate of a sample without a relative note at C-4.
	c4Freq = 8363
	// amigaC4Period is the period of C-4 with Amiga periods.
	amigaC4Period = 1712
	maxPeriod     = 31999
	maxVolume     = 64
	maxFadeout    = 32768
	// numNotes is the number of notes that a note and a relative note can add up to.
	numNotes      = 120
	defaultTempo  = 125
	defaultPan    = 128
	defaultVolume = 64
	defaultRamp   = 5 * time.Millisecond
	// minTempo is the smallest Fxx value that sets the tempo instead of the speed.
	minTempo = 32
	// ft2Instruments is the number of instruments in FT2. It ignores instrument numbers above it.
	ft2Instruments = 128
	// mixGain is the volume of a channel in the mix, which is an amplification of 10 in FT2.
	mixGain = 10.0 / 32
	// maxSeekTicks limits how much of a song Seek runs, about a day at 50 ticks per second.
	maxSeekTicks = 5_000_000
	// rowLogFormat is the logger format for the start of a row, with the position and row.
	rowLogFormat = "%3d %3d"
)

// status flags record what a tick changed. Values reach the voice only when their flag is set.
type status uint8

const (
	statusVolume status = 1 << iota
	statusPeriod
	statusPan
	// statusQuick makes the volume change take the short ramp instead of the whole tick.
	statusQuick
)

type channel struct {
	voice  *mixer.Voice
	status status

	// Row data.
	note, instrument  uint8
	volColumn         uint8
	effect, param     uint8
	currentInstrument uint8 // the last instrument number
	currentNote       uint8

	inst         *Instrument // the instrument that is playing
	sample       *Sample
	relativeNote int8
	finetune     int8

	// The volume and period that slides change, and the ones for output, which tremolo, vibrato, and
	// arpeggio change for a tick.
	volume, outVolume       uint8
	period, outPeriod       uint16
	pan                     uint8
	sampleVolume, samplePan uint8

	// The output with envelopes, fadeout, and auto-vibrato. The volume is 0 to 256.
	finalVolume uint16
	finalPan    uint8
	finalPeriod uint16

	volumeEnvelope envelopeState
	panEnvelope    envelopeState
	sustained      bool // no key off yet
	fadeout        uint16
	fadeoutSpeed   uint16
	autoVibPos     uint8
	autoVibDepth   uint16
	autoVibSweep   uint16

	portaTarget uint16
	portaSpeed  uint16
	portaDir    portaDirection
	glissando   bool

	// waveforms holds the vibrato waveform in the low 4 bits and the tremolo waveform in the high 4.
	waveforms                uint8
	vibratoPos, vibratoSpeed uint8
	vibratoDepth             uint8
	tremoloPos, tremoloSpeed uint8
	tremoloDepth             uint8
	tremorPos                uint8 // bit 7 is set while the sound is on
	retrigCount, retrigSpeed uint8
	retrigVolume             uint8
	loopRow, loopCount       uint8
	offset                   uint8
	lastVolSlide             uint8
	lastFineVolUp            uint8
	lastFineVolDown          uint8
	lastGlobalSlide          uint8
	lastPanSlide             uint8
	lastTremor               uint8
	lastPortaUp              uint8
	lastPortaDown            uint8
	lastFinePortaUp          uint8
	lastFinePortaDown        uint8
	lastExtraFineUp          uint8
	lastExtraFineDown        uint8
}

type portaDirection uint8

const (
	portaNone portaDirection = iota
	portaHigher
	portaLower
)

// envelopeState is a channel's position in an envelope.
type envelopeState struct {
	tick  uint16
	value uint16 // in 1/256
	step  int16  // added to value on each tick
	point uint8  // the point after the current position
}

// Player plays an XM module.
type Player struct {
	module     *Module
	mixer      *mixer.Mixer
	outputRate int
	opts       mixer.PlayerOptions
	channels   []*channel
	logf       mixer.LoggerFunc
	loops      *mixer.LoopDetector
	// loopState is a buffer for songLooped.
	loopState []byte
	ended     bool
	// lastTick is set when the song ends after the playing tick.
	lastTick bool
	// seeking runs the song without output. It ignores the Loop option.
	seeking    bool
	separation float32
	periods    *[numPeriods]uint16

	globalVolume uint8
	speed        uint16 // ticks per row
	ticksLeft    uint16 // in the row, with the current tick
	order        int
	row          int
	rows         int // in the current pattern
	breakRow     uint8
	loopJump     bool // E6x: go to breakRow
	orderJump    bool // Bxx or Dxx: go to breakRow of the next position
	patternDelay uint8
	delayedRows  uint8 // passes through the row that are left, with the current one
}

// noInstrument plays for instrument numbers that the module doesn't have.
var noInstrument = &Instrument{Samples: []*Sample{{Pan: defaultPan}}}

// noSample plays for sample numbers that the instrument doesn't have.
var noSample = &Sample{Volume: defaultVolume, Pan: defaultPan}

// NewPlayer returns a player for the module. A nil DefaultPan option uses the file's panning;
// otherwise the panning is scaled by DefaultPan/256. A nil VolumeRamp option is 5 ms, as in FT2.
func NewPlayer(m *Module, outputSampleRate int, opt *mixer.PlayerOptions) (*Player, error) {
	if err := validateModule(m); err != nil {
		return nil, err
	}
	if outputSampleRate <= 0 {
		return nil, fmt.Errorf("xm: invalid output sample rate %d", outputSampleRate)
	}
	var opts mixer.PlayerOptions
	if opt != nil {
		opts = *opt
	}
	if opts.VolumeRamp == nil {
		ramp := defaultRamp
		opts.VolumeRamp = &ramp
	}
	mx, err := mixer.NewMixer(outputSampleRate, m.ChannelCount, defaultTempo, &opts)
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
		periods:    &amigaPeriods,
	}
	if m.LinearPeriods {
		p.periods = &linearPeriods
	}
	if opts.DefaultPan != nil {
		p.separation = float32(max(0, min(256, *opts.DefaultPan))) / 256
	}
	mx.SetGain(mixGain)
	mx.SetStereoWidth(p.separation)
	mx.SetImmediateTempo(true)
	rows := make([]int, len(m.Orders))
	for i := range m.Orders {
		rows[i] = p.patternRows(i)
	}
	p.loops = mixer.NewLoopDetector(rows)
	for i := range m.ChannelCount {
		p.channels = append(p.channels, &channel{voice: mx.Voice(i)})
	}
	p.reset()
	p.start(0, 0)
	return p, nil
}

func validateModule(m *Module) error {
	if m == nil {
		return errors.New("xm: nil module")
	}
	if m.ChannelCount < 1 {
		return errors.New("xm: no channels")
	}
	if m.Upsampling < 1 {
		return fmt.Errorf("xm: invalid upsampling %d", m.Upsampling)
	}
	if m.Restart < 0 || (m.Restart > 0 && m.Restart >= len(m.Orders)) {
		return fmt.Errorf("xm: restart position %d is outside the song", m.Restart)
	}
	for i, pattern := range m.Patterns {
		if len(pattern) == 0 {
			return fmt.Errorf("xm: pattern %d has no rows", i)
		}
		for r, row := range pattern {
			if len(row) != m.ChannelCount {
				return fmt.Errorf("xm: pattern %d row %d has %d notes, want %d", i, r, len(row), m.ChannelCount)
			}
		}
	}
	for i, inst := range m.Instruments {
		if inst == nil {
			return fmt.Errorf("xm: instrument %d is nil", i+1)
		}
		for _, e := range []*Envelope{&inst.VolumeEnvelope, &inst.PanEnvelope} {
			if e.Count < 0 || e.Count > envelopePoints || e.LoopStart >= envelopePoints && e.Flags&EnvelopeLoop != 0 {
				return fmt.Errorf("xm: instrument %d has an invalid envelope", i+1)
			}
		}
		for j, s := range inst.Samples {
			if s == nil {
				return fmt.Errorf("xm: instrument %d sample %d is nil", i+1, j)
			}
			if s.Length < 0 || s.Length > len(s.Data.Left) || (s.Data.Right != nil && len(s.Data.Right) != len(s.Data.Left)) {
				return fmt.Errorf("xm: instrument %d sample %d length %d doesn't match its data", i+1, j, s.Length)
			}
			if s.Loop && (s.LoopStart < 0 || s.LoopStart >= s.LoopEnd || s.LoopEnd > s.Length) {
				return fmt.Errorf("xm: instrument %d sample %d loop %d-%d is outside the sample", i+1, j, s.LoopStart, s.LoopEnd)
			}
		}
	}
	return nil
}

// reset restores the initial state of the song and its channels.
func (p *Player) reset() {
	p.speed = uint16(max(1, min(p.module.InitialSpeed, math.MaxUint16)))
	tempo := p.module.InitialTempo
	if tempo <= 0 {
		tempo = defaultTempo
	}
	p.setTempo(tempo)
	p.globalVolume = maxVolume
	for _, ch := range p.channels {
		ch.voice.Reset()
		*ch = channel{
			voice: ch.voice, inst: noInstrument, sample: noInstrument.Samples[0],
			samplePan: defaultPan, pan: defaultPan, finalPan: defaultPan,
			status: statusVolume | statusPan,
		}
	}
}

// start positions playback so that the next tick starts the row.
func (p *Player) start(order, row int) {
	p.ticksLeft = 1
	p.order = order
	p.row = row
	p.breakRow = 0
	p.loopJump, p.orderJump = false, false
	p.patternDelay, p.delayedRows = 0, 0
	p.ended = order >= len(p.module.Orders)
	p.lastTick = false
	if !p.ended {
		p.rows = p.patternRows(order)
	}
	p.loops.Reset()
	p.mixer.ResetClock()
}

// pattern returns the pattern at a position, or nil if the module doesn't have it.
func (p *Player) pattern(order int) [][]Note {
	if n := p.module.Orders[order]; n >= 0 && n < len(p.module.Patterns) {
		return p.module.Patterns[n]
	}
	return nil
}

// patternRows returns the number of rows at a position.
func (p *Player) patternRows(order int) int {
	if pattern := p.pattern(order); pattern != nil {
		return len(pattern)
	}
	return defaultRows
}

// Seek moves playback to a row of a position in the order list. It runs the song up to there to restore
// its state, such as the tempo and volumes. Notes from before the row don't sound. A row that the song
// doesn't play starts with the initial state.
func (p *Player) Seek(order, row int) error {
	if order < 0 || order >= len(p.module.Orders) {
		return fmt.Errorf("xm: seek order %d out of range [0,%d)", order, len(p.module.Orders))
	}
	if rows := p.patternRows(order); row < 0 || row >= rows {
		return fmt.Errorf("xm: seek row %d out of range [0,%d)", row, rows)
	}
	found, err := p.run(order, row)
	if err != nil {
		return err
	}
	if !found {
		p.reset()
		p.start(order, row)
	}
	for _, ch := range p.channels {
		ch.voice.Stop()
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
		if p.ended {
			return false, nil
		}
		if p.order == order && p.row == row && p.ticksLeft == 1 && p.delayedRows == 0 {
			return true, nil
		}
		if err := p.Tick(); err != nil && !errors.Is(err, mixer.ErrEndOfSong) {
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
	// F00 also stops the song after its tick.
	if p.lastTick || p.speed == 0 {
		p.ended = true
		return mixer.ErrEndOfSong
	}
	p.ticksLeft--
	firstTick := p.ticksLeft == 0
	if firstTick {
		p.ticksLeft = p.speed
	}
	if firstTick && p.delayedRows == 0 {
		if !p.looping() && p.songLooped() {
			p.ended = true
			return mixer.ErrEndOfSong
		}
		p.readRow()
	} else {
		for _, ch := range p.channels {
			p.tickEffects(ch)
			p.updateOutput(ch)
		}
	}
	if p.ticksLeft == 1 {
		p.nextRow()
	}
	for _, ch := range p.channels {
		p.syncVoice(ch)
	}
	return nil
}

func (p *Player) readRow() {
	var row []Note
	// A pattern loop can leave a row number that the next pattern doesn't have. It plays as an empty row.
	if pattern := p.pattern(p.order); p.row < len(pattern) {
		row = pattern[p.row]
	}
	p.logf(rowLogFormat, p.order, p.row)
	for i, ch := range p.channels {
		var n Note
		if row != nil {
			n = row[i]
		}
		p.logf(" | %s", n)
		p.newNote(ch, n)
		p.updateOutput(ch)
	}
	p.logf("\n")
}

// songLooped records the row about to play and reports whether the song repeats from here. Rows
// replayed by a pattern loop aren't a song loop. A jump out of a loop can leave its count set, so while a
// loop is active the song repeats once the whole sequencing state is the same as before.
func (p *Player) songLooped() bool {
	visited := p.loops.Visit(p.order, p.row)
	active := p.breakRow != 0
	for _, ch := range p.channels {
		active = active || ch.loopCount > 0
	}
	if !active {
		return visited
	}
	p.loopState = binary.LittleEndian.AppendUint16(p.loopState[:0], uint16(p.order))
	p.loopState = binary.LittleEndian.AppendUint16(p.loopState, uint16(p.row))
	p.loopState = append(p.loopState, p.breakRow)
	for _, ch := range p.channels {
		p.loopState = append(p.loopState, ch.loopRow, ch.loopCount)
	}
	return p.loops.VisitState(p.loopState)
}

// nextRow moves to the next row, following jumps, loops, and delays. The end of the order list ends the
// song unless the Loop option is set.
func (p *Player) nextRow() {
	p.row++
	if p.patternDelay > 0 {
		p.delayedRows = p.patternDelay
		p.patternDelay = 0
	}
	if p.delayedRows > 0 {
		p.delayedRows--
		if p.delayedRows > 0 {
			p.row--
		}
	}
	if p.loopJump {
		p.loopJump = false
		p.row = int(p.breakRow)
	}
	if p.row < p.rows && !p.orderJump {
		return
	}
	// An E6x loop leaves breakRow set, so the next pattern starts at the row of the loop.
	p.row = int(p.breakRow)
	p.breakRow = 0
	p.orderJump = false
	p.order++
	if p.order >= len(p.module.Orders) {
		p.order = p.module.Restart
		p.lastTick = !p.looping()
	}
	p.rows = p.patternRows(p.order)
}

func (p *Player) setTempo(bpm int) {
	if err := p.mixer.SetBPM(float64(bpm)); err != nil {
		p.logf("%s\n", err)
	}
}

// syncVoice passes what the tick changed to the channel's voice.
func (p *Player) syncVoice(ch *channel) {
	st := ch.status
	ch.status = 0
	if st&statusVolume != 0 {
		// FT2 plays the full volume of 256 as 255.
		ch.voice.SetVolume(float32(max(ch.finalVolume, 1)-1) / 256)
	}
	if st&statusPan != 0 {
		ch.voice.SetGains(p.panGains(ch.finalPan))
	}
	if st&(statusVolume|statusPan) != 0 {
		ch.voice.SetTickRamp(st&statusQuick == 0)
	}
	if st&statusPeriod != 0 {
		ch.voice.SetDelta(p.frequency(ch.finalPeriod) * float64(p.module.Upsampling) / float64(p.outputRate))
	}
}

// panGains returns the gains for a pan from 0 to 255, which keep the power the same.
func (p *Player) panGains(pan uint8) (left, right float32) {
	x := 0.5 + (float64(pan)/256-0.5)*float64(p.separation)
	return float32(math.Sqrt(1 - x)), float32(math.Sqrt(x))
}

// frequency converts a period to a playback rate.
func (p *Player) frequency(period uint16) float64 {
	if period == 0 {
		return 0
	}
	if !p.module.LinearPeriods {
		return c4Freq * amigaC4Period / float64(period)
	}
	// Both the period and the octave wrap around, which slides past the lowest period can reach.
	inverse := uint16(12*192*4) - period
	octave := (14 - int(inverse/768)) & 31
	return c4Freq * 256 * math.Exp2(float64(inverse%768)/768-float64(octave))
}

// instrumentAt returns instrument n (1-based), or noInstrument.
func (p *Player) instrumentAt(n uint8) *Instrument {
	if n == 0 || int(n) > len(p.module.Instruments) || len(p.module.Instruments[n-1].Samples) == 0 {
		return noInstrument
	}
	return p.module.Instruments[n-1]
}

// newNote reads a channel's note for the row, and plays it unless it is delayed.
func (p *Player) newNote(ch *channel, n Note) {
	ch.volColumn = n.Volume
	// Restore the period after an arpeggio, and after a vibrato that ends.
	vibrato := func(effect uint8) bool { return effect == fxVibrato || effect == fxVibratoVolSlide }
	if ch.effect == fxArpeggio && ch.param != 0 || vibrato(ch.effect) && !vibrato(n.Effect) {
		ch.setPeriod(ch.period)
	}
	ch.effect, ch.param = n.Effect, n.Param
	ch.note, ch.instrument = n.Note, n.Instrument

	inst := n.Instrument
	if int(inst) > max(ft2Instruments, len(p.module.Instruments)) {
		inst = 0
	}
	if inst > 0 {
		ch.currentInstrument = inst
	}

	if n.Effect == fxExtended && n.Param > exNoteDelay<<4 && n.Param <= exNoteDelay<<4|0xF {
		return
	}
	// E90 always starts the note.
	if n.Effect != fxExtended || n.Param != exRetrigger<<4 {
		switch {
		case n.Volume&0xF0 == volTonePorta:
			if speed := n.Volume & 0xF; speed > 0 {
				ch.portaSpeed = uint16(speed) << 6
			}
			p.setPortaTarget(ch, n.Note, inst)
			p.rowEffects(ch)
			return
		case n.Effect == fxTonePorta || n.Effect == fxTonePortaVolSlide:
			if n.Effect == fxTonePorta && n.Param != 0 {
				ch.portaSpeed = uint16(n.Param) << 2
			}
			p.setPortaTarget(ch, n.Note, inst)
			p.rowEffects(ch)
			return
		case n.Effect == fxKeyOff && n.Param == 0:
			ch.keyOff()
			if inst > 0 {
				ch.resetVolume()
			}
			p.rowEffects(ch)
			return
		case n.Note == NoteNone:
			if inst > 0 {
				ch.resetVolume()
				ch.resetEnvelopes()
			}
			p.rowEffects(ch)
			return
		}
	}

	if n.Note == NoteOff {
		ch.keyOff()
	} else {
		p.startNote(ch, n.Note, n.Effect, n.Param)
	}
	if inst > 0 {
		ch.resetVolume()
		if n.Note != NoteOff {
			ch.resetEnvelopes()
		}
	}
	p.rowEffects(ch)
}

// startNote plays a note with the current instrument. NoteNone repeats the last note.
func (p *Player) startNote(ch *channel, note, effect, param uint8) {
	if note == NoteOff {
		ch.keyOff()
		return
	}
	if note == NoteNone {
		note = ch.currentNote
		if note == NoteNone {
			return
		}
	}
	ch.currentNote = note
	ch.inst = p.instrumentAt(ch.currentInstrument)
	ch.sample = noSample
	if n := int(ch.inst.NoteMap[note-1]); n < len(ch.inst.Samples) {
		ch.sample = ch.inst.Samples[n]
	}
	s := ch.sample
	ch.relativeNote = s.RelativeNote
	real := int(note) + int(s.RelativeNote)
	if real < 0 || real >= numNotes {
		return
	}
	ch.sampleVolume, ch.samplePan = s.Volume, s.Pan
	ch.finetune = s.Finetune
	if effect == fxExtended && param>>4 == exFinetune {
		ch.finetune = int8(int(param&0xF)<<4 - 128)
	}
	if real != 0 {
		ch.setBasePeriod(p.periods[periodIndex(real, ch.finetune)])
	}
	ch.status |= statusPeriod | statusVolume | statusPan | statusQuick

	start := 0
	if effect == fxOffset {
		if param > 0 {
			ch.offset = param
		}
		start = int(ch.offset) << 8 * p.module.Upsampling
	}
	if start >= s.offsetEnd() {
		ch.voice.Stop()
		return
	}
	ch.voice.Trigger(s.Data, start, s.playEnd())
	switch {
	case !s.Loop:
		ch.voice.SetLoop(mixer.Sample{}, 0, 0)
	case s.LoopData.Left != nil:
		ch.voice.SetLoop(s.LoopData, s.LoopStart, s.LoopEnd)
	default:
		ch.voice.SetLoop(s.Data, s.LoopStart, s.LoopEnd)
	}
}

// periodIndex returns the index in the period tables of a note, where 1 is C-0. FT2 ignores the low
// bits of the finetune. The index is negative or past the end for a note out of range.
func periodIndex(note int, finetune int8) int {
	return (note-1)<<4 + int(finetune>>3) + 16
}

// setPortaTarget handles the note and instrument next to a tone portamento.
func (p *Player) setPortaTarget(ch *channel, note, inst uint8) {
	if note == NoteOff {
		ch.keyOff()
	} else if note != NoteNone {
		if i := periodIndex(int(note)+int(ch.relativeNote), ch.finetune); i >= 0 && i < numPeriods {
			ch.portaTarget = p.periods[i]
			switch {
			case ch.portaTarget == ch.period:
				ch.portaDir = portaNone
			case ch.portaTarget > ch.period:
				ch.portaDir = portaHigher
			default:
				ch.portaDir = portaLower
			}
		}
	}
	if inst > 0 {
		ch.resetVolume()
		if note != NoteOff {
			ch.resetEnvelopes()
		}
	}
}

// setPeriod sets the period to play for this tick.
func (ch *channel) setPeriod(period uint16) {
	ch.outPeriod = period
	ch.status |= statusPeriod
}

// setBasePeriod sets the period that slides change, and plays it.
func (ch *channel) setBasePeriod(period uint16) {
	ch.period = period
	ch.setPeriod(period)
}

func (ch *channel) setVolume(volume uint8) {
	ch.volume, ch.outVolume = volume, volume
	ch.status |= statusVolume
}

func (ch *channel) setPan(pan uint8) {
	ch.pan = pan
	ch.status |= statusPan
}

// resetVolume restores the volume and panning of the sample.
func (ch *channel) resetVolume() {
	ch.setVolume(ch.sampleVolume)
	ch.setPan(ch.samplePan)
	ch.status |= statusQuick
}

// resetEnvelopes restarts the envelopes, fadeout, auto-vibrato, and the effects with a position.
func (ch *channel) resetEnvelopes() {
	if ch.waveforms&0x04 == 0 {
		ch.vibratoPos = 0
	}
	if ch.waveforms&0x40 == 0 {
		ch.tremoloPos = 0
	}
	ch.retrigCount = 0
	ch.tremorPos = 0
	ch.sustained = true
	// The next tick moves to tick 0.
	if ch.inst.VolumeEnvelope.Flags&EnvelopeEnabled != 0 {
		ch.volumeEnvelope.tick, ch.volumeEnvelope.point = math.MaxUint16, 0
	}
	if ch.inst.PanEnvelope.Flags&EnvelopeEnabled != 0 {
		ch.panEnvelope.tick, ch.panEnvelope.point = math.MaxUint16, 0
	}
	ch.fadeoutSpeed = ch.inst.Fadeout
	ch.fadeout = maxFadeout
	if depth := uint16(ch.inst.VibratoDepth) << 8; depth > 0 {
		ch.autoVibPos = 0
		if sweep := uint16(ch.inst.VibratoSweep); sweep > 0 {
			ch.autoVibDepth, ch.autoVibSweep = 0, depth/sweep
		} else {
			ch.autoVibDepth, ch.autoVibSweep = depth, 0
		}
	}
}

// keyOff releases the sustain, which starts the fadeout. Without a volume envelope the note is silent.
func (ch *channel) keyOff() {
	// FT2 tests for a disabled envelope here, but means an enabled one.
	if ch.inst.PanEnvelope.Flags&EnvelopeEnabled == 0 {
		ch.panEnvelope.release(&ch.inst.PanEnvelope)
	}
	if ch.inst.VolumeEnvelope.Flags&EnvelopeEnabled != 0 {
		ch.volumeEnvelope.release(&ch.inst.VolumeEnvelope)
	} else {
		ch.setVolume(0)
		ch.status |= statusQuick
	}
	ch.sustained = false
}

// release moves back to just before the current point, so that the next tick continues from it.
func (s *envelopeState) release(e *Envelope) {
	if t := e.Points[s.point].Tick; s.tick >= t {
		s.tick = t - 1
	}
}

// advance moves the envelope by a tick and returns its value in 1/256.
func (s *envelopeState) advance(e *Envelope, sustained bool) int16 {
	s.tick++
	if point := int(s.point); s.tick == e.Points[point].Tick {
		s.value = uint16(e.Points[point].Value) << 8
		holdable := e.Flags&EnvelopeSustain != 0
		if e.Flags&EnvelopeLoop != 0 && point == int(e.LoopEnd) &&
			(!holdable || point != int(e.Sustain) || sustained) {
			point = int(e.LoopStart)
			s.tick = e.Points[point].Tick
			s.value = uint16(e.Points[point].Value) << 8
		}
		switch {
		case point+1 >= e.Count || holdable && sustained && point == int(e.Sustain):
			s.step = 0
		default:
			from, to := e.Points[point], e.Points[point+1]
			s.point = uint8(point + 1)
			s.step = 0
			if ticks := int(int16(to.Tick - from.Tick)); ticks > 0 {
				s.step = int16((int(to.Value) - int(from.Value)) << 8 / ticks)
				return int16(s.value)
			}
		}
	}
	s.value += uint16(s.step)
	// Values below 0 and above 64 stop at the limit.
	if hi := s.value >> 8; hi > 64 {
		s.step = 0
		if hi <= 160 {
			return 64 << 8
		}
		return 0
	}
	return int16(s.value)
}

// seek moves the envelope to a tick (Lxx).
func (s *envelopeState) seek(e *Envelope, param uint8) {
	s.tick = uint16(param) - 1
	tick := int(param)
	last := max(e.Count-1, 0)
	for point := range last {
		from, to := e.Points[point], e.Points[point+1]
		if tick >= int(to.Tick) {
			continue
		}
		offset := tick - int(from.Tick)
		if offset == 0 {
			s.point = uint8(point)
			return
		}
		ticks := int(to.Tick) - int(from.Tick)
		if ticks <= 0 {
			last = point
			break
		}
		s.step = int16((int(to.Value) - int(from.Value)) << 8 / ticks)
		s.value = uint16(int(from.Value)<<8 + int(s.step)*(offset-1))
		s.point = uint8(point + 1)
		return
	}
	s.step = 0
	s.value = uint16(e.Points[last].Value) << 8
	s.point = uint8(last)
}

// updateOutput applies the fadeout, envelopes, and auto-vibrato to the volume, panning, and period.
func (p *Player) updateOutput(ch *channel) {
	inst := ch.inst
	if !ch.sustained {
		ch.status |= statusVolume
		if ch.fadeoutSpeed > ch.fadeout {
			ch.fadeout, ch.fadeoutSpeed = 0, 0
		} else {
			ch.fadeout -= ch.fadeoutSpeed
		}
	}

	ch.finalVolume = 0
	if !inst.Muted {
		var volume uint32
		if inst.VolumeEnvelope.Flags&EnvelopeEnabled != 0 {
			envelope := ch.volumeEnvelope.advance(&inst.VolumeEnvelope, ch.sustained) >> 8
			volume = uint32(envelope) * uint32(ch.outVolume) * uint32(ch.fadeout) >> 18
			ch.status |= statusVolume
		} else {
			volume = uint32(ch.outVolume) << 4 * uint32(ch.fadeout) >> 16
		}
		ch.finalVolume = uint16(volume * uint32(p.globalVolume) >> 7)
	}

	ch.finalPan = ch.pan
	if inst.PanEnvelope.Flags&EnvelopeEnabled != 0 {
		envelope := int(ch.panEnvelope.advance(&inst.PanEnvelope, ch.sustained)) - 32<<8
		// The range of the envelope is the distance to the nearest side.
		room := 128 - max(int(ch.pan)-128, 128-int(ch.pan))
		ch.finalPan = uint8(int(ch.pan) + envelope*(room<<3)>>16)
		ch.status |= statusPan
	}

	ch.finalPeriod = ch.outPeriod
	if inst.VibratoDepth > 0 {
		ch.finalPeriod += ch.autoVibrato()
		if ch.finalPeriod > maxPeriod {
			ch.finalPeriod = 0
		}
		ch.status |= statusPeriod
	}
}

// autoVibrato advances the instrument's vibrato and returns the change to the period.
func (ch *channel) autoVibrato() uint16 {
	inst := ch.inst
	depth := ch.autoVibDepth
	if ch.autoVibSweep > 0 {
		// After a key off, FT2 uses the sweep step as the depth.
		depth = ch.autoVibSweep
		if ch.sustained {
			depth += ch.autoVibDepth
			if depth>>8 > uint16(inst.VibratoDepth) {
				depth = uint16(inst.VibratoDepth) << 8
				ch.autoVibSweep = 0
			}
			ch.autoVibDepth = depth
		}
	}
	ch.autoVibPos += inst.VibratoRate
	pos := int16(ch.autoVibPos)
	var v int16
	switch inst.VibratoType {
	case 1: // square
		v = -64
		if pos > 127 {
			v = 64
		}
	case 2: // ramp up
		v = (pos>>1+64)&127 - 64
	case 3: // ramp down
		v = (-(pos>>1)+64)&127 - 64
	default:
		v = autoVibratoValue(ch.autoVibPos)
	}
	return uint16(int32(v) * 4 * int32(int16(depth)) >> 16)
}
