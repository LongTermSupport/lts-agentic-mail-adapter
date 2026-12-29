// Package scrub refuses, before a mail is sent and whoever approved it, a secret in the subject or
// body, a body over the size bound, and any attachment (unit D, task D5). The built-in secret
// patterns are a floor: a configured pattern only adds to it. A scrubber that was never built
// judges nothing, and no verdict is a refusal.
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

// floor is the built-in secret shapes.
var floor = []string{
	`AKIA[0-9A-Z]{16}`,
	`gh[pousr]_[A-Za-z0-9]{36,}`,
	`xox[abprs]-[A-Za-z0-9-]{10,}`,
	`-----BEGIN [A-Z ]*PRIVATE KEY-----`,
	`(?i)bearer\s+[A-Za-z0-9._~+/=-]{20,}`,
	`[a-z][a-z0-9+.-]*://[^\s/:@]+:[^\s/@]+@`,
}

// Config is what a deployment may set.
type Config struct {
	// ExtraPatterns are regular expressions refused in addition to the floor.
	ExtraPatterns []string
	// MaxBodyBytes is the body bound; 0 means DefaultMaxBodyBytes.
	MaxBodyBytes int
}

// Draft is the mail to be checked.
type Draft struct {
	Subject, Body string
	Attachments   int
}

// Scrubber checks drafts. Build it with New.
type Scrubber struct {
	patterns []*regexp.Regexp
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
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("scrub: pattern %d does not compile: %w", i+1, err)
		}
		s.patterns = append(s.patterns, re)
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
	for i, re := range s.patterns {
		if re.MatchString(d.Subject) || re.MatchString(d.Body) {
			return fmt.Errorf("scrub: the subject or body matches secret pattern %d", i+1)
		}
	}
	return nil
}
