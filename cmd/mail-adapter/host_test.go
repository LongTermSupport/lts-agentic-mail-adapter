package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/adapterclient"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/fetch"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/proxy"
)

const word = "not a real one"

// fetchEnv is fetch's whole configuration; its mail server is a closed port on loopback.
func fetchEnv(t *testing.T) []string {
	t.Helper()
	return prefixed(
		"IMAP_HOST=127.0.0.1", "IMAP_PORT=1", "IMAP_TLS_NAME=mail.example.org",
		"IMAP_USER=team@example.org", "IMAP_PASSWORD="+word, "IMAP_MAILBOX=INBOX",
		"MAX_MESSAGE_BYTES=1000", "QUEUE_FILE="+filepath.Join(t.TempDir(), "queue.json"), "QUEUE_MAX=5",
	)
}

func prefixed(settings ...string) (environ []string) {
	for _, setting := range settings {
		environ = append(environ, "MAIL_ADAPTER_"+setting)
	}
	return environ
}

// hostEnv is serve's whole configuration: it names no mailbox and holds no password.
func hostEnv(t *testing.T) (environ []string, socket string) {
	t.Helper()
	// A socket address holds little more than a hundred bytes.
	directory, err := os.MkdirTemp("", "s")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Errorf("RemoveAll: %v", err)
		}
	})
	socket = filepath.Join(directory, "a.sock")
	return prefixed(
		"INBOX_ID=team", "BUDGET_PER_DAY=5", "BUDGET_PER_INBOX_PER_DAY=4", "BUDGET_RESERVE=0",
		"BUDGET_STATE_FILE="+filepath.Join(directory, "budget.json"),
		"QUEUE_FILE="+filepath.Join(directory, "queue.json"),
		"QUEUE_MAX=5", "SOCKET="+socket, "READER_TOKEN="+word,
	), socket
}

func TestServeListensOnTheSocketUntilStopped(t *testing.T) {
	environ, socket := hostEnv(t)
	// A socket left by an earlier run does not stop the start.
	stale, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", socket)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	unix, ok := stale.(*net.UnixListener)
	if !ok {
		t.Fatalf("listener %T", stale)
	}
	unix.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- serve(ctx, environ, func(err error) { t.Log(err) }, func() { close(ready) }) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("serve: %v", err)
	}
	info, err := os.Stat(socket)
	if err != nil || info.Mode().Perm() != 0o660 {
		t.Fatalf("socket %v, %v", info, err)
	}
	client, err := adapterclient.New(socket, word)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, found, err := client.Next(ctx); found || err != nil {
		t.Fatalf("found %v, %v", found, err)
	}
	stop()
	if err := <-done; err != nil {
		t.Fatalf("serve: %v", err)
	}
}

func TestServeWillNotTakeASocketThatIsAnswering(t *testing.T) {
	environ, socket := hostEnv(t)
	other, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", socket)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() {
		if err := other.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	code, _, errs := exec(t, []string{"serve"}, environ, "")
	if code != 1 || !strings.Contains(errs, "another service") {
		t.Fatalf("code %d, errs %q", code, errs)
	}
}

func TestServeWillNotStartBesideOneThatHoldsTheLock(t *testing.T) {
	environ, socket := hostEnv(t)
	lock, err := os.OpenFile(socket+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	defer func() {
		if err := lock.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatalf("Flock: %v", err)
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	err = serve(ctx, environ, func(err error) { t.Log(err) }, func() {})
	if err == nil || !strings.Contains(err.Error(), "another service") {
		t.Fatalf("serve: %v", err)
	}
}

func TestServeWillNotReplaceAFileThatIsNoSocket(t *testing.T) {
	environ, socket := hostEnv(t)
	if err := os.WriteFile(socket, []byte("kept"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	code, _, errs := exec(t, []string{"serve"}, environ, "")
	if code != 1 || !strings.Contains(errs, "not a socket") {
		t.Fatalf("code %d, errs %q", code, errs)
	}
}

func TestFetchThatCannotReachTheServerSaysSoWithoutTheWords(t *testing.T) {
	code, out, errs := exec(t, []string{"fetch"}, fetchEnv(t), "")
	if code != 1 || out != "" || !strings.Contains(errs, "fetch: connect") || strings.Contains(errs, word) {
		t.Fatalf("code %d, out %q, errs %q", code, out, errs)
	}
}

func TestPostPutsTheWaitingAnswersInTheRoom(t *testing.T) {
	var lines []string
	homeserver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		lines = append(lines, r.URL.Path)
	}))
	defer homeserver.Close()
	queue := filepath.Join(t.TempDir(), "queue.json")
	if err := (fetch.FileStore{Path: queue}).Update(func(state *fetch.State) error {
		state.Answers = []fetch.Answer{{ID: "7-1", Result: proxy.Result{Summary: "s", Kind: proxy.KindNotice}}}
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	bundle := filepath.Join(t.TempDir(), "mail-in.json")
	content := `{"seat":{"v":2,"base_url":"` + homeserver.URL + `","main_room":"!mail:example.org","comms_kind":"mail-in","user_id":"@reader:example.org","device_id":"seat"},"token":"` + word + `"}`
	if err := os.WriteFile(bundle, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	environ := prefixed("BUS_BUNDLE_FILE="+bundle, "QUEUE_FILE="+queue)
	code, out, errs := exec(t, []string{"post"}, environ, "")
	if code != 0 || out != "posted 1\n" || errs != "" || len(lines) != 1 {
		t.Fatalf("code %d, out %q, errs %q, lines %q", code, out, errs, lines)
	}
	// A pipe is not waited on, and a link is not followed.
	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(bundle, link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	for _, path := range []string{pipe, link} {
		code, _, errs = exec(t, []string{"post"}, prefixed("BUS_BUNDLE_FILE="+path, "QUEUE_FILE="+queue), "")
		if code != 1 || !strings.Contains(errs, "post: bundle") || strings.Contains(errs, word) {
			t.Fatalf("%s: code %d, errs %q", path, code, errs)
		}
	}
	// A file far larger than a bundle is not read whole.
	large := filepath.Join(t.TempDir(), "large")
	if err := os.WriteFile(large, []byte(strings.Repeat(" ", maxBundleBytes)+content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	code, _, errs = exec(t, []string{"post"}, prefixed("BUS_BUNDLE_FILE="+large, "QUEUE_FILE="+queue), "")
	if code != 1 || !strings.Contains(errs, "too large") {
		t.Fatalf("code %d, errs %q", code, errs)
	}
	// A file that others can read is not used.
	if err := os.Chmod(bundle, 0o640); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	code, _, errs = exec(t, []string{"post"}, environ, "")
	if code != 1 || !strings.Contains(errs, "only its owner") || strings.Contains(errs, word) {
		t.Fatalf("code %d, errs %q", code, errs)
	}
}

func TestEveryHostCommandNeedsItsConfiguration(t *testing.T) {
	for _, command := range []string{"serve", "fetch", "post"} {
		if code, out, errs := exec(t, []string{command}, nil, ""); code != 1 || out != "" || errs == "" {
			t.Errorf("%s: code %d, out %q, errs %q", command, code, out, errs)
		}
	}
}
