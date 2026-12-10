// Package lock keeps two unified processes that run the torrent client from
// working on the same download folder and port at once.
package lock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrBusy is returned by Take when another process holds the lock.
var ErrBusy = errors.New("another unified (serve, run or get) is running; stop it first")

// Take locks dir/unified.lock for as long as the process lives, or until the
// returned release func is called. It does not wait: if another process has
// the lock, it fails at once with ErrBusy. The OS drops the lock when the
// process exits, however it exits, so a crash leaves nothing to clean up.
// Where the system has no file locks, it always succeeds.
func Take(dir string) (release func(), err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "unified.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		if errors.Is(err, errHeld) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("locking %s: %w", f.Name(), err)
	}
	return func() { f.Close() }, nil
}
