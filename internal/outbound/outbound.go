// Package outbound joins the sender's checks into one decision per send request (unit D, task
// D6): the request's origin, the recipient's canonical form, the patterns, the scrub and the
// approval, in that order. It decides; it sends nothing.
package outbound

import (
	"context"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/address"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/approval"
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
	// StatusNeedsApproval is a request that waits for a verified human's approval of Message.
	StatusNeedsApproval
	// StatusSend is a request cleared to send: Message is exactly what is sent.
	StatusSend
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
	}
	return "unknown"
}

// The reason codes of a refusal: a closed set, never free text.
const (
	ReasonRequest   = "request"
	ReasonRecipient = "recipient"
	ReasonExcluded  = "excluded"
	ReasonScrub     = "scrub"
	ReasonApproval  = "approval"
)

// Result is what the sender posts to mail-out: the status, the request id, the canonical
// recipient (empty until one is known) and a reason code. Message is the mail the decision is
// about, set once a recipient is canonical, and is what an approval is bound to.
type Result struct {
	Status    Status
	RequestID string
	Recipient string
	Reason    string
	Message   approval.Message
}

// Decider holds what a decision reads. Patterns is a function so the list in force at the
// moment of the decision is the one used, never one read before an approval.
type Decider struct {
	Roster   request.Roster
	Patterns func() patterns.Set
	Scrub    *scrub.Scrubber
	Verifier approval.Verifier
}

// autoSubmitted is the header every mail the adapter sends carries.
const autoSubmitted = "auto-generated"

// Decide is the decision for one bus message. approvalEvent is the id of a human's message in
// mail-out the caller offers as the approval of this request, or empty for none.
func (d *Decider) Decide(ctx context.Context, requestID string, m request.Message, approvalEvent string) Result {
	res := Result{RequestID: requestID}
	req, verdict := request.Read(d.Roster, m)
	switch verdict {
	case request.IsRequest:
	case request.Refused:
		return refuse(res, ReasonRequest)
	default:
		res.Status = StatusIgnored
		return res
	}
	to, err := address.Canonical([]string{req.To})
	if err != nil {
		return refuse(res, ReasonRecipient)
	}
	res.Recipient = to
	res.Message = approval.Message{
		To: to, Subject: req.Subject, Body: req.Body,
		Headers: map[string]string{"Auto-Submitted": autoSubmitted},
	}
	decision := d.Patterns().Decide(to)
	if decision == patterns.Refuse {
		return refuse(res, ReasonExcluded)
	}
	if err := d.Scrub.Check(scrub.Draft{Subject: req.Subject, Body: req.Body}); err != nil {
		return refuse(res, ReasonScrub)
	}
	if decision == patterns.SendWithoutHuman {
		res.Status = StatusSend
		return res
	}
	if approvalEvent == "" {
		res.Status = StatusNeedsApproval
		return res
	}
	if err := approval.Check(ctx, d.Verifier, d.Roster, m.Sender, res.Message, approvalEvent); err != nil {
		return refuse(res, ReasonApproval)
	}
	res.Status = StatusSend
	return res
}

func refuse(res Result, reason string) Result {
	res.Status, res.Reason = StatusRefused, reason
	return res
}
