// Package address canonicalises the one recipient of an outbound mail (unit D, task D1). The
// canonical string is both what a pattern is matched against and what the mail is sent to, so
// the two can never differ. A form the contract lists is refused, never repaired.
package address

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/net/idna"
)

const (
	maxLocal  = 64
	maxDomain = 253
	maxLabel  = 63
)

// atext is what a dot-atom local part may hold besides letters and digits (RFC 5322); a quoted
// string is not one of the forms taken, and neither are percent and bang, which a relay may read as
// a route to another address than the one matched.
const atext = "#$&'*+/=?^_`{|}~-"

// Canonical is the one canonical recipient of recipients: exactly one address, lower-cased, its
// domain without a trailing dot and in punycode. Cc, Bcc, a second recipient, a quoted local part,
// a comment, an IP-literal domain, a group, a display name, a list, percent or bang routing, a
// space anywhere (at either end too) and any control character (CR and LF among them) are refused.
func Canonical(recipients []string) (string, error) {
	if len(recipients) != 1 {
		return "", fmt.Errorf("exactly one recipient is allowed, got %d", len(recipients))
	}
	raw := recipients[0]
	if raw == "" {
		return "", errors.New("the recipient is empty")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("the recipient holds a control character")
		}
		if strings.ContainsRune(` "()<>[]\,;:`, r) {
			return "", fmt.Errorf("the recipient holds %q: a quoted part, comment, group, list, display name or IP literal is refused", r)
		}
	}
	local, domain, ok := strings.Cut(raw, "@")
	if !ok || strings.Contains(domain, "@") {
		return "", errors.New("the recipient is not exactly one local@domain")
	}
	local, err := canonicalLocal(local)
	if err != nil {
		return "", err
	}
	domain, err = canonicalDomain(domain)
	if err != nil {
		return "", err
	}
	return local + "@" + domain, nil
}

func canonicalLocal(local string) (string, error) {
	if local == "" || len(local) > maxLocal {
		return "", errors.New("the local part is empty or longer than 64 bytes")
	}
	if strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return "", errors.New("the local part has an empty dot-atom")
	}
	for _, r := range local {
		if !isLetterOrDigit(r) && r != '.' && !strings.ContainsRune(atext, r) {
			return "", fmt.Errorf("the local part holds %q", r)
		}
	}
	return strings.ToLower(local), nil
}

func isLetterOrDigit(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

func canonicalDomain(domain string) (string, error) {
	domain = strings.TrimSuffix(domain, ".")
	if domain == "" {
		return "", errors.New("the domain is empty")
	}
	ascii, err := idna.Lookup.ToASCII(domain)
	if err != nil {
		return "", fmt.Errorf("the domain is not a valid internationalised name: %w", err)
	}
	ascii = strings.ToLower(ascii)
	if len(ascii) > maxDomain {
		return "", errors.New("the domain is longer than 253 bytes")
	}
	labels := strings.Split(ascii, ".")
	if len(labels) < 2 {
		return "", errors.New("the domain has no dot: a bare host is refused")
	}
	for _, l := range labels {
		if l == "" || len(l) > maxLabel || l[0] == '-' || l[len(l)-1] == '-' {
			return "", errors.New("the domain has an empty, over-long or hyphen-edged label")
		}
		for _, r := range l {
			if !isLetterOrDigit(r) && r != '-' {
				return "", fmt.Errorf("the domain holds %q", r)
			}
		}
	}
	if top := labels[len(labels)-1]; strings.Trim(top, "0123456789") == "" {
		return "", errors.New("the domain is an IP address: refused")
	}
	return ascii, nil
}
