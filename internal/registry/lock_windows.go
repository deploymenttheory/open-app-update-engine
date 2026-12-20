package registry

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func lockWriter(file *os.File) error {
	if err := windows.LockFileEx(
		windows.Handle(file.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK,
		0,
		1,
		0,
		&windows.Overlapped{},
	); err != nil {
		return fmt.Errorf("lock release writer: %w", err)
	}
	return nil
}
