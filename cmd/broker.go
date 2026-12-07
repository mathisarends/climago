package cmd

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mathisarends/climago/internal/broker"
	"github.com/mathisarends/climago/internal/config"
	"github.com/mathisarends/climago/internal/z2m"
	"github.com/spf13/cobra"
)

func newBrokerCmd() *cobra.Command {
	return group("broker", "Configure and check the MQTT broker Zigbee2MQTT publishes to",
		brokerSetupCmd(), brokerStatusCmd())
}

type brokerSetup struct {
	BrokerURL  string  `json:"broker_url"`
	Username   *string `json:"username"`
	BaseTopic  string  `json:"base_topic"`
	ConfigPath string  `json:"config_path"`
}

func brokerSetupCmd() *cobra.Command {
	cmd := leaf(effectIdempotent, &cobra.Command{
		Use:   "setup --url <broker-url>",
		Short: "Save the MQTT broker and Zigbee2MQTT base topic",
		Long: `Save the MQTT broker and Zigbee2MQTT base topic. Omitted values stay unchanged.

The URL is mqtt://<host>[:port] (default port 1883) or mqtts://<host>[:port]
(default port 8883). CLIMAGO_MQTT_URL, CLIMAGO_MQTT_USERNAME,
CLIMAGO_MQTT_PASSWORD, and CLIMAGO_BASE_TOPIC override the saved values.
A running daemon keeps its connection until it is restarted.`,
		Example: "  climago broker setup --url mqtt://192.168.1.10:1883 --username climago --password secret",
		Args:    cobra.NoArgs,
	})
	brokerURL := textFlag(cmd, "url", "broker URL, e.g. mqtt://192.168.1.10:1883")
	username := textFlag(cmd, "username", "MQTT username")
	password := textFlag(cmd, "password", "MQTT password (or set CLIMAGO_MQTT_PASSWORD instead)")
	baseTopic := textFlag(cmd, "base-topic", "Zigbee2MQTT base topic (initially "+config.DefaultBaseTopic+")")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if brokerURL.value != nil {
			normalized, err := config.NormalizeURL(*brokerURL.value)
			if err != nil {
				return usageErrorf("--url: %v", err)
			}
			cfg.Broker.URL = normalized
		}
		if baseTopic.value != nil {
			if err := config.ValidateBaseTopic(*baseTopic.value); err != nil {
				return usageErrorf("--base-topic: %v", err)
			}
			cfg.Broker.BaseTopic = *baseTopic.value
		}
		if username.value != nil {
			cfg.Broker.Username = *username.value
		}
		if password.value != nil {
			cfg.Broker.Password = *password.value
		}
		if cfg.Broker.URL == "" {
			return usageErrorf("--url is required, e.g. --url mqtt://192.168.1.10:1883")
		}
		path, err := config.Save(cfg)
		if err != nil {
			return err
		}
		result := brokerSetup{cfg.Broker.URL, nonEmpty(cfg.Broker.Username), cfg.Broker.BaseTopic, path}
		return writeChange(cmd, result, fmt.Sprintf("Saved %s (base topic %s). Check it with `climago broker status`, then run `climago daemon start`.",
			result.BrokerURL, result.BaseTopic))
	}
	return cmd
}

type brokerStatus struct {
	BrokerURL      string   `json:"broker_url"`
	BaseTopic      string   `json:"base_topic"`
	BridgeState    *string  `json:"bridge_state"`
	Devices        *int     `json:"devices"`
	ClimateSensors []string `json:"climate_sensors"`
}

func brokerStatusCmd() *cobra.Command {
	cmd := leaf(effectRead, &cobra.Command{
		Use:   "status",
		Short: "Connect to the broker and look for the Zigbee2MQTT bridge",
		Long: `Connect to the broker and look for the Zigbee2MQTT bridge, without the daemon.

Fails with network or unauthorized if the broker cannot be used. If no bridge
answers under the base topic within --timeout, bridge_state and devices are
null. climate_sensors are the friendly names of the devices that report both
temperature and humidity.`,
		Example: "  climago broker status --json",
		Args:    cobra.NoArgs,
	})
	timeout := durationFlag(cmd, "timeout", 5*time.Second, "how long to wait for the broker and the bridge")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		b, err := config.LoadBroker()
		if err != nil {
			return err
		}
		status, err := probeBroker(cmd.Context(), b, timeout.value)
		if err != nil {
			return err
		}
		return writeRead(cmd, status, status.text())
	}
	return cmd
}

func probeBroker(ctx context.Context, b config.Broker, timeout time.Duration) (brokerStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tracker := z2m.NewTracker(b.BaseTopic, now)
	complete := make(chan struct{})
	var once sync.Once
	conn, err := broker.Connect(ctx, b, b.BaseTopic+"/bridge/#", broker.Handlers{
		Message: func(m broker.Message) {
			tracker.Handle(m.Topic, m.Payload, m.Retained)
			if snap := tracker.Snapshot(); snap.DevicesSeen && snap.BridgeState != "" {
				once.Do(func() { close(complete) })
			}
		},
	})
	if err != nil {
		return brokerStatus{}, err
	}
	defer conn.Close()
	select {
	case <-complete:
	case <-ctx.Done():
	}

	snap := tracker.Snapshot()
	status := brokerStatus{BrokerURL: b.URL, BaseTopic: b.BaseTopic, BridgeState: nonEmpty(snap.BridgeState), ClimateSensors: []string{}}
	if snap.DevicesSeen {
		status.Devices = &snap.DeviceCount
	}
	for _, s := range snap.Sensors {
		status.ClimateSensors = append(status.ClimateSensors, s.FriendlyName)
	}
	return status, nil
}

func (s brokerStatus) text() string {
	text := "Connected to " + s.BrokerURL + "."
	if s.BridgeState == nil && s.Devices == nil {
		return text + fmt.Sprintf("\nNo Zigbee2MQTT bridge answered under %s/bridge. Is the base topic right? Set it with `climago broker setup --base-topic <topic>`.", s.BaseTopic)
	}
	if s.BridgeState != nil {
		text += fmt.Sprintf("\nZigbee2MQTT bridge under %s: %s.", s.BaseTopic, *s.BridgeState)
	}
	if s.Devices != nil {
		text += fmt.Sprintf("\n%d devices, %d with temperature and humidity", *s.Devices, len(s.ClimateSensors))
		if len(s.ClimateSensors) > 0 {
			text += ": " + strings.Join(s.ClimateSensors, ", ")
		}
		text += "."
	}
	return text
}
