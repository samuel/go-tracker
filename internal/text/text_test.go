package text

import (
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestDecode(t *testing.T) {
	for _, tt := range []struct{ in, cp437, latin1 string }{
		{"", "", ""},
		{"  song 1  ", "  song 1", "  song 1"},
		{"a\x1b[2Jb\n\x7f", "a [2Jb", "a [2Jb"},
		{"\x84\x94\x81\xe1", "äöüß", "   á"},
		{"\xe4\xf6\xfc", "Σ÷ⁿ", "äöü"},
		{"\xb0\xc4\xdb\xfe", "░─█■", "°ÄÛþ"},
	} {
		if got := CP437(tt.in); got != tt.cp437 {
			t.Errorf("CP437(%q) = %q, want %q", tt.in, got, tt.cp437)
		}
		if got := Latin1(tt.in); got != tt.latin1 {
			t.Errorf("Latin1(%q) = %q, want %q", tt.in, got, tt.latin1)
		}
	}
	if len(cp437) != 128 {
		t.Fatalf("cp437 has %d characters, want 128", len(cp437))
	}
	for b := range 256 {
		for _, s := range []string{CP437(string([]byte{byte(b)})), Latin1(string([]byte{byte(b)}))} {
			for _, r := range s {
				if !utf8.ValidString(s) || unicode.IsControl(r) {
					t.Errorf("byte %#x becomes %q", b, s)
				}
			}
		}
	}
}

func TestPrintable(t *testing.T) {
	if got, want := Printable("dir/ä \x1b[1m\xff.mod"), "dir/ä \ufffd[1m\ufffd.mod"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
