// Package patterns holds the recipient patterns of the outbound path and the order a send is
// decided in (unit D, task D2). It reads a pattern strictly: a malformed one refuses the whole
// list, never skips a rule. It decides on one canonical recipient (internal/address).
package patterns

import (
	"fmt"
	"strings"
)

// Kind is what a rule does: allow a recipient, or exclude it.
type Kind int

const (
	// Allow names recipients that may be sent to.
	Allow Kind = iota + 1
	// Exclude names recipients that are never sent to, whatever else says.
	Exclude
)

// Rule is one configured pattern. ApprovalNone is an allow's statement that a send to a recipient
// it matches needs no human; an exclude never carries it.
type Rule struct {
	Kind         Kind
	Pattern      string
	ApprovalNone bool
	// PerDay is the most mails a day the pattern sends without a human. An allow with
	// ApprovalNone states it, and no other rule may.
	PerDay int
}

// Cap is the daily limit of one pattern that sends without a human.
type Cap struct {
	Pattern string
	PerDay  int
}

// Decision is what a recipient's send needs.
type Decision int

const (
	// Refuse is a recipient an exclude names: no approval overrides it.
	Refuse Decision = iota + 1
	// NeedHuman is a send a verified human must approve first.
	NeedHuman
	// SendWithoutHuman is a send at least one allow covers and every allow that covers it
	// says needs no approval.
	SendWithoutHuman
)

func (d Decision) String() string {
	switch d {
	case Refuse:
		return "refuse"
	case NeedHuman:
		return "need-human"
	case SendWithoutHuman:
		return "send"
	}
	return fmt.Sprintf("decision(%d)", int(d))
}

type form int

const (
	formAny      form = iota // the whole pattern is `*`
	formExact                // local@domain
	formDomain               // *@domain
	formSubs                 // *@*.domain
	formPrefixed             // prefix*@domain
)

type rule struct {
	kind   Kind
	form   form
	local  string // the exact local, or the prefix
	domain string // the domain, or the parent domain of formSubs
	none   bool
	limit  Cap // set when none is
}

// Set is a parsed list of rules, in the order they were given.
type Set struct{ rules []rule }

// Parse reads rules strictly. A rule of no kind, an exclude with approval = none, approval = none
// on a pattern that covers addresses anyone may obtain, or a pattern that is none of the five forms
// refuses the whole list, naming the rule.
func Parse(rules []Rule) (Set, error) {
	out := make([]rule, 0, len(rules))
	for i, r := range rules {
		p, err := parseRule(r)
		if err != nil {
			return Set{}, fmt.Errorf("pattern rule %d (%q): %w", i+1, r.Pattern, err)
		}
		out = append(out, p)
	}
	return Set{rules: out}, nil
}

func parseRule(r Rule) (rule, error) {
	if r.Kind != Allow && r.Kind != Exclude {
		return rule{}, fmt.Errorf("it is neither an allow nor an exclude")
	}
	if r.Kind == Exclude && r.ApprovalNone {
		return rule{}, fmt.Errorf("an exclude takes no approval setting")
	}
	p, err := parsePattern(r.Pattern)
	if err != nil {
		return rule{}, err
	}
	p.kind, p.none = r.Kind, r.ApprovalNone
	if r.ApprovalNone != (r.PerDay > 0) || r.PerDay < 0 {
		return rule{}, fmt.Errorf("approval = none and a daily limit above nought go together, or neither")
	}
	if p.none {
		p.limit = Cap{Pattern: r.Pattern, PerDay: r.PerDay}
		if err := checkNoApproval(p); err != nil {
			return rule{}, err
		}
	}
	return p, nil
}

func parsePattern(s string) (rule, error) {
	if s == "*" {
		return rule{form: formAny}, nil
	}
	local, domain, ok := strings.Cut(s, "@")
	if !ok || strings.Contains(domain, "@") || local == "" || domain == "" {
		return rule{}, fmt.Errorf("it is not local@domain")
	}
	sub := strings.HasPrefix(domain, "*.")
	if sub {
		if local != "*" {
			return rule{}, fmt.Errorf("a subdomain star goes only with a local part of *")
		}
		domain = strings.TrimPrefix(domain, "*.")
	}
	if !validDomain(domain) {
		return rule{}, fmt.Errorf("its domain is not lower-case labels of letters, digits and hyphens")
	}
	switch {
	case sub:
		return rule{form: formSubs, domain: domain}, nil
	case local == "*":
		return rule{form: formDomain, domain: domain}, nil
	case strings.Contains(local, "*"):
		prefix, last := strings.CutSuffix(local, "*")
		if !last || strings.Contains(prefix, "*") || !validLocal(prefix) {
			return rule{}, fmt.Errorf("a star ends the local part, once, after a plain prefix")
		}
		return rule{form: formPrefixed, local: prefix, domain: domain}, nil
	case !validLocal(local):
		return rule{}, fmt.Errorf("its local part holds a character no address of ours has")
	}
	return rule{form: formExact, local: local, domain: domain}, nil
}

// atext is what the local part may hold besides lower-case letters, digits and dots. Percent and
// bang are not in it: internal/address refuses them in a recipient.
const atext = "#$&'+/=?^_`{|}~-"

func validLocal(s string) bool {
	if s == "" || strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") || strings.Contains(s, "..") {
		return false
	}
	for _, r := range s {
		if !isLowerOrDigit(r) && r != '.' && !strings.ContainsRune(atext, r) {
			return false
		}
	}
	return true
}

func isLowerOrDigit(r rune) bool { return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' }

func validDomain(s string) bool {
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, r := range l {
			if !isLowerOrDigit(r) && r != '-' {
				return false
			}
		}
	}
	return true
}

// matches is whether r names addr, a canonical recipient.
func (r rule) matches(addr string) bool {
	local, domain, ok := strings.Cut(addr, "@")
	if !ok || strings.Contains(domain, "@") {
		return false
	}
	switch r.form {
	case formAny:
		return true
	case formExact:
		return local == r.local && domain == r.domain
	case formDomain:
		return domain == r.domain
	case formSubs:
		head, found := strings.CutSuffix(domain, "."+r.domain)
		return found && head != ""
	case formPrefixed:
		return strings.HasPrefix(local, r.local) && domain == r.domain
	}
	return false
}

// Caps are the daily limits of the patterns that let a send to addr through without a human.
func (s Set) Caps(addr string) []Cap {
	var out []Cap
	for _, r := range s.rules {
		if r.kind == Allow && r.none && r.matches(addr) {
			out = append(out, r.limit)
		}
	}
	return out
}

// withoutTag is addr with a plus tag stripped from its local part, addr itself when it has none.
func withoutTag(addr string) string {
	local, domain, ok := strings.Cut(addr, "@")
	if !ok {
		return addr
	}
	if plain, _, tagged := strings.Cut(local, "+"); tagged {
		return plain + "@" + domain
	}
	return addr
}

// Decide is what a send to addr, a canonical recipient, needs. An exclude that names addr, or addr
// with its plus tag stripped, refuses it and nothing overrides that. Otherwise a send needs no
// human only when at least one allow matches the full string and every matching allow says
// approval = none; a matching allow silent on approval, or no matching allow at all (the empty
// list included), asks a human.
func (s Set) Decide(addr string) Decision {
	stripped := withoutTag(addr)
	matched, allNone := false, true
	for _, r := range s.rules {
		switch r.kind {
		case Exclude:
			if r.matches(addr) || r.matches(stripped) {
				return Refuse
			}
		case Allow:
			if r.matches(addr) {
				matched = true
				allNone = allNone && r.none
			}
		}
	}
	if matched && allNone {
		return SendWithoutHuman
	}
	return NeedHuman
}
