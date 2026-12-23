// Package textcheck holds the one predicate for characters that hide in text: the sanitiser
// removes them from mail and the proxy-answer check refuses them, and both ask here so the
// two can never disagree about what is invisible.
package textcheck

import "unicode"

// MaxMarkRun is the most combining marks (category Mn) kept or allowed in a row.
const MaxMarkRun = 3

// MaxAnswerMarkRun is the most combining marks the proxy-answer check allows in a row. It is
// higher than MaxMarkRun because a fully vowelled Arabic or Hebrew word legitimately stacks
// four or more marks on one letter; the sanitiser, which cuts mail text, keeps its tighter
// bound, while an answer is only refused when the run is far past anything a language needs.
const MaxAnswerMarkRun = 8

// MarkRunTooLong says s holds more than MaxMarkRun combining marks in a row.
func MarkRunTooLong(s string) bool {
	return MarkRunLongerThan(s, MaxMarkRun)
}

// MarkRunLongerThan says s holds more than limit combining marks in a row.
func MarkRunLongerThan(s string, limit int) bool {
	n := 0
	for _, r := range s {
		if !unicode.Is(unicode.Mn, r) {
			n = 0
			continue
		}
		if n++; n > limit {
			return true
		}
	}
	return false
}

// HasBase says s holds at least one rune that is not a combining mark and not hidden, so
// there is something for the marks to sit on.
func HasBase(s string) bool {
	for _, r := range s {
		if !unicode.Is(unicode.M, r) && !unicode.IsSpace(r) && !Hidden(r) {
			return true
		}
	}
	return false
}

// graphic lists the categories of characters that show something: letters, marks, numbers,
// punctuation, symbols and separators. A rune in none of them is a control, format,
// private-use, surrogate, unassigned or noncharacter (category Cc, Cf, Co, Cs or Cn); the
// unicode package has no table for Cn, so the test is a rune being in none of these.
var graphic = []*unicode.RangeTable{
	unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z,
}

// Hidden says whether r can hide in text: a control, format (bidi, zero width, tag), line or
// paragraph separator, private-use or unassigned character, any space separator other than
// the plain space U+0020, a variation selector, or a filler that draws nothing (the grapheme
// joiner, the Hangul and Khmer fillers, the blank Braille pattern) or the replacement
// character.
func Hidden(r rune) bool {
	if r == ' ' {
		return false
	}
	switch r {
	case 0x034F, 0x115F, 0x1160, 0x17B4, 0x17B5, 0x2800, 0x3164, 0xFFA0, 0xFFFD:
		return true
	}
	if (r >= 0x180B && r <= 0x180F) || (r >= 0xFE00 && r <= 0xFE0F) || (r >= 0xE0100 && r <= 0xE01EF) {
		return true
	}
	return unicode.In(r, unicode.Zl, unicode.Zp, unicode.Zs) || !unicode.In(r, graphic...)
}

// HasHidden says whether s holds a hidden rune.
func HasHidden(s string) bool {
	for _, r := range s {
		if Hidden(r) {
			return true
		}
	}
	return false
}
