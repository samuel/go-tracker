package it

const (
	macroSize = 32
	// The macros start with 9 for MIDI events, which don't make a sound here. Then come the 16 that SFx
	// selects for Z00 to Z7F, and the ones for Z80 to ZFF.
	macroParametric = 9
	macroFixed      = macroParametric + 16
	numMacros       = macroFixed + 128
)

// Macros is the MIDI configuration: the text of each macro in 32 bytes. Zxx uses it to set the filter.
type Macros [numMacros * macroSize]byte

// defaultMacros is Impulse Tracker's configuration: Z00 to Z7F set the cutoff, and Z80 to Z8F the resonance.
var defaultMacros = func() (m Macros) {
	copy(m[macroParametric*macroSize:], "F0F000z")
	for i := range 16 {
		const digits = "0123456789ABCDEF"
		copy(m[(macroFixed+i)*macroSize:], "F0F001"+string(digits[i>>1])+string(digits[i&1<<3]))
	}
	return m
}()

// The filter's cutoff goes up to maxCutoff, and the envelope up to maxFilterEnvelope. At both maximums the
// filter is off, unless it has a resonance.
const (
	maxCutoff         = 127
	maxFilterEnvelope = 255
)

// midiState interprets the MIDI data that the macros send. F0 F0 00 x sets the cutoff and F0 F0 01 x the
// resonance of the channel. Everything else is ignored, except for messages that reset the filters.
type midiState struct {
	headers   int // F0 bytes read, then 3 after the parameter number
	resonance bool
	status    uint8 // the last status byte
}

// sendMIDI interprets a byte for channel ch. The playing note s can be nil.
func (p *Player) sendMIDI(ch *channel, s *slot, data uint8) {
	st := &p.midi
	if data >= 0x80 && data < 0xF0 {
		if data == st.status {
			return
		}
		st.status = data
	}
	switch {
	case st.headers < 2:
		if data == 0xF0 {
			st.headers++
			return
		}
		// Start, stop, and reset.
		if data == 0xFA || data == 0xFC || data == 0xFF {
			p.resetFilters()
		}
		st.headers = 0
	case st.headers == 2:
		st.headers = 0
		if data < 2 {
			st.resonance = data == 1
			st.headers = 3
		}
	default:
		st.headers = 0
		if data > 0x7F {
			return
		}
		if st.resonance {
			ch.resonance = data
		} else {
			ch.cutoff = data
		}
		if s != nil {
			s.flags |= slotUpdateMix
		}
	}
}

// resetFilters turns the filter of each channel off for the next notes.
func (p *Player) resetFilters() {
	for _, ch := range p.channels {
		ch.cutoff, ch.resonance = maxCutoff, 0
	}
}

func (p *Player) setCutoff(ch *channel, s *slot, value uint8) {
	for _, data := range [...]uint8{0xF0, 0xF0, 0, value} {
		p.sendMIDI(ch, s, data)
	}
}

func (p *Player) setResonance(ch *channel, s *slot, value uint8) {
	for _, data := range [...]uint8{0xF0, 0xF0, 1, value} {
		p.sendMIDI(ch, s, data)
	}
}

// runMacro sends the data of a macro: hexadecimal numbers, and letters for values of the channel ch and its
// note s, which can be nil.
func (p *Player) runMacro(ch *channel, s *slot, macro int) {
	var value uint8
	digits := 0
	flush := func() {
		if digits > 0 {
			p.sendMIDI(ch, s, value)
		}
		value, digits = 0, 0
	}
	digit := func(d uint8) {
		value = value<<4 | d
		digits++
		if digits == 2 {
			flush()
		}
	}
	for _, c := range p.module.Macros[macro*macroSize:] {
		switch {
		case c == 0:
			flush()
			return
		case c == ' ':
			// A space ends a number but keeps its digits for the next one.
			if digits > 0 {
				p.sendMIDI(ch, s, value)
			}
		case c >= '0' && c <= '9':
			digit(c - '0')
		case c >= 'A' && c <= 'F':
			digit(c - 'A' + 10)
		case c == 'c':
			// The MIDI channel minus 1. Instruments that play samples have channel 0.
			if s != nil {
				digit(0xFF)
			}
		case c >= 'a' && c <= 'z':
			flush()
			if v, ok := p.macroValue(ch, s, c); ok {
				p.sendMIDI(ch, s, v)
			}
		}
	}
}

// macroValue returns the value of a letter in a macro.
func (p *Player) macroValue(ch *channel, s *slot, letter byte) (uint8, bool) {
	switch letter {
	case 'z':
		return ch.param, true
	case 'o':
		return ch.lastOffset, true
	}
	if s == nil {
		return 0, false
	}
	// volume limits a volume of 0 to 128 to 1 to 127.
	volume := func(v uint8) uint8 {
		if s.flags&slotMuted != 0 {
			return 0
		}
		if v >= 128 {
			return v - 1
		}
		return max(v, 1)
	}
	switch letter {
	case 'n':
		return s.note, true
	case 'm':
		// Impulse Tracker keeps the loop direction in the same place as the MIDI note.
		if p.loopsBackward(s) {
			return 1, true
		}
		return 0, true
	case 'v':
		v := uint16(int(s.volumeSet) * int(p.globalVolume) * int(s.channelVolume) >> 4)
		return volume(uint8(int(v) * int(s.sampleVolume) >> 15)), true
	case 'u':
		return volume(s.finalVolume128()), true
	case 'h':
		return s.host & 0x7F, true
	case 'x':
		v := s.pan * 2
		if v >= 128 {
			v--
		}
		if v >= 128 {
			v = 64
		}
		return v, true
	case 'p':
		return 0, true
	case 'b':
		return s.filterEnvelope, true
	case 'a':
		return s.resonance, true
	}
	return 0, false
}
