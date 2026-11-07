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
	"slices"
	"strings"

	"github.com/samuel/gomod/mod"
)

const (
	// maxMemberSize is the largest archive member read.
	maxMemberSize = 64 << 20
	// maxZIPDepth is how deeply ZIP files nested in ZIP files are read.
	maxZIPDepth = 4
)

func walkZIP(r io.ReaderAt, size int64, depth int) error {
	if depth > maxZIPDepth {
		return fmt.Errorf("ZIP files nested more than %d deep", maxZIPDepth)
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		ext := strings.ToLower(filepath.Ext(f.Name))
		if ext != ".zip" && ext != ".mod" {
			continue
		}
		if err := walkZIPMember(f, ext, depth); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	return nil
}

func walkZIPMember(f *zip.File, ext string, depth int) error {
	if f.UncompressedSize64 > maxMemberSize {
		return fmt.Errorf("size %d is over the limit of %d bytes", f.UncompressedSize64, maxMemberSize)
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	r, err := bufferReader(rc, int64(f.UncompressedSize64))
	// Read-only, so a close error can't affect the scan.
	_ = rc.Close()
	if err != nil {
		return err
	}
	//nolint:errcheck // read-only temp file, already removed
	defer r.Close()
	if ext == ".zip" {
		return walkZIP(r, int64(f.UncompressedSize64), depth+1)
	}
	if err := printModInfoFromReader(f.Name, r); err != nil {
		fmt.Printf("%s: %s\n", f.Name, err)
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

// bufferReader reads size bytes from r into memory, or into a temporary file when large.
func bufferReader(r io.Reader, size int64) (*bufferedReader, error) {
	// Read one byte more than expected to detect a size mismatch.
	r = io.LimitReader(r, size+1)
	if size < 128*1024 {
		b, err := io.ReadAll(r)
		if err != nil {
			return nil, fmt.Errorf("bufferedReader readall: %w", err)
		}
		if int64(len(b)) != size {
			return nil, fmt.Errorf("bufferedReader expected %d bytes instead of %d", size, len(b))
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

// Close releases the temporary file, if any.
func (br *bufferedReader) Close() error {
	if br.c == nil {
		return nil
	}
	return br.c.Close()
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
	log.SetFlags(0)
	if len(os.Args) != 2 {
		fmt.Fprintf(os.Stderr, "usage: %s path\n", os.Args[0])
		fmt.Fprintln(os.Stderr, "Prints information about MOD files in path, including inside ZIP files.")
		os.Exit(2)
	}
	if err := filepath.Walk(os.Args[1], func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		ext := strings.ToLower(filepath.Ext(path))
		switch ext {
		case ".zip":
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			err = walkZIP(f, info.Size(), 1)
			// Read-only, so a close error can't affect the scan.
			_ = f.Close()
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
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
	fmt.Printf("%-25s %4s %-20s %2d channels %2d instruments %3d patterns %3d positions", filepath.Base(path), m.Type, m.Name, m.ChannelCount, len(m.Instruments), len(m.Patterns), len(m.PatternTable))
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
				if slices.Contains(effects, fx) {
					found = true
				}
				if !found {
					effects = append(effects, fx)
				}
			}
		}
	}
	slices.Sort(effects)
	for _, fx := range effects {
		fmt.Printf(" %02X", fx)
	}
	fmt.Println()
}
