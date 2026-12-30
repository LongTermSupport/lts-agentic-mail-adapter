package request

import (
	"strings"
	"testing"
)

// Unit D, task D4: the sender acts only on a request from the roster's current coordinator in
// mail-out. A seat's direct message is ignored, a human's message there is an approval candidate
// and never a request, and the body is parsed strictly, as the inbound parse is.

const (
	coordinator = "@coord.1+desk.podman:team.example"
	standIn     = "@coord.2+desk.podman:team.example"
	worker      = "@work.3+desk.podman:team.example"
	human       = "@alice:team.example"
	goodBody    = `{"v":1,"channel":"main","to":"bob@example.org","subject":"Hello","body":"Text of the mail."}`
)

func msg(sender, body string) Message {
	return Message{Sender: sender, Room: "mail-out", Body: body}
}

type roster struct {
	coordinator string
	humans      []string
}

func (r roster) Coordinator() string { return r.coordinator }
func (r roster) IsHuman(id string) bool {
	for _, h := range r.humans {
		if h == id {
			return true
		}
	}
	return false
}

func TestARequestFromTheCurrentCoordinatorIsRead(t *testing.T) {
	r := roster{coordinator: coordinator, humans: []string{human}}
	req, verdict := Read(r, msg(coordinator, goodBody))
	if verdict != IsRequest {
		t.Fatalf("verdict %v, want IsRequest", verdict)
	}
	if req.Channel != "main" || req.To != "bob@example.org" || req.Subject != "Hello" || req.Body != "Text of the mail." {
		t.Errorf("request %+v", req)
	}
}

func TestAStandInIsAcceptedAfterAFailoverAndTheOldCoordinatorIsNot(t *testing.T) {
	after := roster{coordinator: standIn}
	if _, v := Read(after, msg(standIn, goodBody)); v != IsRequest {
		t.Errorf("the stand-in decided %v, want IsRequest", v)
	}
	if _, v := Read(after, msg(coordinator, goodBody)); v != Ignored {
		t.Errorf("the old coordinator decided %v, want Ignored", v)
	}
}

func TestASeatsMessageIsIgnoredWhateverItSays(t *testing.T) {
	r := roster{coordinator: coordinator}
	if _, v := Read(r, msg(worker, goodBody)); v != Ignored {
		t.Errorf("a worker's well-formed request decided %v, want Ignored", v)
	}
	if _, v := Read(r, Message{Sender: worker, Room: "direct", Body: goodBody}); v != Ignored {
		t.Errorf("a direct message decided %v, want Ignored", v)
	}
}

func TestAHumansMessageInMailOutIsAnApprovalCandidateNeverARequest(t *testing.T) {
	r := roster{coordinator: coordinator, humans: []string{human}}
	if _, v := Read(r, msg(human, goodBody)); v != ApprovalCandidate {
		t.Errorf("a human's request-shaped message decided %v, want ApprovalCandidate", v)
	}
	if _, v := Read(r, msg(human, "approved")); v != ApprovalCandidate {
		t.Errorf("a human's message decided %v, want ApprovalCandidate", v)
	}
}

func TestAMessageOutsideMailOutIsNeverARequest(t *testing.T) {
	r := roster{coordinator: coordinator}
	if _, v := Read(r, Message{Sender: coordinator, Room: "main", Body: goodBody}); v != Ignored {
		t.Errorf("the coordinator in main decided %v, want Ignored", v)
	}
}

func TestANoCoordinatorTeamActsOnNothing(t *testing.T) {
	r := roster{}
	if _, v := Read(r, msg("", goodBody)); v != Ignored {
		t.Errorf("an empty sender with no coordinator decided %v, want Ignored", v)
	}
}

func TestACoordinatorsMalformedRequestIsRefusedByName(t *testing.T) {
	r := roster{coordinator: coordinator}
	for name, body := range map[string]string{
		"not json":           "send this please",
		"an unknown key":     `{"v":1,"channel":"main","to":"a@b.example","subject":"s","body":"b","cc":"x@y.example"}`,
		"a duplicate key":    `{"v":1,"channel":"main","to":"a@b.example","to":"c@d.example","subject":"s","body":"b"}`,
		"no recipient":       `{"v":1,"channel":"main","subject":"s","body":"b"}`,
		"no subject":         `{"v":1,"channel":"main","to":"a@b.example","body":"b"}`,
		"no body":            `{"v":1,"channel":"main","to":"a@b.example","subject":"s"}`,
		"no channel":         `{"v":1,"to":"a@b.example","subject":"s","body":"b"}`,
		"a wrong version":    `{"v":2,"channel":"main","to":"a@b.example","subject":"s","body":"b"}`,
		"a non-string field": `{"v":1,"channel":"main","to":["a@b.example"],"subject":"s","body":"b"}`,
		"trailing data":      goodBody + ` {"v":1}`,
		"an empty object":    `{}`,
		"too large":          `{"v":1,"channel":"main","to":"a@b.example","subject":"s","body":"` + strings.Repeat("x", MaxBytes) + `"}`,
	} {
		req, v := Read(r, msg(coordinator, body))
		if v != Refused {
			t.Errorf("%s: decided %v, want Refused (request %+v)", name, v, req)
		}
	}
}

func TestAHeaderValueWithAControlOrHiddenCharacterIsRefused(t *testing.T) {
	r := roster{coordinator: coordinator}
	for name, hidden := range map[string]string{
		"crlf and a bcc":       `\r\nBcc: x@example.invalid`,
		"a bare cr":            `\r`,
		"a bare lf":            `\n`,
		"a nul":                `\u0000`,
		"a tab":                `\t`,
		"a delete":             `\u007f`,
		"a next line":          `\u0085`,
		"a line separator":     `\u2028`,
		"a zero width space":   `\u200b`,
		"a right-to-left mark": `\u202e`,
		"a no-break space":     `\u00a0`,
		"a tag character":      `\udb40\udc41`,
		"a lone surrogate":     `\ud800`,
		"a variation selector": `\ufe0f`,
	} {
		for field, body := range map[string]string{
			"subject": `{"v":1,"channel":"main","to":"a@b.example","subject":"Hello` + hidden + `","body":"b"}`,
			"to":      `{"v":1,"channel":"main","to":"a@b.example` + hidden + `","subject":"s","body":"b"}`,
			"channel": `{"v":1,"channel":"main` + hidden + `","to":"a@b.example","subject":"s","body":"b"}`,
		} {
			if req, v := Read(r, msg(coordinator, body)); v != Refused {
				t.Errorf("%s in the %s: decided %v, want Refused (request %+v)", name, field, v, req)
			}
		}
	}
}

func TestABodyWithAHiddenCharacterIsRefusedAndLinesAndTabsAreKept(t *testing.T) {
	r := roster{coordinator: coordinator}
	read := func(text string) (Request, Verdict) {
		return Read(r, msg(coordinator, `{"v":1,"channel":"main","to":"a@b.example","subject":"s","body":"`+text+`"}`))
	}
	for name, hidden := range map[string]string{
		"a carriage return":        `\r\n`,
		"a nul":                    `\u0000`,
		"an escape":                `\u001b`,
		"a zero width space":       `\u200b`,
		"a right-to-left override": `\u202e`,
		"a tag character":          `\udb40\udc41`,
		"a line separator":         `\u2028`,
	} {
		if _, v := read("one" + hidden + "two"); v != Refused {
			t.Errorf("%s in the body: decided %v, want Refused", name, v)
		}
	}
	if req, v := read(`one\n\n\ttwo`); v != IsRequest || req.Body != "one\n\n\ttwo" {
		t.Errorf("lines and a tab: decided %v, body %q", v, req.Body)
	}
}

// A mail client decodes an encoded word, so the human would approve other words than are read.
func TestASubjectWithAnEncodedWordIsRefused(t *testing.T) {
	r := roster{coordinator: coordinator}
	body := `{"v":1,"channel":"main","to":"a@b.example","subject":"Re: =?utf-8?B?aGk=?=","body":"b"}`
	if req, v := Read(r, msg(coordinator, body)); v != Refused {
		t.Errorf("decided %v, want Refused (request %+v)", v, req)
	}
}

func TestAPlainNonASCIISubjectIsRead(t *testing.T) {
	r := roster{coordinator: coordinator}
	req, v := Read(r, msg(coordinator, `{"v":1,"channel":"main","to":"a@b.example","subject":"Grüße, 你好","body":"b"}`))
	if v != IsRequest || req.Subject != "Grüße, 你好" {
		t.Errorf("decided %v, subject %q", v, req.Subject)
	}
}

func TestTheSizeBoundIsCheckedBeforeParsing(t *testing.T) {
	r := roster{coordinator: coordinator}
	huge := strings.Repeat("{", MaxBytes+1)
	if _, v := Read(r, msg(coordinator, huge)); v != Refused {
		t.Errorf("an oversized body decided %v, want Refused", v)
	}
}

func TestAVerdictHasAReadableName(t *testing.T) {
	for v, want := range map[Verdict]string{IsRequest: "request", ApprovalCandidate: "approval-candidate", Ignored: "ignored", Refused: "refused"} {
		if v.String() != want {
			t.Errorf("%d is %q, want %q", int(v), v.String(), want)
		}
	}
}
