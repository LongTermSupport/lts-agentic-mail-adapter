package outbound

import (
	"fmt"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/address"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/patterns"
)

// Policy is the configuration one sending mailbox is judged by: its address and its recipient
// patterns. Build it with LoadPolicy; the zero Policy sends nothing.
type Policy struct {
	mailbox string
	set     patterns.Set
}

// LoadPolicy reads the policy of mailbox, given in its canonical form, and refuses it whole on any
// fault.
func LoadPolicy(mailbox string, rules []patterns.Rule) (Policy, error) {
	canonical, err := address.Canonical([]string{mailbox})
	if err != nil {
		return Policy{}, fmt.Errorf("outbound: the sending mailbox: %w", err)
	}
	if canonical != mailbox {
		return Policy{}, fmt.Errorf("outbound: the sending mailbox %q is not in its canonical form %q", mailbox, canonical)
	}
	set, err := patterns.Parse(rules)
	if err != nil {
		return Policy{}, fmt.Errorf("outbound: the policy of %s: %w", mailbox, err)
	}
	return Policy{mailbox: mailbox, set: set}, nil
}
