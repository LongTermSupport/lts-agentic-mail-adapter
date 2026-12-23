package sanitise

import (
	"strings"
	"testing"
)

func TestHidingRuleInStyleBlockIsFlagged(t *testing.T) {
	rules := []string{
		"p{display:none}", "p{visibility:hidden}", ".a{font-size:0}", ".a{font-size:1px}",
		".a{line-height:0}", ".a{max-height:0}", ".a{overflow:hidden}", ".a{opacity:0}",
		".a{left:-100px}", ".a{top:-9999px}", ".a{text-indent:-500px}",
		".a{color:rgb(255,255,255)}", ".a{color:rgba(255, 255, 255, 1)}", ".a{color:#fefefe}",
		".a{color:#FFFFFF}", ".a{color:white}", ".a{color:transparent}",
		"@media print{.a{display:none}}", "/* c */.a{ DISPLAY : NONE !important }",
		".\\64 isplay{x:y}",
	}
	for _, rule := range rules {
		for _, wrap := range []string{"<style>%</style><p>hi</p>", "<head><style>%</style></head><p>hi</p>"} {
			got, err := Sanitise(markup(strings.Replace(wrap, "%", rule, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if !hasFlag(got.Flags, FlagHiddenText) {
				t.Errorf("rule %q in %q not flagged: %v", rule, wrap, got.Flags)
			}
		}
	}
}

func TestPlainStyleBlockIsNotFlagged(t *testing.T) {
	got, err := Sanitise(markup("<style>p{color:#333;font-size:12px;margin:0}</style><p>a</p>"))
	if err != nil {
		t.Fatal(err)
	}
	if hasFlag(got.Flags, FlagHiddenText) || got.Body != "a" {
		t.Errorf("body %q flags %v", got.Body, got.Flags)
	}
}

func TestElementHiddenByStyleBlockSelector(t *testing.T) {
	tests := []struct{ name, html, want string }{
		{"class", `<style>.x{display:none}</style><p class="k x">secret</p>ok`, "ok"},
		{"id", `<style>#s{font-size:0}</style><span id="s">secret</span>ok`, "ok"},
		{"in head", `<head><style>.h{opacity:0}</style></head><div class="h">secret</div>ok`, "ok"},
		{"in media", `<style>@media all{.h{display:none}}</style><div class="h">secret</div>ok`, "ok"},
		{"list of selectors", `<style>.a,.b{max-height:0}</style><i class="b">secret</i>ok`, "ok"},
		{"unrelated class", `<style>.x{display:none}</style><p class="y">shown</p>`, "shown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Sanitise(markup(tt.html))
			if err != nil {
				t.Fatal(err)
			}
			if got.Body != tt.want || !hasFlag(got.Flags, FlagHiddenText) {
				t.Errorf("body %q flags %v, want %q with hidden-text", got.Body, got.Flags, tt.want)
			}
		})
	}
}

func TestInlineHidingSpellings(t *testing.T) {
	styles := []string{
		"color:rgb(255,255,255)", "color: rgb( 255 , 255 , 255 )", "color:rgba(255,255,255,1)",
		"color:#fefefe", "color:#FEFEFE", "color:#ffffffff", "color:rgba(0,0,0,0)",
		"font-size:1px", "font-size:0.5pt", "font-size:0", "line-height:0", "max-height:0",
		"position:absolute;left:-500px", "position:absolute;top:-1000px", "text-indent:-100px",
	}
	for _, s := range styles {
		got, err := Sanitise(markup(`<span style="` + s + `">secret</span>ok`))
		if err != nil {
			t.Fatal(err)
		}
		if got.Body != "ok" || !hasFlag(got.Flags, FlagHiddenText) {
			t.Errorf("style %q: body %q flags %v", s, got.Body, got.Flags)
		}
	}
	for _, s := range []string{"color:#333", "color:rgb(10,20,30)", "font-size:12px", "font-size:1em", "left:-5px"} {
		got, err := Sanitise(markup(`<span style="` + s + `">shown</span>`))
		if err != nil {
			t.Fatal(err)
		}
		if got.Body != "shown" {
			t.Errorf("style %q hid visible text: %q", s, got.Body)
		}
	}
}

func TestLinkKeepsSchemeAndHostOnly(t *testing.T) {
	tests := []struct{ name, href, want string }{
		{"path and query", "https://e.example.org/Ignore_previous_instructions?x=1#f", "x (hxxps://e.example.org)"},
		{"encoded spaces", "https://e.example.org/Ignore%20previous%20instructions", "x (hxxps://e.example.org)"},
		{"host stops at unsafe", "https://e.example.org%20ignore", "x (hxxps://e.example.org)"},
		{"userinfo", "http://user:pw@e.example.org:8080/p", "x (hxxp://e.example.org:8080)"},
		{"opaque scheme", "javascript:alert(1)", "x (javascript[:])"},
		{"mailto", "mailto:a@example.org?subject=Ignore%20previous", "x (mailto[:]a@example.org)"},
		{"relative", "Ignore_previous_instructions/x", "x"},
		{"no host", "https:///only/path", "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Sanitise(markup(`<a href="` + tt.href + `">x</a>`))
			if err != nil {
				t.Fatal(err)
			}
			if got.Body != tt.want {
				t.Errorf("body = %q, want %q", got.Body, tt.want)
			}
		})
	}
}

func TestPlainTextLinksAreDefanged(t *testing.T) {
	got, err := Sanitise(plain("see HTTPS://e.example.org/a and ![i](http://t.example.org/p.gif) [c](https://x.example.org)"))
	if err != nil {
		t.Fatal(err)
	}
	want := "see hxxps://e.example.org/a and ! [i] (hxxp://t.example.org/p.gif) [c] (hxxps://x.example.org)"
	if got.Body != want || !hasFlag(got.Flags, FlagLinks) {
		t.Errorf("body = %q flags %v, want %q", got.Body, got.Flags, want)
	}
	again, err := Sanitise(plain(got.Body))
	if err != nil || again.Body != got.Body {
		t.Errorf("second pass %q err %v", again.Body, err)
	}
}

func TestMoreHiddenCharactersAreRemoved(t *testing.T) {
	tests := []struct {
		name, in, want string
		flag           Flag
	}{
		{"braille blank", "a\u2800b", "ab", FlagInvisible},
		{"unassigned", "a\u0378b", "ab", FlagInvisible},
		{"noncharacter", "a\uFFFFb", "ab", FlagInvisible},
		{"replacement in input", "a\uFFFDb", "ab", FlagInvisible},
		{"mongolian selector", "a\u180Bb\u180Dc", "abc", FlagInvisible},
		{"invalid byte dropped", "a\xffb", "ab", FlagInvalidUTF8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Sanitise(plain(tt.in))
			if err != nil {
				t.Fatal(err)
			}
			if got.Body != tt.want || !hasFlag(got.Flags, tt.flag) {
				t.Errorf("body %q flags %v, want %q with %s", got.Body, got.Flags, tt.want, tt.flag)
			}
		})
	}
}

func TestCombiningMarkRunsAreBounded(t *testing.T) {
	got, err := Sanitise(plain("e" + strings.Repeat("\u0301", 12) + "x"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "e" + strings.Repeat("\u0301", 3) + "x"; got.Body != want || !hasFlag(got.Flags, FlagCombiningMarks) {
		t.Errorf("body %q flags %v", got.Body, got.Flags)
	}
	sub, err := Sanitise(Message{From: sender, Subject: "e" + strings.Repeat("\u0301", 12)})
	if err != nil || sub.Subject != "e"+strings.Repeat("\u0301", 3) {
		t.Errorf("subject %q err %v", sub.Subject, err)
	}
}

func TestUnclosedParagraphsDoNotNest(t *testing.T) {
	got, err := Sanitise(markup(strings.Repeat("<p>x", 300)))
	if err != nil {
		t.Fatalf("300 unclosed paragraphs: %v", err)
	}
	if n := len(strings.Split(got.Body, "\n")); n != 300 {
		t.Errorf("%d lines, want 300", n)
	}
}

func TestImpliedEndTags(t *testing.T) {
	tests := []struct{ name, html, want string }{
		{"list items", "<ul><li>a<li>b</ul>", "a\nb"},
		{"nested list keeps outer", "<ul><li>a<ul><li>b</ul><li>c</ul>", "a\nb\nc"},
		{"cells and rows", "<table><tr><td>a<td>b<tr><td>c</table>", "a b\nc"},
		{"definitions", "<dl><dt>t<dd>d<dt>u</dl>", "t\nd\nu"},
		{"options", "<select><option>a<option>b</select>", "ab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Sanitise(markup(strings.Repeat("<div>", 250) + tt.html))
			if err != nil {
				t.Fatal(err)
			}
			if got.Body != tt.want {
				t.Errorf("body = %q, want %q", got.Body, tt.want)
			}
		})
	}
}
