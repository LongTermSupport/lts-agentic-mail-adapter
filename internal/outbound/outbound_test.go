package outbound

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/approval"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/ledger"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/patterns"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/request"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/scrub"
)

// Task D6: one decision per request, in the order request origin, address, patterns, scrub,
// approval. Everything before the send is real, the ledger too; the bus, the verifier and the
// roster are fakes.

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

const (
	coord   = "coordinator-1"
	mailbox = "team@example.org"
)

var (
	asked = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC) // when the request was posted
	now   = asked.Add(10 * time.Minute)
)

func body(to, text string) string {
	return `{"v":1,"channel":"mail","to":"` + to + `","subject":"Hello","body":"` + text + `"}`
}

func msg(sender, text string) request.Message {
	return request.Message{Sender: sender, Room: request.MailOutRoom, Body: text, At: asked}
}

func policy(t *testing.T, rules []patterns.Rule) Policy {
	t.Helper()
	p, err := LoadPolicy(Mailbox{Address: mailbox, Channel: "mail", Use: UseOwn, AutoPerDay: 100}, rules)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func openLedger(t *testing.T, path string) *ledger.Ledger {
	t.Helper()
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := ledger.Create(path); err != nil {
			t.Fatal(err)
		}
	}
	l, err := ledger.Open(path, now)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func newDecider(t *testing.T, rules []patterns.Rule, v approval.Verifier) *Decider {
	t.Helper()
	sc, err := scrub.New(scrub.Config{})
	if err != nil {
		t.Fatal(err)
	}
	p := policy(t, rules)
	l := openLedger(t, filepath.Join(t.TempDir(), "ledger"))
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	})
	return &Decider{
		Roster: fakeRoster{coordinator: coord}, Policy: func() Policy { return p }, Scrub: sc, Verifier: v,
		Ledger: l, ApprovalTTL: time.Hour, Now: func() time.Time { return now },
	}
}

func allow(p string, none bool) patterns.Rule {
	r := patterns.Rule{Kind: patterns.Allow, Pattern: p, ApprovalNone: none}
	if none {
		r.PerDay = 100
	}
	return r
}

func TestAPatternsDailyLimitSendsTheNextToAHuman(t *testing.T) {
	rule := allow("*@example.org", true)
	rule.PerDay = 1
	d := newDecider(t, []patterns.Rule{rule}, &fakeVerifier{})
	s := &fakeSender{}
	for i, want := range []Status{StatusSend, StatusNeedsApproval} {
		in := Inbound{RequestID: "$r" + strconv.Itoa(i), Msg: msg(coord, body("a@example.org", "Text"))}
		if res, err := d.Process(context.Background(), true, s, in); err != nil || res.Status != want {
			t.Errorf("send %d: %v, %v, want %v", i, res.Status, err, want)
		}
	}
}

func TestARequestForAnotherChannelIsRefused(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*@example.org", true)}, &fakeVerifier{})
	other := strings.Replace(body("a@example.org", "Text"), `"channel":"mail"`, `"channel":"chat"`, 1)
	if res := d.Decide(context.Background(), "$r", msg(coord, other), ""); res.Status != StatusRefused || res.Reason != ReasonRequest {
		t.Errorf("got %v %q", res.Status, res.Reason)
	}
}

// human is a verified human's approval of the draft whose hash is given.
func human(hash string, at time.Time) approval.Verdict {
	return approval.Verdict{Kind: "human", Sender: "human-1", Text: approval.Words(hash), At: at}
}

func TestOnlyTheCoordinatorsWellFormedRequestIsActedOn(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*@example.org", true)}, &fakeVerifier{})
	good := body("A@Example.org", "Text")
	untimed := msg(coord, good)
	untimed.At = time.Time{}
	for name, tc := range map[string]struct {
		m    request.Message
		want Status
	}{
		"a seat's direct message":   {msg("worker-1", good), StatusIgnored},
		"a human's message":         {msg("human-1", good), StatusIgnored},
		"another room":              {request.Message{Sender: coord, Room: "main", Body: good, At: asked}, StatusIgnored},
		"a malformed request":       {msg(coord, `{"v":1}`), StatusRefused},
		"a request with no time":    {untimed, StatusRefused},
		"the coordinator's request": {msg(coord, good), StatusSend},
	} {
		if got := d.Decide(context.Background(), "$req", tc.m, ""); got.Status != tc.want {
			t.Errorf("%s: status %v (%s), want %v", name, got.Status, got.Reason, tc.want)
		}
	}
	if got := d.Decide(context.Background(), "", msg(coord, good), ""); got.Status != StatusRefused || got.Reason != ReasonRequest {
		t.Errorf("a request with no id: %+v", got)
	}
}

func TestTheRecipientIsCanonicalAndTheResultIsTheClosedForm(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*@example.org", true)}, &fakeVerifier{})
	got := d.Decide(context.Background(), "$req", msg(coord, body("A@Example.org.", "Text")), "")
	if got.Status != StatusSend || got.RequestID != "$req" || got.Recipient != "a@example.org" || got.Reason != "" {
		t.Fatalf("result = %+v", got)
	}
	if got.Message.Headers["Auto-Submitted"] != "auto-generated" || got.Message.To != "a@example.org" {
		t.Errorf("message = %+v", got.Message)
	}
	bad := d.Decide(context.Background(), "$req", msg(coord, body("a@x.org, b@y.org", "Text")), "")
	if bad.Status != StatusRefused || bad.Reason != ReasonRecipient || bad.Recipient != "" {
		t.Errorf("two recipients: %+v", bad)
	}
}

func TestTheDraftFixesTheMailboxTheDateAndTheMessageID(t *testing.T) {
	d := newDecider(t, nil, &fakeVerifier{})
	m := msg(coord, body("a@x.org", "Text"))
	first := d.Decide(context.Background(), "$req", m, "")
	d.Now = func() time.Time { return now.Add(time.Minute) }
	again := d.Decide(context.Background(), "$req", m, "")
	if first.DraftHash == "" || first.DraftHash != again.DraftHash {
		t.Errorf("the draft's hash moved with the clock: %q then %q", first.DraftHash, again.DraftHash)
	}
	if first.Message.From != mailbox || first.Message.Headers["Date"] != "Fri, 02 Jan 2026 03:00:00 +0000" {
		t.Errorf("message = %+v", first.Message)
	}
	id := first.Message.Headers["Message-Id"]
	if !strings.HasPrefix(id, "<") || !strings.HasSuffix(id, "@example.org>") || strings.Contains(id, "$req") {
		t.Errorf("Message-Id = %q", id)
	}
	other := d.Decide(context.Background(), "$req2", m, "")
	if other.Message.Headers["Message-Id"] == id || other.DraftHash == first.DraftHash {
		t.Error("the same text in another request is the same draft")
	}
}

func TestAnExcludeBeatsEveryAllowAndEveryApproval(t *testing.T) {
	v := &fakeVerifier{verdict: approval.Verdict{Kind: "human", Sender: "human-1"}}
	d := newDecider(t, []patterns.Rule{allow("*", false), allow("*@blocked.org", true), {Kind: patterns.Exclude, Pattern: "*@blocked.org"}}, v)
	got := d.Decide(context.Background(), "$req", msg(coord, body("a@blocked.org", "Text")), "$approval")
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
		got := d.Decide(context.Background(), "$req", msg(coord, body("a@kept.org", "Text")), "")
		if got.Status != StatusNeedsApproval || got.DraftHash == "" {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestAnApprovalMustBeAVerifiedHumansUnexpiredOneOfTheExactDraft(t *testing.T) {
	d := newDecider(t, nil, nil)
	m := msg(coord, body("a@x.org", "Text"))
	first := d.Decide(context.Background(), "$req", m, "")
	if first.Status != StatusNeedsApproval {
		t.Fatalf("first = %+v", first)
	}
	hash := first.DraftHash
	for name, tc := range map[string]struct {
		v    *fakeVerifier
		want Status
	}{
		"verified human, same draft": {&fakeVerifier{verdict: human(hash, now)}, StatusSend},
		"expired":                    {&fakeVerifier{verdict: human(hash, now.Add(-2*time.Hour))}, StatusRefused},
		"another draft's hash":       {&fakeVerifier{verdict: human("other", now)}, StatusRefused},
		"a seat's reply":             {&fakeVerifier{verdict: approval.Verdict{Kind: "peer", Sender: "worker-1", Text: approval.Words(hash), At: now}}, StatusRefused},
		"a verifier with no verdict": {&fakeVerifier{err: errors.New("unreachable")}, StatusRefused},
	} {
		d.Verifier = tc.v
		got := d.Decide(context.Background(), "$req", m, "$approval")
		if got.Status != tc.want || (tc.want == StatusRefused && got.Reason != ReasonApproval) {
			t.Errorf("%s: %+v, want %v", name, got, tc.want)
		}
	}
}

func TestTheScrubRunsEvenWithoutAHuman(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*@x.org", true)}, &fakeVerifier{})
	secret := "-----BEGIN " + "RSA PRIVATE KEY-----"
	got := d.Decide(context.Background(), "$req", msg(coord, body("a@x.org", secret)), "")
	if got.Status != StatusRefused || got.Reason != ReasonScrub {
		t.Errorf("result = %+v", got)
	}
}

func TestThePolicyIsReadAtDecisionTime(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*@x.org", true)}, &fakeVerifier{})
	m := msg(coord, body("a@x.org", "Text"))
	if got := d.Decide(context.Background(), "$req", m, ""); got.Status != StatusSend {
		t.Fatalf("before the change: %+v", got)
	}
	changed := policy(t, []patterns.Rule{{Kind: patterns.Exclude, Pattern: "*@x.org"}})
	d.Policy = func() Policy { return changed }
	if got := d.Decide(context.Background(), "$req", m, "$approval"); got.Status != StatusRefused || got.Reason != ReasonExcluded {
		t.Errorf("after the list changed: %+v", got)
	}
}

func TestADeciderThatLacksAPartRefuses(t *testing.T) {
	for name, spoil := range map[string]func(*Decider){
		"no ledger":          func(d *Decider) { d.Ledger = nil },
		"no clock":           func(d *Decider) { d.Now = nil },
		"no policy":          func(d *Decider) { d.Policy = nil },
		"a policy not built": func(d *Decider) { d.Policy = func() Policy { return Policy{} } },
	} {
		d := newDecider(t, []patterns.Rule{allow("*@x.org", true)}, &fakeVerifier{})
		spoil(d)
		got := d.Decide(context.Background(), "$req", msg(coord, body("a@x.org", "Text")), "")
		if got.Status != StatusRefused || got.Reason != ReasonConfig {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestAStatusHasAReadableName(t *testing.T) {
	for s, want := range map[Status]string{
		StatusIgnored: "ignored", StatusRefused: "refused", StatusNeedsApproval: "needs-approval",
		StatusSend: "send", StatusOutcomeUnknown: "outcome-unknown", Status(0): "unknown",
	} {
		if s.String() != want {
			t.Errorf("%d is %q, want %q", int(s), s.String(), want)
		}
	}
}
