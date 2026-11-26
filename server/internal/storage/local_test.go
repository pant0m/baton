package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestLocalPutOpenDelete(t *testing.T) {
	s, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := uuid.NewString() + "/" + uuid.NewString()
	n, err := s.Put(t.Context(), key, strings.NewReader("hello"))
	if err != nil || n != 5 {
		t.Fatalf("put = %d, %v", n, err)
	}
	f, err := s.Open(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Seek(1, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	if err != nil || string(b) != "ello" {
		t.Fatalf("read = %q, %v", b, err)
	}
	for range 2 {
		if err := s.Delete(t.Context(), key); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Open(t.Context(), key); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("open deleted file = %v", err)
	}
}

func TestLocalRejectsUnsafeKeys(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	const upper = "ABCDEF01-0000-4000-8000-000000000001"
	for _, key := range []string{upper + "/" + id, id + "/" + upper, "../x", "/abs", "a/b/c", "a/../b", "a\\b", "", id + "/" + id + "/..", id + "/" + "abcd"} {
		if _, err := s.Put(t.Context(), key, strings.NewReader("no")); err == nil {
			t.Errorf("put accepted %q", key)
		}
		if _, err := s.Open(t.Context(), key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("open %q = %v", key, err)
		}
		if err := s.Delete(t.Context(), key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("delete %q = %v", key, err)
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("storage directory = %v, %v", files, err)
	}
}

func TestLocalFilePermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "storage")
	s, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	ws, id := uuid.NewString(), uuid.NewString()
	if _, err := s.Put(t.Context(), ws+"/"+id, strings.NewReader("private")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{dir: 0700, filepath.Join(dir, ws): 0700, filepath.Join(dir, ws, id): 0600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode = %o, want %o", path, info.Mode().Perm(), want)
		}
	}
}
