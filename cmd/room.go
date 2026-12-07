package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/mathisarends/climago/internal/climate"
	"github.com/mathisarends/climago/internal/config"
	"github.com/mathisarends/climago/internal/state"
	"github.com/spf13/cobra"
)

func newRoomCmd() *cobra.Command {
	return group("room", "Read temperature and humidity per room", roomListCmd(), roomGetCmd())
}

const roomLong = `A room's values average its sensors whose readings are at most --max-age
old. If none is, they average all of its sensors and the room is stale.

A sensor's room is the one set with sensor assign. Otherwise it is the
Zigbee2MQTT friendly name, up to the last slash if there is one: both
"Kitchen" and "Kitchen/climate" are in the room Kitchen.`

func roomListCmd() *cobra.Command {
	cmd := leaf(effectRead, &cobra.Command{
		Use:     "list",
		Short:   "Temperature and humidity of every room",
		Long:    "Temperature and humidity of every room.\n\n" + roomLong,
		Example: "  climago room list --json",
		Args:    cobra.NoArgs,
	})
	maxAge := maxAgeFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		sensors, err := loadSensors(maxAge.value)
		if err != nil {
			return err
		}
		return writeList(cmd, climate.Rooms(sensors, now()), roomLine)
	}
	return cmd
}

func roomGetCmd() *cobra.Command {
	cmd := leaf(effectRead, &cobra.Command{
		Use:     "get <room>",
		Short:   "Temperature and humidity of one room",
		Long:    "Temperature and humidity of one room, matched ignoring case.\n\n" + roomLong,
		Example: "  climago room get Bedroom --json",
		Args:    cobra.ExactArgs(1),
	})
	maxAge := maxAgeFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if strings.TrimSpace(args[0]) == "" {
			return usageErrorf("the room must not be empty")
		}
		sensors, err := loadSensors(maxAge.value)
		if err != nil {
			return err
		}
		rooms := climate.Rooms(sensors, now())
		room, ok := climate.FindRoom(rooms, args[0])
		if !ok {
			return failf(codeNotFound, "no room %q (rooms: %s)", args[0], roomNames(rooms))
		}
		return writeRead(cmd, room, roomLine(room))
	}
	return cmd
}

func loadSensors(maxAge time.Duration) ([]climate.Sensor, error) {
	st, err := state.Load()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	return climate.Sensors(st.Sensors, cfg.Rooms, now(), maxAge), nil
}

func roomNames(rooms []climate.Room) string {
	if len(rooms) == 0 {
		return "none"
	}
	names := make([]string, len(rooms))
	for i, r := range rooms {
		names[i] = r.Room
	}
	return strings.Join(names, ", ")
}

func roomLine(r climate.Room) string {
	return fmt.Sprintf("%-16s %8s %7s  %s", r.Room, celsius(r.TemperatureC), percent(r.HumidityPct), freshness(r.AgeS, r.Stale))
}

func celsius(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f °C", *v)
}

func percent(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.0f %%", *v)
}

func freshness(ageS *int64, stale bool) string {
	text := "time unknown"
	if ageS != nil {
		text = humanAge(time.Duration(*ageS)*time.Second) + " ago"
	}
	if stale {
		text += " [stale]"
	}
	return text
}

func humanAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd", int(d.Hours())/24)
}
