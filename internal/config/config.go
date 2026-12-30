// Package config reads the adapter's configuration from its environment. It is strict:
// every variable is required, none is defaulted, an unknown or repeated MAIL_ADAPTER_
// variable is refused, and no error carries a value.
package config

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/budget"
)

// ErrConfig marks every problem with the configuration.
var ErrConfig = errors.New("config: the configuration is not usable")

// prefix marks the variables that are this program's.
const prefix = "MAIL_ADAPTER_"

const (
	// maxMessageCeiling is the largest message size that may be configured.
	maxMessageCeiling = 32 << 20
	// maxSocketPath is the longest path a Unix socket address holds.
	maxSocketPath = 107
	// maxQueueCeiling is the most mails that may be configured to wait.
	maxQueueCeiling = 1000
)

// Secret is a value that cannot be printed or marshalled: it is held in a closure, so
// no fmt verb or encoder reaches it.
type Secret struct{ reveal func() string }

func secret(value string) Secret { return Secret{reveal: func() string { return value }} }

// String is the placeholder printed in the value's stead.
func (Secret) String() string { return "[redacted]" }

// Reveal returns the value, for the one place that has to send it; a zero Secret is empty.
func (s Secret) Reveal() string {
	if s.reveal == nil {
		return ""
	}
	return s.reveal()
}

// Config is the configuration of the adapter's host programs; each fills its own part.
type Config struct {
	IMAPHost        string
	IMAPPort        int
	IMAPTLSName     string
	IMAPUser        string
	IMAPPassword    Secret
	IMAPMailbox     string
	InboxID         string
	MaxMessageBytes int
	Budget          budget.Limits
	BudgetStateFile string
	QueueFile       string
	QueueMax        int
	Socket          string
	ReaderToken     Secret
	BusURL          string
	BusRoom         string
	BusToken        Secret
}

// LoadServe reads the service's configuration from environment entries of the form
// NAME=value, as os.Environ gives them. It takes no mailbox setting: the process that
// talks to the reader never holds the password.
func LoadServe(environ []string) (Config, error) {
	return load(environ, func(r *reader) Config {
		return Config{
			InboxID:         r.inboxID("INBOX_ID"),
			Budget:          r.limits(),
			BudgetStateFile: r.absolutePath("BUDGET_STATE_FILE"),
			QueueFile:       r.absolutePath("QUEUE_FILE"),
			QueueMax:        r.within("QUEUE_MAX", maxQueueCeiling),
			Socket:          r.socket("SOCKET"),
			ReaderToken:     secret(r.printable("READER_TOKEN")),
		}
	})
}

// LoadFetch is LoadServe for the fetch program, which takes no reader setting.
func LoadFetch(environ []string) (Config, error) {
	return load(environ, func(r *reader) Config {
		return Config{
			IMAPHost:        r.host("IMAP_HOST"),
			IMAPPort:        r.within("IMAP_PORT", 65535),
			IMAPTLSName:     r.host("IMAP_TLS_NAME"),
			IMAPUser:        r.printable("IMAP_USER"),
			IMAPPassword:    secret(r.printable("IMAP_PASSWORD")),
			IMAPMailbox:     r.printable("IMAP_MAILBOX"),
			MaxMessageBytes: r.within("MAX_MESSAGE_BYTES", maxMessageCeiling),
			QueueFile:       r.absolutePath("QUEUE_FILE"),
			QueueMax:        r.within("QUEUE_MAX", maxQueueCeiling),
		}
	})
}

// LoadPost is LoadServe for the program that posts the answers: it alone holds the bus
// token.
func LoadPost(environ []string) (Config, error) {
	return load(environ, func(r *reader) Config {
		return Config{
			BusURL:    r.printable("BUS_URL"),
			BusRoom:   r.printable("BUS_ROOM"),
			BusToken:  secret(r.printable("BUS_TOKEN")),
			QueueFile: r.absolutePath("QUEUE_FILE"),
		}
	})
}

// load reads what read asks for, refuses the rest and reports every problem at once.
func load(environ []string, read func(*reader) Config) (Config, error) {
	r := &reader{vars: map[string]string{}, read: map[string]bool{}}
	r.collect(environ)
	c := read(r)
	r.refuseUnread()
	if len(r.problems) > 0 {
		return Config{}, errors.Join(r.problems...)
	}
	return c, nil
}

// Reader is the configuration of the reader seat's server: the adapter service's socket
// and the token it wants. It takes no mailbox setting.
type Reader struct {
	Socket string
	Token  Secret
}

// LoadReader is LoadServe for the reader seat. Any other MAIL_ADAPTER_ variable is refused,
// so a mailbox password that strayed into the reader's environment stops the start.
func LoadReader(environ []string) (Reader, error) {
	r := &reader{vars: map[string]string{}, read: map[string]bool{}}
	r.collect(environ)
	c := Reader{Socket: r.socket("SOCKET"), Token: secret(r.printable("READER_TOKEN"))}
	r.refuseUnread()
	if len(r.problems) > 0 {
		return Reader{}, errors.Join(r.problems...)
	}
	return c, nil
}

type reader struct {
	vars     map[string]string
	read     map[string]bool
	problems []error
}

func (r *reader) fail(name, why string) {
	r.problems = append(r.problems, fmt.Errorf("%w: %s%s %s", ErrConfig, prefix, name, why))
}

func (r *reader) collect(environ []string) {
	for _, entry := range environ {
		full, value, _ := strings.Cut(entry, "=")
		name, ours := strings.CutPrefix(full, prefix)
		if !ours {
			continue
		}
		if _, seen := r.vars[name]; seen {
			r.fail(name, "is set twice")
		}
		r.vars[name] = value
	}
}

// refuseUnread refuses what is set and was not read: a misspelt name is not ignored.
func (r *reader) refuseUnread() {
	var unknown []string
	for name := range r.vars {
		if !r.read[name] {
			unknown = append(unknown, name)
		}
	}
	slices.Sort(unknown)
	for _, name := range unknown {
		r.fail(name, "is not a known variable")
	}
}

// text returns a required value; ok is false when it is missing or empty.
func (r *reader) text(name string) (value string, ok bool) {
	r.read[name] = true
	value = r.vars[name]
	if value == "" {
		r.fail(name, "is not set")
		return "", false
	}
	return value, true
}

// printable is a required value of printable ASCII, which is what IMAP can be sent.
func (r *reader) printable(name string) string {
	value, ok := r.text(name)
	if ok && strings.ContainsFunc(value, func(c rune) bool { return c < ' ' || c > '~' }) {
		r.fail(name, "is not printable ASCII")
	}
	return value
}

// host is a host name or an IP address, without a port.
func (r *reader) host(name string) string {
	value := r.printable(name)
	if strings.ContainsAny(value, " /") || (strings.Contains(value, ":") && net.ParseIP(value) == nil) {
		r.fail(name, "is not a host name or address")
	}
	return value
}

func (r *reader) inboxID(name string) string {
	value := r.printable(name)
	if len(value) > budget.MaxInboxIDLen {
		r.fail(name, "is too long")
	}
	return value
}

func (r *reader) number(name string) (int, bool) {
	value, ok := r.text(name)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		r.fail(name, "is not a whole number")
		return 0, false
	}
	return n, true
}

// within is a whole number from 1 to ceiling.
func (r *reader) within(name string, ceiling int) int {
	n, ok := r.number(name)
	if ok && (n <= 0 || n > ceiling) {
		r.fail(name, fmt.Sprintf("is outside 1..%d", ceiling))
	}
	return n
}

// stopped is a clock for checking limits with budget.New, which does not read it.
type stopped struct{}

func (stopped) Now() time.Time { return time.Time{} }

func (r *reader) limits() budget.Limits {
	perDay, dayOK := r.number("BUDGET_PER_DAY")
	perInbox, inboxOK := r.number("BUDGET_PER_INBOX_PER_DAY")
	reserve, reserveOK := r.number("BUDGET_RESERVE")
	l := budget.Limits{PerDay: perDay, PerInboxPerDay: perInbox, Reserve: reserve}
	if dayOK && inboxOK && reserveOK {
		if _, err := budget.New(stopped{}, l); err != nil {
			r.problems = append(r.problems, fmt.Errorf("%w: %sBUDGET_*: %w", ErrConfig, prefix, err))
		}
	}
	return l
}

func (r *reader) absolutePath(name string) string {
	value, ok := r.text(name)
	if ok && !filepath.IsAbs(value) {
		r.fail(name, "is not an absolute path")
	}
	return value
}

func (r *reader) socket(name string) string {
	value := r.absolutePath(name)
	if len(value) > maxSocketPath {
		r.fail(name, "is too long for a socket")
	}
	return value
}
