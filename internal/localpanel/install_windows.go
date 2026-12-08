//go:build windows

package localpanel

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// installUpdateBinary cannot replace a running EXE. The helper script does the
// move after the process exits.
func installUpdateBinary(newPath, _ string) error {
	return os.Chmod(newPath, 0o755)
}

func restartAgent(newPath, exe string) {
	script := filepath.Join(filepath.Dir(newPath), "apply-update.cmd")
	content := fmt.Sprintf(`@echo off
timeout /t 2 /nobreak >nul
move /y "%s" "%s" >nul
schtasks /run /tn "LM Relay Agent" >nul
del "%%~f0"
`, newPath, exe)
	if err := os.WriteFile(script, []byte(content), 0o700); err != nil {
		return
	}
	command := exec.Command("cmd.exe", "/C", script)
	command.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x00000008, // DETACHED_PROCESS
	}
	if err := command.Start(); err != nil {
		return
	}
	go func() {
		time.Sleep(time.Second)
		os.Exit(0)
	}()
}
