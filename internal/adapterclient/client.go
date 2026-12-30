// Package adapterclient is the reader's side of the adapter service: it fetches the one
// waiting mail and returns the checked answer. The reader holds no mailbox credential.
package adapterclient

import (
	"context"
	"errors"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/proxy"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/sanitise"
)

// maxReplyBytes bounds one reply of the service.
const maxReplyBytes = 1 << 20

// Errors returned by this package; match with errors.Is.
var (
	ErrAddress = errors.New("adapterclient: the service address is not usable")
	ErrService = errors.New("adapterclient: the service did not do it")
	ErrNoMail  = errors.New("adapterclient: no mail was fetched to answer about")
)

var errNotBuilt = errors.New("adapterclient: not built")

// Client talks to one adapter service. It is not safe for concurrent use.
type Client struct{}

// New returns a client for the service at base: https, or http on loopback only.
func New(_, _ string) (*Client, error) { return nil, errNotBuilt }

// Next returns the waiting mail; found is false when none waits.
func (c *Client) Next(_ context.Context) (sanitise.Sanitised, bool, error) {
	return sanitise.Sanitised{}, false, errNotBuilt
}

// Answer sends the answer about the mail Next returned.
func (c *Client) Answer(_ context.Context, _ proxy.Result) error { return errNotBuilt }
