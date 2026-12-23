package sanitise

import "testing"

func TestFileAndBlobProseIsNotDefanged(t *testing.T) {
	for _, text := range []string{"File: report.pdf", "attached file: x", "blob: of text", "blob:abc"} {
		got, err := Sanitise(Message{From: sender, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		if got.Body != text || hasFlag(got.Flags, FlagLinks) {
			t.Errorf("%q became %q, flags %v", text, got.Body, got.Flags)
		}
	}
}

func TestFileAndBlobURLsAreDefanged(t *testing.T) {
	tests := map[string]string{
		"file:///etc/x":      "file[:]///etc/x",
		"file:/x":            "file[:]/x",
		"blob:https://h/id":  "blob[:]hxxps://h/id",
		"FILE:///etc/x":      "file[:]///etc/x",
		"see blob:http://h/": "see blob[:]hxxp://h/",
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

func TestEveryTransformOccurrenceCounts(t *testing.T) {
	got, err := Sanitise(markup(`<style>.a{transform: scale(1) scale(0)}</style><p class="a">words</p>ok`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Body != "ok" || !hasFlag(got.Flags, FlagHiddenText) {
		t.Errorf("body %q flags %v", got.Body, got.Flags)
	}
}
