package mod

/*
TODO:
- test pattern break and jump to pattern on same row
- ProTracker compatible sample offset verification (it's close) - ptoffest.mod
- "nemesis.mod" plays very out of tune (maybe fixed>)
- does volume of channel get set everytime instrument is switched (e.g. when "next instrument" is delayed?)
*/

import (
	"fmt"
	"log"
	"math"

	"github.com/samuel/go-dsp/dsp"
)

const (
	// clock / 856 [C-2 period * 2] = sampling rate
	// clockPAL     = 7093789.2 // Hz ~ 8287 sample rate
	// clockNTSC    = 7159090.5 // Hz ~ 8363 sample rate (impulse tracker)
	middleC      = 428
	panningRange = 256
	defaultPan   = panningRange // / 2
)

const (
	DefaultSpeed         = 6
	DefaultBPM           = 125
	DefaultModSamplerate = PALSampleRate
	NTSCSampleRate       = 8363
	PALSampleRate        = 8287
)

// var semitone = math.Pow(2.0, 1.0/12.0)

type channel struct {
	player  *Player
	volume  int
	panning int
	period  int
	// origPeriod stores the period of the current note before arpeggio is applied
	origPeriod        int
	arpeggioCounter   int
	arpeggioPeriodOne int
	arpeggioPeriodTwo int
	instrumentIndex   int
	instrument        *Instrument
	nextInstrument    *Instrument
	sampleDelta       float64
	sampleOffset      float64
	sampleEnd         float64
	playing           bool
	// lastLeft          float32
	// lastRight         float32
	noteDelayTicks int
	delayedNote    Note

	// Effects

	slideToPeriod    int
	slideBy          int
	slide            int
	volumeSlide      int
	vibratoAmplitude float64
	vibratoPhase     float64
	vibratoRate      float64
	tremoloAmplitude float64
	tremoloPhase     float64
	tremoloRate      float64
	// retriggerNote if not zero then retriggers the note every retriggerNote ticks
	retriggerNote    int
	prevSampleOffset float64
	ptSampleOffset   float64
	finetune         int
}

type LoggerFunc func(string, ...interface{})

type Player struct {
	mod               *Mod
	outputSampleRate  int
	bpm               int
	speed             int
	patternIndex      int
	pattern           [][]Note
	pos               int
	row               int
	tick              int
	samplesPerTick    int
	samplesToNextTick int
	// periodToSampleDelta float64
	patternBreak  int
	channels      []*channel
	delayPattern  int // Effect 14.14 - delay this many rows but still allow notes to ringout
	delayed       bool
	patternJump   int
	interpolation Interpolation
	logf          LoggerFunc
	// ptCompatibility if true attempts to be compatible with ProTracker 1/2
	ptCompatibility    bool
	loopStart          []int
	loopCount          []int
	amigaFilterEnabled bool
}

func NewPlayer(mod *Mod, outputSampleRate int, interpolation Interpolation) (*Player, error) {
	player := &Player{
		mod:              mod,
		outputSampleRate: outputSampleRate,
		patternIndex:     -1,
		patternJump:      -1,
		pos:              -1,
		pattern:          nil,
		row:              63,
		tick:             9999999999,
		interpolation:    interpolation,
		logf:             func(string, ...interface{}) {},
		ptCompatibility:  true,
		loopStart:        make([]int, len(mod.PatternTable)),
		loopCount:        make([]int, len(mod.PatternTable)),
	}
	if err := player.SetSpeed(DefaultSpeed); err != nil {
		return nil, err
	}
	if err := player.SetBPM(DefaultBPM); err != nil {
		return nil, err
	}
	player.samplesToNextTick = player.samplesPerTick
	for i := 0; i < mod.ChannelCount; i++ {
		player.channels = append(player.channels, &channel{
			player:  player,
			panning: defaultPan,
		})
	}
	if mod.ChannelCount >= 1 {
		player.channels[0].panning = -defaultPan
	}
	if mod.ChannelCount >= 4 {
		player.channels[3].panning = -defaultPan
	}
	if mod.ChannelCount >= 6 {
		player.channels[4].panning = -defaultPan
	}
	if mod.ChannelCount >= 8 {
		player.channels[7].panning = -defaultPan
	}
	return player, nil // player.Tick()
}

func (player *Player) periodToSampleDelta(inst *Instrument, period int, finetune int) float64 {
	if period == 0 {
		return 0
	}
	sr := DefaultModSamplerate
	if inst != nil {
		sr = inst.SampleRate(finetune)
	}
	return (float64(sr) * float64(middleC) / float64(player.outputSampleRate)) / float64(period)
}

func (player *Player) Seek(pattern, row int) {
	if row >= 64 {
		row = 63
	}
	player.patternIndex = pattern
	player.row = row
	if player.patternIndex < len(player.mod.PatternTable) {
		player.pattern = player.mod.Patterns[player.mod.PatternTable[player.patternIndex]]
	}
}

func (player *Player) SetLogger(fn LoggerFunc) {
	player.logf = fn
}

func (player *Player) tickEffects() error {
	for _, ch := range player.channels {
		if ch.arpeggioPeriodOne != 0 || ch.arpeggioPeriodTwo != 0 {
			ch.arpeggioCounter++
			switch ch.arpeggioCounter % 3 {
			case 0:
				ch.period = ch.origPeriod
			case 1:
				ch.period = ch.arpeggioPeriodOne
			case 2:
				ch.period = ch.arpeggioPeriodTwo
			}
			ch.sampleDelta = player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
		}
		if ch.volumeSlide != 0 {
			ch.volume += ch.volumeSlide
			if ch.volume > 64 {
				ch.volume = 64
			} else if ch.volume < 0 {
				ch.volume = 0
			}
		}
		if ch.slide != 0 {
			ch.period += ch.slide
			if ch.period > 856 {
				ch.period = 856
			}
			if ch.period < 113 {
				ch.period = 113
			}
			ch.sampleDelta = player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
		}
		if ch.slideBy != 0 && ch.slideToPeriod != 0 {
			if ch.slideToPeriod > ch.period {
				ch.period += ch.slideBy
				if ch.period > ch.slideToPeriod {
					ch.period = ch.slideToPeriod
				}
			} else if ch.slideToPeriod < ch.period {
				ch.period -= ch.slideBy
				if ch.period <= ch.slideToPeriod {
					ch.period = ch.slideToPeriod
				}
			}
			ch.sampleDelta = player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
		}
		if ch.retriggerNote != 0 && player.tick%ch.retriggerNote == 0 {
			// TODO: is this enough?
			ch.sampleOffset = 0
			ch.playing = true
		}
	}
	return nil
}

func (player *Player) SetSpeed(tpr int) error {
	if tpr == 0 {
		tpr = 1
	}
	player.speed = tpr
	return nil
}

func (player *Player) SetBPM(bpm int) error {
	player.bpm = bpm
	player.samplesPerTick = player.outputSampleRate * 60 / (24 * bpm)
	return nil
}

func (player *Player) Tick() error {
	player.tick++
	if player.tick < player.speed {
		for _, ch := range player.channels {
			if ch.noteDelayTicks == player.tick {
				player.playNote(ch, ch.delayedNote)
				ch.noteDelayTicks = 0
			}
		}
		if err := player.tickEffects(); err != nil {
			return err
		}
	} else {
		player.tick = 0

		if player.delayPattern > 0 {
			player.delayPattern--
			player.delayed = true
			player.patternBreak = 0
			return nil
		}
		player.delayed = false

		if player.patternJump >= 0 {
			player.patternIndex = player.patternJump
			player.row = player.patternBreak
			player.patternBreak = 0
			player.patternJump = -1
			if player.patternIndex >= len(player.mod.PatternTable) {
				return ErrEndOfSong
			}
			player.pattern = player.mod.Patterns[player.mod.PatternTable[player.patternIndex]]
		} else {
			player.row++
			if player.row >= 64 {
				player.row = player.patternBreak
				player.patternBreak = 0
				player.patternIndex++
				player.pos++
				if player.patternIndex >= len(player.mod.PatternTable) {
					return ErrEndOfSong
				}
				player.pattern = player.mod.Patterns[player.mod.PatternTable[player.patternIndex]]
			}
		}
		player.logf("%2d %2d", player.patternIndex, player.row)

		for chI, note := range player.pattern[player.row] {
			player.logf(" | %s", note)

			ch := player.channels[chI]

			// NoteDelay-NextRow.mod -- TODO: this isn't right.. likely the "continues where the previous note left off playing"
			// In ProTracker, a note delay greater than the current speed will cause the delayed note to be played on
			// the first tick of the next row if there is no new note on the next row (even if that new note is also
			// delayed). However, the note is not restarted but rather continues where a previous note left off
			// playing (like an instant portamento).
			if ch.noteDelayTicks != 0 { // && note.period == 0 {
				// player.playNote(ch, ch.delayedNote)

				if ch.delayedNote.Instrument != 0 {
					ch.ptSampleOffset = 0
					if ch.delayedNote.Period == 0 && ch.playing {
						ch.nextInstrument = player.mod.Instruments[ch.delayedNote.Instrument-1]
						ch.volume = ch.nextInstrument.Volume
					} else {
						ch.instrumentIndex = ch.delayedNote.Instrument - 1
						ch.setInstrument(player.mod.Instruments[ch.delayedNote.Instrument-1])
						ch.playing = true
					}
				}
				ch.noteDelayTicks = 0
			}

			if note.EffectCmd != fxExtendedEffects || note.EffectData&0xf0 != 0xD0 {
				player.playNote(ch, note)
			}

			ch.noteDelayTicks = 0

			if note.Period != 0 && note.EffectCmd != fxTonePortamento {
				ch.period = note.Period
				ch.origPeriod = note.Period
				ch.sampleDelta = player.periodToSampleDelta(ch.instrument, note.Period, ch.finetune)
				if player.ptCompatibility {
					ch.sampleOffset = ch.ptSampleOffset // TODO: is this right?
				} else {
					ch.sampleOffset = 0
				}
				if ch.instrument != nil {
					ch.sampleEnd = float64(ch.instrument.Length)
				}
			}

			switch note.EffectCmd {
			default:
				log.Printf("Unhandled effect %d", note.EffectCmd)
			case fxNoneOrArpeggio:
				// If a note as an effect number of 0, it is only an arpeggio if there is at
				// least one non-zero argument.  When there is at least one  valid argument,
				// this effect means to  play the note specified,  then the note+xxxx  half-
				// steps, then the  note+yyyy half-steps,  and then return  to the  original
				// note.  These changes are evenly spaced  within the time for a line  to be
				// played at the current speed.
				//
				// This effect is usually  used to simulate chords  (where a major chord  is
				// the note+4 half  steps and the  note+7 half-steps).   This does not  work
				// very well on  most samples.   This can also  be used  to produce a  heavy
				// vibrato.  Here is an example of this effect:
				//
				// Note C-3, xxxx=4, yyyy=7
				//
				// this will attempt to produce a C-major chord.  At the beginning of a line
				// the C-3 note is played, then at 1/3 of the way through  the line the note
				// is retriggered at E-3, 2/3 of  the way through it is retriggered  at G-3,
				// and at the beginning of the  next line (if there  are no new notes  to be
				// played on the channel), it is retriggered at C-3 again.
				//
				// This presents a minor problem for timing, since you have to keep track of
				// the arpeggio during the course of playing  a line.  What you could  do is
				// use a  timer differently,  or set  up  another timer  that  independently
				// tracks the timing of the arpeggio.
				//
				// NOTE:
				// There is a little error in the above information. So here's how you
				// should implement Arpeggio on the PC:
				// - at tick nr 0 (the tick the effect is encountered whilst updating the
				//   note info ( = whilst playing another line)): set a counter to 0, and
				//   keep the values xxxx & yyyy handy.
				//   => play the actual note.
				// - at tick nr 1 (the first tick that occurs after updating a line:
				//   STILL PLAY THE ACTUAL NOTE - AND THEN update ( increment) the counter.
				// - the following ticks:
				//
				//        if (counter mod 3) = 0 then play actual note
				//        if (counter mod 3) = 1 then play actual note + xxxx
				//        if (counter mod 3) = 2 then play actual note + yyyy
				//        increment counter
				//        end of effect.
				//
				// GOT IT?
				// As far as I know, PC-players don't care about the "timing problem"
				// mentioned above.
				if note.EffectData != 0 {
					ch.arpeggioCounter = 0
					n := player.wrapNote(noteForPeriod(ch.origPeriod))
					p1 := player.wrapNote(n + (note.EffectData >> 4))
					p2 := player.wrapNote(n + (note.EffectData & 0xf))
					ch.arpeggioPeriodOne = notePeriods[p1]
					ch.arpeggioPeriodTwo = notePeriods[p2]
				} else {
					ch.arpeggioPeriodOne = 0
					ch.arpeggioPeriodTwo = 0
				}
			case fxSlideUp: // Portamento Up
				// This effect will  slide up  the frequency  (decrease the  period) of  the
				// sample being played on the channel by xxxxyyyy notes for every  tick that
				// occurs during the line.   You usually cannot  slide past note B-3  unless
				// you have implemented octave 4 (NON-STANDARD!).  The number of  ticks that
				// occur per line is set with effect  $F, the set speed command.   Since the
				// slide rate depends on  the speed, be careful  if you set are  composing a
				// MOD when you change the speed.  An example of this effect is:
				//
				// Note C-3, xxxxyyyy = 2, playing at speed 3.
				//
				// At the beginning of the line the sample is started at period C-3.  At the
				// first tick, the period is decremented by 2 (the frequency  is increased).
				// At the  second tick,  the period  is  again decremented  by  2.   At  the
				// beginning of the next line, if there is  not a new note to be  played the
				// period is again decremented by 2.
				ch.slide = -int(note.EffectData)
			case fxSlideDown: // Portamento Down
				// This effect will slide  down the frequency (increase  the period) of  the
				// sample being played on the channel by xxxxyyyy tones for every  tick that
				// occurs during the line.  You  usually cannot slide below note  C-1 unless
				// you have implemented octave 0 (NON-STANDARD!).  The number of  ticks that
				// occur per line is set with effect  $F, the set speed command.   Since the
				// slide rate depends on  the speed, be careful  if you set are  composing a
				// MOD when you change the speed.  An example of this effect is:
				//
				// Note C-3, xxxxyyyy = 2, playing at speed 3.
				//
				// At the beginning of the line the sample is started at period C-3.  At the
				// first tick, the period is incremented by 2 (the frequency  is decreased).
				// At the  second tick,  the period  is  again incremented  by  2.   At  the
				// beginning of the next line, if there is  not a new note to be  played the
				// period is again incremented by 2.
				ch.slide = int(note.EffectData)
			case fxTonePortamento: // Slide to note/period
				// This effect will slide  a note being played  on a channel to  a specified
				// note.  The parameter xxxxyyyy will states the speed at which a slide will
				// occur.  For each tick that  occurs during the line, the  period currently
				// being played is altered by the number of notes specified.  The  number of
				// ticks that occur per line is  set with effect $F, the set  speed command.
				// Since the slide  rate depends on  the speed,  be careful  if you set  are
				// composing a MOD when you change the speed.  An example of this effect is:

				// Slide to note C-2, xxxxyyyy = 2, playing at speed 3.

				// At the beginning  of the  line the current  frequency for  the sample  is
				// altered to  be 2  notes closer  to  C-2.   At the  first  tick, the  same
				// alteration occurs, changing the period to form a note even closer to C-2.
				// The same occurs for  each tick after that.   This effect continues  until
				// another effect is started or the specified frequency is reached.

				// If a slide rate is not  specified (xxxxyyyy is zero) then the  last slide
				// rate used on the channel is used again.
				if note.Period != 0 {
					ch.slideToPeriod = note.Period
				}
				if note.EffectData != 0 {
					ch.slideBy = note.EffectData
				}
			case fxVibrato:
				// Vibrato means to "oscillate the sample pitch using a  particular waveform
				// with amplitude yyyy notes, such that (xxxx * speed)/64  full oscillations
				// occur in the line".  The waveform to use in vibrating is set using effect
				// E4 (see  below). By  placing vibrato  effects on  consecutive lines,  the
				// vibrato effect can be sustained for  any length of time.  If  either xxxx
				// or yyyy are 0,  then values from  the most recent  prior vibrato will  be
				// used.
				//
				// An example is: Note C-3, with xxxx=8 and yyyy=1 when speed=6.   This will
				// play tones  around  C-3,  vibrating through  D-3  and  B-2 to  C-3  again
				// (amplitude - yyyy - is 1), with (8*6)/64 = 3/4 of a  full oscillation per
				// line.  Please see effect E4 for the waveform to use for vibrating.

				// speed
				amp := note.EffectData & 0xf
				if amp != 0 {
					ch.vibratoAmplitude = math.Pow(2.0, float64(amp)/6.0/12.0)
				}

				// depth
				cyclesPerRow := note.EffectData >> 4 // (cycles * ticks)/64 cycles per row
				if cyclesPerRow != 0 {
					ch.vibratoRate = float64(cyclesPerRow) / (float64(player.samplesPerTick*player.speed) * math.Pi * 2.0)
				}

				// ch.vibratoPhase = 0.0 // TODO: resetting this depends on the vibrato settings
			case fxTonePortamentoVolumeSlide, // Continue effect 3:'Slide to note', but also do Volume slide
				fxVibratoVolumeslide, // Continue effect 4:'Vibrato', but also do Volume slide
				fxVolumeSlide:

				// This effect  will change  the volume  of all  samples being  played on  a
				// channel.  The values xxxx or yyyy specify the speed of the volume change.
				// If xxxx is nonzero  the volume is increased,  and if yyyy is  nonzero the
				// volume is decreased.   It is illegal for  both xxxx and  yyyy to be  non-
				// zero.  You cannot slide past 64 or below 0.
				//
				// As an example, take  the yyyy to  be set to  3.  This  means that at  the
				// beginning of the line, the current volume of the channel is  decreased by
				// 3.  The volume is decreased  by 3 again for  every tick on this  line and
				// the lines  following (until  there is  a new  effect).   Once again,  the
				// volume cannot slide down below 0.
				//
				// NOTE:
				// When performing a vol. slide, you have to start decreasing the volume
				// at the tick that follows the line that was just played.
				// Same remark for the portamento effects ($1, $2, $3 and $5)

				if up := note.EffectData >> 4; up > 0 {
					ch.volumeSlide = up
				} else if down := note.EffectData & 0xf; down > 0 {
					ch.volumeSlide = -down
				} else {
					ch.volumeSlide = 0
				}
			case fxTremolo:
				// Temolo means to "oscillate the sample volume using a  particular waveform
				// with   amplitude   yyyy*(speed-1),   such   that   (xxxx*speed)/64   full
				// oscillations occur in the line".  The waveform to use to oscillate is set
				// using the  effect  E7  (see  below).    By  placing  tremolo  effects  on
				// consecutive lines, the tremolo effect can be sustained for any  length of
				// time.  If either  xxxx or yyyy are  0, then values  from the most  recent
				// prior tremolo will be used.
				//
				// The usage of this effect is similar to that of effect 4:Vibrato.

				// depth
				amp := note.EffectData & 0xf
				if amp != 0 {
					ch.tremoloAmplitude = float64(amp) / 16.0
				}

				// speed
				cyclesPerRow := note.EffectData >> 4 // (cycles * ticks)/64 cycles per row
				if cyclesPerRow != 0 {
					ch.tremoloRate = float64(cyclesPerRow) / (float64(player.samplesPerTick*player.speed) * math.Pi * 2.0)
				}
			case fxSetPanningPosition:
				// Command 8: Set FINE Panning.
				// Even if the AMIGA PROTracker does not support it, this effect is used
				// by modern MOD's and supported by nearly all modern PC MOD player rou-
				// tines. Here it is:
				//
				// xxxxyyyy = panning position. (0=Most left, 255=most right.)
				ch.panning = (int(note.EffectData) * 2) - panningRange
			case fxSetSampleOffset: // Play sample at offset
				// This effect allows you to start a sample from a specified position rather
				// than the normal beginning position. If value is zero then use value from
				// previous instance of this effect	(or maybe ignore it?)
				// TODO: is this correct for handling 0? Or shoudl it also just be the last value used even if there's an instrument?
				if note.EffectData != 0 {
					ch.prevSampleOffset = float64(int(note.EffectData<<8) * player.mod.Upsampling)
				}
				ch.ptSampleOffset = ch.prevSampleOffset
				ch.sampleOffset = ch.prevSampleOffset
			case fxPositionJump:
				// This effect xxxxyyyy parameter specifies a position in the  pattern table
				// that playback should jump  to after this line.   Legal values are  in the
				// range of the number of patters that  are supposed to be in the  song (see
				// section 2.3).  Values outside this range should be ignored.
				pattern := int(note.EffectData)
				if pattern <= 127 {
					// TODO: What to do if value is past end of patterns? For now this will just stop playback.
					player.patternJump = pattern
					player.patternBreak = 0
					player.row = 0
				}
			case fxSetVolume: // Set volume
				// Effect C will set the volume on a channel to the setting specified by the
				// xxxxyyyy value.  Legal volumes are in the  range of 0 to 64.   An attempt
				// to set the volume to a higher value than 64 will just set it to 64.
				//
				// I don't think we really need an example for this effect.
				ch.volume = note.EffectData
			case fxPatternBreak: // Pattern break
				// This effect is equivalent to a  position jump to the next pattern  in the
				// pattern table, with the arguments xxxx*10+yyyy specifying the line within
				// that pattern to start playing at.  Note that this is NOT xxxx*16+yyyy.
				player.patternBreak = (note.EffectData>>4)*10 + note.EffectData&0xf
				player.row = 64
			case fxExtendedEffects:
				switch note.EffectData >> 4 {
				default:
					log.Printf("Unhandled extended effect %X", note.EffectData>>4)
				case 0: // Ignore: Set filter on/off
					// This sets a hardware sound filter to ON (if yyyy is 0) or OFF (if xxxx is
					// nonzero).  If your sound device  has built-in filters, you  should ignore
					// this effect command.  This effect is primarily used on Amiga 500 and 2000
					// computers to dick around with the hardware filter.
					player.amigaFilterEnabled = note.EffectData == 0
				case 1: // Fine slide up
					// This effect functions just  like effect 1, except  that the frequency  of
					// the sample is only modified once.   At the beginning of a  line, whatever
					// frequency is being  played on  a channel  is incremented  by yyyy  notes.
					// This effect does NOT continue on  the lines following.  You  cannot slide
					// the frequency above the  note B-3 (unless you  implement octave 4 :  NON-
					// STANDARD!).
					//
					// An example here would be effect  E, xxxx=1 (the extended  effect number),
					// yyyy=3.  This  would slide the  current frequency up  three notes at  the
					// beginning of the line.
					ch.period -= note.EffectData & 0xf
					if ch.period < 113 {
						ch.period = 113
					}
					ch.origPeriod = ch.period
				case 2: // Fine slide down
					// This effect functions just  like effect 2, except  that the frequency  of
					// the sample is only modified once.   At the beginning of a  line, whatever
					// frequency is being  played on  a channel  is decremented  by yyyy  notes.
					// This effect does NOT continue on  the lines following.  You  cannot slide
					// the frequency below the  note C-1 (unless you  implement octave 0 :  NON-
					// STANDARD!).
					//
					// An example here would be effect  E, xxxx=1 (the extended  effect number),
					// yyyy=2.  This  would slide the  current frequency down  two notes at  the
					// beginning of the line.
					ch.period += note.EffectData & 0xf
					if ch.period > 856 {
						ch.period = 856
					}
					ch.origPeriod = ch.period
				case 3: // Set glissando on/off
					// The argument yyyy to this  effect specifies whether the  glissando effect
					// is ON (yyyy  is 1) or  OFF (yyyy is  0).   If glissando  is on, then  the
					// 'Slide to note' will  slide a half note  at a time.   Otherwise, it  will
					// perform the default smooth slide.

					// TODO
					log.Print("Set glissando on/off extended effect not implemented")
				case 4: // Set vibrato waveform
					// The following values of x select its corresponding vibrato function
					// x=0 : Set sine wave  (default)
					// x=1 : Set Ramp Down  |\|\|\     _   _
					// x=2 : Set Squarewave         |_| |_| |_
					// x=3 : Set Random     (anywhere)
					// x=4 : don't retrig Sine waveform
					// x=5 : don't retrig RampDown waveform
					// x=6 : don't retrig Squarewave waveform
					// x=7 : don't retrig random waveform
					log.Print("Set vibrato waveform not implemented")
				case 5: // Set finetune
					finetune := int(note.EffectData & 0xf)
					if finetune > 7 {
						finetune -= 16
					}
					ch.finetune = finetune
					if ch.instrument != nil {
						ch.sampleDelta = player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
					}
				case 6: // Pattern Loop
					n := note.EffectData & 0xf
					if n == 0 {
						player.loopStart[player.patternIndex] = player.row
					} else {
						if player.loopCount[player.patternIndex] == 0 {
							player.loopCount[player.patternIndex] = n
						} else {
							player.loopCount[player.patternIndex]--
						}
						if player.loopCount[player.patternIndex] != 0 {
							// TODO: delay setting row until end of current row
							player.row = player.loopStart[player.patternIndex] - 1
						}
					}
				case 7: // Set Tremolo WaveForm
					log.Print("Set Tremolo WaveForm not implemented")
				case 8: // Set panning
					nib := int(note.EffectData & 0xf)
					var p int
					if nib <= 8 {
						p = nib << 4
					} else {
						p = nib * 17
					}
					ch.panning = (p * 2) - panningRange
				case 0x9: // Retrigger Note
					// This effect retriggers (plays) the current note every x ticks.
					ch.retriggerNote = int(note.EffectData & 0xf)
				case 0xA: // Fine volume slide up
					ch.volume += note.EffectData & 0xf
					if ch.volume > 64 {
						ch.volume = 64
					}
				case 0xB: // Fine volume side down
					ch.volume -= note.EffectData & 0xf
					if ch.volume < 0 {
						ch.volume = 0
					}
				case 0xD: // Delay sample
					// This effect delays the start of  a sample until tick yyyy in  the current
					// line.  For example,  if note C-2 is  played, with effect ED  and argument
					// yyyy=3 when the speed is 6.   The note C-2  will be triggered at  the 3rd
					// tick after the start of the line.  The purpose of this effect is to delay
					// the start of a sample for a VERY short amount of time.

					// Don't skip this even if the number if tickets is greater than the speed just in
					// case another channel has an affect to change the speed.
					ch.noteDelayTicks = note.EffectData & 0xf
					ch.delayedNote = note
				case 0xE: // Delay pattern
					player.delayPattern = note.EffectData & 0xf
				}
			case fxSetSpeed:
				if note.EffectData < 32 {
					if err := player.SetSpeed(note.EffectData); err != nil {
						return err
					}
				} else {
					if err := player.SetBPM(note.EffectData); err != nil {
						return err
					}
				}
			}
		}
		player.logf("\n")
	}
	return nil
}

func (player *Player) Process(samplesOut [][]float32) (int, error) {
	if len(samplesOut) != 2 {
		return 0, fmt.Errorf("gomod: expected 2 output buffer, got %d", len(samplesOut))
	}
	if player.patternIndex >= len(player.mod.PatternTable) {
		return 0, ErrEndOfSong
	}
	for s := range samplesOut[0] {
		if player.samplesToNextTick <= 0 {
			player.samplesToNextTick = player.samplesPerTick

			if err := player.Tick(); err != nil {
				return s, err
			}

			// fmt.Printf("%2d %2d %2d %2d %2d %2d %3d %2d %2d %2d",
			// 	player.pos, player.patternIndex+1, player.row, len(player.pattern), player.tick, player.speed, player.bpm, 64 /*player.volume*/, 0 /*player.loop_count*/, 0 /*player.sequence*/)
			// for _, ch := range player.channels {
			// 	fmt.Printf(" | %8d %8d %5d %3d %3d %2d %2d %3d",
			// 		ch.period, int(ch.sampleOffset) /*ch.position*/, 0 /*ch.pitchbend*/, noteForPeriod(ch.period), ch.sampleIndex /*ch.instrument*/, ch.sampleIndex, ch.volume, (ch.panning+128)/4)
			// }
			// fmt.Println()
		}
		player.samplesToNextTick--

		var outLeft, outRight float32
		for _, ch := range player.channels {
			if ch.volume > 0 && ch.instrument != nil {
				// Interpolate from the sample/instrument

				var samp float32
				switch player.interpolation {
				case ZeroHold:
					off := int(ch.sampleOffset + 0.5)
					if off < len(ch.instrument.Sample) {
						samp = ch.instrument.Sample[off]
					}
				case Linear:
					samp = dsp.LinearF32(ch.instrument.Sample, float32(ch.sampleOffset))
					// low := math.Floor(ch.sampleOffset)
					// lowInt := int(low)
					// if lowInt < len(ch.sample.data) {
					// 	lowValue := ch.sample.data[lowInt]
					// 	highValue := lowValue
					// 	if i := lowInt + 1; i >= len(ch.sample.data) {
					// 		if ch.sample.repeatLength > 2 {
					// 			// Interpolate with sample at start of loop
					// 			highValue = ch.sample.data[ch.sample.repeatStart]
					// 		} else {
					// 			// Interpolate to 0 to avoid clicks
					// 			highValue = 0
					// 		}
					// 	} else {
					// 		highValue = ch.sample.data[i]
					// 	}
					// 	samp = lowValue + float32(ch.sampleOffset-low)*(highValue-lowValue)
					// }
				case Hermite: // 4-point, 3rd-order Hermite (x-form)
					samp = dsp.Hermite4p3oF32(ch.instrument.Sample, float32(ch.sampleOffset))
				case Optimal:
					samp = dsp.Optimal2x6p5oF32(ch.instrument.Sample, float32(ch.sampleOffset))
					// samp = dsp.Optimal2x4p4oF32(ch.sample.data, float32(ch.sampleOffset))
				}

				// Apply volume and panning

				vol := float32(ch.volume)
				if ch.tremoloAmplitude > 0 {
					ch.tremoloPhase += ch.tremoloRate
					if ch.tremoloPhase >= math.Pi*2 {
						ch.tremoloPhase -= math.Pi * 2
					}
					vol += vol * float32(ch.tremoloAmplitude*math.Sin(ch.tremoloPhase))
					if vol < 0 {
						vol = 0
					} else if vol > 64 {
						vol = 64
					}
				}

				samp = samp * vol / 64.0
				outLeft += samp * float32(2*panningRange-(ch.panning+panningRange)) / float32(2*panningRange)
				outRight += samp * float32(ch.panning+panningRange) / float32(2*panningRange)

				delta := ch.sampleDelta

				// Apply vibrato is on for the channel

				if ch.vibratoAmplitude > 0 {
					ch.vibratoPhase += ch.vibratoRate
					if ch.vibratoPhase >= math.Pi*2 {
						ch.vibratoPhase -= math.Pi * 2
					}
					delta += (delta*ch.vibratoAmplitude - delta) * math.Sin(ch.vibratoPhase)
				}

				// Move the sample offset forward and loop if enabled

				if ch.playing {
					ch.sampleOffset += delta
					if ch.sampleOffset >= ch.sampleEnd {
						if ch.instrument.RepeatLength > 2 {
							if ch.nextInstrument != nil {
								// TODO: verify this
								ch.setInstrument(ch.nextInstrument)
								// // ch.sampleIndex = TODO
								// ch.instrument = ch.nextInstrument
								// // ch.sampleDelta = player.periodToSampleDelta / float64(ch.period) // +ch.instrument.Finetune)
								// ch.sampleDelta = player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
								// ch.sampleOffset = 0.0
								// ch.sampleEnd = float64(ch.instrument.Length)
								// TODO: set volume?
							} else {
								ch.sampleOffset = float64(ch.instrument.RepeatStart) + ch.sampleOffset - ch.sampleEnd
								ch.sampleEnd = float64(ch.instrument.RepeatStart + ch.instrument.RepeatLength)
							}
						} else {
							if ch.nextInstrument != nil {
								// TODO: verify this
								ch.setInstrument(ch.nextInstrument)
								// // ch.sampleIndex = TODO
								// ch.instrument = ch.nextInstrument
								// // ch.sampleDelta = player.periodToSampleDelta / float64(ch.period) // +ch.instrument.Finetune)
								// ch.sampleDelta = player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
								// ch.sampleOffset = 0.0
								// ch.sampleEnd = float64(ch.instrument.Length)
								// TODO: set volume?
							} else {
								ch.playing = false
								// ch.sample = nil // TODO: should stop sample in some other way.. a new note may be played with the same sample (specifying 0 for the sample)
							}
						}
						ch.nextInstrument = nil
					}
				}
			}
		}
		if outLeft < -1.0 {
			outLeft = -1.0
		} else if outLeft > 1.0 {
			outLeft = 1.0
		}
		if outRight < -1.0 {
			outRight = -1.0
		} else if outRight > 1.0 {
			outRight = 1.0
		}
		// outLeft *= 32767
		// outRight *= 32767
		// samplesOut[0][s] = int16(outLeft)
		// samplesOut[1][s] = int16(outRight)
		samplesOut[0][s] = outLeft
		samplesOut[1][s] = outRight
	}

	return len(samplesOut[0]), nil
}

func (ch *channel) setInstrument(inst *Instrument) {
	ch.instrument = inst
	ch.finetune = inst.Finetune
	ch.sampleDelta = ch.player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
	ch.sampleOffset = 0.0
	ch.sampleEnd = float64(ch.instrument.Length)
	ch.volume = ch.instrument.Volume
}

func (player *Player) playNote(ch *channel, note Note) {
	hasTonePortamento := note.EffectCmd == fxTonePortamento || note.EffectCmd == fxTonePortamentoVolumeSlide
	if note.Instrument != 0 {
		ch.ptSampleOffset = 0
		if (note.Period == 0 || (hasTonePortamento && note.Period != 0)) && ch.playing {
			ch.nextInstrument = player.mod.Instruments[note.Instrument-1]
			ch.volume = ch.nextInstrument.Volume
			ch.finetune = ch.nextInstrument.Finetune
		} else {
			ch.instrumentIndex = note.Instrument - 1
			ch.setInstrument(player.mod.Instruments[note.Instrument-1])
			ch.playing = true
		}
	}
	if note.EffectCmd != fxTonePortamentoVolumeSlide && note.EffectCmd != fxTonePortamento {
		ch.slideBy = 0
	}
	if note.EffectCmd != fxVolumeSlide && note.EffectCmd != fxTonePortamentoVolumeSlide {
		ch.volumeSlide = 0
	}
	if note.EffectCmd != fxVibrato && note.EffectCmd != fxVibratoVolumeslide {
		ch.vibratoAmplitude = 0.0
	}
	if note.EffectCmd != fxTremolo {
		ch.tremoloAmplitude = 0.0
	}
	ch.slide = 0
	ch.retriggerNote = 0
	ch.vibratoPhase = 0.0 // TODO: resetting this depends on the vibrato settings
	ch.tremoloPhase = 0.0
}

func (player *Player) wrapNote(note int) int {
	if player.ptCompatibility {
		for note < 12 {
			note += 3 * 12
		}
		for note >= 48 {
			note -= 3 * 12
		}
		return note
	}
	return note % len(notePeriods)
}
