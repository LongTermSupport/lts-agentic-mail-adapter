// Package imapread is the adapter's read-only IMAP client. It can log in, open a
// mailbox with EXAMINE, search and fetch with BODY.PEEK, and log out; it has no
// command that changes a mailbox. Everything the server sends is untrusted and bounded.
package imapread

import (
	"context"
	"errors"
	"net"
)

// maxLineBytes bounds one response line outside a literal.
const maxLineBytes = 1 << 16

// Errors returned by this package; match with errors.Is.
var (
	ErrArgument = errors.New("imapread: argument cannot be sent")
	ErrProtocol = errors.New("imapread: the server broke the protocol")
	ErrRefused  = errors.New("imapread: the server refused the command")
	ErrTooLarge = errors.New("imapread: message over the size bound")
	ErrGone     = errors.New("imapread: no such message")
)

var errNotBuilt = errors.New("imapread: not built")

// Mailbox is what EXAMINE says of the opened mailbox.
type Mailbox struct {
	UIDValidity uint32
}

// Client is one session on an already secured connection. It is not safe for concurrent use.
type Client struct{}

// New reads the server's greeting.
func New(_ context.Context, _ net.Conn) (*Client, error) { return nil, errNotBuilt }

// Login authenticates.
func (c *Client) Login(_ context.Context, _, _ string) error { return errNotBuilt }

// Examine opens the mailbox read-only.
func (c *Client) Examine(_ context.Context, _ string) (Mailbox, error) { return Mailbox{}, errNotBuilt }

// SearchAfter returns the UIDs above after, ascending.
func (c *Client) SearchAfter(_ context.Context, _ uint32) ([]uint32, error) { return nil, errNotBuilt }

// Fetch returns the whole message, unmarked as read, when it is within limit bytes.
func (c *Client) Fetch(_ context.Context, _ uint32, _ int) ([]byte, error) { return nil, errNotBuilt }

// Logout ends the session; the caller closes the connection.
func (c *Client) Logout(_ context.Context) error { return errNotBuilt }
