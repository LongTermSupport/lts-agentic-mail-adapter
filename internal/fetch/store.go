package fetch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

const (
	// stateVersion is the queue file's format.
	stateVersion = 1
	// maxStateBytes bounds the queue file.
	maxStateBytes = 256 << 20
)

// ErrState means the queue file cannot be used; it is never replaced by an empty queue.
var ErrState = errors.New("fetch: the queue file is not usable")

// FileStore keeps the state in one file. A lock beside it makes each Update whole, across
// processes: the fetch program, the service and post share it. The files are their owner's
// alone, or their group's too when the directory is one its group may write, which is how
// programs run by different users share them.
type FileStore struct{ Path string }

// mode is what the queue's files are to be, by the directory they are in.
func (s FileStore) mode() (fs.FileMode, error) {
	info, err := os.Stat(filepath.Dir(s.Path))
	if err != nil {
		return 0, fmt.Errorf("fetch: directory: %w", err)
	}
	if info.Mode().Perm()&0o020 != 0 {
		return 0o660, nil
	}
	return 0o600, nil
}

// lockFile opens the lock. Its maker sets the mode, whatever the umask took off; another
// user can only open it.
func (s FileStore) lockFile(mode fs.FileMode) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Clean(s.Path+".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, mode)
	if err != nil {
		return nil, fmt.Errorf("fetch: lock: %w", err)
	}
	info, err := lock.Stat()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("fetch: lock: %w", err), lock.Close())
	}
	if owner, known := info.Sys().(*syscall.Stat_t); known && int(owner.Uid) == os.Geteuid() && info.Mode().Perm() != mode {
		if err := lock.Chmod(mode); err != nil {
			return nil, errors.Join(fmt.Errorf("fetch: lock: %w", err), lock.Close())
		}
	}
	return lock, nil
}

type document struct {
	Version int   `json:"version"`
	State   State `json:"state"`
}

// Update reads the state, lets change alter it and writes it back atomically. Nothing is
// written when change fails or alters nothing.
func (s FileStore) Update(change func(*State) error) (err error) {
	if !filepath.IsAbs(s.Path) {
		return fmt.Errorf("%w: the path is not absolute", ErrState)
	}
	mode, err := s.mode()
	if err != nil {
		return err
	}
	lock, err := s.lockFile(mode)
	if err != nil {
		return err
	}
	// Closing releases the lock.
	defer func() { err = errors.Join(err, lock.Close()) }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("fetch: lock: %w", err)
	}
	doc, before, err := s.read()
	if err != nil {
		return err
	}
	if err := change(&doc.State); err != nil {
		return err
	}
	after, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("fetch: encode: %w", err)
	}
	if bytes.Equal(before, after) {
		return nil
	}
	return s.write(after, mode)
}

// read returns the document and its bytes; a missing file is an empty state.
func (s FileStore) read() (doc document, data []byte, err error) {
	doc.Version = stateVersion
	file, err := os.OpenFile(filepath.Clean(s.Path), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return doc, nil, nil
	}
	if err != nil {
		return doc, nil, fmt.Errorf("fetch: open: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	data, err = io.ReadAll(io.LimitReader(file, maxStateBytes+1))
	if err != nil {
		return doc, nil, fmt.Errorf("fetch: read: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	// The decode error could repeat mail text, so it is not passed on.
	if decodeErr := decoder.Decode(&doc); decodeErr != nil || len(data) > maxStateBytes || doc.Version != stateVersion {
		return doc, nil, ErrState
	}
	if _, tail := decoder.Token(); !errors.Is(tail, io.EOF) {
		return doc, nil, ErrState
	}
	return doc, data, nil
}

// write replaces the file: a new one is written and synced, renamed over it, and the
// directory synced.
func (s FileStore) write(data []byte, mode fs.FileMode) (err error) {
	if len(data) > maxStateBytes {
		return fmt.Errorf("%w: over %d bytes", ErrState, maxStateBytes)
	}
	directory := filepath.Dir(s.Path)
	temporary, err := os.CreateTemp(directory, ".queue-*")
	if err != nil {
		return fmt.Errorf("fetch: create: %w", err)
	}
	defer func() {
		// Gone already after a successful rename.
		if removeErr := os.Remove(temporary.Name()); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}()
	_, writeErr := temporary.Write(data)
	if err := errors.Join(writeErr, temporary.Chmod(mode), temporary.Sync(), temporary.Close()); err != nil {
		return fmt.Errorf("fetch: write: %w", err)
	}
	if err := os.Rename(temporary.Name(), s.Path); err != nil {
		return fmt.Errorf("fetch: rename: %w", err)
	}
	parent, err := os.Open(filepath.Clean(directory))
	if err != nil {
		return fmt.Errorf("fetch: directory: %w", err)
	}
	if err := errors.Join(parent.Sync(), parent.Close()); err != nil {
		return fmt.Errorf("fetch: directory: %w", err)
	}
	return nil
}
