package address

import (
	"strings"
	"testing"
)

// Unit D, task D1: one recipient, in one canonical form, is both what a pattern is matched
// against and what the mail is sent to. Everything the contract lists is refused, never repaired.

func TestCanonicalRecipient(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"plain":                {"alice@example.org", "alice@example.org"},
		"case":                 {"Alice.Smith@Example.ORG", "alice.smith@example.org"},
		"trailing dot":         {"alice@example.org.", "alice@example.org"},
		"punycode":             {"alice@bücher.example", "alice@xn--bcher-kva.example"},
		"already punycode":     {"alice@xn--bcher-kva.example", "alice@xn--bcher-kva.example"},
		"plus tag":             {"alice+tag@example.org", "alice+tag@example.org"},
		"upper-case punycode":  {"alice@BÜCHER.example", "alice@xn--bcher-kva.example"},
		"subdomain, many dots": {"a@mail.eu.example.org", "a@mail.eu.example.org"},
	} {
		got, err := Canonical([]string{tc.in})
		if err != nil {
			t.Errorf("%s: %q refused: %v", name, tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: %q gave %q, want %q", name, tc.in, got, tc.want)
		}
	}
}

func TestCanonicalRefusesWhatTheContractListsAndRepairsNothing(t *testing.T) {
	for name, in := range map[string]string{
		"quoted local part": `"alice smith"@example.org`,
		"comment":           "alice(comment)@example.org",
		"ip literal":        "alice@[192.0.2.1]",
		"ipv6 literal":      "alice@[IPv6:2001:db8::1]",
		"bare ip":           "alice@192.0.2.1",
		"group":             "friends: alice@example.org, bob@example.org;",
		"display name":      "Alice <alice@example.org>",
		"angle brackets":    "<alice@example.org>",
		"list":              "alice@example.org, bob@example.org",
		"semicolon list":    "alice@example.org; bob@example.org",
		"cr":                "alice@example.org\r",
		"lf":                "alice@example.org\nBcc: x@example.org",
		"crlf inside":       "alice@exam\r\nple.org",
		"no at":             "alice.example.org",
		"two ats":           "a@b@example.org",
		"empty":             "",
		"empty local":       "@example.org",
		"empty domain":      "alice@",
		"no dot in domain":  "alice@localhost",
		"nul":               "alice@exam\x00ple.org",
		"space in middle":   "ali ce@example.org",
		"leading hyphen":    "alice@-example.org",
		"empty label":       "alice@example..org",
		"double trailing":   "alice@example.org..",
		"percent routing":   "alice%other.example@relay.example",
		"bang routing":      "other.example!alice@relay.example",
		"leading space":     " alice@example.org",
		"trailing space":    "alice@example.org ",
		"only spaces":       "  ",
	} {
		if got, err := Canonical([]string{in}); err == nil {
			t.Errorf("%s: %q was accepted as %q", name, in, got)
		}
	}
}

func TestCanonicalWantsExactlyOneRecipient(t *testing.T) {
	for name, in := range map[string][]string{
		"none":           nil,
		"empty list":     {},
		"two (to, cc)":   {"alice@example.org", "bob@example.org"},
		"the same twice": {"alice@example.org", "alice@example.org"},
		"one and empty":  {"alice@example.org", ""},
	} {
		if got, err := Canonical(in); err == nil {
			t.Errorf("%s: accepted as %q", name, got)
		}
	}
}

func TestACanonicalFormIsAFixedPoint(t *testing.T) {
	first, err := Canonical([]string{"Alice@BÜCHER.example."})
	if err != nil {
		t.Fatal(err)
	}
	second, err := Canonical([]string{first})
	if err != nil || second != first {
		t.Errorf("canonical %q again gave %q, %v", first, second, err)
	}
	if strings.ContainsAny(first, "\r\n ") {
		t.Errorf("canonical %q holds whitespace", first)
	}
}
