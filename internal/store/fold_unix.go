//go:build unix

package store

import (
	"os"
	"syscall"
)

// freeBytes reports the free space on the volume holding dir.
func freeBytes(dir string) (uint64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, false
	}
	return uint64(st.Bavail) * uint64(st.Bsize), true
}

// sqliteTempDir is where SQLite puts the temporary database of a VACUUM: the first of its list that is a
// directory this process may write to.
func sqliteTempDir() string {
	for _, d := range []string{os.Getenv("SQLITE_TMPDIR"), os.Getenv("TMPDIR"), "/var/tmp", "/usr/tmp", "/tmp"} {
		if fi, err := os.Stat(d); d != "" && err == nil && fi.IsDir() && syscall.Access(d, 3) == nil { // W_OK|X_OK
			return d
		}
	}
	return "."
}

// sameDisk reports whether both directories use one volume's space. In a container the temp directory and the data
// volume are separate devices that mostly share the host's disk: then both report the same size and free blocks.
func sameDisk(a, b string) bool {
	var sa, sb syscall.Stat_t
	if syscall.Stat(a, &sa) == nil && syscall.Stat(b, &sb) == nil && sa.Dev == sb.Dev {
		return true
	}
	var fa, fb syscall.Statfs_t
	return syscall.Statfs(a, &fa) == nil && syscall.Statfs(b, &fb) == nil && fa.Blocks == fb.Blocks && fa.Bfree == fb.Bfree
}

// lockFile takes an exclusive lock on the file at path for the life of this process. held is true when another
// process has it. The kernel drops the lock with the process, so a crash leaves none behind.
func lockFile(path string, flags int) (f *os.File, held bool) {
	f, err := os.OpenFile(path, flags|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err == syscall.EWOULDBLOCK
	}
	return f, false
}
