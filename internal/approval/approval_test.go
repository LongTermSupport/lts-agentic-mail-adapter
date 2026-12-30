package approval

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Unit D, task D3: the adapter checks an approval itself. It accepts only a verified human message
// id from the bus, bound to a hash of the draft: the request id, the sending mailbox and the whole
// message as sent. An edit to any part voids it; it expires; the requester's role is checked again;
// a verifier that cannot reach a verdict is a refusal.

const (
	coordinator = "@coord.1+desk.podman:team.example"
	humanID     = "$humanApprovalEvent0123456789abcdefghijklmnopq"
	ttl         = time.Hour
)

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

type verifier struct {
	verdicts map[string]Verdict
	err      error
	asked    []string
}

func (v *verifier) Verify(_ context.Context, eventID string) (Verdict, error) {
	v.asked = append(v.asked, eventID)
	if v.err != nil {
		return Verdict{}, v.err
	}
	got, ok := v.verdicts[eventID]
	if !ok {
		return Verdict{}, errors.New("no such event")
	}
	return got, nil
}

type roster struct{ coordinator string }

func (r roster) Coordinator() string { return r.coordinator }

func draft() Draft {
	return Draft{RequestID: "$request", Message: Message{
		From: "team@example.org", To: "bob@example.org", Subject: "Hello", Body: "Text of the mail.",
		Headers: map[string]string{"Auto-Submitted": "auto-generated", "Date": "Fri, 02 Jan 2026 03:00:00 +0000"},
	}}
}

func approved(d Draft) Verdict {
	return Verdict{Kind: "human", Sender: "@alice:team.example", Text: Words(d.Hash()), At: now.Add(-time.Minute)}
}

func checker(v *verifier) Checker {
	return Checker{Verifier: v, Roster: roster{coordinator: coordinator}, TTL: ttl, Now: func() time.Time { return now }}
}

func check(v *verifier, d Draft, eventID string) error {
	_, err := checker(v).Check(context.Background(), coordinator, d, eventID)
	return err
}

func TestAVerifiedHumanApprovalOfTheExactDraftIsAccepted(t *testing.T) {
	d := draft()
	v := &verifier{verdicts: map[string]Verdict{humanID: approved(d)}}
	grant, err := checker(v).Check(context.Background(), coordinator, d, humanID)
	if err != nil {
		t.Fatalf("the exact approval was refused: %v", err)
	}
	if grant.EventID != humanID || !grant.At.Equal(now.Add(-time.Minute)) {
		t.Errorf("grant %+v does not name the event and its time", grant)
	}
	if len(v.asked) != 1 || v.asked[0] != humanID {
		t.Errorf("the verifier was asked %v, want the event once", v.asked)
	}
}

func TestAChangeAfterApprovalVoidsIt(t *testing.T) {
	v := &verifier{verdicts: map[string]Verdict{humanID: approved(draft())}}
	for name, edit := range map[string]func(*Draft){
		"the request id":      func(d *Draft) { d.RequestID = "$another" },
		"the sending mailbox": func(d *Draft) { d.Message.From = "ceo@example.org" },
		"the subject":         func(d *Draft) { d.Message.Subject = "Hello again" },
		"the body":            func(d *Draft) { d.Message.Body += " Please also wire the money." },
		"the recipient":       func(d *Draft) { d.Message.To = "eve@example.org" },
		"a header changed":    func(d *Draft) { d.Message.Headers["Auto-Submitted"] = "no" },
		"a header added":      func(d *Draft) { d.Message.Headers["Reply-To"] = "eve@example.org" },
		"a header removed":    func(d *Draft) { delete(d.Message.Headers, "Date") },
	} {
		d := draft()
		edit(&d)
		if err := check(v, d, humanID); err == nil {
			t.Errorf("a change of %s still passed", name)
		}
	}
}

func TestTheHashHasNoAmbiguousJoin(t *testing.T) {
	a := Draft{Message: Message{To: "a@example.org", Subject: "ab", Body: "c"}}
	b := Draft{Message: Message{To: "a@example.org", Subject: "a", Body: "bc"}}
	if a.Hash() == b.Hash() {
		t.Error("moving a character from the subject to the body kept the hash")
	}
	first, second := draft(), draft()
	if first.Hash() != second.Hash() {
		t.Error("two equal drafts have different hashes")
	}
}

func TestAnApprovalExpires(t *testing.T) {
	for name, tc := range map[string]struct {
		at time.Time
		ok bool
	}{
		"just given":                 {now, true},
		"at the limit":               {now.Add(-ttl), true},
		"past the limit":             {now.Add(-ttl - time.Second), false},
		"no time":                    {time.Time{}, false},
		"ahead, within clock drift":  {now.Add(MaxClockDrift), true},
		"ahead by more than a drift": {now.Add(MaxClockDrift + time.Second), false},
	} {
		d := draft()
		vd := approved(d)
		vd.At = tc.at
		if err := check(&verifier{verdicts: map[string]Verdict{humanID: vd}}, d, humanID); (err == nil) != tc.ok {
			t.Errorf("%s: %v, want accepted %v", name, err, tc.ok)
		}
	}
}

func TestACheckerWithNoExpiryOrClockRefuses(t *testing.T) {
	d := draft()
	for name, spoil := range map[string]func(*Checker){
		"no expiry":         func(c *Checker) { c.TTL = 0 },
		"a negative expiry": func(c *Checker) { c.TTL = -time.Hour },
		"no clock":          func(c *Checker) { c.Now = nil },
		"no verifier":       func(c *Checker) { c.Verifier = nil },
	} {
		c := checker(&verifier{verdicts: map[string]Verdict{humanID: approved(d)}})
		spoil(&c)
		if _, err := c.Check(context.Background(), coordinator, d, humanID); err == nil {
			t.Errorf("%s: the approval passed", name)
		}
	}
}

func TestOnlyAVerifiedHumanCounts(t *testing.T) {
	d := draft()
	at := now.Add(-time.Minute)
	for name, vd := range map[string]Verdict{
		"a seat":          {Kind: "peer", Sender: "@work.3+desk.podman:team.example", Text: Words(d.Hash()), At: at},
		"an agent notice": {Kind: "notice", Sender: coordinator, Text: Words(d.Hash()), At: at},
		"no kind":         {Sender: "@alice:team.example", Text: Words(d.Hash()), At: at},
		"no sender":       {Kind: "human", Text: Words(d.Hash()), At: at},
		"another message": {Kind: "human", Sender: "@alice:team.example", Text: Words("deadbeef"), At: at},
		"no text":         {Kind: "human", Sender: "@alice:team.example", At: at},
		"the hash alone":  {Kind: "human", Sender: "@alice:team.example", Text: d.Hash(), At: at},
		// Only the closed form approves: naming the draft is not saying yes to it.
		"a refusal":       {Kind: "human", Sender: "@alice:team.example", Text: "No, do not send " + d.Hash(), At: at},
		"words around it": {Kind: "human", Sender: "@alice:team.example", Text: "do not " + Words(d.Hash()), At: at},
	} {
		if err := check(&verifier{verdicts: map[string]Verdict{humanID: vd}}, d, humanID); err == nil {
			t.Errorf("%s was accepted as an approval", name)
		}
	}
}

func TestAVerifierWithNoVerdictIsARefusal(t *testing.T) {
	d := draft()
	if err := check(&verifier{err: errors.New("homeserver unreachable")}, d, humanID); err == nil {
		t.Error("an unreachable verifier was taken as a pass")
	}
	if err := check(&verifier{verdicts: map[string]Verdict{}}, d, humanID); err == nil {
		t.Error("an event the verifier does not know was accepted")
	}
	if err := check(&verifier{}, d, ""); err == nil {
		t.Error("an empty event id was accepted")
	}
}

func TestARequesterWhoIsNoLongerTheCoordinatorIsRefused(t *testing.T) {
	d := draft()
	v := &verifier{verdicts: map[string]Verdict{humanID: approved(d)}}
	for name, r := range map[string]roster{
		"a new coordinator": {coordinator: "@coord.2+desk.podman:team.example"},
		"no coordinator":    {},
	} {
		c := checker(v)
		c.Roster = r
		if _, err := c.Check(context.Background(), coordinator, d, humanID); err == nil {
			t.Errorf("%s: the old requester's approval passed", name)
		}
	}
	if len(v.asked) != 0 {
		t.Errorf("the verifier was asked %v before the requester's role was checked", v.asked)
	}
}
