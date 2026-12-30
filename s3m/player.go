package s3m

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/samuel/gomod/mixer"
)

// The replayer is a port of st3play (Copyright (c) 2021-2025 Olav Sørensen, BSD 3-Clause
// License), a C port of the Scream Tracker 3.21 replay routine, in its Sound Blaster mode.
// Note triggering, effects, and the order in which rows and orders advance match it, including
// its quirks. Unlike ST3, each pattern column is its own channel (as in OpenMPT) instead of
// sharing a hardware channel with columns that have the same channel setting.

const (
	c2Freq = 8363
	// st3Clock converts an ST3 period to Hz: 4 times the Amiga NTSC clock.
	st3Clock      = 14317056
	defaultTempo  = 125
	defaultSpeed  = 6
	maxChanVolume = 63
	// minTempo is the largest Txx value that ST3 ignores on a Sound Blaster.
	minTempo = 0x20
	// maxSeekTicks limits how much of a song Seek runs, about a day at 50 ticks per second.
	maxSeekTicks = 5_000_000
	// rowLogFormat is the logger format for the start of a row, with the order and row.
	rowLogFormat = "%3d %2d"
)

// Period limits, in ST3 periods.
const (
	minPeriod      = 64
	maxPeriod      = 32767
	minAmigaPeriod = 453
	maxAmigaPeriod = 3424
)

// ST3 note and volume values for "none".
const (
	st3NoNote   = 255
	st3NoteCut  = 254
	st3NoVolume = 255
)

// Commands, as stored in patterns.
const (
	cmdSpeed     = 'A' - 64
	cmdJump      = 'B' - 64
	cmdBreak     = 'C' - 64
	cmdVolSlide  = 'D' - 64
	cmdPortaDown = 'E' - 64
	cmdPortaUp   = 'F' - 64
	cmdTonePorta = 'G' - 64
	cmdVibrato   = 'H' - 64
	cmdTremor    = 'I' - 64
	cmdArpeggio  = 'J' - 64
	cmdVibVol    = 'K' - 64
	cmdPortaVol  = 'L' - 64
	cmdOffset    = 'O' - 64
	cmdRetrig    = 'Q' - 64
	cmdTremolo   = 'R' - 64
	cmdSpecial   = 'S' - 64
	cmdTempo     = 'T' - 64
	cmdFineVib   = 'U' - 64
	cmdGlobalVol = 'V' - 64
	numCommands  = 27
)

// noteSpeeds holds ST3 periods for octave 0, followed by data ST3 reads past the table.
var noteSpeeds = [16]int16{
	27392, 25856, 24384, 23040, 21696, 20480, 19328, 18240, 17216, 16256, 15360, 14512,
	13696, 0x0100, 0x0802, 0x0A09,
}

// octaveShifts divides a period by 2 per octave. Octaves 8 to 15 read past ST3's table.
var octaveShifts = [16]uint8{0, 1, 2, 3, 4, 5, 6, 7, 0, 5, 11, 17, 27, 32, 42, 47}

// mixVolumes maps a channel volume (0–63) to the Sound Blaster mixer's volume (0–255).
var mixVolumes = [64]uint8{
	0, 4, 8, 12, 16, 20, 24, 28, 32, 36, 40, 44, 48, 52, 56, 60,
	64, 68, 72, 76, 80, 85, 89, 93, 97, 101, 105, 109, 113, 117,
	121, 125, 129, 133, 137, 141, 145, 149, 153, 157, 161, 165,
	170, 174, 178, 182, 186, 190, 194, 198, 202, 206, 210, 214,
	218, 222, 226, 230, 234, 238, 242, 246, 250, 255,
}

type channel struct {
	voice *mixer.Voice
	adlib bool
	pan   float32
	// active is cleared when the volume 0 optimization shuts the channel down.
	active bool

	// Row data in ST3's encoding.
	note, ins, vol, cmd, info uint8
	lastIns, lastNote         uint8
	lastInfo                  uint8

	sample                     *Instrument
	volume, origVolume         int8
	period, origPeriod, target int16 // aspd, aorgspd, and asldspd
	c2spd                      uint16
	offset, lastOffset         uint16
	vibratoPos                 int16
	tremorCount                uint8
	tremorOn                   bool
	retrigCount                uint8
	zeroVolumeRows             uint8
	// lastVibrato is H, U, and K's memory (alasteff), and lastPorta G and L's (alasteff1).
	lastVibrato, lastPorta uint8
	glissando              bool
	// waveforms holds the vibrato waveform in bits 1–3 and the tremolo waveform in bits 5–7.
	waveforms      uint8
	noteCutCount   uint8
	noteDelayCount uint8

	// restPos is where ST3's sample position rests while the voice is stopped: 0 before the
	// first note and 1 after a note cut, so a new instrument plays from there. It is -1 once a
	// sample has played.
	restPos int

	// mixVolume is the volume after global volume (0–63), and hz the playback rate, 0 when
	// the channel is paused.
	mixVolume uint8
	hz        uint32
}

// Player plays an S3M module.
type Player struct {
	module     *Module
	mixer      *mixer.Mixer
	outputRate int
	opts       mixer.PlayerOptions
	channels   []*channel
	// order lists the channels in the order ST3 processes them: by channel setting.
	order []*channel
	logf  mixer.LoggerFunc
	loops *mixer.LoopDetector
	// loopState is a buffer for songLooped.
	loopState []byte
	ended     bool
	// seeking runs the song without output. It ignores the Loop option.
	seeking bool

	flags          uint16
	amigaLimits    bool
	fastVolSlides  bool // ST3.00 volume slides, which also run on tick 0
	oldVibrato     bool // ST2 vibrato depth
	stereo         bool
	separation     float32
	minPeriod      int16
	maxPeriod      int16
	globalVolume   uint8
	mixGlobalScale uint16 // global volume scaled to 0–256

	speed        int // musicmax
	tick         int // musiccount
	ord          int // np_ord: the order entry after the playing one
	pattern      int
	row          int
	patternDelay int
	loopCount    int
	loopStart    int
	jumpToRow    int
	jumpToOrder  int
	breakPattern int
	startRow     int
	random       uint16
	// slideType is set while Kxy (2) or Lxy (1) runs its volume slide.
	slideType int
}

// NewPlayer returns a player for the module. A nil DefaultPan option uses the file's
// panning; otherwise the panning is scaled by DefaultPan/256.
func NewPlayer(m *Module, outputSampleRate int, opt *mixer.PlayerOptions) (*Player, error) {
	if err := validateModule(m); err != nil {
		return nil, err
	}
	if outputSampleRate <= 0 {
		return nil, fmt.Errorf("s3m: invalid output sample rate %d", outputSampleRate)
	}
	var opts mixer.PlayerOptions
	if opt != nil {
		opts = *opt
	}
	mx, err := mixer.NewMixer(outputSampleRate, len(m.ChannelSettings), defaultTempo, &opts)
	if err != nil {
		return nil, err
	}
	rows := make([]int, len(m.Orders))
	for i, o := range m.Orders {
		if o != OrderSkip && o != OrderEnd {
			rows[i] = RowsPerPattern
		}
	}
	p := &Player{
		module:     m,
		mixer:      mx,
		outputRate: outputSampleRate,
		opts:       opts,
		logf:       func(string, ...any) {},
		loops:      mixer.NewLoopDetector(rows),
		flags:      m.Flags,
	}
	p.amigaLimits = p.flags&FlagAmigaLimits != 0
	p.fastVolSlides = p.flags&FlagST300Slides != 0 || m.Version == 0x1300
	p.oldVibrato = p.flags&FlagST2Vibrato != 0
	p.minPeriod, p.maxPeriod = minPeriod, maxPeriod
	if p.amigaLimits {
		p.minPeriod, p.maxPeriod = minAmigaPeriod, maxAmigaPeriod
	}
	stereo, masterVolume := masterVolume(m)
	p.stereo = stereo
	p.separation = 1
	if opts.DefaultPan != nil {
		p.separation = float32(max(0, min(256, *opts.DefaultPan))) / 256
	}
	if stereo {
		mx.SetGain(float32(masterVolume) / 128)
		mx.SetStereoWidth(p.separation)
	} else {
		mx.SetGain(float32(masterVolume) / 64)
		mx.SetStereoWidth(0)
	}
	for i, cs := range m.ChannelSettings {
		p.channels = append(p.channels, &channel{voice: mx.Voice(i), adlib: cs.AdLib()})
	}
	p.order = make([]*channel, 0, len(p.channels))
	for s := range 0x80 {
		for i, cs := range m.ChannelSettings {
			if int(cs.Setting&0x7f) == s {
				p.order = append(p.order, p.channels[i])
			}
		}
	}
	p.reset()
	if err := p.start(0, 0); err != nil {
		return nil, err
	}
	return p, nil
}

// reset restores the initial state of the song and its channels.
func (p *Player) reset() {
	p.speed = defaultSpeed
	if s := p.module.InitialSpeed; s != 0 && s != 255 {
		p.speed = s
	}
	p.setTempo(defaultTempo)
	p.setTempo(uint8(p.module.InitialTempo))
	p.setGlobalVolume(uint8(p.module.GlobalVolume))
	p.slideType = 0
	for i, ch := range p.channels {
		ch.voice.Reset()
		*ch = channel{voice: ch.voice, adlib: ch.adlib, active: true}
		p.setPan(ch, float32(p.module.ChannelSettings[i].Pan)*2/15-1)
		p.resetChannel(ch)
	}
}

// masterVolume returns whether the module plays in stereo and its master volume (16–127),
// with ST3's fixes for old files.
func masterVolume(m *Module) (bool, int) {
	v := m.MasterVolume
	if m.Stereo {
		v |= 0x80
	}
	if m.FileFormat == 1 && v <= 7 {
		v = [8]int{0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x70, 0x7f}[v]
	}
	switch v {
	case 2:
		v = 0x20
	case 2 + 16:
		v = 0x20 | 0x80
	}
	return v&0x80 != 0, max(v&0x7f, 16)
}

func validateModule(m *Module) error {
	if m == nil {
		return errors.New("s3m: nil module")
	}
	if len(m.ChannelSettings) == 0 {
		return errors.New("s3m: no channels")
	}
	if m.Upsampling < 1 {
		return fmt.Errorf("s3m: invalid upsampling %d", m.Upsampling)
	}
	for i, pat := range m.Patterns {
		if len(pat) != RowsPerPattern {
			return fmt.Errorf("s3m: pattern %d has %d rows, want %d", i, len(pat), RowsPerPattern)
		}
		for r, row := range pat {
			if len(row) != len(m.ChannelSettings) {
				return fmt.Errorf("s3m: pattern %d row %d has %d notes, want %d", i, r, len(row), len(m.ChannelSettings))
			}
		}
	}
	for i, inst := range m.Instruments {
		if inst == nil {
			return fmt.Errorf("s3m: instrument %d is nil", i+1)
		}
		if inst.Length < 0 || inst.Length > len(inst.Sample) {
			return fmt.Errorf("s3m: instrument %d length %d exceeds sample data %d", i+1, inst.Length, len(inst.Sample))
		}
		if inst.Loop && (inst.LoopStart < 0 || inst.LoopStart >= inst.LoopEnd || inst.LoopEnd > inst.Length) {
			return fmt.Errorf("s3m: instrument %d loop %d-%d is outside the sample", i+1, inst.LoopStart, inst.LoopEnd)
		}
	}
	return nil
}

func (p *Player) resetChannel(ch *channel) {
	ch.note, ch.vol = st3NoNote, st3NoVolume
	ch.ins, ch.cmd, ch.info = 0, 0, 0
}

// start positions playback at row of order entry ord, so the next tick starts that row.
func (p *Player) start(ord, row int) error {
	p.tick = 0
	p.patternDelay = 0
	p.loopCount = 0
	p.loopStart = 0
	p.jumpToOrder = -1
	p.breakPattern = 0
	p.startRow = row
	p.ord = ord
	p.ended = false
	p.loops.Reset()
	p.mixer.ResetClock()
	err := p.nextOrder()
	if errors.Is(err, mixer.ErrEndOfSong) {
		// Nothing left to play: Process reports the end.
		p.ended = true
		return nil
	}
	return err
}

// Seek moves playback to row of order entry ord. Marker entries skip ahead as in playback. It
// runs the song up to there to restore its state, such as the tempo and volumes. Notes from
// before the row don't sound. A row that the song doesn't play starts with the initial state.
func (p *Player) Seek(ord, row int) error {
	if ord < 0 || ord >= len(p.module.Orders) {
		return fmt.Errorf("s3m: seek order %d out of range [0,%d)", ord, len(p.module.Orders))
	}
	if row < 0 || row >= RowsPerPattern {
		return fmt.Errorf("s3m: seek row %d out of range [0,%d)", row, RowsPerPattern)
	}
	p.reset()
	if err := p.start(ord, row); err != nil || p.ended {
		return err
	}
	// Marker entries are skipped now.
	found, err := p.run(p.ord, row)
	if err != nil {
		return err
	}
	if !found {
		p.reset()
		if err := p.start(ord, row); err != nil {
			return err
		}
	}
	for _, ch := range p.channels {
		ch.voice.Stop()
	}
	p.mixer.ResetClock()
	return nil
}

// run plays the song from the start without output until the next tick reads row of the order entry
// before ord. It reports false if the song ends first.
func (p *Player) run(ord, row int) (bool, error) {
	p.seeking = true
	logf := p.logf
	p.logf = func(string, ...any) {}
	defer func() {
		p.seeking = false
		p.logf = logf
	}()
	p.reset()
	if err := p.start(0, 0); err != nil {
		return false, err
	}
	for range maxSeekTicks {
		if p.ended {
			return false, nil
		}
		if p.ord == ord && p.row == row && p.tick == 0 && p.patternDelay == 0 {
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
	if err := p.doRow(); err != nil {
		if errors.Is(err, mixer.ErrEndOfSong) {
			p.ended = true
		}
		return err
	}
	p.syncVoices()
	return nil
}

// syncVoices passes the channels' rate and volume to their voices.
func (p *Player) syncVoices() {
	for _, ch := range p.channels {
		ch.voice.SetGains(mixer.LinearPan(ch.pan))
		if ch.hz == 0 || ch.adlib {
			ch.voice.SetDelta(0)
			ch.voice.SetVolume(0)
			continue
		}
		ch.voice.SetDelta(float64(ch.hz) * float64(p.module.Upsampling) / float64(p.outputRate))
		ch.voice.SetVolume(float32(mixVolumes[ch.mixVolume]) / 256)
	}
}

// doRow plays a tick: the row's notes and tick 0 commands on the first tick, and the other
// commands on the rest.
func (p *Player) doRow() error {
	p.random = uint16((uint32(p.random)*0xCDEF>>16 + 0x1727) & 0xFFFF)
	if p.tick == 0 {
		if p.patternDelay > 0 {
			p.row--
			p.doCommandsTick0()
			p.patternDelay--
		} else {
			if err := p.doNotes(); err != nil {
				return err
			}
			p.doCommandsTick0()
		}
	} else {
		p.doCommands()
	}

	p.tick++
	if p.tick < p.speed {
		return nil
	}
	p.row++
	if p.jumpToRow != -1 {
		p.row = p.jumpToRow
		p.jumpToRow = -1
	}
	if p.row >= RowsPerPattern || (p.loopCount == 0 && p.breakPattern > 0) {
		if p.breakPattern == 255 {
			// B with FF: the tick counter isn't reset, so the rest of the pattern passes one
			// row per tick without reading notes.
			p.breakPattern = 0
			return nil
		}
		p.breakPattern = 0
		if p.jumpToOrder != -1 {
			p.ord = p.jumpToOrder
			p.jumpToOrder = -1
		}
		if err := p.nextOrder(); err != nil {
			return err
		}
	}
	p.tick = 0
	return nil
}

// nextOrder moves to the next pattern in the order list, skipping markers. The end of the
// list ends the song unless the Loop option is set.
func (p *Player) nextOrder() error {
	skipped := 0
	for {
		p.ord++
		o := OrderEnd
		if p.ord-1 < len(p.module.Orders) {
			o = p.module.Orders[p.ord-1]
		}
		if o == OrderSkip {
			skipped++
			if skipped >= len(p.module.Orders) {
				return mixer.ErrEndOfSong
			}
			continue
		}
		if o == OrderEnd {
			if !p.looping() {
				return mixer.ErrEndOfSong
			}
			p.ord = 0
			if len(p.module.Orders) == 0 || p.module.Orders[0] == OrderEnd {
				return mixer.ErrEndOfSong
			}
			continue
		}
		p.pattern = o
		break
	}
	p.row = p.startRow
	p.startRow = 0
	p.random = 0
	p.loopStart = -1
	p.jumpToRow = -1
	return nil
}

// doNotes reads the row's notes and triggers them.
func (p *Player) doNotes() error {
	for _, ch := range p.channels {
		p.resetChannel(ch)
	}
	if p.pattern >= len(p.module.Patterns) {
		return nil
	}
	if !p.looping() && p.songLooped() {
		return mixer.ErrEndOfSong
	}
	row := p.module.Patterns[p.pattern][p.row]
	p.logf(rowLogFormat, p.ord-1, p.row)
	for i, n := range row {
		p.logf(" | %s", n)
		if n == (Note{}) {
			continue
		}
		ch := p.channels[i]
		switch n.Note {
		case NoteNone:
		case NoteCut:
			ch.note = st3NoteCut
		default:
			ch.note = uint8(n.Octave()<<4 | n.Semitone())
		}
		ch.ins = uint8(n.Instrument)
		if ch.note != st3NoNote {
			ch.lastNote = ch.note
		}
		if ch.ins > 0 {
			ch.lastIns = ch.ins
		}
		if n.HasVolume {
			ch.vol = uint8(n.Volume)
		}
		ch.cmd, ch.info = uint8(n.Command), uint8(n.Info)
		p.newNote(ch, false)
	}
	p.logf("\n")
	return nil
}

// songLooped records the row about to play and reports whether the song repeats from here. Rows
// replayed by a pattern loop (SBx) aren't a song loop. A jump out of a loop can leave its count
// set, so while a loop is active the song repeats once the whole sequencing state is the same as
// before.
func (p *Player) songLooped() bool {
	visited := p.loops.Visit(p.ord-1, p.row)
	if p.loopCount == 0 {
		return visited
	}
	p.loopState = p.loopState[:0]
	for _, v := range [...]int{p.ord, p.row, p.loopCount, p.loopStart, p.jumpToOrder, p.breakPattern, p.startRow} {
		p.loopState = binary.LittleEndian.AppendUint16(p.loopState, uint16(v))
	}
	return p.loops.VisitState(p.loopState)
}

// newNote plays the row's note. A note with a note delay (SDx) waits until the delay calls it
// with fromDelay set.
func (p *Player) newNote(ch *channel, fromDelay bool) {
	ch.active = true
	if !fromDelay && ch.cmd == cmdSpecial && ch.info&0xF0 == 0xD0 {
		return
	}
	if ch.vol != st3NoVolume && ch.vol > maxChanVolume {
		ch.vol = maxChanVolume
	}
	if !ch.adlib {
		p.doSampleNote(ch)
	}
}

// instrument returns instrument n (1-based), or nil.
func (p *Player) instrument(n uint8) *Instrument {
	if n == 0 || int(n) > len(p.module.Instruments) {
		return nil
	}
	return p.module.Instruments[n-1]
}

// doSampleNote applies the row's instrument, note, and volume to a sample channel.
func (p *Player) doSampleNote(ch *channel) {
	if ch.ins > 0 {
		ch.offset = 0
		if inst := p.instrument(ch.ins); inst != nil {
			ch.lastIns = ch.ins
			switch inst.Type {
			case InstrumentSample:
				ch.c2spd = uint16(inst.C2Spd)
				ch.volume = int8(min(inst.Volume, maxChanVolume))
				ch.origVolume = ch.volume
				p.setVolume(ch)
				p.setSample(ch, inst)
			case InstrumentEmpty:
				// The previous sample keeps playing.
			default:
				ch.lastIns = 0
			}
		}
	}
	if ch.lastIns == 0 {
		return
	}

	if ch.cmd == cmdOffset {
		if ch.info == 0 {
			ch.offset = ch.lastOffset
		} else {
			ch.offset = uint16(ch.info) << 8
			ch.lastOffset = ch.offset
		}
	}

	porta := ch.cmd == cmdTonePorta || ch.cmd == cmdPortaVol
	switch ch.note {
	case st3NoNote:
	case st3NoteCut:
		ch.period = 0
		p.setPeriod(ch)
		ch.volume = 0
		p.setVolume(ch)
		ch.voice.Stop()
		ch.restPos = 1
		ch.target = -1
	default:
		if !porta {
			p.startSample(ch, int(ch.offset)*p.module.Upsampling)
		}
		ch.lastNote = ch.note
		period := int16(p.scaleC2Spd(ch, notePeriod(ch.note)))
		if ch.origPeriod == 0 || !porta {
			ch.period = period
			p.setPeriod(ch)
			ch.vibratoPos = 0
			ch.origPeriod = period
		}
		ch.target = period
	}

	if ch.vol != st3NoVolume {
		ch.volume = int8(ch.vol)
		p.setVolume(ch)
		ch.origVolume = int8(ch.vol)
	}
}

// setSample switches the channel to inst's sample data, keeping the position as ST3 does. A
// stopped voice starts at its rest position, if it has one.
func (p *Player) setSample(ch *channel, inst *Instrument) {
	ch.sample = inst
	if !ch.voice.Playing() {
		if ch.restPos >= 0 {
			p.startSample(ch, ch.restPos)
		}
		return
	}
	pos := ch.voice.Pos()
	p.startSample(ch, 0)
	ch.voice.SetPos(pos)
}

// startSample starts the channel's sample at offset, in sample frames.
func (p *Player) startSample(ch *channel, offset int) {
	inst := ch.sample
	if inst == nil || inst.Length == 0 {
		ch.voice.Stop()
		return
	}
	end := inst.Length
	if inst.Loop {
		end = inst.LoopEnd
	}
	// An offset past the end plays nothing, even for a looped sample.
	ch.voice.Trigger(mixer.Sample{Left: inst.Sample, Right: inst.RightSample}, offset, end)
	if inst.Loop {
		loop := mixer.Sample{Left: inst.LoopSample, Right: inst.RightLoopSample}
		if loop.Left == nil {
			loop = mixer.Sample{Left: inst.Sample, Right: inst.RightSample}
		}
		ch.voice.SetLoop(loop, inst.LoopStart, inst.LoopEnd)
	} else {
		ch.voice.SetLoop(mixer.Sample{}, 0, 0)
	}
	ch.restPos = -1
}

// notePeriod returns the ST3 period of an ST3 note (octave<<4 | semitone) at C2SPD 8363.
func notePeriod(note uint8) uint16 {
	if note == st3NoteCut {
		return 0
	}
	period := uint16(noteSpeeds[note&0x0F])
	if shift := octaveShifts[note>>4]; shift > 0 {
		period >>= shift & 0x1F
	}
	return period
}

// scaleC2Spd scales a period at C2SPD 8363 to the channel's C2SPD.
func (p *Player) scaleC2Spd(ch *channel, period uint16) uint16 {
	v := uint32(period) * c2Freq
	if v>>16 >= uint32(ch.c2spd) {
		return maxPeriod // the division would overflow, or C2SPD is 0
	}
	return uint16(min(v/uint32(ch.c2spd), maxPeriod))
}

// setPeriod clamps the channel's period and updates its playback rate.
func (p *Player) setPeriod(ch *channel) {
	if p.amigaLimits {
		if uint16(ch.origPeriod) > uint16(p.maxPeriod) {
			ch.origPeriod = p.maxPeriod
		}
		if ch.origPeriod < p.minPeriod {
			ch.origPeriod = p.minPeriod
		}
	}
	period := ch.period
	if uint16(period) > uint16(p.maxPeriod) {
		period = p.maxPeriod
		if p.amigaLimits {
			ch.period = period
		}
	}
	if period == 0 {
		ch.hz = 0
		return
	}
	if period < p.minPeriod {
		period = p.minPeriod
		if p.amigaLimits {
			ch.period = period
		}
	}
	ch.hz = st3Clock / uint32(uint16(period))
}

// setPan sets the channel's pan from -1 to 1, scaled by the separation. Mono modules stay
// centered.
func (p *Player) setPan(ch *channel, pan float32) {
	if p.stereo {
		ch.pan = pan * p.separation
	}
}

func (p *Player) setVolume(ch *channel) {
	ch.mixVolume = uint8(uint16(uint8(ch.volume)) * p.mixGlobalScale >> 8)
}

func (p *Player) setGlobalVolume(v uint8) {
	p.globalVolume = v
	p.mixGlobalScale = uint16(min(v, MaxVolume)) << 2
}

// doCommandsTick0 runs the commands on the first tick of a row.
func (p *Player) doCommandsTick0() {
	for _, ch := range p.order {
		if !ch.active {
			continue
		}
		if p.flags&FlagVolumeOpt != 0 {
			if ch.cmd != 0 || ch.volume != 0 || ch.vol != st3NoVolume || ch.ins != 0 || ch.note != st3NoNote {
				ch.zeroVolumeRows = 3
			} else {
				ch.zeroVolumeRows--
				if ch.zeroVolumeRows == 0 {
					// Shut the silent channel down.
					ch.voice.Stop()
					ch.active = false
					continue
				}
			}
		}
		if ch.info > 0 {
			ch.lastInfo = ch.info
		}
		if ch.cmd == 0 || ch.cmd == cmdVolSlide {
			ch.retrigCount = 0
			// Undo an unfinished vibrato or arpeggio.
			if ch.period != ch.origPeriod {
				ch.period = ch.origPeriod
				p.setPeriod(ch)
			}
		} else {
			if ch.cmd != cmdTremor {
				ch.tremorCount = 0
				ch.tremorOn = true
			}
			if ch.cmd != cmdVibrato && ch.cmd != cmdFineVib && ch.cmd != cmdVibVol && ch.cmd != cmdTremolo {
				ch.vibratoPos |= 128
			}
		}
		if ch.cmd > 0 && ch.cmd < numCommands {
			p.commandTick0(ch)
		}
	}
}

// doCommands runs the commands on the ticks after the first.
func (p *Player) doCommands() {
	for _, ch := range p.order {
		if ch.active && ch.cmd > 0 && ch.cmd < numCommands {
			p.commandTickN(ch)
		}
	}
}
