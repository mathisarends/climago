package daemon

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mathisarends/climago/internal/config"
	"github.com/mathisarends/climago/internal/state"
	"github.com/mathisarends/climago/internal/testbroker"
	"github.com/mathisarends/climago/internal/z2m"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type running struct {
	cancel  context.CancelFunc
	done    chan error
	log     *syncBuffer
	stopped sync.Once
}

func start(t *testing.T, url string) *running {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{cancel: cancel, done: make(chan error, 1), log: &syncBuffer{}}
	go func() {
		r.done <- Run(ctx, Options{
			Broker:    config.Broker{URL: url, BaseTopic: "zigbee2mqtt"},
			Flush:     10 * time.Millisecond,
			Heartbeat: 50 * time.Millisecond,
			RetryMin:  10 * time.Millisecond,
			RetryMax:  20 * time.Millisecond,
			Log:       r.log,
		})
	}()
	t.Cleanup(func() { r.stop(t) })
	return r
}

func (r *running) stop(t *testing.T) {
	t.Helper()
	r.stopped.Do(func() {
		r.cancel()
		select {
		case err := <-r.done:
			if err != nil {
				t.Errorf("Run() error = %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("Run() did not return after cancel")
		}
	})
}

func waitForState(t *testing.T, what string, ok func(state.State) bool) state.State {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, err := state.Load()
		if err == nil && ok(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; last state %+v (%v)", what, st, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func sensor(st state.State, ieee string) *z2m.Sensor {
	for i := range st.Sensors {
		if st.Sensors[i].IEEEAddress == ieee {
			return &st.Sensors[i]
		}
	}
	return nil
}

func TestDaemonMirrorsTheBroker(t *testing.T) {
	t.Setenv("CLIMAGO_CONFIG_DIR", t.TempDir())
	b := testbroker.Start(t, "", "")
	b.Publish(t, "zigbee2mqtt/bridge/devices", testbroker.Devices, true)
	b.Publish(t, "zigbee2mqtt/bridge/state", testbroker.BridgeOnline, true)
	b.Publish(t, "zigbee2mqtt/Living room", `{"temperature":21.5,"humidity":47,"last_seen":"2026-12-07T19:58:00Z"}`, true)

	r := start(t, b.URL)
	st := waitForState(t, "the retained readings", func(st state.State) bool {
		s := sensor(st, testbroker.SensorIEEE)
		return st.Daemon.Connected && s != nil && s.Temperature != nil
	})
	if st.Daemon.BridgeState != "online" || !st.Daemon.DevicesSeen || len(st.Sensors) != 2 || st.Daemon.BrokerURL != b.URL {
		t.Errorf("state = %+v", st)
	}
	if running, err := state.Running(); err != nil || !running {
		t.Errorf("Running() = %v, %v", running, err)
	}
	second := Run(context.Background(), Options{Broker: config.Broker{URL: b.URL, BaseTopic: "zigbee2mqtt"}})
	if !errors.Is(second, state.ErrAlreadyRunning) {
		t.Errorf("second Run() error = %v", second)
	}

	b.Publish(t, "zigbee2mqtt/Bedroom/climate", `{"temperature":18.25,"humidity":52}`, false)
	waitForState(t, "the live reading", func(st state.State) bool {
		s := sensor(st, testbroker.OtherIEEE)
		return s != nil && s.Temperature != nil && *s.Temperature == 18.25 && s.UpdatedAt != nil
	})

	r.stop(t)
	st, err := state.Load()
	if err != nil || st.Daemon.Connected {
		t.Errorf("after stop: state = %+v, err = %v", st, err)
	}
	if running, _ := state.Running(); running {
		t.Error("the lock is still held after stop")
	}
	if log := r.log.String(); !strings.Contains(log, "connected and subscribed") || !strings.Contains(log, "stopped") {
		t.Errorf("log = %q", log)
	}

	start(t, b.URL)
	st = waitForState(t, "the restarted daemon", func(st state.State) bool { return st.Daemon.Connected })
	if s := sensor(st, testbroker.OtherIEEE); s == nil || s.Temperature == nil || *s.Temperature != 18.25 {
		t.Errorf("the live reading did not survive a restart: %+v", st.Sensors)
	}
}

func TestDaemonRetriesAnUnreachableBroker(t *testing.T) {
	t.Setenv("CLIMAGO_CONFIG_DIR", t.TempDir())
	r := start(t, "mqtt://"+testbroker.FreeAddress(t))
	st := waitForState(t, "a connection error", func(st state.State) bool { return st.Daemon.LastError != "" })
	if st.Daemon.Connected || !strings.Contains(st.Daemon.LastError, "connecting to") {
		t.Errorf("daemon = %+v", st.Daemon)
	}
	r.stop(t)
	if !strings.Contains(r.log.String(), "retrying in") {
		t.Errorf("log = %q", r.log.String())
	}
}

func TestDaemonReportsALostConnection(t *testing.T) {
	t.Setenv("CLIMAGO_CONFIG_DIR", t.TempDir())
	b := testbroker.Start(t, "", "")
	start(t, b.URL)
	waitForState(t, "the connection", func(st state.State) bool { return st.Daemon.Connected })
	b.Close()
	waitForState(t, "the lost connection", func(st state.State) bool { return !st.Daemon.Connected && st.Daemon.LastError != "" })
}

func TestStateFileWithAnotherVersionIsRejected(t *testing.T) {
	t.Setenv("CLIMAGO_CONFIG_DIR", t.TempDir())
	if _, err := state.Load(); !errors.Is(err, state.ErrNoState) {
		t.Errorf("Load() error = %v", err)
	}
	path, _ := state.Path()
	if err := config.WriteFileAtomic(path, []byte(`{"version":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := state.Load(); err == nil || !strings.Contains(err.Error(), "version 99") {
		t.Errorf("Load() error = %v", err)
	}
	if err := config.WriteFileAtomic(path, []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := state.Load(); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Errorf("Load() error = %v", err)
	}
}
