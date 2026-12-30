package outbound

import (
	"context"
	"errors"
	"fmt"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/approval"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/ledger"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/request"
)

// Sender is the submission seam (unit D, task D7): it sends one cleared message through the
// operator's submission service, to m.To alone, and refuses a header value it cannot encode. An
// error means the outcome is not known. The real implementation reaches the service with a
// credential from the host's secret route, never in argv or on the bus; here it is only the
// interface the decision is joined to, so the decision is tested with a fake.
type Sender interface {
	Send(ctx context.Context, m approval.Message) error
}

// ReasonOff is the reason of a message left unread because the sender's switch is off, and
// ReasonSubmission the reason of a cleared message whose submission ended in an error.
const (
	ReasonOff        = "off"
	ReasonSubmission = "submission"
)

// Inbound is one bus message the sender is handed: the request's event id, the message, and the id
// of a human's message offered as the approval of it, or empty.
type Inbound struct {
	RequestID     string
	Msg           request.Message
	ApprovalEvent string
}

// Process is the sender's whole step for one message (task D8): with the switch off nothing is
// read, decided or sent, and the result says so. With it on the message is decided and, only when
// it is cleared, the attempt is recorded in the ledger, which uses the approval up, and then sent
// once. A submission that ends in an error is StatusOutcomeUnknown with the error, never a result
// that looks sent or looks unsent. StatusSend with an error is a mail that was sent and whose
// outcome could not be recorded.
func (d *Decider) Process(ctx context.Context, enabled bool, s Sender, in Inbound) (Result, error) {
	if !enabled {
		return Result{Status: StatusIgnored, RequestID: in.RequestID, Reason: ReasonOff}, nil
	}
	res := d.Decide(ctx, in.RequestID, in.Msg, in.ApprovalEvent)
	if res.Status != StatusSend {
		return res, res.fault
	}
	err := d.Ledger.Begin(ledger.Attempt{
		RequestID: in.RequestID, ApprovalID: res.grant.EventID, ApprovedAt: res.grant.At,
		Hash: res.DraftHash, At: d.Now(), Drift: approval.MaxClockDrift, AutoPerDay: res.autoPerDay, Caps: res.caps,
	})
	switch {
	case errors.Is(err, ledger.ErrSent):
		return refuse(res, ReasonAlreadySent), nil
	case errors.Is(err, ledger.ErrApprovalUsed), errors.Is(err, ledger.ErrNeedsNewApproval), errors.Is(err, ledger.ErrDayLimit):
		return refuse(res, ReasonApproval), nil
	case err != nil:
		return refuse(res, ReasonLedger), fmt.Errorf("outbound: request %s was not sent: %w", in.RequestID, err)
	}
	if err := s.Send(ctx, res.Message); err != nil {
		res.Status, res.Reason = StatusOutcomeUnknown, ReasonSubmission
		unknown := fmt.Errorf("outbound: the submission of request %s ended with no known outcome: %w", in.RequestID, err)
		return res, errors.Join(unknown, d.Ledger.Ended(in.RequestID, d.Now()))
	}
	if err := d.Ledger.Sent(in.RequestID); err != nil {
		return res, fmt.Errorf("outbound: request %s was sent and its outcome was not recorded: %w", in.RequestID, err)
	}
	return res, nil
}
