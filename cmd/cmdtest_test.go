package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mathisarends/climago/internal/daemon"
	"github.com/mathisarends/climago/internal/state"
	"github.com/mathisarends/climago/internal/testbroker"
	"github.com/mathisarends/climago/internal/z2m"
)

var clock = time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)

func at(ago time.Duration) *time.Time {
	t := clock.Add(-ago)
	return &t
}

func num(v float64) *float64 { return &v }

// isolate gives the test its own config directory, an empty environment, and
// a fixed clock.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CLIMAGO_CONFIG_DIR", dir)
	for _, key := range []string{"CLIMAGO_MQTT_URL", "CLIMAGO_MQTT_USERNAME", "CLIMAGO_MQTT_PASSWORD", "CLIMAGO_BASE_TOPIC"} {
		t.Setenv(key, "")
	}
	t.Chdir(dir)
	orig := now
	t.Cleanup(func() { now = orig })
	now = func() time.Time { return clock }
	return dir
}

func fixtureState() state.State {
	return state.State{
		Daemon: state.Daemon{
			PID: 4242, StartedAt: clock.Add(-time.Hour), HeartbeatAt: clock.Add(-10 * time.Second),
			Connected: true, BrokerURL: "mqtt://127.0.0.1:1883", BaseTopic: "zigbee2mqtt", BridgeState: "online", DevicesSeen: true,
		},
		Sensors: []z2m.Sensor{
			{
				IEEEAddress: testbroker.OtherIEEE, FriendlyName: "Bedroom/climate", Model: "SNZB-02P", Vendor: "SONOFF",
				Temperature: num(18.25), Humidity: num(52), UpdatedAt: at(3 * time.Hour),
			},
			{
				IEEEAddress: testbroker.SensorIEEE, FriendlyName: "Living room", Model: "SNZB-02P", Vendor: "SONOFF",
				Temperature: num(21.5), Humidity: num(47), Battery: num(100), LinkQuality: num(120), UpdatedAt: at(5 * time.Minute),
			},
		},
	}
}

func writeState(t *testing.T, st state.State) {
	t.Helper()
	if err := state.Save(st); err != nil {
		t.Fatal(err)
	}
}

// holdLock makes the test look like a running daemon.
func holdLock(t *testing.T) *state.Lock {
	t.Helper()
	lock, err := state.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	return lock
}

// stubDaemon replaces process management: spawning takes the lock as a real
// daemon would, killing releases it, and running returns at once.
func stubDaemon(t *testing.T) {
	t.Helper()
	origRun, origSpawn, origKill, origWait := runDaemon, spawnDaemon, killDaemon, daemonWait
	t.Cleanup(func() { runDaemon, spawnDaemon, killDaemon, daemonWait = origRun, origSpawn, origKill, origWait })
	var lock *state.Lock
	runDaemon = func(context.Context, daemon.Options) error { return nil }
	spawnDaemon = func() (int, error) {
		var err error
		lock, err = state.Acquire()
		if err == nil {
			t.Cleanup(func() { _ = lock.Release() })
		}
		return 4243, err
	}
	killDaemon = func(int) error { return lock.Release() }
	daemonWait = time.Second
}

// startBroker runs a broker with a Zigbee2MQTT bridge on it and points the
// environment at it.
func startBroker(t *testing.T) *testbroker.Broker {
	t.Helper()
	b := testbroker.Start(t, "", "")
	b.Publish(t, "zigbee2mqtt/bridge/devices", testbroker.Devices, true)
	b.Publish(t, "zigbee2mqtt/bridge/state", testbroker.BridgeOnline, true)
	t.Setenv("CLIMAGO_MQTT_URL", b.URL)
	return b
}

func runCLI(args ...string) (stdout, stderr string, code int) {
	var out, errOut bytes.Buffer
	code = run(context.Background(), args, &out, &errOut)
	return out.String(), errOut.String(), code
}

// runData runs a command that must succeed and decodes its JSON data.
func runData(t *testing.T, args ...string) map[string]any {
	t.Helper()
	stdout, stderr, code := runCLI(append(args, "--json")...)
	if code != 0 || stderr != "" {
		t.Fatalf("%v: code = %d, stderr = %q", args, code, stderr)
	}
	doc := decodeDocument(t, stdout)
	data, ok := doc["data"].(map[string]any)
	if !ok || doc["ok"] != true || len(doc) != 2 {
		t.Fatalf("%v: envelope = %v", args, doc)
	}
	return data
}

// runError runs a command that must fail and decodes its JSON error.
func runError(t *testing.T, args ...string) (failure, int) {
	t.Helper()
	stdout, stderr, code := runCLI(append(args, "--json")...)
	if code == 0 || stdout != "" {
		t.Fatalf("%v: code = %d, stdout = %q", args, code, stdout)
	}
	doc := decodeDocument(t, stderr)
	fields, ok := doc["error"].(map[string]any)
	if !ok || doc["ok"] != false || len(doc) != 2 || len(fields) != 3 {
		t.Fatalf("%v: envelope = %v", args, doc)
	}
	var parsed struct{ Error failure }
	if err := json.Unmarshal([]byte(stderr), &parsed); err != nil {
		t.Fatal(err)
	}
	return parsed.Error, code
}

func decodeDocument(t *testing.T, text string) map[string]any {
	t.Helper()
	if strings.Count(text, "\n") != 1 || !strings.HasSuffix(text, "\n") {
		t.Fatalf("want exactly one line, got %q", text)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatalf("not JSON: %q (%v)", text, err)
	}
	return doc
}
