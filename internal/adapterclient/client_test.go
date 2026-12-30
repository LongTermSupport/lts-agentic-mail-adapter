package adapterclient

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/proxy"
)

const token = "not a real one"

// service is a fake adapter service that records what it is sent.
type service struct {
	status   int
	body     string
	requests []string
}

func (s *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sent, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	s.requests = append(s.requests, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+string(sent))
	w.Header().Set("Location", "/elsewhere")
	w.WriteHeader(s.status)
	if _, err := io.WriteString(w, s.body); err != nil {
		s.requests = append(s.requests, "write failed")
	}
}

// socketPath is short: a socket address holds little more than a hundred bytes.
func socketPath(t *testing.T) string {
	t.Helper()
	directory, err := os.MkdirTemp("", "s")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Errorf("RemoveAll: %v", err)
		}
	})
	return filepath.Join(directory, "a.sock")
}

func against(t *testing.T, s *service) *Client {
	t.Helper()
	path := socketPath(t)
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", path)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	server := httptest.NewUnstartedServer(s)
	if err := server.Listener.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	c, err := New(path, token)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func TestNewTakesOnlyAnAbsoluteSocketPath(t *testing.T) {
	for _, bad := range []string{"", "a.sock", "http://127.0.0.1:8080"} {
		if _, err := New(bad, token); !errors.Is(err, ErrAddress) {
			t.Errorf("%q: got %v", bad, err)
		}
	}
	if _, err := New("/run/adapter/a.sock", ""); err == nil {
		t.Error("an empty token must be an error")
	}
}

func TestNextReadsTheMailAndAnswerNamesIt(t *testing.T) {
	s := &service{status: http.StatusOK, body: `{"id":"m-1","mail":{"From":"a@example.org","Body":"hi"}}`}
	c := against(t, s)
	ctx := context.Background()
	mail, found, err := c.Next(ctx)
	if err != nil || !found || mail.From != "a@example.org" || mail.Body != "hi" {
		t.Fatalf("got %+v, %v, %v", mail, found, err)
	}
	s.status, s.body = http.StatusNoContent, ""
	err = c.Answer(ctx, proxy.Result{Summary: "s", Kind: proxy.KindNotice, Facts: []proxy.Fact{{Key: "k", Value: "v"}}})
	if err != nil {
		t.Fatalf("Answer: %v", err)
	}
	want := []string{
		"GET /v1/next Bearer " + token + " ",
		"POST /v1/answer Bearer " + token + ` {"id":"m-1","summary":"s","kind":"notice","facts":[{"key":"k","value":"v"}]}`,
	}
	if strings.Join(s.requests, "\n") != strings.Join(want, "\n") {
		t.Fatalf("requests %q", s.requests)
	}
}

func TestAnAnswerIsSentNoLargerThanItWasChecked(t *testing.T) {
	s := &service{status: http.StatusOK, body: `{"id":"m-1","mail":{}}`}
	c := against(t, s)
	ctx := context.Background()
	if _, _, err := c.Next(ctx); err != nil {
		t.Fatalf("Next: %v", err)
	}
	s.status, s.body = http.StatusNoContent, ""
	if err := c.Answer(ctx, proxy.Result{Summary: "<a> & <b>", Kind: proxy.KindNotice}); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if !strings.Contains(s.requests[1], `"summary":"<a> & <b>"`) {
		t.Fatalf("sent %q", s.requests[1])
	}
}

func TestNoContentMeansNoMail(t *testing.T) {
	_, found, err := against(t, &service{status: http.StatusNoContent}).Next(context.Background())
	if found || err != nil {
		t.Fatalf("found %v, err %v", found, err)
	}
}

func TestABadReplyIsAnErrorThatRepeatsNothing(t *testing.T) {
	for name, s := range map[string]*service{
		"refused":       {status: http.StatusForbidden, body: "secretword"},
		"redirected":    {status: http.StatusFound, body: "secretword"},
		"not json":      {status: http.StatusOK, body: "secretword"},
		"unknown field": {status: http.StatusOK, body: `{"id":"m","mail":{},"secretword":1}`},
		"no id":         {status: http.StatusOK, body: `{"mail":{}}`},
		"too large":     {status: http.StatusOK, body: strings.Repeat(" ", maxReplyBytes+1)},
	} {
		_, found, err := against(t, s).Next(context.Background())
		if found || !errors.Is(err, ErrService) || strings.Contains(err.Error(), "secretword") {
			t.Errorf("%s: found %v, err %v", name, found, err)
		}
		if len(s.requests) != 1 {
			t.Errorf("%s: a redirect must not be followed: %q", name, s.requests)
		}
	}
}

func TestAnswerNeedsAMailAndAnAcceptingService(t *testing.T) {
	s := &service{status: http.StatusOK, body: `{"id":"m-1","mail":{}}`}
	c := against(t, s)
	ctx := context.Background()
	if err := c.Answer(ctx, proxy.Result{}); !errors.Is(err, ErrNoMail) {
		t.Fatalf("got %v", err)
	}
	if _, _, err := c.Next(ctx); err != nil {
		t.Fatalf("Next: %v", err)
	}
	s.status = http.StatusInternalServerError
	if err := c.Answer(ctx, proxy.Result{}); !errors.Is(err, ErrService) {
		t.Fatalf("got %v", err)
	}
}

func TestAnUnreachableServiceIsAnError(t *testing.T) {
	c, err := New(socketPath(t), token)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, _, err := c.Next(context.Background()); !errors.Is(err, ErrService) || strings.Contains(err.Error(), token) {
		t.Fatalf("got %v", err)
	}
}
