package xm

// Effects, as stored in patterns. The numbers continue after F with the letters G to Z.
const (
	fxArpeggio          = 0x0
	fxPortaUp           = 0x1
	fxPortaDown         = 0x2
	fxTonePorta         = 0x3
	fxVibrato           = 0x4
	fxTonePortaVolSlide = 0x5
	fxVibratoVolSlide   = 0x6
	fxTremolo           = 0x7
	fxPan               = 0x8
	fxOffset            = 0x9
	fxVolSlide          = 0xA
	fxJump              = 0xB
	fxVolume            = 0xC
	fxBreak             = 0xD
	fxExtended          = 0xE
	fxSpeed             = 0xF
	fxGlobalVolume      = 'G' - 55
	fxGlobalSlide       = 'H' - 55
	fxKeyOff            = 'K' - 55
	fxEnvelopePos       = 'L' - 55
	fxPanSlide          = 'P' - 55
	fxMultiRetrig       = 'R' - 55
	fxTremor            = 'T' - 55
	fxExtraFinePorta    = 'X' - 55
	maxEffect           = 'Z' - 55
)

// Subcommands of Exy.
const (
	exFinePortaUp     = 0x1
	exFinePortaDown   = 0x2
	exGlissando       = 0x3
	exVibratoWaveform = 0x4
	exFinetune        = 0x5
	exLoop            = 0x6
	exTremoloWaveform = 0x7
	exRetrigger       = 0x9
	exFineVolUp       = 0xA
	exFineVolDown     = 0xB
	exNoteCut         = 0xC
	exNoteDelay       = 0xD
	exPatternDelay    = 0xE
)

// Commands in the volume column. Volumes are from 0x10 to 0x50.
const (
	volSet          = 0x10
	volSetMax       = 0x50
	volSlideDown    = 0x60
	volSlideUp      = 0x70
	volFineDown     = 0x80
	volFineUp       = 0x90
	volVibratoSpeed = 0xA0
	volVibrato      = 0xB0
	volPan          = 0xC0
	volPanLeft      = 0xD0
	volPanRight     = 0xE0
	volTonePorta    = 0xF0
)

// remember returns param, or the last nonzero one if it is 0.
func remember(last *uint8, param uint8) uint8 {
	if param != 0 {
		*last = param
	}
	return *last
}

// slide changes a value by x up or y down, where param is xy. x has priority.
func slide(value, param uint8, limit int) uint8 {
	if up := param >> 4; up > 0 {
		return uint8(min(int(value)+int(up), limit))
	}
	return uint8(max(int(value)-int(param), 0))
}

// rowEffects runs the effects for the first tick of a row.
func (p *Player) rowEffects(ch *channel) {
	columnValue := p.rowVolumeColumn(ch)
	param := ch.param
	switch ch.effect {
	case fxPan:
		ch.setPan(param)
	case fxJump:
		p.order = int(param) - 1
		p.breakRow = 0
		p.orderJump = true
	case fxVolume:
		ch.setVolume(min(param, maxVolume))
		ch.status |= statusQuick
	case fxBreak:
		p.orderJump = true
		p.breakRow = 0
		if row := param>>4*10 + param&0xF; row <= 63 {
			p.breakRow = row
		}
	case fxExtended:
		p.rowExtended(ch, param>>4, param&0xF)
	case fxSpeed:
		if param >= minTempo {
			p.setTempo(int(param))
		} else {
			p.speed, p.ticksLeft = uint16(param), uint16(param)
		}
	case fxGlobalVolume:
		p.setGlobalVolume(min(param, maxVolume))
	case fxEnvelopePos:
		if ch.inst.VolumeEnvelope.Flags&EnvelopeEnabled != 0 {
			ch.volumeEnvelope.seek(&ch.inst.VolumeEnvelope, param)
		}
		// FT2 tests a flag of the volume envelope for the panning envelope.
		if ch.inst.VolumeEnvelope.Flags&EnvelopeSustain != 0 {
			ch.panEnvelope.seek(&ch.inst.PanEnvelope, param)
		}
	case fxMultiRetrig:
		if speed := param & 0xF; speed != 0 {
			ch.retrigSpeed = speed
		}
		if volume := param >> 4; volume != 0 {
			ch.retrigVolume = volume
		}
		// FT2 skips the first tick depending on what the volume column left behind.
		if columnValue == 0 {
			p.multiRetrig(ch)
		}
	case fxExtraFinePorta:
		switch param >> 4 {
		case 1:
			ch.slidePeriodUp(uint16(remember(&ch.lastExtraFineUp, param&0xF)))
		case 2:
			ch.slidePeriodDown(uint16(remember(&ch.lastExtraFineDown, param&0xF)))
		}
	}
}

// rowVolumeColumn runs the volume column for the first tick of a row. It returns the value that FT2 has
// left afterwards.
func (p *Player) rowVolumeColumn(ch *channel) uint8 {
	value := ch.volColumn
	x := value & 0xF
	switch command := value & 0xF0; {
	case value >= volSet && command <= volSetMax:
		value = min(value-volSet, maxVolume)
		ch.setVolume(value)
		ch.status |= statusQuick
	case command == volFineDown:
		value = slide(ch.volume, x, maxVolume)
		ch.setVolume(value)
	case command == volFineUp:
		value = min(ch.volume+x, maxVolume)
		ch.setVolume(value)
	case command == volVibratoSpeed:
		value = x << 2
		if value != 0 {
			ch.vibratoSpeed = value
		}
	case command == volPan:
		value = x << 4
		ch.setPan(value)
	}
	return value
}

func (p *Player) rowExtended(ch *channel, command, x uint8) {
	switch command {
	case exFinePortaUp:
		ch.slidePeriodUp(uint16(remember(&ch.lastFinePortaUp, x)) << 2)
	case exFinePortaDown:
		ch.slidePeriodDown(uint16(remember(&ch.lastFinePortaDown, x)) << 2)
	case exGlissando:
		ch.glissando = x != 0
	case exVibratoWaveform:
		ch.waveforms = ch.waveforms&0xF0 | x
	case exLoop:
		if x == 0 {
			ch.loopRow = uint8(p.row)
			return
		}
		if ch.loopCount == 0 {
			ch.loopCount = x
		} else {
			ch.loopCount--
		}
		if ch.loopCount > 0 {
			p.breakRow = ch.loopRow
			p.loopJump = true
		}
	case exTremoloWaveform:
		ch.waveforms = x<<4 | ch.waveforms&0xF
	case exFineVolUp:
		ch.setVolume(min(ch.volume+remember(&ch.lastFineVolUp, x), maxVolume))
	case exFineVolDown:
		ch.setVolume(slide(ch.volume, remember(&ch.lastFineVolDown, x), maxVolume))
	case exNoteCut:
		if x == 0 {
			ch.cutVolume()
		}
	case exPatternDelay:
		if p.delayedRows == 0 {
			p.patternDelay = x + 1
		}
	}
}

// tickEffects runs the effects for the ticks after the first, and for all ticks of rows repeated by a
// pattern delay.
func (p *Player) tickEffects(ch *channel) {
	x := ch.volColumn & 0xF
	switch ch.volColumn & 0xF0 {
	case volSlideDown:
		ch.setVolume(slide(ch.volume, x, maxVolume))
	case volSlideUp:
		ch.setVolume(min(ch.volume+x, maxVolume))
	case volVibrato:
		if x > 0 {
			ch.vibratoDepth = x
		}
		ch.vibrato()
	case volPanLeft:
		pan := slide(ch.pan, x, 255)
		// FT2 bug: a slide by 0 goes all the way to the left.
		if x == 0 {
			pan = 0
		}
		ch.setPan(pan)
	case volPanRight:
		ch.setPan(slide(ch.pan, x<<4, 255))
	case volTonePorta:
		p.tonePorta(ch)
	}

	param := ch.param
	switch ch.effect {
	case fxArpeggio:
		if param != 0 {
			p.arpeggio(ch)
		}
	case fxPortaUp:
		ch.slidePeriodUp(uint16(remember(&ch.lastPortaUp, param)) << 2)
	case fxPortaDown:
		ch.slidePeriodDown(uint16(remember(&ch.lastPortaDown, param)) << 2)
	case fxTonePorta:
		p.tonePorta(ch)
	case fxVibrato:
		if depth := param & 0xF; depth > 0 {
			ch.vibratoDepth = depth
		}
		if speed := param >> 4; speed > 0 {
			ch.vibratoSpeed = speed << 2
		}
		ch.vibrato()
	case fxTonePortaVolSlide:
		p.tonePorta(ch)
		ch.volumeSlide(param)
	case fxVibratoVolSlide:
		ch.vibrato()
		ch.volumeSlide(param)
	case fxTremolo:
		ch.tremolo(param)
	case fxVolSlide:
		ch.volumeSlide(param)
	case fxExtended:
		p.tickExtended(ch, param>>4, param&0xF)
	case fxGlobalSlide:
		p.setGlobalVolume(slide(p.globalVolume, remember(&ch.lastGlobalSlide, param), maxVolume))
	case fxKeyOff:
		if p.tick() == param&31 {
			ch.keyOff()
		}
	case fxPanSlide:
		ch.setPan(slide(ch.pan, remember(&ch.lastPanSlide, param), 255))
	case fxMultiRetrig:
		p.multiRetrig(ch)
	case fxTremor:
		ch.tremor(remember(&ch.lastTremor, param))
	}
}

func (p *Player) tickExtended(ch *channel, command, x uint8) {
	switch command {
	case exRetrigger:
		if x != 0 && (p.speed-p.ticksLeft)%uint16(x) == 0 {
			p.startNote(ch, NoteNone, 0, 0)
			ch.resetEnvelopes()
		}
	case exNoteCut:
		if p.tick() == x {
			ch.cutVolume()
		}
	case exNoteDelay:
		if p.tick() == x {
			p.startNote(ch, ch.note, 0, 0)
			if ch.instrument > 0 {
				ch.resetVolume()
			}
			ch.resetEnvelopes()
			ch.applyColumnVolumeAndPan()
		}
	}
}

// tick returns the number of the tick in the row.
func (p *Player) tick() uint8 {
	return uint8(p.speed - p.ticksLeft)
}

// setGlobalVolume sets the global volume. The channels that the tick already processed get it when it
// changes their volume again.
func (p *Player) setGlobalVolume(volume uint8) {
	p.globalVolume = volume
	for _, ch := range p.channels {
		ch.status |= statusVolume
	}
}

func (ch *channel) cutVolume() {
	ch.setVolume(0)
	ch.status |= statusQuick
}

// applyColumnVolumeAndPan sets the volume or panning from the volume column.
func (ch *channel) applyColumnVolumeAndPan() {
	switch {
	case ch.volColumn >= volSet && ch.volColumn <= volSetMax:
		ch.volume = ch.volColumn - volSet
		ch.outVolume = ch.volume
	case ch.volColumn&0xF0 == volPan:
		ch.pan = ch.volColumn << 4
	}
}

func (ch *channel) slidePeriodUp(amount uint16) {
	period := ch.period - amount
	if int16(period) < 1 {
		period = 1
	}
	ch.setBasePeriod(period)
}

// slidePeriodDown raises the period. As in FT2, a period above 32767 isn't limited and wraps around.
func (ch *channel) slidePeriodDown(amount uint16) {
	period := ch.period + amount
	if int16(period) > maxPeriod {
		period = maxPeriod
	}
	ch.setBasePeriod(period)
}

func (p *Player) tonePorta(ch *channel) {
	switch ch.portaDir {
	case portaNone:
		return
	case portaLower:
		ch.period -= ch.portaSpeed
		if int16(ch.period) <= int16(ch.portaTarget) {
			ch.portaDir = portaHigher
			ch.period = ch.portaTarget
		}
	case portaHigher:
		ch.period += ch.portaSpeed
		if ch.period >= ch.portaTarget {
			ch.period = ch.portaTarget
		}
	}
	if ch.glissando {
		ch.setPeriod(p.nearestNote(ch, 0))
	} else {
		ch.setPeriod(ch.period)
	}
}

func (p *Player) arpeggio(ch *channel) {
	switch arpeggioStep(p.ticksLeft) {
	case 0:
		ch.setPeriod(ch.period)
	case 1:
		ch.setPeriod(p.nearestNote(ch, ch.param>>4))
	default:
		ch.setPeriod(p.nearestNote(ch, ch.param&0xF))
	}
}

// nearestNote rounds the channel's period to a note, and returns the period of the note that many
// semitones above it. FT2 only searches the first 8 of the 10 octaves.
func (p *Player) nearestNote(ch *channel, semitones uint8) uint16 {
	const searched = 8 * 12 * 16
	finetune := int(ch.finetune>>3) + 16
	low, high := 0, searched
	for range 8 {
		middle := (low + high) >> 1 &^ 15
		if ch.period >= p.periods[max(middle+finetune-8, 0)] {
			high = middle
		} else {
			low = middle
		}
	}
	i := low + finetune + int(semitones)<<4
	if i >= searched+14 {
		i = searched + 15
	}
	return p.periods[i]
}

// waveform returns the size of a vibrato or tremolo wave, from 0 to 255. The sign is separate.
func waveform(shape, pos uint8, negative bool) uint8 {
	i := pos >> 2 & 0x1F
	switch shape & 3 {
	case 0:
		return vibratoTable[i]
	case 1: // ramp
		if negative {
			return ^(i << 3)
		}
		return i << 3
	default: // square
		return 255
	}
}

func (ch *channel) vibrato() {
	negative := ch.vibratoPos >= 128
	amount := uint16(waveform(ch.waveforms, ch.vibratoPos, negative)) * uint16(ch.vibratoDepth) >> 5
	if negative {
		ch.setPeriod(ch.period - amount)
	} else {
		ch.setPeriod(ch.period + amount)
	}
	ch.vibratoPos += ch.vibratoSpeed
}

func (ch *channel) tremolo(param uint8) {
	if depth := param & 0xF; depth > 0 {
		ch.tremoloDepth = depth
	}
	if speed := param >> 4; speed > 0 {
		ch.tremoloSpeed = speed << 2
	}
	// FT2 bug: the vibrato position decides the direction of the ramp.
	wave := waveform(ch.waveforms>>4, ch.tremoloPos, ch.vibratoPos >= 128)
	amount := int(wave) * int(ch.tremoloDepth) >> 6
	if ch.tremoloPos >= 128 {
		amount = -amount
	}
	ch.outVolume = uint8(max(0, min(int(ch.volume)+amount, maxVolume)))
	ch.status |= statusVolume
	ch.tremoloPos += ch.tremoloSpeed
}

func (ch *channel) volumeSlide(param uint8) {
	ch.setVolume(slide(ch.volume, remember(&ch.lastVolSlide, param), maxVolume))
}

// tremor turns the sound on for x+1 ticks and off for y+1 ticks, where param is xy.
func (ch *channel) tremor(param uint8) {
	on, count := ch.tremorPos&0x80, ch.tremorPos&0x7F
	if count > 0 {
		count--
	} else if on != 0 {
		on, count = 0, param&0xF
	} else {
		on, count = 0x80, param>>4
	}
	ch.tremorPos = on | count
	ch.outVolume = 0
	if on != 0 {
		ch.outVolume = ch.volume
	}
	ch.status |= statusVolume | statusQuick
}

func (p *Player) multiRetrig(ch *channel) {
	ch.retrigCount++
	if ch.retrigCount < ch.retrigSpeed {
		return
	}
	ch.retrigCount = 0
	v := int(ch.volume)
	switch x := ch.retrigVolume; x {
	case 1, 2, 3, 4, 5:
		v -= 1 << (x - 1)
	case 6:
		v = v>>1 + v>>3 + v>>4
	case 7:
		v >>= 1
	case 9, 0xA, 0xB, 0xC, 0xD:
		v += 1 << (x - 9)
	case 0xE:
		v += v >> 1
	case 0xF:
		v += v
	}
	ch.volume = uint8(max(0, min(v, maxVolume)))
	ch.outVolume = ch.volume
	ch.applyColumnVolumeAndPan()
	p.startNote(ch, NoteNone, 0, 0)
}
