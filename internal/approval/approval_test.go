package approval

import (
	"context"
	"errors"
	"testing"
)

// Unit D, task D3: the adapter checks an approval itself. It accepts only a verified human message
// id from the bus, bound to a hash of the whole message as sent; an edit to any part voids it; the
// requester's role is checked again; a verifier that cannot reach a verdict is a refusal.

const (
	coordinator = "@coord.1+desk.podman:team.example"
	humanID     = "$humanApprovalEvent0123456789abcdefghijklmnopq"
)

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

func sent() Message {
	return Message{
		To: "bob@example.org", Subject: "Hello", Body: "Text of the mail.",
		Headers: map[string]string{"Auto-Submitted": "auto-generated", "From": "team@example.org"},
	}
}

func approved(m Message) Verdict {
	return Verdict{Kind: "human", Sender: "@alice:team.example", Hash: m.Hash()}
}

func check(t *testing.T, v *verifier, m Message, eventID string) error {
	t.Helper()
	return Check(context.Background(), v, roster{coordinator: coordinator}, coordinator, m, eventID)
}

func TestAVerifiedHumanApprovalOfTheExactMessageIsAccepted(t *testing.T) {
	m := sent()
	v := &verifier{verdicts: map[string]Verdict{humanID: approved(m)}}
	if err := check(t, v, m, humanID); err != nil {
		t.Fatalf("the exact approval was refused: %v", err)
	}
	if len(v.asked) != 1 || v.asked[0] != humanID {
		t.Errorf("the verifier was asked %v, want the event once", v.asked)
	}
}

func TestAnEditAfterApprovalVoidsIt(t *testing.T) {
	approvedMsg := sent()
	v := &verifier{verdicts: map[string]Verdict{humanID: approved(approvedMsg)}}
	for name, edit := range map[string]func(*Message){
		"the subject":      func(m *Message) { m.Subject = "Hello again" },
		"the body":         func(m *Message) { m.Body += " Please also wire the money." },
		"the recipient":    func(m *Message) { m.To = "eve@example.org" },
		"a header changed": func(m *Message) { m.Headers["Auto-Submitted"] = "no" },
		"a header added":   func(m *Message) { m.Headers["Reply-To"] = "eve@example.org" },
		"a header removed": func(m *Message) { delete(m.Headers, "From") },
	} {
		m := sent()
		edit(&m)
		if err := check(t, v, m, humanID); err == nil {
			t.Errorf("an edit of %s still passed", name)
		}
	}
}

func TestTheHashBindsTheWholeMessageWithNoAmbiguousJoin(t *testing.T) {
	a := Message{To: "a@example.org", Subject: "ab", Body: "c"}
	b := Message{To: "a@example.org", Subject: "a", Body: "bc"}
	if a.Hash() == b.Hash() {
		t.Error("moving a character from the subject to the body kept the hash")
	}
	if sent().Hash() != sent().Hash() {
		t.Error("the hash of the same message differs between calls")
	}
}

func TestOnlyAVerifiedHumanCounts(t *testing.T) {
	m := sent()
	for name, vd := range map[string]Verdict{
		"a seat":          {Kind: "peer", Sender: "@work.3+desk.podman:team.example", Hash: m.Hash()},
		"an agent notice": {Kind: "notice", Sender: coordinator, Hash: m.Hash()},
		"no kind":         {Sender: "@alice:team.example", Hash: m.Hash()},
		"no sender":       {Kind: "human", Hash: m.Hash()},
		"another message": {Kind: "human", Sender: "@alice:team.example", Hash: "deadbeef"},
		"no hash":         {Kind: "human", Sender: "@alice:team.example"},
	} {
		v := &verifier{verdicts: map[string]Verdict{humanID: vd}}
		if err := check(t, v, m, humanID); err == nil {
			t.Errorf("%s was accepted as an approval", name)
		}
	}
}

func TestAVerifierWithNoVerdictIsARefusal(t *testing.T) {
	m := sent()
	v := &verifier{err: errors.New("homeserver unreachable")}
	if err := check(t, v, m, humanID); err == nil {
		t.Error("an unreachable verifier was taken as a pass")
	}
	if err := check(t, &verifier{verdicts: map[string]Verdict{}}, m, humanID); err == nil {
		t.Error("an event the verifier does not know was accepted")
	}
	if err := check(t, &verifier{}, m, ""); err == nil {
		t.Error("an empty event id was accepted")
	}
}

func TestARequesterWhoIsNoLongerTheCoordinatorIsRefused(t *testing.T) {
	m := sent()
	v := &verifier{verdicts: map[string]Verdict{humanID: approved(m)}}
	moved := roster{coordinator: "@coord.2+desk.podman:team.example"}
	if err := Check(context.Background(), v, moved, coordinator, m, humanID); err == nil {
		t.Error("an approval for a request by a demoted coordinator passed")
	}
	if len(v.asked) != 0 {
		t.Errorf("the verifier was asked %v before the requester's role was checked", v.asked)
	}
	none := roster{}
	if err := Check(context.Background(), v, none, coordinator, m, humanID); err == nil {
		t.Error("a team with no coordinator accepted an approval")
	}
}
