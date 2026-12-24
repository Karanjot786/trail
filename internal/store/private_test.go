//go:build unix

package store

import (
	"os"
	"path/filepath"
	"testing"
)

// The database and its backup hold visitors' data and the key that signs logins: other users of
// the machine cannot read them (#72). A mode that the owner chose stays.
func TestFilesAreForTheirOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Enqueue(pv("/", 1000))
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	dst, err := backup(t.Context(), s.db, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{path, path + "-wal", path + "-shm", dst} {
		fi, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", filepath.Base(f), fi.Mode())
		}
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
		t.Errorf("the mode was changed to %v", fi.Mode())
	}
}
