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
