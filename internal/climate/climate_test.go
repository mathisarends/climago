package climate

import (
	"testing"
	"time"

	"github.com/mathisarends/climago/internal/z2m"
)

var clock = time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)

func ago(d time.Duration) *time.Time {
	at := clock.Add(-d)
	return &at
}

func num(v float64) *float64 { return &v }

func TestRoomOf(t *testing.T) {
	overrides := map[string]string{"0x1": " Office ", "0x2": "  "}
	for _, tt := range []struct {
		sensor z2m.Sensor
		want   string
	}{
		{z2m.Sensor{IEEEAddress: "0x1", FriendlyName: "Kitchen"}, "Office"},
		{z2m.Sensor{IEEEAddress: "0x2", FriendlyName: "Kitchen "}, "Kitchen"},
		{z2m.Sensor{FriendlyName: "Upstairs/Bath/climate"}, "Upstairs/Bath"},
		{z2m.Sensor{FriendlyName: "/odd"}, "/odd"},
	} {
		if got := RoomOf(tt.sensor, overrides); got != tt.want {
			t.Errorf("RoomOf(%+v) = %q, want %q", tt.sensor, got, tt.want)
		}
	}
}

func TestSensorsReportAgeAndStaleness(t *testing.T) {
	sensors := Sensors([]z2m.Sensor{
		{IEEEAddress: "0x3", FriendlyName: "Bedroom", UpdatedAt: ago(3 * time.Hour)},
		{IEEEAddress: "0x1", FriendlyName: "kitchen", UpdatedAt: ago(10 * time.Minute)},
		{IEEEAddress: "0x2", FriendlyName: "Attic"},
		{IEEEAddress: "0x4", FriendlyName: "Future", UpdatedAt: ago(-time.Minute)},
	}, nil, clock, 2*time.Hour)
	want := []struct {
		name  string
		age   *int64
		stale bool
	}{
		{"Attic", nil, true}, {"Bedroom", ptr(int64(3 * 3600)), true}, {"Future", ptr(int64(0)), false}, {"kitchen", ptr(int64(600)), false},
	}
	for i, w := range want {
		s := sensors[i]
		if s.Name != w.name || s.Stale != w.stale || (s.AgeS == nil) != (w.age == nil) || (s.AgeS != nil && *s.AgeS != *w.age) {
			t.Errorf("sensors[%d] = %+v, want %+v", i, s, w)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func TestRoomsAverageFreshSensors(t *testing.T) {
	sensors := Sensors([]z2m.Sensor{
		{IEEEAddress: "0x1", FriendlyName: "Living/a", Temperature: num(20), Humidity: num(40), UpdatedAt: ago(5 * time.Minute)},
		{IEEEAddress: "0x2", FriendlyName: "living/b", Temperature: num(21.25), UpdatedAt: ago(time.Minute)},
		{IEEEAddress: "0x3", FriendlyName: "Living/c", Temperature: num(30), Humidity: num(90), UpdatedAt: ago(5 * time.Hour)},
		{IEEEAddress: "0x4", FriendlyName: "Attic", Temperature: num(10), UpdatedAt: ago(5 * time.Hour)},
		{IEEEAddress: "0x5", FriendlyName: "Attic", Humidity: num(70), UpdatedAt: ago(6 * time.Hour)},
		{IEEEAddress: "0x6", FriendlyName: "Cellar"},
	}, nil, clock, 2*time.Hour)
	rooms := Rooms(sensors, clock)
	if len(rooms) != 3 {
		t.Fatalf("rooms = %+v", rooms)
	}
	attic, cellar, living := rooms[0], rooms[1], rooms[2]

	if living.Room != "Living" || *living.TemperatureC != 20.63 || *living.HumidityPct != 40 || living.Stale ||
		*living.AgeS != 60 || len(living.Sensors) != 3 {
		t.Errorf("living = %+v", living)
	}
	if !attic.Stale || *attic.TemperatureC != 10 || *attic.HumidityPct != 70 || *attic.AgeS != 5*3600 {
		t.Errorf("attic = %+v", attic)
	}
	if !cellar.Stale || cellar.TemperatureC != nil || cellar.HumidityPct != nil || cellar.AgeS != nil || cellar.UpdatedAt != nil {
		t.Errorf("cellar = %+v", cellar)
	}

	if r, ok := FindRoom(rooms, "  LIVING "); !ok || r.Room != "Living" {
		t.Errorf("FindRoom = %+v, %v", r, ok)
	}
	if _, ok := FindRoom(rooms, "Garage"); ok {
		t.Error("FindRoom found a room that does not exist")
	}
}
