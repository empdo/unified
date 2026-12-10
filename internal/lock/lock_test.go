//go:build unix

package lock

import (
	"errors"
	"testing"
)

func TestSecondTakeFailsUntilReleased(t *testing.T) {
	dir := t.TempDir()
	release, err := Take(dir)
	if err != nil {
		t.Fatal(err)
	}
	// flock on a second open file description conflicts even in one process.
	if _, err := Take(dir); !errors.Is(err, ErrBusy) {
		t.Fatalf("second Take = %v, want ErrBusy", err)
	}
	release()
	again, err := Take(dir)
	if err != nil {
		t.Fatalf("Take after release: %v", err)
	}
	again()
}
