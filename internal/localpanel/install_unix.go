//go:build !windows

package localpanel

import (
	"os"
	"time"
)

// installUpdateBinary replaces the agent executable. On Unix a running binary
// can be replaced by rename; the process keeps the old inode until it exits.
func installUpdateBinary(newPath, exe string) error {
	if err := os.Chmod(newPath, 0o755); err != nil {
		return err
	}
	return os.Rename(newPath, exe)
}

// restartAgent exits so the service manager starts the new binary. The shipped
// unit uses Restart=always; a manually started agent simply stops.
func restartAgent(_, _ string) {
	go func() {
		time.Sleep(time.Second)
		os.Exit(0)
	}()
}
