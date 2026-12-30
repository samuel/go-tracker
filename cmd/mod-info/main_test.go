package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type member struct {
	name string
	data []byte
}

func zipFile(t *testing.T, members ...member) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, m := range members {
		f, err := w.Create(m.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(m.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// scanFiles writes the files to a directory and returns the output for it.
func scanFiles(t *testing.T, files ...member) (string, int) {
	t.Helper()
	dir := t.TempDir()
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.name), f.data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	s := &scanner{out: &out}
	if err := s.scan(dir); err != nil {
		t.Fatal(err)
	}
	return out.String(), s.failed
}

func testModule(t *testing.T, title string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/mod/PortaSwapPT.mod")
	if err != nil {
		t.Fatal(err)
	}
	copy(b[:20], make([]byte, 20))
	copy(b[:20], title)
	return b
}

func TestScanContinuesAfterErrors(t *testing.T) {
	song := testModule(t, "song")
	out, failed := scanFiles(t,
		member{"1.zip", []byte("not a ZIP file")},
		member{"2.mod", []byte("not a module")},
		member{"3.zip", zipFile(t, member{"3a.mod", []byte("bad")}, member{"3b.zip", []byte("bad")},
			member{"3c.txt", []byte("other")}, member{"3d.MOD", song})},
		member{"4.mod", song},
		member{"5.txt", []byte("other")},
	)
	if failed != 4 {
		t.Errorf("%d files failed, want 4", failed)
	}
	for _, name := range []string{"1.zip: ", "2.mod: ", "3a.mod: ", "3b.zip: ", "3d.MOD  ", "4.mod  "} {
		if strings.Count(out, name) != 1 {
			t.Errorf("no line for %q", name)
		}
	}
	if n := strings.Count(out, "\n"); n != 6 {
		t.Errorf("%d lines, want 6", n)
	}
	if t.Failed() {
		t.Log(out)
	}
}

func TestScanMissingPath(t *testing.T) {
	s := &scanner{out: io.Discard}
	if err := s.scan(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Fatal(err)
	}
	if s.failed != 1 {
		t.Errorf("%d files failed, want 1", s.failed)
	}
}

func TestZIPDepth(t *testing.T) {
	data := testModule(t, "song")
	name := "song.mod"
	for depth := 1; depth <= maxZIPDepth+1; depth++ {
		data = zipFile(t, member{name, data})
		name = "nested.zip"
		out, failed := scanFiles(t, member{name, data})
		if ok := depth <= maxZIPDepth; ok != (failed == 0) || ok != strings.Contains(out, "song.mod  ") {
			t.Errorf("depth %d: %d failed, output %q", depth, failed, out)
		}
	}
}

func TestZIPMemberSize(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, h := range []*zip.FileHeader{
		{Name: "large.mod", Method: zip.Store, UncompressedSize64: maxMemberSize + 1},
		// The data is shorter and longer than the header says.
		{Name: "short.mod", Method: zip.Store, UncompressedSize64: 200 * 1024, CompressedSize64: 4},
		{Name: "long.mod", Method: zip.Store, UncompressedSize64: 1, CompressedSize64: 4},
	} {
		f, err := w.CreateRaw(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("data")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, failed := scanFiles(t, member{"test.zip", buf.Bytes()})
	if failed != 3 || !strings.Contains(out, "over the limit") {
		t.Errorf("%d files failed, want 3: %s", failed, out)
	}
}

func TestNamesArePrintable(t *testing.T) {
	song := testModule(t, "a\x1b[2J\xe4")
	out, failed := scanFiles(t, member{"test.zip", zipFile(t, member{"b\x1b[1m.mod", song}, member{"c\x1b[1m.mod", nil})})
	if failed != 1 {
		t.Errorf("%d files failed, want 1", failed)
	}
	if strings.Contains(out, "\x1b") || !strings.Contains(out, "a [2Jä") {
		t.Errorf("output %q", out)
	}
}
