package main

import (
	"encoding/binary"
	"io"
	"math"
	"sync/atomic"
	"time"

	"github.com/ebitengine/oto/v3"
)

const (
	nChannels        = 2
	outputSampleRate = 44100
	// ringFrames is the pre-render ring buffer size in frames.
	// ~371 ms at 44100 Hz — enough to absorb any GC pause or OS scheduling jitter.
	// Must be a power of 2 for the fast (pos & mask) index calculation.
	ringFrames = 1 << 14 // 16384 frames
	// renderChunk is how many frames the render goroutine produces per iteration.
	renderChunk = 256
)

const ringMask = ringFrames - 1

type source interface {
	Process(samplesOut [][]float32) (int, error)
}

// Engine streams audio from a source to the default output device.
// It decouples rendering from the oto read path so that GC pauses and
// OS scheduling jitter cannot cause audible dropouts.
type Engine struct {
	stopRender chan struct{}
	source     source
	errChan    chan error
	otoCtx     *oto.Context
	player     *oto.Player

	// SPSC ring buffer: the render goroutine writes, the oto reader reads.
	// Indexed by (pos & ringMask) to avoid modulo.
	ringBuf  [nChannels][]float32
	writePos atomic.Int64 // total frames committed to the ring buffer
	readPos  atomic.Int64 // total frames consumed from the ring buffer
	// sourceDone is set when the source returns an error, after its last frames are committed.
	sourceDone atomic.Bool

	// stagingBuf is pre-allocated once and reused by the render goroutine so
	// that the hot render path makes zero heap allocations.
	stagingBuf [nChannels][]float32
}

func NewEngine(src source) *Engine {
	e := &Engine{
		stopRender: make(chan struct{}),
		source:     src,
		errChan:    make(chan error, 1),
	}
	for i := range e.ringBuf {
		e.ringBuf[i] = make([]float32, ringFrames)
	}
	for i := range e.stagingBuf {
		e.stagingBuf[i] = make([]float32, renderChunk)
	}
	return e
}

// Read implements io.Reader for the oto player. It produces interleaved
// little-endian float32 samples (L, R per frame). Called from oto's internal
// goroutine; blocks briefly when the ring buffer is drained.
func (e *Engine) Read(p []byte) (int, error) {
	const bytesPerFrame = nChannels * 4 // float32 = 4 bytes
	frames := len(p) / bytesPerFrame
	if frames == 0 {
		return 0, nil
	}

	// Block until at least one frame is ready, then return however many are
	// available (partial read). oto's mux loops until its buffer is full, so
	// partial reads are fine and avoid a deadlock when the requested byte count
	// exceeds the ring buffer capacity.
	for {
		avail := int(e.writePos.Load() - e.readPos.Load())
		if avail > 0 {
			if avail < frames {
				frames = avail
			}
			break
		}
		if e.sourceDone.Load() && e.writePos.Load() == e.readPos.Load() {
			return 0, io.EOF
		}
		select {
		case <-e.stopRender:
			return 0, io.EOF
		default:
			time.Sleep(time.Millisecond)
		}
	}

	rp := int(e.readPos.Load())
	for i := range frames {
		idx := (rp + i) & ringMask
		off := i * bytesPerFrame
		binary.LittleEndian.PutUint32(p[off:], math.Float32bits(e.ringBuf[0][idx]))
		binary.LittleEndian.PutUint32(p[off+4:], math.Float32bits(e.ringBuf[1][idx]))
	}
	e.readPos.Add(int64(frames))
	return frames * bytesPerFrame, nil
}

// runRender runs in a dedicated goroutine, continuously rendering audio into
// the ring buffer ahead of playback. It can be freely preempted by the GC or
// the OS scheduler without affecting the oto read path.
func (e *Engine) runRender() {
	staging := e.stagingBuf[:]
	for {
		select {
		case <-e.stopRender:
			return
		default:
		}

		// Back off when the ring buffer is nearly full so we don't overwrite
		// frames the reader hasn't consumed yet.
		for int(e.writePos.Load()-e.readPos.Load()) > ringFrames-renderChunk {
			select {
			case <-e.stopRender:
				return
			default:
				time.Sleep(time.Millisecond)
			}
		}

		n, err := e.source.Process(staging)
		if n > 0 {
			wp := int(e.writePos.Load())
			for i := range n {
				idx := (wp + i) & ringMask
				e.ringBuf[0][idx] = staging[0][i]
				e.ringBuf[1][idx] = staging[1][i]
			}
			e.writePos.Add(int64(n))
		}
		if err != nil {
			e.sourceDone.Store(true)
			select {
			case e.errChan <- err:
			default:
			}
			return
		}
	}
}

func (e *Engine) Start() error {
	op := &oto.NewContextOptions{
		SampleRate:   outputSampleRate,
		ChannelCount: nChannels,
		Format:       oto.FormatFloat32LE,
	}
	ctx, ready, err := oto.NewContext(op)
	if err != nil {
		return err
	}
	<-ready
	e.otoCtx = ctx
	e.player = ctx.NewPlayer(e)
	go e.runRender()
	e.player.Play()
	return nil
}

// Drained returns a channel that is closed once the source has ended and all of its
// audio has been played.
func (e *Engine) Drained() <-chan struct{} {
	ch := make(chan struct{})
	player := e.player
	go func() {
		defer close(ch)
		for player.IsPlaying() {
			time.Sleep(10 * time.Millisecond)
		}
	}()
	return ch
}

func (e *Engine) Stop() {
	if e.player == nil {
		return
	}
	close(e.stopRender)
	e.player.Pause()
	e.player = nil
}
