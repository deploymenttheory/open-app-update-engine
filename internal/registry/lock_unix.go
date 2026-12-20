//go:build darwin || linux

package registry

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func lockWriter(file *os.File) error {
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX); err != nil {
		return fmt.Errorf("lock release writer: %w", err)
	}
	return nil
}
