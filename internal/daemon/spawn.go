package daemon

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/mathisarends/climago/internal/config"
	"github.com/mathisarends/climago/internal/state"
)

// Spawn starts `<this executable> daemon run` detached from the terminal,
// with its output appended to daemon.log, and returns its PID.
func Spawn() (int, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	logPath, err := config.Path(state.LogFile)
	if err != nil {
		return 0, err
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() { _ = logFile.Close() }()
	dir, err := config.Dir()
	if err != nil {
		return 0, err
	}

	cmd := exec.Command(exe, "daemon", "run")
	cmd.Dir = dir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = detached()
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("starting the daemon: %w", err)
	}
	pid := cmd.Process.Pid
	return pid, cmd.Process.Release()
}

// Kill ends the daemon with the given PID. The state file stays consistent
// because it is only ever replaced as a whole.
func Kill(pid int) error {
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return process.Kill()
}
