package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The ledger is what makes an approval single-use: an attempt is on disk before the submission it
// records, a second use is refused after a restart too, and an attempt with no recorded outcome is
// tried again only on an approval given after it.

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func open(t *testing.T, path string) *Ledger {
	t.Helper()
	return openAt(t, path, t0)
}

// openAt opens the ledger at path at the given time, creating it first when it is not there.
func openAt(t *testing.T, path string, now time.Time) *Ledger {
	t.Helper()
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := Create(path); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}
	l, err := Open(path, now)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return l
}

func closeIt(t *testing.T, l *Ledger) {
	t.Helper()
	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func begin(t *testing.T, l *Ledger, a Attempt) {
	t.Helper()
	if err := l.Begin(a); err != nil {
		t.Fatalf("Begin(%+v): %v", a, err)
	}
}

func wantState(t *testing.T, l *Ledger, request string, want State) {
	t.Helper()
	got, err := l.State(request)
	if err != nil || got != want {
		t.Errorf("state of %s is %v, %v, want %v", request, got, err, want)
	}
}

// approved is an attempt of request on an approval given a minute before it.
func approved(request, approval string, at time.Time) Attempt {
	return Attempt{RequestID: request, ApprovalID: approval, ApprovedAt: at.Add(-time.Minute), Hash: "h", At: at}
}

func TestAnApprovalIsUsedOnceAcrossRequestsAndRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	l := open(t, path)
	begin(t, l, approved("$r1", "$a1", t0))
	for i := range 2 {
		if err := l.Begin(approved("$r2", "$a1", t0.Add(time.Hour))); !errors.Is(err, ErrApprovalUsed) {
			t.Errorf("round %d: another request on a used approval: %v", i, err)
		}
		later := approved("$r1", "$a1", t0.Add(time.Hour))
		later.ApprovedAt = t0.Add(time.Minute)
		if err := l.Begin(later); !errors.Is(err, ErrApprovalUsed) {
			t.Errorf("round %d: the same request on its used approval: %v", i, err)
		}
		closeIt(t, l)
		l = open(t, path)
	}
	wantState(t, l, "$r2", StateNew)
	closeIt(t, l)
}

func TestAnAttemptWithNoOutcomeNeedsAnApprovalGivenAfterIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	l := open(t, path)
	wantState(t, l, "$r", StateNew)
	begin(t, l, approved("$r", "$a1", t0))
	closeIt(t, l)
	l = open(t, path)
	defer closeIt(t, l)
	wantState(t, l, "$r", StateUnresolved)

	if err := l.Begin(Attempt{RequestID: "$r", Hash: "h", At: t0.Add(time.Hour)}); !errors.Is(err, ErrNeedsNewApproval) {
		t.Errorf("a retry with no approval: %v", err)
	}
	for name, given := range map[string]time.Time{"before the attempt": t0.Add(-time.Second), "at the attempt": t0} {
		a := Attempt{RequestID: "$r", ApprovalID: "$a2", ApprovedAt: given, Hash: "h", At: t0.Add(time.Hour)}
		if err := l.Begin(a); !errors.Is(err, ErrNeedsNewApproval) {
			t.Errorf("an approval given %s: %v", name, err)
		}
	}
	begin(t, l, Attempt{RequestID: "$r", ApprovalID: "$a2", ApprovedAt: t0.Add(time.Second), Hash: "h", At: t0.Add(time.Hour)})
}

func TestAnAttemptIsNotRepeatedWhileItRunsOrWithinTheClockDrift(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	l := open(t, path)
	begin(t, l, approved("$r", "$a1", t0))
	again := Attempt{RequestID: "$r", ApprovalID: "$a2", ApprovedAt: t0.Add(time.Hour), Hash: "h", At: t0.Add(time.Hour), Drift: time.Minute}
	if err := l.Begin(again); !errors.Is(err, ErrNeedsNewApproval) {
		t.Errorf("while the first attempt runs: %v", err)
	}
	if err := l.Ended("$r", t0.Add(2*time.Hour)); err != nil {
		t.Fatalf("Ended: %v", err)
	}
	// When it ended is on disk: a restart does not move it back to when it began.
	closeIt(t, l)
	l = open(t, path)
	defer closeIt(t, l)
	if err := l.Begin(again); !errors.Is(err, ErrNeedsNewApproval) {
		t.Errorf("an approval given before the attempt ended: %v", err)
	}
	again.ApprovedAt = t0.Add(2*time.Hour + time.Minute)
	if err := l.Begin(again); !errors.Is(err, ErrNeedsNewApproval) {
		t.Errorf("an approval within the drift: %v", err)
	}
	again.ApprovedAt = t0.Add(2*time.Hour + time.Minute + time.Second)
	begin(t, l, again)
}

func TestAttemptsWithNoApprovalAreLimitedByDayAcrossRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	l := open(t, path)
	auto := func(request string, at time.Time) Attempt {
		return Attempt{RequestID: request, Hash: "h", At: at, AutoPerDay: 1}
	}
	begin(t, l, auto("$r1", t0))
	closeIt(t, l)
	l = open(t, path)
	defer closeIt(t, l)
	if full, err := l.Full(auto("$r2", t0)); err != nil || !full {
		t.Errorf("Full = %t, %v", full, err)
	}
	if err := l.Begin(auto("$r2", t0.Add(time.Hour))); !errors.Is(err, ErrDayLimit) {
		t.Errorf("past the limit: %v", err)
	}
	begin(t, l, auto("$r3", t0.Add(24*time.Hour)))
}

func TestEachPatternIsLimitedByDayAcrossRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	l := open(t, path)
	auto := func(request string, patterns ...string) Attempt {
		a := Attempt{RequestID: request, Hash: "h", At: t0, AutoPerDay: 100}
		for _, p := range patterns {
			a.Caps = append(a.Caps, Cap{Pattern: p, PerDay: 1})
		}
		return a
	}
	// The same pattern twice counts once.
	begin(t, l, auto("$r1", "*@a.org", "*@a.org"))
	closeIt(t, l)
	l = open(t, path)
	defer closeIt(t, l)
	if err := l.Begin(auto("$r2", "*@b.org", "*@a.org")); !errors.Is(err, ErrDayLimit) {
		t.Errorf("past one pattern's limit: %v", err)
	}
	begin(t, l, auto("$r3", "*@b.org"))
}

func TestAnAttemptACrashCutOffEndsWhenTheLedgerIsNextOpened(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	l := open(t, path)
	begin(t, l, approved("$r", "$a1", t0))
	closeIt(t, l)
	closeIt(t, openAt(t, path, t0.Add(time.Hour)))
	// A later opening does not move the end.
	l = openAt(t, path, t0.Add(48*time.Hour))
	defer closeIt(t, l)
	again := Attempt{RequestID: "$r", ApprovalID: "$a2", ApprovedAt: t0.Add(30 * time.Minute), Hash: "h", At: t0.Add(49 * time.Hour)}
	if err := l.Begin(again); !errors.Is(err, ErrNeedsNewApproval) {
		t.Errorf("an approval given while the attempt may have run: %v", err)
	}
	again.ApprovedAt = t0.Add(time.Hour + time.Second)
	begin(t, l, again)
}

func TestAClockSteppingBackDoesNotMoveAnAttemptsEndEarlier(t *testing.T) {
	l := open(t, filepath.Join(t.TempDir(), "ledger"))
	defer closeIt(t, l)
	begin(t, l, approved("$r", "$a1", t0))
	if err := l.Ended("$r", t0.Add(-time.Hour)); err != nil {
		t.Fatalf("Ended: %v", err)
	}
	again := Attempt{RequestID: "$r", ApprovalID: "$a2", ApprovedAt: t0.Add(-time.Second), Hash: "h", At: t0.Add(time.Hour)}
	if err := l.Begin(again); !errors.Is(err, ErrNeedsNewApproval) {
		t.Errorf("an approval given before the attempt began: %v", err)
	}
}

func TestAFileThatIsNoLedgerIsLeftAsItIs(t *testing.T) {
	for name, text := range map[string]string{"empty": "", "a line cut short": "something else"} {
		path := filepath.Join(t.TempDir(), "file")
		appendRaw(t, path, text)
		if l, err := Open(path, t0); err == nil {
			t.Errorf("%s: it opened", name)
			closeIt(t, l)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != text {
			t.Errorf("%s: now %q, %v", name, after, err)
		}
	}
}

func TestOnlyCreateMakesALedger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	if _, err := Open(path, t0); err == nil {
		t.Error("a ledger that is not there opened")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("opening made the file: %v", err)
	}
	if err := Create(path); err != nil {
		t.Fatal(err)
	}
	if err := Create(path); err == nil {
		t.Error("a ledger that is there was created again")
	}
}

func TestConcurrentAttemptsTakeTheLastPlaceOnce(t *testing.T) {
	l := open(t, filepath.Join(t.TempDir(), "ledger"))
	defer closeIt(t, l)
	var group sync.WaitGroup
	var taken atomic.Int32
	for i := range 20 {
		group.Go(func() {
			err := l.Begin(Attempt{RequestID: "$r" + strconv.Itoa(i), Hash: "h", At: t0, AutoPerDay: 1})
			switch {
			case err == nil:
				taken.Add(1)
			case !errors.Is(err, ErrDayLimit):
				t.Errorf("Begin: %v", err)
			}
		})
	}
	group.Wait()
	if taken.Load() != 1 {
		t.Errorf("%d attempts took one place", taken.Load())
	}
}

func TestASentRequestIsNeverAttemptedAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	l := open(t, path)
	begin(t, l, Attempt{RequestID: "$r", Hash: "h", At: t0})
	if err := l.Sent("$r"); err != nil {
		t.Fatal(err)
	}
	closeIt(t, l)
	l = open(t, path)
	defer closeIt(t, l)
	wantState(t, l, "$r", StateSent)
	if err := l.Begin(approved("$r", "$a", t0.Add(time.Hour))); !errors.Is(err, ErrSent) {
		t.Errorf("a sent request on a new approval: %v", err)
	}
}

func TestAnUnusableAttemptIsRefusedAndRecordsNothing(t *testing.T) {
	l := open(t, filepath.Join(t.TempDir(), "ledger"))
	defer closeIt(t, l)
	for name, a := range map[string]Attempt{
		"no request":                  {Hash: "h", At: t0},
		"no hash":                     {RequestID: "$r", At: t0},
		"no time":                     {RequestID: "$r", Hash: "h"},
		"an approval of no time":      {RequestID: "$r", ApprovalID: "$a", Hash: "h", At: t0},
		"a request id not in UTF-8":   {RequestID: "$\xff", Hash: "h", At: t0},
		"an approval id not in UTF-8": {RequestID: "$r", ApprovalID: "$\xff", ApprovedAt: t0, Hash: "h", At: t0},
	} {
		if err := l.Begin(a); err == nil {
			t.Errorf("%s was recorded", name)
		}
	}
	if err := l.Sent("$r"); err == nil {
		t.Error("a request never attempted was recorded as sent")
	}
	wantState(t, l, "$r", StateNew)
}

func TestALineCutShortByACrashIsDroppedAndTheRestKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	l := open(t, path)
	begin(t, l, approved("$r1", "$a1", t0))
	closeIt(t, l)
	appendRaw(t, path, `{"v":1,"kind":"attempt","requ`)
	l = open(t, path)
	begin(t, l, approved("$r2", "$a2", t0))
	closeIt(t, l)
	l = open(t, path)
	defer closeIt(t, l)
	wantState(t, l, "$r1", StateUnresolved)
	wantState(t, l, "$r2", StateUnresolved)
}

func TestADamagedLedgerDoesNotOpen(t *testing.T) {
	good := `{"v":1,"kind":"attempt","request":"$r","approval":"$a","approved_at":"2026-01-02T03:03:05Z","hash":"h","at":"2026-01-02T03:04:05Z"}` + "\n"
	for name, text := range map[string]string{
		"not json":                 "rubbish\n",
		"an empty line":            "\n",
		"an unknown kind":          `{"v":1,"kind":"other","request":"$r"}` + "\n",
		"an unknown key":           `{"v":1,"kind":"sent","request":"$r","x":1}` + "\n",
		"another version":          strings.Replace(good, `"v":1`, `"v":2`, 1),
		"sent, never tried":        `{"v":1,"kind":"sent","request":"$r"}` + "\n",
		"an approval used twice":   good + good,
		"two values on one line":   strings.TrimSuffix(good, "\n") + "{}\n",
		"damage before good lines": "rubbish\n" + good,
	} {
		path := filepath.Join(t.TempDir(), "ledger")
		appendRaw(t, path, header+text)
		if l, err := Open(path, t0); err == nil {
			t.Errorf("%s: the ledger opened", name)
			closeIt(t, l)
		}
	}
	path := filepath.Join(t.TempDir(), "ledger")
	appendRaw(t, path, header+good)
	closeIt(t, open(t, path))
}

func TestOneProcessHoldsTheLedger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	l := open(t, path)
	if second, err := Open(path, t0); err == nil {
		t.Error("a second opener got the ledger while it was held")
		closeIt(t, second)
	}
	closeIt(t, l)
	closeIt(t, open(t, path))
}

func TestAFailedWriteStopsTheLedger(t *testing.T) {
	l := open(t, filepath.Join(t.TempDir(), "ledger"))
	if err := l.file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := l.Begin(approved("$r", "$a", t0)); err == nil {
		t.Fatal("an attempt that reached no disk was recorded")
	}
	if _, err := l.State("$r"); err == nil {
		t.Error("a ledger whose write failed still answers")
	}
	if err := l.Begin(approved("$r2", "$a2", t0)); err == nil {
		t.Error("a ledger whose write failed still records")
	}
	if err := l.Sent("$r"); err == nil {
		t.Error("a ledger whose write failed still records an outcome")
	}
}

func TestALedgerThatCannotBeOpenedIsAnError(t *testing.T) {
	if err := Create(filepath.Join(t.TempDir(), "missing", "ledger")); err == nil {
		t.Error("a ledger was made in a directory that is not there")
	}
}

func TestTheLedgerIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	closeIt(t, open(t, path))
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
}

func appendRaw(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
