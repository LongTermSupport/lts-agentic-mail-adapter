// Package adapterclient is the reader's side of the adapter service: it fetches the one
// waiting mail and returns the checked answer. The reader holds no mailbox credential.
//
// The service listens on a Unix socket, never on the network. It is two calls, both with
// a bearer token: GET /v1/next gives 204 or {"id", "mail"}; POST /v1/answer takes the id
// with the answer and gives 204.
package adapterclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/proxy"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/sanitise"
)

const (
	// maxReplyBytes bounds one reply of the service.
	maxReplyBytes = 1 << 20
	// timeout bounds one call.
	timeout = 30 * time.Second
	// base is the URL the requests name; the socket alone says where they go.
	base = "http://adapter/"
)

// Errors returned by this package; match with errors.Is.
var (
	ErrAddress = errors.New("adapterclient: the service socket path is not usable")
	ErrService = errors.New("adapterclient: the service did not do it")
	ErrNoMail  = errors.New("adapterclient: no mail was fetched to answer about")
)

// Client talks to one adapter service. It is not safe for concurrent use.
type Client struct {
	authorize func(*http.Request)
	http      *http.Client
	id        string
}

// New returns a client for the service listening on the socket.
func New(socket, token string) (*Client, error) {
	if !filepath.IsAbs(socket) {
		return nil, ErrAddress
	}
	if token == "" {
		return nil, errors.New("adapterclient: no token")
	}
	dialer := &net.Dialer{}
	return &Client{
		authorize: func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) },
		// A redirect is returned as it is, so the token goes nowhere else.
		http: &http.Client{
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return dialer.DialContext(ctx, "unix", socket)
				},
			},
		},
	}, nil
}

// call makes one request and returns the status and the bounded reply. No error holds
// anything the service sent.
func (c *Client) call(ctx context.Context, method, path string, body []byte) (status int, reply []byte, err error) {
	request, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrService, err)
	}
	c.authorize(request)
	response, err := c.http.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrService, err)
	}
	defer func() { err = errors.Join(err, response.Body.Close()) }()
	reply, err = io.ReadAll(io.LimitReader(response.Body, maxReplyBytes+1))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: reading the reply: %w", ErrService, err)
	}
	if len(reply) > maxReplyBytes {
		return 0, nil, fmt.Errorf("%w: reply over %d bytes", ErrService, maxReplyBytes)
	}
	return response.StatusCode, reply, nil
}

// Next returns the waiting mail; found is false when none waits.
func (c *Client) Next(ctx context.Context) (mail sanitise.Sanitised, found bool, err error) {
	status, reply, err := c.call(ctx, http.MethodGet, "v1/next", nil)
	if err != nil {
		return mail, false, err
	}
	if status == http.StatusNoContent {
		return mail, false, nil
	}
	if status != http.StatusOK {
		return mail, false, fmt.Errorf("%w: status %d", ErrService, status)
	}
	var next struct {
		ID   string             `json:"id"`
		Mail sanitise.Sanitised `json:"mail"`
	}
	decoder := json.NewDecoder(bytes.NewReader(reply))
	decoder.DisallowUnknownFields()
	// The decode error could repeat the reply, so it is not passed on.
	if decodeErr := decoder.Decode(&next); decodeErr != nil || next.ID == "" {
		return mail, false, fmt.Errorf("%w: the reply is not a mail", ErrService)
	}
	c.id = next.ID
	return next.Mail, true, nil
}

type fact struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type answer struct {
	ID              string `json:"id"`
	Summary         string `json:"summary"`
	Kind            string `json:"kind"`
	SuggestedAction string `json:"suggested_action,omitempty"`
	Facts           []fact `json:"facts"`
}

// Answer sends the answer about the mail Next returned.
func (c *Client) Answer(ctx context.Context, result proxy.Result) error {
	if c.id == "" {
		return ErrNoMail
	}
	a := answer{ID: c.id, Summary: result.Summary, Kind: result.Kind, SuggestedAction: result.SuggestedAction, Facts: []fact{}}
	for _, f := range result.Facts {
		a.Facts = append(a.Facts, fact{Key: f.Key, Value: f.Value})
	}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	// Escaping <, > and & would grow a checked answer past the service's size bound.
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(a); err != nil {
		return fmt.Errorf("adapterclient: encode: %w", err)
	}
	status, _, err := c.call(ctx, http.MethodPost, "v1/answer", bytes.TrimSuffix(body.Bytes(), []byte("\n")))
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return fmt.Errorf("%w: status %d", ErrService, status)
	}
	return nil
}
