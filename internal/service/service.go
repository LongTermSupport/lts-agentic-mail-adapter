// Package service is the adapter's side of the reader's two calls: GET /v1/next gives the
// oldest waiting mail, POST /v1/answer takes the checked answer about it. Every request
// needs the bearer token, and no reply says why something was not done.
package service

import (
	"bytes"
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
	errUnasked = errors.New("service: no served mail has that id")
	errFull    = errors.New("service: the answer list is full: nothing passes answers on, so no mail is served")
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
	var givenUp []string
	full := false
	// Nothing to serve is not a failed change: the mails given up stay given up.
	err := h.Store.Update(func(state *fetch.State) error {
		var err error
		givenUp = giveUp(state)
		if full = len(state.Answers) >= h.MaxAnswers; full {
			return nil
		}
		reply, err = h.take(state)
		return err
	})
	if err == nil {
		// Named so that a person can look for it; nothing of the mail is said.
		for _, id := range givenUp {
			h.Report(fmt.Errorf("service: mail %s given up: never answered", id))
		}
	}
	switch {
	case err != nil:
		h.fail(w, err)
	case full:
		h.Report(errFull)
		w.WriteHeader(http.StatusServiceUnavailable)
	case reply == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write(reply); err != nil {
			h.Report(fmt.Errorf("service: reply: %w", err))
		}
	}
}

// giveUp takes off the mails served as often as they may be, and returns their ids.
func giveUp(state *fetch.State) (ids []string) {
	state.Items = slices.DeleteFunc(state.Items, func(i fetch.Item) bool {
		if i.Served < maxServings {
			return false
		}
		ids = append(ids, i.ID)
		return true
	})
	state.Dropped += len(ids)
	return ids
}

// take marks the oldest mail served and returns the reply holding it, nil for none.
func (h *handler) take(state *fetch.State) ([]byte, error) {
	if len(state.Items) == 0 {
		return nil, nil
	}
	decision, err := h.Budget.Take(h.Inbox)
	if err != nil {
		return nil, fmt.Errorf("service: budget: %w", err)
	}
	if !decision.Allowed {
		h.Report(fmt.Errorf("service: budget spent, mail waits: %v", decision.Reason))
		return nil, nil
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
	id, rest, ok := splitID(raw)
	if !ok {
		return "", result, false
	}
	result, err = proxy.Parse(rest)
	return id, result, err == nil
}

// splitID takes the id out of an object and leaves the other values byte for byte, so
// that the parser judges what was sent. A name used twice is refused.
func splitID(raw []byte) (id string, rest []byte, ok bool) {
	if !json.Valid(raw) {
		return "", nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if open, err := decoder.Token(); err != nil || open != json.Delim('{') {
		return "", nil, false
	}
	seen := map[string]bool{}
	var members [][]byte
	for decoder.More() {
		token, err := decoder.Token()
		name, isName := token.(string)
		var value json.RawMessage
		if err != nil || !isName || seen[name] || decoder.Decode(&value) != nil {
			return "", nil, false
		}
		seen[name] = true
		if name == "id" {
			if json.Unmarshal(value, &id) != nil {
				return "", nil, false
			}
			continue
		}
		quoted, err := json.Marshal(name)
		if err != nil {
			return "", nil, false
		}
		members = append(members, slices.Concat(quoted, []byte(":"), value))
	}
	rest = slices.Concat([]byte("{"), bytes.Join(members, []byte(",")), []byte("}"))
	return id, rest, id != ""
}
