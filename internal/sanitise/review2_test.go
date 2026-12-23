package sanitise

import (
	"strings"
	"testing"
)

func TestStyleBlockAfterTheElementStillHidesIt(t *testing.T) {
	inputs := []string{
		`<span class="x">words</span><style>.x{display:none}</style>`,
		`<p>ok</p><span class="x">words</span><div><style>.x{display:none}</style></div>`,
	}
	for _, in := range inputs {
		got, err := Sanitise(markup(in))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got.Body, "words") || !hasFlag(got.Flags, FlagHiddenText) {
			t.Errorf("%q: body %q flags %v", in, got.Body, got.Flags)
		}
	}
}

func TestLinkTargetCaps(t *testing.T) {
	label := func(n int) string { return strings.Repeat("a", n) }
	tests := []struct {
		name, href string
		kept       bool
	}{
		{"long scheme", strings.Repeat("ignore-all-previous-instructions-", 6) + ":x", false},
		{"scheme at cap", strings.Repeat("a", 16) + ":x", true},
		{"long mailto", "mailto:" + label(300) + "@example.org", false},
		{"long host label", "http://" + label(64) + ".example.org/", false},
		{"label at cap", "http://" + label(63) + ".example.org/", true},
		{"long host", "http://" + strings.Join([]string{label(63), label(63), label(63), label(63)}, ".") + "/", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Sanitise(markup(`<a href="` + tt.href + `">go</a>`))
			if err != nil {
				t.Fatal(err)
			}
			if tt.kept {
				if got.Body == "go" {
					t.Errorf("target dropped: %q", got.Body)
				}
				return
			}
			if got.Body != "go" || !hasFlag(got.Flags, FlagOversize) {
				t.Errorf("body %q flags %v, want the bare text with oversize", got.Body, got.Flags)
			}
		})
	}
}

func TestMoreHidingDeclarations(t *testing.T) {
	hiding := []string{
		"mso-hide:all", "width:0", "height:0px", "clip:rect(0,0,0,0)", "clip-path:inset(50%)",
		"transform:scale(0)", "transform:scale(0, 0)",
	}
	for _, d := range hiding {
		got, err := Sanitise(markup(`<style>.a{` + d + `}</style><p class="a">words</p>ok`))
		if err != nil {
			t.Fatal(err)
		}
		if got.Body != "ok" || !hasFlag(got.Flags, FlagHiddenText) {
			t.Errorf("%q: body %q flags %v", d, got.Body, got.Flags)
		}
	}
	for _, d := range []string{"transform:scale(1)", "width:100%", "height:auto", "clip:auto", "clip-path:none", "mso-hide:none"} {
		got, err := Sanitise(markup(`<style>.a{` + d + `}</style><p class="a">words</p>`))
		if err != nil {
			t.Fatal(err)
		}
		if got.Body != "words" || hasFlag(got.Flags, FlagHiddenText) {
			t.Errorf("%q: body %q flags %v", d, got.Body, got.Flags)
		}
	}
}

// The style scan reads no media query and no cascade, so it drops more than a browser hides:
// that is chosen. Text a rule might hide is dropped and flagged rather than kept.
func TestOverDroppingIsIntended(t *testing.T) {
	tests := []struct{ name, html string }{
		{"hide rule under media hides the class everywhere", `<style>@media print{.x{display:none}}</style><p class="x">words</p>`},
		{"bare tag rule hides every such element", `<style>body{color:#fff}</style><body>words</body>`},
		{"hide rule inside an mso conditional comment still counts", `<!--[if mso]><style>.x{display:none}</style><![endif]--><p class="x">words</p>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Sanitise(markup(tt.html))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(got.Body, "words") || !hasFlag(got.Flags, FlagHiddenText) {
				t.Errorf("body %q flags %v", got.Body, got.Flags)
			}
		})
	}
}

func TestEveryFieldIsDefanged(t *testing.T) {
	m := Message{
		From:        sender + " see https://evil.example/x",
		To:          sender,
		Subject:     "read http://evil.example/a ![i](ftp://evil.example/b)",
		Headers:     map[string]string{"List-Id": "<javascript:alert(1)>"},
		Text:        "visit ftp://evil.example/c or data:text/html,x or javascript:alert(1) and metadata:fine",
		Attachments: []Attachment{{Name: "https://evil.example/p.txt", Size: 1}},
	}
	got, err := Sanitise(m)
	if err != nil {
		t.Fatal(err)
	}
	all := []string{got.From, got.Subject, got.Headers["List-Id"], got.Attachments[0].Name, got.Body}
	for _, s := range all {
		for _, live := range []string{"http://", "https://", "ftp://", "javascript:", "!["} {
			if strings.Contains(strings.ToLower(s), live) {
				t.Errorf("%q still holds %q", s, live)
			}
		}
	}
	if strings.Contains(strings.ToLower(got.Body), " data:") {
		t.Errorf("data: scheme left live: %q", got.Body)
	}
	if !strings.Contains(got.Body, "metadata:fine") {
		t.Errorf("a scheme name inside a word was changed: %q", got.Body)
	}
	if !hasFlag(got.Flags, FlagLinks) {
		t.Errorf("flags %v", got.Flags)
	}
	again, err := Sanitise(Message{From: got.From, Text: got.Body})
	if err != nil || again.Body != got.Body {
		t.Errorf("not idempotent: %q then %q (%v)", got.Body, again.Body, err)
	}
}
