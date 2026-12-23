package outbound

import (
	"context"
	"errors"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/approval"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/patterns"
)

// Tasks D7 and D8: the submission seam and the switch shipped off.

type fakeSender struct {
	sent []approval.Message
	err  error
}

func (f *fakeSender) Send(_ context.Context, m approval.Message) error {
	f.sent = append(f.sent, m)
	return f.err
}

func inbound(to string) Inbound {
	return Inbound{RequestID: "$req", Msg: msg(coord, body(to, "Hello", "Text"))}
}

func TestWithTheSwitchOffNothingIsReadOrSent(t *testing.T) {
	v := &fakeVerifier{}
	d := newDecider(t, []patterns.Rule{allow("*", true)}, v)
	s := &fakeSender{}
	got, err := d.Process(context.Background(), false, s, inbound("a@x.org"))
	if err != nil || got.Status != StatusIgnored || got.Reason != ReasonOff || len(s.sent) != 0 || v.asked != 0 {
		t.Fatalf("result %+v, err %v, sent %d, verifier asked %d", got, err, len(s.sent), v.asked)
	}
}

func TestAClearedRequestIsSentOnceAndOnlyThen(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*@ok.org", true)}, &fakeVerifier{})
	s := &fakeSender{}
	cleared, err := d.Process(context.Background(), true, s, inbound("a@ok.org"))
	if err != nil || cleared.Status != StatusSend || len(s.sent) != 1 || s.sent[0].To != "a@ok.org" || s.sent[0].Headers["Auto-Submitted"] == "" {
		t.Fatalf("cleared: %+v, err %v, sent %+v", cleared, err, s.sent)
	}
	for name, in := range map[string]Inbound{
		"needs a human": inbound("a@other.org"),
		"malformed":     {RequestID: "$req", Msg: msg(coord, `{"v":1}`)},
	} {
		before := len(s.sent)
		got, err := d.Process(context.Background(), true, s, in)
		if err != nil || got.Status == StatusSend || len(s.sent) != before {
			t.Errorf("%s: %+v, err %v, sent %d more", name, got, err, len(s.sent)-before)
		}
	}
}

func TestAFailedSubmissionIsARefusalAndAnError(t *testing.T) {
	d := newDecider(t, []patterns.Rule{allow("*", true)}, &fakeVerifier{})
	s := &fakeSender{err: errors.New("service down")}
	got, err := d.Process(context.Background(), true, s, inbound("a@x.org"))
	if err == nil || got.Status != StatusRefused || got.Reason != ReasonSubmission {
		t.Fatalf("result %+v, err %v", got, err)
	}
}
