// Package fetch is the fetch program's work: it moves new mail from the mailbox into the
// queue the reader is served from. It runs outside the reader seat's container.
package fetch

import (
	"context"
	"errors"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/imapread"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/sanitise"
)

// ErrMailboxReplaced means the mailbox's numbering changed, so what was read is unknown.
var ErrMailboxReplaced = errors.New("fetch: the mailbox was replaced")

var errNotBuilt = errors.New("fetch: not built")

// Mailbox is what a pass reads from; *imapread.Client is one.
type Mailbox interface {
	Examine(ctx context.Context, mailbox string) (imapread.Mailbox, error)
	SearchAfter(ctx context.Context, after uint32) ([]uint32, error)
	Fetch(ctx context.Context, uid uint32, limit int) ([]byte, error)
}

// Item is one mail waiting for the reader.
type Item struct {
	ID   string
	Mail sanitise.Sanitised
}

// State is the queue and how far the mailbox has been read.
type State struct {
	UIDValidity uint32
	LastUID     uint32
	Items       []Item
}

// Store keeps the state; found is false before the first Save.
type Store interface {
	Load() (state State, found bool, err error)
	Save(state State) error
}

// Options bound one pass.
type Options struct {
	Mailbox         string
	MaxMessageBytes int
	MaxQueued       int
}

// Report counts what one pass did; Full means mail was left for want of room.
type Report struct {
	Queued  int
	Skipped int
	Full    bool
}

// Pass queues the mail that arrived since the last pass.
func Pass(_ context.Context, _ Mailbox, _ Store, _ Options) (Report, error) {
	return Report{}, errNotBuilt
}
