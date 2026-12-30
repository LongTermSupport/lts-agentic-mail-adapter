package budget

import "errors"

// maxStateBytes bounds the state file: MaxInboxes ids of MaxInboxIDLen bytes, escaped.
const maxStateBytes = 2 << 20

var errNotBuilt = errors.New("budget: persistence is not built")

// Store keeps the counters across restarts.
type Store interface {
	// Load returns the saved counters; found is false when none were ever saved.
	Load() (s Snapshot, found bool, err error)
	// Save replaces the saved counters.
	Save(s Snapshot) error
}

// Persisted is a Budget whose spend is saved before a job is allowed.
type Persisted struct{}

// Open returns the budget with the store's counters restored.
func Open(_ Clock, _ Limits, _ Store) (*Persisted, error) { return nil, errNotBuilt }

// Take spends one slot and saves the spend.
func (p *Persisted) Take(_ string) (Decision, error) { return Decision{}, errNotBuilt }

// FileStore keeps the counters in one file.
type FileStore struct{}

// NewFileStore returns a store on the file at the absolute path.
func NewFileStore(_ string) (*FileStore, error) { return nil, errNotBuilt }

// Load reads the file; a missing file is no state.
func (s *FileStore) Load() (Snapshot, bool, error) { return Snapshot{}, false, errNotBuilt }

// Save replaces the file atomically.
func (s *FileStore) Save(_ Snapshot) error { return errNotBuilt }
