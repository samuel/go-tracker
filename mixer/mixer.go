// Package mixer plays and mixes samples for module music players. Format players own
// sequencing and effects, and set the state of the voices on each tick.
package mixer

import (
	"errors"
	"fmt"
)

var ErrEndOfSong = errors.New("mixer: end of song")

type LoggerFunc func(string, ...any)

type PlayerOptions struct {
	// DefaultPan is how far channels are panned from the center, from 0 (mono) to 256
	// (hard left and right). Nil uses the format's default.
	DefaultPan *int
	// Interpolation if not set defaults to linear.
	Interpolation Interpolation
	// NoGainLimit disables soft clipping. Set to true when the caller will handle out of range samples.
	NoGainLimit bool
	// Loop continues playback when the song jumps back to a row it already played. By default
	// the player returns ErrEndOfSong at that point.
	Loop bool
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
	// Seek moves playback to row of the order list entry order.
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
	outputRate        int
	interpolation     Interpolation
	noGainLimit       bool
	gain              float32
	post              StereoFilter
	samplesPerTick    int
	samplesToNextTick int
}

// NewMixer returns a mixer with the given number of voices and tempo. The first tick runs
// after one tick of output.
func NewMixer(outputRate, voices, bpm int, opts *PlayerOptions) (*Mixer, error) {
	if outputRate <= 0 {
		return nil, fmt.Errorf("mixer: invalid output sample rate %d", outputRate)
	}
	if voices < 1 {
		return nil, fmt.Errorf("mixer: invalid voice count %d", voices)
	}
	m := &Mixer{outputRate: outputRate, gain: 1}
	if opts != nil {
		m.interpolation = opts.Interpolation
		m.noGainLimit = opts.NoGainLimit
	}
	for range voices {
		m.voices = append(m.voices, &Voice{})
	}
	if err := m.SetBPM(bpm); err != nil {
		return nil, err
	}
	m.samplesToNextTick = m.samplesPerTick
	return m, nil
}

func (m *Mixer) Voice(i int) *Voice {
	return m.voices[i]
}

func (m *Mixer) OutputRate() int {
	return m.outputRate
}

// SetBPM sets the tempo, which determines the tick duration. Called during a tick, it
// changes the length of the next tick.
func (m *Mixer) SetBPM(bpm int) error {
	if bpm < 1 {
		return fmt.Errorf("mixer: invalid BPM %d", bpm)
	}
	m.samplesPerTick = m.outputRate * 60 / (24 * bpm)
	return nil
}

// SetGain sets the gain applied to the mix.
func (m *Mixer) SetGain(gain float32) {
	m.gain = gain
}

// SetPostFilter sets a filter applied to the mix before the gain. Nil removes it.
func (m *Mixer) SetPostFilter(f StereoFilter) {
	m.post = f
}

// ResetClock makes the next Process call start with a tick.
func (m *Mixer) ResetClock() {
	m.samplesToNextTick = 0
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
	for s := range out[0] {
		if m.samplesToNextTick <= 0 {
			m.samplesToNextTick = m.samplesPerTick
			if err := seq.Tick(); err != nil {
				return s, err
			}
		}
		m.samplesToNextTick--

		var left, right float32
		for _, v := range m.voices {
			if !v.playing {
				continue
			}
			if v.volume > 0 {
				samp := v.interpolate(m.interpolation) * v.volume
				// The conversions prevent fused multiply-adds, which round differently.
				left += float32(samp * ((1 - v.pan) / 2))
				right += float32(samp * ((v.pan + 1) / 2))
			}
			v.advance()
		}
		if m.post != nil {
			left, right = m.post.Filter(left, right)
		}
		left *= m.gain
		right *= m.gain
		if !m.noGainLimit {
			left = softClip(left)
			right = softClip(right)
		}
		out[0][s] = left
		out[1][s] = right
	}
	return len(out[0]), nil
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
