// Package state is the hand-off between the daemon, which writes what it has
// seen on the broker, and every other command, which only reads it.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/gofrs/flock"
	"github.com/mathisarends/climago/internal/config"
	"github.com/mathisarends/climago/internal/z2m"
)

const (
	stateFile = "state.json"
	lockFile  = "daemon.lock"
	LogFile   = "daemon.log"
	version   = 1
)

var (
	ErrNoState        = errors.New("the daemon has not recorded anything yet: start it with `climago daemon start`")
	ErrAlreadyRunning = errors.New("a climago daemon is already running")
)

type Daemon struct {
	PID         int       `json:"pid"`
	StartedAt   time.Time `json:"started_at"`
	HeartbeatAt time.Time `json:"heartbeat_at"`
	Connected   bool      `json:"connected"`
	BrokerURL   string    `json:"broker_url"`
	BaseTopic   string    `json:"base_topic"`
	BridgeState string    `json:"bridge_state,omitempty"`
	DevicesSeen bool      `json:"devices_seen"`
	LastError   string    `json:"last_error,omitempty"`
}

type State struct {
	Version int          `json:"version"`
	Daemon  Daemon       `json:"daemon"`
	Sensors []z2m.Sensor `json:"sensors"`
}

func Path() (string, error) { return config.Path(stateFile) }

func Load() (State, error) {
	var s State
	path, err := Path()
	if err != nil {
		return s, err
	}
	data, err := config.ReadFileWithRetry(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, ErrNoState
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	if s.Version != version {
		return s, fmt.Errorf("%s has version %d, want %d: restart the daemon", path, s.Version, version)
	}
	if s.Sensors == nil {
		s.Sensors = []z2m.Sensor{}
	}
	return s, nil
}

func Save(s State) error {
	path, err := Path()
	if err != nil {
		return err
	}
	s.Version = version
	if s.Sensors == nil {
		s.Sensors = []z2m.Sensor{}
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(path, append(data, '\n'), 0o600)
}

// Lock is held by the running daemon for its whole lifetime. The OS releases
// it when the process dies, so it tells a live daemon from a crashed one more
// reliably than a PID would.
type Lock struct{ lock *flock.Flock }

func Acquire() (*Lock, error) {
	path, err := config.Path(lockFile)
	if err != nil {
		return nil, err
	}
	lock := flock.New(path)
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrAlreadyRunning
	}
	return &Lock{lock}, nil
}

func (l *Lock) Release() error { return l.lock.Unlock() }

// Running reports whether some process holds the daemon lock.
func Running() (bool, error) {
	lock, err := Acquire()
	if errors.Is(err, ErrAlreadyRunning) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, lock.Release()
}
