package outbound

import (
	"errors"
	"fmt"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/address"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/patterns"
)

// Use is who a mailbox serves. The zero Use is refused, so a configuration that does not say
// never passes for a mailbox of one owner.
type Use int

const (
	// UseShared is a mailbox outsiders write to and several people or agents answer from.
	UseShared Use = iota + 1
	// UseOwn is a mailbox of one owner.
	UseOwn
)

// Mailbox is a sending mailbox: its address in canonical form, the channel a request names it
// by, who it serves, and how many mails a day it sends without a human.
type Mailbox struct {
	Address    string
	Channel    string
	Use        Use
	AutoPerDay int
}

// Policy is the configuration one sending mailbox is judged by: its address and its recipient
// patterns. Build it with LoadPolicy; the zero Policy sends nothing.
type Policy struct {
	mailbox    string
	channel    string
	set        patterns.Set
	autoPerDay int
}

// LoadPolicy reads the policy of m and refuses it whole on any fault. A shared mailbox takes no
// rule with approval = none: the sender cannot tell a reply from any other mail, so every send
// from one needs a human.
func LoadPolicy(m Mailbox, rules []patterns.Rule) (Policy, error) {
	canonical, err := address.Canonical([]string{m.Address})
	if err != nil {
		return Policy{}, fmt.Errorf("outbound: the sending mailbox: %w", err)
	}
	if canonical != m.Address {
		return Policy{}, fmt.Errorf("outbound: the sending mailbox %q is not in its canonical form %q", m.Address, canonical)
	}
	if m.Channel == "" {
		return Policy{}, fmt.Errorf("outbound: the sending mailbox %s names no channel", m.Address)
	}
	if err := checkUse(m.Use, rules); err != nil {
		return Policy{}, fmt.Errorf("outbound: the policy of %s: %w", m.Address, err)
	}
	set, err := patterns.Parse(rules)
	if err != nil {
		return Policy{}, fmt.Errorf("outbound: the policy of %s: %w", m.Address, err)
	}
	return Policy{mailbox: m.Address, channel: m.Channel, set: set, autoPerDay: m.AutoPerDay}, nil
}

func checkUse(u Use, rules []patterns.Rule) error {
	switch u {
	case UseOwn:
		return nil
	case UseShared:
		for i, r := range rules {
			if r.ApprovalNone {
				return fmt.Errorf("pattern rule %d (%q): approval = none is refused for a shared mailbox", i+1, r.Pattern)
			}
		}
		return nil
	}
	return errors.New("it does not say whether the mailbox is shared")
}
