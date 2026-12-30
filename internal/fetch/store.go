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

// FileStore keeps the state in one file, readable by its owner only. A lock beside it
// makes each Update whole, across processes: the fetch program and the service share it.
type FileStore struct{ Path string }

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
	lock, err := os.OpenFile(filepath.Clean(s.Path+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("fetch: lock: %w", err)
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
	return s.write(after)
}

// read returns the document and its bytes; a missing file is an empty state.
func (s FileStore) read() (doc document, data []byte, err error) {
	doc.Version = stateVersion
	file, err := os.Open(filepath.Clean(s.Path))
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
func (s FileStore) write(data []byte) (err error) {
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
	if err := errors.Join(writeErr, temporary.Sync(), temporary.Close()); err != nil {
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
