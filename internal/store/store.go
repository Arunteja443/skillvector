// Package store persists learner state as one JSON file per learner.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"skillvector/internal/learner"
)

// ErrNotFound is returned when no learner has the given ID.
var ErrNotFound = errors.New("store: learner not found")

var validID = regexp.MustCompile(`^[0-9a-f]{16}$`)

// Store is a directory of learner files. It is safe for concurrent use
// within one process.
//
// ponytail: one process-wide lock and whole-file rewrites. Fine for a local
// tool; move to SQLite if this ever serves more than a handful of learners.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open returns a store rooted at dir, creating it if needed.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	return &Store{dir: dir}, nil
}

// NewID returns a random, unguessable learner ID.
func NewID() string {
	b := make([]byte, 8)
	rand.Read(b) // never fails; see crypto/rand
	return hex.EncodeToString(b)
}

func (s *Store) path(id string) (string, error) {
	if !validID.MatchString(id) { // also keeps IDs from escaping the directory
		return "", ErrNotFound
	}
	return filepath.Join(s.dir, id+".json"), nil
}

func (s *Store) read(id string) (*learner.State, error) {
	p, err := s.path(id)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	var st learner.State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("store: learner %s is corrupt: %w", id, err)
	}
	return &st, nil
}

// write replaces the learner's file atomically: a crash leaves either the
// old state or the new one, never half of each.
func (s *Store) write(st *learner.State) error {
	p, err := s.path(st.ID)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	tmp, err := os.CreateTemp(s.dir, st.ID+".*.tmp")
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("store: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("store: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}

// Get returns a copy of the learner's state.
func (s *Store) Get(id string) (*learner.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(id)
}

// Create saves a new learner.
func (s *Store) Create(st *learner.State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.write(st)
}

// Update runs fn on the learner's state and saves the result. If fn returns
// an error nothing is saved, so a failed operation never leaves a partial
// change behind.
func (s *Store) Update(id string, fn func(*learner.State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.read(id)
	if err != nil {
		return err
	}
	if err := fn(st); err != nil {
		return err
	}
	return s.write(st)
}

// Delete removes a learner.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(id)
	if err != nil {
		return err
	}
	if err := os.Remove(p); errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	} else if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}

// List returns all learners sorted by name. Unreadable files are skipped.
func (s *Store) List() ([]*learner.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	var out []*learner.State
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		if st, err := s.read(id); err == nil {
			out = append(out, st)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
