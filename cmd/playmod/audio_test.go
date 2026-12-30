package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samuel/gomod/mixer"
)

// countSource outputs the frame number on the left and its negation on the right. It fills
// at most block frames at a time and returns err after end frames.
type countSource struct {
	block, end, pos int
	err             error
}

func (s *countSource) Process(out [][]float32) (int, error) {
	n := min(len(out[0]), s.block, s.end-s.pos)
	for i := range n {
		out[0][i], out[1][i] = float32(s.pos), -float32(s.pos)
		s.pos++
	}
	if s.pos == s.end {
		return n, s.err
	}
	return n, nil
}

// fakeOutput stands in for the audio player. It reads size bytes at a time.
type fakeOutput struct {
	r       io.Reader
	size    int
	playing atomic.Bool
	data    []byte // valid when playing is false
	err     error
}

func (o *fakeOutput) Play() {
	o.playing.Store(true)
	go func() {
		defer o.playing.Store(false)
		buf := make([]byte, o.size)
		for {
			n, err := o.r.Read(buf)
			o.data = append(o.data, buf[:n]...)
			if err != nil {
				return
			}
		}
	}()
}

func (o *fakeOutput) Pause()          {}
func (o *fakeOutput) IsPlaying() bool { return o.playing.Load() }
func (o *fakeOutput) Err() error      { return o.err }

type fakeDevice struct{ err error }

func (d fakeDevice) Err() error { return d.err }

// stopEngine stops the engine and gives its goroutines time to notice. The synctest bubble fails the
// test if any are left.
func stopEngine(e *Engine) {
	e.Stop()
	time.Sleep(time.Second)
}

func TestEnginePlaysToEnd(t *testing.T) {
	const frames = 3*ringFrames + 123
	for _, tt := range []struct{ block, size int }{
		{renderChunk, 4096},
		{100, 8},                 // short blocks and one frame per read
		{77, 1001},               // reads that aren't a whole number of frames
		{renderChunk, 1 << 20},   // reads larger than the ring buffer
		{1, 8 * renderChunk * 2}, // a slow source
	} {
		synctest.Test(t, func(t *testing.T) {
			e := NewEngine(&countSource{block: tt.block, end: frames, err: mixer.ErrEndOfSong})
			out := &fakeOutput{r: e, size: tt.size}
			e.start(out)
			if err := e.Wait(t.Context()); err != nil {
				t.Fatal(err)
			}
			stopEngine(e)
			if len(out.data) != frames*8 {
				t.Fatalf("block %d, size %d: played %d bytes, want %d", tt.block, tt.size, len(out.data), frames*8)
			}
			for i := range frames {
				left := math.Float32frombits(binary.LittleEndian.Uint32(out.data[8*i:]))
				right := math.Float32frombits(binary.LittleEndian.Uint32(out.data[8*i+4:]))
				if left != float32(i) || right != -float32(i) {
					t.Fatalf("block %d, size %d: frame %d is %v, %v", tt.block, tt.size, i, left, right)
				}
			}
		})
	}
}

func TestEngineErrors(t *testing.T) {
	errTest := errors.New("test")
	for _, tt := range []struct {
		name      string
		sourceErr error
		playerErr error
		deviceErr error
	}{
		{name: "source", sourceErr: errTest},
		{name: "player", sourceErr: mixer.ErrEndOfSong, playerErr: errTest},
		{name: "device", sourceErr: mixer.ErrEndOfSong, deviceErr: errTest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := NewEngine(&countSource{block: renderChunk, end: 10 * ringFrames, err: tt.sourceErr})
				e.device = fakeDevice{tt.deviceErr}
				e.start(&fakeOutput{r: e, size: 4096, err: tt.playerErr})
				if err := e.Wait(t.Context()); !errors.Is(err, errTest) {
					t.Errorf("got error %v, want %v", err, errTest)
				}
				stopEngine(e)
			})
		})
	}
}

func TestEngineStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The source never outputs anything, so the reader waits.
		e := NewEngine(&countSource{end: 1})
		out := &fakeOutput{r: e, size: 4096}
		e.start(out)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := e.Wait(ctx); err != nil {
			t.Error(err)
		}
		stopEngine(e)
		e.Stop()
	})
}
