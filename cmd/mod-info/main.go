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
	"strings"

	"github.com/samuel/gomod"
	"github.com/samuel/gomod/internal/text"
)

const (
	// maxMemberSize is the largest archive member read.
	maxMemberSize = 64 << 20
	// maxZIPDepth is how deeply ZIP files nested in ZIP files are read.
	maxZIPDepth = 4
)

// scanner prints a line for each module file. It continues after files that it can't read.
type scanner struct {
	out io.Writer
	// failed is the number of files that couldn't be read.
	failed int
}

func (s *scanner) printf(format string, args ...any) {
	//nolint:errcheck // terminal output, nothing to do on failure
	fmt.Fprintf(s.out, format, args...)
}

func (s *scanner) fail(path string, err error) {
	s.failed++
	// The error can contain names from the file.
	s.printf("%s: %s\n", text.Printable(path), text.Printable(err.Error()))
}

// scan reads the files in path, which is a file or directory.
func (s *scanner) scan(path string) error {
	return filepath.Walk(path, func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			s.fail(path, err)
			return nil
		}
		if ext := moduleExt(path); ext != "" && !info.IsDir() {
			if err := s.scanFile(path, ext, info.Size()); err != nil {
				s.fail(path, err)
			}
		}
		return nil
	})
}

// moduleExt returns the lowercase extension of path if it is a file to scan.
func moduleExt(path string) string {
	switch ext := strings.ToLower(filepath.Ext(path)); ext {
	case ".zip", ".mod", ".s3m", ".xm", ".it":
		return ext
	}
	return ""
}

func (s *scanner) scanFile(path, ext string, size int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	//nolint:errcheck // read-only, so a close error can't affect the scan
	defer f.Close()
	if ext == ".zip" {
		return s.scanZIP(path, f, size, 1)
	}
	return s.scanModule(path, f)
}

func (s *scanner) scanZIP(path string, r io.ReaderAt, size int64, depth int) error {
	if depth > maxZIPDepth {
		return fmt.Errorf("ZIP files nested more than %d deep", maxZIPDepth)
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		if ext := moduleExt(f.Name); ext != "" {
			name := path + ": " + f.Name
			if err := s.scanZIPMember(name, f, ext, depth); err != nil {
				s.fail(name, err)
			}
		}
	}
	return nil
}

func (s *scanner) scanZIPMember(name string, f *zip.File, ext string, depth int) error {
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
		return s.scanZIP(name, r, int64(f.UncompressedSize64), depth+1)
	}
	return s.scanModule(f.Name, r)
}

func (s *scanner) scanModule(path string, r io.ReadSeeker) error {
	m, err := gomod.Load(r, 1)
	if err != nil {
		return fmt.Errorf("load failed: %w", err)
	}
	s.printf("%-25s %-8s %-20s %2d channels %2d instruments %3d patterns %3d positions",
		text.Printable(filepath.Base(path)), text.Printable(m.Format()), m.Title(), m.Channels(),
		len(m.InstrumentNames()), m.PatternCount(), m.OrderCount())
	for _, fx := range m.EffectsUsed() {
		s.printf(" %s", fx)
	}
	s.printf("\n")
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
		fmt.Fprintln(os.Stderr, "Prints information about module files (MOD, S3M) in path, including inside ZIP files.")
		os.Exit(2)
	}
	s := &scanner{out: os.Stdout}
	if err := s.scan(os.Args[1]); err != nil {
		log.Fatal(err)
	}
	if s.failed > 0 {
		log.Fatalf("files that couldn't be read: %d", s.failed)
	}
}
