// Package budget is the adapter's per-day budget for inbound mail jobs: a total for
// the day and a share per inbox, so one inbox's flood cannot starve the others.
// Days are UTC days read from an injected clock.
//
// State is in memory only. A restart without Restore gives a fresh budget, so the day's spend
// is forgotten; a caller that must not lose it persists Snapshot and calls Restore at start.
// The window is a UTC day, so a sender can spend one full PerDay just before midnight and
// another just after: across midnight the budget allows up to twice PerDay.
//
// The InboxID passed to Take must be the adapter's own fixed, normalised mailbox id, never
// derived from sender-writable text (a From address, a header, the body): otherwise the sender
// mints ids, fills the table and takes a share of the day for each one.
//
// Reserve covers only Reserve quiet inboxes, one slot each: an inbox that has taken nothing
// today may use the reserved slots, and an inbox that has taken one is not quiet any more.
// Limits are validated so that PerDay fits the inbox table (PerDay <= MaxInboxes, so the table
// can never block the reserve) and one inbox can never spend into the reserve
// (PerInboxPerDay + Reserve < PerDay).
package budget

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// Bounds on what an attacker minting inbox ids can make the table hold.
const (
	// MaxInboxIDLen is the longest inbox id, in bytes.
	MaxInboxIDLen = 256
	// MaxInboxes is the most distinct inboxes the table holds in one day.
	MaxInboxes = 1024
)

// Reason is the closed set of causes a Decision carries.
type Reason string

// The reasons a Decision can carry.
const (
	ReasonAllowed     Reason = "allowed"
	ReasonInboxSpent  Reason = "inbox-spent"
	ReasonGlobalSpent Reason = "global-spent"
)

// Errors returned by this package; match with errors.Is.
var (
	ErrInvalidLimits   = errors.New("budget: invalid limits")
	ErrInvalidInbox    = errors.New("budget: invalid inbox id")
	ErrTooManyInboxes  = errors.New("budget: too many distinct inboxes today")
	ErrInvalidSnapshot = errors.New("budget: invalid snapshot")
)

// Clock supplies the current instant.
type Clock interface {
	Now() time.Time
}

// Limits are the day's caps. Every field is validated, none is defaulted.
type Limits struct {
	// PerDay is the cap of jobs across all inboxes in a UTC day.
	PerDay int
	// PerInboxPerDay is the cap for one inbox; at most PerDay.
	PerInboxPerDay int
	// Reserve is the count of global slots only an inbox that has taken none
	// today may use. It is below PerDay and may be zero.
	Reserve int
}

// Decision is the answer to one Take.
type Decision struct {
	Allowed         bool
	Reason          Reason
	InboxRemaining  int
	GlobalRemaining int
}

// Snapshot is the budget's counters as plain data, for a caller to persist.
type Snapshot struct {
	// Day is the UTC midnight the counters belong to; zero when nothing was taken.
	Day time.Time
	// Global is the slots spent today in total.
	Global int
	// Inboxes is the slots spent today per inbox.
	Inboxes map[string]int
}

// Budget is safe for concurrent use.
type Budget struct {
	clock  Clock
	limits Limits

	mu      sync.Mutex
	day     time.Time
	global  int
	inboxes map[string]int
}

// New validates the limits and returns an empty budget.
func New(clock Clock, limits Limits) (*Budget, error) {
	if clock == nil {
		return nil, fmt.Errorf("budget: nil clock")
	}
	if err := validate(limits); err != nil {
		return nil, err
	}
	return &Budget{clock: clock, limits: limits, inboxes: map[string]int{}}, nil
}

func validate(l Limits) error {
	switch {
	case l.PerDay <= 0:
		return fmt.Errorf("%w: PerDay %d must be positive", ErrInvalidLimits, l.PerDay)
	case l.PerInboxPerDay <= 0:
		return fmt.Errorf("%w: PerInboxPerDay %d must be positive", ErrInvalidLimits, l.PerInboxPerDay)
	case l.PerDay > MaxInboxes:
		return fmt.Errorf("%w: PerDay %d exceeds MaxInboxes %d", ErrInvalidLimits, l.PerDay, MaxInboxes)
	case l.PerInboxPerDay > l.PerDay:
		return fmt.Errorf("%w: PerInboxPerDay %d exceeds PerDay %d", ErrInvalidLimits, l.PerInboxPerDay, l.PerDay)
	case l.Reserve < 0 || l.Reserve >= l.PerDay:
		return fmt.Errorf("%w: Reserve %d must be in [0, PerDay)", ErrInvalidLimits, l.Reserve)
	case l.PerInboxPerDay+l.Reserve >= l.PerDay:
		return fmt.Errorf("%w: PerInboxPerDay %d plus Reserve %d must be below PerDay %d",
			ErrInvalidLimits, l.PerInboxPerDay, l.Reserve, l.PerDay)
	}
	return nil
}

func validInbox(id string) error {
	if id == "" || len(id) > MaxInboxIDLen {
		return fmt.Errorf("%w: length %d, want 1..%d", ErrInvalidInbox, len(id), MaxInboxIDLen)
	}
	return nil
}

func utcDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// rollLocked moves to the clock's day when that is later than the current one.
// An earlier clock reading changes nothing, so a clock stepping back never refunds.
func (b *Budget) rollLocked() {
	today := utcDay(b.clock.Now())
	if b.day.IsZero() || today.After(b.day) {
		b.day = today
		b.global = 0
		b.inboxes = map[string]int{}
	}
}

// Take spends one slot of the inbox's budget and of the total, or neither.
// A refusal is a Decision, not an error; an error means the request was invalid.
func (b *Budget) Take(inbox string) (Decision, error) {
	if err := validInbox(inbox); err != nil {
		return Decision{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollLocked()
	used, known := b.inboxes[inbox]
	if reason := b.refusalLocked(used); reason != ReasonAllowed {
		return b.decisionLocked(false, reason, used), nil
	}
	if !known && len(b.inboxes) >= MaxInboxes {
		return Decision{}, fmt.Errorf("%w: limit %d", ErrTooManyInboxes, MaxInboxes)
	}
	b.global++
	b.inboxes[inbox] = used + 1
	return b.decisionLocked(true, ReasonAllowed, used+1), nil
}

// refusalLocked names why an inbox that has spent used slots may not take one.
func (b *Budget) refusalLocked(used int) Reason {
	if used >= b.limits.PerInboxPerDay {
		return ReasonInboxSpent
	}
	left := b.limits.PerDay - b.global
	if left <= 0 || (used > 0 && left <= b.limits.Reserve) {
		return ReasonGlobalSpent
	}
	return ReasonAllowed
}

func (b *Budget) decisionLocked(allowed bool, r Reason, used int) Decision {
	return Decision{
		Allowed:         allowed,
		Reason:          r,
		InboxRemaining:  b.limits.PerInboxPerDay - used,
		GlobalRemaining: b.limits.PerDay - b.global,
	}
}

// Snapshot returns a copy of the counters.
func (b *Budget) Snapshot() Snapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	in := make(map[string]int, len(b.inboxes))
	for k, v := range b.inboxes {
		in[k] = v
	}
	return Snapshot{Day: b.day, Global: b.global, Inboxes: in}
}

// Restore replaces the counters with a snapshot, after checking it against the limits.
func (b *Budget) Restore(s Snapshot) error {
	if err := b.checkSnapshot(s); err != nil {
		return err
	}
	in := make(map[string]int, len(s.Inboxes))
	for k, v := range s.Inboxes {
		in[k] = v
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.day, b.global, b.inboxes = s.Day, s.Global, in
	return nil
}

func (b *Budget) checkSnapshot(s Snapshot) error {
	if !s.Day.IsZero() && !s.Day.Equal(utcDay(s.Day)) {
		return fmt.Errorf("%w: day %s is not a UTC midnight", ErrInvalidSnapshot, s.Day)
	}
	// The next Take would start a day over such counts, and so refund them.
	if s.Day.IsZero() && (s.Global != 0 || len(s.Inboxes) != 0) {
		return fmt.Errorf("%w: slots spent on no day", ErrInvalidSnapshot)
	}
	if tomorrow := utcDay(b.clock.Now()).AddDate(0, 0, 1); s.Day.After(tomorrow) {
		return fmt.Errorf("%w: day %s is more than one day ahead of now", ErrInvalidSnapshot, s.Day)
	}
	if s.Global < 0 || s.Global > b.limits.PerDay {
		return fmt.Errorf("%w: global %d outside 0..%d", ErrInvalidSnapshot, s.Global, b.limits.PerDay)
	}
	if len(s.Inboxes) > MaxInboxes {
		return fmt.Errorf("%w: %d inboxes, limit %d", ErrInvalidSnapshot, len(s.Inboxes), MaxInboxes)
	}
	sum := 0
	for id, n := range s.Inboxes {
		if err := b.checkInboxCount(id, n); err != nil {
			return err
		}
		sum += n
	}
	if sum > s.Global {
		return fmt.Errorf("%w: inboxes sum %d exceeds global %d", ErrInvalidSnapshot, sum, s.Global)
	}
	return nil
}

func (b *Budget) checkInboxCount(id string, n int) error {
	if err := validInbox(id); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSnapshot, err)
	}
	if n < 0 || n > b.limits.PerInboxPerDay {
		return fmt.Errorf("%w: inbox count %d outside 0..%d", ErrInvalidSnapshot, n, b.limits.PerInboxPerDay)
	}
	return nil
}
