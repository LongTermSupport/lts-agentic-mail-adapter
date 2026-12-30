// Package service is the adapter's side of the reader's two calls: GET /v1/next gives the
// oldest waiting mail, POST /v1/answer takes the checked answer about it. Every request
// needs the bearer token, and no reply says why something was not done.
package service

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/budget"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/fetch"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/proxy"
)

const (
	// maxServings is how often one mail is handed out before it is given up: a mail
	// that makes the reader fail must not be read for ever.
	maxServings = 3
	// maxAnswerBytes bounds an answer: what proxy.Parse reads, and the id beside it.
	maxAnswerBytes = proxy.MaxRawBytes + 256
)

var (
	errNothing = errors.New("service: nothing to serve")
	errUnasked = errors.New("service: no served mail has that id")
)

// Budget allows or refuses one reader job; *budget.Persisted is one.
type Budget interface {
	Take(inbox string) (budget.Decision, error)
}

// Settings are what the handler works with. Report is told of the failures.
type Settings struct {
	Store      fetch.Store
	Budget     Budget
	Inbox      string
	Token      string
	MaxAnswers int
	Report     func(error)
}

type handler struct{ Settings }

// Handler serves the two calls.
func Handler(s Settings) http.Handler {
	h := &handler{s}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/next", h.next)
	mux.HandleFunc("POST /v1/answer", h.answer)
	want := []byte("Bearer " + s.Token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (h *handler) fail(w http.ResponseWriter, err error) {
	h.Report(err)
	w.WriteHeader(http.StatusInternalServerError)
}

func (h *handler) next(w http.ResponseWriter, _ *http.Request) {
	var reply []byte
	err := h.Store.Update(func(state *fetch.State) error {
		var err error
		reply, err = h.take(state)
		return err
	})
	switch {
	case errors.Is(err, errNothing):
		w.WriteHeader(http.StatusNoContent)
	case err != nil:
		h.fail(w, err)
	default:
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write(reply); err != nil {
			h.Report(fmt.Errorf("service: reply: %w", err))
		}
	}
}

// take marks the oldest mail served and returns the reply holding it.
func (h *handler) take(state *fetch.State) ([]byte, error) {
	before := len(state.Items)
	state.Items = slices.DeleteFunc(state.Items, func(i fetch.Item) bool { return i.Served >= maxServings })
	state.Dropped += before - len(state.Items)
	if len(state.Items) == 0 || len(state.Answers) >= h.MaxAnswers {
		return nil, errNothing
	}
	decision, err := h.Budget.Take(h.Inbox)
	if err != nil {
		return nil, fmt.Errorf("service: budget: %w", err)
	}
	if !decision.Allowed {
		return nil, errNothing
	}
	state.Items[0].Served++
	reply, err := json.Marshal(map[string]any{"id": state.Items[0].ID, "mail": state.Items[0].Mail})
	if err != nil {
		return nil, fmt.Errorf("service: encode: %w", err)
	}
	return reply, nil
}

func (h *handler) answer(w http.ResponseWriter, r *http.Request) {
	id, result, ok := readAnswer(r.Body)
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	err := h.Store.Update(func(state *fetch.State) error {
		at := slices.IndexFunc(state.Items, func(i fetch.Item) bool { return i.ID == id && i.Served > 0 })
		if at < 0 {
			return errUnasked
		}
		state.Items = slices.Delete(state.Items, at, at+1)
		state.Answers = append(state.Answers, fetch.Answer{ID: id, Result: result})
		return nil
	})
	switch {
	case errors.Is(err, errUnasked):
		w.WriteHeader(http.StatusConflict)
	case err != nil:
		h.fail(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// readAnswer splits off the id and puts the rest through the strict parser.
func readAnswer(body io.Reader) (id string, result proxy.Result, ok bool) {
	raw, err := io.ReadAll(io.LimitReader(body, maxAnswerBytes+1))
	if err != nil || len(raw) > maxAnswerBytes {
		return "", result, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(fields["id"], &id) != nil || id == "" {
		return "", result, false
	}
	delete(fields, "id")
	rest, err := json.Marshal(fields)
	if err == nil {
		result, err = proxy.Parse(rest)
	}
	return id, result, err == nil
}
