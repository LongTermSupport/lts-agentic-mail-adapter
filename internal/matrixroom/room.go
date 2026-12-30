// Package matrixroom posts the adapter's lines into one room of the bus, over the Matrix
// client API, as the reader account. It can do nothing else: it sends, and reads nothing.
package matrixroom

import (
	"bytes"
	"context"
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
	// timeout bounds one post.
	timeout = 30 * time.Second
	// maxReplyBytes bounds what is read of a reply, which is then discarded.
	maxReplyBytes = 1 << 16
)

// Errors returned by this package; match with errors.Is.
var (
	ErrSettings = errors.New("matrixroom: the room's settings are not usable")
	ErrNotSent  = errors.New("matrixroom: the line was not sent")
)

// Room is one room on one server.
type Room struct {
	send      string
	authorize func(*http.Request)
	http      *http.Client
}

// New returns the room. The token is sent only over TLS, or to this host.
func New(base, room, token string) (*Room, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return nil, fmt.Errorf("%w: the server is not a plain base URL", ErrSettings)
	}
	address := net.ParseIP(u.Hostname())
	local := u.Hostname() == "localhost" || address != nil && address.IsLoopback()
	if u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return nil, fmt.Errorf("%w: the server is not reached over TLS", ErrSettings)
	}
	if !strings.HasPrefix(room, "!") || token == "" {
		return nil, fmt.Errorf("%w: a room id and a token are needed", ErrSettings)
	}
	return &Room{
		send:      u.Scheme + "://" + u.Host + "/_matrix/client/v3/rooms/" + url.PathEscape(room) + "/send/m.room.message/",
		authorize: func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) },
		// A redirect is returned as it is, so the token goes nowhere else.
		http: &http.Client{
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

type message struct {
	Type string `json:"msgtype"`
	Body string `json:"body"`
	// Mentions is empty and present: the server's rules then notify no one by the text.
	Mentions struct{} `json:"m.mentions"`
}

// Post sends one plain text message. The id makes a repeat of it the same message. No
// error holds anything the server sent.
func (r *Room) Post(ctx context.Context, id, text string) (err error) {
	body, err := json.Marshal(message{Type: "m.text", Body: text})
	if err != nil {
		return fmt.Errorf("matrixroom: encode: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, r.send+url.PathEscape("mail-"+id), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	r.authorize(request)
	request.Header.Set("Content-Type", "application/json")
	response, err := r.http.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	defer func() { err = errors.Join(err, response.Body.Close()) }()
	if _, err := io.Copy(io.Discard, io.LimitReader(response.Body, maxReplyBytes)); err != nil {
		return fmt.Errorf("%w: reading the reply: %w", ErrNotSent, err)
	}
	switch response.StatusCode {
	case http.StatusOK:
		return nil
	// Only the size is the line's own fault; a bad request may be a wrong setting.
	case http.StatusRequestEntityTooLarge:
		return fmt.Errorf("%w: %w: status %d", ErrNotSent, mailin.ErrRefused, response.StatusCode)
	}
	return fmt.Errorf("%w: status %d", ErrNotSent, response.StatusCode)
}
