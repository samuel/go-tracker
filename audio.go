package main

import (
	"sync/atomic"
	"time"

	"github.com/gordonklaus/portaudio"
)

const (
	nChannels        = 2
	outputSampleRate = 44100
	// callbackFrames is the PortAudio frames-per-callback.
	callbackFrames = 1024
	// ringFrames is the pre-render ring buffer size in frames.
	// ~371 ms at 44100 Hz — enough to absorb any GC pause or OS scheduling jitter.
	// Must be a power of 2 for the fast (pos & mask) index calculation.
	ringFrames = 1 << 14 // 16384 frames
	// renderChunk is how many frames the render goroutine produces per iteration.
	renderChunk = 256
)

type source interface {
	Process(samplesOut [][]float32) (int, error)
}

// Engine streams audio from a source to the default output device.
// It decouples rendering (Option B) from the real-time audio callback so that
// GC pauses and OS scheduling jitter cannot cause audible dropouts.
type Engine struct {
	done       chan error
	stopRender chan struct{}
	source     source
	errChan    chan error

	// SPSC ring buffer: the render goroutine writes, the audio callback reads.
	// Indexed by (pos & ringMask) to avoid modulo.
	ringBuf  [nChannels][]float32
	writePos int64 // atomic: total frames committed to the ring buffer
	readPos  int64 // atomic: total frames consumed from the ring buffer

	// stagingBuf is pre-allocated once and reused by the render goroutine so
	// that the hot render path makes zero heap allocations.
	stagingBuf [nChannels][]float32
}

const ringMask = ringFrames - 1

func NewEngine(src source) *Engine {
	e := &Engine{
		done:       make(chan error),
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

// processAudio is the PortAudio real-time callback. It must not block or allocate.
// With the ring buffer in place it is just an atomic read + slice copy (~1 µs).
func (e *Engine) processAudio(_, out [][]float32) {
	need := len(out[0])
	avail := int(atomic.LoadInt64(&e.writePos) - atomic.LoadInt64(&e.readPos))
	if avail < need {
		// Buffer underrun: the render goroutine fell behind (e.g. first-call startup).
		// Write silence so the callback returns cleanly.
		for i := range out[0] {
			out[0][i] = 0
			out[1][i] = 0
		}
		return
	}
	rp := int(atomic.LoadInt64(&e.readPos))
	for i := range need {
		idx := (rp + i) & ringMask
		out[0][i] = e.ringBuf[0][idx]
		out[1][i] = e.ringBuf[1][idx]
	}
	atomic.AddInt64(&e.readPos, int64(need))
}

// runRender runs in a dedicated goroutine, continuously rendering audio into
// the ring buffer ahead of playback. It can be freely preempted by the GC or
// the OS scheduler without affecting the audio callback.
func (e *Engine) runRender() {
	staging := e.stagingBuf[:]
	for {
		select {
		case <-e.stopRender:
			return
		default:
		}

		// Back off when the ring buffer is nearly full so we don't overwrite
		// frames the callback hasn't read yet.
		for int(atomic.LoadInt64(&e.writePos)-atomic.LoadInt64(&e.readPos)) > ringFrames-renderChunk {
			select {
			case <-e.stopRender:
				return
			default:
				time.Sleep(time.Millisecond)
			}
		}

		n, err := e.source.Process(staging)
		if n > 0 {
			wp := int(atomic.LoadInt64(&e.writePos))
			for i := range n {
				idx := (wp + i) & ringMask
				e.ringBuf[0][idx] = staging[0][i]
				e.ringBuf[1][idx] = staging[1][i]
			}
			// Publish the new frames with a release store so the callback sees
			// all ring-buffer writes before it sees the updated writePos.
			atomic.AddInt64(&e.writePos, int64(n))
		}
		if err != nil {
			select {
			case e.errChan <- err:
			default:
			}
			return
		}
	}
}

func (e *Engine) Start() error {
	stream, err := portaudio.OpenDefaultStream(0, nChannels, outputSampleRate, callbackFrames, e.processAudio)
	if err != nil {
		return err
	}
	errc := make(chan error)
	go func() {
		err = stream.Start()
		errc <- err
		if err != nil {
			return
		}
		go e.runRender()
		<-e.done
		close(e.stopRender)
		err = stream.Stop()
		if err == nil {
			err = stream.Close()
		}
		e.done <- err
	}()
	return <-errc
}

func (e *Engine) Stop() error {
	if e.done == nil {
		return nil
	}
	e.done <- nil
	err := <-e.done
	e.done = nil
	return err
}