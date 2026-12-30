// Package matrixroom posts the adapter's lines into one room of the bus, over the Matrix
// client API, as the mail-in account named by its bundle. It can do nothing else: it sends,
// and reads nothing.
package matrixroom

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/mailin"
)

const (
	// timeout bounds one call.
	timeout = 30 * time.Second
	// maxReplyBytes bounds what is read of a reply.
	maxReplyBytes = 1 << 16
	// bundleVersion is the version of the bundle's seat that is read.
	bundleVersion = 2
	// mailInKind is the only kind of account whose bundle is taken.
	mailInKind = "mail-in"
	client     = "/_matrix/client/v3/"
)

// Errors returned by this package; match with errors.Is.
var (
	ErrSettings = errors.New("matrixroom: the bundle is not usable")
	ErrNotSent  = errors.New("matrixroom: the line was not sent")
)

// Room is one room on one server. It is not safe for concurrent use.
type Room struct {
	server string
	send   string
	// login is the body of a password login, and nil when the bundle holds a token.
	login     []byte
	authorize func(*http.Request)
	http      *http.Client
}

// seat is what is read of the bundle's seat; its other keys are the bus's own.
type seat struct {
	V         int    `json:"v"`
	BaseURL   string `json:"base_url"`
	TLSCA     string `json:"tls_ca"`
	MainRoom  string `json:"main_room"`
	CommsKind string `json:"comms_kind"`
	UserID    string `json:"user_id"`
	DeviceID  string `json:"device_id"`
}

// Open reads a bundle as the bus issues it: {"seat": {...}} with one of "token" or
// "password". No error holds anything of it.
func Open(bundle []byte) (*Room, error) {
	var parts map[string]json.RawMessage
	var s seat
	if json.Unmarshal(bundle, &parts) != nil || len(parts) != 2 || json.Unmarshal(parts["seat"], &s) != nil {
		return nil, fmt.Errorf("%w: not a seat and one credential", ErrSettings)
	}
	var token, password string
	for key, into := range map[string]*string{"token": &token, "password": &password} {
		if raw, has := parts[key]; has && json.Unmarshal(raw, into) != nil {
			return nil, fmt.Errorf("%w: the credential is not a string", ErrSettings)
		}
	}
	if token == "" && password == "" {
		return nil, fmt.Errorf("%w: no token or password", ErrSettings)
	}
	switch {
	case s.V != bundleVersion:
		return nil, fmt.Errorf("%w: the version is not %d", ErrSettings, bundleVersion)
	// Any other account would put mail where seats read it as more than data.
	case s.CommsKind != mailInKind:
		return nil, fmt.Errorf("%w: not the %s account's", ErrSettings, mailInKind)
	case !strings.HasPrefix(s.MainRoom, "!") || s.UserID == "" || s.DeviceID == "":
		return nil, fmt.Errorf("%w: no room, user or device", ErrSettings)
	}
	server, transport, err := reach(s.BaseURL, s.TLSCA)
	if err != nil {
		return nil, err
	}
	room := &Room{
		server: server,
		send:   server + client + "rooms/" + url.PathEscape(s.MainRoom) + "/send/m.room.message/",
		// A redirect is returned as it is, so the credential goes nowhere else.
		http: &http.Client{
			Timeout:       timeout,
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	if token != "" {
		room.use(token)
		return room, nil
	}
	// The one place the password is written out: the login, which goes over TLS or to this
	// host, and is kept nowhere else.
	room.login, err = json.Marshal(map[string]any{
		"type":       "m.login.password",
		"identifier": map[string]string{"type": "m.id.user", "user": s.UserID},
		"password":   password,
		"device_id":  s.DeviceID,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: the login cannot be written", ErrSettings)
	}
	return room, nil
}

// reach checks the server's address. TLS trusts the bundle's authority and no other;
// plain HTTP goes to this host only.
func reach(base, authority string) (string, *http.Transport, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return "", nil, fmt.Errorf("%w: the server is not a plain base URL", ErrSettings)
	}
	address := net.ParseIP(u.Hostname())
	local := u.Hostname() == "localhost" || address != nil && address.IsLoopback()
	transport := &http.Transport{}
	switch {
	case u.Scheme == "https":
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM([]byte(authority)) {
			return "", nil, fmt.Errorf("%w: no certificate authority", ErrSettings)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	case u.Scheme != "http" || !local:
		return "", nil, fmt.Errorf("%w: the server is not reached over TLS", ErrSettings)
	}
	return u.Scheme + "://" + u.Host, transport, nil
}

func (r *Room) use(token string) {
	r.authorize = func(request *http.Request) { request.Header.Set("Authorization", "Bearer "+token) }
}

// call makes one request and returns the status and the bounded reply.
func (r *Room) call(ctx context.Context, method, address string, body []byte) (status int, reply []byte, err error) {
	request, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	if r.authorize != nil {
		r.authorize(request)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := r.http.Do(request)
	if err != nil {
		// The client's errors quote the server, its address or the room, so none is passed
		// on; only an ending of ctx is said.
		return 0, nil, errors.Join(fmt.Errorf("%w: no reply: check the server's name, the network and the certificate", ErrNotSent), ctx.Err())
	}
	defer func() { err = errors.Join(err, response.Body.Close()) }()
	reply, err = io.ReadAll(io.LimitReader(response.Body, maxReplyBytes))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: reading the reply: %w", ErrNotSent, err)
	}
	return response.StatusCode, reply, nil
}

// signIn gets a token with the password, once. The seat's device keeps the token the only
// one, and keeps the server's memory of what was already posted.
func (r *Room) signIn(ctx context.Context) error {
	if r.authorize != nil {
		return nil
	}
	status, reply, err := r.call(ctx, http.MethodPost, r.server+client+"login", r.login)
	if err != nil {
		return err
	}
	var given struct {
		AccessToken string `json:"access_token"`
	}
	if status != http.StatusOK || json.Unmarshal(reply, &given) != nil || given.AccessToken == "" {
		return fmt.Errorf("%w: the login failed with status %d", ErrNotSent, status)
	}
	r.use(given.AccessToken)
	return nil
}

type message struct {
	Type string `json:"msgtype"`
	Body string `json:"body"`
	// Mentions is empty and present: the server's rules then notify no one by the text.
	Mentions struct{} `json:"m.mentions"`
}

// Post sends one plain text message. The id makes a repeat of it the same message. No
// error holds anything the server sent.
func (r *Room) Post(ctx context.Context, id, text string) error {
	body, err := json.Marshal(message{Type: "m.text", Body: text})
	if err != nil {
		return fmt.Errorf("matrixroom: encode: %w", err)
	}
	if err := r.signIn(ctx); err != nil {
		return err
	}
	status, _, err := r.call(ctx, http.MethodPut, r.send+url.PathEscape("mail-"+id), body)
	switch {
	case err != nil:
		return err
	case status == http.StatusOK:
		return nil
	// Only the size is the line's own fault; a bad request may be a wrong setting.
	case status == http.StatusRequestEntityTooLarge:
		return fmt.Errorf("%w: %w: status %d", ErrNotSent, mailin.ErrRefused, status)
	}
	return fmt.Errorf("%w: status %d", ErrNotSent, status)
}
