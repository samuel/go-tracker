package gomod

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/samuel/gomod/mixer"
)

func TestLoad(t *testing.T) {
	b, err := os.ReadFile("testdata/mod/DelayBreak.mod")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Load(bytes.NewReader(b), 1)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := m.Format(), "MOD M.K."; got != want {
		t.Errorf("Format() = %q, want %q", got, want)
	}
	if got := m.Channels(); got != 4 {
		t.Errorf("Channels() = %d, want 4", got)
	}
	p, err := m.NewPlayer(44100, nil)
	if err != nil {
		t.Fatal(err)
	}
	buf := [][]float32{make([]float32, 4096), make([]float32, 4096)}
	for range 1000 {
		if _, err := p.Process(buf); errors.Is(err, mixer.ErrEndOfSong) {
			return
		} else if err != nil {
			t.Fatal(err)
		}
	}
	t.Error("song did not end")
}

func TestLoadInvalid(t *testing.T) {
	m, err := Load(bytes.NewReader([]byte("not a module")), 1)
	if err == nil {
		t.Fatal("no error")
	}
	if m != nil {
		t.Errorf("module %v returned with the error", m)
	}
}
