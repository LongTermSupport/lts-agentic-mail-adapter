package mailin

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/fetch"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/proxy"
)

type store struct {
	state fetch.State
	err   error
}

func (s *store) Update(change func(*fetch.State) error) error {
	if s.err != nil {
		return s.err
	}
	next := s.state
	next.Answers = slices.Clone(s.state.Answers)
	if err := change(&next); err != nil {
		return err
	}
	s.state = next
	return nil
}

type room struct {
	ids, texts []string
	// refuse is the id whose post fails.
	refuse string
}

func (r *room) Post(_ context.Context, id, text string) error {
	if id == r.refuse {
		return errors.New("room away")
	}
	r.ids, r.texts = append(r.ids, id), append(r.texts, text)
	return nil
}

func answers(ids ...string) *store {
	s := &store{}
	for _, id := range ids {
		s.state.Answers = append(s.state.Answers, fetch.Answer{ID: id, Result: proxy.Result{Summary: "a <b> & c", Kind: proxy.KindNotice, Facts: []proxy.Fact{}}})
	}
	return s
}

func TestEachAnswerIsPostedInOrderAsOneMarkedLineAndTakenOff(t *testing.T) {
	s, r := answers("1-1", "1-2"), &room{}
	posted, err := PassOn(context.Background(), s, r)
	if posted != 2 || err != nil || len(s.state.Answers) != 0 || !slices.Equal(r.ids, []string{"1-1", "1-2"}) {
		t.Fatalf("posted %d, %v, left %d, ids %v", posted, err, len(s.state.Answers), r.ids)
	}
	want := Mark + ` {"mail":"1-1","kind":"notice","summary":"a <b> & c","facts":[]}`
	if r.texts[0] != want {
		t.Fatalf("text %q", r.texts[0])
	}
}

func TestAnActionAndFactsAreInTheLineAndNoNewlineIs(t *testing.T) {
	s, r := answers("1-1"), &room{}
	s.state.Answers[0].Result.SuggestedAction = proxy.ActionIgnore
	s.state.Answers[0].Result.Facts = []proxy.Fact{{Key: "from_org", Value: "x\ny"}}
	if _, err := PassOn(context.Background(), s, r); err != nil {
		t.Fatalf("PassOn: %v", err)
	}
	if !strings.Contains(r.texts[0], `"suggested_action":"ignore"`) || !strings.Contains(r.texts[0], `"facts":[{"key":"from_org","value":"x\ny"}]`) || strings.Contains(r.texts[0], "\n") {
		t.Fatalf("text %q", r.texts[0])
	}
}

func TestAPostThatFailsKeepsItAndWhatFollows(t *testing.T) {
	s, r := answers("1-1", "1-2", "1-3"), &room{refuse: "1-2"}
	posted, err := PassOn(context.Background(), s, r)
	if posted != 1 || err == nil || len(s.state.Answers) != 2 || s.state.Answers[0].ID != "1-2" {
		t.Fatalf("posted %d, %v, left %+v", posted, err, s.state.Answers)
	}
}

func TestAStoreFailureIsAnError(t *testing.T) {
	s := answers("1-1")
	s.err = errors.New("disk")
	if posted, err := PassOn(context.Background(), s, &room{}); posted != 0 || !errors.Is(err, s.err) {
		t.Fatalf("posted %d, %v", posted, err)
	}
}
