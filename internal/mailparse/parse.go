// Package mailparse turns the bytes of one fetched message into the sanitiser's input.
package mailparse

import (
	"errors"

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

var errNotBuilt = errors.New("mailparse: not built")

// Parse reads one whole message.
func Parse(_ []byte) (sanitise.Message, error) { return sanitise.Message{}, errNotBuilt }
