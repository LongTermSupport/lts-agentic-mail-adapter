package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/budget"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/fetch"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/sanitise"
)

const bearer = "not a real one"

type store struct {
	state fetch.State
	err   error
}

func (s *store) Update(change func(*fetch.State) error) error {
	if s.err != nil {
		return s.err
	}
	next := s.state
	next.Items = slices.Clone(s.state.Items)
	next.Answers = slices.Clone(s.state.Answers)
	if err := change(&next); err != nil {
		return err
	}
	s.state = next
	return nil
}

type spend struct {
	refuse bool
	err    error
	taken  []string
}

func (s *spend) Take(inbox string) (budget.Decision, error) {
	s.taken = append(s.taken, inbox)
	return budget.Decision{Allowed: !s.refuse && s.err == nil}, s.err
}

type rig struct {
	store    *store
	spend    *spend
	failures []error
	handler  http.Handler
}

func newRig(mails ...string) *rig {
	r := &rig{store: &store{}, spend: &spend{}}
	for _, id := range mails {
		r.store.state.Items = append(r.store.state.Items, fetch.Item{ID: id, Mail: sanitise.Sanitised{From: id + "@example.org"}})
	}
	r.handler = Handler(Settings{
		Store: r.store, Budget: r.spend, Inbox: "team", Token: bearer, MaxAnswers: 2,
		Report: func(err error) { r.failures = append(r.failures, err) },
	})
	return r
}

type reply struct {
	code int
	body string
}

func (r *rig) call(method, path, token, body string) reply {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	r.handler.ServeHTTP(response, request)
	return reply{code: response.Code, body: response.Body.String()}
}

func (r *rig) next() reply { return r.call(http.MethodGet, "/v1/next", bearer, "") }

func (r *rig) answer(body string) int {
	return r.call(http.MethodPost, "/v1/answer", bearer, body).code
}

func good(id string) string { return `{"id":"` + id + `","summary":"s","kind":"notice","facts":[]}` }

var (
	nothing      = reply{code: http.StatusNoContent}
	unauthorized = reply{code: http.StatusUnauthorized}
	failed       = reply{code: http.StatusInternalServerError}
)

func TestWithoutTheTokenNothingIsDone(t *testing.T) {
	r := newRig("a")
	for _, token := range []string{"", "wrong", bearer + "x"} {
		if got := r.call(http.MethodGet, "/v1/next", token, ""); got != unauthorized {
			t.Errorf("next with %q: %+v", token, got)
		}
		if got := r.call(http.MethodPost, "/v1/answer", token, good("a")); got != unauthorized {
			t.Errorf("answer with %q: %+v", token, got)
		}
	}
	if len(r.spend.taken) != 0 || len(r.store.state.Items) != 1 {
		t.Fatalf("taken %v", r.spend.taken)
	}
}

func TestTheOldestMailIsServedAndItsAnswerTakesItOffTheQueue(t *testing.T) {
	r := newRig("a", "b")
	served := r.next()
	if served.code != http.StatusOK || !strings.HasPrefix(served.body, `{"id":"a","mail":{`) || !strings.Contains(served.body, "a@example.org") {
		t.Fatalf("%+v", served)
	}
	if code := r.answer(good("a")); code != http.StatusNoContent {
		t.Fatalf("answer: %d", code)
	}
	got := r.store.state
	if len(got.Items) != 1 || got.Items[0].ID != "b" || len(got.Answers) != 1 || got.Answers[0].ID != "a" || got.Answers[0].Result.Summary != "s" {
		t.Fatalf("state %+v", got)
	}
}

func TestAnAnswerIsTakenOnlyForAServedMailAndInItsClosedForm(t *testing.T) {
	r := newRig("a")
	if code := r.answer(good("a")); code != http.StatusConflict {
		t.Fatalf("before serving: %d", code)
	}
	if got := r.next(); got.code != http.StatusOK {
		t.Fatalf("next: %+v", got)
	}
	for _, body := range []string{"zz", `{"summary":"s","kind":"notice","facts":[]}`, `{"id":1}`, `{"id":"a","kind":"notice","facts":[]}`, `{"id":"a","to":"x"}`, strings.Repeat(" ", maxAnswerBytes+1)} {
		if code := r.answer(body); code != http.StatusBadRequest {
			t.Errorf("%.40q: %d", body, code)
		}
	}
	if code := r.answer(good("b")); code != http.StatusConflict {
		t.Fatalf("another mail: %d", code)
	}
}

func TestNoMailNoBudgetOrAFullAnswerListServeNothing(t *testing.T) {
	if got := newRig().next(); got != nothing {
		t.Fatalf("empty: %+v", got)
	}
	r := newRig("a")
	r.spend.refuse = true
	if got := r.next(); got != nothing || r.store.state.Items[0].Served != 0 {
		t.Fatalf("no budget: %+v", got)
	}
	// Mail that waits for want of budget is said, or it looks like an empty queue.
	if len(r.failures) != 1 || !strings.Contains(r.failures[0].Error(), "budget") {
		t.Fatalf("reported %v", r.failures)
	}
	r = newRig("a")
	r.store.state.Answers = []fetch.Answer{{ID: "x"}, {ID: "y"}}
	// Nothing passes the answers on: that is a fault to see, not an empty queue.
	want := reply{code: http.StatusServiceUnavailable}
	if got := r.next(); got != want || len(r.spend.taken) != 0 {
		t.Fatalf("full: %+v", got)
	}
	if len(r.failures) != 1 || !strings.Contains(r.failures[0].Error(), "answer list is full") {
		t.Fatalf("reported %v", r.failures)
	}
}

func TestAMailNeverAnsweredIsDroppedAfterItsServings(t *testing.T) {
	r := newRig("a", "b")
	for range maxServings {
		if got := r.next(); !strings.HasPrefix(got.body, `{"id":"a"`) {
			t.Fatalf("%+v", got)
		}
	}
	if got := r.next(); !strings.HasPrefix(got.body, `{"id":"b"`) || r.store.state.Dropped != 1 {
		t.Fatalf("%+v, dropped %d", got, r.store.state.Dropped)
	}
	// A mail given up is named, so a person can look for it.
	if len(r.failures) != 1 || !strings.Contains(r.failures[0].Error(), "mail a ") {
		t.Fatalf("reported %v", r.failures)
	}
}

func TestDroppingTheLastMailIsKept(t *testing.T) {
	r := newRig("a")
	r.store.state.Items[0].Served = maxServings
	if got := r.next(); got != nothing {
		t.Fatalf("%+v", got)
	}
	if len(r.store.state.Items) != 0 || r.store.state.Dropped != 1 {
		t.Fatalf("state %+v", r.store.state)
	}
}

func TestARepeatedNameIsRefused(t *testing.T) {
	r := newRig("a")
	if got := r.next(); got.code != http.StatusOK {
		t.Fatalf("next: %+v", got)
	}
	for _, body := range []string{
		`{"id":"b","id":"a","summary":"s","kind":"notice","facts":[]}`,
		`{"id":"a","summary":"x","summary":"s","kind":"notice","facts":[]}`,
	} {
		if code := r.answer(body); code != http.StatusBadRequest {
			t.Errorf("%q: %d", body, code)
		}
	}
}

func TestAFailureIsReportedAndSaysNothing(t *testing.T) {
	r := newRig("a")
	r.spend.err = errors.New("secretword")
	if got := r.next(); got != failed || len(r.failures) != 1 {
		t.Fatalf("%+v %v", got, r.failures)
	}
	r = newRig("a")
	r.store.err = errors.New("secretword")
	if got := r.next(); got != failed {
		t.Fatalf("%+v", got)
	}
	if code := r.answer(good("a")); code != http.StatusInternalServerError || len(r.failures) != 2 {
		t.Fatalf("%d %v", code, r.failures)
	}
}
