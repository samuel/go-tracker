package mixer

import (
	"math"

	"samuelks.com/dsp"
)

// Voice plays one sample. It plays a range of a sample and then the loop, which can come from
// a different sample. The mixer advances the position; formats control playback through the
// methods.
type Voice struct {
	sample  []float32
	pos     float64
	end     float64
	looping bool // the current range is the loop
	playing bool

	loopSample []float32
	loopStart  int
	loopEnd    int

	delta  float64
	volume float32
	pan    float32
}

// Reset returns the voice to its initial state.
func (v *Voice) Reset() {
	*v = Voice{}
}

// Trigger starts playing sample from start until end, followed by the loop. Arguments are
// clamped so that start is at least 0 and end is at least start.
func (v *Voice) Trigger(sample []float32, start, end int) {
	start = max(start, 0)
	end = max(end, start)
	v.sample = sample
	v.pos = float64(start)
	v.end = float64(end)
	v.looping = false
	v.playing = end > start
}

// SetLoop sets the loop that plays when the current range ends. A nil sample or an empty
// range means no loop, and the range is clamped to the sample. If the loop is playing and
// changes, the old loop finishes its current pass first.
func (v *Voice) SetLoop(sample []float32, start, end int) {
	start = max(start, 0)
	end = min(end, len(sample))
	if sample == nil || start >= end {
		sample, start, end = nil, 0, 0
	}
	if v.looping && (!sameSlice(sample, v.loopSample) || start != v.loopStart || end != v.loopEnd) {
		v.looping = false
	}
	v.loopSample, v.loopStart, v.loopEnd = sample, start, end
}

// PlayLoop starts the loop if the voice has stopped and has a loop.
func (v *Voice) PlayLoop() {
	if v.playing || v.loopSample == nil {
		return
	}
	v.sample = v.loopSample
	v.pos = float64(v.loopStart)
	v.end = float64(v.loopEnd)
	v.looping = true
	v.playing = true
}

// Stop stops playback.
func (v *Voice) Stop() {
	v.playing = false
}

// SetDelta sets the playback rate in sample points per output sample.
func (v *Voice) SetDelta(delta float64) {
	v.delta = delta
}

// SetVolume sets the volume from 0 to 1.
func (v *Voice) SetVolume(volume float32) {
	v.volume = volume
}

// SetPan sets the panning from -1 (left) to 1 (right).
func (v *Voice) SetPan(pan float32) {
	v.pan = max(-1, min(1, pan))
}

// SetPos moves the playback position within the current range.
func (v *Voice) SetPos(pos float64) {
	v.pos = pos
}

func (v *Voice) Playing() bool     { return v.playing }
func (v *Voice) Looping() bool     { return v.looping }
func (v *Voice) Pos() float64      { return v.pos }
func (v *Voice) End() float64      { return v.end }
func (v *Voice) Sample() []float32 { return v.sample }
func (v *Voice) Delta() float64    { return v.delta }
func (v *Voice) Pan() float32      { return v.pan }
func (v *Voice) Loop() ([]float32, int, int) {
	return v.loopSample, v.loopStart, v.loopEnd
}

func sameSlice(a, b []float32) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// advance moves the playback position by one output sample, continuing into the loop when
// the current range ends.
func (v *Voice) advance() {
	v.pos += v.delta
	if v.pos < v.end {
		return
	}
	if v.loopSample == nil {
		v.playing = false
		return
	}
	over := v.pos - v.end
	length := float64(v.loopEnd - v.loopStart)
	for over >= length {
		over -= length
	}
	v.sample = v.loopSample
	v.pos = float64(v.loopStart) + over
	v.end = float64(v.loopEnd)
	v.looping = true
}

// at returns sample point i of the current range, continuing into the loop.
func (v *Voice) at(i int) float32 {
	if end := int(v.end); i >= end {
		if v.loopSample == nil {
			return 0
		}
		return v.loopSample[v.loopStart+(i-end)%(v.loopEnd-v.loopStart)]
	}
	if v.looping && i < v.loopStart {
		i = v.loopEnd - 1 - (v.loopStart-1-i)%(v.loopEnd-v.loopStart)
	}
	if i < 0 || i >= len(v.sample) {
		return 0
	}
	return v.sample[i]
}

// gather fills buf with the sample points starting at first.
func (v *Voice) gather(buf []float32, first int) {
	if first >= 0 && first+len(buf) <= int(v.end) && first+len(buf) <= len(v.sample) &&
		(!v.looping || first >= v.loopStart) {
		copy(buf, v.sample[first:])
		return
	}
	for k := range buf {
		buf[k] = v.at(first + k)
	}
}

// interpolate returns the sample value at the current position. Points past the end of the
// current range come from the loop, and points before the start of a playing loop wrap to
// its end. Points outside the sample are silent.
func (v *Voice) interpolate(mode Interpolation) float32 {
	fl := math.Floor(v.pos)
	n := int(fl)
	frac := v.pos - fl
	switch mode {
	case ZeroHold:
		return v.at(int(math.Floor(v.pos + 0.5)))
	case Hermite: // 4-point, 3rd-order Hermite (x-form)
		var buf [4]float32
		v.gather(buf[:], n-1)
		return dsp.InterpHermite4p3o(buf[:], 1+float32(frac))
	case Optimal:
		var buf [6]float32
		v.gather(buf[:], n-2)
		return dsp.InterpOptimal2x6p5o(buf[:], 2+float32(frac))
	case Sinc:
		var buf [sincTaps]float32
		v.gather(buf[:], n-(sincHalf-1))
		phase := sinc.PhaseIndex(frac)
		if v.delta > 1 {
			// Downsampling: lower the cutoff with the decimation ratio.
			var down [sincTaps]float32
			sinc.DownsampleCoeffs(down[:], phase, sincCutoff/v.delta)
			return sinc.Apply(buf[:], down[:])
		}
		return sinc.Apply(buf[:], sinc.PhaseCoeffs(phase))
	default:
		var buf [2]float32
		v.gather(buf[:], n)
		return dsp.InterpLinear(buf[:], float32(frac))
	}
}
