package termout

import (
	"strings"
	"unicode"
)

// Pad adds spaces to s until it is n terminal columns wide.
func Pad(s string, n int) string { return s + strings.Repeat(" ", max(n-width(s), 0)) }

// width is how many columns a terminal gives s, without the escape sequences
// colored adds.
func width(s string) int {
	n, inEscape := 0, false
	for _, r := range s {
		switch {
		case r == '\x1b':
			inEscape = true
		case inEscape:
			inEscape = r != 'm'
		default:
			n += runeWidth(r)
		}
	}
	return n
}

// runeWidth is 0 for marks drawn over the letter before them and the Hangul
// vowels and finals that join one, 2 for the wide characters of East Asian
// scripts and most emoji, and otherwise 1.
func runeWidth(r rune) int {
	switch {
	case unicode.In(r, unicode.Mn, unicode.Me) || r >= 0x1160 && r <= 0x11FF:
		return 0
	case unicode.Is(wide, r):
		return 2
	}
	return 1
}

// wide approximates Unicode's East Asian Width classes W and F by block, since
// the standard library has no table of them and golang.org/x/text is not an
// approved module.
var wide = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x1100, Hi: 0x115F, Stride: 1}, // Hangul Jamo, leading consonants
		{Lo: 0x267F, Hi: 0x267F, Stride: 1}, // Wheelchair
		{Lo: 0x26A1, Hi: 0x26A1, Stride: 1}, // High voltage
		{Lo: 0x26D4, Hi: 0x26D4, Stride: 1}, // No entry
		{Lo: 0x2705, Hi: 0x2705, Stride: 1}, // Check mark
		{Lo: 0x2B50, Hi: 0x2B50, Stride: 1}, // Star
		{Lo: 0x2E80, Hi: 0x303E, Stride: 1}, // CJK radicals and punctuation
		{Lo: 0x3041, Hi: 0xA4CF, Stride: 1}, // Kana to Yi, with CJK ideographs
		{Lo: 0xA960, Hi: 0xA97F, Stride: 1}, // Hangul Jamo Extended-A
		{Lo: 0xAC00, Hi: 0xD7A3, Stride: 1}, // Hangul syllables
		{Lo: 0xF900, Hi: 0xFAFF, Stride: 1}, // CJK compatibility ideographs
		{Lo: 0xFE30, Hi: 0xFE6F, Stride: 1}, // CJK compatibility forms
		{Lo: 0xFF01, Hi: 0xFF60, Stride: 1}, // Fullwidth forms
		{Lo: 0xFFE0, Hi: 0xFFE6, Stride: 1}, // Fullwidth signs
	},
	R32: []unicode.Range32{
		{Lo: 0x1F300, Hi: 0x1F64F, Stride: 1}, // Symbols and emoticons
		{Lo: 0x1F680, Hi: 0x1F6FF, Stride: 1}, // Transport
		{Lo: 0x1F7E0, Hi: 0x1F7EB, Stride: 1}, // Colored circles and squares
		{Lo: 0x1F900, Hi: 0x1F9FF, Stride: 1}, // More symbols
		{Lo: 0x1FA70, Hi: 0x1FAFF, Stride: 1}, // Symbols, extended
		{Lo: 0x20000, Hi: 0x3FFFD, Stride: 1}, // CJK extensions
	},
}
