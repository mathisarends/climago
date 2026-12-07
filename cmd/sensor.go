package cmd

import (
	"fmt"
	"strings"

	"github.com/mathisarends/climago/internal/climate"
	"github.com/mathisarends/climago/internal/config"
	"github.com/mathisarends/climago/internal/state"
	"github.com/mathisarends/climago/internal/z2m"
	"github.com/spf13/cobra"
)

func newSensorCmd() *cobra.Command {
	return group("sensor", "List temperature and humidity sensors and assign them to rooms",
		sensorListCmd(), sensorAssignCmd(), sensorUnassignCmd())
}

func sensorListCmd() *cobra.Command {
	cmd := leaf(effectRead, &cobra.Command{
		Use:   "list",
		Short: "Every temperature and humidity sensor with its latest reading",
		Long: `Every Zigbee2MQTT device that reports both temperature and humidity, with
its room, latest reading, battery, and link quality.

available is null unless availability is enabled in Zigbee2MQTT.`,
		Example: "  climago sensor list --json",
		Args:    cobra.NoArgs,
	})
	maxAge := maxAgeFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		sensors, err := loadSensors(maxAge.value)
		if err != nil {
			return err
		}
		return writeList(cmd, sensors, sensorLine)
	}
	return cmd
}

type assignment struct {
	IEEEAddress string `json:"ieee_address"`
	Room        string `json:"room"`
}

func sensorAssignCmd() *cobra.Command {
	return leaf(effectIdempotent, &cobra.Command{
		Use:   "assign <ieee-address> <room>",
		Short: "Put a sensor in a room regardless of its friendly name",
		Long: `Put a sensor in a room regardless of its friendly name.

The sensor is its IEEE address from sensor list. The assignment is stored in
climago's config, not in Zigbee2MQTT.`,
		Example: `  climago sensor assign 0x00124b0029a1b2c3 "Living room"`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			room := strings.TrimSpace(args[1])
			if room == "" {
				return usageErrorf("the room must not be empty")
			}
			return updateRoom(cmd, args[0], room)
		},
	})
}

func sensorUnassignCmd() *cobra.Command {
	return leaf(effectIdempotent, &cobra.Command{
		Use:     "unassign <ieee-address>",
		Short:   "Let a sensor's room follow its friendly name again",
		Example: "  climago sensor unassign 0x00124b0029a1b2c3",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return updateRoom(cmd, args[0], "")
		},
	})
}

// updateRoom assigns room to the sensor, or removes its assignment when room
// is empty, and reports the room it ends up in.
func updateRoom(cmd *cobra.Command, address, room string) error {
	sensor, err := findSensor(address)
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.Rooms == nil {
		cfg.Rooms = map[string]string{}
	}
	if room == "" {
		delete(cfg.Rooms, sensor.IEEEAddress)
	} else {
		cfg.Rooms[sensor.IEEEAddress] = room
	}
	if _, err := config.Save(cfg); err != nil {
		return err
	}
	result := assignment{sensor.IEEEAddress, climate.RoomOf(sensor, cfg.Rooms)}
	return writeChange(cmd, result, fmt.Sprintf("%s (%s) is in %s.", sensor.FriendlyName, sensor.IEEEAddress, result.Room))
}

func findSensor(address string) (z2m.Sensor, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return z2m.Sensor{}, usageErrorf("the IEEE address must not be empty")
	}
	st, err := state.Load()
	if err != nil {
		return z2m.Sensor{}, err
	}
	known := make([]string, 0, len(st.Sensors))
	for _, s := range st.Sensors {
		if strings.EqualFold(s.IEEEAddress, address) {
			return s, nil
		}
		known = append(known, s.IEEEAddress+" ("+s.FriendlyName+")")
	}
	if len(known) == 0 {
		known = append(known, "none")
	}
	return z2m.Sensor{}, failf(codeNotFound, "no sensor with IEEE address %q (sensors: %s)", address, strings.Join(known, ", "))
}

func sensorLine(s climate.Sensor) string {
	line := fmt.Sprintf("%s  %-16s %8s %7s", s.IEEEAddress, s.Room, celsius(s.TemperatureC), percent(s.HumidityPct))
	if s.Name != s.Room {
		line += "  name " + s.Name
	}
	if s.BatteryPct != nil {
		line += fmt.Sprintf("  battery %.0f%%", *s.BatteryPct)
	}
	if s.Available != nil && !*s.Available {
		line += "  [offline]"
	}
	return line + "  " + freshness(s.AgeS, s.Stale)
}
