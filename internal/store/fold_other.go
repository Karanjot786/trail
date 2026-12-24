//go:build !unix

package store

import "os"

func freeBytes(string) (uint64, bool) { return 0, false }

func sqliteTempDir() string { return "." }

func sameDisk(string, string) bool { return true }

func lockFile(string, int) (*os.File, bool) { return nil, false }
