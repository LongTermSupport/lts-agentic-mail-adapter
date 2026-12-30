// Package ledger is the sender's durable record of what it tried to submit. An attempt is written
// and synced before the submission it names, so an approval is used up whatever happens next: a
// crash, a lost connection or a restart leaves an attempt with no outcome, never an approval that
// can be used again.
//
// The file holds one JSON record a line and is only ever appended to. A last line with no newline
// is a write a crash cut short; nothing was submitted on it, so it is dropped. Any other damage
// refuses the whole ledger.
package ledger

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// The refusals of Begin that are a verdict on the attempt, not a fault of the ledger.
var (
	ErrSent             = errors.New("ledger: the request was already sent")
	ErrApprovalUsed     = errors.New("ledger: the approval was already used")
	ErrNeedsNewApproval = errors.New("ledger: an earlier attempt has no known outcome, and the approval was not given after it")
	ErrDayLimit         = errors.New("ledger: the day's limit of sends without a human is reached")
)

// State is what the ledger knows of a request.
type State int

const (
	// StateNew is a request never attempted.
	StateNew State = iota + 1
	// StateUnresolved is a request attempted with no recorded outcome: it may have been sent.
	StateUnresolved
	// StateSent is a request the submission service took.
	StateSent
)

// Attempt is one submission about to be made. ApprovalID and ApprovedAt are the human's approval
// event and when it was given, empty for a send that needed none; Hash is the draft's.
type Attempt struct {
	RequestID  string
	ApprovalID string
	ApprovedAt time.Time
	Hash       string
	At         time.Time
	// Drift is how far the clock that gave ApprovedAt may be ahead of the one that gives At.
	Drift time.Duration
	// AutoPerDay is the most attempts with no approval in one day (UTC). It binds those only.
	AutoPerDay int
	// Caps are the patterns that let an attempt with no approval through, each with its own
	// limit for the day. They bind those only too.
	Caps []Cap
}

// Cap is one pattern's limit of attempts with no approval in one day (UTC).
type Cap struct {
	Pattern string
	PerDay  int
}

const (
	version     = 1
	kindAttempt = "attempt"
	kindSent    = "sent"
	kindEnded   = "ended"
	// header is the first line of every ledger, so that no other file is taken for one.
	header = `{"v":1,"kind":"ledger"}` + "\n"
)

type record struct {
	V          int       `json:"v"`
	Kind       string    `json:"kind"`
	Request    string    `json:"request"`
	Approval   string    `json:"approval,omitempty"`
	ApprovedAt time.Time `json:"approved_at,omitzero"`
	Hash       string    `json:"hash,omitempty"`
	At         time.Time `json:"at,omitzero"`
	Patterns   []string  `json:"patterns,omitempty"`
}

type requestState struct {
	last time.Time
	sent bool
}

// Ledger is safe for concurrent use. One process holds it at a time.
type Ledger struct {
	mu       sync.Mutex
	file     *os.File
	failed   error
	requests map[string]requestState
	used     map[string]bool
	// running holds the requests whose last attempt has neither an end nor an outcome.
	running map[string]bool
	// auto counts the attempts with no approval, by day; matched counts them by day and pattern.
	auto    map[string]int
	matched map[string]int
}

// matchedKey is what matched counts under.
func matchedKey(at time.Time, pattern string) string { return day(at) + " " + pattern }

// day is the day an attempt counts against.
func day(at time.Time) string { return at.UTC().Format(time.DateOnly) }

// Create makes the empty ledger at path, once, when a sender is first installed. An existing
// file is an error.
func Create(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	_, writeErr := f.WriteString(header)
	if err := errors.Join(writeErr, f.Sync(), f.Close(), syncDir(filepath.Dir(path))); err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	return nil
}

// Open reads the ledger at path and holds it until Close. It never makes one: a wrong path would
// give an empty ledger, which has forgotten every approval used. A missing ledger, one another
// process holds, or a damaged one, is an error. An attempt with no end on disk was cut off, and
// is recorded as ended at now.
func Open(path string, now time.Time) (*Ledger, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("ledger: %w", err)
	}
	l := &Ledger{
		file: f, requests: map[string]requestState{}, used: map[string]bool{},
		running: map[string]bool{}, auto: map[string]int{}, matched: map[string]int{},
	}
	err = l.load(path)
	if err == nil {
		err = l.endCutOff(now)
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("ledger: %s: %w", path, err), f.Close())
	}
	return l, nil
}

// endCutOff records the end of every attempt that has none: only the process that began one
// could still be running it, and this one now holds the ledger.
func (l *Ledger) endCutOff(now time.Time) error {
	for request := range l.running {
		if err := l.Ended(request, now); err != nil {
			return err
		}
	}
	return nil
}

func (l *Ledger) load(path string) error {
	if err := syscall.Flock(int(l.file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("it is held by another process: %w", err)
	}
	if err := syncDir(filepath.Dir(path)); err != nil {
		return err
	}
	data, err := io.ReadAll(l.file)
	if err != nil {
		return err
	}
	// Checked before anything is written: a wrong path must not change the file it names.
	if !bytes.HasPrefix(data, []byte(header)) {
		return errors.New("it is not a ledger")
	}
	whole := bytes.LastIndexByte(data, '\n') + 1
	if whole < len(data) {
		if err := l.file.Truncate(int64(whole)); err != nil {
			return err
		}
		if err := l.file.Sync(); err != nil {
			return err
		}
	}
	n := 1
	for line := range bytes.Lines(data[len(header):whole]) {
		n++
		if err := l.replay(line); err != nil {
			return fmt.Errorf("line %d: %w", n, err)
		}
	}
	return nil
}

// syncDir makes a file just created in dir survive a crash.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func (l *Ledger) replay(line []byte) error {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	var r record
	if err := dec.Decode(&r); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("data after the record")
	}
	if r.V != version {
		return fmt.Errorf("version %d, not %d", r.V, version)
	}
	if err := l.check(r); err != nil {
		return err
	}
	l.apply(r)
	return nil
}

// check is whether r may follow what the ledger holds.
func (l *Ledger) check(r record) error {
	switch r.Kind {
	case kindAttempt:
		return l.checkAttempt(r)
	case kindSent, kindEnded:
		if r.Kind == kindEnded && r.At.IsZero() {
			return errors.New("ledger: the end of an attempt needs a time")
		}
		if _, tried := l.requests[r.Request]; !tried {
			return errors.New("ledger: the request was never attempted")
		}
		return nil
	}
	return fmt.Errorf("ledger: unknown record kind %q", r.Kind)
}

func (l *Ledger) checkAttempt(r record) error {
	if r.Request == "" || r.Hash == "" || r.At.IsZero() {
		return errors.New("ledger: an attempt needs a request, a hash and a time")
	}
	if r.Approval != "" && r.ApprovedAt.IsZero() {
		return errors.New("ledger: the approval has no time")
	}
	// The encoder replaces a byte that is not UTF-8, and the id read back would be another one.
	if !utf8.ValidString(r.Request) || !utf8.ValidString(r.Approval) {
		return errors.New("ledger: an id is not UTF-8")
	}
	if r.Approval != "" && l.used[r.Approval] {
		return ErrApprovalUsed
	}
	prior, tried := l.requests[r.Request]
	switch {
	case !tried:
		return nil
	case prior.sent:
		return ErrSent
	case r.Approval == "" || !r.ApprovedAt.After(prior.last):
		return ErrNeedsNewApproval
	}
	return nil
}

func (l *Ledger) apply(r record) {
	s := l.requests[r.Request]
	switch r.Kind {
	case kindSent:
		s.sent = true
		delete(l.running, r.Request)
	case kindEnded:
		// A clock that stepped back does not move the end before the start.
		if r.At.After(s.last) {
			s.last = r.At
		}
		delete(l.running, r.Request)
	default:
		s.last = r.At
		l.running[r.Request] = true
		if r.Approval != "" {
			l.used[r.Approval] = true
		} else {
			l.auto[day(r.At)]++
			for _, p := range r.Patterns {
				l.matched[matchedKey(r.At, p)]++
			}
		}
	}
	l.requests[r.Request] = s
}

// write checks r, puts it on disk and only then takes it as true. A failed write leaves the file
// in an unknown state, so the ledger answers nothing more until it is opened again.
func (l *Ledger) write(r record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.writeHeld(r)
}

// writeHeld is write for a caller that holds mu.
func (l *Ledger) writeHeld(r record) error {
	if l.failed != nil {
		return l.failed
	}
	if err := l.check(r); err != nil {
		return err
	}
	line, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	if _, err := l.file.Write(append(line, '\n')); err != nil {
		l.failed = fmt.Errorf("ledger: a write failed, the ledger is stopped: %w", err)
		return l.failed
	}
	if err := l.file.Sync(); err != nil {
		l.failed = fmt.Errorf("ledger: a sync failed, the ledger is stopped: %w", err)
		return l.failed
	}
	l.apply(r)
	return nil
}

// Begin records a, on disk, before its submission. Only a nil error lets the submission be made.
// It refuses a request already sent (ErrSent), an approval already used, for any request
// (ErrApprovalUsed), a request whose earlier attempt has no outcome unless that attempt has
// ended and the approval was given after it, by more than the drift (ErrNeedsNewApproval), and
// an attempt with no approval past a limit of the day (ErrDayLimit). The caller then calls Sent,
// or Ended when the outcome is not known.
func (l *Ledger) Begin(a Attempt) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	// A stopped ledger gives no verdict on an attempt, only its fault.
	if l.failed != nil {
		return l.failed
	}
	if prior, tried := l.requests[a.RequestID]; tried && !prior.sent && !l.used[a.ApprovalID] {
		if l.running[a.RequestID] || !a.ApprovedAt.After(prior.last.Add(a.Drift)) {
			return ErrNeedsNewApproval
		}
	}
	if a.ApprovalID == "" && l.fullHeld(a) {
		return ErrDayLimit
	}
	r := record{
		V: version, Kind: kindAttempt, Request: a.RequestID, Approval: a.ApprovalID,
		ApprovedAt: a.ApprovedAt.UTC(), Hash: a.Hash, At: a.At.UTC(),
	}
	if a.ApprovalID == "" {
		for _, c := range a.Caps {
			r.Patterns = append(r.Patterns, c.Pattern)
		}
		slices.Sort(r.Patterns)
		r.Patterns = slices.Compact(r.Patterns)
	}
	return l.writeHeld(r)
}

// fullHeld is whether a limit of a's day is reached, for a caller that holds mu.
func (l *Ledger) fullHeld(a Attempt) bool {
	if a.AutoPerDay > 0 && l.auto[day(a.At)] >= a.AutoPerDay {
		return true
	}
	return slices.ContainsFunc(a.Caps, func(c Cap) bool { return l.matched[matchedKey(a.At, c.Pattern)] >= c.PerDay })
}

// Ended records that the submission of the request's last attempt is over with no known
// outcome. An approval that sends it again is one given after this.
func (l *Ledger) Ended(requestID string, at time.Time) error {
	return l.write(record{V: version, Kind: kindEnded, Request: requestID, At: at.UTC()})
}

// Full is whether an attempt of a with no approval would be past a limit of its day. Only its
// time and limits are read.
func (l *Ledger) Full(a Attempt) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failed != nil {
		return false, l.failed
	}
	return l.fullHeld(a), nil
}

// Sent records that the submission service took the request's last attempt.
func (l *Ledger) Sent(requestID string) error {
	return l.write(record{V: version, Kind: kindSent, Request: requestID})
}

// State is what is known of a request.
func (l *Ledger) State(requestID string) (State, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failed != nil {
		return 0, l.failed
	}
	s, tried := l.requests[requestID]
	switch {
	case !tried:
		return StateNew, nil
	case s.sent:
		return StateSent, nil
	}
	return StateUnresolved, nil
}

// Close releases the ledger. Call it only when no submission is running: the next Open takes
// an attempt with no end for one that was cut off.
func (l *Ledger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.file.Close(); err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	return nil
}
