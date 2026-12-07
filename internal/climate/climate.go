// Package climate turns sensors into the per-room view the CLI reports:
// room names, ages, staleness, and room averages.
package climate

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/mathisarends/climago/internal/z2m"
)

type Sensor struct {
	IEEEAddress  string     `json:"ieee_address"`
	Name         string     `json:"name"`
	Room         string     `json:"room"`
	Model        string     `json:"model"`
	Vendor       string     `json:"vendor"`
	TemperatureC *float64   `json:"temperature_c"`
	HumidityPct  *float64   `json:"humidity_pct"`
	BatteryPct   *float64   `json:"battery_pct"`
	LinkQuality  *float64   `json:"linkquality"`
	Available    *bool      `json:"available"`
	UpdatedAt    *time.Time `json:"updated_at"`
	AgeS         *int64     `json:"age_s"`
	Stale        bool       `json:"stale"`
}

type Room struct {
	Room         string     `json:"room"`
	TemperatureC *float64   `json:"temperature_c"`
	HumidityPct  *float64   `json:"humidity_pct"`
	UpdatedAt    *time.Time `json:"updated_at"`
	AgeS         *int64     `json:"age_s"`
	Stale        bool       `json:"stale"`
	Sensors      []string   `json:"sensors"`
}

// RoomOf uses the override for the sensor if there is one. Otherwise a
// friendly name with slashes, like "kitchen/climate", names its room before
// the last slash; any other friendly name is the room itself.
func RoomOf(s z2m.Sensor, overrides map[string]string) string {
	if room := strings.TrimSpace(overrides[s.IEEEAddress]); room != "" {
		return room
	}
	if i := strings.LastIndex(s.FriendlyName, "/"); i > 0 {
		return strings.TrimSpace(s.FriendlyName[:i])
	}
	return strings.TrimSpace(s.FriendlyName)
}

// Sensors reports a reading as stale when its time is unknown or older than
// maxAge.
func Sensors(sensors []z2m.Sensor, overrides map[string]string, now time.Time, maxAge time.Duration) []Sensor {
	out := make([]Sensor, 0, len(sensors))
	for _, s := range sensors {
		view := Sensor{
			IEEEAddress:  s.IEEEAddress,
			Name:         s.FriendlyName,
			Room:         RoomOf(s, overrides),
			Model:        s.Model,
			Vendor:       s.Vendor,
			TemperatureC: s.Temperature,
			HumidityPct:  s.Humidity,
			BatteryPct:   s.Battery,
			LinkQuality:  s.LinkQuality,
			Available:    s.Available,
			UpdatedAt:    s.UpdatedAt,
			Stale:        true,
		}
		if s.UpdatedAt != nil {
			age := ageSeconds(now, *s.UpdatedAt)
			view.AgeS = &age
			view.Stale = time.Duration(age)*time.Second > maxAge
		}
		out = append(out, view)
	}
	slices.SortFunc(out, func(a, b Sensor) int {
		return cmp.Or(compareFold(a.Room, b.Room), compareFold(a.Name, b.Name), cmp.Compare(a.IEEEAddress, b.IEEEAddress))
	})
	return out
}

// Rooms averages the fresh sensors of each room, or all of them when none is
// fresh, in which case the room is stale too.
func Rooms(sensors []Sensor, now time.Time) []Room {
	groups := map[string][]Sensor{}
	var order []string
	for _, s := range sensors {
		key := strings.ToLower(s.Room)
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], s)
	}
	rooms := make([]Room, 0, len(order))
	for _, key := range order {
		rooms = append(rooms, aggregate(groups[key], now))
	}
	slices.SortFunc(rooms, func(a, b Room) int { return compareFold(a.Room, b.Room) })
	return rooms
}

func aggregate(members []Sensor, now time.Time) Room {
	room := Room{Room: members[0].Room, Sensors: make([]string, 0, len(members))}
	var fresh []Sensor
	for _, s := range members {
		room.Sensors = append(room.Sensors, s.IEEEAddress)
		if !s.Stale {
			fresh = append(fresh, s)
		}
	}
	pool := fresh
	if len(fresh) == 0 {
		pool = members
		room.Stale = true
	}
	room.TemperatureC = mean(pool, func(s Sensor) *float64 { return s.TemperatureC })
	room.HumidityPct = mean(pool, func(s Sensor) *float64 { return s.HumidityPct })
	for _, s := range pool {
		if s.UpdatedAt != nil && (room.UpdatedAt == nil || s.UpdatedAt.After(*room.UpdatedAt)) {
			room.UpdatedAt = s.UpdatedAt
		}
	}
	if room.UpdatedAt != nil {
		age := ageSeconds(now, *room.UpdatedAt)
		room.AgeS = &age
	}
	return room
}

func mean(sensors []Sensor, value func(Sensor) *float64) *float64 {
	var sum float64
	var n int
	for _, s := range sensors {
		if v := value(s); v != nil {
			sum += *v
			n++
		}
	}
	if n == 0 {
		return nil
	}
	avg := math.Round(sum/float64(n)*100) / 100
	return &avg
}

// ageSeconds never goes negative, since the sensor's clock may run ahead.
func ageSeconds(now, then time.Time) int64 {
	return max(int64(now.Sub(then)/time.Second), 0)
}

func compareFold(a, b string) int {
	return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
}

// FindRoom matches a name ignoring case and surrounding spaces.
func FindRoom(rooms []Room, name string) (Room, bool) {
	name = strings.TrimSpace(name)
	for _, r := range rooms {
		if strings.EqualFold(r.Room, name) {
			return r, true
		}
	}
	return Room{}, false
}
