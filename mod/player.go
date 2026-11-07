package mod

import (
	"errors"
	"fmt"
	"math"

	"github.com/samuel/go-dsp/dsp"
)

// The replayer follows the ProTracker 2 replay routine: effects, sample triggering, and the
// order in which rows and song positions advance match it, including its quirks.

const (
	middleC        = 428
	rowsPerPattern = 64
	// rowLogFormat is the logger format for the start of a row, with the song position and row.
	rowLogFormat = "%2d %2d"
	panningRange = 256
	defaultPan   = panningRange / 2
)

const (
	DefaultSpeed         = 6
	DefaultBPM           = 125
	DefaultModSamplerate = PALSampleRate
	NTSCSampleRate       = 8363
	PALSampleRate        = 8287
)

type channel struct {
	player *Player

	// Row data: the note period and the effect as (command << 8) | parameter.
	notePeriod int
	cmd        int

	// Instrument and note state.
	instrument *Instrument
	// start and end are the sample range played when the note is triggered. 9xx moves start.
	start, end int
	finetune   int
	volume     int
	period     int

	// Output state: the sample being played and its position, and the loop that plays
	// when the current range ends.
	sample      []float32
	pos         float64
	posEnd      float64
	loopSample  []float32
	loopStart   int
	loopEnd     int
	looping     bool // the current range is the loop
	playing     bool
	triggered   bool // a note has started on this channel
	outPeriod   int
	sampleDelta float64
	outVolume   int
	panning     int

	// Effect state.
	wantedPeriod int
	portaUp      bool // tone portamento direction
	portaSpeed   int
	glissando    bool
	vibratoCmd   int
	vibratoPos   int
	tremoloCmd   int
	tremoloPos   int
	waveControl  int // vibrato waveform in the low nibble, tremolo in the high nibble
	offsetParam  int
	loopRow      int
	loopCount    int
}

type LoggerFunc func(string, ...any)

type Player struct {
	mod               *Mod
	outputSampleRate  int
	bpm               int
	speed             int
	tick              int
	samplesPerTick    int
	samplesToNextTick int
	opts              PlayerOptions
	channels          []*channel
	interpolation     Interpolation
	logf              LoggerFunc

	// position and row are read on the next row tick.
	position int
	row      int
	// playPosition and playRow are the last row read.
	playPosition int
	playRow      int

	breakRow         int  // row to start at on the next position (Dxx) or loop row (E6x)
	loopJump         bool // E6x jumps to breakRow at the end of the row
	positionJump     bool // Bxx or Dxx moves to the next position after the current tick
	jumpPosition     int  // Bxx target, or -1
	patternDelay     int  // EEx delay set on this row
	patternDelayLeft int  // row repetitions left
	stop             bool // F00

	amigaFilterEnabled bool
	amigaFilterCoeff   float64
	amigaFilterLeft    float32
	amigaFilterRight   float32
	// visited holds a bit per row for each song position, used to detect song loops.
	visited []uint64
	ended   bool
}

type PlayerOptions struct {
	// DefaultPan is how far channels are panned from the center, from 0 (mono) to 256
	// (hard left and right). Channels follow the Amiga left, right, right, left layout.
	// Nil uses 128.
	DefaultPan *int
	// Interpolation if not set defaults to linear.
	Interpolation Interpolation
	// NoGainLimit disables soft clipping. Set to true when the caller will handle out of range samples.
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
	pan := defaultPan
	if opts.DefaultPan != nil {
		pan = max(0, min(panningRange, *opts.DefaultPan))
	}
	opts.DefaultPan = &pan
	fc := 3270.0
	t := math.Tan(math.Pi * fc / float64(outputSampleRate))
	player := &Player{
		mod:                mod,
		outputSampleRate:   outputSampleRate,
		jumpPosition:       -1,
		opts:               opts,
		interpolation:      opts.Interpolation,
		logf:               func(string, ...any) {},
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
	for i := range mod.ChannelCount {
		ch := &channel{player: player, panning: pan}
		if i%4 == 0 || i%4 == 3 {
			ch.panning = -pan
		}
		player.channels = append(player.channels, ch)
	}
	return player, nil
}

func (player *Player) periodToSampleDelta(period int) float64 {
	if period <= 0 {
		return 0
	}
	return float64(DefaultModSamplerate*player.mod.Upsampling) * float64(middleC) / float64(player.outputSampleRate) / float64(period)
}

// validateMod checks that the mod has the structure the player indexes into.
func validateMod(mod *Mod) error {
	if mod == nil {
		return errors.New("gomod: nil mod")
	}
	if mod.ChannelCount < 1 {
		return fmt.Errorf("gomod: invalid channel count %d", mod.ChannelCount)
	}
	if mod.Upsampling < 1 {
		return fmt.Errorf("gomod: invalid upsampling %d", mod.Upsampling)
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
		if inst.Length < 0 || inst.Length > len(inst.Sample) {
			return fmt.Errorf("gomod: instrument %d length %d exceeds sample data %d", i+1, inst.Length, len(inst.Sample))
		}
		if inst.RepeatStart < 0 || inst.RepeatLength < 0 || inst.RepeatStart+inst.RepeatLength > len(inst.Sample) {
			return fmt.Errorf("gomod: instrument %d loop exceeds sample data", i+1)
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
	player.position = position
	player.row = row
	player.tick = player.speed - 1
	player.samplesToNextTick = 0
	player.breakRow = 0
	player.loopJump = false
	player.positionJump = false
	player.jumpPosition = -1
	player.patternDelay = 0
	player.patternDelayLeft = 0
	player.stop = false
	player.ended = false
	clear(player.visited)
	for _, ch := range player.channels {
		ch.loopRow = 0
		ch.loopCount = 0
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
	v := &player.visited[player.position]
	seen := *v&bit != 0
	*v |= bit
	return seen
}

func (player *Player) SetLogger(fn LoggerFunc) {
	player.logf = fn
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

// Tick advances playback by one tick. The first tick of a row reads the row's notes.
func (player *Player) Tick() error {
	if player.ended {
		return ErrEndOfSong
	}
	player.tick++
	if player.tick >= player.speed {
		player.tick = 0
		if err := player.rowTick(); err != nil {
			return err
		}
	} else {
		for _, ch := range player.channels {
			ch.checkEffects()
		}
		if player.positionJump {
			player.nextPosition()
		}
	}
	if player.stop {
		return player.endOfSong()
	}
	return nil
}

func (player *Player) rowTick() error {
	if player.patternDelayLeft == 0 {
		if player.position >= len(player.mod.PatternTable) {
			return player.endOfSong()
		}
		// Rows replayed by an active pattern loop (E6x) aren't a song loop, even when the
		// loop body jumps to other positions.
		if player.markVisited() && !player.opts.Loop && !player.inPatternLoop() {
			return player.endOfSong()
		}
		player.playPosition = player.position
		player.playRow = player.row
		player.logf(rowLogFormat, player.position, player.row)
		notes := player.mod.Patterns[player.mod.PatternTable[player.position]][player.row]
		for i, ch := range player.channels {
			player.logf(" | %s", notes[i])
			ch.playVoice(notes[i])
			ch.outVolume = ch.volume
		}
		for _, ch := range player.channels {
			ch.updateLoop()
		}
		player.logf("\n")
	} else {
		for _, ch := range player.channels {
			ch.checkEffects()
		}
	}

	player.row++
	if player.patternDelay > 0 {
		player.patternDelayLeft = player.patternDelay
		player.patternDelay = 0
	}
	if player.patternDelayLeft > 0 {
		player.patternDelayLeft--
		if player.patternDelayLeft > 0 {
			player.row--
		}
	}
	if player.loopJump {
		player.row = player.breakRow
		player.breakRow = 0
		player.loopJump = false
	}
	if player.row >= rowsPerPattern || player.positionJump {
		player.nextPosition()
	}
	return nil
}

func (player *Player) nextPosition() {
	player.row = player.breakRow
	player.breakRow = 0
	player.positionJump = false
	if player.jumpPosition >= 0 {
		player.position = player.jumpPosition
		player.jumpPosition = -1
	} else {
		player.position++
	}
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
	if player.ended {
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
			if !ch.playing {
				continue
			}
			if ch.outVolume > 0 {
				samp := player.interpolate(ch) * float32(ch.outVolume) / 64.0
				outLeft += samp * float32(panningRange-ch.panning) / float32(2*panningRange)
				outRight += samp * float32(ch.panning+panningRange) / float32(2*panningRange)
			}
			ch.advance()
		}
		if player.amigaFilterEnabled {
			coeff := float32(player.amigaFilterCoeff)
			player.amigaFilterLeft += coeff * (outLeft - player.amigaFilterLeft)
			outLeft = player.amigaFilterLeft
			player.amigaFilterRight += coeff * (outRight - player.amigaFilterRight)
			outRight = player.amigaFilterRight
		}

		outLeft *= mixGain
		outRight *= mixGain
		if !player.opts.NoGainLimit {
			outLeft = softClip(outLeft)
			outRight = softClip(outRight)
		}
		samplesOut[0][s] = outLeft
		samplesOut[1][s] = outRight
	}

	return len(samplesOut[0]), nil
}

// interpolate returns the channel's sample value at its current position. Points past the end
// of the current range come from the loop, and points before the start of a playing loop wrap
// to its end. Points outside the sample are silent.
func (player *Player) interpolate(ch *channel) float32 {
	fl := math.Floor(ch.pos)
	n := int(fl)
	frac := ch.pos - fl
	switch player.interpolation {
	case ZeroHold:
		return ch.at(int(math.Floor(ch.pos + 0.5)))
	case Hermite: // 4-point, 3rd-order Hermite (x-form)
		var buf [4]float32
		ch.gather(buf[:], n-1)
		return dsp.Hermite4p3o(buf[:], 1+float32(frac))
	case Optimal:
		var buf [6]float32
		ch.gather(buf[:], n-2)
		return dsp.Optimal2x6p5o(buf[:], 2+float32(frac))
	case Sinc:
		var buf [sincTaps]float32
		ch.gather(buf[:], n-(sincHalf-1))
		phase := min(int(frac*sincPhases), sincPhases-1)
		coeffs := &sincTable[phase]
		if ch.sampleDelta > 1 {
			// Downsampling: lower the cutoff with the decimation ratio.
			var down [sincTaps]float32
			sincDownCoeffs(&down, phase, sincCutoff/ch.sampleDelta)
			coeffs = &down
		}
		var samp float32
		for k, c := range coeffs {
			samp += buf[k] * c
		}
		return samp
	default:
		var buf [2]float32
		ch.gather(buf[:], n)
		return dsp.Linear(buf[:], float32(frac))
	}
}

// at returns sample point i of the channel's current range, continuing into the loop.
func (ch *channel) at(i int) float32 {
	if end := int(ch.posEnd); i >= end {
		if ch.loopSample == nil {
			return 0
		}
		return ch.loopSample[ch.loopStart+(i-end)%(ch.loopEnd-ch.loopStart)]
	}
	if ch.looping && i < ch.loopStart {
		i = ch.loopEnd - 1 - (ch.loopStart-1-i)%(ch.loopEnd-ch.loopStart)
	}
	if i < 0 || i >= len(ch.sample) {
		return 0
	}
	return ch.sample[i]
}

// gather fills buf with the sample points starting at first.
func (ch *channel) gather(buf []float32, first int) {
	if first >= 0 && first+len(buf) <= int(ch.posEnd) && first+len(buf) <= len(ch.sample) &&
		(!ch.looping || first >= ch.loopStart) {
		copy(buf, ch.sample[first:])
		return
	}
	for k := range buf {
		buf[k] = ch.at(first + k)
	}
}
