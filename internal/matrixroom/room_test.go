package matrixroom

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/mailin"
)

const token = "not a real one"

type homeserver struct {
	status   int
	requests []string
}

func (h *homeserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sent, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	h.requests = append(h.requests, r.Method+" "+r.URL.EscapedPath()+" "+r.Header.Get("Authorization")+" "+string(sent))
	w.Header().Set("Location", "/elsewhere")
	w.WriteHeader(h.status)
	if _, err := io.WriteString(w, "secretword"); err != nil {
		h.requests = append(h.requests, "write failed")
	}
}

func against(t *testing.T, h *homeserver) *Room {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	room, err := New(server.URL, "!mail:example.org", token)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return room
}

func TestAPostIsOnePlainTextEventThatMentionsNoOne(t *testing.T) {
	h := &homeserver{status: http.StatusOK}
	if err := against(t, h).Post(context.Background(), "7-1", "a line"); err != nil {
		t.Fatalf("Post: %v", err)
	}
	// The mail's id is the transaction id, so a second post of it is not shown twice.
	want := "PUT /_matrix/client/v3/rooms/%21mail:example.org/send/m.room.message/mail-7-1 Bearer " + token +
		` {"msgtype":"m.text","body":"a line","m.mentions":{}}`
	if len(h.requests) != 1 || h.requests[0] != want {
		t.Fatalf("requests %q", h.requests)
	}
}

func TestOnlyALineThatCannotBeTakenIsRefusedForGood(t *testing.T) {
	for status, forGood := range map[int]bool{
		// A bad request may be a wrong setting, which must not empty the queue.
		http.StatusBadRequest:            false,
		http.StatusRequestEntityTooLarge: true,
		http.StatusUnauthorized:          false,
		http.StatusForbidden:             false,
		http.StatusTooManyRequests:       false,
		http.StatusFound:                 false,
		http.StatusBadGateway:            false,
	} {
		h := &homeserver{status: status}
		err := against(t, h).Post(context.Background(), "7-1", "a line")
		if err == nil || errors.Is(err, mailin.ErrRefused) != forGood || strings.Contains(err.Error(), "secretword") {
			t.Errorf("%d: %v", status, err)
		}
		if len(h.requests) != 1 {
			t.Errorf("%d: a redirect must not be followed: %q", status, h.requests)
		}
	}
}

func TestAnUnreachableServerIsAnErrorWithoutTheToken(t *testing.T) {
	room, err := New("http://127.0.0.1:1", "!mail:example.org", token)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = room.Post(context.Background(), "7-1", "a line")
	if err == nil || errors.Is(err, mailin.ErrRefused) || strings.Contains(err.Error(), token) {
		t.Fatalf("got %v", err)
	}
}

func TestTheTokenGoesOnlyOverTLSOrLoopback(t *testing.T) {
	for base, good := range map[string]bool{
		"https://bus.example.org":      true,
		"https://bus.example.org:6178": true,
		"http://127.0.0.1:6178":        true,
		"http://localhost:6178/":       true,
		"http://[::1]:6178":            true,
		"http://bus.example.org":       false,
		"https://u:p@bus.example.org":  false,
		"https://bus.example.org/x":    false,
		"https://bus.example.org?x=1":  false,
		"ftp://bus.example.org":        false,
		"https://":                     false,
		"bus.example.org":              false,
	} {
		_, err := New(base, "!mail:example.org", token)
		if (err == nil) != good {
			t.Errorf("%q: %v", base, err)
		}
	}
	for _, bad := range [][2]string{{"", token}, {"#mail:example.org", token}, {"!mail:example.org", ""}} {
		if _, err := New("https://bus.example.org", bad[0], bad[1]); err == nil {
			t.Errorf("room %q: no error", bad[0])
		}
	}
}
