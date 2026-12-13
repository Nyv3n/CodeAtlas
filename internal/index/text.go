package index

import (
	"strings"
	"unicode"
)

// These helpers reproduce Python's string semantics, which the extracted facts were defined with: Unicode
// whitespace, str.splitlines line boundaries and slicing by characters rather than bytes.

// isSpace is Python's str.isspace for one character.
func isSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

// normWS collapses every run of whitespace to one space and trims the ends.
func normWS(s string) string {
	return strings.Join(strings.FieldsFunc(s, isSpace), " ")
}

// strip trims whitespace at both ends.
func strip(s string) string { return strings.TrimFunc(s, isSpace) }

// rstrip trims whitespace at the end.
func rstrip(s string) string { return strings.TrimRightFunc(s, isSpace) }

// lineBreak reports the characters Python's str.splitlines breaks on (besides \r\n as one break).
func lineBreak(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// SplitLines is Python's str.splitlines: lines without their breaks, no trailing empty line.
func SplitLines(s string) []string {
	var out []string
	rs := []rune(s)
	start := 0
	for i := 0; i < len(rs); i++ {
		if !lineBreak(rs[i]) {
			continue
		}
		out = append(out, string(rs[start:i]))
		if rs[i] == '\r' && i+1 < len(rs) && rs[i+1] == '\n' {
			i++
		}
		start = i + 1
	}
	if start < len(rs) {
		out = append(out, string(rs[start:]))
	}
	return out
}

// headChars is the first n characters of s.
func headChars(s string, n int) string {
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

// decode turns source bytes into text, replacing invalid UTF-8 as Python's decode("utf-8", "replace") does.
func decode(b []byte) string {
	return strings.ToValidUTF8(string(b), "�")
}
