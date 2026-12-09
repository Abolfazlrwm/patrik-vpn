//go:build !windows

package daemon

import "os"

// On Unix the key file is protected by ownership (root) and mode 0600 inside a
// 0700 directory; no additional encryption is applied.
func protect(data []byte) ([]byte, error) { return data, nil }

func unprotect(data []byte) ([]byte, error) { return data, nil }

func restrictToService(path string) error { return os.Chmod(path, 0o600) }

func allowLocalUsersRead(path string) error { return os.Chmod(path, 0o644) }
