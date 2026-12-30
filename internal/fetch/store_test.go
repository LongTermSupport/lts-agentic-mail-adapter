package fetch

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func queueFile(t *testing.T) FileStore {
	t.Helper()
	return FileStore{Path: filepath.Join(t.TempDir(), "queue.json")}
}

func update(t *testing.T, s Store, change func(*State)) State {
	t.Helper()
	var seen State
	if err := s.Update(func(state *State) error {
		change(state)
		seen = *state
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	return seen
}

// The programs that share the directory could plant a link to a file only another may open.
func TestALinkInPlaceOfAQueueFileIsNotFollowed(t *testing.T) {
	for _, suffix := range []string{"", ".lock"} {
		s := queueFile(t)
		elsewhere := filepath.Join(t.TempDir(), "elsewhere")
		if err := os.Symlink(elsewhere, s.Path+suffix); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		if err := s.Update(func(state *State) error { state.LastUID = 1; return nil }); err == nil {
			t.Errorf("%q: the link was followed", suffix)
		}
		if _, err := os.Stat(elsewhere); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%q: the link's target: %v", suffix, err)
		}
	}
}

func TestWhatIsChangedIsKeptAndPrivate(t *testing.T) {
	s := queueFile(t)
	if err := os.Chmod(filepath.Dir(s.Path), 0o700); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	update(t, s, func(state *State) {
		state.UIDValidity, state.LastUID = 7, 3
		state.Items = []Item{{ID: "7-3"}}
	})
	got := update(t, s, func(*State) {})
	if got.UIDValidity != 7 || got.LastUID != 3 || len(got.Items) != 1 || got.Items[0].ID != "7-3" {
		t.Fatalf("got %+v", got)
	}
	info, err := os.Stat(s.Path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v", info, err)
	}
}

// A directory its group may write is shared by the programs' users, and so are the files.
func TestInAGroupsDirectoryTheFilesAreTheGroupsToo(t *testing.T) {
	s := queueFile(t)
	if err := os.Chmod(filepath.Dir(s.Path), 0o770); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	for _, last := range []uint32{1, 2} {
		update(t, s, func(state *State) { state.LastUID = last })
		for _, path := range []string{s.Path, s.Path + ".lock"} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0o660 {
				t.Fatalf("%s: mode %v, %v", path, info, err)
			}
		}
	}
}

func TestAFailedChangeWritesNothing(t *testing.T) {
	s := queueFile(t)
	broken := errors.New("broken")
	if err := s.Update(func(state *State) error {
		state.LastUID = 9
		return broken
	}); !errors.Is(err, broken) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(s.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file: %v", err)
	}
}

func TestChangesAtOnceAreAllKept(t *testing.T) {
	s := queueFile(t)
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			if err := s.Update(func(state *State) error {
				state.LastUID++
				return nil
			}); err != nil {
				t.Errorf("Update: %v", err)
			}
		})
	}
	group.Wait()
	if got := update(t, s, func(*State) {}); got.LastUID != 20 {
		t.Fatalf("last %d", got.LastUID)
	}
}

func TestAFileThatCannotBeTrustedIsAnError(t *testing.T) {
	for name, content := range map[string]string{
		"not json":      "zz",
		"unknown field": `{"version":1,"state":{},"zz":1}`,
		"other version": `{"version":2,"state":{}}`,
		"trailing data": `{"version":1,"state":{}} {}`,
	} {
		s := queueFile(t)
		if err := os.WriteFile(s.Path, []byte(content), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		err := s.Update(func(*State) error { return nil })
		if !errors.Is(err, ErrState) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestARelativePathIsRefused(t *testing.T) {
	err := FileStore{Path: "queue.json"}.Update(func(*State) error { return nil })
	if !errors.Is(err, ErrState) {
		t.Fatalf("got %v", err)
	}
}
