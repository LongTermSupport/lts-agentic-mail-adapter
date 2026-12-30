// Package fetch is the fetch program's work: it moves new mail from the mailbox into the
// queue the reader is served from. It runs outside the reader seat's container.
package fetch

import (
	"context"
	"errors"
	"fmt"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/imapread"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/mailparse"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/proxy"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/sanitise"
)

// ErrMailboxReplaced means the mailbox's numbering changed, so what was read is unknown.
var ErrMailboxReplaced = errors.New("fetch: the mailbox was replaced")

// Mailbox is what a pass reads from; *imapread.Client is one.
type Mailbox interface {
	Examine(ctx context.Context, mailbox string) (imapread.Mailbox, error)
	SearchAfter(ctx context.Context, after uint32) ([]uint32, error)
	Fetch(ctx context.Context, uid uint32, limit int) ([]byte, error)
}

// Item is one mail waiting for the reader; Served counts how often it was handed out.
type Item struct {
	ID     string
	Mail   sanitise.Sanitised
	Served int
}

// Answer is what the reader said about one mail, waiting to be passed on.
type Answer struct {
	ID     string
	Result proxy.Result
}

// State is the queue, the answers not yet passed on, and how far the mailbox has been
// read. Dropped counts the mails given up because the reader never answered.
type State struct {
	UIDValidity uint32
	LastUID     uint32
	Items       []Item
	Answers     []Answer
	Dropped     int
}

// Store keeps the state. Update is whole: change sees the state as it is, zero before
// anything was kept, and its alterations are kept only when it returns nil.
type Store interface {
	Update(change func(*State) error) error
}

// Options bound one pass.
type Options struct {
	Mailbox         string
	MaxMessageBytes int
	MaxQueued       int
	// OnSkip, when set, is told the id of each mail passed over for good.
	OnSkip func(id string)
}

// Report counts what one pass did; Full means mail was left for want of room.
type Report struct {
	Queued  int
	Skipped int
	Full    bool
}

// Pass queues the mail that arrived since the last pass. The state is saved after each
// message, so a failure loses no work and repeats none. A mail that cannot be judged is
// passed over for good; no error or count holds anything of it. The store is not held
// while mail is fetched, so the service goes on answering meanwhile.
func Pass(ctx context.Context, box Mailbox, store Store, o Options) (Report, error) {
	var report Report
	kept, err := look(store)
	if err != nil {
		return report, err
	}
	opened, err := box.Examine(ctx, o.Mailbox)
	if err != nil {
		return report, fmt.Errorf("fetch: examine: %w", err)
	}
	if kept.UIDValidity != 0 && kept.UIDValidity != opened.UIDValidity {
		return report, ErrMailboxReplaced
	}
	uids, err := box.SearchAfter(ctx, kept.LastUID)
	if err != nil {
		return report, fmt.Errorf("fetch: search: %w", err)
	}
	for _, uid := range uids {
		// Seen first so that no mail is fetched that cannot be queued.
		now, err := look(store)
		if err != nil {
			return report, err
		}
		if len(now.Items) >= o.MaxQueued {
			report.Full = true
			return report, nil
		}
		mail, judged, err := read(ctx, box, uid, o.MaxMessageBytes)
		if err != nil {
			return report, fmt.Errorf("fetch: message: %w", err)
		}
		id := fmt.Sprintf("%d-%d", opened.UIDValidity, uid)
		taken, full := false, false
		if err := store.Update(func(state *State) error {
			// A pass that ran beside this one may have taken it already, or the last room.
			taken = state.UIDValidity == opened.UIDValidity && uid <= state.LastUID
			full = !taken && judged && len(state.Items) >= o.MaxQueued
			if taken || full {
				return nil
			}
			state.UIDValidity, state.LastUID = opened.UIDValidity, uid
			if judged {
				state.Items = append(state.Items, Item{ID: id, Mail: mail})
			}
			return nil
		}); err != nil {
			return report, fmt.Errorf("fetch: save: %w", err)
		}
		switch {
		case full:
			report.Full = true
			return report, nil
		case !taken:
			report.count(id, judged, o.OnSkip)
		}
	}
	return report, nil
}

// count adds one mail that is done with, queued or passed over, and names the latter.
func (r *Report) count(id string, judged bool, onSkip func(string)) {
	if judged {
		r.Queued++
		return
	}
	r.Skipped++
	if onSkip != nil {
		onSkip(id)
	}
}

// look returns the state as it is, changing nothing.
func look(store Store) (State, error) {
	var seen State
	if err := store.Update(func(state *State) error {
		seen = *state
		return nil
	}); err != nil {
		return State{}, fmt.Errorf("fetch: load: %w", err)
	}
	return seen, nil
}

// read fetches and judges one message; judged is false for one to pass over.
func read(ctx context.Context, box Mailbox, uid uint32, limit int) (mail sanitise.Sanitised, judged bool, err error) {
	raw, err := box.Fetch(ctx, uid, limit)
	if errors.Is(err, imapread.ErrTooLarge) || errors.Is(err, imapread.ErrGone) {
		return mail, false, nil
	}
	if err != nil {
		return mail, false, err
	}
	mail, judged = judge(raw)
	return mail, judged, nil
}

// judge parses and sanitises one message; false means it cannot be judged. Why is not
// kept: the parsers' errors are all of one consequence, the mail is passed over.
func judge(raw []byte) (sanitise.Sanitised, bool) {
	message, err := mailparse.Parse(raw)
	if err != nil {
		return sanitise.Sanitised{}, false
	}
	mail, err := sanitise.Sanitise(message)
	if err != nil {
		return sanitise.Sanitised{}, false
	}
	return mail, true
}
