package mod

import "github.com/samuel/gomod/mixer"

// ptVibratoTable is the ProTracker vibrato and tremolo sine table (half a period).
var ptVibratoTable = [32]int{
	0x00, 0x18, 0x31, 0x4A, 0x61, 0x78, 0x8D, 0xA1,
	0xB4, 0xC5, 0xD4, 0xE0, 0xEB, 0xF4, 0xFA, 0xFD,
	0xFF, 0xFD, 0xFA, 0xF4, 0xEB, 0xE0, 0xD4, 0xC5,
	0xB4, 0xA1, 0x8D, 0x78, 0x61, 0x4A, 0x31, 0x18,
}

func (ch *channel) setOutPeriod(period int) {
	ch.outPeriod = period
	ch.voice.SetDelta(ch.player.periodToSampleDelta(period))
}

func (ch *channel) param() int {
	return ch.cmd & 0xff
}

func (ch *channel) command() int {
	return ch.cmd >> 8 & 0xf
}

// playVoice reads a new row's note for the channel.
func (ch *channel) playVoice(note Note) {
	if ch.notePeriod == 0 && ch.cmd == 0 {
		ch.setOutPeriod(ch.period)
	}
	ch.notePeriod = note.Period
	ch.cmd = (note.EffectCmd&0xf)<<8 | note.EffectData&0xff

	if inst := ch.player.instrumentForNote(note.Instrument); inst != nil {
		ch.loadInstrument(inst)
	}

	if ch.notePeriod == 0 {
		ch.checkMoreEffects()
		return
	}
	switch cmd := ch.command(); {
	case ch.cmd&0xff0 == 0xe50:
		ch.finetune = signedNibble(ch.cmd)
		ch.setPeriod()
	case cmd == fxTonePortamento || cmd == fxTonePortamentoVolumeSlide:
		ch.setTonePorta()
		ch.checkMoreEffects()
	case cmd == fxSetSampleOffset:
		// ProTracker applies the offset twice, so later notes without an instrument start
		// further into the sample.
		ch.checkMoreEffects()
		ch.setPeriod()
	default:
		ch.setPeriod()
	}
}

// loadInstrument applies an instrument number. The current sample keeps playing; the new
// sample starts on the next note or when the current sample or loop ends.
func (ch *channel) loadInstrument(inst *Instrument) {
	ch.instrument = inst
	ch.finetune = inst.Finetune
	ch.volume = inst.Volume
	ch.start = 0
	ch.end = inst.firstEnd()
}

// firstEnd returns where the first pass through the sample ends. It plays the whole sample if the
// loop begins at the start.
func (inst *Instrument) firstEnd() int {
	if inst.looped() && inst.RepeatStart > 0 {
		return inst.RepeatStart + inst.RepeatLength
	}
	return inst.Length
}

// looped reports whether the instrument has a loop. ProTracker uses a one-word loop for
// samples that don't loop.
func (inst *Instrument) looped() bool {
	return inst.RepeatLength > 2
}

// setPeriod sets the period for the row's note and triggers it unless the note is delayed.
func (ch *channel) setPeriod() {
	ch.period = ch.player.periods.note(ch.notePeriod, ch.finetune)
	if ch.cmd&0xff0 != 0xed0 {
		if ch.waveControl&0x04 == 0 {
			ch.vibratoPos = 0
		}
		if ch.waveControl&0x40 == 0 {
			ch.tremoloPos = 0
		}
		ch.trigger()
	}
	ch.checkMoreEffects()
}

// trigger starts the instrument's sample from the channel's start position.
func (ch *channel) trigger() {
	if ch.instrument != nil {
		ch.triggered = true
		ch.voice.Trigger(mixer.Sample{Left: ch.instrument.Sample}, ch.start, ch.end)
		ch.updateLoop()
	}
	ch.setOutPeriod(ch.period)
}

// updateLoop sets the loop that plays when the current sample range ends. A channel that
// finished playing starts the new loop right away.
func (ch *channel) updateLoop() {
	if ch.instrument == nil {
		return
	}
	if ch.instrument.looped() {
		inst := ch.instrument
		sample := inst.LoopSample
		if sample == nil {
			sample = inst.Sample
		}
		ch.voice.SetLoop(mixer.Sample{Left: sample}, inst.RepeatStart, inst.RepeatStart+inst.RepeatLength)
	} else {
		ch.voice.SetLoop(mixer.Sample{}, 0, 0)
	}
	if ch.triggered {
		ch.voice.PlayLoop()
	}
}

// checkMoreEffects applies the effects that only run when a row is read.
func (ch *channel) checkMoreEffects() {
	player := ch.player
	switch ch.command() {
	case fxSetSampleOffset:
		ch.sampleOffset()
		return
	case fxPositionJump:
		player.jumpPosition = ch.param() & 0x7f
		player.breakRow = 0
		player.positionJump = true
		return
	case fxPatternBreak:
		player.breakRow = (ch.param()>>4)*10 + ch.param()&0xf
		if player.breakRow >= rowsPerPattern {
			player.breakRow = 0
		}
		player.positionJump = true
		return
	case fxExtendedEffects:
		ch.extendedEffects()
		return
	case fxSetSpeed:
		player.fxxCommand(ch.param())
		return
	case fxSetVolume:
		ch.volume = min(ch.param(), 64)
		return
	case fxSetPanningPosition:
		// Not a ProTracker effect, but widely used for panning.
		ch.panning = ch.param()*2 - panningRange
	}
	ch.setOutPeriod(ch.period)
}

// checkEffects applies the effects that run on every tick after the first, and on every
// tick of a repeated row during a pattern delay.
func (ch *channel) checkEffects() {
	if ch.cmd&0xfff != 0 {
		switch ch.command() {
		case fxNoneOrArpeggio:
			ch.arpeggio()
		case fxSlideUp:
			ch.slideUp(ch.param())
		case fxSlideDown:
			ch.slideDown(ch.param())
		case fxTonePortamento:
			if p := ch.param(); p != 0 {
				ch.portaSpeed = p
				ch.cmd &= 0xf00
			}
			ch.tonePortamento()
		case fxVibrato:
			if p := ch.param(); p&0x0f != 0 {
				ch.vibratoCmd = ch.vibratoCmd&0xf0 | p&0x0f
			}
			if p := ch.param(); p&0xf0 != 0 {
				ch.vibratoCmd = p&0xf0 | ch.vibratoCmd&0x0f
			}
			ch.vibrato()
		case fxTonePortamentoVolumeSlide:
			ch.tonePortamento()
			ch.volumeSlide()
		case fxVibratoVolumeslide:
			ch.vibrato()
			ch.volumeSlide()
		case fxExtendedEffects:
			ch.extendedEffects()
		default:
			ch.setOutPeriod(ch.period)
			switch ch.command() {
			case fxTremolo:
				ch.tremolo()
			case fxVolumeSlide:
				ch.volumeSlide()
			}
		}
	}
	if ch.command() != fxTremolo {
		ch.outVolume = ch.volume
	}
}

// extendedEffects applies Exy. It runs on every tick, so tick 0 effects check the tick.
func (ch *channel) extendedEffects() {
	player := ch.player
	x := ch.cmd & 0xf
	switch ch.cmd >> 4 & 0xf {
	case 0x0: // LED filter on (0) or off (1)
		if player.tick == 0 {
			player.amigaFilter.setLED(x&1 == 0)
		}
	case 0x1: // Fine slide up
		if player.tick == 0 {
			ch.slideUp(x)
		}
	case 0x2: // Fine slide down
		if player.tick == 0 {
			ch.slideDown(x)
		}
	case 0x3: // Glissando control
		ch.glissando = x != 0
	case 0x4: // Vibrato waveform
		ch.waveControl = ch.waveControl&0xf0 | x
	case 0x5: // Set finetune
		ch.finetune = signedNibble(x)
	case 0x6: // Pattern loop
		ch.patternLoop(x)
	case 0x7: // Tremolo waveform
		ch.waveControl = x<<4 | ch.waveControl&0x0f
	case 0x8: // Not a ProTracker effect, but widely used for panning.
		p := x << 4
		if x > 8 {
			p = x * 17
		}
		ch.panning = p*2 - panningRange
	case 0x9: // Retrigger note
		if x > 0 && (player.tick != 0 || ch.notePeriod == 0) && player.tick%x == 0 {
			ch.trigger()
		}
	case 0xA: // Fine volume slide up
		if player.tick == 0 {
			ch.volume = min(ch.volume+x, 64)
		}
	case 0xB: // Fine volume slide down
		if player.tick == 0 {
			ch.volume = max(ch.volume-x, 0)
		}
	case 0xC: // Note cut
		if player.tick == x {
			ch.volume = 0
		}
	case 0xD: // Note delay
		if player.tick == x && ch.notePeriod > 0 {
			ch.trigger()
		}
	case 0xE: // Pattern delay
		if player.tick == 0 && player.patternDelayLeft == 0 {
			player.patternDelay = x + 1
		}
	case 0xF:
		// Invert loop modifies the sample data and is rarely used, so it's ignored.
	}
}

func signedNibble(v int) int {
	v &= 0xf
	if v > 7 {
		v -= 16
	}
	return v
}

func (ch *channel) patternLoop(count int) {
	player := ch.player
	if player.tick != 0 {
		return
	}
	if count == 0 {
		ch.loopRow = player.row
		return
	}
	if ch.loopCount == 0 {
		ch.loopCount = count
	} else {
		ch.loopCount--
		if ch.loopCount == 0 {
			return
		}
	}
	player.breakRow = ch.loopRow
	player.loopJump = true
}

func (ch *channel) sampleOffset() {
	if p := ch.param(); p > 0 {
		ch.offsetParam = p
	}
	offset := ch.offsetParam << 8 * ch.player.mod.Upsampling
	if offset < ch.end-ch.start {
		ch.start += offset
	} else {
		// One word plays before the loop.
		ch.end = ch.start + 2*ch.player.mod.Upsampling
	}
}

func (ch *channel) arpeggio() {
	var step int
	switch ch.player.tick % 3 {
	case 0:
		ch.setOutPeriod(ch.period)
		return
	case 1:
		step = ch.param() >> 4
	case 2:
		step = ch.param() & 0xf
	}
	periods, notes := ch.player.periods.row(ch.finetune)
	// The entry after the last note is included.
	for i := range notes + 1 {
		if ch.period >= periods[i] {
			ch.setOutPeriod(periods[i+step])
			return
		}
	}
}

// slideUp lowers the period.
func (ch *channel) slideUp(amount int) {
	ch.period = ch.player.periods.slideUp(ch.period, amount)
	ch.setOutPeriod(ch.period & 0xfff)
}

func (ch *channel) slideDown(amount int) {
	ch.period = ch.player.periods.slideDown(ch.period, amount)
	ch.setOutPeriod(ch.period & 0xfff)
}

// setTonePorta sets the tone portamento target from the row's note.
func (ch *channel) setTonePorta() {
	ch.wantedPeriod = ch.player.periods.portaTarget(ch.notePeriod, ch.finetune)
	ch.portaUp = false
	if ch.period == ch.wantedPeriod {
		ch.wantedPeriod = 0
	} else if ch.period > ch.wantedPeriod {
		ch.portaUp = true
	}
}

func (ch *channel) tonePortamento() {
	if ch.wantedPeriod <= 0 {
		return
	}
	if ch.portaUp {
		ch.period -= ch.portaSpeed
		if ch.period <= ch.wantedPeriod {
			ch.period = ch.wantedPeriod
			ch.wantedPeriod = 0
		}
	} else {
		ch.period += ch.portaSpeed
		if ch.period >= ch.wantedPeriod {
			ch.period = ch.wantedPeriod
			ch.wantedPeriod = 0
		}
	}
	if !ch.glissando {
		ch.setOutPeriod(ch.period)
		return
	}
	ch.setOutPeriod(ch.player.periods.glissando(ch.period, ch.finetune))
}

// lfo returns the vibrato or tremolo waveform value (0 to 255) at the position, for
// ProTracker's waveform types: sine, ramp, and square for both 2 and 3. rampPos decides
// the ramp direction.
func lfo(waveform, pos, rampPos int) int {
	i := pos >> 2 & 0x1f
	switch waveform & 3 {
	case 0:
		return ptVibratoTable[i]
	case 1:
		if rampPos < 128 {
			return i << 3
		}
		return 255 - i<<3
	default:
		return 255
	}
}

func (ch *channel) vibrato() {
	delta := lfo(ch.waveControl, ch.vibratoPos, ch.vibratoPos) * (ch.vibratoCmd & 0xf) >> 7
	if ch.vibratoPos < 128 {
		ch.setOutPeriod(ch.period + delta)
	} else {
		ch.setOutPeriod(ch.period - delta)
	}
	ch.vibratoPos = (ch.vibratoPos + ch.vibratoCmd>>2&0x3c) & 0xff
}

func (ch *channel) tremolo() {
	if p := ch.param(); p&0x0f != 0 {
		ch.tremoloCmd = ch.tremoloCmd&0xf0 | p&0x0f
	}
	if p := ch.param(); p&0xf0 != 0 {
		ch.tremoloCmd = p&0xf0 | ch.tremoloCmd&0x0f
	}
	// ProTracker uses the vibrato position for the ramp direction.
	delta := lfo(ch.waveControl>>4, ch.tremoloPos, ch.vibratoPos) * (ch.tremoloCmd & 0xf) >> 6
	if ch.tremoloPos < 128 {
		ch.outVolume = min(ch.volume+delta, 64)
	} else {
		ch.outVolume = max(ch.volume-delta, 0)
	}
	ch.tremoloPos = (ch.tremoloPos + ch.tremoloCmd>>2&0x3c) & 0xff
}

func (ch *channel) volumeSlide() {
	if p := ch.param(); p&0xf0 == 0 {
		ch.volume = max(ch.volume-p&0x0f, 0)
	} else {
		ch.volume = min(ch.volume+p>>4, 64)
	}
}
