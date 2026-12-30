package mod

import (
	"errors"
	"fmt"
	"math"

	"github.com/samuel/gomod/mixer"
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
	voice  *mixer.Voice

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

	// Output state. The voice plays the sample.
	triggered bool // a note has started on this channel
	outPeriod int
	outVolume int
	panning   int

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

type Player struct {
	mod              *Mod
	mixer            *mixer.Mixer
	outputSampleRate int
	bpm              int
	speed            int
	tick             int
	opts             mixer.PlayerOptions
	channels         []*channel
	logf             mixer.LoggerFunc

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

	amigaFilter amigaFilter
	loops       *mixer.LoopDetector
	loopState   []byte // buffer for songLooped
	ended       bool
}

// amigaFilter is the Amiga's fixed one-pole low-pass output filter, which E0x turns on
// and off.
type amigaFilter struct {
	enabled     bool
	coeff       float64
	left, right float32
}

func (f *amigaFilter) Filter(left, right float32) (float32, float32) {
	if !f.enabled {
		return left, right
	}
	coeff := float32(f.coeff)
	f.left += coeff * (left - f.left)
	f.right += coeff * (right - f.right)
	return f.left, f.right
}

// NewPlayer returns a player for the mod. Channels follow the Amiga left, right, right, left
// layout, and a nil DefaultPan option uses 128.
func NewPlayer(mod *Mod, outputSampleRate int, opt *mixer.PlayerOptions) (*Player, error) {
	if err := validateMod(mod); err != nil {
		return nil, err
	}
	if outputSampleRate <= 0 {
		return nil, fmt.Errorf("gomod: invalid output sample rate %d", outputSampleRate)
	}
	var opts mixer.PlayerOptions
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
	m, err := mixer.NewMixer(outputSampleRate, mod.ChannelCount, DefaultBPM, &opts)
	if err != nil {
		return nil, err
	}
	rows := make([]int, len(mod.PatternTable))
	for i := range rows {
		rows[i] = rowsPerPattern
	}
	player := &Player{
		mod:              mod,
		mixer:            m,
		outputSampleRate: outputSampleRate,
		bpm:              DefaultBPM,
		jumpPosition:     -1,
		opts:             opts,
		logf:             func(string, ...any) {},
		amigaFilter:      amigaFilter{enabled: true, coeff: t / (1 + t)},
		loops:            mixer.NewLoopDetector(rows),
	}
	m.SetGain(float32(2.0) / float32(mod.ChannelCount))
	m.SetPostFilter(&player.amigaFilter)
	if err := player.SetSpeed(DefaultSpeed); err != nil {
		return nil, err
	}
	// The next Tick starts a new row.
	player.tick = player.speed - 1
	for i := range mod.ChannelCount {
		ch := &channel{player: player, voice: m.Voice(i), panning: pan}
		if i%4 == 0 || i%4 == 3 {
			ch.panning = -pan
		}
		player.channels = append(player.channels, ch)
	}
	player.syncVoices()
	return player, nil
}

// syncVoices passes the channels' volume and panning to their voices.
func (player *Player) syncVoices() {
	for _, ch := range player.channels {
		ch.voice.SetVolume(float32(ch.outVolume) / 64)
		ch.voice.SetPan(float32(ch.panning) / panningRange)
	}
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
	player.mixer.ResetClock()
	player.breakRow = 0
	player.loopJump = false
	player.positionJump = false
	player.jumpPosition = -1
	player.patternDelay = 0
	player.patternDelayLeft = 0
	player.stop = false
	player.ended = false
	player.loops.Reset()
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
	return mixer.ErrEndOfSong
}

// songLooped records the row about to play and reports whether the song repeats from here.
// Rows replayed by an active pattern loop (E6x) aren't a song loop, even when the loop body jumps
// to other positions. A jump out of a pattern loop leaves its count set, so while a loop is
// active the song repeats once the row and all loop counts are the same as before.
func (player *Player) songLooped() bool {
	visited := player.loops.Visit(player.position, player.row)
	if !player.inPatternLoop() {
		return visited
	}
	state := append(player.loopState[:0], byte(player.position), byte(player.row))
	for _, ch := range player.channels {
		state = append(state, byte(ch.loopRow), byte(ch.loopCount))
	}
	player.loopState = state
	return player.loops.VisitState(state)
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

// SetLogger sets the function that logs rows as they play. Nil turns logging off.
func (player *Player) SetLogger(fn mixer.LoggerFunc) {
	if fn == nil {
		fn = func(string, ...any) {}
	}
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
	if err := player.mixer.SetBPM(bpm); err != nil {
		return err
	}
	player.bpm = bpm
	return nil
}

// Tick advances playback by one tick. The first tick of a row reads the row's notes.
func (player *Player) Tick() error {
	if err := player.advance(); err != nil {
		return err
	}
	player.syncVoices()
	return nil
}

func (player *Player) advance() error {
	if player.ended {
		return mixer.ErrEndOfSong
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
		if !player.opts.Loop && player.songLooped() {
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

// Process fills the two output buffers with the next samples of the song.
func (player *Player) Process(samplesOut [][]float32) (int, error) {
	if player.ended {
		return 0, mixer.ErrEndOfSong
	}
	return player.mixer.Process(samplesOut, player)
}
