// Package mailparse turns the bytes of one fetched message into the sanitiser's input.
// The bytes are a stranger's: parts and nesting are bounded (the caller bounds the size),
// and no error carries any of the message's text.
package mailparse

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/sanitise"
)

const (
	// maxDepth is the deepest nesting of multiparts read.
	maxDepth = 8
	// maxParts is the most parts read in one message.
	maxParts = 64
)

// Errors returned by this package; match with errors.Is.
var (
	ErrMalformed  = errors.New("mailparse: the message is malformed")
	ErrEncoding   = errors.New("mailparse: a transfer encoding cannot be decoded")
	ErrCharset    = errors.New("mailparse: a character set is not supported")
	ErrTooComplex = errors.New("mailparse: too many parts or too deep")
)

// singleHeaders may appear once: with two, which one a reader sees is the sender's trick.
var singleHeaders = []string{"From", "To", "Subject", "Date", "Content-Type", "Content-Transfer-Encoding"}

// Parse reads one whole message.
func Parse(raw []byte) (sanitise.Message, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return sanitise.Message{}, ErrMalformed
	}
	for _, name := range singleHeaders {
		if len(msg.Header[name]) > 1 {
			return sanitise.Message{}, ErrMalformed
		}
	}
	p := &parser{}
	if err := p.envelope(msg.Header); err != nil {
		return sanitise.Message{}, err
	}
	if err := p.part(textproto.MIMEHeader(msg.Header), msg.Body, 0); err != nil {
		return sanitise.Message{}, err
	}
	p.out.Text, p.out.HTML = p.text.String(), p.html.String()
	return p.out, nil
}

type parser struct {
	out        sanitise.Message
	text, html strings.Builder
	parts      int
}

// envelope decodes the four fields the sanitiser reads by name. The other headers pass as
// they are, so a stray encoding in one of them does not refuse the message.
func (p *parser) envelope(h mail.Header) error {
	p.out.Headers = map[string]string{}
	for name := range h {
		if !verdict(name) {
			p.out.Headers[name] = h.Get(name)
		}
	}
	decoder := &mime.WordDecoder{CharsetReader: charsetReader}
	for name, field := range map[string]*string{
		"From": &p.out.From, "To": &p.out.To, "Subject": &p.out.Subject, "Date": &p.out.Date,
	} {
		value, err := decodeWords(decoder, h.Get(name))
		if err != nil {
			return err
		}
		*field = value
	}
	return nil
}

// verdict reports a header in which a mail server says what it thinks of the message. No
// verdict header is used yet, so none is passed on. When verdicts come to be used, a header
// section with a bare CR or LF must have none.
func verdict(name string) bool {
	lower := strings.ToLower(name)
	return lower == "authentication-results" || strings.HasPrefix(lower, "x-spam")
}

func decodeWords(decoder *mime.WordDecoder, value string) (string, error) {
	decoded, err := decoder.DecodeHeader(value)
	if errors.Is(err, ErrCharset) {
		return "", ErrCharset
	}
	if err != nil {
		return "", ErrMalformed
	}
	return decoded, nil
}

// part reads one entity, descending into multiparts.
func (p *parser) part(h textproto.MIMEHeader, body io.Reader, depth int) error {
	p.parts++
	// The message itself is not one of its parts.
	if p.parts > maxParts+1 || depth > maxDepth {
		return ErrTooComplex
	}
	kind, params := "text/plain", map[string]string{}
	if declared := h.Get("Content-Type"); declared != "" {
		var err error
		if kind, params, err = mime.ParseMediaType(declared); err != nil {
			return ErrMalformed
		}
	}
	if strings.HasPrefix(kind, "multipart/") {
		return p.multipart(params["boundary"], body, depth)
	}
	data, err := decodeTransfer(h.Get("Content-Transfer-Encoding"), body)
	if err != nil {
		return err
	}
	return p.leaf(h, kind, params["charset"], data)
}

func (p *parser) multipart(boundary string, body io.Reader, depth int) error {
	if boundary == "" {
		return ErrMalformed
	}
	reader := multipart.NewReader(body, boundary)
	for {
		// The raw part leaves the transfer encoding to decodeTransfer.
		next, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return ErrMalformed
		}
		if err := p.part(next.Header, next, depth+1); err != nil {
			return err
		}
	}
}

func decodeTransfer(encoding string, body io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return nil, ErrMalformed
	}
	var decoded io.Reader
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "7bit", "8bit", "binary":
		return raw, nil
	case "base64":
		decoded = base64.NewDecoder(base64.StdEncoding, bytes.NewReader(raw))
	case "quoted-printable":
		decoded = quotedprintable.NewReader(bytes.NewReader(raw))
	default:
		return nil, ErrEncoding
	}
	data, err := io.ReadAll(decoded)
	if err != nil {
		return nil, ErrEncoding
	}
	return data, nil
}

// leaf files one decoded entity as a body or, by name and size only, as an attachment.
func (p *parser) leaf(h textproto.MIMEHeader, kind, charset string, data []byte) error {
	name, attached, err := disposition(h)
	if err != nil {
		return err
	}
	into := map[string]*strings.Builder{"text/plain": &p.text, "text/html": &p.html}[kind]
	if attached || into == nil {
		p.out.Attachments = append(p.out.Attachments, sanitise.Attachment{Name: name, Size: int64(len(data))})
		return nil
	}
	reader, err := charsetReader(charset, bytes.NewReader(data))
	if err != nil {
		return err
	}
	if _, err := io.Copy(into, reader); err != nil {
		return ErrMalformed
	}
	return nil
}

// disposition says whether the entity is an attachment, and its file name.
func disposition(h textproto.MIMEHeader) (name string, attached bool, err error) {
	declared := h.Get("Content-Disposition")
	if declared == "" {
		return "", false, nil
	}
	kind, params, err := mime.ParseMediaType(declared)
	if err != nil {
		return "", false, ErrMalformed
	}
	name, err = decodeWords(&mime.WordDecoder{CharsetReader: charsetReader}, params["filename"])
	if err != nil {
		return "", false, err
	}
	return name, kind == "attachment" || name != "", nil
}

// windows1252 is what the bytes 0x80 to 0x9F mean there; the five unused ones stay controls.
var windows1252 = []rune("€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ")

// charsetReader gives the input as UTF-8. UTF-8 and ASCII pass unchanged: the sanitiser
// judges invalid sequences itself.
func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "", "utf-8", "us-ascii":
		return input, nil
	case "iso-8859-1":
		return fromSingleBytes(input, nil)
	case "windows-1252":
		return fromSingleBytes(input, windows1252)
	}
	return nil, ErrCharset
}

// fromSingleBytes maps each byte to its code point, except those high replaces from 0x80.
func fromSingleBytes(input io.Reader, high []rune) (io.Reader, error) {
	raw, err := io.ReadAll(input)
	if err != nil {
		return nil, ErrMalformed
	}
	out := make([]rune, len(raw))
	for i, b := range raw {
		out[i] = rune(b)
		if n := int(b) - 0x80; n >= 0 && n < len(high) {
			out[i] = high[n]
		}
	}
	return strings.NewReader(string(out)), nil
}
