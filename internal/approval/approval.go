// Package approval is the adapter's own check of a human's approval of an outbound mail (unit D,
// task D3). It accepts only a verified human message id from the bus, bound to a hash of the draft:
// the request, the sending mailbox and the whole message as sent. A change to any part voids it; it
// expires; the requester's role is checked again; and a verifier that cannot reach a verdict is a
// refusal, never a pass. That an approval is used once is internal/ledger's to keep. The package
// re-implements nothing of the human-versus-peer judgement: that is `teamchat verify`, run as an
// enrolled account, behind the Verifier seam.
package approval

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

// MaxClockDrift is how far ahead of the adapter's clock an approval's time may be: the time is the
// homeserver's.
const MaxClockDrift = 2 * time.Minute

// Message is the mail as it will be sent: the sending mailbox, the one canonical recipient, the
// subject, the body and every other header the adapter sets.
type Message struct {
	From, To, Subject, Body string
	Headers                 map[string]string
}

// Draft is what a human approves: one message, for one request.
type Draft struct {
	RequestID string
	Message   Message
}

// Hash is the draft's hash: SHA-256 over its fields, each preceded by its length so that no two
// different drafts join to the same bytes, the headers in key order.
func (d Draft) Hash() string {
	h := sha256.New()
	put := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	m := d.Message
	for _, s := range []string{d.RequestID, m.From, m.To, m.Subject, m.Body} {
		put(s)
	}
	for _, k := range slices.Sorted(maps.Keys(m.Headers)) {
		put(k)
		put(m.Headers[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Verdict is what the verifier says of one bus event: its kind as the homeserver confirms it
// (human, peer, notice, ...), its sender, its whole text, and when the homeserver received it.
type Verdict struct {
	Kind, Sender, Text string
	At                 time.Time
}

// Words is the one text that approves the draft with this hash. A human's message approves only
// when it is exactly these words: free text is never read as yes or no.
func Words(hash string) string { return "approve " + hash }

// Verifier is the `teamchat verify` seam: one method, a verdict for an event id in mail-out and
// in no other room, or an error when it could not reach one.
type Verifier interface {
	Verify(ctx context.Context, eventID string) (Verdict, error)
}

// Roster is what the check asks of the team's records: the current coordinator.
type Roster interface {
	Coordinator() string
}

// Grant is an approval that passed: the event, and when it was given.
type Grant struct {
	EventID string
	At      time.Time
}

// Checker checks approvals. Every field is needed; TTL is how long an approval holds.
type Checker struct {
	Verifier Verifier
	Roster   Roster
	TTL      time.Duration
	Now      func() time.Time
}

// Check gives a grant only when eventID is a verified human's unexpired approval of exactly d, for a
// request made by requester, who is still the current coordinator. The role is checked first, so a
// demoted requester's approval is refused before the verifier is asked anything.
func (c Checker) Check(ctx context.Context, requester string, d Draft, eventID string) (Grant, error) {
	if c.Verifier == nil || c.Roster == nil || c.Now == nil || c.TTL <= 0 {
		return Grant{}, errors.New("approval: the check lacks a verifier, a roster, a clock or an expiry")
	}
	if eventID == "" {
		return Grant{}, errors.New("approval: no approval event is named")
	}
	if current := c.Roster.Coordinator(); current == "" || current != requester {
		return Grant{}, errors.New("approval: the requester is not the current coordinator")
	}
	got, err := c.Verifier.Verify(ctx, eventID)
	if err != nil {
		return Grant{}, fmt.Errorf("approval: the verifier reached no verdict, so there is no approval: %w", err)
	}
	if got.Kind != "human" || got.Sender == "" {
		return Grant{}, fmt.Errorf("approval: the event is %q from %q, not a verified human's", got.Kind, got.Sender)
	}
	if got.Text != Words(d.Hash()) {
		return Grant{}, errors.New("approval: the message does not approve the draft that is to be sent")
	}
	if err := c.fresh(got.At); err != nil {
		return Grant{}, err
	}
	return Grant{EventID: eventID, At: got.At}, nil
}

func (c Checker) fresh(at time.Time) error {
	if at.IsZero() {
		return errors.New("approval: the approval has no time, so its expiry cannot be judged")
	}
	age := c.Now().Sub(at)
	if age > c.TTL {
		return errors.New("approval: the approval has expired")
	}
	if age < -MaxClockDrift {
		return errors.New("approval: the approval's time is ahead of the clock")
	}
	return nil
}
