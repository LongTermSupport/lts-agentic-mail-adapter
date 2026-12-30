// Package config reads the adapter's configuration from its environment.
package config

import (
	"errors"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/budget"
)

// ErrConfig marks every problem with the configuration.
var ErrConfig = errors.New("config: the configuration is not usable")

var errNotBuilt = errors.New("config: not built")

// Secret is a value that does not print.
type Secret struct{}

// Reveal returns the value, for the one place that has to send it.
func (s Secret) Reveal() string { return "" }

// Config is the inbound adapter's configuration.
type Config struct {
	IMAPAddress     string
	IMAPUser        string
	IMAPPassword    Secret
	IMAPMailbox     string
	InboxID         string
	MaxMessageBytes int
	Budget          budget.Limits
	BudgetStateFile string
}

// Load reads the configuration from environment entries of the form NAME=value.
func Load(_ []string) (Config, error) { return Config{}, errNotBuilt }
