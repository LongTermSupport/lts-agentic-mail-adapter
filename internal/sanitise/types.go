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
//   - Link targets are shown as inert text, reduced to the scheme and host with the scheme
//     defanged (hxxps://host), never as a live URL: the path, query and fragment are free
//     text the sender writes, so none is kept. Bare http and https URLs in plain text, and
//     the markdown image and link syntax, are defanged the same way.
//   - The whole record (Body, Subject, From, headers and attachment names) is plain text for a
//     model to read as data. It must never be rendered (as HTML, markdown or a clickable
//     link) by any consumer: defanging makes it inert, it does not make it safe to display as
//     markup. URLs (http, https, ftp, data, javascript) in every field are defanged.
//   - A style block counts wherever it stands in the document, for the elements before it as
//     well as after. An unclosed head element drops the whole message after it (and flags
//     malformed-html), since a head's content is skipped to its end.
//   - Whether a rune is unassigned (category Cn) follows the Unicode tables of the Go
//     toolchain that built the binary, so pin the toolchain: a newer one may keep a rune an
//     older one dropped.
//   - A style block with any rule that hides text (display, visibility, colour white or near
//     white, a zero or one pixel font, a zero line or box height, clipping, a far negative
//     offset, or a CSS escape this package cannot read) is flagged hidden-text, and an
//     element a hiding rule names by class, id or tag is dropped. Where the package is
//     unsure, it flags rather than passes.
//   - The allow-listed headers (Message-Id, In-Reply-To, References, Auto-Submitted,
//     Precedence, List-Id, Return-Path, X-Spam-*) are written by the sender or by any hop on
//     the way. They are bounded and cleaned like any field, but they are not trust signals: an
//     X-Spam-Score or Auto-Submitted value proves nothing.
//   - Characters that hide are those internal/textcheck names, plus controls, bidi, zero-width
//     and tag characters under their own flags. All of them are dropped under the flag
//     invisible-characters (a single flag, not split by kind), as are unassigned and
//     noncharacter code points. Runs of combining marks are cut to MaxMarkRun (flag
//     combining-marks). Invalid UTF-8 bytes are dropped, not replaced.
//   - Quoted-reply history is left in the body and is not treated specially.
package sanitise

import (
	"errors"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/textcheck"
)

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
	// MaxMarkRun is the most combining marks (category Mn) kept in a row.
	MaxMarkRun = textcheck.MaxMarkRun
	// The most a link target may hold: a scheme, a mailto address, a host and one host label.
	MaxSchemeBytes = 16
	MaxAddrBytes   = 254
	MaxHostBytes   = 253
	MaxLabelBytes  = 63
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
	FlagCombiningMarks  Flag = "combining-marks"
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
