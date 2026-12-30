// Package readermcp is the reader seat's whole reach: an MCP server on stdio with two
// tools, mail_next and mail_answer.
package readermcp

import (
	"context"
	"errors"
	"io"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/proxy"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/sanitise"
)

const (
	// maxLineBytes bounds one request line.
	maxLineBytes = 1 << 16
	// maxRefusals is the most answers refused for one mail.
	maxRefusals = 3
	// noMail is what mail_next says when there is nothing to read.
	noMail = "none: there is no mail to read in this session. Stop."
)

// ErrLine is a request line over the bound.
var ErrLine = errors.New("readermcp: request line over the bound")

var errNotBuilt = errors.New("readermcp: not built")

// Backend is the adapter as the server sees it.
type Backend interface {
	// Next returns the oldest sanitised mail; found is false when none waits.
	Next(ctx context.Context) (mail sanitise.Sanitised, found bool, err error)
	// Answer takes the checked answer about the mail Next returned.
	Answer(ctx context.Context, result proxy.Result) error
}

// Server serves one reader session: one mail at most.
type Server struct{}

// New returns a server; random makes each result's mark.
func New(_ Backend, _ io.Reader) *Server { return &Server{} }

// Serve answers newline-delimited JSON-RPC requests until in ends.
func (s *Server) Serve(_ context.Context, _ io.Reader, _ io.Writer) error { return errNotBuilt }
