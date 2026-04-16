package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/samuel/gomod/mod"
)

func walkZIP(r io.ReaderAt, size int64) error {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		_ = f.Name
		ext := strings.ToLower(filepath.Ext(f.Name))
		switch ext {
		case ".zip", ".mod":
			rc, err := f.Open()
			if err != nil {
				return err
			}
			r, err := bufferReader(rc, int64(f.UncompressedSize64))
			if err != nil {
				_ = rc.Close()
				return err
			}
			if err := rc.Close(); err != nil {
				return err
			}
			if ext == ".mod" {
				if err := printModInfoFromReader(f.Name, r); err != nil {
					fmt.Printf("%s: %s\n", f.Name, err)
				}
			} else {
				if err := walkZIP(r, int64(f.UncompressedSize64)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

type bufferedReader struct {
	r interface {
		io.ReaderAt
		io.ReadSeeker
	}
	c io.Closer
}

func bufferReader(r io.Reader, size int64) (*bufferedReader, error) {
	if size < 128*1024 {
		b, err := io.ReadAll(r)
		if err != nil {
			return nil, fmt.Errorf("bufferedReader readall: %w", err)
		}
		return &bufferedReader{
			r: bytes.NewReader(b),
		}, nil
	}
	tf, err := os.CreateTemp("", "mod-info-")
	if err != nil {
		return nil, fmt.Errorf("bufferedReader temp file creation failed: %w", err)
	}
	if err := os.Remove(tf.Name()); err != nil {
		_ = tf.Close()
		return nil, fmt.Errorf("bufferedReader temp file deletion failed: %w", err)
	}
	if n, err := io.Copy(tf, r); err != nil {
		_ = tf.Close()
		return nil, fmt.Errorf("bufferedReader copy failed: %w", err)
	} else if n != size {
		_ = tf.Close()
		return nil, fmt.Errorf("bufferedReader expected copy of %d instead of %d", size, n)
	}
	if _, err := tf.Seek(0, 0); err != nil {
		_ = tf.Close()
		return nil, fmt.Errorf("bufferedReader seek failed: %w", err)
	}
	return &bufferedReader{
		r: tf,
		c: tf,
	}, nil
}

func (br *bufferedReader) Read(p []byte) (n int, err error) {
	return br.r.Read(p)
}

func (br *bufferedReader) ReadAt(p []byte, off int64) (n int, err error) {
	return br.r.ReadAt(p, off)
}

func (br *bufferedReader) Seek(offset int64, whence int) (int64, error) {
	return br.r.Seek(offset, whence)
}

func main() {
	if err := filepath.Walk(os.Args[1], func(path string, info fs.FileInfo, err error) error {
		ext := strings.ToLower(filepath.Ext(path))
		switch ext {
		case ".zip":
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			if err := walkZIP(f, info.Size()); err != nil {
				return err
			}
		case ".mod":
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			if err := printModInfoFromReader(path, f); err != nil {
				fmt.Printf("%s: %s\n", path, err)
			}
			if err := f.Close(); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		log.Fatal(err)
	}
}

func printModInfoFromReader(path string, r io.ReadSeeker) error {
	m, err := mod.DecodeMod(r, 1)
	if err != nil {
		return fmt.Errorf("mod load failed: %w", err)
	}
	printModInfo(path, m)
	return nil
}

func printModInfo(path string, m *mod.Mod) {
	fmt.Printf("%-25s %4s %-20s %2d channels %2d instruments %3d patterns", filepath.Base(path), m.Type, m.Name, m.ChannelCount, len(m.Instruments), len(m.PatternTable))
	var effects []byte
	for _, rows := range m.Patterns {
		for _, channels := range rows {
			for _, note := range channels {
				if note.EffectCmd == 0 && note.EffectData == 0 {
					continue
				}
				fx := byte(note.EffectCmd) << 4
				if fx == 0xe0 {
					fx |= byte(note.EffectData) >> 4
				}
				var found bool
				for _, f := range effects {
					if f == fx {
						found = true
						break
					}
				}
				if !found {
					effects = append(effects, fx)
				}
			}
		}
	}
	sort.Slice(effects, func(i, j int) bool { return effects[i] < effects[j] })
	for _, fx := range effects {
		fmt.Printf(" %02X", fx)
	}
	fmt.Println()
}

func loadMODFile(path string) (*mod.Mod, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return mod.DecodeMod(f, 1)
}
