package outbound

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/approval"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/patterns"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/request"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/scrub"
)

// Task D6: one decision per request, in the order request origin, address, patterns, scrub,
// approval. Everything before the send is real; the bus, the verifier and the roster are fakes.

type fakeRoster struct{ coordinator string }

func (r fakeRoster) Coordinator() string    { return r.coordinator }
func (r fakeRoster) IsHuman(id string) bool { return strings.HasPrefix(id, "human-") }

type fakeVerifier struct {
	verdict approval.Verdict
	err     error
	asked   int
}

func (f *fakeVerifier) Verify(context.Context, string) (approval.Verdict, error) {
	f.asked++
	return f.verdict, f.err
}

const coord = "coordinator-1"

func body(to, subject, text string) string {
	return `{"v":1,"channel":"mail","to":"` + to + `","subject":"` + subject + `","body":"` + text + `"}`
}

func msg(sender, text string) request.Message {
	return request.Message{Sender: sender, Room: request.MailOutRoom, Body: text}
}

func newDecider(t *testing.T, rules []patterns.Rule, v approval.Verifier) *Decider {
	t.Helper()
	set, err := patterns.Parse(rules)
	if err != nil {
		t.Fatal(err)
	}
	sc, err := scrub.New(scrub.Config{})
	if err != nil {
		t.Fatal(err)
	}
	return &Decider{Roster: fakeRoster{coordinator: coord}, Patterns: func() patterns.Set { return set }, Scrub: sc, Verifier: v}
}

func allow(p string, none bool) patterns.Rule {
	return patterns.Rule{Kind: patterns.Allow, Pattern: p, ApprovalNone: none}
}

func TestOnlyTheCoordinatorsWellFormedRequestIsActedOn(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*", true)}, &fakeVerifier{})
	good := body("A@Example.org", "Hello", "Text")
	for name, tc := range map[string]struct {
		m    request.Message
		want Status
	}{
		"a seat's direct message":   {msg("worker-1", good), StatusIgnored},
		"a human's message":         {msg("human-1", good), StatusIgnored},
		"another room":              {request.Message{Sender: coord, Room: "main", Body: good}, StatusIgnored},
		"a malformed request":       {msg(coord, `{"v":1}`), StatusRefused},
		"the coordinator's request": {msg(coord, good), StatusSend},
	} {
		if got := d.Decide(context.Background(), "$req", tc.m, ""); got.Status != tc.want {
			t.Errorf("%s: status %v (%s), want %v", name, got.Status, got.Reason, tc.want)
		}
	}
}

func TestTheRecipientIsCanonicalAndTheResultIsTheClosedForm(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*", true)}, &fakeVerifier{})
	got := d.Decide(context.Background(), "$req", msg(coord, body("A@Example.org.", "Hello", "Text")), "")
	if got.Status != StatusSend || got.RequestID != "$req" || got.Recipient != "a@example.org" || got.Reason != "" {
		t.Fatalf("result = %+v", got)
	}
	if got.Message.Headers["Auto-Submitted"] != "auto-generated" || got.Message.To != "a@example.org" {
		t.Errorf("message = %+v", got.Message)
	}
	bad := d.Decide(context.Background(), "$req", msg(coord, body("a@x.org, b@y.org", "Hello", "Text")), "")
	if bad.Status != StatusRefused || bad.Reason != ReasonRecipient || bad.Recipient != "" {
		t.Errorf("two recipients: %+v", bad)
	}
}

func TestAnExcludeBeatsEveryAllowAndEveryApproval(t *testing.T) {
	v := &fakeVerifier{verdict: approval.Verdict{Kind: "human", Sender: "human-1"}}
	d := newDecider(t, []patterns.Rule{allow("*", true), {Kind: patterns.Exclude, Pattern: "*@blocked.org"}}, v)
	got := d.Decide(context.Background(), "$req", msg(coord, body("a@blocked.org", "Hello", "Text")), "$approval")
	if got.Status != StatusRefused || got.Reason != ReasonExcluded || v.asked != 0 {
		t.Errorf("result = %+v, verifier asked %d times", got, v.asked)
	}
}

func TestNoMatchingAllowNeedsAHumanAndTheEmptyListToo(t *testing.T) {
	for name, rules := range map[string][]patterns.Rule{
		"no list":        nil,
		"an allow, kept": {allow("*@kept.org", false)},
		"other domain":   {allow("*@other.org", true)},
	} {
		d := newDecider(t, rules, &fakeVerifier{})
		got := d.Decide(context.Background(), "$req", msg(coord, body("a@kept.org", "Hello", "Text")), "")
		if name == "an allow, kept" {
			if got.Status != StatusNeedsApproval || got.Message.Hash() == "" {
				t.Errorf("%s: %+v", name, got)
			}
			continue
		}
		if got.Status != StatusNeedsApproval {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestAnApprovalMustBeAVerifiedHumansOfTheExactMessage(t *testing.T) {
	d := newDecider(t, nil, nil)
	m := msg(coord, body("a@x.org", "Hello", "Text"))
	first := d.Decide(context.Background(), "$req", m, "")
	if first.Status != StatusNeedsApproval {
		t.Fatalf("first = %+v", first)
	}
	for name, tc := range map[string]struct {
		v    *fakeVerifier
		want Status
	}{
		"verified human, same message": {&fakeVerifier{verdict: approval.Verdict{Kind: "human", Sender: "human-1", Hash: first.Message.Hash()}}, StatusSend},
		"another message's hash":       {&fakeVerifier{verdict: approval.Verdict{Kind: "human", Sender: "human-1", Hash: "other"}}, StatusRefused},
		"a seat's reply":               {&fakeVerifier{verdict: approval.Verdict{Kind: "peer", Sender: "worker-1", Hash: first.Message.Hash()}}, StatusRefused},
		"a verifier with no verdict":   {&fakeVerifier{err: errors.New("unreachable")}, StatusRefused},
	} {
		d.Verifier = tc.v
		got := d.Decide(context.Background(), "$req", m, "$approval")
		if got.Status != tc.want || (tc.want == StatusRefused && got.Reason != ReasonApproval) {
			t.Errorf("%s: %+v, want %v", name, got, tc.want)
		}
	}
}

func TestTheScrubRunsEvenWithoutAHuman(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*", true)}, &fakeVerifier{})
	secret := "-----BEGIN " + "RSA PRIVATE KEY-----"
	got := d.Decide(context.Background(), "$req", msg(coord, body("a@x.org", "Hello", secret)), "")
	if got.Status != StatusRefused || got.Reason != ReasonScrub {
		t.Errorf("result = %+v", got)
	}
}

func TestTheListIsReadAtDecisionTime(t *testing.T) {
	v := &fakeVerifier{}
	d := newDecider(t, []patterns.Rule{allow("*", true)}, v)
	m := msg(coord, body("a@x.org", "Hello", "Text"))
	if got := d.Decide(context.Background(), "$req", m, ""); got.Status != StatusSend {
		t.Fatalf("before the change: %+v", got)
	}
	set, err := patterns.Parse([]patterns.Rule{{Kind: patterns.Exclude, Pattern: "*@x.org"}})
	if err != nil {
		t.Fatal(err)
	}
	d.Patterns = func() patterns.Set { return set }
	if got := d.Decide(context.Background(), "$req", m, "$approval"); got.Status != StatusRefused || got.Reason != ReasonExcluded {
		t.Errorf("after the list changed: %+v", got)
	}
}
