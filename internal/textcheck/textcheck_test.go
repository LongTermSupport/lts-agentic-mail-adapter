package textcheck

import (
	"strings"
	"testing"
)

func TestHidden(t *testing.T) {
	hidden := map[string]rune{
		"nul":                  0x00,
		"tab":                  '\t',
		"soft hyphen":          0x00AD,
		"zero width space":     0x200B,
		"bidi override":        0x202E,
		"line separator":       0x2028,
		"paragraph separator":  0x2029,
		"no-break space":       0x00A0,
		"ideographic space":    0x3000,
		"private use":          0xE000,
		"unassigned":           0x0378,
		"noncharacter":         0xFFFF,
		"variation selector":   0xFE0F,
		"variation supplement": 0xE0100,
		"tag character":        0xE0041,
		"grapheme joiner":      0x034F,
		"hangul choseong fill": 0x115F,
		"hangul jungseong":     0x1160,
		"hangul filler":        0x3164,
		"halfwidth filler":     0xFFA0,
		"braille blank":        0x2800,
		"replacement":          0xFFFD,
		"khmer inherent":       0x17B4,
		"mongolian selector":   0x180B,
	}
	for name, r := range hidden {
		if !Hidden(r) {
			t.Errorf("%s (U+%04X) must be hidden", name, r)
		}
	}
	shown := map[string]rune{
		"space": ' ', "letter": 'a', "digit": '7', "punctuation": '.',
		"e acute": 'é', "han": '漢', "emoji": 0x1F600, "braille dot": 0x2801,
	}
	for name, r := range shown {
		if Hidden(r) {
			t.Errorf("%s (U+%04X) must not be hidden", name, r)
		}
	}
}

func TestMarkRunTooLong(t *testing.T) {
	mark := "\u0301"
	tests := map[string]bool{
		"":                                       false,
		"abc":                                    false,
		"a" + strings.Repeat(mark, MaxMarkRun):   false,
		"a" + strings.Repeat(mark, MaxMarkRun+1): true,
		"a" + strings.Repeat(mark, MaxMarkRun) + "b" + strings.Repeat(mark, MaxMarkRun): false,
	}
	for s, want := range tests {
		if got := MarkRunTooLong(s); got != want {
			t.Errorf("MarkRunTooLong(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestMarkRunLongerThan(t *testing.T) {
	mark := "\u0301"
	if MaxAnswerMarkRun <= MaxMarkRun {
		t.Fatalf("MaxAnswerMarkRun %d must exceed MaxMarkRun %d", MaxAnswerMarkRun, MaxMarkRun)
	}
	if MarkRunLongerThan("a"+strings.Repeat(mark, 5), MaxAnswerMarkRun) {
		t.Error("5 marks must be within the answer cap")
	}
	if !MarkRunLongerThan("a"+strings.Repeat(mark, MaxAnswerMarkRun+1), MaxAnswerMarkRun) {
		t.Error("one over the answer cap must be longer")
	}
}

func TestHasBase(t *testing.T) {
	tests := map[string]bool{
		"":             false,
		"\u0301\u0301": false,
		"a":            true,
		"\u0301a":      true,
		"7":            true,
		"\u3164":       false,
	}
	for s, want := range tests {
		if got := HasBase(s); got != want {
			t.Errorf("HasBase(%q) = %v, want %v", s, got, want)
		}
	}
	if spaceThenMark := string(rune(' ')) + "\u0301"; HasBase(spaceThenMark) {
		t.Errorf("a space then a mark has no base rune, got HasBase(%q) = true", spaceThenMark)
	}
}

func TestHasHidden(t *testing.T) {
	if HasHidden("plain text, with é and 漢") {
		t.Error("clean text reported hidden")
	}
	if !HasHidden("a\u200Bb") {
		t.Error("zero width space missed")
	}
}
