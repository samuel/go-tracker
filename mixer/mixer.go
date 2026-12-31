// Package mixer plays and mixes samples for module music players. Format players own
// sequencing and effects, and set the state of the voices on each tick.
package mixer

import (
	"errors"
	"fmt"
	"math"
	"time"
)

var ErrEndOfSong = errors.New("mixer: end of song")

type LoggerFunc func(string, ...any)

// RowLogFormat is the logger format for the start of a row, with the position and row.
const RowLogFormat = "%3d %3d"

// LogRow logs a row with a note for each channel. A nil notes is an empty row. It does nothing if log is nil.
func LogRow[N any](log LoggerFunc, position, row int, notes []N, channels int) {
	if log == nil {
		return
	}
	log(RowLogFormat, position, row)
	for i := range channels {
		var n N
		if notes != nil {
			n = notes[i]
		}
		log(" | %s", n)
	}
	log("\n")
}

type PlayerOptions struct {
	// DefaultPan is how far channels are panned from the center, from 0 (mono) to 256
	// (hard left and right). Nil uses the format's default.
	DefaultPan *int
	// Interpolation if not set defaults to linear.
	Interpolation Interpolation
	// NoGainLimit disables soft clipping. Set to true when the caller will handle out of range samples.
	NoGainLimit bool
	// Loop repeats the song until the caller stops: playback continues when the song jumps back
	// to a row it already played, and starts over at the end of the order list. By default the
	// player returns ErrEndOfSong at both points. Commands that stop the song still do.
	Loop bool
	// Timing is how MOD files interpret the Fxx command. Other formats ignore it.
	Timing Timing
	// AmigaModel selects the Amiga output filters to apply to MOD files. Other formats ignore it.
	AmigaModel AmigaModel
	// VolumeRamp is how long volume and panning changes take, up to MaxVolumeRamp. Notes also fade
	// in, and fade out when cut off, which prevents clicks but softens sharp attacks. Nil uses the
	// format's default: 5 ms for XM and IT, and 0 (off) for MOD and S3M.
	VolumeRamp *time.Duration
}

// MaxVolumeRamp is close to the shortest tick, so that a ramp ends before the next one starts.
const MaxVolumeRamp = 10 * time.Millisecond

// AmigaModel is a set of Amiga output filters. With any model, MOD files can turn on the Amiga's
// "LED" low-pass filter with the E00 command.
type AmigaModel int

const (
	// AmigaNone has no filters other than the LED filter.
	AmigaNone AmigaModel = iota
	// AmigaA500 has a low-pass filter at 4.4 kHz and a high-pass filter at 5 Hz.
	AmigaA500
	// AmigaA1200 has a high-pass filter at 5 Hz.
	AmigaA1200
)

// AmigaModelFromName maps names for user interfaces to models.
var AmigaModelFromName = map[string]AmigaModel{
	"none":  AmigaNone,
	"a500":  AmigaA500,
	"a1200": AmigaA1200,
}

// Timing is how MOD files interpret the Fxx command, which depends on the tracker.
type Timing int

const (
	// TimingAuto detects the timing from the file.
	TimingAuto Timing = iota
	// TimingCIA is ProTracker's default: F20 and above set the tempo, and F00 ends the song.
	TimingCIA
	// TimingVBlank is NoiseTracker's timing: the tempo is fixed, F20 and above set the speed,
	// and F00 is ignored.
	TimingVBlank
)

// TimingFromName maps names for user interfaces to timings.
var TimingFromName = map[string]Timing{
	"auto":   TimingAuto,
	"cia":    TimingCIA,
	"vblank": TimingVBlank,
}

// Sequencer advances a song by one tick. Changes it makes to voices and the tempo during Tick
// apply from the next output sample.
type Sequencer interface {
	Tick() error
}

// Player renders a song. Format packages return it so callers can play any format.
type Player interface {
	// Process fills out (one slice per output channel) and returns the frames written. It
	// returns ErrEndOfSong when the song ends.
	Process(out [][]float32) (int, error)
	// Seek moves playback to row of the order list entry order. The song state, such as the
	// tempo and volumes, is the same as when playing from the start, but notes that began
	// earlier don't sound. A row that the song never plays starts with the initial state.
	Seek(order, row int) error
	// SetLogger sets the function that logs rows as they play. Nil turns logging off.
	SetLogger(fn LoggerFunc)
}

// StereoFilter processes the mixed output before the gain is applied.
type StereoFilter interface {
	Filter(left, right float32) (float32, float32)
}

// Mixer renders voices to stereo output, calling a sequencer once per tick.
type Mixer struct {
	voices            []*Voice
	active            []*Voice // voices to mix until the next tick
	stereoWidth       float32
	outputRate        int
	interpolation     Interpolation
	noGainLimit       bool
	gain              float32
	post              StereoFilter
	samplesPerTick    float64
	samplesToNextTick int
	tickFraction      float64 // part of a sample carried over to the next tick
	immediateTempo    bool
	block             block
}

// NewMixer returns a mixer with the given number of voices and tempo. Formats can use more voices than
// channels, since idle voices cost nothing. A nil VolumeRamp option means no ramping, so formats with
// another default have to set it.
func NewMixer(outputRate, voices int, bpm float64, opts *PlayerOptions) (*Mixer, error) {
	if outputRate <= 0 {
		return nil, fmt.Errorf("mixer: invalid output sample rate %d", outputRate)
	}
	if voices < 1 {
		return nil, fmt.Errorf("mixer: invalid voice count %d", voices)
	}
	m := &Mixer{outputRate: outputRate, gain: 1, stereoWidth: 1}
	ramp := 0
	if opts != nil {
		m.interpolation = opts.Interpolation
		m.noGainLimit = opts.NoGainLimit
		if d := opts.VolumeRamp; d != nil {
			if *d < 0 || *d > MaxVolumeRamp {
				return nil, fmt.Errorf("mixer: volume ramp %v is not from 0 to %v", *d, MaxVolumeRamp)
			}
			ramp = int(math.Ceil(d.Seconds() * float64(outputRate)))
		}
	}
	for range voices {
		m.voices = append(m.voices, newVoice(ramp))
	}
	if err := m.SetBPM(bpm); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Mixer) Voice(i int) *Voice {
	return m.voices[i]
}

func (m *Mixer) OutputRate() int {
	return m.outputRate
}

// SetBPM sets the tempo, which determines the tick duration. Called during a tick, it
// changes the length of the next tick, unless SetImmediateTempo is on.
func (m *Mixer) SetBPM(bpm float64) error {
	if !(bpm > 0) || math.IsInf(bpm, 0) {
		return fmt.Errorf("mixer: invalid BPM %v", bpm)
	}
	m.samplesPerTick = float64(m.outputRate) * 60 / (24 * bpm)
	return nil
}

// SetImmediateTempo sets whether a tempo change during a tick also changes the length of that tick.
func (m *Mixer) SetImmediateTempo(on bool) {
	m.immediateTempo = on
}

// SetGain sets the gain applied to the mix.
func (m *Mixer) SetGain(gain float32) {
	m.gain = gain
}

// SetStereoWidth sets how far apart the sides of stereo samples are, from 0 (mono) to 1 (as stored,
// the default).
func (m *Mixer) SetStereoWidth(width float32) {
	m.stereoWidth = width
}

// SetPostFilter sets a filter applied to the mix before the gain. Nil removes it.
func (m *Mixer) SetPostFilter(f StereoFilter) {
	m.post = f
}

// ResetClock makes the next Process call start with a tick.
func (m *Mixer) ResetClock() {
	m.samplesToNextTick = 0
	m.tickFraction = 0
}

// Process fills the two output buffers, calling seq.Tick at the start of each tick. It
// returns the number of samples written and stops at the first error from Tick.
func (m *Mixer) Process(out [][]float32, seq Sequencer) (int, error) {
	if len(out) != 2 {
		return 0, fmt.Errorf("mixer: expected 2 output buffers, got %d", len(out))
	}
	if len(out[0]) != len(out[1]) {
		return 0, fmt.Errorf("mixer: output buffer lengths differ: %d and %d", len(out[0]), len(out[1]))
	}
	for start := 0; start < len(out[0]); {
		if m.samplesToNextTick <= 0 {
			if err := m.tick(seq); err != nil {
				return start, err
			}
			m.startTick()
		}
		n := min(m.samplesToNextTick, len(out[0])-start)
		m.mix(out[0][start:start+n], out[1][start:start+n])
		m.samplesToNextTick -= n
		start += n
	}
	return len(out[0]), nil
}

// tick calls seq.Tick and sets the length of the tick.
func (m *Mixer) tick(seq Sequencer) error {
	samplesPerTick := m.samplesPerTick
	err := seq.Tick()
	if m.immediateTempo {
		samplesPerTick = m.samplesPerTick
	}
	whole, fraction := math.Modf(samplesPerTick + m.tickFraction)
	m.samplesToNextTick = max(1, int(whole))
	m.tickFraction = fraction
	return err
}

// SkipTick runs a tick and moves the voices to its end without output. Formats use it to seek when their
// sequencing depends on which voices are playing.
func (m *Mixer) SkipTick(seq Sequencer) error {
	if err := m.tick(seq); err != nil {
		return err
	}
	for _, v := range m.voices {
		v.skip(m.samplesToNextTick)
	}
	m.samplesToNextTick = 0
	return nil
}

// startTick finds the voices to mix until the next tick. Only a tick starts voices.
func (m *Mixer) startTick() {
	m.active = m.active[:0]
	for _, v := range m.voices {
		if v.playing || (v.fade != nil && v.fade.playing) {
			v.startTick(m.samplesToNextTick)
			m.active = append(m.active, v)
		}
	}
}

// mix fills part of the output.
func (m *Mixer) mix(left, right []float32) {
	clear(left)
	clear(right)
	for _, v := range m.active {
		v.mix(left, right, m.interpolation, m.stereoWidth, &m.block)
		if v.fade != nil && v.fade.playing {
			v.mixFade(left, right, m.interpolation, m.stereoWidth, &m.block)
		}
	}
	if m.post != nil {
		for s := range left {
			left[s], right[s] = m.post.Filter(left[s], right[s])
		}
	}
	m.applyGain(left)
	m.applyGain(right)
}

func (m *Mixer) applyGain(samples []float32) {
	gain := m.gain
	if m.noGainLimit {
		for i := range samples {
			samples[i] *= gain
		}
		return
	}
	for i, v := range samples {
		v *= gain
		if v > clipKnee || v < -clipKnee {
			v = softClip(v)
		}
		samples[i] = v
	}
}

// clipKnee is the level where soft clipping starts.
const clipKnee = float32(0.8)

// softClip applies smooth saturation that is linear for |x| < 0.8 and
// asymptotically approaches ±1 for large inputs, with a continuous derivative at the knee.
func softClip(x float32) float32 {
	const knee = clipKnee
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
