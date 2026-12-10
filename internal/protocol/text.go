package protocol

import (
	"bytes"
	"strings"
)

// PSO text on the Dreamcast is 8-bit: ISO-8859-1 for western languages and
// Shift-JIS for Japanese. Strings may start with a language marker ("\tE" =
// English, "\tJ" = Japanese) and may contain colour escapes: a TAB character
// followed by 'C' and a digit, e.g. "\tC6" switches to yellow.
//
// BoGoma's config and dashboard use '$' instead of TAB (as newserv and most
// PSO tools do) because a literal tab is awkward in JSON and HTML forms.

// PSOColors maps the colour code after "$C" to an HTML colour for previews.
var PSOColors = map[byte]string{
	'0': "#000000", '1': "#0000FF", '2': "#00FF00", '3': "#00FFFF",
	'4': "#FF0000", '5': "#FF00FF", '6': "#FFFF00", '7': "#FFFFFF",
	'8': "#FF8080", '9': "#8080FF", 'G': "#FFE000", 'a': "#F5A052",
}

// AddColor converts "$C6" style escapes to the TAB form the client expects.
// "$$" produces a literal '$'.
func AddColor(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '$' {
			if i+1 < len(s) && s[i+1] == '$' {
				b.WriteByte('$')
				i++
				continue
			}
			b.WriteByte('\t')
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// StripColor removes TAB escapes (colour and language markers), producing
// plain text for logs and the dashboard.
func StripColor(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\t' && i+1 < len(s) {
			switch s[i+1] {
			case 'C':
				i += 2 // \tCx
				continue
			case 'E', 'J', 'B', 'T', 'K':
				i++ // language marker
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// EncodeText converts a Go (UTF-8) string to Latin-1 bytes. Characters outside
// Latin-1 become '?'. Japanese (Shift-JIS) is out of scope for this
// educational server.
func EncodeText(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r < 0x100 {
			out = append(out, byte(r))
		} else {
			out = append(out, '?')
		}
	}
	return out
}

// DecodeText converts NUL-terminated Latin-1 bytes to a Go string.
func DecodeText(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// FixedText encodes s into exactly n bytes (truncated, NUL padded). The last
// byte is always NUL so the client never reads past the field.
func FixedText(s string, n int) []byte {
	out := make([]byte, n)
	enc := EncodeText(s)
	if len(enc) > n-1 {
		enc = enc[:n-1]
	}
	copy(out, enc)
	return out
}

// CleanName strips colour/language escapes and surrounding spaces from a
// character name as sent by the client.
func CleanName(raw []byte) string {
	return strings.TrimSpace(StripColor(DecodeText(raw)))
}
