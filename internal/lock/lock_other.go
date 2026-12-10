//go:build !unix

package lock

import (
	"errors"
	"os"
)

var errHeld = errors.New("held")

// lockFile does nothing: there is no lock on this system.
func lockFile(*os.File) error { return nil }
