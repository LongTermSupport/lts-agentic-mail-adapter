package outbound

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/approval"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/ledger"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/patterns"
)

// Tasks D7 and D8: the submission seam and the switch shipped off; and one approval, one send: an
// attempt is recorded before it is made, and an unknown outcome is retried only on a new approval.

type fakeSender struct {
	sent   []approval.Message
	err    error
	onSend func()
}

func (f *fakeSender) Send(_ context.Context, m approval.Message) error {
	f.sent = append(f.sent, m)
	if f.onSend != nil {
		f.onSend()
	}
	return f.err
}

func inbound(to string) Inbound {
	return Inbound{RequestID: "$req", Msg: msg(coord, body(to, "Text"))}
}

// approvedDecider is a decider whose verifier confirms an approval, given now, of the draft of in.
func approvedDecider(t *testing.T, in Inbound) (*Decider, *fakeVerifier) {
	t.Helper()
	v := &fakeVerifier{}
	d := newDecider(t, nil, v)
	first := d.Decide(context.Background(), in.RequestID, in.Msg, "")
	if first.Status != StatusNeedsApproval {
		t.Fatalf("first = %+v", first)
	}
	v.verdict = human(first.DraftHash, now)
	return d, v
}

// process runs one step and checks its status, its reason and how many mails were handed over in all.
func process(t *testing.T, d *Decider, s *fakeSender, in Inbound, status Status, reason string, sent int) {
	t.Helper()
	got, err := d.Process(context.Background(), true, s, in)
	if err != nil || got.Status != status || got.Reason != reason || len(s.sent) != sent {
		t.Fatalf("%+v, err %v, %d sent; want %v (%s), %d sent", got, err, len(s.sent), status, reason, sent)
	}
}

func TestWithTheSwitchOffNothingIsReadOrSent(t *testing.T) {
	v := &fakeVerifier{}
	d := newDecider(t, []patterns.Rule{allow("*@x.org", true)}, v)
	s := &fakeSender{}
	got, err := d.Process(context.Background(), false, s, inbound("a@x.org"))
	if err != nil || got.Status != StatusIgnored || got.Reason != ReasonOff || len(s.sent) != 0 || v.asked != 0 {
		t.Fatalf("result %+v, err %v, sent %d, verifier asked %d", got, err, len(s.sent), v.asked)
	}
}

func TestAClearedRequestIsSentOnceAndOnlyThen(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*@ok.org", true)}, &fakeVerifier{})
	s := &fakeSender{}
	process(t, d, s, inbound("a@ok.org"), StatusSend, "", 1)
	if s.sent[0].To != "a@ok.org" || s.sent[0].Headers["Auto-Submitted"] == "" {
		t.Errorf("sent %+v", s.sent)
	}
	process(t, d, s, inbound("a@ok.org"), StatusRefused, ReasonAlreadySent, 1)

	waiting := inbound("a@other.org")
	waiting.RequestID = "$waiting"
	process(t, d, s, waiting, StatusNeedsApproval, "", 1)
	process(t, d, s, Inbound{RequestID: "$bad", Msg: msg(coord, `{"v":1}`)}, StatusRefused, ReasonRequest, 1)
}

func TestAnApprovedRequestIsSentOnceAcrossARestart(t *testing.T) {
	in := inbound("a@x.org")
	in.ApprovalEvent = "$approval"
	d, _ := approvedDecider(t, in)
	path := filepath.Join(t.TempDir(), "ledger")
	d.Ledger = openLedger(t, path)
	s := &fakeSender{}
	process(t, d, s, in, StatusSend, "", 1)
	if err := d.Ledger.Close(); err != nil {
		t.Fatal(err)
	}
	d.Ledger = openLedger(t, path)
	process(t, d, s, in, StatusRefused, ReasonAlreadySent, 1)
	in.ApprovalEvent = "$second"
	process(t, d, s, in, StatusRefused, ReasonAlreadySent, 1)
	if err := d.Ledger.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTheAttemptIsRecordedBeforeTheSubmission(t *testing.T) {
	in := inbound("a@x.org")
	in.ApprovalEvent = "$approval"
	d, _ := approvedDecider(t, in)
	s := &fakeSender{}
	s.onSend = func() {
		if state, err := d.Ledger.State(in.RequestID); err != nil || state != ledger.StateUnresolved {
			t.Errorf("at the submission the ledger says %v, %v", state, err)
		}
	}
	process(t, d, s, in, StatusSend, "", 1)
}

func TestAnUnknownOutcomeIsRetriedOnlyOnANewApproval(t *testing.T) {
	in := inbound("a@x.org")
	in.ApprovalEvent = "$approval"
	d, v := approvedDecider(t, in)
	s := &fakeSender{err: errors.New("connection lost")}
	got, err := d.Process(context.Background(), true, s, in)
	if err == nil || got.Status != StatusOutcomeUnknown || got.Reason != ReasonSubmission {
		t.Fatalf("result %+v, err %v", got, err)
	}
	s.err = nil
	d.Now = func() time.Time { return now.Add(5 * time.Minute) }
	process(t, d, s, in, StatusRefused, ReasonApproval, 1)

	in.ApprovalEvent = "$given-before"
	process(t, d, s, in, StatusRefused, ReasonApproval, 1)

	// The homeserver's clock may be ahead, so this may still have been given before the attempt.
	v.verdict.At = now.Add(approval.MaxClockDrift)
	process(t, d, s, in, StatusRefused, ReasonApproval, 1)

	in.ApprovalEvent = ""
	process(t, d, s, in, StatusNeedsApproval, "", 1)

	in.ApprovalEvent = "$given-after"
	v.verdict.At = now.Add(3 * time.Minute)
	process(t, d, s, in, StatusSend, "", 2)
}

func TestASecondApprovalDoesNotSendWhileTheFirstSubmissionRuns(t *testing.T) {
	in := inbound("a@x.org")
	in.ApprovalEvent = "$approval"
	d, v := approvedDecider(t, in)
	s := &fakeSender{}
	s.onSend = func() {
		s.onSend = nil
		second := in
		second.ApprovalEvent = "$second"
		d.Now = func() time.Time { return now.Add(10 * time.Minute) }
		v.verdict.At = now.Add(9 * time.Minute)
		process(t, d, s, second, StatusRefused, ReasonApproval, 1)
	}
	process(t, d, s, in, StatusSend, "", 1)
}

func TestSendsWithoutAHumanStopAtTheDaysLimit(t *testing.T) {
	d := newDecider(t, nil, &fakeVerifier{})
	p, err := LoadPolicy(Mailbox{Address: mailbox, Channel: "mail", Use: UseOwn, AutoPerDay: 2}, []patterns.Rule{allow("*@x.org", true)})
	if err != nil {
		t.Fatal(err)
	}
	d.Policy = func() Policy { return p }
	s := &fakeSender{}
	for i, id := range []string{"$one", "$two", "$three"} {
		in := inbound("a@x.org")
		in.RequestID = id
		if i < 2 {
			process(t, d, s, in, StatusSend, "", i+1)
		} else {
			process(t, d, s, in, StatusNeedsApproval, "", 2)
		}
	}
	d.Now = func() time.Time { return now.Add(24 * time.Hour) }
	tomorrow := inbound("a@x.org")
	tomorrow.RequestID = "$four"
	process(t, d, s, tomorrow, StatusSend, "", 3)
}

func TestAnUnknownOutcomeOfASendWithoutAHumanNeedsOne(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*@x.org", true)}, &fakeVerifier{})
	s := &fakeSender{err: errors.New("connection lost")}
	in := inbound("a@x.org")
	if got, err := d.Process(context.Background(), true, s, in); err == nil || got.Status != StatusOutcomeUnknown {
		t.Fatalf("result %+v, err %v", got, err)
	}
	s.err = nil
	process(t, d, s, in, StatusNeedsApproval, "", 1)
}

func TestALedgerThatCannotRecordStopsTheSend(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*@x.org", true)}, &fakeVerifier{})
	d.Ledger = openLedger(t, filepath.Join(t.TempDir(), "ledger"))
	if err := d.Ledger.Close(); err != nil {
		t.Fatal(err)
	}
	s := &fakeSender{}
	for range 2 {
		got, err := d.Process(context.Background(), true, s, inbound("a@x.org"))
		if err == nil || got.Status != StatusRefused || got.Reason != ReasonLedger || len(s.sent) != 0 {
			t.Fatalf("result %+v, err %v, sent %d", got, err, len(s.sent))
		}
	}
}

func TestASentMailWhoseOutcomeIsNotRecordedIsReportedSentWithAnError(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*@x.org", true)}, &fakeVerifier{})
	d.Ledger = openLedger(t, filepath.Join(t.TempDir(), "ledger"))
	s := &fakeSender{onSend: func() {
		if err := d.Ledger.Close(); err != nil {
			t.Error(err)
		}
	}}
	got, err := d.Process(context.Background(), true, s, inbound("a@x.org"))
	if err == nil || got.Status != StatusSend || len(s.sent) != 1 {
		t.Fatalf("result %+v, err %v, sent %d", got, err, len(s.sent))
	}
}
