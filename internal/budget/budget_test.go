package budget

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeClock) set(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = t
}

var noon = time.Date(2026, time.March, 10, 12, 0, 0, 0, time.UTC)

func withClock(t *testing.T, c *fakeClock, l Limits) *Budget {
	t.Helper()
	b, err := New(c, l)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return b
}

func plain(t *testing.T, l Limits) *Budget {
	t.Helper()
	return withClock(t, &fakeClock{now: noon}, l)
}

func mustTake(t *testing.T, b *Budget, inbox string) Decision {
	t.Helper()
	d, err := b.Take(inbox)
	if err != nil {
		t.Fatalf("Take(%q): %v", inbox, err)
	}
	return d
}

func TestNewRejectsInvalidLimits(t *testing.T) {
	bad := map[string]Limits{
		"zero per day":       {PerDay: 0, PerInboxPerDay: 1},
		"negative per day":   {PerDay: -1, PerInboxPerDay: 1},
		"zero per inbox":     {PerDay: 5, PerInboxPerDay: 0},
		"negative per inbox": {PerDay: 5, PerInboxPerDay: -2},
		"inbox above total":  {PerDay: 5, PerInboxPerDay: 6},
		"negative reserve":   {PerDay: 5, PerInboxPerDay: 2, Reserve: -1},
		"reserve is all":     {PerDay: 5, PerInboxPerDay: 2, Reserve: 5},
		"day over table":     {PerDay: MaxInboxes + 1, PerInboxPerDay: 1},
		"inbox takes all":    {PerDay: 1, PerInboxPerDay: 1},
		"inbox eats reserve": {PerDay: 5, PerInboxPerDay: 3, Reserve: 2},
	}
	for name, l := range bad {
		if _, err := New(&fakeClock{now: noon}, l); !errors.Is(err, ErrInvalidLimits) {
			t.Errorf("%s: want ErrInvalidLimits, got %v", name, err)
		}
	}
	if _, err := New(nil, Limits{PerDay: 5, PerInboxPerDay: 2}); err == nil {
		t.Error("nil clock must be an error")
	}
}

func TestTakeSpendsBothAndReportsRemaining(t *testing.T) {
	b := plain(t, Limits{PerDay: 5, PerInboxPerDay: 2})
	d := mustTake(t, b, "a")
	if !d.Allowed || d.Reason != ReasonAllowed || d.InboxRemaining != 1 || d.GlobalRemaining != 4 {
		t.Fatalf("unexpected decision %+v", d)
	}
}

func TestInboxSpentRefusesWithoutSpendingGlobal(t *testing.T) {
	b := plain(t, Limits{PerDay: 5, PerInboxPerDay: 2})
	mustTake(t, b, "a")
	mustTake(t, b, "a")
	d := mustTake(t, b, "a")
	if d.Allowed || d.Reason != ReasonInboxSpent || d.GlobalRemaining != 3 {
		t.Fatalf("unexpected decision %+v", d)
	}
	if got := b.Snapshot().Global; got != 2 {
		t.Fatalf("global spent %d, want 2", got)
	}
}

func TestGlobalSpentRefusesWithoutSpendingInbox(t *testing.T) {
	b := plain(t, Limits{PerDay: 2, PerInboxPerDay: 1})
	mustTake(t, b, "a")
	mustTake(t, b, "b")
	d := mustTake(t, b, "c")
	if d.Allowed || d.Reason != ReasonGlobalSpent {
		t.Fatalf("unexpected decision %+v", d)
	}
	if _, ok := b.Snapshot().Inboxes["c"]; ok {
		t.Fatal("a refused inbox must not enter the table")
	}
}

func TestReserveLeavesRoomForAQuietInbox(t *testing.T) {
	b := plain(t, Limits{PerDay: 10, PerInboxPerDay: 6, Reserve: 3})
	allowed := 0
	for _, id := range []string{"flood-1", "flood-2"} {
		for i := 0; i < 20; i++ {
			if mustTake(t, b, id).Allowed {
				allowed++
			}
		}
	}
	if allowed != 7 {
		t.Fatalf("flooding inbox took %d, want 7", allowed)
	}
	d := mustTake(t, b, "quiet")
	if !d.Allowed || d.Reason != ReasonAllowed {
		t.Fatalf("quiet inbox refused: %+v", d)
	}
}

func TestDayRollsAtUTCMidnight(t *testing.T) {
	c := &fakeClock{now: time.Date(2026, time.March, 10, 23, 59, 59, 0, time.UTC)}
	b := withClock(t, c, Limits{PerDay: 2, PerInboxPerDay: 1})
	mustTake(t, b, "a")
	if mustTake(t, b, "a").Allowed {
		t.Fatal("same day must be spent")
	}
	c.set(time.Date(2026, time.March, 11, 0, 0, 0, 0, time.UTC))
	if !mustTake(t, b, "a").Allowed {
		t.Fatal("new UTC day must refill")
	}
}

func TestDayUsesUTCNotClockZone(t *testing.T) {
	zone := time.FixedZone("plus5", 5*3600)
	c := &fakeClock{now: time.Date(2026, time.March, 11, 3, 0, 0, 0, zone)} // 22:00 UTC on the 10th
	b := withClock(t, c, Limits{PerDay: 2, PerInboxPerDay: 1})
	mustTake(t, b, "a")
	c.set(time.Date(2026, time.March, 11, 4, 0, 0, 0, zone)) // 23:00 UTC still the 10th
	if mustTake(t, b, "a").Allowed {
		t.Fatal("local midnight must not roll the day")
	}
}

func TestClockGoingBackwardsNeverRefunds(t *testing.T) {
	c := &fakeClock{now: time.Date(2026, time.March, 11, 1, 0, 0, 0, time.UTC)}
	b := withClock(t, c, Limits{PerDay: 2, PerInboxPerDay: 1})
	mustTake(t, b, "a")
	c.set(time.Date(2026, time.March, 10, 1, 0, 0, 0, time.UTC))
	if mustTake(t, b, "a").Allowed {
		t.Fatal("earlier day must not refill")
	}
	c.set(time.Date(2026, time.March, 11, 2, 0, 0, 0, time.UTC))
	if mustTake(t, b, "a").Allowed {
		t.Fatal("return to the day must not refill either")
	}
}

func TestInboxIDsAreBounded(t *testing.T) {
	b := plain(t, Limits{PerDay: 5, PerInboxPerDay: 2})
	for _, id := range []string{"", strings.Repeat("x", MaxInboxIDLen+1)} {
		if _, err := b.Take(id); !errors.Is(err, ErrInvalidInbox) {
			t.Errorf("len %d: want ErrInvalidInbox, got %v", len(id), err)
		}
	}
	if _, err := b.Take(strings.Repeat("x", MaxInboxIDLen)); err != nil {
		t.Errorf("max length must be accepted: %v", err)
	}
}

func TestInboxTableIsBounded(t *testing.T) {
	b := plain(t, Limits{PerDay: MaxInboxes, PerInboxPerDay: 1})
	for i := 0; i < MaxInboxes; i++ {
		mustTake(t, b, "i"+strconv.Itoa(i))
	}
	d, err := b.Take("one-too-many")
	if err != nil || d.Allowed || d.Reason != ReasonGlobalSpent {
		t.Fatalf("a spent day must say global-spent before it says too many inboxes: %+v, %v", d, err)
	}
	if _, err := b.Take("i0"); err != nil {
		t.Fatalf("a known inbox must still work: %v", err)
	}
}

func TestFullTableWithRoomLeftIsAnError(t *testing.T) {
	b := plain(t, Limits{PerDay: MaxInboxes, PerInboxPerDay: 1})
	idle := map[string]int{}
	for i := 0; i < MaxInboxes; i++ {
		idle["i"+strconv.Itoa(i)] = 0
	}
	if err := b.Restore(Snapshot{Day: utcDay(b.clock.Now()), Inboxes: idle}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Take("one-too-many"); !errors.Is(err, ErrTooManyInboxes) {
		t.Fatalf("want ErrTooManyInboxes, got %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	l := Limits{PerDay: 5, PerInboxPerDay: 2}
	b := plain(t, l)
	mustTake(t, b, "a")
	mustTake(t, b, "a")
	snap := b.Snapshot()
	snap.Inboxes["a"] = 99 // a caller's copy must not alias the budget
	if b.Snapshot().Inboxes["a"] != 2 {
		t.Fatal("snapshot aliases internal state")
	}
	snap.Inboxes["a"] = 2
	b2 := plain(t, l)
	if err := b2.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if d := mustTake(t, b2, "a"); d.Allowed || d.Reason != ReasonInboxSpent {
		t.Fatalf("restored counters not honoured: %+v", d)
	}
}

func TestRestoreRejectsInconsistentSnapshots(t *testing.T) {
	b := plain(t, Limits{PerDay: 5, PerInboxPerDay: 2})
	day := time.Date(2026, time.March, 10, 0, 0, 0, 0, time.UTC)
	bad := map[string]Snapshot{
		"spent on no day":     {Global: 1},
		"an inbox on no day":  {Inboxes: map[string]int{"a": 1}},
		"negative global":     {Day: day, Global: -1},
		"global over cap":     {Day: day, Global: 6},
		"inbox over cap":      {Day: day, Global: 3, Inboxes: map[string]int{"a": 3}},
		"negative inbox":      {Day: day, Global: 1, Inboxes: map[string]int{"a": -1}},
		"sum over global":     {Day: day, Global: 1, Inboxes: map[string]int{"a": 2}},
		"empty inbox id":      {Day: day, Global: 1, Inboxes: map[string]int{"": 1}},
		"day not at midnight": {Day: noon},
		"day far ahead":       {Day: time.Date(2026, time.March, 12, 0, 0, 0, 0, time.UTC)},
	}
	for name, s := range bad {
		if err := b.Restore(s); !errors.Is(err, ErrInvalidSnapshot) {
			t.Errorf("%s: want ErrInvalidSnapshot, got %v", name, err)
		}
	}
}

func TestRestoreAcceptsTomorrowButNoLater(t *testing.T) {
	b := plain(t, Limits{PerDay: 5, PerInboxPerDay: 2})
	if err := b.Restore(Snapshot{Day: time.Date(2026, time.March, 11, 0, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("one day ahead must be accepted: %v", err)
	}
}

func TestConcurrentTakesNeverOverspend(t *testing.T) {
	b := plain(t, Limits{PerDay: 50, PerInboxPerDay: 10})
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for g := 0; g < 20; g++ {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				d, err := b.Take(id)
				if err != nil {
					t.Error(err)
					return
				}
				if d.Allowed {
					mu.Lock()
					allowed++
					mu.Unlock()
				}
			}
		}("in" + strconv.Itoa(g))
	}
	wg.Wait()
	if allowed != 50 {
		t.Fatalf("allowed %d, want exactly 50", allowed)
	}
}
