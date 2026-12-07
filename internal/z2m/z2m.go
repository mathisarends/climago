// Package z2m turns Zigbee2MQTT messages into temperature and humidity
// sensors. It knows topics and payloads but nothing about MQTT connections.
package z2m

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

type Sensor struct {
	IEEEAddress  string     `json:"ieee_address"`
	FriendlyName string     `json:"friendly_name"`
	Model        string     `json:"model,omitempty"`
	Vendor       string     `json:"vendor,omitempty"`
	Temperature  *float64   `json:"temperature,omitempty"`
	Humidity     *float64   `json:"humidity,omitempty"`
	Battery      *float64   `json:"battery,omitempty"`
	LinkQuality  *float64   `json:"linkquality,omitempty"`
	Available    *bool      `json:"available,omitempty"`
	UpdatedAt    *time.Time `json:"updated_at,omitempty"`
}

type device struct {
	IEEEAddress  string `json:"ieee_address"`
	FriendlyName string `json:"friendly_name"`
	Disabled     bool   `json:"disabled"`
	Definition   *struct {
		Model   string   `json:"model"`
		Vendor  string   `json:"vendor"`
		Exposes []expose `json:"exposes"`
	} `json:"definition"`
}

type expose struct {
	Property string   `json:"property"`
	Features []expose `json:"features"`
}

func (d device) isClimateSensor() bool {
	if d.Disabled || d.Definition == nil || d.IEEEAddress == "" || d.FriendlyName == "" {
		return false
	}
	properties := map[string]bool{}
	collectProperties(d.Definition.Exposes, properties)
	return properties["temperature"] && properties["humidity"]
}

func collectProperties(exposes []expose, into map[string]bool) {
	for _, e := range exposes {
		into[e.Property] = true
		collectProperties(e.Features, into)
	}
}

type pendingMessage struct {
	payload    []byte
	retained   bool
	receivedAt time.Time
}

// maxPending bounds the state messages kept for names that bridge/devices
// has not listed yet.
const maxPending = 1024

// Tracker folds Zigbee2MQTT messages under one base topic into sensors. It is
// safe for concurrent use.
type Tracker struct {
	base string
	now  func() time.Time

	mu          sync.Mutex
	devicesSeen bool
	deviceCount int
	bridgeState string
	sensors     map[string]*Sensor
	byName      map[string]string
	pending     map[string]pendingMessage
}

func NewTracker(base string, now func() time.Time) *Tracker {
	return &Tracker{
		base:    strings.TrimSuffix(base, "/"),
		now:     now,
		sensors: map[string]*Sensor{},
		byName:  map[string]string{},
		pending: map[string]pendingMessage{},
	}
}

func (t *Tracker) Filter() string { return t.base + "/#" }

// Seed restores sensors from an earlier run, so their last readings survive
// a restart until bridge/devices confirms or replaces the list.
func (t *Tracker) Seed(sensors []Sensor) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, s := range sensors {
		if s.IEEEAddress == "" || s.FriendlyName == "" {
			continue
		}
		seeded := s.clone()
		t.sensors[s.IEEEAddress] = &seeded
		t.byName[s.FriendlyName] = s.IEEEAddress
	}
}

// Handle applies one message and reports whether any sensor or the bridge
// state changed.
func (t *Tracker) Handle(topic string, payload []byte, retained bool) bool {
	rel, ok := strings.CutPrefix(topic, t.base+"/")
	if !ok || rel == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	switch {
	case rel == "bridge/devices":
		return t.applyDevices(payload)
	case rel == "bridge/state":
		state := parseOnlineState(payload)
		changed := state != t.bridgeState
		t.bridgeState = state
		return changed
	case strings.HasPrefix(rel, "bridge/"):
		return false
	}

	name, isAvailability := strings.CutSuffix(rel, "/availability")
	if strings.HasSuffix(name, "/set") || strings.HasSuffix(name, "/get") {
		return false
	}
	ieee, known := t.byName[name]
	if !known {
		if !t.devicesSeen && len(t.pending) < maxPending {
			t.pending[rel] = pendingMessage{bytes.Clone(payload), retained, t.now()}
		}
		return false
	}
	sensor := t.sensors[ieee]
	if isAvailability {
		return applyAvailability(sensor, payload)
	}
	return applyState(sensor, payload, retained, t.now())
}

func (t *Tracker) applyDevices(payload []byte) bool {
	var devices []device
	if err := json.Unmarshal(payload, &devices); err != nil {
		return false
	}
	previous := t.sensors
	t.sensors = map[string]*Sensor{}
	t.byName = map[string]string{}
	t.deviceCount = 0
	for _, d := range devices {
		if d.IEEEAddress != "" && !strings.EqualFold(d.FriendlyName, "Coordinator") {
			t.deviceCount++
		}
		if !d.isClimateSensor() {
			continue
		}
		sensor := previous[d.IEEEAddress]
		if sensor == nil {
			sensor = &Sensor{IEEEAddress: d.IEEEAddress}
		}
		sensor.FriendlyName = d.FriendlyName
		sensor.Model = d.Definition.Model
		sensor.Vendor = d.Definition.Vendor
		t.sensors[d.IEEEAddress] = sensor
		t.byName[d.FriendlyName] = d.IEEEAddress
	}
	t.devicesSeen = true
	t.replayPending()
	return true
}

func (t *Tracker) replayPending() {
	for rel, msg := range t.pending {
		name, isAvailability := strings.CutSuffix(rel, "/availability")
		if ieee, ok := t.byName[name]; ok {
			if isAvailability {
				applyAvailability(t.sensors[ieee], msg.payload)
			} else {
				applyState(t.sensors[ieee], msg.payload, msg.retained, msg.receivedAt)
			}
		}
	}
	t.pending = map[string]pendingMessage{}
}

type statePayload struct {
	Temperature *float64        `json:"temperature"`
	Humidity    *float64        `json:"humidity"`
	Battery     *float64        `json:"battery"`
	LinkQuality *float64        `json:"linkquality"`
	LastSeen    json.RawMessage `json:"last_seen"`
}

// applyState takes the reading time from last_seen when Zigbee2MQTT sends it.
// Without it, a retained message may be arbitrarily old, so it never makes a
// reading look newer than what is already known.
func applyState(s *Sensor, payload []byte, retained bool, receivedAt time.Time) bool {
	var state statePayload
	if err := json.Unmarshal(payload, &state); err != nil {
		return false
	}
	before := *s
	setIfPresent(&s.Temperature, state.Temperature)
	setIfPresent(&s.Humidity, state.Humidity)
	setIfPresent(&s.Battery, state.Battery)
	setIfPresent(&s.LinkQuality, state.LinkQuality)
	switch seen, ok := parseLastSeen(state.LastSeen); {
	case ok:
		s.UpdatedAt = &seen
	case !retained:
		at := receivedAt.UTC()
		s.UpdatedAt = &at
	}
	return !sameReading(before, *s)
}

func setIfPresent(field **float64, value *float64) {
	if value != nil {
		v := *value
		*field = &v
	}
}

func sameReading(a, b Sensor) bool {
	return equalPtr(a.Temperature, b.Temperature) && equalPtr(a.Humidity, b.Humidity) &&
		equalPtr(a.Battery, b.Battery) && equalPtr(a.LinkQuality, b.LinkQuality) &&
		equalTime(a.UpdatedAt, b.UpdatedAt)
}

func equalPtr(a, b *float64) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func equalTime(a, b *time.Time) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(*b))
}

// parseLastSeen understands every Zigbee2MQTT last_seen format: ISO 8601
// strings and epoch milliseconds.
func parseLastSeen(raw json.RawMessage) (time.Time, bool) {
	if len(raw) == 0 {
		return time.Time{}, false
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if seen, err := time.Parse(time.RFC3339Nano, text); err == nil {
			return seen.UTC(), true
		}
		return time.Time{}, false
	}
	var millis float64
	if json.Unmarshal(raw, &millis) == nil && millis > 0 {
		return time.UnixMilli(int64(millis)).UTC(), true
	}
	return time.Time{}, false
}

func applyAvailability(s *Sensor, payload []byte) bool {
	var online bool
	switch parseOnlineState(payload) {
	case "online":
		online = true
	case "offline":
	default:
		return false
	}
	changed := s.Available == nil || *s.Available != online
	s.Available = &online
	return changed
}

// parseOnlineState reads both payload styles: {"state":"online"} since
// Zigbee2MQTT 1.30 and the bare string before.
func parseOnlineState(payload []byte) string {
	var wrapped struct {
		State string `json:"state"`
	}
	if json.Unmarshal(payload, &wrapped) == nil && wrapped.State != "" {
		return wrapped.State
	}
	return strings.TrimSpace(string(payload))
}

type Snapshot struct {
	DevicesSeen bool
	DeviceCount int
	BridgeState string
	Sensors     []Sensor
}

func (t *Tracker) Snapshot() Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	snap := Snapshot{DevicesSeen: t.devicesSeen, DeviceCount: t.deviceCount, BridgeState: t.bridgeState, Sensors: make([]Sensor, 0, len(t.sensors))}
	for _, s := range t.sensors {
		snap.Sensors = append(snap.Sensors, s.clone())
	}
	SortSensors(snap.Sensors)
	return snap
}

func (s Sensor) clone() Sensor {
	c := s
	c.Temperature = clonePtr(s.Temperature)
	c.Humidity = clonePtr(s.Humidity)
	c.Battery = clonePtr(s.Battery)
	c.LinkQuality = clonePtr(s.LinkQuality)
	c.Available = clonePtr(s.Available)
	c.UpdatedAt = clonePtr(s.UpdatedAt)
	return c
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
