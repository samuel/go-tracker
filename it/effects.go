package it

import "encoding/binary"

// Commands. They are numbered from A.
const (
	cmdSpeed = iota + 1
	cmdJump
	cmdBreak
	cmdVolSlide
	cmdPitchDown
	cmdPitchUp
	cmdPorta
	cmdVibrato
	cmdTremor
	cmdArpeggio
	cmdVibratoVolSlide
	cmdPortaVolSlide
	cmdChannelVolume
	cmdChannelVolSlide
	cmdOffset
	cmdPanSlide
	cmdRetrigger
	cmdTremolo
	cmdSpecial
	cmdTempo
	cmdFineVibrato
	cmdGlobalVolume
	cmdGlobalVolSlide
	cmdPan
	cmdPanbrello
	cmdMacro
)

// Subcommands of Sxx.
const (
	specialVibratoWave   = 0x3
	specialTremoloWave   = 0x4
	specialPanbrelloWave = 0x5
	specialTickDelay     = 0x6
	specialInstrument    = 0x7
	specialPan           = 0x8
	specialSurround      = 0x9
	specialHighOffset    = 0xA
	specialLoop          = 0xB
	specialCut           = 0xC
	specialDelay         = 0xD
	specialRowDelay      = 0xE
	specialSetMacro      = 0xF
)

// Commands of the volume column, in the order of their values.
const (
	volumeFineUp = iota
	volumeFineDown
	volumeUp
	volumeDown
	volumePitchDown
	volumePitchUp
	volumePorta
	volumeVibrato
)

// portaSpeeds are the speeds of the tone portamento in the volume column.
var portaSpeeds = [9]uint8{1, 4, 8, 16, 32, 64, 96, 128, 255}

// remember returns the parameter, or the last one if it is 0.
func remember(last *uint8, param uint8) uint8 {
	if param != 0 {
		*last = param
	}
	return *last
}

// slideType is how a slide with two digits works.
type slideType uint8

const (
	slideNone slideType = iota
	slideTicks
	slideFine
)

// parseSlide splits a parameter: x0 slides up and 0x down on each tick, and xF and Fx once.
func parseSlide(param uint8) (int8, slideType) {
	up, down := param>>4, param&0xF
	switch {
	case down == 0:
		return int8(up), slideTicks
	case up == 0:
		return -int8(down), slideTicks
	case down == 0xF:
		return int8(up), slideFine
	case up == 0xF:
		return -int8(down), slideFine
	}
	return 0, slideNone
}

// addLimited returns value plus change, from 0 to limit.
func addLimited(value uint8, change int, limit int) uint8 {
	return uint8(max(0, min(limit, int(value)+change)))
}

// startCommand runs the command of the row on its first tick, and plays the note of the row.
func (p *Player) startCommand(ch *channel) {
	param := ch.param
	switch ch.command {
	case cmdSpeed:
		if param != 0 {
			p.ticksLeft += uint16(param) - p.speed
			p.speed = uint16(param)
		}
		p.playNote(ch)
	case cmdJump:
		p.order = uint16(param) - 1
		p.row = jumpRow
		p.playNote(ch)
	case cmdBreak:
		if !p.patternLoops {
			p.breakRow = uint16(param)
			p.row = jumpRow
		}
		p.playNote(ch)
	case cmdVolSlide:
		p.playNote(ch)
		remember(&ch.lastVolSlide, param)
		if ch.flags&channelOn != 0 {
			p.startVolSlide(ch)
		}
	case cmdPitchDown:
		p.startPitchSlide(ch, -1)
	case cmdPitchUp:
		p.startPitchSlide(ch, 1)
	case cmdPorta:
		if p.hasFlag(FlagCompatGxx) {
			remember(&ch.lastPorta, param)
		} else {
			remember(&ch.lastPitch, param)
		}
		if ch.flags&channelOn != 0 {
			p.startPorta(ch)
		} else {
			p.playNote(ch)
		}
	case cmdVibrato, cmdFineVibrato:
		p.startVibratoCommand(ch)
	case cmdTremor:
		p.playNote(ch)
		remember(&ch.lastTremor, param)
		if ch.flags&channelOn != 0 {
			ch.flags |= channelUpdate
			off, on := ch.lastTremor&0xF, ch.lastTremor>>4
			if p.hasFlag(FlagOldEffects) {
				off++
				on++
			}
			ch.work[0], ch.work[1] = off, on
			p.tremor(ch)
		}
	case cmdArpeggio:
		p.playNote(ch)
		ch.setWork(0, 0)
		remember(&ch.lastArpeggio, param)
		if ch.flags&channelOn != 0 {
			ch.flags |= channelUpdate
			ch.setWork(2, 60+uint16(ch.lastArpeggio>>4))
			ch.setWork(4, 60+uint16(ch.lastArpeggio&0xF))
		}
	case cmdVibratoVolSlide:
		remember(&ch.lastVolSlide, param)
		p.playNote(ch)
		if ch.flags&channelOn != 0 {
			p.startVibrato(ch)
			p.startVolSlide(ch)
			ch.flags |= channelUpdateAlways
		}
	case cmdPortaVolSlide:
		remember(&ch.lastVolSlide, param)
		if ch.flags&channelOn != 0 {
			p.startPorta(ch)
			p.startVolSlide(ch)
		}
	case cmdChannelVolume:
		p.playNote(ch)
		if param <= maxVolume {
			ch.setChannelVolume(param)
		}
	case cmdChannelVolSlide:
		remember(&ch.lastChanSlide, param)
		p.playNote(ch)
		if change, slide := parseSlide(ch.lastChanSlide); slide == slideTicks {
			ch.work[0] = uint8(change)
			ch.flags |= channelUpdateAlways
		} else if slide == slideFine {
			ch.setChannelVolume(addLimited(ch.volume, int(change), maxVolume))
		}
	case cmdOffset:
		p.startOffset(ch)
	case cmdPanSlide:
		p.startPanSlide(ch)
	case cmdRetrigger:
		p.playNote(ch)
		remember(&ch.lastRetrig, param)
		if ch.flags&channelOn == 0 {
			return
		}
		ch.flags |= channelUpdate
		if ch.mask&maskNote != 0 {
			ch.retrigCount = ch.lastRetrig & 0xF
		} else {
			p.retrigger(ch)
		}
	case cmdTremolo:
		if speed := param >> 4; speed > 0 {
			ch.tremoloOsc.speed = speed << 2
		}
		if depth := param & 0xF; depth > 0 {
			ch.tremoloOsc.depth = depth << 1
		}
		p.playNote(ch)
		if ch.flags&channelOn != 0 {
			ch.flags |= channelUpdate
			if p.hasFlag(FlagOldEffects) {
				ch.slot.flags |= slotUpdateMix
				ch.applyTremolo(ch.lastTremolo)
			} else {
				p.tremolo(ch)
			}
		}
	case cmdSpecial:
		p.startSpecial(ch)
	case cmdTempo:
		if tempo := remember(&ch.lastTempo, param); tempo >= 0x20 {
			p.setTempo(tempo)
			p.playNote(ch)
		} else {
			p.playNote(ch)
			ch.flags |= channelUpdateAlways
		}
	case cmdGlobalVolume:
		if param <= 128 {
			p.setGlobalVolume(param)
		}
		p.playNote(ch)
	case cmdGlobalVolSlide:
		p.playNote(ch)
		if remember(&ch.lastGlobal, param) == 0 {
			return
		}
		if change, slide := parseSlide(ch.lastGlobal); slide == slideTicks {
			ch.work[0] = uint8(change)
			ch.flags |= channelUpdateAlways
		} else if slide == slideFine {
			p.setGlobalVolume(addLimited(p.globalVolume, int(change), 128))
		}
	case cmdPan:
		p.playNote(ch)
		p.setPan(ch, uint8((int(param)+2)>>2))
	case cmdPanbrello:
		if speed := param >> 4; speed > 0 {
			ch.panbrelloOsc.speed = speed
		}
		if depth := param & 0xF; depth > 0 {
			ch.panbrelloOsc.depth = depth << 1
		}
		p.playNote(ch)
		if ch.flags&channelOn != 0 {
			ch.flags |= channelUpdate
			p.panbrello(ch)
		}
	case cmdMacro:
		p.playNote(ch)
		if param >= 0x80 {
			p.runMacro(ch, ch.slot, macroFixed+int(param&0x7F))
		} else {
			p.runMacro(ch, ch.slot, macroParametric+int(ch.macro))
		}
	default:
		p.playNote(ch)
	}
}

// tickCommand runs the command on the ticks after the first.
func (p *Player) tickCommand(ch *channel) {
	switch ch.command {
	case cmdVolSlide:
		ch.slideVolume()
	case cmdPitchDown:
		p.slideNote(ch, -int(ch.workAt(0)))
	case cmdPitchUp:
		p.slideNote(ch, int(ch.workAt(0)))
	case cmdPorta:
		p.porta(ch, int(ch.workAt(0)), channelUpdate|channelUpdateAlways)
	case cmdVibrato, cmdFineVibrato:
		p.vibrato(ch)
	case cmdTremor:
		p.tremor(ch)
	case cmdArpeggio:
		p.arpeggio(ch)
	case cmdVibratoVolSlide:
		p.vibrato(ch)
		ch.slideVolume()
	case cmdPortaVolSlide:
		if ch.flags&channelPorta != 0 {
			p.porta(ch, int(ch.workAt(0)), channelUpdate|channelUpdateAlways)
			ch.flags |= channelUpdate
		}
		ch.slideVolume()
	case cmdChannelVolSlide:
		ch.setChannelVolume(addLimited(ch.volume, int(int8(ch.work[0])), maxVolume))
	case cmdPanSlide:
		p.setPan(ch, addLimited(ch.currentPan(), int(int8(ch.work[0])), 64))
	case cmdRetrigger:
		p.retrigger(ch)
	case cmdTremolo:
		p.tremolo(ch)
	case cmdSpecial:
		p.tickSpecial(ch)
	case cmdTempo:
		if ch.lastTempo&0xF0 != 0 {
			p.setTempo(uint8(min(int(p.tempo)+int(ch.lastTempo)-16, 255)))
		} else {
			p.setTempo(uint8(max(int(p.tempo)-int(ch.lastTempo), 32)))
		}
	case cmdGlobalVolSlide:
		p.setGlobalVolume(addLimited(p.globalVolume, int(int8(ch.work[0])), 128))
	case cmdPanbrello:
		p.panbrello(ch)
	}
}

// workAt returns the 16-bit value at a position of work.
func (ch *channel) workAt(i int) uint16 {
	return binary.LittleEndian.Uint16(ch.work[i:])
}

func (ch *channel) setWork(i int, v uint16) {
	binary.LittleEndian.PutUint16(ch.work[i:], v)
}

// startVolumeCommand runs the command in the volume column on the first tick.
func (p *Player) startVolumeCommand(ch *channel) {
	if ch.mask&maskVolume == 0 || ch.volumeColumn < volFineUp || isPan(ch.volumeColumn) {
		return
	}
	n := int(ch.volumeColumn) - volFineUp
	if ch.volumeColumn >= volPorta {
		n = int(ch.volumeColumn) - volPorta + 10*volumePorta
	}
	command, param := uint8(n/10), uint8(n%10)
	ch.volumeCommand = command
	if param > 0 {
		switch command {
		case volumeFineUp, volumeFineDown, volumeUp, volumeDown:
			ch.volumeParam = param
		case volumePitchDown, volumePitchUp:
			ch.lastPitch = param << 2
		case volumePorta:
			if p.hasFlag(FlagCompatGxx) {
				ch.lastPorta = portaSpeeds[param-1]
			} else {
				ch.lastPitch = portaSpeeds[param-1]
			}
		case volumeVibrato:
			ch.vibratoOsc.depth = param << 2
		}
	}
	if ch.flags&channelOn == 0 {
		return
	}
	switch command {
	case volumeFineUp:
		ch.setVolume(addLimited(ch.slot.volumeSet, int(ch.volumeParam), maxVolume))
		return
	case volumeFineDown:
		ch.setVolume(addLimited(ch.slot.volumeSet, -int(ch.volumeParam), maxVolume))
		return
	}
	ch.flags |= channelUpdateVolume
	switch command {
	case volumePorta:
		p.startPorta(ch)
	case volumeVibrato:
		p.startVibrato(ch)
	}
}

// tickVolumeCommand runs the command in the volume column on the ticks after the first.
func (p *Player) tickVolumeCommand(ch *channel) {
	switch ch.volumeCommand {
	case volumeUp, volumeDown:
		volume := int(ch.slot.volumeSet) + int(ch.volumeParam)
		if ch.volumeCommand == volumeDown {
			volume = int(ch.slot.volumeSet) - int(ch.volumeParam)
		}
		if volume < 0 || volume > maxVolume {
			ch.flags &^= channelUpdateVolume
		}
		ch.setVolume(addLimited(0, volume, maxVolume))
	case volumePitchDown:
		p.slideNote(ch, -int(ch.lastPitch)<<2)
	case volumePitchUp:
		p.slideNote(ch, int(ch.lastPitch)<<2)
	case volumePorta:
		if speed := p.portaSpeed(ch); speed > 0 {
			p.porta(ch, speed, channelUpdateVolume)
		}
	case volumeVibrato:
		p.vibrato(ch)
	}
}

func (p *Player) setGlobalVolume(volume uint8) {
	p.globalVolume = volume
	for i := range p.slots {
		p.slots[i].flags |= slotRecalcVolume | slotRecalcPan
	}
}

func (ch *channel) setChannelVolume(volume uint8) {
	if ch.flags&channelOn != 0 {
		ch.slot.channelVolume = volume
		ch.slot.flags |= slotRecalcVolume
	}
	ch.volume = volume
}

// setPan sets the panning of the channel and its note, from 0 to 64 or PanSurround.
func (p *Player) setPan(ch *channel, pan uint8) {
	if ch.flags&channelOn != 0 {
		ch.slot.pan, ch.slot.panSet = pan, pan
		ch.slot.flags |= slotRecalcPan | slotUpdateMix
	}
	ch.pan = pan
}

func (ch *channel) currentPan() uint8 {
	if ch.flags&channelOn != 0 {
		return ch.slot.panSet
	}
	return ch.pan
}

func (p *Player) startPanSlide(ch *channel) {
	remember(&ch.lastPanSlide, ch.param)
	p.playNote(ch)
	pan := ch.currentPan()
	if pan == PanSurround {
		return
	}
	// A slide up goes to the left.
	change, slide := parseSlide(ch.lastPanSlide)
	switch slide {
	case slideTicks:
		ch.work[0] = uint8(-change)
		ch.flags |= channelUpdateAlways
	case slideFine:
		p.setPan(ch, addLimited(pan, -int(change), 64))
	case slideNone:
	}
}

func (p *Player) startVolSlide(ch *channel) {
	ch.slot.flags |= slotRecalcVolume
	change, slide := parseSlide(ch.lastVolSlide)
	switch slide {
	case slideTicks:
		ch.volSlide = change
		ch.flags |= channelUpdate
		// F0 and 0F also slide on the first tick.
		if change == 15 || change == -15 {
			ch.slideVolume()
		}
	case slideFine:
		ch.volSlide = 0
		ch.setVolume(addLimited(ch.slot.volumeSet, int(change), maxVolume))
	case slideNone:
	}
}

func (ch *channel) slideVolume() {
	volume := int(ch.slot.volumeSet) + int(ch.volSlide)
	if volume < 0 || volume > maxVolume {
		ch.flags &^= channelUpdate
	}
	ch.setVolume(addLimited(0, volume, maxVolume))
}

// startPitchSlide runs Exx and Fxx. Direction is -1 for down.
func (p *Player) startPitchSlide(ch *channel, direction int) {
	p.playNote(ch)
	param := remember(&ch.lastPitch, ch.param)
	if ch.flags&channelOn == 0 || param == 0 {
		return
	}
	if param < 0xE0 {
		ch.setWork(0, uint16(param)<<2)
		ch.flags |= channelUpdate
		return
	}
	// Ex is a slide by x/4, and Fx by x.
	slide := int(param & 0xF)
	if param >= 0xF0 {
		slide <<= 2
	}
	if slide > 0 {
		p.slideNote(ch, direction*slide)
	}
}

// slideNote changes the pitch of the channel's note until another command does.
func (p *Player) slideNote(ch *channel, slide int) {
	p.slidePitch(ch.slot, slide)
	ch.slot.frequencySet = ch.slot.frequency
}

func (p *Player) portaSpeed(ch *channel) int {
	if p.hasFlag(FlagCompatGxx) {
		return int(ch.lastPorta) << 2
	}
	return int(ch.lastPitch) << 2
}

// portaUp is the value of work[2] for a tone portamento up.
const portaUp = 1

// startPorta handles the row of a tone portamento: the instrument number, target note, and volume column.
func (p *Player) startPorta(ch *channel) {
	s := ch.slot
	if ch.mask&maskInstrument != 0 && ch.sample > 0 && !p.portaInstrument(ch, s) {
		return
	}
	if p.hasFlag(FlagInstruments) || ch.mask&maskNote != 0 {
		switch {
		case ch.mappedNote < numNotes:
			s.note = ch.mappedNote
			ch.portaTarget = noteFrequency(s.sample, ch.mappedNote)
			ch.flags |= channelPorta
		case ch.flags&channelOn == 0:
		case ch.mappedNote == NoteOff:
			s.flags |= slotNoteOff
			s.updateLoop()
		case ch.mappedNote == NoteCut:
			ch.flags &^= channelOn
			s.flags = 0
		default:
			s.flags |= slotFadeout
		}
	}

	hasVolume := ch.mask&maskVolume != 0 && ch.volumeColumn <= maxVolume
	if ch.mask&maskVolume != 0 && isPan(ch.volumeColumn) {
		p.setPan(ch, ch.volumeColumn-volPan)
	}
	switch {
	case hasVolume:
		ch.setVolume(ch.volumeColumn)
	case ch.mask&maskInstrument != 0:
		ch.setVolume(s.sample.Volume)
	}

	if speed := p.portaSpeed(ch); ch.flags&channelPorta != 0 && speed > 0 {
		ch.setWork(0, uint16(speed))
		if s.frequencySet != ch.portaTarget {
			ch.work[2] = 0
			if s.frequencySet < ch.portaTarget {
				ch.work[2] = portaUp
			}
			if ch.flags&channelUpdateVolume == 0 {
				ch.flags |= channelUpdate
			}
		}
	}
	if ch.flags&channelUpdateVolume == 0 {
		p.startVolumeCommand(ch)
	}
}

// portaInstrument applies an instrument number next to a tone portamento. It returns false if the new sample
// has no data, which ends the note.
func (p *Player) portaInstrument(ch *channel, s *slot) bool {
	changed := false
	if p.hasFlag(FlagCompatGxx) {
		// The sample stays the same.
		ch.sample = s.sampleNumber + 1
		s.sampleVolume = s.sample.GlobalVolume * 2
		changed = true
	} else {
		changed = s.instrument != ch.instrument
		s.note, s.instrument = ch.note, ch.instrument
		if s.sampleNumber != ch.sample-1 {
			changed = true
			if !p.changeSample(ch, s) {
				return false
			}
		}
	}
	if changed && p.hasFlag(FlagInstruments) {
		inst := p.instrumentAt(ch.instrument)
		s.fadeout = maxFadeout
		on := s.flags&slotOn != 0
		p.initInstrument(ch, s, inst)
		if on {
			s.flags &^= slotNew
		}
		s.sampleVolume = uint8(int(inst.GlobalVolume) * int(s.sampleVolume) >> 7)
	}
	return true
}

// changeSample starts the channel's sample on a playing note.
func (p *Player) changeSample(ch *channel, s *slot) bool {
	s.flags &^= slotStop | slotMuted | slotVolumeEnvelope | slotPanEnvelope | slotPitchEnvelope
	s.flags |= slotNew
	s.sample = p.sampleAt(ch.sample)
	s.sampleNumber = ch.sample - 1
	s.vibratoDepth = 0
	s.sampleVolume = s.sample.GlobalVolume * 2
	if s.sample.Length == 0 {
		s.flags = 0
		ch.flags &^= channelOn
		return false
	}
	s.moveTo(0)
	s.updateLoop()
	return true
}

// porta moves the pitch to the target. It clears the flags in stop when it gets there.
func (p *Player) porta(ch *channel, speed int, stop channelFlags) {
	if ch.flags&channelPorta == 0 {
		return
	}
	s := ch.slot
	arrived := false
	if ch.work[2] == portaUp {
		p.slidePitch(s, speed)
		if arrived = s.flags&slotStop != 0 || s.frequency >= ch.portaTarget; arrived {
			s.flags &^= slotStop
			ch.flags |= channelOn
		}
	} else {
		p.slidePitch(s, -speed)
		arrived = s.frequency <= ch.portaTarget
	}
	if arrived {
		s.frequency = ch.portaTarget
		ch.flags &^= stop | channelPorta
	}
	s.frequencySet = s.frequency
}

func (p *Player) startVibratoCommand(ch *channel) {
	fine := ch.command == cmdFineVibrato
	if ch.mask&maskNote != 0 && (fine || ch.note < numNotes) {
		ch.vibratoOsc.pos, ch.lastVibrato = 0, 0
	}
	if speed := ch.param >> 4; speed > 0 {
		ch.vibratoOsc.speed = speed << 2
	}
	if depth := ch.param & 0xF; depth > 0 {
		if !fine {
			depth <<= 2
		}
		if p.hasFlag(FlagOldEffects) {
			depth <<= 1
		}
		ch.vibratoOsc.depth = depth
	}
	p.playNote(ch)
	if ch.flags&channelOn != 0 {
		ch.flags |= channelUpdate
		p.startVibrato(ch)
	}
}

// startVibrato runs the vibrato on the first tick, which repeats the last value with old effects.
func (p *Player) startVibrato(ch *channel) {
	if p.hasFlag(FlagOldEffects) {
		ch.slot.flags |= slotFrequency
		p.applyVibrato(ch, ch.lastVibrato)
		return
	}
	p.vibrato(ch)
}

func (p *Player) vibrato(ch *channel) {
	ch.slot.flags |= slotFrequency
	ch.lastVibrato = p.oscillate(&ch.vibratoOsc)
	p.applyVibrato(ch, ch.lastVibrato)
}

// oscillate moves the oscillator by a tick and returns its value.
func (p *Player) oscillate(o *oscillator) int8 {
	o.pos += o.speed
	if o.wave == waveRandom {
		return p.randomWave()
	}
	return waveform(o.wave, o.pos)
}

// scaleWave multiplies a value from -64 to 64 by a depth. The result is a quarter of the depth at most.
func scaleWave(value int8, depth uint8) int {
	return (int(value)*int(int8(depth))<<2 + 128) >> 8
}

func (p *Player) applyVibrato(ch *channel, value int8) {
	slide := scaleWave(value, ch.vibratoOsc.depth)
	if p.hasFlag(FlagOldEffects) {
		slide = -slide
	}
	p.slidePitch(ch.slot, slide)
}

func (p *Player) tremolo(ch *channel) {
	ch.slot.flags |= slotRecalcVolume
	ch.lastTremolo = p.oscillate(&ch.tremoloOsc)
	ch.applyTremolo(ch.lastTremolo)
}

func (ch *channel) applyTremolo(value int8) {
	ch.slot.volume = addLimited(ch.slot.volume, scaleWave(value, ch.tremoloOsc.depth), maxVolume)
}

func (p *Player) panbrello(ch *channel) {
	if ch.flags&channelOn == 0 {
		return
	}
	o := &ch.panbrelloOsc
	var value int8
	if o.wave == waveRandom {
		// The speed is the number of ticks that a value lasts.
		o.pos--
		if int8(o.pos) <= 0 {
			o.pos = o.speed
			ch.lastPanbrello = p.randomWave()
		}
		value = ch.lastPanbrello
	} else {
		o.pos += o.speed
		value = waveform(o.wave, o.pos)
	}
	if s := ch.slot; s.panSet != PanSurround {
		s.pan = addLimited(s.panSet, scaleWave(value, o.depth), 64)
		s.flags |= slotRecalcPan
	}
}

// tremor turns the sound on and off.
func (p *Player) tremor(ch *channel) {
	ch.slot.flags |= slotRecalcVolume
	ch.tremorCount--
	if int8(ch.tremorCount) <= 0 {
		ch.tremorOn ^= 1
		ch.tremorCount = ch.work[ch.tremorOn]
	}
	if ch.tremorOn != 1 {
		ch.slot.volume = 0
	}
}

func (p *Player) arpeggio(ch *channel) {
	s := ch.slot
	s.flags |= slotFrequency
	tick := ch.workAt(0) + 2
	if tick >= 6 {
		ch.setWork(0, 0)
		return
	}
	ch.setWork(0, tick)
	note := min(int(ch.workAt(int(tick))), numNotes-1)
	freq := uint64(int64(s.frequency)) * uint64(pitchTable[note])
	if freq>>48 != 0 {
		freq = 0
	}
	s.frequency = int32(uint32(freq >> 16))
}

func (p *Player) startOffset(ch *channel) {
	remember(&ch.lastOffset, ch.param)
	p.playNote(ch)
	if ch.mask&(maskNote|maskInstrument) == 0 || ch.mappedNote >= numNotes || ch.flags&channelOn == 0 {
		return
	}
	offset := int(ch.highOffset)<<16 | int(ch.lastOffset)<<8
	if end := p.loopEnd(ch.slot); offset >= end {
		if !p.hasFlag(FlagOldEffects) {
			return
		}
		offset = max(end-1, 0)
	}
	backward := p.loopsBackward(ch.slot) && ch.slot.flags&slotMoved == 0
	ch.slot.moveTo(offset)
	ch.slot.startBackward = backward
}

func (p *Player) retrigger(ch *channel) {
	ch.retrigCount--
	if int8(ch.retrigCount) > 0 {
		return
	}
	ch.retrigCount = ch.lastRetrig & 0xF

	// The old sound goes on in another slot until the end of the tick.
	s := ch.slot
	backward := p.loopsBackward(s) && s.flags&slotMoved == 0
	if !p.hasFlag(FlagInstruments) {
		old := &p.slots[int(ch.index)+maxChannels]
		p.copySlot(old, s)
		old.flags |= slotStop
		old.host |= disowned
	} else {
		for i := range p.slots {
			if next := &p.slots[i]; next.flags&slotOn == 0 {
				p.copySlot(next, s)
				s.flags |= slotStop
				s.host |= disowned
				s, ch.slot = next, next
				break
			}
		}
	}
	s.moveTo(0)
	s.startBackward = backward
	s.flags |= slotUpdateMix | slotNew | slotFrequency

	volume := int(s.volumeSet)
	switch action := ch.lastRetrig >> 4; action {
	case 0x0, 0x8:
		return
	case 0x1, 0x2, 0x3, 0x4, 0x5:
		volume -= 1 << (action - 1)
	case 0x6:
		volume = volume * 2 / 3
	case 0x7:
		volume >>= 1
	case 0x9, 0xA, 0xB, 0xC, 0xD:
		volume += 1 << (action - 9)
	case 0xE:
		volume = volume * 3 >> 1
	case 0xF:
		volume <<= 1
	}
	// Impulse Tracker takes a volume of 128 as negative.
	ch.setVolume(addLimited(0, int(int8(volume)), maxVolume))
}

func (p *Player) startSpecial(ch *channel) {
	param := remember(&ch.lastSpecial, ch.param)
	command, value := param>>4, param&0xF
	ch.work[0], ch.work[1] = param&0xF0, value
	switch command {
	case specialVibratoWave:
		if value <= waveRandom {
			ch.vibratoOsc.wave = value
		}
	case specialTremoloWave:
		if value <= waveRandom {
			ch.tremoloOsc.wave = value
		}
	case specialPanbrelloWave:
		if value <= waveRandom {
			ch.panbrelloOsc.wave, ch.panbrelloOsc.pos = value, 0
		}
	case specialTickDelay:
		p.ticksLeft += uint16(value)
	case specialHighOffset:
		ch.highOffset = value
	case specialCut:
		ch.flags |= channelUpdate
	case specialDelay:
		// The note plays later.
		ch.flags |= channelUpdateAlways
		return
	case specialRowDelay:
		if !p.rowDelaySet {
			p.rowDelay = value + 1
			p.rowDelaySet = true
		}
	case specialSetMacro:
		ch.macro = value
	}
	p.playNote(ch)
	switch command {
	case specialInstrument:
		p.instrumentCommand(ch, value)
	case specialPan:
		p.setPan(ch, uint8((int(param&0xF)*0x11+2)>>2))
	case specialSurround:
		if value == 1 {
			p.setPan(ch, PanSurround)
		}
	case specialLoop:
		p.patternLoop(ch, value)
	}
}

// patternLoop runs SBx. Its start stays set in the next patterns.
func (p *Player) patternLoop(ch *channel, count uint8) {
	switch {
	case count == 0:
		ch.loopRow = p.currentRow
		return
	case ch.loopCount == 0:
		ch.loopCount = count
	default:
		ch.loopCount--
		if ch.loopCount == 0 {
			ch.loopRow = p.currentRow + 1
			return
		}
	}
	p.row = ch.loopRow - 1
	p.patternLoops = true
}

// instrumentCommand runs S7x.
func (p *Player) instrumentCommand(ch *channel, value uint8) {
	if value <= 2 {
		// The earlier notes of the channel.
		flag := [...]slotFlags{slotStop, slotNoteOff, slotFadeout}[value]
		for i := range p.slots {
			if s := &p.slots[i]; s.host == ch.index|disowned {
				s.flags |= flag
			}
		}
		return
	}
	if ch.flags&channelOn == 0 {
		return
	}
	s := ch.slot
	switch value {
	case 3, 4, 5, 6:
		s.newNote = NewNoteAction(value - 3)
	case 7, 9, 0xB:
		s.flags &^= slotVolumeEnvelope << ((value - 7) / 2)
	case 8, 0xA, 0xC:
		s.flags |= slotVolumeEnvelope << ((value - 8) / 2)
	}
}

// tickSpecial runs the note delay and note cut. A tone portamento in the volume column replaces the subcommand
// in work, which cancels them.
func (p *Player) tickSpecial(ch *channel) {
	switch ch.work[0] {
	case specialDelay << 4:
		ch.work[1]--
		if int8(ch.work[1]) > 0 {
			return
		}
		ch.flags &^= channelUpdate | channelUpdateAlways
		p.playNote(ch)
		ch.flags |= channelRowRead
		p.applyMute(ch)
	case specialCut << 4:
		if ch.flags&channelOn == 0 {
			return
		}
		ch.work[1]--
		if int8(ch.work[1]) > 0 {
			return
		}
		ch.flags &^= channelOn
		ch.slot.flags |= slotStop
	}
}
