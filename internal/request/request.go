// Package request is the origin check and the strict parse of a send request (unit D, task D4).
// The sender acts only on a request from the roster's current coordinator in mail-out; a human's
// message there is an approval candidate and never a request; everything else is ignored. The
// body is parsed strictly: unknown and duplicate keys refused, the size bound checked before any
// parsing.
package request

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/textcheck"
)

// MaxBytes is the largest request body read at all, checked before parsing.
const MaxBytes = 256 * 1024

// MailOutRoom is the room a request is read in.
const MailOutRoom = "mail-out"

// Message is one bus message as the sender reads it: who sent it, in which room, its text, and when
// the homeserver received it, which is fixed for the event however often it is read.
type Message struct {
	Sender string
	Room   string
	Body   string
	At     time.Time
}

// Roster is what the origin check asks of the team's records: the current coordinator, which
// after a failover is the stand-in, and whether an id is a declared human.
type Roster interface {
	Coordinator() string
	IsHuman(id string) bool
}

// Verdict is what the sender does with a message.
type Verdict int

const (
	// Ignored is a message the sender takes no notice of: not in mail-out, or from a seat that
	// is not the current coordinator.
	Ignored Verdict = iota + 1
	// IsRequest is a well-formed request from the current coordinator.
	IsRequest
	// ApprovalCandidate is a human's message in mail-out: it may be an approval, never a request.
	ApprovalCandidate
	// Refused is the current coordinator's message that is no well-formed request.
	Refused
)

func (v Verdict) String() string {
	switch v {
	case Ignored:
		return "ignored"
	case IsRequest:
		return "request"
	case ApprovalCandidate:
		return "approval-candidate"
	case Refused:
		return "refused"
	}
	return fmt.Sprintf("verdict(%d)", int(v))
}

// Request is a send request: the channel it names, the one recipient as the coordinator wrote it
// (it is canonicalised by internal/address, not here), the subject and the body.
type Request struct {
	Channel, To, Subject, Body string
}

// Read judges msg against the roster. Only a message in mail-out is looked at. The current
// coordinator's message is parsed as a request (IsRequest, or Refused when it is malformed); a
// declared human's is an approval candidate; every other sender's, the old coordinator's after a
// failover included, is ignored. A team with no coordinator acts on nothing.
func Read(r Roster, m Message) (Request, Verdict) {
	if m.Room != MailOutRoom {
		return Request{}, Ignored
	}
	if coordinator := r.Coordinator(); coordinator != "" && m.Sender == coordinator {
		req, err := parse(m.Body)
		if err != nil {
			return Request{}, Refused
		}
		return req, IsRequest
	}
	if m.Sender != "" && r.IsHuman(m.Sender) {
		return Request{}, ApprovalCandidate
	}
	return Request{}, Ignored
}

func parse(body string) (Request, error) {
	if len(body) > MaxBytes {
		return Request{}, errors.New("the request is larger than the bound")
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(body)))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return Request{}, errors.New("the request is not a JSON object")
	}
	var version int
	var req Request
	fields := map[string]any{
		"v": &version, "channel": &req.Channel, "to": &req.To, "subject": &req.Subject, "body": &req.Body,
	}
	if err := decodeFields(dec, fields); err != nil {
		return Request{}, err
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return Request{}, errors.New("the request object is not closed")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Request{}, errors.New("the request has data after its object")
	}
	if version != 1 {
		return Request{}, fmt.Errorf("the request is version %d, not 1", version)
	}
	return check(req)
}

// decodeFields reads the members of the object dec is in, each of fields exactly once and nothing
// else, into the pointers fields holds. A field read is taken out of fields.
func decodeFields(dec *json.Decoder, fields map[string]any) error {
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("the request does not parse: %w", err)
		}
		key, isString := keyTok.(string)
		if !isString {
			return errors.New("the request object has a key that is no string")
		}
		dst, wanted := fields[key]
		if !wanted {
			return fmt.Errorf("the request holds %q twice, or it is an unknown key", key)
		}
		delete(fields, key)
		if err := dec.Decode(dst); err != nil {
			return fmt.Errorf("the request's %q is the wrong type: %w", key, err)
		}
	}
	if len(fields) > 0 {
		return fmt.Errorf("the request lacks %d of its fields", len(fields))
	}
	return nil
}

// check is req when every field may go into a mail.
func check(req Request) (Request, error) {
	if req.Channel == "" || req.To == "" || req.Subject == "" || req.Body == "" {
		return Request{}, errors.New("the request has an empty field")
	}
	// Each of these becomes, or chooses, a header value: a CR or LF in one would write a header of
	// its own, past every recipient rule.
	if textcheck.HasHidden(req.Channel) || textcheck.HasHidden(req.To) || textcheck.HasHidden(req.Subject) {
		return Request{}, errors.New("the request's channel, recipient or subject holds a control or hidden character")
	}
	// A mail client decodes an encoded word, and the approver reads it undecoded.
	if strings.Contains(req.Subject, "=?") {
		return Request{}, errors.New("the request's subject holds an encoded word")
	}
	// A human approves what a screen shows, so the body holds nothing a screen does not show. Lines
	// end in LF alone; the submission writes the line ends the mail needs.
	if textcheck.HasHidden(strings.NewReplacer("\n", "", "\t", "").Replace(req.Body)) {
		return Request{}, errors.New("the request's body holds a control or hidden character")
	}
	return req, nil
}
