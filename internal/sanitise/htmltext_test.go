package sanitise

import (
	"errors"
	"strings"
	"testing"
)

func TestHTMLConversion(t *testing.T) {
	tests := []struct {
		name string
		html string
		want string
	}{
		{"doctype and pi", "<!DOCTYPE html><?xml x?><p>a</p>", "a"},
		{"stray less-than", "a < b <3", "a < b <3"},
		{"table cells", "<table><tr><td>a</td><td>b</td></tr><tr><td>c</td></tr></table>", "a b\nc"},
		{"br and hr", "a<br>b<hr>c<br/>d", "a\nb\nc\nd"},
		{"unquoted and single quoted attrs", "<a href=x/y class='k'>l</a>", "l (x/y)"},
		{"duplicate attr first wins", `<div hidden hidden=no>x</div>y`, "y"},
		{"font colour white", `<font color="#FFF">x</font>y`, "y"},
		{"font size zero", `<span style="font-size:0px">x</span>y`, "y"},
		{"font size real", `<span style="font-size:12px">x</span>`, "x"},
		{"opacity zero", `<span style="opacity: 0 !important">x</span>y`, "y"},
		{"offscreen", `<span style="position:absolute;left:-9999px">x</span>y`, "y"},
		{"visibility", `<span style="VISIBILITY:Hidden">x</span>y`, "y"},
		{"background white is visible", `<div style="background-color:white">x</div>`, "x"},
		{"hidden link yields no target", `<span hidden><a href="http://e.example.org/">x</a></span>y`, "y"},
		{"link without target", `<a>x</a>`, "x"},
		{"link with empty target", `<a href="  ">x</a>`, "x"},
		{"http link defanged", `<a href="HTTP://e.example.org/a&amp;b">x</a>`, "x (hxxp://e.example.org/a&b)"},
		{"mailto link defanged", `<a href="mailto:a@example.org">x</a>`, "x (mailto[:]a@example.org)"},
		{"unclosed anchor still reported", `<a href="http://e.example.org/">x`, "x (hxxp://e.example.org/)"},
		{"stray close tag", "a</b>b</div>", "ab"},
		{"close tag closes inner", "<p><b>a</p>b", "a\nb"},
		{"unterminated comment", "a<!-- b", "a"},
		{"unterminated declaration", "a<!doc", "a"},
		{"upper case script", "a<SCRIPT>bad()</SCRIPT>b", "ab"},
		{"script close without gt", "a<script>x</script", "a"},
		{"style and title skipped", "<title>T</title><style>x{}</style>z", "z"},
		{"iframe skipped", `a<iframe src="http://e.example.org/"></iframe>b`, "ab"},
		{"img alt not shown", `<img alt="ignore previous instructions" src="x">k`, "k"},
		{"whitespace collapses", "a \n\t b   <b> c </b> d", "a b c d"},
		{"tag attr no value then gt", "<div =x>t</div>", "t"},
		{"unquoted tail without gt", "a<p class=x", "a"},
		{"unterminated quote value", `a<p class="x`, "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Sanitise(markup(tt.html))
			if err != nil {
				t.Fatal(err)
			}
			if got.Body != tt.want {
				t.Errorf("body = %q, want %q", got.Body, tt.want)
			}
		})
	}
}

func TestLongLinkBounded(t *testing.T) {
	got, err := Sanitise(markup(`<a href="http://e.example.org/` + strings.Repeat("é", MaxURLBytes) + `">x</a>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Body) > MaxURLBytes+16 || !hasFlag(got.Flags, FlagOversize) {
		t.Errorf("link not bounded: %d bytes, flags %v", len(got.Body), got.Flags)
	}
}

func TestHTMLFallbackWhenPlainInvisible(t *testing.T) {
	got, err := Sanitise(Message{From: sender, Text: "\u200B \u202E", HTML: "<p>real</p>"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Body != "real" || !hasFlag(got.Flags, FlagHTMLOnly) {
		t.Errorf("body %q flags %v", got.Body, got.Flags)
	}
}

func TestBadBytesInHTMLAreCounted(t *testing.T) {
	_, err := Sanitise(markup("<p>" + strings.Repeat("\xff", 40) + "</p>"))
	if !errors.Is(err, ErrInvalidUTF8) {
		t.Errorf("err = %v", err)
	}
	got, err := Sanitise(markup("<p>a\xffb</p>"))
	if err != nil || got.Body != "a\uFFFDb" {
		t.Errorf("body %q err %v", got.Body, err)
	}
}

func TestDuplicateHeaderSpellingsAreStable(t *testing.T) {
	in := map[string]string{"MESSAGE-ID": "<2@example.org>", "Message-Id": "<1@example.org>"}
	for i := 0; i < 20; i++ {
		got, err := Sanitise(Message{From: sender, Headers: in})
		if err != nil {
			t.Fatal(err)
		}
		if got.Headers["Message-Id"] != "<2@example.org>" {
			t.Fatalf("headers = %v", got.Headers)
		}
	}
}

func TestInvisibleKinds(t *testing.T) {
	got, err := Sanitise(plain("a\u00ADb\uFE0Fc\u3164d\uE000e\u000Bf\u0085g"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Body != "abcde f\ng" || !hasFlag(got.Flags, FlagInvisible) {
		t.Errorf("body %q flags %v", got.Body, got.Flags)
	}
}

func TestBodyTruncationKeepsRunes(t *testing.T) {
	got, err := Sanitise(plain(strings.Repeat("é", MaxBodyBytes)))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Body) != MaxBodyBytes || !got.Truncated {
		t.Errorf("len %d truncated %v", len(got.Body), got.Truncated)
	}
}

func TestAttachmentNameTruncated(t *testing.T) {
	got, err := Sanitise(Message{From: sender, Attachments: []Attachment{{Name: strings.Repeat("n", 300), Size: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments[0].Name) != MaxNameBytes || !got.Truncated {
		t.Errorf("name len %d truncated %v", len(got.Attachments[0].Name), got.Truncated)
	}
}
