package cmd

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mathisarends/climago/internal/config"
	"github.com/mathisarends/climago/internal/daemon"
	"github.com/mathisarends/climago/internal/state"
	"github.com/mathisarends/climago/internal/testbroker"
)

func TestRoomListAveragesAndFlagsStaleRooms(t *testing.T) {
	isolate(t)
	writeState(t, fixtureState())
	data := runData(t, "room", "list")
	items := data["items"].([]any)
	bedroom, living := items[0].(map[string]any), items[1].(map[string]any)
	if bedroom["room"] != "Bedroom" || bedroom["stale"] != true || bedroom["temperature_c"] != 18.25 || bedroom["age_s"] != float64(3*3600) {
		t.Errorf("bedroom = %v", bedroom)
	}
	if living["room"] != "Living room" || living["stale"] != false || living["humidity_pct"] != float64(47) ||
		living["updated_at"] != "2026-12-07T19:55:00Z" || living["sensors"].([]any)[0] != testbroker.SensorIEEE {
		t.Errorf("living = %v", living)
	}

	if data := runData(t, "room", "list", "--max-age", "4h"); data["items"].([]any)[0].(map[string]any)["stale"] != false {
		t.Errorf("--max-age 4h still reports the bedroom stale: %v", data)
	}
	if data := runData(t, "room", "get", "living room", "--max-age", "1m"); data["stale"] != true {
		t.Errorf("--max-age 1m: %v", data)
	}
	for _, bad := range []string{"0s", "-1h", "+1h", "soon"} {
		if f, code := runError(t, "room", "list", "--max-age", bad); f.Code != codeUsage || code != exitUsage {
			t.Errorf("--max-age %s: failure = %+v", bad, f)
		}
	}

	stdout, _, _ := runCLI("room", "list")
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "18.2 °C") || !strings.Contains(lines[0], "3h00m ago [stale]") ||
		!strings.Contains(lines[1], "21.5 °C") || !strings.Contains(lines[1], "47 %") || !strings.Contains(lines[1], "5m ago") {
		t.Errorf("text = %q", stdout)
	}
}

func TestRoomGetNamesTheRoomsThereAre(t *testing.T) {
	isolate(t)
	writeState(t, fixtureState())
	f, code := runError(t, "room", "get", "Garage")
	if f.Code != codeNotFound || code != exitFailure || !strings.Contains(f.Message, "Bedroom, Living room") {
		t.Errorf("failure = %+v, code = %d", f, code)
	}
	if f, _ := runError(t, "room", "get", " "); f.Code != codeUsage {
		t.Errorf("empty room: failure = %+v", f)
	}
	writeState(t, state.State{})
	if f, _ := runError(t, "room", "get", "Garage"); !strings.Contains(f.Message, "rooms: none") {
		t.Errorf("no rooms: failure = %+v", f)
	}
	_, stderr, code := runCLI("room", "list")
	if code != 0 || stderr != "No results.\n" {
		t.Errorf("empty list: code = %d, stderr = %q", code, stderr)
	}
}

func TestSensorAssignOverridesTheFriendlyName(t *testing.T) {
	isolate(t)
	writeState(t, fixtureState())
	if _, err := config.Save(config.Config{Broker: config.Broker{URL: "mqtt://kept:1883", BaseTopic: "zigbee2mqtt"}}); err != nil {
		t.Fatal(err)
	}

	data := runData(t, "sensor", "assign", strings.ToUpper(testbroker.OtherIEEE), "  Guest room ")
	if data["room"] != "Guest room" || data["ieee_address"] != testbroker.OtherIEEE {
		t.Errorf("assign = %v", data)
	}
	if got := runData(t, "room", "get", "guest ROOM")["sensors"].([]any); len(got) != 1 || got[0] != testbroker.OtherIEEE {
		t.Errorf("sensors = %v", got)
	}
	cfg, _ := config.Load()
	if cfg.Broker.URL != "mqtt://kept:1883" || cfg.Rooms[testbroker.OtherIEEE] != "Guest room" {
		t.Errorf("config = %+v", cfg)
	}

	if data := runData(t, "sensor", "unassign", testbroker.OtherIEEE); data["room"] != "Bedroom" {
		t.Errorf("unassign = %v", data)
	}
	if cfg, _ := config.Load(); len(cfg.Rooms) != 0 {
		t.Errorf("rooms = %v", cfg.Rooms)
	}

	stdout, _, _ := runCLI("sensor", "list")
	if !strings.Contains(stdout, "name Bedroom/climate") || !strings.Contains(stdout, "battery 100%") {
		t.Errorf("text = %q", stdout)
	}
	if f, code := runError(t, "sensor", "assign", "0xdead", "Office"); f.Code != codeNotFound || code != exitFailure ||
		!strings.Contains(f.Message, testbroker.SensorIEEE+" (Living room)") {
		t.Errorf("unknown sensor: failure = %+v", f)
	}
	if f, _ := runError(t, "sensor", "assign", testbroker.SensorIEEE, " "); f.Code != codeUsage {
		t.Errorf("empty room: failure = %+v", f)
	}
	if f, _ := runError(t, "sensor", "unassign", " "); f.Code != codeUsage {
		t.Errorf("empty address: failure = %+v", f)
	}
	writeState(t, state.State{})
	if f, _ := runError(t, "sensor", "unassign", "0x1"); !strings.Contains(f.Message, "sensors: none") {
		t.Errorf("no sensors: failure = %+v", f)
	}
}

func TestSensorListShowsOfflineSensors(t *testing.T) {
	isolate(t)
	st := fixtureState()
	offline := false
	st.Sensors[1].Available = &offline
	st.Sensors[0].UpdatedAt = nil
	writeState(t, st)
	stdout, _, _ := runCLI("sensor", "list")
	if !strings.Contains(stdout, "[offline]") || !strings.Contains(stdout, "time unknown [stale]") {
		t.Errorf("text = %q", stdout)
	}
	if data := runData(t, "sensor", "list"); data["items"].([]any)[1].(map[string]any)["available"] != false {
		t.Errorf("data = %v", data)
	}
}

func TestDaemonStatus(t *testing.T) {
	isolate(t)
	data := runData(t, "daemon", "status")
	if data["running"] != false || data["pid"] != nil || data["heartbeat_at"] != nil || data["sensors"] != float64(0) {
		t.Errorf("never ran: %v", data)
	}
	st := fixtureState()
	st.Daemon.LastError = "connection lost"
	writeState(t, st)
	data = runData(t, "daemon", "status")
	if data["running"] != false || data["pid"] != nil || data["connected"] != false || data["sensors"] != float64(2) || data["last_error"] != "connection lost" {
		t.Errorf("not running: %v", data)
	}
	stdout, _, _ := runCLI("daemon", "status")
	if !strings.Contains(stdout, "not running") || !strings.Contains(stdout, "Its last run wrote") {
		t.Errorf("text = %q", stdout)
	}

	holdLock(t)
	data = runData(t, "daemon", "status")
	if data["running"] != true || data["pid"] != float64(4242) || data["connected"] != true || data["bridge_state"] != "online" {
		t.Errorf("running: %v", data)
	}
	stdout, _, _ = runCLI("daemon", "status")
	for _, want := range []string{"PID 4242", "connected to mqtt://127.0.0.1:1883", "2 sensors, last write 10s ago", "bridge: online", "Last error: connection lost"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("text lacks %q: %q", want, stdout)
		}
	}
	st.Daemon.Connected = false
	writeState(t, st)
	if stdout, _, _ := runCLI("daemon", "status"); !strings.Contains(stdout, "not connected to") {
		t.Errorf("text = %q", stdout)
	}
}

func TestDaemonStartAndStop(t *testing.T) {
	isolate(t)
	stubDaemon(t)
	t.Setenv("CLIMAGO_MQTT_URL", "mqtt://broker.local")
	data := runData(t, "daemon", "start")
	if data["already"] != false || data["pid"] != float64(4243) || !strings.HasSuffix(data["log_path"].(string), "daemon.log") {
		t.Errorf("start = %v", data)
	}
	writeState(t, fixtureState())
	if data := runData(t, "daemon", "start"); data["already"] != true || data["pid"] != float64(4242) {
		t.Errorf("second start = %v", data)
	}
	if stdout, _, _ := runCLI("daemon", "start"); !strings.Contains(stdout, "already running (PID 4242)") {
		t.Errorf("text = %q", stdout)
	}
	if data := runData(t, "daemon", "stop"); data["already"] != false || data["pid"] != float64(4242) {
		t.Errorf("stop = %v", data)
	}
	if data := runData(t, "daemon", "stop"); data["already"] != true || data["pid"] != nil {
		t.Errorf("second stop = %v", data)
	}
}

func TestDaemonStartAndStopFailures(t *testing.T) {
	isolate(t)
	stubDaemon(t)
	daemonWait = 100 * time.Millisecond
	t.Setenv("CLIMAGO_MQTT_URL", "mqtt://broker.local")

	spawnDaemon = func() (int, error) { return 1, nil }
	if f, code := runError(t, "daemon", "start"); f.Code != codeDaemonFailed || code != exitFailure || !strings.Contains(f.Message, "daemon.log") {
		t.Errorf("exits at once: failure = %+v", f)
	}
	spawnDaemon = func() (int, error) { return 0, errors.New("no executable") }
	if f, _ := runError(t, "daemon", "start"); f.Code != codeInternal {
		t.Errorf("spawn fails: failure = %+v", f)
	}

	holdLock(t)
	if f, _ := runError(t, "daemon", "stop"); f.Code != codeDaemonFailed || !strings.Contains(f.Message, "PID") {
		t.Errorf("no state: failure = %+v", f)
	}
	writeState(t, fixtureState())
	killDaemon = func(int) error { return errors.New("access denied") }
	if f, _ := runError(t, "daemon", "stop"); f.Code != codeDaemonFailed || !strings.Contains(f.Message, "access denied") {
		t.Errorf("kill fails: failure = %+v", f)
	}
	killDaemon = func(int) error { return nil }
	if f, _ := runError(t, "daemon", "stop"); f.Code != codeDaemonFailed || !strings.Contains(f.Message, "still running") {
		t.Errorf("survives: failure = %+v", f)
	}
}

func TestDaemonRun(t *testing.T) {
	isolate(t)
	stubDaemon(t)
	t.Setenv("CLIMAGO_MQTT_URL", "broker.local")
	var got daemon.Options
	runDaemon = func(_ context.Context, opts daemon.Options) error {
		got = opts
		return state.ErrAlreadyRunning
	}
	if f, code := runError(t, "daemon", "run"); f.Code != codeAlreadyRunning || code != exitFailure {
		t.Errorf("failure = %+v, code = %d", f, code)
	}
	if got.Broker.URL != "mqtt://broker.local:1883" || got.Broker.BaseTopic != "zigbee2mqtt" || got.Log == nil {
		t.Errorf("options = %+v", got)
	}
}

func TestDaemonRunRecordsTheBroker(t *testing.T) {
	isolate(t)
	b := startBroker(t)
	b.Publish(t, "zigbee2mqtt/Living room", `{"temperature":22.5,"humidity":44}`, true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		var out, errOut strings.Builder
		done <- run(ctx, []string{"daemon", "run", "--quiet"}, &out, &errOut)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if data, err := loadSensors(time.Hour); err == nil && len(data) == 2 && data[1].TemperatureC != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the daemon recorded nothing")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if data := runData(t, "room", "get", "Living room"); data["temperature_c"] != 22.5 || data["stale"] != true || data["age_s"] != nil {
		t.Errorf("a retained reading without last_seen has an unknown age: %v", data)
	}
	cancel()
	if code := <-done; code != 0 {
		t.Errorf("daemon run exited with %d", code)
	}
}

func TestBrokerSetup(t *testing.T) {
	isolate(t)
	if f, code := runError(t, "broker", "setup"); f.Code != codeUsage || code != exitUsage || !strings.Contains(f.Message, "--url is required") {
		t.Errorf("no url: failure = %+v", f)
	}
	password := testbroker.Password()
	data := runData(t, "broker", "setup", "--url", "192.168.1.10", "--username", "climago", "--password", password, "--base-topic", "z2m")
	if data["broker_url"] != "mqtt://192.168.1.10:1883" || data["username"] != "climago" || data["base_topic"] != "z2m" {
		t.Errorf("setup = %v", data)
	}
	if strings.Contains(string(mustJSON(data)), password) {
		t.Error("setup echoes the password")
	}
	data = runData(t, "broker", "setup", "--url", "mqtts://broker.example")
	cfg, _ := config.Load()
	if data["base_topic"] != "z2m" || cfg.Broker.Password != password || cfg.Broker.URL != "mqtts://broker.example:8883" {
		t.Errorf("omitted values changed: %v, %+v", data, cfg)
	}
	for _, args := range [][]string{{"--url", "http://x"}, {"--base-topic", "a/#"}, {"--username", ""}} {
		if f, code := runError(t, append([]string{"broker", "setup"}, args...)...); f.Code != codeUsage || code != exitUsage {
			t.Errorf("%v: failure = %+v", args, f)
		}
	}
	if stdout, _, _ := runCLI("broker", "setup", "--url", "broker"); !strings.Contains(stdout, "climago broker status") {
		t.Errorf("text = %q", stdout)
	}
}

func TestBrokerStatus(t *testing.T) {
	isolate(t)
	startBroker(t)
	data := runData(t, "broker", "status")
	sensors := data["climate_sensors"].([]any)
	if data["bridge_state"] != "online" || data["devices"] != float64(3) || len(sensors) != 2 || sensors[0] != "Bedroom/climate" {
		t.Errorf("status = %v", data)
	}
	stdout, _, _ := runCLI("broker", "status")
	if !strings.Contains(stdout, "3 devices, 2 with temperature and humidity: Bedroom/climate, Living room.") {
		t.Errorf("text = %q", stdout)
	}

	t.Setenv("CLIMAGO_BASE_TOPIC", "elsewhere")
	data = runData(t, "broker", "status", "--timeout", "300ms")
	if data["bridge_state"] != nil || data["devices"] != nil || len(data["climate_sensors"].([]any)) != 0 {
		t.Errorf("no bridge: %v", data)
	}
	if stdout, _, _ := runCLI("broker", "status", "--timeout", "300ms"); !strings.Contains(stdout, "No Zigbee2MQTT bridge answered under elsewhere/bridge") {
		t.Errorf("text = %q", stdout)
	}
}

func TestBrokerStatusFailures(t *testing.T) {
	isolate(t)
	t.Setenv("CLIMAGO_MQTT_URL", "mqtt://"+testbroker.FreeAddress(t))
	if f, code := runError(t, "broker", "status"); f.Code != codeNetwork || code != exitNetwork || !f.Retryable {
		t.Errorf("unreachable: failure = %+v, code = %d", f, code)
	}
	b := testbroker.Start(t, "climago", testbroker.Password())
	t.Setenv("CLIMAGO_MQTT_URL", b.URL)
	t.Setenv("CLIMAGO_MQTT_USERNAME", "climago")
	t.Setenv("CLIMAGO_MQTT_PASSWORD", testbroker.Password())
	if f, code := runError(t, "broker", "status"); f.Code != codeUnauthorized || code != exitSetup || f.Retryable {
		t.Errorf("unauthorized: failure = %+v, code = %d", f, code)
	}
}

func TestTextErrors(t *testing.T) {
	isolate(t)
	_, stderr, code := runCLI("room", "list")
	if code != exitSetup || !strings.HasPrefix(stderr, "error: the daemon has not recorded anything yet") || strings.Contains(stderr, "--help") {
		t.Errorf("code = %d, stderr = %q", code, stderr)
	}
	_, stderr, _ = runCLI("room", "get")
	if !strings.Contains(stderr, "Run 'climago room get --help' for usage.") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestHumanAge(t *testing.T) {
	for d, want := range map[time.Duration]string{
		42 * time.Second:             "42s",
		5 * time.Minute:              "5m",
		26*time.Hour + 5*time.Minute: "26h05m",
		72 * time.Hour:               "3d",
	} {
		if got := humanAge(d); got != want {
			t.Errorf("humanAge(%s) = %q, want %q", d, got, want)
		}
	}
	if celsius(nil) != "-" || percent(nil) != "-" {
		t.Error("missing values are not shown as -")
	}
}
