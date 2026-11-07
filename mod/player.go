package mod

/*
TODO:
- test pattern break and jump to pattern on same row
- ProTracker compatible sample offset verification (it's close) - ptoffest.mod
- "nemesis.mod" plays very out of tune (maybe fixed>)
- does volume of channel get set everytime instrument is switched (e.g. when "next instrument" is delayed?)
*/

import (
	"errors"
	"fmt"
	"log"
	"math"

	"github.com/samuel/go-dsp/dsp"
)

const (
	// clock / 856 [C-2 period * 2] = sampling rate
	// clockPAL     = 7093789.2 // Hz ~ 8287 sample rate
	// clockNTSC    = 7159090.5 // Hz ~ 8363 sample rate (impulse tracker)
	middleC        = 428
	rowsPerPattern = 64
	// rowLogFormat is the logger format for the start of a row, with the song position and row.
	rowLogFormat = "%2d %2d"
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
	origPeriod           int
	arpeggioCounter      int
	arpeggioPeriodOne    int
	arpeggioPeriodTwo    int
	instrumentIndex      int
	instrument           *Instrument
	nextInstrument       *Instrument
	sampleDelta          float64
	effectiveSampleDelta float64 // sampleDelta with vibrato applied for the current tick
	tremoloVolumeOffset  int     // additive volume offset from tremolo for the current tick
	sampleOffset         float64
	sampleEnd            float64
	playing              bool
	noteDelayTicks       int
	delayedNote          Note

	// Effects

	slideToPeriod       int
	slideBy             int
	slideMemory         int // last non-zero slide-up/down amount (effect 1/2 memory)
	slide               int
	volumeSlide         int
	volumeSlideMemory   int // last non-zero volume slide amount (effect A memory)
	vibratoSpeed        int // rate: x nibble of effect 4
	vibratoDepth        int // depth: y nibble of effect 4, scaled *4
	vibratoWaveform     int // 0=sine 1=ramp 2=square; bit2=no-retrig
	vibratoPhase        int // integer LFO phase 0-63
	tremoloSpeed        int // rate: x nibble of effect 7
	tremoloDepth        int // depth: y nibble of effect 7
	tremoloWaveform     int // 0=sine 1=ramp 2=square; bit2=no-retrig
	tremoloPhase        int // integer LFO phase 0-63
	retriggerNote       int
	prevSampleOffset    float64
	sampleOffsetMemory  float64 // last non-zero sample offset (effect 9 memory)
	ptSampleOffset      float64
	finetune            int
	finePortaUpMemory   int // last non-zero E1x amount
	finePortaDownMemory int // last non-zero E2x amount
	loopStart           int // per-channel pattern loop start row (E6x)
	loopCount           int // per-channel pattern loop count (E6x)

	// Sinc interpolation state
	sincCoeffs    [sincTaps]float32 // anti-aliasing FIR for downsampling, recomputed on delta change
	sincLastDelta float64           // sampleDelta used to build sincCoeffs
}

type LoggerFunc func(string, ...any)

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
	opts              PlayerOptions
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
	amigaFilterEnabled bool
	amigaFilterCoeff   float64
	amigaFilterLeft    float32
	amigaFilterRight   float32
	// visited holds a bit per row for each song position, used to detect song loops.
	visited []uint64
	ended   bool
}

type PlayerOptions struct {
	// DefaultPan is the default panning for all channels. It should be in the range [1,256].
	// If not set, the default is 128.
	DefaultPan int
	// Interpolation if not set defaults to linear.
	Interpolation Interpolation
	// NoGainLimit disables gain limiting. Set to true when the caller will handle out of range samples.
	NoGainLimit bool
	// Loop continues playback when the song jumps back to a row it already played. By default
	// the player returns ErrEndOfSong at that point.
	Loop bool
}

func NewPlayer(mod *Mod, outputSampleRate int, opt *PlayerOptions) (*Player, error) {
	if err := validateMod(mod); err != nil {
		return nil, err
	}
	if outputSampleRate <= 0 {
		return nil, fmt.Errorf("gomod: invalid output sample rate %d", outputSampleRate)
	}
	var opts PlayerOptions
	if opt != nil {
		opts = *opt
	}
	if opts.DefaultPan == 0 {
		opts.DefaultPan = defaultPan
	} else {
		opts.DefaultPan = max(0, min(256, opts.DefaultPan))
	}
	fc := 3270.0
	t := math.Tan(math.Pi * fc / float64(outputSampleRate))
	player := &Player{
		mod:                mod,
		outputSampleRate:   outputSampleRate,
		patternIndex:       -1,
		patternJump:        -1,
		pos:                -1,
		pattern:            nil,
		row:                63,
		opts:               opts,
		interpolation:      opts.Interpolation,
		logf:               func(string, ...any) {},
		ptCompatibility:    true,
		amigaFilterEnabled: true,
		amigaFilterCoeff:   t / (1 + t),
		visited:            make([]uint64, len(mod.PatternTable)),
	}
	if err := player.SetSpeed(DefaultSpeed); err != nil {
		return nil, err
	}
	if err := player.SetBPM(DefaultBPM); err != nil {
		return nil, err
	}
	// The next Tick starts a new row.
	player.tick = player.speed - 1
	player.samplesToNextTick = player.samplesPerTick
	for range mod.ChannelCount {
		player.channels = append(player.channels, &channel{
			player:  player,
			panning: opts.DefaultPan,
		})
	}
	if mod.ChannelCount >= 1 {
		player.channels[0].panning = -opts.DefaultPan
	}
	if mod.ChannelCount >= 4 {
		player.channels[3].panning = -opts.DefaultPan
	}
	if mod.ChannelCount >= 6 {
		player.channels[4].panning = -opts.DefaultPan
	}
	if mod.ChannelCount >= 8 {
		player.channels[7].panning = -opts.DefaultPan
	}
	return player, nil
}

func (player *Player) periodToSampleDelta(inst *Instrument, period int, finetune int) float64 {
	if period == 0 {
		return 0
	}
	upsampling := 1
	if inst != nil && inst.Upsampling > 1 {
		upsampling = inst.Upsampling
	}
	// Apply finetune via the discrete ProTracker period table when possible.
	adjustedPeriod := period
	if finetune != 0 {
		if noteIdx := ptNoteIndexForPeriod(period); noteIdx >= 0 {
			adjustedPeriod = ptPeriodForNote(noteIdx, finetune)
		}
		// Out-of-PT-range periods: finetune not applied (extremely rare in practice).
	}
	return float64(DefaultModSamplerate*upsampling) * float64(middleC) / float64(player.outputSampleRate) / float64(adjustedPeriod)
}

// validateMod checks that the mod has the structure the player indexes into.
func validateMod(mod *Mod) error {
	if mod == nil {
		return errors.New("gomod: nil mod")
	}
	if mod.ChannelCount < 1 {
		return fmt.Errorf("gomod: invalid channel count %d", mod.ChannelCount)
	}
	if len(mod.PatternTable) == 0 {
		return errors.New("gomod: empty pattern table")
	}
	for i, p := range mod.PatternTable {
		if p < 0 || p >= len(mod.Patterns) {
			return fmt.Errorf("gomod: pattern table entry %d references missing pattern %d", i, p)
		}
	}
	for i, pat := range mod.Patterns {
		if len(pat) != rowsPerPattern {
			return fmt.Errorf("gomod: pattern %d has %d rows, expected %d", i, len(pat), rowsPerPattern)
		}
		for r, notes := range pat {
			if len(notes) != mod.ChannelCount {
				return fmt.Errorf("gomod: pattern %d row %d has %d notes, expected %d", i, r, len(notes), mod.ChannelCount)
			}
		}
	}
	for i, inst := range mod.Instruments {
		if inst == nil {
			return fmt.Errorf("gomod: instrument %d is nil", i+1)
		}
	}
	return nil
}

// Seek positions playback so that the next tick starts the given song position and row.
func (player *Player) Seek(position, row int) error {
	if position < 0 || position >= len(player.mod.PatternTable) {
		return fmt.Errorf("gomod: seek position %d out of range [0,%d)", position, len(player.mod.PatternTable))
	}
	if row < 0 || row >= rowsPerPattern {
		return fmt.Errorf("gomod: seek row %d out of range [0,%d)", row, rowsPerPattern)
	}
	player.patternIndex = position
	player.pattern = player.mod.Patterns[player.mod.PatternTable[position]]
	// Tick advances the row before reading it.
	player.row = row - 1
	player.tick = player.speed - 1
	player.samplesToNextTick = 0
	player.patternBreak = 0
	player.patternJump = -1
	player.delayPattern = 0
	player.delayed = false
	player.ended = false
	clear(player.visited)
	for _, ch := range player.channels {
		ch.loopStart = 0
		ch.loopCount = 0
		ch.noteDelayTicks = 0
	}
	return nil
}

// instrumentForNote returns the instrument for a 1-based note instrument number,
// or nil if the number doesn't reference an instrument.
func (player *Player) instrumentForNote(n int) *Instrument {
	if n < 1 || n > len(player.mod.Instruments) {
		return nil
	}
	return player.mod.Instruments[n-1]
}

// endOfSong marks playback as finished.
func (player *Player) endOfSong() error {
	player.ended = true
	return ErrEndOfSong
}

// inPatternLoop reports whether any channel is repeating a pattern loop.
func (player *Player) inPatternLoop() bool {
	for _, ch := range player.channels {
		if ch.loopCount != 0 {
			return true
		}
	}
	return false
}

// markVisited records the current row and reports whether it was already played.
func (player *Player) markVisited() bool {
	bit := uint64(1) << uint(player.row)
	v := &player.visited[player.patternIndex]
	seen := *v&bit != 0
	*v |= bit
	return seen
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
			ch.effectiveSampleDelta = ch.sampleDelta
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
			maxP := ptPeriodMax(ch.finetune)
			minP := ptPeriodMin(ch.finetune)
			if ch.period > maxP {
				ch.period = maxP
			}
			if ch.period < minP {
				ch.period = minP
			}
			ch.sampleDelta = player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
			ch.effectiveSampleDelta = ch.sampleDelta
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
			ch.effectiveSampleDelta = ch.sampleDelta
		}
		// Retrigger: skip tick 0 so the note trigger on tick 0 isn't double-fired.
		if ch.retriggerNote != 0 && player.tick > 0 && player.tick%ch.retriggerNote == 0 {
			ch.sampleOffset = 0
			ch.playing = true
		}

		// Vibrato — ProTracker does not apply vibrato on tick 0.
		if ch.vibratoDepth > 0 && ch.vibratoSpeed > 0 {
			ch.vibratoPhase = (ch.vibratoPhase + ch.vibratoSpeed) % 64
			lfoVal := lfoValue(ch.vibratoPhase, ch.vibratoWaveform)
			// Period-domain additive delta: (sineTable[phase] * depth*4) >> 9
			periodDelta := (lfoVal * ch.vibratoDepth) >> 9
			vibPeriod := max(ch.period+periodDelta, 1)
			ch.effectiveSampleDelta = player.periodToSampleDelta(ch.instrument, vibPeriod, ch.finetune)
		}

		// Tremolo — ProTracker does not apply tremolo on tick 0.
		ch.tremoloVolumeOffset = 0
		if ch.tremoloDepth > 0 && ch.tremoloSpeed > 0 {
			ch.tremoloPhase = (ch.tremoloPhase + ch.tremoloSpeed) % 64
			lfoVal := lfoValue(ch.tremoloPhase, ch.tremoloWaveform)
			// Additive volume delta: (sineTable[phase] * depth) >> 6
			ch.tremoloVolumeOffset = (lfoVal * ch.tremoloDepth) >> 6
		}
	}
	return nil
}

// SetSpeed sets the number of ticks per row.
func (player *Player) SetSpeed(tpr int) error {
	if tpr < 1 {
		return fmt.Errorf("gomod: invalid speed %d", tpr)
	}
	player.speed = tpr
	return nil
}

// SetBPM sets the tempo, which determines the tick duration.
func (player *Player) SetBPM(bpm int) error {
	if bpm < 1 {
		return fmt.Errorf("gomod: invalid BPM %d", bpm)
	}
	player.bpm = bpm
	player.samplesPerTick = player.outputSampleRate * 60 / (24 * bpm)
	return nil
}

func (player *Player) Tick() error {
	if player.ended {
		return ErrEndOfSong
	}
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
			// Continue effect updates during the delay row instead of freezing them.
			return player.tickEffects()
		}
		player.delayed = false

		if player.patternJump >= 0 {
			player.patternIndex = player.patternJump
			player.row = player.patternBreak
			player.patternBreak = 0
			player.patternJump = -1
			if player.patternIndex >= len(player.mod.PatternTable) {
				return player.endOfSong()
			}
			player.pattern = player.mod.Patterns[player.mod.PatternTable[player.patternIndex]]
		} else {
			player.row++
			if player.row >= rowsPerPattern {
				player.row = player.patternBreak
				player.patternBreak = 0
				player.patternIndex++
				player.pos++
				if player.patternIndex >= len(player.mod.PatternTable) {
					return player.endOfSong()
				}
				player.pattern = player.mod.Patterns[player.mod.PatternTable[player.patternIndex]]
			}
		}
		// Rows replayed by an active pattern loop (E6x) aren't a song loop, even when the
		// loop body jumps to other positions.
		if player.markVisited() && !player.opts.Loop && !player.inPatternLoop() {
			return player.endOfSong()
		}
		player.logf(rowLogFormat, player.patternIndex, player.row)

		// Reset effectiveSampleDelta to the base (no vibrato) for tick 0.
		for _, ch := range player.channels {
			ch.effectiveSampleDelta = ch.sampleDelta
			ch.tremoloVolumeOffset = 0
		}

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

				if inst := player.instrumentForNote(ch.delayedNote.Instrument); inst != nil {
					ch.ptSampleOffset = 0
					if ch.delayedNote.Period == 0 && ch.playing {
						ch.nextInstrument = inst
						ch.volume = ch.nextInstrument.Volume
					} else {
						ch.instrumentIndex = ch.delayedNote.Instrument - 1
						ch.setInstrument(inst)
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
				ch.effectiveSampleDelta = ch.sampleDelta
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
					// Use the ProTracker finetune period table for semitone lookups when in range.
					if ptIdx := ptNoteIndexForPeriod(ch.origPeriod); ptIdx >= 0 {
						n1 := ptIdx + (note.EffectData >> 4)
						n2 := ptIdx + (note.EffectData & 0xf)
						ch.arpeggioPeriodOne = ptPeriodForNote(n1, ch.finetune)
						ch.arpeggioPeriodTwo = ptPeriodForNote(n2, ch.finetune)
					} else {
						n := player.wrapNote(noteForPeriod(ch.origPeriod))
						p1 := player.wrapNote(n + (note.EffectData >> 4))
						p2 := player.wrapNote(n + (note.EffectData & 0xf))
						ch.arpeggioPeriodOne = notePeriods[p1]
						ch.arpeggioPeriodTwo = notePeriods[p2]
					}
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
				// At the  second tick,  the period  is  again decremented  by  2.   At the
				// beginning of the next line, if there is  not a new note to be  played the
				// period is again decremented by 2.
				if note.EffectData != 0 {
					ch.slideMemory = note.EffectData
				}
				ch.slide = -ch.slideMemory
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
				// At the  second tick,  the period  is  again incremented  by  2.   At the
				// beginning of the next line, if there is  not a new note to be  played the
				// period is again incremented by 2.
				if note.EffectData != 0 {
					ch.slideMemory = note.EffectData
				}
				ch.slide = ch.slideMemory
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

				// x=speed (rate), y=depth; depth is scaled *4 to match ProTracker table formula.
				if speed := note.EffectData >> 4; speed != 0 {
					ch.vibratoSpeed = speed
				}
				if depth := note.EffectData & 0xf; depth != 0 {
					ch.vibratoDepth = depth << 2 // *4 scaling: (lfo*depth*4)>>9 gives correct period delta
				}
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
					ch.volumeSlideMemory = up
					ch.volumeSlide = up
				} else if down := note.EffectData & 0xf; down > 0 {
					ch.volumeSlideMemory = -down
					ch.volumeSlide = -down
				} else if ch.volumeSlideMemory != 0 {
					ch.volumeSlide = ch.volumeSlideMemory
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

				// x=speed (rate), y=depth
				if speed := note.EffectData >> 4; speed != 0 {
					ch.tremoloSpeed = speed
				}
				if depth := note.EffectData & 0xf; depth != 0 {
					ch.tremoloDepth = depth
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
				// previous instance of this effect (or maybe ignore it?)
				if note.EffectData != 0 {
					ch.sampleOffsetMemory = float64(int(note.EffectData<<8) * player.mod.Upsampling)
				}
				if player.ptCompatibility {
					// ProTracker accumulates repeated 9xx offsets (PT bug compatibility).
					ch.ptSampleOffset += ch.sampleOffsetMemory
				} else {
					ch.ptSampleOffset = ch.sampleOffsetMemory
				}
				ch.prevSampleOffset = ch.ptSampleOffset
				ch.sampleOffset = ch.ptSampleOffset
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
				ch.volume = min(note.EffectData, 64)
			case fxPatternBreak: // Pattern break
				// This effect is equivalent to a  position jump to the next pattern  in the
				// pattern table, with the arguments xxxx*10+yyyy specifying the line within
				// that pattern to start playing at.  Note that this is NOT xxxx*16+yyyy.
				player.patternBreak = (note.EffectData>>4)*10 + note.EffectData&0xf
				if player.patternBreak >= rowsPerPattern {
					// ProTracker treats out of range rows as row 0.
					player.patternBreak = 0
				}
				player.row = rowsPerPattern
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
					amount := note.EffectData & 0xf
					if amount != 0 {
						ch.finePortaUpMemory = amount
					}
					ch.period -= ch.finePortaUpMemory
					if ch.period < ptPeriodMin(ch.finetune) {
						ch.period = ptPeriodMin(ch.finetune)
					}
					ch.origPeriod = ch.period
					ch.sampleDelta = player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
					ch.effectiveSampleDelta = ch.sampleDelta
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
					amount := note.EffectData & 0xf
					if amount != 0 {
						ch.finePortaDownMemory = amount
					}
					ch.period += ch.finePortaDownMemory
					if ch.period > ptPeriodMax(ch.finetune) {
						ch.period = ptPeriodMax(ch.finetune)
					}
					ch.origPeriod = ch.period
					ch.sampleDelta = player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
					ch.effectiveSampleDelta = ch.sampleDelta
				case 3: // Set glissando on/off
					// The argument yyyy to this  effect specifies whether the  glissando effect
					// is ON (yyyy  is 1) or  OFF (yyyy is  0).   If glissando  is on, then  the
					// 'Slide to note' will  slide a half note  at a time.   Otherwise, it  will
					// perform the default smooth slide.

					// TODO
					log.Print("Set glissando on/off extended effect not implemented")
				case 4: // Set vibrato waveform
					// The following values of x select its corresponding vibrato function:
					// x=0 : sine (default), x=1 : ramp down, x=2 : square, x=3 : random
					// x=4-7: same but don't retrig phase on new note
					ch.vibratoWaveform = note.EffectData & 0x7
				case 5: // Set finetune
					finetune := int(note.EffectData & 0xf)
					if finetune > 7 {
						finetune -= 16
					}
					ch.finetune = finetune
					if ch.instrument != nil {
						ch.sampleDelta = player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
						ch.effectiveSampleDelta = ch.sampleDelta
					}
				case 6: // Pattern Loop (per-channel state)
					n := note.EffectData & 0xf
					if n == 0 {
						ch.loopStart = player.row
					} else {
						if ch.loopCount == 0 {
							ch.loopCount = n
						} else {
							ch.loopCount--
						}
						if ch.loopCount != 0 {
							// TODO: delay setting row until end of current row
							player.row = ch.loopStart - 1
						}
					}
				case 7: // Set tremolo waveform
					// x=0 : sine (default), x=1 : ramp down, x=2 : square, x=3 : random
					// x=4-7: same but don't retrig phase on new note
					ch.tremoloWaveform = note.EffectData & 0x7
				case 8: // Set panning (E8x, 0=left, 15=right)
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
				// F00 stops the song in ProTracker.
				if note.EffectData == 0 {
					return player.endOfSong()
				}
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

// softClip applies smooth saturation that is linear for |x| < 0.8 and
// asymptotically approaches ±1 for large inputs, with a continuous derivative at the knee.
func softClip(x float32) float32 {
	const knee = float32(0.8)
	const headroom = float32(0.2) // 1.0 - knee
	if x > knee {
		t := (x - knee) / headroom
		return knee + headroom*(1.0-1.0/(1.0+t))
	} else if x < -knee {
		t := (-x - knee) / headroom
		return -(knee + headroom*(1.0-1.0/(1.0+t)))
	}
	return x
}

func (player *Player) Process(samplesOut [][]float32) (int, error) {
	if len(samplesOut) != 2 {
		return 0, fmt.Errorf("gomod: expected 2 output buffer, got %d", len(samplesOut))
	}
	if len(samplesOut[0]) != len(samplesOut[1]) {
		return 0, fmt.Errorf("gomod: output buffer lengths differ: %d and %d", len(samplesOut[0]), len(samplesOut[1]))
	}
	if player.ended || player.patternIndex >= len(player.mod.PatternTable) {
		return 0, ErrEndOfSong
	}
	// Mix gain normalizes assuming half the channels contribute to each side,
	// matching the classic ProTracker hard-pan layout (ch0,ch3 left; ch1,ch2 right).
	mixGain := float32(2.0) / float32(len(player.channels))
	for s := range samplesOut[0] {
		if player.samplesToNextTick <= 0 {
			player.samplesToNextTick = player.samplesPerTick

			if err := player.Tick(); err != nil {
				return s, err
			}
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
					samp = dsp.Linear(ch.instrument.Sample, float32(ch.sampleOffset))
				case Hermite: // 4-point, 3rd-order Hermite (x-form)
					samp = dsp.Hermite4p3o(ch.instrument.Sample, float32(ch.sampleOffset))
				case Optimal:
					samp = dsp.Optimal2x6p5o(ch.instrument.Sample, float32(ch.sampleOffset))
				case Sinc:
					n := int(ch.sampleOffset)
					frac := ch.sampleOffset - float64(n)
					base := n - (sincHalf - 1)
					if ch.effectiveSampleDelta <= 1 {
						// Upsampling: polyphase table gives exact sub-sample phase.
						phase := int(frac * float64(sincPhases))
						if phase < 0 {
							phase = 0
						} else if phase >= sincPhases {
							phase = sincPhases - 1
						}
						coeffs := &sincTable[phase]
						for k := range sincTaps {
							if i := base + k; i >= 0 && i < len(ch.instrument.Sample) {
								samp += ch.instrument.Sample[i] * coeffs[k]
							}
						}
					} else {
						// Downsampling: anti-aliased FIR, recomputed lazily on delta change.
						if ch.sampleDelta != ch.sincLastDelta {
							ch.updateSincCoeffs(ch.sampleDelta)
						}
						// Round to nearest integer for symmetric filter centre.
						base = int(ch.sampleOffset+0.5) - (sincHalf - 1)
						for k := range sincTaps {
							if i := base + k; i >= 0 && i < len(ch.instrument.Sample) {
								samp += ch.instrument.Sample[i] * ch.sincCoeffs[k]
							}
						}
					}
				}

				// Apply volume (with additive tremolo offset) and panning.
				vol := ch.volume + ch.tremoloVolumeOffset
				if vol < 0 {
					vol = 0
				} else if vol > 64 {
					vol = 64
				}

				samp = samp * float32(vol) / 64.0
				outLeft += samp * float32(2*panningRange-(ch.panning+panningRange)) / float32(2*panningRange)
				outRight += samp * float32(ch.panning+panningRange) / float32(2*panningRange)

				delta := ch.effectiveSampleDelta

				// Move the sample offset forward and loop if enabled

				if ch.playing {
					ch.sampleOffset += delta
					if ch.sampleOffset >= ch.sampleEnd {
						if ch.instrument.RepeatLength > 2 {
							if ch.nextInstrument != nil {
								// TODO: verify this
								ch.setInstrument(ch.nextInstrument)
							} else {
								ch.sampleOffset = float64(ch.instrument.RepeatStart) + ch.sampleOffset - ch.sampleEnd
								ch.sampleEnd = float64(ch.instrument.RepeatStart + ch.instrument.RepeatLength)
							}
						} else {
							if ch.nextInstrument != nil {
								// TODO: verify this
								ch.setInstrument(ch.nextInstrument)
							} else {
								ch.playing = false
							}
						}
						ch.nextInstrument = nil
					}
				}
			}
		}
		if player.amigaFilterEnabled {
			coeff := float32(player.amigaFilterCoeff)
			player.amigaFilterLeft += coeff * (outLeft - player.amigaFilterLeft)
			outLeft = player.amigaFilterLeft
			player.amigaFilterRight += coeff * (outRight - player.amigaFilterRight)
			outRight = player.amigaFilterRight
		}

		if !player.opts.NoGainLimit {
			outLeft = softClip(outLeft * mixGain)
			outRight = softClip(outRight * mixGain)
		}
		samplesOut[0][s] = outLeft
		samplesOut[1][s] = outRight
	}

	return len(samplesOut[0]), nil
}

// updateSincCoeffs recomputes the per-channel anti-aliasing FIR for downsampling.
// fc is scaled by sincCutoff/delta so the cutoff tracks the decimation ratio.
// Uses a fixed phase (alpha=0) — the constant phase error is inaudible.
func (ch *channel) updateSincCoeffs(delta float64) {
	fc := sincCutoff / delta
	halfLen := float64(sincTaps-1) / 2.0
	for k := range sincTaps {
		t := float64(k) - float64(sincHalf-1)
		ch.sincCoeffs[k] = float32(windowedSincVal(t, fc, sincBeta, halfLen))
	}
	ch.sincLastDelta = delta
}

func (ch *channel) setInstrument(inst *Instrument) {
	ch.instrument = inst
	ch.finetune = inst.Finetune
	ch.sampleDelta = ch.player.periodToSampleDelta(ch.instrument, ch.period, ch.finetune)
	ch.effectiveSampleDelta = ch.sampleDelta
	ch.sampleOffset = 0.0
	ch.sampleEnd = float64(ch.instrument.Length)
	ch.volume = ch.instrument.Volume
}

func (player *Player) playNote(ch *channel, note Note) {
	hasTonePortamento := note.EffectCmd == fxTonePortamento || note.EffectCmd == fxTonePortamentoVolumeSlide
	if inst := player.instrumentForNote(note.Instrument); inst != nil {
		ch.ptSampleOffset = 0
		if (note.Period == 0 || (hasTonePortamento && note.Period != 0)) && ch.playing {
			ch.nextInstrument = inst
			ch.volume = ch.nextInstrument.Volume
			ch.finetune = ch.nextInstrument.Finetune
		} else {
			ch.instrumentIndex = note.Instrument - 1
			ch.setInstrument(inst)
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
		ch.vibratoDepth = 0
	}
	if note.EffectCmd != fxTremolo {
		ch.tremoloDepth = 0
	}
	ch.slide = 0
	ch.retriggerNote = 0
	ch.tremoloVolumeOffset = 0
	// Reset LFO phase on new note unless the waveform type has the no-retrig bit set (bit 2).
	if ch.vibratoWaveform < 4 {
		ch.vibratoPhase = 0
	}
	if ch.tremoloWaveform < 4 {
		ch.tremoloPhase = 0
	}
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
