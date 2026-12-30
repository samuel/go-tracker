package mixer

import (
	"math"

	"samuelks.com/dsp"
)

// Sample is the data of a mono or stereo sample. Right is nil for a mono sample, and otherwise has the
// same length as Left.
type Sample struct {
	Left, Right []float32
}

// Voice plays one sample. It plays a range of a sample and then the loop, which can come from
// a different sample. The mixer advances the position; formats control playback through the
// methods.
type Voice struct {
	sample  Sample
	pos     float64
	end     float64
	looping bool // the current range is the loop
	playing bool

	loopSample Sample
	loopStart  int
	loopEnd    int

	delta     float64
	volume    float32
	leftGain  float32
	rightGain float32

	ramp volumeRamp
	// tickRamp makes volume changes take the whole tick.
	tickRamp bool
	// fade plays the end of the sound that a trigger or stop cut off. It is nil without ramping.
	fade   *Voice
	sinc   *sincCache
	filter filterState
}

// volumeRamp moves the volume of each side to its target over a number of output samples.
type volumeRamp struct {
	length                  int // 0 turns ramping off
	left, right             float32
	targetLeft, targetRight float32
	stepLeft, stepRight     float32
	remaining               int
}

// setTarget starts a ramp of length samples if the target changes.
func (r *volumeRamp) setTarget(left, right float32, length int) {
	if left == r.targetLeft && right == r.targetRight {
		return
	}
	r.targetLeft, r.targetRight = left, right
	r.stepLeft = (left - r.left) / float32(length)
	r.stepRight = (right - r.right) / float32(length)
	r.remaining = length
}

func (r *volumeRamp) advance() {
	if r.remaining == 0 {
		return
	}
	r.remaining--
	if r.remaining == 0 {
		r.left, r.right = r.targetLeft, r.targetRight
		return
	}
	r.left += r.stepLeft
	r.right += r.stepRight
}

func newVoice(rampLength int) *Voice {
	v := &Voice{ramp: volumeRamp{length: rampLength}}
	if rampLength > 0 {
		v.fade = &Voice{}
	}
	return v
}

// Reset returns the voice to its initial state.
func (v *Voice) Reset() {
	fade := v.fade
	if fade != nil {
		fade.playing = false
	}
	*v = Voice{ramp: volumeRamp{length: v.ramp.length}, fade: fade, sinc: v.sinc}
}

// cut makes the voice silent. With ramping, the sound that was playing fades out.
func (v *Voice) cut() {
	if v.fade == nil {
		return
	}
	// Several cuts in a tick must keep the sound that was heard before the first.
	if v.playing && (v.ramp.left != 0 || v.ramp.right != 0) {
		sinc := v.fade.sinc
		*v.fade = *v
		v.fade.fade = nil
		v.fade.sinc = sinc
		v.fade.ramp.setTarget(0, 0, v.ramp.length)
	}
	v.ramp = volumeRamp{length: v.ramp.length}
}

// Trigger starts playing sample from start until end, followed by the loop. Arguments are
// clamped so that start is at least 0 and end is at least start. Call it before setting the loop,
// delta, and filter of the new sound, because the old ones apply to the sound that fades out. The new
// sound has no filter.
func (v *Voice) Trigger(sample Sample, start, end int) {
	v.cut()
	v.filter = filterState{}
	start = max(start, 0)
	end = max(end, start)
	v.sample = sample
	v.pos = float64(start)
	v.end = float64(end)
	v.looping = false
	v.playing = end > start
}

// Continue changes what the voice plays without a break: the sound goes on from pos in sample, up to end
// and then the loop. The volume, delta, and filter stay the same. Set the new loop after it.
func (v *Voice) Continue(sample Sample, pos float64, end int) {
	v.sample = sample
	v.pos = max(pos, 0)
	v.end = float64(end)
	v.looping = false
	v.playing = v.pos < v.end
}

// SetLoop sets the loop that plays when the current range ends. An empty sample or
// range means no loop, and the range is clamped to the sample. If the loop is playing and
// changes, the old loop finishes its current pass first.
func (v *Voice) SetLoop(sample Sample, start, end int) {
	start = max(start, 0)
	end = min(end, len(sample.Left))
	if start >= end {
		sample, start, end = Sample{}, 0, 0
	}
	if v.looping && (!sameSlice(sample.Left, v.loopSample.Left) || start != v.loopStart || end != v.loopEnd) {
		v.looping = false
	}
	v.loopSample, v.loopStart, v.loopEnd = sample, start, end
}

// PlayLoop starts the loop if the voice has stopped and has a loop.
func (v *Voice) PlayLoop() {
	if v.playing || v.loopSample.Left == nil {
		return
	}
	v.cut()
	v.sample = v.loopSample
	v.pos = float64(v.loopStart)
	v.end = float64(v.loopEnd)
	v.looping = true
	v.playing = true
}

// Stop stops playback.
func (v *Voice) Stop() {
	v.cut()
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

// SetTickRamp sets whether volume and gain changes take the whole tick instead of
// PlayerOptions.VolumeRamp. It has no effect if ramping is off.
func (v *Voice) SetTickRamp(on bool) {
	v.tickRamp = on
}

// SetGains sets the gain of each side, which is multiplied by the volume. A negative gain inverts the
// side. A mono sample plays on both sides, and each side of a stereo sample on its own.
func (v *Voice) SetGains(left, right float32) {
	v.leftGain, v.rightGain = left, right
}

// LinearPan returns the gains for a pan from -1 (left) to 1 (right). They add up to 1.
func LinearPan(pan float32) (left, right float32) {
	pan = max(-1, min(1, pan))
	return (1 - pan) / 2, (pan + 1) / 2
}

// SetPos moves the playback position within the current range.
func (v *Voice) SetPos(pos float64) {
	v.pos = pos
}

func (v *Voice) Playing() bool  { return v.playing }
func (v *Voice) Looping() bool  { return v.looping }
func (v *Voice) Pos() float64   { return v.pos }
func (v *Voice) End() float64   { return v.end }
func (v *Voice) Sample() Sample { return v.sample }
func (v *Voice) Delta() float64 { return v.delta }
func (v *Voice) Loop() (Sample, int, int) {
	return v.loopSample, v.loopStart, v.loopEnd
}
func (v *Voice) Gains() (left, right float32) { return v.leftGain, v.rightGain }

func sameSlice(a, b []float32) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// startTick applies the changes that a tick made to the volume and gains. The tick has the given number
// of output samples.
func (v *Voice) startTick(samples int) {
	if v.ramp.length > 0 {
		length := v.ramp.length
		if v.tickRamp {
			length = samples
		}
		v.ramp.setTarget(v.volume*v.leftGain, v.volume*v.rightGain, length)
	}
}

// mix adds the voice to the output and moves the position. Width narrows stereo samples, from 1 (as
// stored) to 0 (mono).
func (v *Voice) mix(left, right []float32, mode Interpolation, width float32) {
	ramping := v.ramp.length > 0
	if v.filter.active {
		v.mixFiltered(left, right, mode, width)
		return
	}
	for s := range left {
		if !v.playing {
			return
		}
		if ramping {
			v.ramp.advance()
			if v.ramp.left != 0 || v.ramp.right != 0 {
				l, r := v.interpolateStereo(mode, width)
				left[s] += l * v.ramp.left
				right[s] += r * v.ramp.right
			}
		} else if v.volume > 0 {
			l, r := v.interpolateStereo(mode, width)
			// The conversions prevent fused multiply-adds, which round differently.
			left[s] += float32(l * v.volume * v.leftGain)
			right[s] += float32(r * v.volume * v.rightGain)
		}
		v.advance()
	}
}

// mixFiltered is mix for a voice with a filter, which also runs while the voice is silent.
func (v *Voice) mixFiltered(left, right []float32, mode Interpolation, width float32) {
	ramping := v.ramp.length > 0
	for s := range left {
		if !v.playing {
			return
		}
		l, r := v.interpolateStereo(mode, width)
		l, r = v.filter.apply(l, r)
		if ramping {
			v.ramp.advance()
			left[s] += l * v.ramp.left
			right[s] += r * v.ramp.right
		} else {
			left[s] += l * v.volume * v.leftGain
			right[s] += r * v.volume * v.rightGain
		}
		v.advance()
	}
}

// mixFade adds the sound that is fading out to the output.
func (v *Voice) mixFade(left, right []float32, mode Interpolation, width float32) {
	f := v.fade
	n := min(len(left), f.ramp.remaining)
	f.mix(left[:n], right[:n], mode, width)
	if f.ramp.remaining == 0 {
		f.playing = false
	}
}

// advance moves the playback position by one output sample, continuing into the loop when
// the current range ends.
func (v *Voice) advance() {
	v.pos += v.delta
	if v.pos < v.end {
		return
	}
	if v.loopSample.Left == nil {
		v.playing = false
		return
	}
	over := v.pos - v.end
	length := float64(v.loopEnd - v.loopStart)
	if over >= length {
		over = math.Mod(over, length)
	}
	v.sample = v.loopSample
	v.pos = float64(v.loopStart) + over
	v.end = float64(v.loopEnd)
	v.looping = true
}

// skip moves the playback position by a number of output samples.
func (v *Voice) skip(samples int) {
	if !v.playing || samples <= 0 {
		return
	}
	v.pos += v.delta * float64(samples-1)
	v.advance()
}

// at returns point i of the current range of data, continuing into the loop. Data and loop are the
// same side of the voice's samples.
func (v *Voice) at(data, loop []float32, i int) float32 {
	if end := int(v.end); i >= end {
		if loop == nil {
			return 0
		}
		return loop[v.loopStart+(i-end)%(v.loopEnd-v.loopStart)]
	}
	if v.looping && i < v.loopStart {
		i = v.loopEnd - 1 - (v.loopStart-1-i)%(v.loopEnd-v.loopStart)
	}
	if i < 0 || i >= len(data) {
		return 0
	}
	return data[i]
}

// gather fills buf with the points starting at first.
func (v *Voice) gather(buf, data, loop []float32, first int) {
	if first >= 0 && first+len(buf) <= int(v.end) && first+len(buf) <= len(data) &&
		(!v.looping || first >= v.loopStart) {
		copy(buf, data[first:])
		return
	}
	for k := range buf {
		buf[k] = v.at(data, loop, first+k)
	}
}

// interpolateStereo returns the value of each side at the current position.
func (v *Voice) interpolateStereo(mode Interpolation, width float32) (left, right float32) {
	left = v.interpolate(mode, v.sample.Left, v.loopSample.Left)
	if v.sample.Right == nil && v.loopSample.Right == nil {
		return left, left
	}
	// The sample and its loop can come from different instruments. A mono one plays on both sides.
	data, loop := v.sample.Right, v.loopSample.Right
	if data == nil {
		data = v.sample.Left
	}
	if loop == nil {
		loop = v.loopSample.Left
	}
	right = v.interpolate(mode, data, loop)
	if width != 1 {
		mid, side := (left+right)/2, (left-right)/2*width
		return mid + side, mid - side
	}
	return left, right
}

// interpolate returns the value of one side at the current position. Points past the end of the
// current range come from the loop, and points before the start of a playing loop wrap to
// its end. Points outside the sample are silent.
func (v *Voice) interpolate(mode Interpolation, data, loop []float32) float32 {
	fl := math.Floor(v.pos)
	n := int(fl)
	frac := v.pos - fl
	switch mode {
	case ZeroHold:
		return v.at(data, loop, n)
	case Hermite: // 4-point, 3rd-order Hermite (x-form)
		var buf [4]float32
		v.gather(buf[:], data, loop, n-1)
		return dsp.InterpHermite4p3o(buf[:], 1+float32(frac))
	case Optimal:
		var buf [6]float32
		v.gather(buf[:], data, loop, n-2)
		return dsp.InterpOptimal2x6p5o(buf[:], 2+float32(frac))
	case Sinc:
		var buf [sincTaps]float32
		v.gather(buf[:], data, loop, n-(sincHalf-1))
		phase := sinc.PhaseIndex(frac)
		if v.delta > 1 {
			if v.sinc == nil {
				v.sinc = &sincCache{}
			}
			return sinc.Apply(buf[:], v.sinc.coeffs(v.delta, phase))
		}
		return sinc.Apply(buf[:], sinc.PhaseCoeffs(phase))
	default:
		var buf [2]float32
		v.gather(buf[:], data, loop, n)
		return dsp.InterpLinear(buf[:], float32(frac))
	}
}

// sincCache holds the sinc coefficients for a delta above 1, where the cutoff is lowered to
// prevent aliases. Each phase is calculated when it is first used.
type sincCache struct {
	delta float64
	valid [sincPhases]bool
	taps  [sincPhases][sincTaps]float32
}

func (c *sincCache) coeffs(delta float64, phase int) []float32 {
	if delta != c.delta {
		c.delta = delta
		clear(c.valid[:])
	}
	taps := c.taps[phase][:]
	if !c.valid[phase] {
		sinc.DownsampleCoeffs(taps, phase, sincCutoff/delta)
		c.valid[phase] = true
	}
	return taps
}
