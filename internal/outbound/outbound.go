// Package outbound joins the sender's checks into one decision per send request (unit D, task
// D6): the request's origin, the recipient's canonical form, the patterns, the scrub, what the
// ledger knows of the request and the approval, in that order. Process carries a cleared decision
// out, once.
package outbound

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/address"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/approval"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/ledger"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/patterns"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/request"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/scrub"
)

// Status is the closed outcome of one decision.
type Status int

const (
	// StatusIgnored is a message the sender takes no notice of.
	StatusIgnored Status = iota + 1
	// StatusRefused is a request the sender will not send, with a reason code.
	StatusRefused
	// StatusNeedsApproval is a request that waits for a verified human's approval of the draft
	// DraftHash names.
	StatusNeedsApproval
	// StatusSend is a request cleared to send: Message is exactly what is sent.
	StatusSend
	// StatusOutcomeUnknown is a request handed to the submission service with no word that it was
	// taken: the mail may have gone. Only a new approval sends it again.
	StatusOutcomeUnknown
)

func (s Status) String() string {
	switch s {
	case StatusIgnored:
		return "ignored"
	case StatusRefused:
		return "refused"
	case StatusNeedsApproval:
		return "needs-approval"
	case StatusSend:
		return "send"
	case StatusOutcomeUnknown:
		return "outcome-unknown"
	}
	return "unknown"
}

// The reason codes of a refusal: a closed set, never free text.
const (
	ReasonRequest     = "request"
	ReasonRecipient   = "recipient"
	ReasonExcluded    = "excluded"
	ReasonScrub       = "scrub"
	ReasonApproval    = "approval"
	ReasonAlreadySent = "already-sent"
	ReasonLedger      = "ledger"
	ReasonConfig      = "config"
)

// Result is what the sender posts to mail-out: the status, the request id, the canonical
// recipient (empty until one is known) and a reason code. Message is the mail the decision is
// about, set once a recipient is canonical, and DraftHash is the hash an approval of it names.
type Result struct {
	Status    Status
	RequestID string
	Recipient string
	Reason    string
	Message   approval.Message
	DraftHash string

	grant      approval.Grant // the approval a cleared request rests on, empty when it needed none
	autoPerDay int            // the day's limit of sends without a human
	caps       []ledger.Cap   // and each matching pattern's
	fault      error          // why the ledger could not answer
}

// Decider holds what a decision reads; a decider that lacks a part refuses. Policy is a function
// so the one in force at the moment of the decision is used, never one read before an approval.
type Decider struct {
	Roster      request.Roster
	Policy      func() Policy
	Scrub       *scrub.Scrubber
	Verifier    approval.Verifier
	Ledger      *ledger.Ledger
	ApprovalTTL time.Duration
	Now         func() time.Time
}

// autoSubmitted is the header every mail the adapter sends carries.
const autoSubmitted = "auto-generated"

// Decide is the decision for one bus message. approvalEvent is the id of a human's message in
// mail-out the caller offers as the approval of this request, or empty for none. It records
// nothing: only Process uses an approval up.
func (d *Decider) Decide(ctx context.Context, requestID string, m request.Message, approvalEvent string) Result {
	res := Result{RequestID: requestID}
	if d.Roster == nil || d.Scrub == nil {
		return refuse(res, ReasonConfig)
	}
	req, verdict := request.Read(d.Roster, m)
	switch verdict {
	case request.Ignored, request.ApprovalCandidate:
		res.Status = StatusIgnored
		return res
	case request.Refused:
		return refuse(res, ReasonRequest)
	case request.IsRequest:
	}
	if requestID == "" || m.At.IsZero() {
		return refuse(res, ReasonRequest)
	}
	if d.Policy == nil || d.Ledger == nil || d.Now == nil {
		return refuse(res, ReasonConfig)
	}
	policy := d.Policy()
	if policy.mailbox == "" {
		return refuse(res, ReasonConfig)
	}
	if req.Channel != policy.channel {
		return refuse(res, ReasonRequest)
	}
	to, err := address.Canonical([]string{req.To})
	if err != nil {
		return refuse(res, ReasonRecipient)
	}
	res.Recipient = to
	res.Message = compose(policy.mailbox, to, req, requestID, m.At)
	draft := approval.Draft{RequestID: requestID, Message: res.Message}
	res.DraftHash = draft.Hash()

	decision := policy.set.Decide(to)
	if decision == patterns.Refuse {
		return refuse(res, ReasonExcluded)
	}
	if err := d.Scrub.Check(scrub.Draft{To: to, Subject: req.Subject, Body: req.Body}); err != nil {
		return refuse(res, ReasonScrub)
	}
	state, err := d.Ledger.State(requestID)
	if err != nil {
		res.fault = err
		return refuse(res, ReasonLedger)
	}
	if state == ledger.StateSent {
		return refuse(res, ReasonAlreadySent)
	}
	if decision == patterns.SendWithoutHuman && state == ledger.StateNew {
		if cleared, done := d.withoutHuman(res, policy.autoPerDay, policy.set.Caps(to)); done {
			return cleared
		}
	}
	if approvalEvent == "" {
		res.Status = StatusNeedsApproval
		return res
	}
	checker := approval.Checker{Verifier: d.Verifier, Roster: d.Roster, TTL: d.ApprovalTTL, Now: d.Now}
	res.grant, err = checker.Check(ctx, m.Sender, draft, approvalEvent)
	if err != nil {
		return refuse(res, ReasonApproval)
	}
	res.Status = StatusSend
	return res
}

// withoutHuman decides a request its recipient's rule lets through unapproved. Past a limit of
// the day, the mailbox's or a matching pattern's, it decides nothing, and a human approves as for
// any other recipient.
func (d *Decider) withoutHuman(res Result, limit int, patternCaps []patterns.Cap) (Result, bool) {
	caps := make([]ledger.Cap, 0, len(patternCaps))
	for _, c := range patternCaps {
		caps = append(caps, ledger.Cap(c))
	}
	// A mailbox with no limit of its own sends nothing unapproved.
	if limit <= 0 {
		return res, false
	}
	full, err := d.Ledger.Full(ledger.Attempt{At: d.Now(), AutoPerDay: limit, Caps: caps})
	switch {
	case err != nil:
		res.fault = err
		return refuse(res, ReasonLedger), true
	case full:
		return res, false
	}
	res.Status, res.autoPerDay, res.caps = StatusSend, limit, caps
	return res, true
}

// compose is the whole mail as sent. Every value comes from the policy, the request or its event,
// so the draft a human is shown and the mail sent after the approval are the same bytes: Date is
// when the request was posted, and Message-Id is made of the request's id.
func compose(mailbox, to string, req request.Request, requestID string, at time.Time) approval.Message {
	_, domain, _ := strings.Cut(mailbox, "@")
	id := sha256.Sum256([]byte(requestID))
	return approval.Message{
		From: mailbox, To: to, Subject: req.Subject, Body: req.Body,
		Headers: map[string]string{
			"Auto-Submitted": autoSubmitted,
			"Date":           at.UTC().Format(time.RFC1123Z),
			"Message-Id":     "<" + hex.EncodeToString(id[:]) + "@" + domain + ">",
		},
	}
}

func refuse(res Result, reason string) Result {
	res.Status, res.Reason = StatusRefused, reason
	return res
}
