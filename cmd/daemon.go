package cmd

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/mathisarends/climago/internal/config"
	"github.com/mathisarends/climago/internal/daemon"
	"github.com/mathisarends/climago/internal/state"
	"github.com/spf13/cobra"
)

// These are vars so tests can run the daemon in-process instead of spawning
// and killing real processes.
var (
	runDaemon   = daemon.Run
	spawnDaemon = daemon.Spawn
	killDaemon  = daemon.Kill
	daemonWait  = 5 * time.Second
)

func newDaemonCmd() *cobra.Command {
	return group("daemon", "Run the background process that records sensor readings",
		daemonStartCmd(), daemonStopCmd(), daemonStatusCmd(), daemonRunCmd())
}

type daemonStatus struct {
	Running     bool       `json:"running"`
	PID         *int       `json:"pid"`
	Connected   bool       `json:"connected"`
	StartedAt   *time.Time `json:"started_at"`
	HeartbeatAt *time.Time `json:"heartbeat_at"`
	BrokerURL   *string    `json:"broker_url"`
	BaseTopic   *string    `json:"base_topic"`
	BridgeState *string    `json:"bridge_state"`
	Sensors     int        `json:"sensors"`
	LastError   *string    `json:"last_error"`
	StatePath   string     `json:"state_path"`
	LogPath     string     `json:"log_path"`
}

func daemonStatusCmd() *cobra.Command {
	return leaf(effectRead, &cobra.Command{
		Use:   "status",
		Short: "Whether the daemon runs, is connected, and when it last wrote",
		Long: `Whether the daemon runs, is connected to the broker, and when it last wrote
its state file.

A running daemon rewrites the state file at least every 30 seconds, so an
older heartbeat_at means it hangs. Without a running daemon, the fields
describe its last run and pid is null.`,
		Example: "  climago daemon status --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			status, err := loadDaemonStatus()
			if err != nil {
				return err
			}
			return writeRead(cmd, status, status.text())
		},
	})
}

func loadDaemonStatus() (daemonStatus, error) {
	statePath, err := state.Path()
	if err != nil {
		return daemonStatus{}, err
	}
	logPath, err := config.Path(state.LogFile)
	if err != nil {
		return daemonStatus{}, err
	}
	status := daemonStatus{StatePath: statePath, LogPath: logPath}
	if status.Running, err = state.Running(); err != nil {
		return status, err
	}
	st, err := state.Load()
	if errors.Is(err, state.ErrNoState) {
		return status, nil
	}
	if err != nil {
		return status, err
	}
	d := st.Daemon
	if status.Running {
		status.PID = &d.PID
		status.Connected = d.Connected
	}
	status.StartedAt = &d.StartedAt
	status.HeartbeatAt = &d.HeartbeatAt
	status.BrokerURL = &d.BrokerURL
	status.BaseTopic = &d.BaseTopic
	status.BridgeState = nonEmpty(d.BridgeState)
	status.LastError = nonEmpty(d.LastError)
	status.Sensors = len(st.Sensors)
	return status, nil
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s daemonStatus) text() string {
	if !s.Running {
		text := "The daemon is not running. Start it with `climago daemon start`."
		if s.HeartbeatAt != nil {
			text += fmt.Sprintf("\nIts last run wrote %s at %s.", s.StatePath, s.HeartbeatAt.Local().Format(time.DateTime))
		}
		return text
	}
	connection := "not connected to " + *s.BrokerURL
	if s.Connected {
		connection = "connected to " + *s.BrokerURL
	}
	text := fmt.Sprintf("The daemon (PID %d) is running, %s, base topic %s.\n%d sensors, last write %s ago.",
		*s.PID, connection, *s.BaseTopic, s.Sensors, humanAge(now().Sub(*s.HeartbeatAt)))
	if s.BridgeState != nil {
		text += "\nZigbee2MQTT bridge: " + *s.BridgeState + "."
	}
	if s.LastError != nil {
		text += "\nLast error: " + *s.LastError
	}
	return text
}

type daemonStart struct {
	PID     int    `json:"pid"`
	Already bool   `json:"already"`
	LogPath string `json:"log_path"`
}

func daemonStartCmd() *cobra.Command {
	return leaf(effectIdempotent, &cobra.Command{
		Use:   "start",
		Short: "Start the daemon in the background unless it already runs",
		Long: `Start the daemon in the background unless it already runs; already tells
which. Its output goes to log_path.

The daemon does not survive a reboot on its own. To keep it running, let your
init system run climago daemon run instead.`,
		Example: "  climago daemon start --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := config.LoadBroker(); err != nil {
				return err
			}
			logPath, err := config.Path(state.LogFile)
			if err != nil {
				return err
			}
			status, err := loadDaemonStatus()
			if err != nil {
				return err
			}
			if status.Running && status.PID != nil {
				return writeChange(cmd, daemonStart{*status.PID, true, logPath}, fmt.Sprintf("The daemon is already running (PID %d).", *status.PID))
			}
			pid, err := spawnDaemon()
			if err != nil {
				return err
			}
			if !waitForDaemon(true) {
				return failf(codeDaemonFailed, "the daemon exited right after starting; see %s", logPath)
			}
			return writeChange(cmd, daemonStart{pid, false, logPath}, fmt.Sprintf("Started the daemon (PID %d). Its log is %s.", pid, logPath))
		},
	})
}

type daemonStop struct {
	PID     *int `json:"pid"`
	Already bool `json:"already"`
}

func daemonStopCmd() *cobra.Command {
	return leaf(effectIdempotent, &cobra.Command{
		Use:     "stop",
		Short:   "Stop the background daemon unless it is not running",
		Long:    "Stop the background daemon unless it is not running; already tells which.",
		Example: "  climago daemon stop",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			status, err := loadDaemonStatus()
			if err != nil {
				return err
			}
			if !status.Running {
				return writeChange(cmd, daemonStop{nil, true}, "The daemon is not running.")
			}
			if status.PID == nil || *status.PID <= 0 {
				return failf(codeDaemonFailed, "the daemon runs but has not recorded its PID in %s yet; try again", status.StatePath)
			}
			if err := killDaemon(*status.PID); err != nil {
				return failf(codeDaemonFailed, "stopping the daemon (PID %d): %v", *status.PID, err)
			}
			if !waitForDaemon(false) {
				return failf(codeDaemonFailed, "the daemon (PID %d) is still running", *status.PID)
			}
			return writeChange(cmd, daemonStop{status.PID, false}, fmt.Sprintf("Stopped the daemon (PID %d).", *status.PID))
		},
	})
}

func waitForDaemon(running bool) bool {
	deadline := time.Now().Add(daemonWait)
	for {
		if is, err := state.Running(); err == nil && is == running {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

type daemonRun struct {
	PID int `json:"pid"`
}

func daemonRunCmd() *cobra.Command {
	return leaf(effectIdempotent, &cobra.Command{
		Use:   "run",
		Short: "Run the daemon in the foreground until interrupted",
		Long: `Run the daemon in the foreground until interrupted, logging to stderr.

This is what daemon start runs in the background, and what an init system
such as systemd or the Windows Task Scheduler should run. It fails with
already_running if another daemon runs. It reconnects to the broker on its
own and keeps the reason it cannot in last_error of daemon status.`,
		Example: "  climago daemon run",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := config.LoadBroker()
			if err != nil {
				return err
			}
			if err := runDaemon(cmd.Context(), daemon.Options{Broker: b, Log: cmd.ErrOrStderr()}); err != nil {
				return err
			}
			return writeChange(cmd, daemonRun{os.Getpid()}, "The daemon stopped.")
		},
	})
}
