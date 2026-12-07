package z2m

import (
	"testing"
	"time"

	"github.com/mathisarends/climago/internal/testbroker"
)

var clock = time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)

func newTestTracker() *Tracker {
	return NewTracker("zigbee2mqtt/", func() time.Time { return clock })
}

func sensorByIEEE(t *testing.T, tr *Tracker, ieee string) Sensor {
	t.Helper()
	for _, s := range tr.Snapshot().Sensors {
		if s.IEEEAddress == ieee {
			return s
		}
	}
	t.Fatalf("no sensor %s in %+v", ieee, tr.Snapshot().Sensors)
	return Sensor{}
}

func TestDevicesKeepOnlyClimateSensors(t *testing.T) {
	tr := newTestTracker()
	if !tr.Handle("zigbee2mqtt/bridge/devices", []byte(testbroker.Devices), true) {
		t.Fatal("bridge/devices did not change anything")
	}
	snap := tr.Snapshot()
	if !snap.DevicesSeen || snap.DeviceCount != 3 || len(snap.Sensors) != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if snap.Sensors[0].FriendlyName != "Bedroom/climate" || snap.Sensors[1].Model != "SNZB-02P" || snap.Sensors[1].Vendor != "SONOFF" {
		t.Errorf("sensors = %+v", snap.Sensors)
	}
	if tr.Filter() != "zigbee2mqtt/#" {
		t.Errorf("filter = %q", tr.Filter())
	}
}

func TestLiveStateIsTimedOnArrival(t *testing.T) {
	tr := newTestTracker()
	tr.Handle("zigbee2mqtt/bridge/devices", []byte(testbroker.Devices), true)
	if !tr.Handle("zigbee2mqtt/Living room", []byte(`{"temperature":21.37,"humidity":48.2,"battery":100,"linkquality":120}`), false) {
		t.Fatal("state did not change anything")
	}
	s := sensorByIEEE(t, tr, testbroker.SensorIEEE)
	if *s.Temperature != 21.37 || *s.Humidity != 48.2 || *s.Battery != 100 || *s.LinkQuality != 120 || !s.UpdatedAt.Equal(clock) {
		t.Errorf("sensor = %+v", s)
	}
	if tr.Handle("zigbee2mqtt/Living room", []byte(`{"temperature":21.37,"humidity":48.2,"battery":100,"linkquality":120}`), false) {
		t.Error("an identical message at the same time changed the sensor")
	}
	tr.Handle("zigbee2mqtt/Living room", []byte(`{"humidity":50}`), false)
	if s := sensorByIEEE(t, tr, testbroker.SensorIEEE); *s.Temperature != 21.37 || *s.Humidity != 50 {
		t.Errorf("partial update: %+v", s)
	}
}

func TestLastSeenWinsOverArrival(t *testing.T) {
	cases := map[string]time.Time{
		`"2026-12-07T19:30:00+01:00"`: time.Date(2026, 12, 7, 18, 30, 0, 0, time.UTC),
		`"2026-12-07T19:30:00.123Z"`:  time.Date(2026, 12, 7, 19, 30, 0, 123e6, time.UTC),
		`1796670000000`:               time.UnixMilli(1796670000000).UTC(),
	}
	for lastSeen, want := range cases {
		tr := newTestTracker()
		tr.Handle("zigbee2mqtt/bridge/devices", []byte(testbroker.Devices), true)
		tr.Handle("zigbee2mqtt/Living room", []byte(`{"temperature":20,"last_seen":`+lastSeen+`}`), true)
		if s := sensorByIEEE(t, tr, testbroker.SensorIEEE); s.UpdatedAt == nil || !s.UpdatedAt.Equal(want) {
			t.Errorf("last_seen %s: updated_at = %v, want %v", lastSeen, s.UpdatedAt, want)
		}
	}
}

func TestRetainedStateWithoutLastSeenHasNoTime(t *testing.T) {
	tr := newTestTracker()
	tr.Handle("zigbee2mqtt/bridge/devices", []byte(testbroker.Devices), true)
	tr.Handle("zigbee2mqtt/Living room", []byte(`{"temperature":20,"last_seen":"not a time"}`), true)
	if s := sensorByIEEE(t, tr, testbroker.SensorIEEE); s.UpdatedAt != nil || *s.Temperature != 20 {
		t.Errorf("sensor = %+v", s)
	}
	tr.Handle("zigbee2mqtt/Living room", []byte(`{"temperature":21}`), false)
	tr.Handle("zigbee2mqtt/Living room", []byte(`{"temperature":22}`), true)
	if s := sensorByIEEE(t, tr, testbroker.SensorIEEE); !s.UpdatedAt.Equal(clock) || *s.Temperature != 22 {
		t.Errorf("a retained message changed the time: %+v", s)
	}
}

func TestMessagesBeforeTheDeviceListAreReplayed(t *testing.T) {
	tr := newTestTracker()
	tr.Handle("zigbee2mqtt/Bedroom/climate", []byte(`{"temperature":18.5,"humidity":55}`), false)
	tr.Handle("zigbee2mqtt/Bedroom/climate/availability", []byte(`{"state":"offline"}`), true)
	tr.Handle("zigbee2mqtt/Desk plug", []byte(`{"power":12}`), false)
	tr.Handle("zigbee2mqtt/bridge/devices", []byte(testbroker.Devices), true)
	s := sensorByIEEE(t, tr, testbroker.OtherIEEE)
	if s.Temperature == nil || *s.Temperature != 18.5 || s.Available == nil || *s.Available {
		t.Errorf("sensor = %+v", s)
	}
	if len(tr.pending) != 0 {
		t.Errorf("pending = %v", tr.pending)
	}
	if tr.Handle("zigbee2mqtt/Unknown", []byte(`{"temperature":1}`), false) || len(tr.pending) != 0 {
		t.Error("unknown names are only buffered until the device list arrives")
	}
}

func TestAvailabilityAndBridgeState(t *testing.T) {
	tr := newTestTracker()
	tr.Handle("zigbee2mqtt/bridge/devices", []byte(testbroker.Devices), true)
	for _, tt := range []struct {
		topic, payload string
		changed        bool
	}{
		{"zigbee2mqtt/bridge/state", `{"state":"online"}`, true},
		{"zigbee2mqtt/bridge/state", `online`, false},
		{"zigbee2mqtt/bridge/logging", `{"level":"info"}`, false},
		{"zigbee2mqtt/Living room/availability", `online`, true},
		{"zigbee2mqtt/Living room/availability", `{"state":"online"}`, false},
		{"zigbee2mqtt/Living room/availability", `{"state":"offline"}`, true},
		{"zigbee2mqtt/Living room/availability", `maybe`, false},
		{"zigbee2mqtt/Living room/set", `{"temperature":1}`, false},
		{"zigbee2mqtt/Living room", `not json`, false},
		{"zigbee2mqtt", `{}`, false},
		{"other/Living room", `{"temperature":1}`, false},
	} {
		if got := tr.Handle(tt.topic, []byte(tt.payload), false); got != tt.changed {
			t.Errorf("%s %s: changed = %v, want %v", tt.topic, tt.payload, got, tt.changed)
		}
	}
	if snap := tr.Snapshot(); snap.BridgeState != "online" {
		t.Errorf("bridge state = %q", snap.BridgeState)
	}
	if s := sensorByIEEE(t, tr, testbroker.SensorIEEE); *s.Available || s.Temperature != nil {
		t.Errorf("sensor = %+v", s)
	}
	if tr.Handle("zigbee2mqtt/bridge/devices", []byte(`not json`), true) {
		t.Error("an invalid device list changed something")
	}
}

func TestRenameAndRemovalFollowTheDeviceList(t *testing.T) {
	tr := newTestTracker()
	tr.Handle("zigbee2mqtt/bridge/devices", []byte(testbroker.Devices), true)
	tr.Handle("zigbee2mqtt/Living room", []byte(`{"temperature":21}`), false)
	renamed := `[{"ieee_address":"` + testbroker.SensorIEEE + `","friendly_name":"Lounge","definition":{"exposes":[{"property":"temperature"},{"property":"humidity"}]}},
	             {"ieee_address":"` + testbroker.OtherIEEE + `","friendly_name":"Bedroom/climate","disabled":true,"definition":{"exposes":[{"property":"temperature"},{"property":"humidity"}]}}]`
	tr.Handle("zigbee2mqtt/bridge/devices", []byte(renamed), true)
	snap := tr.Snapshot()
	if len(snap.Sensors) != 1 || snap.Sensors[0].FriendlyName != "Lounge" || *snap.Sensors[0].Temperature != 21 {
		t.Fatalf("sensors = %+v", snap.Sensors)
	}
	tr.Handle("zigbee2mqtt/Lounge", []byte(`{"temperature":22}`), false)
	if s := sensorByIEEE(t, tr, testbroker.SensorIEEE); *s.Temperature != 22 {
		t.Errorf("sensor = %+v", s)
	}
}

func TestSeedRestoresReadingsUntilTheDeviceListArrives(t *testing.T) {
	temp := 19.0
	tr := newTestTracker()
	tr.Seed([]Sensor{{IEEEAddress: testbroker.SensorIEEE, FriendlyName: "Living room", Temperature: &temp}, {IEEEAddress: "", FriendlyName: "x"}})
	temp = 0
	tr.Handle("zigbee2mqtt/Living room", []byte(`{"humidity":40}`), false)
	if s := sensorByIEEE(t, tr, testbroker.SensorIEEE); *s.Temperature != 19 || *s.Humidity != 40 {
		t.Errorf("sensor = %+v", s)
	}
	tr.Handle("zigbee2mqtt/bridge/devices", []byte(testbroker.Devices), true)
	if s := sensorByIEEE(t, tr, testbroker.SensorIEEE); *s.Temperature != 19 || s.Model != "SNZB-02P" {
		t.Errorf("sensor = %+v", s)
	}
}

func TestSnapshotIsACopy(t *testing.T) {
	tr := newTestTracker()
	tr.Handle("zigbee2mqtt/bridge/devices", []byte(testbroker.Devices), true)
	tr.Handle("zigbee2mqtt/Living room", []byte(`{"temperature":21}`), false)
	tr.Handle("zigbee2mqtt/Living room/availability", []byte(`online`), false)
	s := sensorByIEEE(t, tr, testbroker.SensorIEEE)
	*s.Temperature = 99
	*s.Available = false
	if s := sensorByIEEE(t, tr, testbroker.SensorIEEE); *s.Temperature != 21 || !*s.Available {
		t.Errorf("snapshot shares memory with the tracker: %+v", s)
	}
}
