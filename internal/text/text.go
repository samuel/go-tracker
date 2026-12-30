// Package text converts names stored in module files to printable text.
package text

import (
	"bytes"
	"strings"
	"unicode"
)

// cp437 has the characters of the IBM PC code page 437 from 0x80.
var cp437 = []rune("ÇüéâäàåçêëèïîìÄÅÉæÆôöòûùÿÖÜ¢£¥₧ƒáíóúñÑªº¿⌐¬½¼¡«»░▒▓│┤╡╢╖╕╣║╗╝╜╛┐" +
	"└┴┬├─┼╞╟╚╔╩╦╠═╬╧╨╤╥╙╘╒╓╫╪┘┌█▄▌▐▀αßΓπΣσµτΦΘΩδ∞φε∩≡±≥≤⌠⌡÷≈°∙·√ⁿ²■\u00a0")

// CP437 converts a name from a DOS tracker. Control characters become spaces, and trailing spaces
// are removed.
func CP437(s string) string {
	return decode(s, func(b byte) rune {
		if b >= 0x80 {
			return cp437[b-0x80]
		}
		return rune(b)
	})
}

// Latin1 converts a name from an Amiga tracker. Control characters become spaces, and trailing
// spaces are removed.
func Latin1(s string) string {
	return decode(s, func(b byte) rune { return rune(b) })
}

func decode(s string, char func(byte) rune) string {
	var sb strings.Builder
	for i := range len(s) {
		r := char(s[i])
		if unicode.IsControl(r) {
			r = ' '
		}
		sb.WriteRune(r)
	}
	return strings.TrimRightFunc(sb.String(), unicode.IsSpace)
}

// Printable replaces the characters in s that aren't printable, such as control characters and
// invalid UTF-8.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}

// CString returns the text in b up to the first zero byte, without converting it.
func CString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}
