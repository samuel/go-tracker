package s3m

// Commands follow st3play's digcmd.c. Integer types match ST3's, so overflow and
// truncation behave the same.

// S subcommands.
const (
	sGlissando    = 0x1
	sFinetune     = 0x2
	sVibratoWave  = 0x3
	sTremoloWave  = 0x4
	sPan          = 0x8
	sPatternLoop  = 0xB
	sNoteCut      = 0xC
	sNoteDelay    = 0xD
	sPatternDelay = 0xE
)

const (
	cmdPan = 'X' - 64 // not in ST3; a widely used extension
	// maxPanX is the largest Xxx value. Values above it (A4 is surround) are ignored.
	maxPanX = 0x80
	// slideType values for Kxy and Lxy.
	slideTonePorta = 1
	slideVibrato   = 2
)

// retrigVolumes holds Qxy's volume change for each x: an amount to add, or in the second
// half a multiplier in 16ths (0 when unused).
var retrigVolumes = [32]int8{
	0, -1, -2, -4, -8, -16, 0, 0,
	0, 1, 2, 4, 8, 16, 0, 0,
	0, 0, 0, 0, 0, 0, 10, 8,
	0, 0, 0, 0, 0, 0, 24, 32,
}

// finetuneC2Spd is the C2SPD that S2x sets for each finetune.
var finetuneC2Spd = [16]uint16{
	8363, 8413, 8463, 8529, 8581, 8651, 8723, 8757,
	7895, 7941, 7985, 8046, 8107, 8169, 8232, 8280,
}

var vibratoSine = [64]int16{
	0x00, 0x18, 0x31, 0x4A, 0x61, 0x78, 0x8D, 0xA1,
	0xB4, 0xC5, 0xD4, 0xE0, 0xEB, 0xF4, 0xFA, 0xFD,
	0xFF, 0xFD, 0xFA, 0xF4, 0xEB, 0xE0, 0xD4, 0xC5,
	0xB4, 0xA1, 0x8D, 0x78, 0x61, 0x4A, 0x31, 0x18,
	0x00, -0x18, -0x31, -0x4A, -0x61, -0x78, -0x8D, -0xA1,
	-0xB4, -0xC5, -0xD4, -0xE0, -0xEB, -0xF4, -0xFA, -0xFD,
	-0xFF, -0xFD, -0xFA, -0xF4, -0xEB, -0xE0, -0xD4, -0xC5,
	-0xB4, -0xA1, -0x8D, -0x78, -0x61, -0x4A, -0x31, -0x18,
}

// vibratoRamp is ST3's ramp waveform, which starts at 0 and jumps to -248.
var vibratoRamp = [64]int16{
	0, -248, -240, -232, -224, -216, -208, -200,
	-192, -184, -176, -168, -160, -152, -144, -136,
	-128, -120, -112, -104, -96, -88, -80, -72,
	-64, -56, -48, -40, -32, -24, -16, -8,
	0, 8, 16, 24, 32, 40, 48, 56,
	64, 72, 80, 88, 96, 104, 112, 120,
	128, 136, 144, 152, 160, 168, 176, 184,
	192, 200, 208, 216, 224, 232, 240, 248,
}

// vibratoSquare is ST3's square waveform, which only goes from 0 to 255.
var vibratoSquare = [64]uint8{
	0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF,
	0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF,
	0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF,
	0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF,
}

// useLastInfo replaces a zero parameter with the channel's last nonzero one.
func useLastInfo(ch *channel) {
	if ch.info == 0 {
		ch.info = ch.lastInfo
	}
}

// commandTick0 runs a command on the first tick of a row.
func (p *Player) commandTick0(ch *channel) {
	p.slideType = 0
	switch ch.cmd {
	case cmdSpeed:
		if ch.info > 0 {
			p.speed = int(ch.info)
		}
	case cmdJump:
		if ch.info == 0xFF {
			p.breakPattern = 255
		} else {
			p.breakPattern = 1
			p.jumpToOrder = int(ch.info)
		}
	case cmdBreak:
		hi, lo := ch.info>>4, ch.info&0x0F
		row := int(hi)*10 + int(lo)
		// ST3 reads past the pattern data for rows above 63. Like OpenMPT, ignore them.
		if hi <= 9 && lo <= 9 && row < RowsPerPattern {
			p.startRow = row
			p.breakPattern = 1
		}
	case cmdVolSlide:
		p.volumeSlide(ch)
	case cmdPortaDown:
		p.portaDown(ch)
	case cmdPortaUp:
		p.portaUp(ch)
	case cmdTremor:
		p.tremor(ch)
	case cmdArpeggio:
		p.arpeggio(ch)
	case cmdRetrig:
		p.retrigger(ch)
	case cmdSpecial:
		useLastInfo(ch)
		p.specialTick0(ch)
	case cmdTempo:
		p.setTempo(ch.info)
	case cmdPan:
		if ch.info <= maxPanX {
			p.setPan(ch, float32(ch.info)/maxPanX*2-1)
		}
	}
}

// commandTickN runs a command on the ticks after the first.
func (p *Player) commandTickN(ch *channel) {
	p.slideType = 0
	switch ch.cmd {
	case cmdVolSlide:
		p.volumeSlide(ch)
	case cmdPortaDown:
		p.portaDown(ch)
	case cmdPortaUp:
		p.portaUp(ch)
	case cmdTonePorta:
		p.tonePorta(ch)
	case cmdVibrato:
		p.vibrato(ch)
	case cmdTremor:
		p.tremor(ch)
	case cmdArpeggio:
		p.arpeggio(ch)
	case cmdVibVol:
		p.slideType = slideVibrato
		p.volumeSlide(ch)
	case cmdPortaVol:
		p.slideType = slideTonePorta
		p.volumeSlide(ch)
	case cmdRetrig:
		p.retrigger(ch)
	case cmdTremolo:
		p.tremolo(ch)
	case cmdSpecial:
		useLastInfo(ch)
		p.specialTickN(ch)
	case cmdFineVib:
		p.fineVibrato(ch)
	case cmdGlobalVol:
		if ch.info <= MaxVolume {
			p.setGlobalVolume(ch.info)
		}
	}
}

func (p *Player) specialTick0(ch *channel) {
	x := ch.info & 0x0F
	switch ch.info >> 4 {
	case sGlissando:
		ch.glissando = x != 0
	case sFinetune:
		// ST3.21 doesn't update the period, but the C2SPD applies to later notes and slides.
		ch.c2spd = finetuneC2Spd[x]
	case sVibratoWave:
		ch.waveforms = ch.waveforms&0xF0 | (ch.info<<1)&0x0F
	case sTremoloWave:
		ch.waveforms = (ch.info<<5)&0xF0 | ch.waveforms&0x0F
	case sPan:
		p.setPan(ch, float32(x)*2/15-1)
	case sPatternLoop:
		p.patternLoop(ch)
	case sNoteCut:
		ch.noteCutCount = x
	case sNoteDelay:
		ch.noteDelayCount = x
	case sPatternDelay:
		if p.patternDelay == 0 {
			p.patternDelay = int(x)
		}
	}
}

func (p *Player) specialTickN(ch *channel) {
	switch ch.info >> 4 {
	case sNoteCut:
		if ch.noteCutCount > 0 {
			ch.noteCutCount--
			if ch.noteCutCount == 0 {
				// The voice pauses; a later period change resumes it.
				ch.hz = 0
			}
		}
	case sNoteDelay:
		if ch.noteDelayCount > 0 {
			ch.noteDelayCount--
			if ch.noteDelayCount == 0 {
				p.newNote(ch, true)
			}
		}
	}
}

// setTempo sets the tempo. On a Sound Blaster, ST3 ignores tempos of 0x20 and below.
func (p *Player) setTempo(bpm uint8) {
	if bpm <= minTempo {
		return
	}
	//nolint:errcheck // bpm is above 0x20
	p.mixer.SetBPM(float64(bpm))
}

// patternLoop handles SBx: SB0 sets the loop start, and SBx repeats from it x times. All
// channels share one loop.
func (p *Player) patternLoop(ch *channel) {
	if ch.info&0x0F == 0 {
		p.loopStart = p.row
		return
	}
	if p.loopCount == 0 {
		p.loopCount = int(ch.info&0x0F) + 1
		if p.loopStart == -1 {
			p.loopStart = 0
		}
	}
	if p.loopCount > 1 {
		p.loopCount--
		p.jumpToRow = p.loopStart
	} else {
		p.loopCount = 0
		p.loopStart = p.row + 1
	}
}

// volumeSlide handles Dxy, and the volume slide of Kxy and Lxy. DxF and DFx are fine slides
// on tick 0; normal slides run on the other ticks, and also on tick 0 with ST3.00 slides.
func (p *Player) volumeSlide(ch *channel) {
	useLastInfo(ch)
	hi, lo := int8(ch.info>>4), int8(ch.info&0x0F)
	switch {
	case lo == 0x0F:
		if hi == 0 {
			ch.volume -= lo
		} else if p.tick == 0 {
			ch.volume += hi
		}
	case hi == 0x0F:
		if lo == 0 {
			ch.volume += hi
		} else if p.tick == 0 {
			ch.volume -= lo
		}
	case p.fastVolSlides || p.tick > 0:
		if lo == 0 {
			ch.volume += hi
		} else {
			ch.volume -= lo
		}
	default:
		return
	}
	ch.volume = max(0, min(maxChanVolume, ch.volume))
	p.setVolume(ch)

	switch p.slideType {
	case slideTonePorta:
		p.tonePorta(ch)
	case slideVibrato:
		p.vibrato(ch)
	}
}

// portaUp handles Fxx: a slide on the ticks after the first, and FFx (fine) or FEx (extra
// fine) on tick 0.
func (p *Player) portaUp(ch *channel) {
	if ch.origPeriod == 0 {
		return
	}
	useLastInfo(ch)
	if p.tick > 0 {
		if ch.info >= 0xE0 {
			return
		}
		ch.period -= int16(ch.info) << 2
		if ch.period < 0 {
			ch.period = 0
		}
	} else {
		if ch.info <= 0xE0 {
			return
		}
		if ch.info <= 0xF0 {
			ch.period -= int16(ch.info & 0x0F)
		} else {
			ch.period -= int16(ch.info&0x0F) << 2
		}
		if ch.period < 0 {
			ch.period = 0
		}
	}
	ch.origPeriod = ch.period
	p.setPeriod(ch)
}

// portaDown handles Exx, the same way as portaUp.
func (p *Player) portaDown(ch *channel) {
	if ch.origPeriod == 0 {
		return
	}
	useLastInfo(ch)
	if p.tick > 0 {
		if ch.info >= 0xE0 {
			return
		}
		ch.period += int16(ch.info) << 2
	} else {
		if ch.info <= 0xE0 {
			return
		}
		if ch.info <= 0xF0 {
			ch.period += int16(ch.info & 0x0F)
		} else {
			ch.period += int16(ch.info&0x0F) << 2
		}
	}
	if uint16(ch.period) > maxPeriod {
		ch.period = maxPeriod
	}
	ch.origPeriod = ch.period
	p.setPeriod(ch)
}

// tonePorta handles Gxx and Lxy's portamento toward the last note's period.
func (p *Player) tonePorta(ch *channel) {
	var speed uint8
	if p.slideType == slideTonePorta {
		speed = ch.lastPorta
	} else {
		if ch.origPeriod == 0 {
			if ch.target == 0 {
				return
			}
			ch.origPeriod = ch.target
			ch.period = ch.target
		}
		if ch.info == 0 {
			ch.info = ch.lastPorta
		} else {
			ch.lastPorta = ch.info
		}
		speed = ch.info
	}
	if ch.origPeriod == ch.target {
		return
	}
	if ch.origPeriod < ch.target {
		ch.origPeriod += int16(speed) << 2
		if uint16(ch.origPeriod) > uint16(ch.target) {
			ch.origPeriod = ch.target
		}
	} else {
		ch.origPeriod -= int16(speed) << 2
		if ch.origPeriod < ch.target {
			ch.origPeriod = ch.target
		}
	}
	if ch.glissando {
		ch.period = int16(p.roundPeriod(ch, uint16(ch.origPeriod)))
	} else {
		ch.period = ch.origPeriod
	}
	p.setPeriod(ch)
}

// roundPeriod rounds a period to the nearest semitone for glissando. Like ST3, it never
// picks B.
func (p *Player) roundPeriod(ch *channel, period uint16) uint16 {
	v := uint32(period) * uint32(ch.c2spd)
	if v>>16 >= c2Freq {
		return period
	}
	v /= c2Freq

	var octave int8
	last := uint16(noteSpeeds[12]+noteSpeeds[11]) >> 1
	// ST3 loops forever when v is 0; stop once the octave can't change the result.
	for uint32(last) >= v && octave < 32 {
		octave++
		last >>= 1
	}

	var note int8
	best := int16(32767)
	for i := range int8(11) {
		n := noteSpeeds[i]
		if octave > 0 {
			n = int16(int32(n) >> octave)
		}
		n -= int16(v)
		if n < 0 {
			n = -n
		}
		if n < best {
			best = n
			note = i
		}
	}

	v = uint32(notePeriod(uint8(octave<<4)|uint8(note&0x0F))) * c2Freq
	if v>>16 >= uint32(ch.c2spd) {
		return period
	}
	return uint16(v / uint32(ch.c2spd))
}

// waveform returns the value of a vibrato or tremolo waveform (0–7) at pos, and the next
// position before the speed is added. Waveforms 4–7 don't restart at a new note.
func (p *Player) waveform(wave uint8, pos int16) (int32, int16) {
	if wave >= 4 {
		pos &= 0x7F
	} else if pos&0x80 != 0 {
		pos = 0
	}
	switch wave & 3 {
	case 1:
		return int32(vibratoRamp[pos>>1]), pos
	case 2:
		return int32(vibratoSquare[pos>>1]), pos
	case 3:
		return int32(vibratoSine[pos>>1]), pos + int16(p.random&0x1E)
	default:
		return int32(vibratoSine[pos>>1]), pos
	}
}

// vibratoInfo returns H and U's parameter: x or y of 0 reuses the last value.
func vibratoInfo(ch *channel) uint8 {
	if ch.info == 0 {
		ch.info = ch.lastVibrato
	}
	if ch.info&0xF0 == 0 {
		ch.info = ch.lastVibrato&0xF0 | ch.info&0x0F
	}
	ch.lastVibrato = ch.info
	return ch.info
}

// vibrato handles Hxy and Kxy's vibrato.
func (p *Player) vibrato(ch *channel) {
	var info uint8
	if p.slideType == slideVibrato {
		info = ch.lastVibrato
	} else {
		info = vibratoInfo(ch)
	}
	if ch.origPeriod == 0 {
		return
	}
	dat, pos := p.waveform((ch.waveforms&0x0E)>>1, ch.vibratoPos)
	shift := 5
	if p.oldVibrato {
		shift = 4
	}
	ch.period = ch.origPeriod + int16(dat*int32(info&0x0F))>>shift
	p.setPeriod(ch)
	ch.vibratoPos = (pos + int16(info>>4)<<1) & 126
}

// fineVibrato handles Uxy, a vibrato a quarter as deep.
func (p *Player) fineVibrato(ch *channel) {
	info := vibratoInfo(ch)
	if ch.origPeriod == 0 {
		return
	}
	dat, pos := p.waveform((ch.waveforms&0x0E)>>1, ch.vibratoPos)
	shift := 7
	if p.oldVibrato {
		shift = 6
	}
	ch.period = ch.origPeriod + int16(dat*int32(info&0x0F))>>shift
	p.setPeriod(ch)
	ch.vibratoPos = (pos + int16(info>>4)<<1) & 126
}

// tremolo handles Rxy. It shares its position with vibrato.
func (p *Player) tremolo(ch *channel) {
	useLastInfo(ch)
	if ch.info&0xF0 == 0 {
		ch.info = ch.lastInfo&0xF0 | ch.info&0x0F
	}
	ch.lastInfo = ch.info
	if ch.origVolume <= 0 {
		return
	}
	dat, pos := p.waveform(ch.waveforms>>5, ch.vibratoPos)
	v := int32(ch.origVolume) + int32(int8(dat*int32(ch.info&0x0F)>>7))
	ch.volume = int8(max(0, min(maxChanVolume, v)))
	p.setVolume(ch)
	ch.vibratoPos = (pos + int16(ch.info&0xF0)>>3) & 126
}

// tremor handles Ixy: x+1 ticks on, then y+1 ticks off.
func (p *Player) tremor(ch *channel) {
	useLastInfo(ch)
	if ch.tremorCount > 0 {
		ch.tremorCount--
		return
	}
	if ch.tremorOn {
		ch.tremorOn = false
		ch.volume = 0
		ch.tremorCount = ch.info & 0x0F
	} else {
		ch.tremorOn = true
		ch.volume = ch.origVolume
		ch.tremorCount = ch.info >> 4
	}
	p.setVolume(ch)
}

// arpeggio handles Jxy, cycling the last note, x semitones up, and y semitones up.
func (p *Player) arpeggio(ch *channel) {
	useLastInfo(ch)
	var add int8
	switch p.tick % 3 {
	case 1:
		add = int8(ch.info >> 4)
	case 2:
		add = int8(ch.info & 0x0F)
	}
	octave := int8(ch.lastNote & 0xF0)
	note := int8(ch.lastNote&0x0F) + add
	for note >= 12 {
		note -= 12
		octave += 16
	}
	ch.period = int16(p.scaleC2Spd(ch, notePeriod(uint8(octave|note))))
	p.setPeriod(ch)
}

// retrigger handles Qxy: restart the sample every y ticks, changing the volume by x.
func (p *Player) retrigger(ch *channel) {
	useLastInfo(ch)
	x := ch.info >> 4
	if ch.info&0x0F == 0 || ch.info&0x0F > ch.retrigCount {
		ch.retrigCount++
		return
	}
	ch.retrigCount = 0
	// ST3 restarts from the start of the sample, not the offset. A sample that has ended
	// stays silent.
	if ch.voice.Playing() {
		p.startSample(ch, 0)
	}
	if mul := retrigVolumes[x+16]; mul != 0 {
		ch.volume = int8(int16(ch.volume) * int16(mul) >> 4)
	} else {
		ch.volume += retrigVolumes[x]
	}
	ch.volume = max(0, min(maxChanVolume, ch.volume))
	p.setVolume(ch)
	ch.retrigCount++
}
