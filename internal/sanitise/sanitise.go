package sanitise

import (
	"fmt"
	"sort"
	"strings"
)

// Sanitise judges one message and returns the record for the proxy, or an error and no record
// for a message it cannot judge: no usable From, a field over its hard cap, more invalid UTF-8
// than MaxInvalidUTF8, HTML nested deeper than MaxHTMLDepth, or a negative attachment size.
// It is pure: the same message gives the same record, and sanitising the Body of a record
// again (as plain text, with the other fields unchanged) changes nothing.
func Sanitise(m Message) (Sanitised, error) {
	r := newRun()
	var out Sanitised
	if err := r.envelope(m, &out); err != nil {
		return Sanitised{}, err
	}
	hdrs, err := r.allowedHeaders(m.Headers)
	if err != nil {
		return Sanitised{}, err
	}
	out.Headers = hdrs
	if out.Body, err = r.body(m); err != nil {
		return Sanitised{}, err
	}
	if out.Attachments, err = r.attachments(m.Attachments); err != nil {
		return Sanitised{}, err
	}
	out.Flags, out.TruncatedFields = r.result()
	out.Truncated = len(out.TruncatedFields) > 0
	return out, nil
}

func (r *run) envelope(m Message, out *Sanitised) error {
	var err error
	if out.From, err = r.field("from", m.From); err != nil {
		return err
	}
	if out.From == "" {
		return ErrNoFrom
	}
	if out.To, err = r.field("to", m.To); err != nil {
		return err
	}
	if out.Subject, err = r.field("subject", m.Subject); err != nil {
		return err
	}
	out.Date, err = r.field("date", m.Date)
	return err
}

// canonicalHeader is the header allow-list. Everything else is dropped, Reply-To and Cc
// included: a reply may name only the envelope sender, so the sanitiser never offers another.
func canonicalHeader(name string) (string, bool) {
	switch strings.ToLower(name) {
	case "message-id":
		return "Message-Id", true
	case "in-reply-to":
		return "In-Reply-To", true
	case "references":
		return "References", true
	case "auto-submitted":
		return "Auto-Submitted", true
	case "precedence":
		return "Precedence", true
	case "list-id":
		return "List-Id", true
	case "return-path":
		return "Return-Path", true
	case "x-spam-status":
		return "X-Spam-Status", true
	case "x-spam-score":
		return "X-Spam-Score", true
	}
	return "", false
}

// allowedHeaders keeps the allow-listed headers. Should two spellings of one header arrive,
// the lexically first spelling wins, so the result never depends on map order.
func (r *run) allowedHeaders(in map[string]string) (map[string]string, error) {
	names := make([]string, 0, len(in))
	for k := range in {
		names = append(names, k)
	}
	sort.Strings(names)
	var out map[string]string
	for _, k := range names {
		canon, ok := canonicalHeader(k)
		if !ok {
			continue
		}
		if _, dup := out[canon]; dup {
			continue
		}
		v, err := r.field("header:"+canon, in[k])
		if err != nil {
			return nil, err
		}
		if out == nil {
			out = map[string]string{}
		}
		out[canon] = v
	}
	return out, nil
}

// body picks the text/plain part, and only when it has no visible text falls back to
// converting the HTML part.
func (r *run) body(m Message) (string, error) {
	if len(m.Text) > HardBodyBytes || len(m.HTML) > HardBodyBytes {
		return "", fmt.Errorf("%w (body)", ErrTooLarge)
	}
	text, err := r.repair("body", m.Text)
	if err != nil {
		return "", err
	}
	clean := r.cleanText(text)
	if clean == "" && m.HTML != "" {
		if clean, err = r.fromHTML(m.HTML); err != nil {
			return "", err
		}
	}
	return r.cut("body", r.defangText(clean), MaxBodyBytes, tidy), nil
}

func (r *run) fromHTML(src string) (string, error) {
	src, err := r.repair("html", src)
	if err != nil {
		return "", err
	}
	r.flag(FlagHTMLOnly)
	text, err := r.htmlToText(src)
	if err != nil {
		return "", err
	}
	return r.cleanText(text), nil
}

// attachments keeps names and sizes only, at most MaxAttachments of them.
func (r *run) attachments(in []Attachment) ([]Attachment, error) {
	for _, a := range in {
		if a.Size < 0 {
			return nil, ErrBadAttachment
		}
	}
	if len(in) == 0 {
		return nil, nil
	}
	r.flag(FlagAttachment)
	if len(in) > MaxAttachments {
		r.flag(FlagOversize)
		r.trunc["attachments"] = struct{}{}
		in = in[:MaxAttachments]
	}
	out := make([]Attachment, 0, len(in))
	for _, a := range in {
		name, err := r.field("attachment-name", a.Name)
		if err != nil {
			return nil, err
		}
		out = append(out, Attachment{Name: r.cut("attachment-name", name, MaxNameBytes, trimSpace), Size: a.Size})
	}
	return out, nil
}
