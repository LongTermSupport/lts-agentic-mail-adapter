// Package scrub refuses, before a mail is sent and whoever approved it, a secret in the recipient,
// subject or body, a body over the size bound, and any attachment (unit D, task D5). The built-in
// secret patterns are a floor: a configured pattern only adds to it. A scrubber that was never
// built judges nothing, and no verdict is a refusal.
//
// This is hygiene against an accident, not a barrier to exfiltration: an encoded, split or
// paraphrased secret passes any list of patterns, and so does private data that is no credential.
package scrub

import (
	"errors"
	"fmt"
	"regexp"
)

const (
	// DefaultMaxBodyBytes is the body bound when none is configured.
	DefaultMaxBodyBytes = 64 * 1024
	// MaxSubjectBytes is the subject bound.
	MaxSubjectBytes = 998
)

// floor is the built-in secret shapes: the twelve of teamchat's own list (its proto/secret.go), to
// be kept in step with it. Only the short sk- prefix needs a word start before it, or ordinary
// words would match; the others refuse with or without one, which is stricter than the bus.
var floor = []string{
	`-{5}BEGIN[A-Z0-9 ]*PRIVATE KEY-{5}`,
	`gh[pousr]_[A-Za-z0-9]{30,}`,
	`github_pat_[A-Za-z0-9_]{20,}`,
	`(?:AKIA|ASIA)[0-9A-Z]{16}`,
	`xox[abposr]-[A-Za-z0-9-]{10,}`,
	`(?:^|[^\p{L}\p{N}_])sk-[A-Za-z0-9_-]{20,}`,
	`AIza[0-9A-Za-z_-]{35}`,
	`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`,
	`(?i)bearer\s+[A-Za-z0-9._~+/=-]{16,}`,
	`\$ANSIBLE_VAULT;`,
	`[A-Za-z][A-Za-z0-9+.-]*://[^\s/:@]+:[^\s/@]+@`,
	`(?i)(?:password|passwd|pwd|secret|token|access[_-]?token|api[_-]?key|access[_-]?key` +
		`|private[_-]?key|client[_-]?secret)["']?\s*[:=]\s*["']?[^\s"']{8,}`,
}

// Config is what a deployment may set.
type Config struct {
	// ExtraPatterns are regular expressions refused in addition to the floor.
	ExtraPatterns []string
	// MaxBodyBytes is the body bound; 0 means DefaultMaxBodyBytes.
	MaxBodyBytes int
}

// Draft is the mail to be checked. To is the canonical recipient: its local part can carry data out
// as well as the text can.
type Draft struct {
	To, Subject, Body string
	Attachments       int
}

// pattern is one secret shape, and the same shape in any case for the recipient, which is
// lower-cased before it is checked.
type pattern struct{ exact, anyCase *regexp.Regexp }

// Scrubber checks drafts. Build it with New.
type Scrubber struct {
	patterns []pattern
	maxBody  int
}

// New compiles the floor and the configured patterns. A pattern that does not compile, an empty
// one (it matches everything) or a negative bound is an error.
func New(c Config) (*Scrubber, error) {
	if c.MaxBodyBytes < 0 {
		return nil, errors.New("scrub: the body bound is negative")
	}
	bound := c.MaxBodyBytes
	if bound == 0 {
		bound = DefaultMaxBodyBytes
	}
	all := append(append([]string{}, floor...), c.ExtraPatterns...)
	s := &Scrubber{maxBody: bound}
	for i, p := range all {
		if p == "" {
			return nil, fmt.Errorf("scrub: pattern %d is empty", i+1)
		}
		exact, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("scrub: pattern %d does not compile: %w", i+1, err)
		}
		anyCase, err := regexp.Compile("(?i)" + p)
		if err != nil {
			return nil, fmt.Errorf("scrub: pattern %d does not compile in any case: %w", i+1, err)
		}
		s.patterns = append(s.patterns, pattern{exact: exact, anyCase: anyCase})
	}
	return s, nil
}

// Check is nil only for a draft with no attachment, within the bounds, that no pattern matches.
// It never says what matched, so a refusal does not repeat the secret.
func (s *Scrubber) Check(d Draft) error {
	if s == nil || len(s.patterns) == 0 {
		return errors.New("scrub: no scrubber is configured, so nothing is judged and the mail is refused")
	}
	if d.Attachments > 0 {
		return errors.New("scrub: a mail with an attachment is refused")
	}
	if len(d.Subject) > MaxSubjectBytes {
		return fmt.Errorf("scrub: the subject is over %d bytes", MaxSubjectBytes)
	}
	if len(d.Body) > s.maxBody {
		return fmt.Errorf("scrub: the body is over %d bytes", s.maxBody)
	}
	for i, p := range s.patterns {
		if p.exact.MatchString(d.Subject) || p.exact.MatchString(d.Body) || p.anyCase.MatchString(d.To) {
			return fmt.Errorf("scrub: the recipient, subject or body matches secret pattern %d", i+1)
		}
	}
	return nil
}
