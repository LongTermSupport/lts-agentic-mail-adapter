package proxy

import (
	"context"
	"errors"
	"testing"
)

var _ Runner = (*Fake)(nil)

func TestFakeReturnsScriptedAnswerAndRecordsJob(t *testing.T) {
	f := &Fake{Answer: RawResult(`{}`)}
	job := Job{ID: "j1", InboxID: "in1", Text: "hello"}
	got, err := f.Run(context.Background(), job)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if string(got) != `{}` {
		t.Fatalf("answer = %q", got)
	}
	calls := f.Calls()
	if len(calls) != 1 || calls[0] != job {
		t.Fatalf("calls = %v", calls)
	}
}

func TestFakeReturnsScriptedError(t *testing.T) {
	want := errors.New("boom")
	f := &Fake{Err: want}
	if _, err := f.Run(context.Background(), Job{ID: "j"}); !errors.Is(err, want) {
		t.Fatalf("err = %v", err)
	}
}

func TestFakeRefusesCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &Fake{Answer: RawResult(`{}`)}
	if _, err := f.Run(ctx, Job{ID: "j"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(f.Calls()) != 0 {
		t.Fatal("a cancelled run was recorded as a call")
	}
}
