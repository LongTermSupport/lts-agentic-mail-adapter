package matrixroom

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/mailin"
)

const word = "not a real one"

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
	reply := "secretword"
	if strings.HasSuffix(r.URL.Path, "/login") {
		reply = `{"access_token":"given"}`
	}
	if _, err := io.WriteString(w, reply); err != nil {
		h.requests = append(h.requests, "write failed")
	}
}

// seat is a mail-in account's half of a bundle, for the server at base.
func seatFor(base, ca string) map[string]any {
	return map[string]any{
		"v": 2, "base_url": base, "tls_ca": ca, "main_room": "!mail:example.org",
		"comms_kind": "mail-in", "user_id": "@reader:example.org", "device_id": "seat",
		"team": "kept by others",
	}
}

func bundle(t *testing.T, seat map[string]any, credential string) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{"seat": seat, credential: word})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return data
}

// against serves h over TLS with its own authority, which the bundle names.
func against(t *testing.T, h *homeserver, credential string) *Room {
	t.Helper()
	server := httptest.NewTLSServer(h)
	t.Cleanup(server.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	room, err := Open(bundle(t, seatFor(server.URL, string(ca)), credential))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return room
}

const sendPath = "PUT /_matrix/client/v3/rooms/%21mail:example.org/send/m.room.message/mail-7-1 Bearer "

const sent = ` {"msgtype":"m.text","body":"a line","m.mentions":{}}`

func TestAPostIsOnePlainTextEventThatMentionsNoOne(t *testing.T) {
	h := &homeserver{status: http.StatusOK}
	if err := against(t, h, "token").Post(context.Background(), "7-1", "a line"); err != nil {
		t.Fatalf("Post: %v", err)
	}
	// The mail's id is the transaction id, so a second post of it is not shown twice.
	want := sendPath + word + sent
	if len(h.requests) != 1 || h.requests[0] != want {
		t.Fatalf("requests %q", h.requests)
	}
}

func TestAPasswordLogsInOnceAsTheSeatsDevice(t *testing.T) {
	h := &homeserver{status: http.StatusOK}
	room := against(t, h, "password")
	for range 2 {
		if err := room.Post(context.Background(), "7-1", "a line"); err != nil {
			t.Fatalf("Post: %v", err)
		}
	}
	login := `POST /_matrix/client/v3/login  {"device_id":"seat","identifier":{"type":"m.id.user","user":"@reader:example.org"},"password":"` + word + `","type":"m.login.password"}`
	want := []string{login, sendPath + "given" + sent, sendPath + "given" + sent}
	if strings.Join(h.requests, "\n") != strings.Join(want, "\n") {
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
		err := against(t, h, "token").Post(context.Background(), "7-1", "a line")
		if err == nil || errors.Is(err, mailin.ErrRefused) != forGood || strings.Contains(err.Error(), "secretword") {
			t.Errorf("%d: %v", status, err)
		}
		if len(h.requests) != 1 {
			t.Errorf("%d: a redirect must not be followed: %q", status, h.requests)
		}
	}
}

func TestARefusedLoginRefusesNoLineForGood(t *testing.T) {
	h := &homeserver{status: http.StatusRequestEntityTooLarge}
	err := against(t, h, "password").Post(context.Background(), "7-1", "a line")
	if err == nil || errors.Is(err, mailin.ErrRefused) || strings.Contains(err.Error(), word) || len(h.requests) != 1 {
		t.Fatalf("%v, %q", err, h.requests)
	}
}

// strangerAuthority is a certificate that signed nothing the test server holds.
func strangerAuthority(t *testing.T) string {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(nil, template, template, public, private)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestOnlyTheBundlesAuthorityIsTrusted(t *testing.T) {
	h := &homeserver{status: http.StatusOK}
	server := httptest.NewTLSServer(h)
	t.Cleanup(server.Close)
	room, err := Open(bundle(t, seatFor(server.URL, strangerAuthority(t)), "token"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	err = room.Post(context.Background(), "7-1", "a line")
	if err == nil || strings.Contains(err.Error(), word) || strings.Contains(err.Error(), "example.org") || strings.Contains(err.Error(), "127.0.0.1") || len(h.requests) != 0 {
		t.Fatalf("%v, %q", err, h.requests)
	}
}

func TestABundleThatIsNotTheMailRoomAccountsIsRefused(t *testing.T) {
	good := func() map[string]any { return seatFor("http://127.0.0.1:1", "") }
	if _, err := Open(bundle(t, good(), "token")); err != nil {
		t.Fatalf("the good one: %v", err)
	}
	for name, change := range map[string]map[string]any{
		// Another account's bundle would post mail where seats take it as more.
		"no kind":            {"comms_kind": nil},
		"another kind":       {"comms_kind": "mail-out"},
		"another version":    {"v": 1},
		"no room":            {"main_room": "#mail:example.org"},
		"no user":            {"user_id": ""},
		"no device":          {"device_id": ""},
		"plain http abroad":  {"base_url": "http://bus.example.org"},
		"a path":             {"base_url": "http://127.0.0.1:1/x"},
		"user in the url":    {"base_url": "http://someone@127.0.0.1:1"},
		"tls with no anchor": {"base_url": "https://bus.example.org"},
		"not a certificate":  {"base_url": "https://bus.example.org", "tls_ca": "zz"},
	} {
		changed := good()
		maps.Copy(changed, change)
		if _, err := Open(bundle(t, changed, "token")); !errors.Is(err, ErrSettings) || strings.Contains(err.Error(), word) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, data := range map[string]string{
		"not json":       "zzvalue",
		"the seat alone": `{"seat":{}}`,
		"both at once":   `{"seat":{},"token":"a","password":"b"}`,
		"another key":    `{"seat":{},"zzvalue":"a"}`,
		"an empty one":   `{"seat":{},"token":""}`,
	} {
		if _, err := Open([]byte(data)); !errors.Is(err, ErrSettings) || strings.Contains(err.Error(), "zzvalue") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
