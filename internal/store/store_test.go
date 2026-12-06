package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"skillvector/internal/learner"
)

func TestStateSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st := learner.New(NewID(), "Ada")
	if err := s.Create(st); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(st.ID, func(l *learner.State) error { l.MinutesPerDay = 45; return nil }); err != nil {
		t.Fatal(err)
	}

	reopened, _ := Open(dir) // a new process would do exactly this
	got, err := reopened.Get(st.ID)
	if err != nil || got.Name != "Ada" || got.MinutesPerDay != 45 {
		t.Errorf("got %+v, %v", got, err)
	}
	if list, _ := reopened.List(); len(list) != 1 {
		t.Errorf("List returned %d learners", len(list))
	}
}

func TestFailedUpdateSavesNothing(t *testing.T) {
	s, _ := Open(t.TempDir())
	st := learner.New(NewID(), "Ada")
	s.Create(st)
	boom := errors.New("boom")
	err := s.Update(st.ID, func(l *learner.State) error { l.Name = "Mallory"; return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if got, _ := s.Get(st.ID); got.Name != "Ada" {
		t.Errorf("failed update was saved: %q", got.Name)
	}
}

func TestIDsCannotEscapeTheDirectory(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "..", "secret.json"), []byte(`{}`), 0o600)
	s, _ := Open(dir)
	for _, id := range []string{"../secret", "", "ABCDEF0123456789", "0123456789abcdef0"} {
		if _, err := s.Get(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) err = %v; want ErrNotFound", id, err)
		}
	}
	if err := s.Delete("0123456789abcdef"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete of a missing learner: %v", err)
	}
}
