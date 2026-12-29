package outbound

import (
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/patterns"
)

// A policy is the sending mailbox and its recipient patterns, read together and refused whole.

func TestAPolicyIsRefusedWhole(t *testing.T) {
	good := []patterns.Rule{allow("*@ok.org", false)}
	for name, tc := range map[string]struct {
		mailbox string
		rules   []patterns.Rule
	}{
		"no mailbox":            {"", good},
		"no address":            {"team", good},
		"not the canonical one": {"Team@Example.org", good},
		"a header in it":        {"team@example.org\r\nBcc: x@example.invalid", good},
		"a malformed pattern":   {mailbox, []patterns.Rule{allow("ok.org", false)}},
	} {
		if _, err := LoadPolicy(tc.mailbox, tc.rules); err == nil {
			t.Errorf("%s: the policy loaded", name)
		}
	}
	if _, err := LoadPolicy(mailbox, good); err != nil {
		t.Errorf("a good policy was refused: %v", err)
	}
}
