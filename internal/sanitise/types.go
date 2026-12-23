// Package sanitise is the adapter's inbound sanitiser: a pure, deterministic function from one
// received message to a record that is safe to hand to the untrusted-data proxy.
//
// It is hygiene, never the defence: it removes hiding places (markup, invisible characters,
// oversize text, unlisted headers) and says what it removed, but it cannot remove a
// plain-sentence instruction. Mail stays data from outside whatever this package returns.
//
// Choices where the contract is silent, all on the conservative side:
//   - Unicode is not normalised to NFC: the normalisation tables live in golang.org/x/text,
//     which this module does not depend on, and the standard library has none. The removal of
//     every format, control, private-use and variation-selector character, and the mapping of
//     every space separator to a plain space, already closes the invisible-splitting vectors.
//   - When both a text/plain and a text/html part exist, only the text/plain part is used and
//     the HTML is never parsed. HTML is converted only when it is the sole part (flag html-only).
//   - Reply-To, Cc and Received style headers are dropped; only the allow-list survives.
//   - Link targets are shown as inert text with the scheme defanged, never as a live URL.
//   - Quoted-reply history is left in the body and is not treated specially.
package sanitise

import "errors"

// The hard bounds. A field over its Max is truncated and flagged; over its Hard bound the
// message is refused, since the sanitiser will not spend work on input it cannot judge.
const (
	MaxBodyBytes    = 32768
	HardBodyBytes   = 16 * MaxBodyBytes
	MaxHeaderBytes  = 512
	HardHeaderBytes = 8192
	MaxAttachments  = 16
	MaxNameBytes    = 128
	MaxURLBytes     = 512
	MaxInvalidUTF8  = 16
	MaxHTMLDepth    = 256
)

// The refusals: no record comes back with any of them.
var (
	ErrNoFrom        = errors.New("sanitise: the message has no usable From")
	ErrInvalidUTF8   = errors.New("sanitise: too many invalid UTF-8 sequences")
	ErrTooLarge      = errors.New("sanitise: a field is over its hard size cap")
	ErrHTMLTooDeep   = errors.New("sanitise: the HTML nests too deeply to judge")
	ErrBadAttachment = errors.New("sanitise: an attachment has a negative size")
)

// Flag names something the sanitiser removed or found suspicious, for the later stage.
type Flag string

// The flags.
const (
	FlagHiddenText      Flag = "hidden-text"
	FlagBidi            Flag = "bidi-control"
	FlagZeroWidth       Flag = "zero-width"
	FlagTagChars        Flag = "tag-characters"
	FlagControl         Flag = "control-characters"
	FlagInvisible       Flag = "invisible-characters"
	FlagInvalidUTF8     Flag = "invalid-utf8"
	FlagHTMLOnly        Flag = "html-only"
	FlagHTMLScript      Flag = "html-script"
	FlagHTMLComment     Flag = "html-comment"
	FlagMalformedHTML   Flag = "malformed-html"
	FlagTrackingPixel   Flag = "tracking-pixel"
	FlagLinks           Flag = "links"
	FlagOversize        Flag = "oversize"
	FlagAttachment      Flag = "attachment-present"
	FlagHeaderInjection Flag = "header-injection"
)

// Attachment is a name and a size; the content never reaches this package.
type Attachment struct {
	Name string
	Size int64
}

// Message is one received message, as the fetcher parsed it.
type Message struct {
	From, To, Subject, Date string
	Headers                 map[string]string
	Text                    string
	HTML                    string
	Attachments             []Attachment
}

// Sanitised is the record for the proxy: plain text only, bounded, with what was done to it.
type Sanitised struct {
	From, To, Subject, Date string
	Headers                 map[string]string
	Body                    string
	Attachments             []Attachment
	Flags                   []Flag
	Truncated               bool
	TruncatedFields         []string
}
