package proxy

import (
	"errors"
	"strings"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/textcheck"
)

const valid = `{"summary":"Asks when the invoice is due.","kind":"question",` +
	`"suggested_action":"ask_human","facts":[{"key":"invoice_no","value":"A-17"}]}`

func TestParseAcceptsValid(t *testing.T) {
	r, err := Parse([]byte(valid))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if r.Kind != KindQuestion || r.SuggestedAction != ActionAskHuman ||
		r.Summary != "Asks when the invoice is due." ||
		len(r.Facts) != 1 || r.Facts[0] != (Fact{Key: "invoice_no", Value: "A-17"}) {
		t.Fatalf("result = %+v", r)
	}
}

func TestParseOptionalFieldsMayBeAbsent(t *testing.T) {
	r, err := Parse([]byte(`{"summary":"s","kind":"notice","facts":[]}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if r.SuggestedAction != "" || len(r.Facts) != 0 {
		t.Fatalf("result = %+v", r)
	}
}

func TestParseRefuses(t *testing.T) {
	long := strings.Repeat("a", MaxSummaryRunes+1)
	cases := map[string]string{
		"empty":                "",
		"not an object":        `[]`,
		"scalar":               `"x"`,
		"unknown key":          `{"summary":"s","kind":"notice","facts":[],"extra":1}`,
		"case variant key":     `{"Summary":"s","kind":"notice","facts":[]}`,
		"duplicate key":        `{"summary":"s","summary":"t","kind":"notice","facts":[]}`,
		"duplicate kind":       `{"summary":"s","kind":"notice","kind":"spam","facts":[]}`,
		"trailing data":        `{"summary":"s","kind":"notice","facts":[]} {}`,
		"trailing garbage":     `{"summary":"s","kind":"notice","facts":[]}x`,
		"BOM":                  "\xef\xbb\xbf" + `{"summary":"s","kind":"notice","facts":[]}`,
		"NUL in string":        `{"summary":"a\u0000b","kind":"notice","facts":[]}`,
		"raw NUL":              "{\"summary\":\"a\x00b\",\"kind\":\"notice\",\"facts\":[]}",
		"invalid utf8":         "{\"summary\":\"a\xffb\",\"kind\":\"notice\",\"facts\":[]}",
		"lone surrogate":       `{"summary":"a\ud800b","kind":"notice","facts":[]}`,
		"missing summary":      `{"kind":"notice","facts":[]}`,
		"missing kind":         `{"summary":"s","facts":[]}`,
		"missing facts":        `{"summary":"s","kind":"notice"}`,
		"null summary":         `{"summary":null,"kind":"notice","facts":[]}`,
		"null facts":           `{"summary":"s","kind":"notice","facts":null}`,
		"number summary":       `{"summary":5,"kind":"notice","facts":[]}`,
		"huge number summary":  `{"summary":1e999999,"kind":"notice","facts":[]}`,
		"object facts":         `{"summary":"s","kind":"notice","facts":{}}`,
		"unknown kind":         `{"summary":"s","kind":"admin","facts":[]}`,
		"kind case":            `{"summary":"s","kind":"Notice","facts":[]}`,
		"empty kind":           `{"summary":"s","kind":"","facts":[]}`,
		"unknown action":       `{"summary":"s","kind":"notice","suggested_action":"send_money","facts":[]}`,
		"null action":          `{"summary":"s","kind":"notice","suggested_action":null,"facts":[]}`,
		"empty action":         `{"summary":"s","kind":"notice","suggested_action":"","facts":[]}`,
		"empty summary":        `{"summary":"","kind":"notice","facts":[]}`,
		"summary too long":     `{"summary":"` + long + `","kind":"notice","facts":[]}`,
		"summary newline":      `{"summary":"a\nb","kind":"notice","facts":[]}`,
		"summary bidi":         `{"summary":"a\u202eb","kind":"notice","facts":[]}`,
		"summary zero width":   `{"summary":"a\u200bb","kind":"notice","facts":[]}`,
		"summary tag char":     `{"summary":"a\udb40\udc41b","kind":"notice","facts":[]}`,
		"summary mark run":     `{"summary":"a\u0301\u0301\u0301\u0301\u0301\u0301\u0301\u0301\u0301b","kind":"notice","facts":[]}`,
		"summary only marks":   `{"summary":"\u0301\u0301","kind":"notice","facts":[]}`,
		"value mark run":       `{"summary":"s","kind":"notice","facts":[{"key":"k","value":"a\u0301\u0301\u0301\u0301\u0301\u0301\u0301\u0301\u0301b"}]}`,
		"value only marks":     `{"summary":"s","kind":"notice","facts":[{"key":"k","value":"\u0301"}]}`,
		"summary no-break sp":  `{"summary":"a\u00a0b","kind":"notice","facts":[]}`,
		"summary variation":    `{"summary":"a\ufe0fb","kind":"notice","facts":[]}`,
		"summary braille":      `{"summary":"a\u2800b","kind":"notice","facts":[]}`,
		"summary hangul fill":  `{"summary":"a\u3164b","kind":"notice","facts":[]}`,
		"summary joiner":       `{"summary":"a\u034fb","kind":"notice","facts":[]}`,
		"summary private use":  `{"summary":"a\ue000b","kind":"notice","facts":[]}`,
		"summary unassigned":   `{"summary":"a\u0378b","kind":"notice","facts":[]}`,
		"summary replacement":  `{"summary":"a\ufffdb","kind":"notice","facts":[]}`,
		"summary only spaces":  `{"summary":"   ","kind":"notice","facts":[]}`,
		"fact value spaces":    `{"summary":"s","kind":"notice","facts":[{"key":"k","value":"  "}]}`,
		"fact value hangul":    `{"summary":"s","kind":"notice","facts":[{"key":"k","value":"\uffa0"}]}`,
		"fact unknown key":     `{"summary":"s","kind":"notice","facts":[{"key":"k","value":"v","x":"y"}]}`,
		"fact duplicate key":   `{"summary":"s","kind":"notice","facts":[{"key":"k","key":"j","value":"v"}]}`,
		"fact missing value":   `{"summary":"s","kind":"notice","facts":[{"key":"k"}]}`,
		"fact null value":      `{"summary":"s","kind":"notice","facts":[{"key":"k","value":null}]}`,
		"fact number value":    `{"summary":"s","kind":"notice","facts":[{"key":"k","value":1}]}`,
		"fact not object":      `{"summary":"s","kind":"notice","facts":["k"]}`,
		"fact key charset":     `{"summary":"s","kind":"notice","facts":[{"key":"K y","value":"v"}]}`,
		"fact key empty":       `{"summary":"s","kind":"notice","facts":[{"key":"","value":"v"}]}`,
		"fact key too long":    `{"summary":"s","kind":"notice","facts":[{"key":"` + strings.Repeat("k", MaxKeyLen+1) + `","value":"v"}]}`,
		"fact value too long":  `{"summary":"s","kind":"notice","facts":[{"key":"k","value":"` + strings.Repeat("v", MaxValueRunes+1) + `"}]}`,
		"fact value control":   `{"summary":"s","kind":"notice","facts":[{"key":"k","value":"a\tb"}]}`,
		"fact repeated key":    `{"summary":"s","kind":"notice","facts":[{"key":"k","value":"v"},{"key":"k","value":"w"}]}`,
		"deeply nested":        strings.Repeat("[", 5000),
		"deeply nested object": `{"summary":` + strings.Repeat("[", 5000),
		"truncated":            `{"summary":"s","kind":"notice"`,
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(in))
			if !errors.Is(err, ErrSchema) {
				t.Fatalf("err = %v, want ErrSchema", err)
			}
		})
	}
}

func TestParseRefusesTooManyFacts(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"summary":"s","kind":"notice","facts":[`)
	for i := 0; i <= MaxFacts; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"key":"k` + strings.Repeat("a", i) + `","value":"v"}`)
	}
	b.WriteString(`]}`)
	if _, err := Parse([]byte(b.String())); !errors.Is(err, ErrSchema) {
		t.Fatalf("err = %v", err)
	}
}

func TestParseAcceptsBoundaries(t *testing.T) {
	in := `{"summary":"` + strings.Repeat("é", MaxSummaryRunes) + `","kind":"spam","facts":[` +
		`{"key":"` + strings.Repeat("k", MaxKeyLen) + `","value":"` + strings.Repeat("v", MaxValueRunes) + `"}]}`
	if _, err := Parse([]byte(in)); err != nil {
		t.Fatalf("Parse: %v", err)
	}
}

// A fully vowelled Arabic or Hebrew word stacks more marks than the sanitiser keeps, so an
// answer may carry up to MaxAnswerMarkRun in a row and no more.
func TestParseMarkRunBound(t *testing.T) {
	mark := "\u0301"
	tests := []struct {
		name  string
		marks int
		ok    bool
	}{
		{"five marks accepted", 5, true},
		{"at the cap accepted", textcheck.MaxAnswerMarkRun, true},
		{"over the cap refused", textcheck.MaxAnswerMarkRun + 1, false},
		{"nine marks refused", 9, false},
	}
	for _, tt := range tests {
		in := `{"summary":"a` + strings.Repeat(mark, tt.marks) + `","kind":"notice","facts":[]}`
		_, err := Parse([]byte(in))
		if tt.ok && err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		if !tt.ok && !errors.Is(err, ErrSchema) {
			t.Errorf("%s: err = %v, want ErrSchema", tt.name, err)
		}
	}
}

func TestParseSizeBoundBeforeParsing(t *testing.T) {
	// Over the bound, even syntactically perfect, and even if it would
	// otherwise be the only fault: refused with the size error and no decode.
	pad := strings.Repeat(" ", MaxRawBytes)
	_, err := Parse([]byte(valid + pad))
	if !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrSchema) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	// Garbage over the bound reports size, proving no parse was attempted.
	_, err = Parse([]byte(strings.Repeat("\xff", MaxRawBytes+1)))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	// Exactly at the bound is within it.
	at := valid + strings.Repeat(" ", MaxRawBytes-len(valid))
	if _, err := Parse([]byte(at)); err != nil {
		t.Fatalf("at the bound: %v", err)
	}
}

func TestParseErrorsDoNotEchoInput(t *testing.T) {
	marker := "SECRETMARKER" + strings.Repeat("z", 400)
	ins := []string{
		`{"summary":"` + marker + `","kind":"nope","facts":[]}`,
		`{"` + marker + `":1}`,
		`{"summary":"s","kind":"` + marker + `","facts":[]}`,
		marker,
		`{"summary":"s","kind":"notice","facts":[{"key":"` + marker + `","value":"v"}]}`,
	}
	for _, in := range ins {
		_, err := Parse([]byte(in))
		if err == nil {
			t.Fatalf("accepted %q", in)
		}
		if strings.Contains(err.Error(), "SECRETMARKERzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz") {
			t.Fatalf("error echoes input: %q", err.Error())
		}
		if len(err.Error()) > 200 {
			t.Fatalf("error too long: %d", len(err.Error()))
		}
	}
}

// The sanitiser defangs links on the way in; the answer must not be able to bring a live one back
// into text a chat client shows (review L1).
func TestParseLinkShapes(t *testing.T) {
	cases := []struct {
		name, text string
		accept     bool
	}{
		{"http", "see http://e.example.org", false},
		{"https in capitals", "see HTTPS://e.example.org", false},
		{"ftp", "ftp://e.example.org/f", false},
		{"javascript", "javascript:alert(1)", false},
		{"data url", "data:text/html,x", false},
		{"mail link", "mailto:a@example.org", false},
		{"bare www host", "go to www.example.org", false},
		{"markdown link", "[here](e.example.org)", false},
		{"markdown image", "![x](y)", false},
		{"defanged stays", "link to hxxps://e.example.org", true},
		{"prose colon", "Data: the Q3 report", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, in := range []string{
				`{"summary":"` + c.text + `","kind":"notice","facts":[]}`,
				`{"summary":"s","kind":"notice","facts":[{"key":"k","value":"` + c.text + `"}]}`,
			} {
				_, err := Parse([]byte(in))
				if c.accept && err != nil {
					t.Fatalf("refused %q: %v", in, err)
				}
				if !c.accept && !errors.Is(err, ErrSchema) {
					t.Fatalf("accepted %q (err %v)", in, err)
				}
			}
		})
	}
}

func FuzzParse(f *testing.F) {
	seeds := []string{
		valid, "", "{}", "[]", "null", "\xef\xbb\xbf" + valid, "{\"summary\":\"\x00\"}",
		"\xff\xfe", strings.Repeat("[", 100000), strings.Repeat("{\"a\":", 100000),
		`{"summary":1e999999999,"kind":"notice","facts":[]}`,
		`{"summary":"s","summary":"t","kind":"notice","facts":[]}`,
		`{"summary":"\ud800","kind":"notice","facts":[]}`,
		valid + valid, valid + "\x00", `{"facts":[{"key":"k","value":"v"}],"kind":"spam","summary":"x"}`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		r, err := Parse(in)
		if err != nil {
			if !errors.Is(err, ErrSchema) {
				t.Fatalf("error is not ErrSchema: %v", err)
			}
			return
		}
		if r.Kind == "" || r.Summary == "" {
			t.Fatalf("accepted an incomplete result: %+v", r)
		}
	})
}
