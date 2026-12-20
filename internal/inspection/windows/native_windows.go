//go:build windows

package windows

import (
	"bytes"
	"context"
	_ "embed"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"

	"github.com/deploymenttheory/open-app-update-engine/internal/collection"
)

// Only fixed property names are used in queries. The file path is always data.
// Mode zero is read-only. Neither an installation session nor an action is run.
//
//go:embed inspect.ps1
var inspectMSI string

type bounded struct{ buffer bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > 128<<10 {
		return 0, io.ErrShortBuffer
	}
	_, _ = b.buffer.Write(p)
	return len(p), nil
}

func Native(ctx context.Context, path string) ([]byte, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, errNative
	}
	tool := filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(
		ctx,
		tool,
		"-NoLogo",
		"-NoProfile",
		"-NonInteractive",
		"-Command",
		inspectMSI,
	)
	cmd.Env = append(os.Environ(), "REGISTRYCTL_MSI="+path)
	cmd.WaitDelay = 2 * time.Second
	var out bounded
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if cmd.ProcessState != nil {
			switch cmd.ProcessState.ExitCode() {
			case 41:
				return nil, collection.ErrDatabase
			case 42:
				return nil, collection.ErrSignature
			}
		}
		return nil, errNative
	}
	return out.buffer.Bytes(), nil
}
