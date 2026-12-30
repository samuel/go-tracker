package gomod

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/samuel/gomod/mixer"
	"github.com/samuel/gomod/xm"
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

func TestLoadS3M(t *testing.T) {
	b := make([]byte, 0x60)
	copy(b, "song")
	b[0x1d] = 16
	copy(b[0x2c:], "SCRM")
	m, err := Load(bytes.NewReader(b), 1)
	if err != nil {
		t.Fatal(err)
	}
	if m.Format() != "S3M" || m.Title() != "song" {
		t.Errorf("Format() = %q, Title() = %q", m.Format(), m.Title())
	}
	p, err := m.NewPlayer(44100, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The song has no orders.
	buf := [][]float32{make([]float32, 16), make([]float32, 16)}
	if _, err := p.Process(buf); !errors.Is(err, mixer.ErrEndOfSong) {
		t.Errorf("Process error %v, want mixer.ErrEndOfSong", err)
	}
}

func TestLoadUnsupportedVersion(t *testing.T) {
	b := make([]byte, 4096)
	copy(b, "Extended Module: ")
	m, err := Load(bytes.NewReader(b), 1)
	if !errors.Is(err, xm.ErrUnsupportedVersion) {
		t.Errorf("error %v, want %v", err, xm.ErrUnsupportedVersion)
	}
	if m != nil {
		t.Errorf("module %v returned with the error", m)
	}
}

func TestLoadXM(t *testing.T) {
	b, err := os.ReadFile("testdata/xm/NoteOff.xm")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Load(bytes.NewReader(b), 2)
	if err != nil {
		t.Fatal(err)
	}
	if m.Format() != "XM" || m.Channels() < 2 {
		t.Errorf("format %q, %d channels", m.Format(), m.Channels())
	}
	if _, err := m.NewPlayer(44100, nil); err != nil {
		t.Error(err)
	}
}

func TestLoadIT(t *testing.T) {
	b, err := os.ReadFile("testdata/it/EnvLoops.it")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Load(bytes.NewReader(b), 2)
	if err != nil {
		t.Fatal(err)
	}
	if m.Format() != "IT" || m.Channels() < 2 {
		t.Errorf("format %q, %d channels", m.Format(), m.Channels())
	}
	if _, err := m.NewPlayer(44100, nil); err != nil {
		t.Error(err)
	}
}
