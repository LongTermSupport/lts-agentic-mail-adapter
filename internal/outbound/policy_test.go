package outbound

import (
	"context"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/patterns"
)

// A policy is the sending mailbox and its recipient patterns, read together and refused whole.

func TestAPolicyIsRefusedWhole(t *testing.T) {
	good := []patterns.Rule{allow("*@ok.org", false)}
	for name, tc := range map[string]struct {
		mailbox Mailbox
		rules   []patterns.Rule
	}{
		"no mailbox":            {Mailbox{Use: UseOwn}, good},
		"no address":            {Mailbox{Address: "team", Use: UseOwn}, good},
		"not the canonical one": {Mailbox{Address: "Team@Example.org", Use: UseOwn}, good},
		"a header in it":        {Mailbox{Address: "team@example.org\r\nBcc: x@example.invalid", Use: UseOwn}, good},
		"no use stated":         {Mailbox{Address: mailbox}, good},
		"an unknown use":        {Mailbox{Address: mailbox, Use: 99}, good},
		"a malformed pattern":   {Mailbox{Address: mailbox, Use: UseOwn}, []patterns.Rule{allow("ok.org", false)}},
	} {
		if _, err := LoadPolicy(tc.mailbox, tc.rules); err == nil {
			t.Errorf("%s: the policy loaded", name)
		}
	}
	for _, use := range []Use{UseOwn, UseShared} {
		if _, err := LoadPolicy(Mailbox{Address: mailbox, Use: use}, good); err != nil {
			t.Errorf("a good policy of use %d was refused: %v", use, err)
		}
	}
}

func TestASharedMailboxTakesNoRuleThatSkipsTheHuman(t *testing.T) {
	shared := Mailbox{Address: mailbox, Use: UseShared}
	for name, rules := range map[string][]patterns.Rule{
		"alone":          {allow("a@ok.org", true)},
		"after another":  {allow("*@kept.org", false), allow("*@ok.org", true)},
		"and an exclude": {{Kind: patterns.Exclude, Pattern: "*@ok.org"}, allow("*@ok.org", true)},
	} {
		if _, err := LoadPolicy(shared, rules); err == nil {
			t.Errorf("%s: approval = none was accepted for a shared mailbox", name)
		}
	}
	d := newDecider(t, nil, &fakeVerifier{})
	p, err := LoadPolicy(shared, []patterns.Rule{allow("*", false), allow("*@ok.org", false)})
	if err != nil {
		t.Fatal(err)
	}
	d.Policy = func() Policy { return p }
	got := d.Decide(context.Background(), "$req", msg(coord, body("a@ok.org", "Text")), "")
	if got.Status != StatusNeedsApproval {
		t.Errorf("a send from a shared mailbox: %+v, want needs-approval", got)
	}
}
