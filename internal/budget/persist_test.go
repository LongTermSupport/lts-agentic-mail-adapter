package budget

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// memStore is a Store in memory that can be told to fail.
type memStore struct {
	saved   Snapshot
	found   bool
	saves   int
	loadErr error
	saveErr error
}

func (m *memStore) Load() (Snapshot, bool, error) { return m.saved, m.found, m.loadErr }

func (m *memStore) Save(s Snapshot) error {
	if m.saveErr != nil {
		return m.saveErr
	}
	m.saved, m.found = s, true
	m.saves++
	return nil
}

var testLimits = Limits{PerDay: 5, PerInboxPerDay: 2}

func opened(t *testing.T, s Store) *Persisted {
	t.Helper()
	p, err := Open(&fakeClock{now: noon}, testLimits, s)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return p
}

func take(t *testing.T, p *Persisted, inbox string) Decision {
	t.Helper()
	d, err := p.Take(inbox)
	if err != nil {
		t.Fatalf("Take(%q): %v", inbox, err)
	}
	return d
}

func TestPersistedSpendSurvivesARestart(t *testing.T) {
	m := &memStore{}
	p := opened(t, m)
	take(t, p, "a")
	take(t, p, "a")
	if d := take(t, opened(t, m), "a"); d.Allowed || d.Reason != ReasonInboxSpent {
		t.Fatalf("a restart forgot the spend: %+v", d)
	}
}

func TestPersistedSavesOnlyWhatWasSpent(t *testing.T) {
	m := &memStore{}
	p := opened(t, m)
	take(t, p, "a")
	take(t, p, "a")
	take(t, p, "a")
	if m.saves != 2 {
		t.Fatalf("saves %d, want 2: a refusal spends nothing", m.saves)
	}
}

func TestPersistedRefusesTheJobWhenTheSpendCannotBeSaved(t *testing.T) {
	broken := errors.New("disk full")
	m := &memStore{saveErr: broken}
	p := opened(t, m)
	d, err := p.Take("a")
	if !errors.Is(err, broken) || d.Allowed {
		t.Fatalf("want the save error and no permission, got %+v, %v", d, err)
	}
	m.saveErr = nil
	if d := take(t, p, "a"); !d.Allowed || d.InboxRemaining != 0 {
		t.Fatalf("the unsaved slot must stay spent: %+v", d)
	}
}

func TestPersistedPassesOnAnInvalidInbox(t *testing.T) {
	p := opened(t, &memStore{})
	for _, id := range []string{"", "bad\xffid"} {
		if _, err := p.Take(id); !errors.Is(err, ErrInvalidInbox) {
			t.Errorf("%q: want ErrInvalidInbox, got %v", id, err)
		}
	}
}

func TestOpenFailsOnABadStoreOrState(t *testing.T) {
	clock := &fakeClock{now: noon}
	broken := errors.New("unreadable")
	if _, err := Open(clock, testLimits, &memStore{loadErr: broken}); !errors.Is(err, broken) {
		t.Errorf("load error: got %v", err)
	}
	over := &memStore{saved: Snapshot{Global: 99}, found: true}
	if _, err := Open(clock, testLimits, over); !errors.Is(err, ErrInvalidSnapshot) {
		t.Errorf("state over the caps: got %v", err)
	}
	if _, err := Open(clock, testLimits, nil); err == nil {
		t.Error("nil store must be an error")
	}
	if _, err := Open(clock, Limits{}, &memStore{}); !errors.Is(err, ErrInvalidLimits) {
		t.Errorf("bad limits: got %v", err)
	}
}

func fileStore(t *testing.T, path string) *FileStore {
	t.Helper()
	s, err := NewFileStore(path)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	return s
}

func TestNewFileStoreNeedsAnAbsolutePath(t *testing.T) {
	for _, path := range []string{"", "budget.json"} {
		if _, err := NewFileStore(path); err == nil {
			t.Errorf("%q must be refused", path)
		}
	}
}

func TestFileStoreWithNoFileHasNoState(t *testing.T) {
	_, found, err := fileStore(t, filepath.Join(t.TempDir(), "budget.json")).Load()
	if found || err != nil {
		t.Fatalf("found %v, err %v", found, err)
	}
}

func TestFileStoreRoundTripLeavesOnePrivateFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "budget.json")
	want := Snapshot{Day: time.Date(2026, time.March, 10, 0, 0, 0, 0, time.UTC), Global: 2, Inboxes: map[string]int{"a": 2}}
	s := fileStore(t, path)
	for range 2 {
		if err := s.Save(want); err != nil {
			t.Fatalf("Save: %v", err)
		}
	}
	got, found, err := fileStore(t, path).Load()
	if err != nil || !found || !got.Day.Equal(want.Day) || got.Global != 2 || got.Inboxes["a"] != 2 {
		t.Fatalf("got %+v, %v, %v", got, found, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("want one file, got %v, %v", entries, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("want mode 0600, got %v, %v", info, err)
	}
}

func TestFileStoreRefusesABadFile(t *testing.T) {
	const day = `"day":"2026-03-10T00:00:00Z"`
	bad := map[string]string{
		"empty":         "",
		"not json":      "budget",
		"unknown key":   `{"version":1,` + day + `,"global":0,"inboxes":{},"extra":1}`,
		"no version":    `{` + day + `,"global":0,"inboxes":{}}`,
		"other version": `{"version":2,` + day + `,"global":0,"inboxes":{}}`,
		"trailing data": `{"version":1,` + day + `,"global":0,"inboxes":{}}{}`,
		"too large":     strings.Repeat(" ", maxStateBytes+1),
	}
	for name, content := range bad {
		path := filepath.Join(t.TempDir(), "budget.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := fileStore(t, path).Load(); !errors.Is(err, ErrInvalidSnapshot) {
			t.Errorf("%s: want ErrInvalidSnapshot, got %v", name, err)
		}
	}
}

func TestFileStoreReportsFilesystemErrors(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := fileStore(t, dir).Load(); err == nil {
		t.Error("loading a directory must fail")
	}
	missing := fileStore(t, filepath.Join(dir, "no-such-dir", "budget.json"))
	if err := missing.Save(Snapshot{}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("save into a missing directory: got %v", err)
	}
	taken := filepath.Join(dir, "taken")
	if err := os.MkdirAll(filepath.Join(taken, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fileStore(t, taken).Save(Snapshot{}); err == nil {
		t.Error("renaming over a directory must fail")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("a failed save left a temporary file: %v, %v", entries, err)
	}
}
