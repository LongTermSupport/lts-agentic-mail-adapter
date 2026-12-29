package scrub

import (
	"strings"
	"testing"
)

// Unit D, task D5: what is refused before a mail is sent, whoever approved it: a secret in the
// subject or body, a body over the size bound, and any attachment. The built-in secret patterns
// are a floor and a configured pattern only adds to it (the owner's decision on the list is
// recorded in the plan). The secret-shaped samples are assembled at run time so that no literal
// credential sits in the source.

func samples() map[string]string {
	return map[string]string{
		"an access key id":      "key " + "AK" + "IA" + "ABCDEFGHIJKLMNOP" + " is here",
		"a code host token":     "use " + "gh" + "p_" + strings.Repeat("a1", 18) + " to push",
		"a chat token":          "xo" + "xb-1234567890-abcdefghij",
		"a key block":           "-----" + "BEGIN RSA PRIVATE" + " KEY-----\nMIIE",
		"an openssh key block":  "-----" + "BEGIN OPENSSH PRIVATE" + " KEY-----",
		"a bearer header":       "Authorization: Bearer abcdefghijklmnopqrstuvwxyz0123456789",
		"a url with a password": "see https://user:" + "hunter2secret@host.example/path",
	}
}

func TestASecretInTheSubjectOrBodyIsRefused(t *testing.T) {
	s := mustNew(t, Config{})
	for name, text := range samples() {
		if err := s.Check(Draft{Subject: "ok", Body: text}); err == nil {
			t.Errorf("%s in the body passed", name)
		}
		if err := s.Check(Draft{Subject: text, Body: "ok"}); err == nil {
			t.Errorf("%s in the subject passed", name)
		}
	}
}

// The shapes teamchat's own list refuses on the bus: mail leaving the organisation gets no weaker one.
func TestEverySecretShapeOfTheBusIsRefused(t *testing.T) {
	s := mustNew(t, Config{})
	run := strings.Repeat("a1", 20)
	for name, text := range map[string]string{
		"a temporary access key id": "AS" + "IA" + "ABCDEFGHIJKLMNOP",
		"a shorter code host token": "gh" + "p_" + strings.Repeat("a1", 15),
		"a fine-grained token":      "github" + "_pat_" + run,
		"a chat token of type o":    "xo" + "xo-1234567890-abcdefghij",
		"a model provider key":      "key: s" + "k-" + run,
		"a maps key":                "AI" + "za" + strings.Repeat("a", 35),
		"a signed web token":        "ey" + "Jabcdefgh." + "abcdefgh1." + "abcdefgh2",
		"a short bearer":            "bearer " + "abcdefghij123456",
		"a vault text":              "$ANSIBLE" + "_VAULT;1.1;AES256",
		"an upper-case url":         "HTTPS://user:" + "hunter2secret@host.example/",
		"an assignment":             "pass" + "word=hunter2hunter2",
		"a prefixed assignment":     "DB_PASS" + "WORD: hunter2hunter2",
		"a quoted assignment":       `"api` + `_key": "abcdefgh12"`,
	} {
		if err := s.Check(Draft{Subject: "ok", Body: text}); err == nil {
			t.Errorf("%s passed", name)
		}
	}
	for _, text := range []string{
		"The risk-assessment-for-the-whole-project is attached to the wiki.",
		"Your password: see the desk.",
	} {
		if err := s.Check(Draft{Subject: "ok", Body: text}); err != nil {
			t.Errorf("plain text %q refused: %v", text, err)
		}
	}
}

func TestASecretInTheRecipientIsRefused(t *testing.T) {
	s := mustNew(t, Config{})
	to := "gh" + "p_" + strings.Repeat("a1", 18) + "@example.org"
	if err := s.Check(Draft{To: to, Subject: "ok", Body: "ok"}); err == nil {
		t.Error("a token as the local part passed")
	}
	// An address is lower-cased before it gets here, so a shape with capitals is met without them.
	lower := "ak" + "ia" + "abcdefghijklmnop" + "@example.org"
	if err := s.Check(Draft{To: lower, Subject: "ok", Body: "ok"}); err == nil {
		t.Error("a lower-cased key id as the local part passed")
	}
	if err := s.Check(Draft{To: "bob.smith@example.org", Subject: "ok", Body: "ok"}); err != nil {
		t.Errorf("a plain recipient refused: %v", err)
	}
}

func TestPlainMailPasses(t *testing.T) {
	s := mustNew(t, Config{})
	d := Draft{Subject: "Meeting on Tuesday", Body: "Hello Bob,\nThe key point is the schedule.\nTokens of appreciation, Alice.\n"}
	if err := s.Check(d); err != nil {
		t.Errorf("plain mail refused: %v", err)
	}
}

func TestAConfiguredPatternAddsToTheFloorAndNeverRemovesFromIt(t *testing.T) {
	s := mustNew(t, Config{ExtraPatterns: []string{`ACME-[0-9]{6}`}})
	if err := s.Check(Draft{Subject: "s", Body: "code ACME-123456"}); err == nil {
		t.Error("the configured pattern did not refuse")
	}
	if err := s.Check(Draft{Subject: "s", Body: samples()["an access key id"]}); err == nil {
		t.Error("adding a pattern removed a built-in one")
	}
	if _, err := New(Config{ExtraPatterns: []string{`(`}}); err == nil {
		t.Error("a pattern that does not compile was accepted")
	}
	if _, err := New(Config{ExtraPatterns: []string{``}}); err == nil {
		t.Error("an empty pattern, which matches everything, was accepted")
	}
}

func TestTheSizeBoundRefusesAnOverlongBodyOrSubject(t *testing.T) {
	s := mustNew(t, Config{MaxBodyBytes: 100})
	if err := s.Check(Draft{Subject: "s", Body: strings.Repeat("x", 100)}); err != nil {
		t.Errorf("a body at the bound was refused: %v", err)
	}
	if err := s.Check(Draft{Subject: "s", Body: strings.Repeat("x", 101)}); err == nil {
		t.Error("a body over the bound passed")
	}
	if err := s.Check(Draft{Subject: strings.Repeat("s", MaxSubjectBytes+1), Body: "b"}); err == nil {
		t.Error("an over-long subject passed")
	}
}

func TestTheDefaultSizeBoundIsSmallAndFixed(t *testing.T) {
	s := mustNew(t, Config{})
	if err := s.Check(Draft{Subject: "s", Body: strings.Repeat("x", DefaultMaxBodyBytes+1)}); err == nil {
		t.Error("a body over the default bound passed")
	}
	if _, err := New(Config{MaxBodyBytes: -1}); err == nil {
		t.Error("a negative bound was accepted")
	}
}

func TestAnyAttachmentIsRefused(t *testing.T) {
	s := mustNew(t, Config{})
	if err := s.Check(Draft{Subject: "s", Body: "b", Attachments: 1}); err == nil {
		t.Error("a mail with an attachment passed")
	}
}

func TestACheckThatCannotJudgeIsARefusal(t *testing.T) {
	var zero Scrubber
	if err := zero.Check(Draft{Subject: "s", Body: "b"}); err == nil {
		t.Error("an unconfigured scrubber passed a mail: no verdict is never a pass")
	}
}

func mustNew(t *testing.T, c Config) *Scrubber {
	t.Helper()
	s, err := New(c)
	if err != nil {
		t.Fatalf("New(%+v): %v", c, err)
	}
	return s
}
