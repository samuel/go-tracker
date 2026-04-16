package main

import (
	"github.com/gordonklaus/portaudio"
)

const (
	nChannels        = 2
	nSamples         = 256 * nChannels
	outputSampleRate = 44100
)

type source interface {
	Process(samplesOut [][]float32) (int, error)
}

type Engine struct {
	done    chan error
	source  source
	errChan chan error
}

func (e *Engine) processAudio(_, out [][]float32) {
	if n, err := e.source.Process(out); err != nil {
		if e.errChan != nil {
			select {
			case e.errChan <- err:
			default:
			}
		}
		for ; n < len(out[0]); n++ {
			out[0][n] = 0
			out[1][n] = 0
		}
	}
}

func (e *Engine) Start() error {
	stream, err := portaudio.OpenDefaultStream(0, nChannels, outputSampleRate, nSamples, e.processAudio)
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
		<-e.done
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
