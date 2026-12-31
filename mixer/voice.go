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

// addTo adds l and r to the output while the volume moves, for up to the remaining number of samples.
func (r *volumeRamp) addTo(outLeft, outRight, inLeft, inRight []float32) {
	if len(outLeft) == 0 {
		return
	}
	r.remaining -= len(outLeft)
	last := len(outLeft)
	if r.remaining == 0 {
		last-- // at the target, without the rounding errors of the steps
	}
	left, right, stepLeft, stepRight := r.left, r.right, r.stepLeft, r.stepRight
	outRight, inLeft, inRight = outRight[:len(outLeft)], inLeft[:len(outLeft)], inRight[:len(outLeft)]
	for i := range outLeft[:last] {
		left += stepLeft
		right += stepRight
		outLeft[i] += inLeft[i] * left
		outRight[i] += inRight[i] * right
	}
	if r.remaining == 0 {
		left, right = r.targetLeft, r.targetRight
		outLeft[last] += inLeft[last] * left
		outRight[last] += inRight[last] * right
	}
	r.left, r.right = left, right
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

// blockSize is the number of output samples that a voice renders at a time.
const blockSize = 256

// block has the interpolated output of a voice.
type block struct {
	left, right [blockSize]float32
}

// mix adds the voice to the output and moves the position. Width narrows stereo samples, from 1 (as
// stored) to 0 (mono).
func (v *Voice) mix(left, right []float32, mode Interpolation, width float32, buf *block) {
	for len(left) > 0 && v.playing {
		n := min(len(left), blockSize)
		if v.silent() && !v.filter.active {
			v.advanceSilent(n)
		} else {
			l, r := buf.left[:n], buf.left[:n]
			if v.sample.Right != nil || v.loopSample.Right != nil {
				r = buf.right[:n]
			}
			// The rest of the output gets nothing if the sample ends.
			n = v.read(l, r, mode, width)
			l, r = l[:n], r[:n]
			if v.filter.active {
				// A filter also runs while the voice is silent.
				l, r = v.filter.process(l, r, buf)
			}
			v.addTo(left[:n], right[:n], l, r)
		}
		left, right = left[n:], right[n:]
	}
}

// silent reports whether the volume is zero until the next tick.
func (v *Voice) silent() bool {
	if v.ramp.length > 0 {
		return v.ramp.remaining == 0 && v.ramp.left == 0 && v.ramp.right == 0
	}
	return !(v.volume > 0)
}

// addTo adds l and r to the output at the voice's volume. L and r can be the same.
func (v *Voice) addTo(left, right, l, r []float32) {
	if v.ramp.length == 0 {
		volume, leftGain, rightGain := v.volume, v.leftGain, v.rightGain
		right, l, r = right[:len(left)], l[:len(left)], r[:len(left)]
		for i := range left {
			// The conversions prevent fused multiply-adds, which round differently.
			left[i] += float32(l[i] * volume * leftGain)
			right[i] += float32(r[i] * volume * rightGain)
		}
		return
	}
	n := min(len(left), v.ramp.remaining)
	v.ramp.addTo(left[:n], right[:n], l[:n], r[:n])
	left, right, l, r = left[n:], right[n:], l[n:], r[n:]
	leftGain, rightGain := v.ramp.left, v.ramp.right
	right, l, r = right[:len(left)], l[:len(left)], r[:len(left)]
	for i := range left {
		left[i] += l[i] * leftGain
		right[i] += r[i] * rightGain
	}
}

// read fills left and right with the interpolated sample and moves the position. For a mono voice both
// are the same slice. It returns the number of samples, which is less than the length if the voice stops.
func (v *Voice) read(left, right []float32, mode Interpolation, width float32) int {
	stereo := &left[0] != &right[0]
	for n := 0; n < len(left); {
		if count := v.readInside(left[n:], right[n:], stereo, mode); count > 0 {
			if stereo && width != 1 {
				narrow(left[n:n+count], right[n:n+count], width)
			}
			n += count
			v.wrap()
		} else {
			// The points around the position continue into the loop, or are outside the sample.
			l, r := v.interpolateStereo(mode, width)
			left[n] = l
			if stereo {
				right[n] = r
			}
			n++
			v.advance()
		}
		if !v.playing {
			return n
		}
	}
	return len(left)
}

// readInside is read for as long as all points that the interpolation needs are in the current range. It
// returns the number of samples, and leaves the position past the end of the range if it gets there.
func (v *Voice) readInside(left, right []float32, stereo bool, mode Interpolation) int {
	start := 0
	if v.looping {
		start = v.loopStart
	}
	before, points := mode.window()
	if !(v.pos >= float64(start+before) && v.delta >= 0) {
		return 0
	}
	data := v.sample.Left[:min(int(v.end), len(v.sample.Left))]
	if !stereo {
		var n int
		n, v.pos = v.readSide(left, data, mode, before, points)
		return n
	}
	other := v.sample.Right
	if other == nil {
		other = v.sample.Left
	}
	other = other[:len(data)]
	v.readSide(right, other, mode, before, points)
	var n int
	n, v.pos = v.readSide(left, data, mode, before, points)
	return n
}

// readSide interpolates data from the current position until the points that it needs are past the end. It
// returns the number of samples and the new position.
func (v *Voice) readSide(dst, data []float32, mode Interpolation, before, points int) (int, float64) {
	if mode == Linear {
		return readLinear(dst, data, v.pos, v.delta)
	}
	pos := v.pos
	for i := range dst {
		n := int(pos)
		first := n - before
		if first < 0 || first > len(data)-points {
			return i, pos
		}
		dst[i] = v.interpolatePoints(mode, data[first:first+points], pos-float64(n))
		pos += v.delta
	}
	return len(dst), pos
}

func readLinear(dst, data []float32, pos, delta float64) (int, float64) {
	for i := range dst {
		n := int(pos)
		next := n + 1
		if uint(n) >= uint(len(data)) || uint(next) >= uint(len(data)) {
			return i, pos
		}
		a := data[n]
		dst[i] = a + float32(pos-float64(n))*(data[next]-a)
		pos += delta
	}
	return len(dst), pos
}

// narrow moves the sides of a stereo signal together. A width of 0 makes it mono.
func narrow(left, right []float32, width float32) {
	for i, l := range left {
		r := right[i]
		mid, side := (l+r)/2, (l-r)/2*width
		left[i], right[i] = mid+side, mid-side
	}
}

// advanceSilent moves the position by a number of output samples.
func (v *Voice) advanceSilent(n int) {
	for n > 0 && v.playing {
		pos, delta, end := v.pos, v.delta, v.end
		for n > 0 {
			pos += delta
			n--
			if !(pos < end) {
				break
			}
		}
		v.pos = pos
		v.wrap()
	}
}

// mixFade adds the sound that is fading out to the output.
func (v *Voice) mixFade(left, right []float32, mode Interpolation, width float32, buf *block) {
	f := v.fade
	n := min(len(left), f.ramp.remaining)
	f.mix(left[:n], right[:n], mode, width, buf)
	if f.ramp.remaining == 0 {
		f.playing = false
	}
}

// advance moves the playback position by one output sample, continuing into the loop when
// the current range ends.
func (v *Voice) advance() {
	v.pos += v.delta
	v.wrap()
}

// wrap continues into the loop, or stops, if the position is past the end of the current range.
func (v *Voice) wrap() {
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
	before, points := mode.window()
	var buf [sincTaps]float32
	v.gather(buf[:points], data, loop, int(fl)-before)
	return v.interpolatePoints(mode, buf[:points], v.pos-fl)
}

// interpolatePoints interpolates between points, which are the ones that Interpolation.window describes,
// at a fraction past the point at the position.
func (v *Voice) interpolatePoints(mode Interpolation, points []float32, frac float64) float32 {
	switch mode {
	case ZeroHold:
		return points[0]
	case Hermite: // 4-point, 3rd-order Hermite (x-form)
		return dsp.InterpHermite4p3o(points, 1+float32(frac))
	case Optimal:
		return dsp.InterpOptimal2x6p5o(points, 2+float32(frac))
	case Sinc:
		phase := sinc.PhaseIndex(frac)
		if v.delta > 1 {
			if v.sinc == nil {
				v.sinc = &sincCache{}
			}
			return sinc.Apply(points, v.sinc.coeffs(v.delta, phase))
		}
		return sinc.Apply(points, sinc.PhaseCoeffs(phase))
	default:
		return points[0] + float32(frac)*(points[1]-points[0])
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
