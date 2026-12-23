// Package approval is the adapter's own check of a human's approval of an outbound mail (unit D,
// task D3). It accepts only a verified human message id from the bus, bound to a hash of the whole
// message as sent; an edit to any part voids it; the requester's role is checked again; and a
// verifier that cannot reach a verdict is a refusal, never a pass. It re-implements nothing of the
// human-versus-peer judgement: that is `teamchat verify`, run as an enrolled account, behind the
// Verifier seam.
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
)

// Message is the mail as it will be sent: the one canonical recipient, the subject, the body and
// every header the adapter sets.
type Message struct {
	To, Subject, Body string
	Headers           map[string]string
}

// Hash is the message's hash: SHA-256 over its fields, each preceded by its length so that no
// two different messages join to the same bytes, the headers in key order.
func (m Message) Hash() string {
	h := sha256.New()
	put := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	put(m.To)
	put(m.Subject)
	put(m.Body)
	for _, k := range slices.Sorted(maps.Keys(m.Headers)) {
		put(k)
		put(m.Headers[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Verdict is what the verifier says of one bus event: its kind as the homeserver confirms it
// (human, peer, notice, ...), its sender, and the message hash the event's text names.
type Verdict struct {
	Kind, Sender, Hash string
}

// Verifier is the `teamchat verify` seam: one method, a verdict for an event id, or an error when
// it could not reach one.
type Verifier interface {
	Verify(ctx context.Context, eventID string) (Verdict, error)
}

// Roster is what the check asks of the team's records: the current coordinator.
type Roster interface {
	Coordinator() string
}

// Check is nil only when eventID is a verified human's approval of exactly m, for a request made
// by requester, who is still the current coordinator. The role is checked first, so a demoted
// requester's approval is refused before the verifier is asked anything.
func Check(ctx context.Context, v Verifier, r Roster, requester string, m Message, eventID string) error {
	if eventID == "" {
		return errors.New("approval: no approval event is named")
	}
	if current := r.Coordinator(); current == "" || current != requester {
		return errors.New("approval: the requester is not the current coordinator")
	}
	got, err := v.Verify(ctx, eventID)
	if err != nil {
		return fmt.Errorf("approval: the verifier reached no verdict, so there is no approval: %w", err)
	}
	if got.Kind != "human" || got.Sender == "" {
		return fmt.Errorf("approval: the event is %q from %q, not a verified human's", got.Kind, got.Sender)
	}
	if got.Hash == "" || got.Hash != m.Hash() {
		return errors.New("approval: the approval is of another message than the one to be sent")
	}
	return nil
}
