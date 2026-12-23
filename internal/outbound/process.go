package outbound

import (
	"context"
	"fmt"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/approval"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/request"
)

// Sender is the submission seam (unit D, task D7): it sends one cleared message through the
// operator's submission service. The real implementation reaches the service with a credential
// from the host's secret route, never in argv or on the bus; here it is only the interface the
// decision is joined to, so the decision is tested with a fake.
type Sender interface {
	Send(ctx context.Context, m approval.Message) error
}

// ReasonOff is the reason of a message left unread because the sender's switch is off, and
// ReasonSubmission the reason of a cleared message the submission service did not take.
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
// read, decided or sent, and the result says so; with it on the message is decided and, only when
// it is cleared, sent once. A submission that fails is a refusal with ReasonSubmission and the
// error, never a result that looks sent.
func (d *Decider) Process(ctx context.Context, enabled bool, s Sender, in Inbound) (Result, error) {
	if !enabled {
		return Result{Status: StatusIgnored, RequestID: in.RequestID, Reason: ReasonOff}, nil
	}
	res := d.Decide(ctx, in.RequestID, in.Msg, in.ApprovalEvent)
	if res.Status != StatusSend {
		return res, nil
	}
	if err := s.Send(ctx, res.Message); err != nil {
		return refuse(res, ReasonSubmission), fmt.Errorf("outbound: the submission service did not take request %s: %w", in.RequestID, err)
	}
	return res, nil
}
