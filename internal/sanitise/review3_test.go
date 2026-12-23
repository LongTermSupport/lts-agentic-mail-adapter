package sanitise

import "testing"

func TestProseColonsAreNotDefanged(t *testing.T) {
	for _, text := range []string{"Data: Q3 report", "see data: below", "ftp: is old", "data:", "data: text/html"} {
		got, err := Sanitise(Message{From: sender, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		if got.Body != text || hasFlag(got.Flags, FlagLinks) {
			t.Errorf("%q became %q, flags %v", text, got.Body, got.Flags)
		}
	}
}

func TestSchemeShapedTextIsDefanged(t *testing.T) {
	tests := map[string]string{
		"data:text/html;base64,AAA": "data[:]text/html;base64,AAA",
		"data:;base64,AAA":          "data[:];base64,AAA",
		"data:,hello":               "data[:],hello",
		"ftp://h/x":                 "ftp[:]//h/x",
		"vbscript:x":                "vbscript[:]x",
		"file:///etc/x":             "file[:]///etc/x",
		"blob:abc":                  "blob[:]abc",
		"javascript:alert(1)":       "javascript[:]alert(1)",
	}
	for text, want := range tests {
		got, err := Sanitise(Message{From: sender, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		if got.Body != want || !hasFlag(got.Flags, FlagLinks) {
			t.Errorf("%q became %q (want %q), flags %v", text, got.Body, want, got.Flags)
		}
	}
}

func TestEveryScaleArgumentCounts(t *testing.T) {
	hiding := []string{
		"transform:scale(1,0)", "transform:scale(0,1)", "transform:scale(1, 0)",
		"transform:scale3d(1,0,1)", "transform:scale3d(0,1,1)", "transform:scale3d(1,1,0)",
		"transform:matrix(0,0,0,0,0,0)", "transform:matrix(0,0,0,1,0,0)", "transform:matrix(1,0,0,0,0,0)",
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
	for _, d := range []string{"transform:scale(1,1)", "transform:scale3d(1,1,1)", "transform:matrix(1,0,0,1,0,0)"} {
		got, err := Sanitise(markup(`<style>.a{` + d + `}</style><p class="a">words</p>`))
		if err != nil {
			t.Fatal(err)
		}
		if got.Body != "words" || hasFlag(got.Flags, FlagHiddenText) {
			t.Errorf("%q: body %q flags %v", d, got.Body, got.Flags)
		}
	}
}
