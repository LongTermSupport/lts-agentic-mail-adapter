package budget

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// maxStateBytes bounds the state file: MaxInboxes ids of MaxInboxIDLen bytes, escaped.
	maxStateBytes = 2 << 20
	stateVersion  = 1
)

// Store keeps the counters across restarts.
type Store interface {
	// Load returns the saved counters; found is false when none were ever saved.
	Load() (s Snapshot, found bool, err error)
	// Save replaces the saved counters.
	Save(s Snapshot) error
}

// Persisted is a Budget whose spend is saved before a job is allowed. It is safe for
// concurrent use. One process owns a store: two sharing it would overwrite each other.
type Persisted struct {
	mu     sync.Mutex
	budget *Budget
	store  Store
}

// Open returns the budget with the store's counters restored. A saved state the limits no
// longer allow (the caps were lowered during the day) is an error, not a fresh budget.
func Open(clock Clock, limits Limits, store Store) (*Persisted, error) {
	if store == nil {
		return nil, errors.New("budget: nil store")
	}
	b, err := New(clock, limits)
	if err != nil {
		return nil, err
	}
	s, found, err := store.Load()
	if err != nil {
		return nil, fmt.Errorf("budget: load: %w", err)
	}
	if found {
		if err := b.Restore(s); err != nil {
			return nil, err
		}
	}
	return &Persisted{budget: b, store: store}, nil
}

// Take spends one slot and saves the spend. When the save fails no job may run: the
// decision is empty and the slot stays spent in memory.
func (p *Persisted) Take(inbox string) (Decision, error) {
	if !utf8.ValidString(inbox) {
		return Decision{}, fmt.Errorf("%w: not UTF-8", ErrInvalidInbox)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	d, err := p.budget.Take(inbox)
	if err != nil || !d.Allowed {
		return d, err
	}
	if err := p.store.Save(p.budget.Snapshot()); err != nil {
		return Decision{}, fmt.Errorf("budget: save: %w", err)
	}
	return d, nil
}

// stateFile is the file's closed schema.
type stateFile struct {
	Version int            `json:"version"`
	Day     time.Time      `json:"day"`
	Global  int            `json:"global"`
	Inboxes map[string]int `json:"inboxes"`
}

// FileStore keeps the counters in one file. A missing file is a first run, so whoever
// can delete the file can reset the day.
type FileStore struct{ path string }

// NewFileStore returns a store on the file at the absolute path, in an existing directory.
func NewFileStore(path string) (*FileStore, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("budget: state path %q is not absolute", path)
	}
	return &FileStore{path: path}, nil
}

// Load reads the file; a missing file is no state.
func (s *FileStore) Load() (Snapshot, bool, error) {
	data, err := s.read()
	if errors.Is(err, fs.ErrNotExist) {
		return Snapshot{}, false, nil
	}
	if err != nil {
		return Snapshot{}, false, err
	}
	state, err := decodeState(data)
	if err != nil {
		return Snapshot{}, false, err
	}
	return Snapshot{Day: state.Day, Global: state.Global, Inboxes: state.Inboxes}, true, nil
}

// read returns at most one byte over the bound, so an oversize file is seen as one.
func (s *FileStore) read() (data []byte, err error) {
	f, err := os.Open(s.path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return io.ReadAll(io.LimitReader(f, maxStateBytes+1))
}

func decodeState(data []byte) (stateFile, error) {
	var state stateFile
	if len(data) > maxStateBytes {
		return state, fmt.Errorf("%w: state file over %d bytes", ErrInvalidSnapshot, maxStateBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&state); err != nil {
		return state, fmt.Errorf("%w: %w", ErrInvalidSnapshot, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return state, fmt.Errorf("%w: data after the state", ErrInvalidSnapshot)
	}
	if state.Version != stateVersion {
		return state, fmt.Errorf("%w: version %d, want %d", ErrInvalidSnapshot, state.Version, stateVersion)
	}
	return state, nil
}

// Save replaces the file atomically: a temporary file, synced, renamed over it, and the
// directory synced, so a crash leaves the old state or the new one.
func (s *FileStore) Save(snap Snapshot) error {
	data, err := json.Marshal(stateFile{Version: stateVersion, Day: snap.Day, Global: snap.Global, Inboxes: snap.Inboxes})
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return err
	}
	if err := errors.Join(writeSynced(tmp, data), tmp.Close()); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return syncDir(dir)
}

func writeSynced(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
