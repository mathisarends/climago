package config

import (
	"bufio"
	"os"
	"slices"
	"strings"
)

var dotEnvKeys = []string{
	"CLIMAGO_MQTT_URL", "CLIMAGO_MQTT_USERNAME", "CLIMAGO_MQTT_PASSWORD",
	"CLIMAGO_BASE_TOPIC", "CLIMAGO_CONFIG_DIR",
}

// LoadDotEnv applies a .env in the working directory; exported variables win.
func LoadDotEnv() {
	f, err := os.Open(".env")
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if !slices.Contains(dotEnvKeys, key) {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if _, set := os.LookupEnv(key); !set {
			_ = os.Setenv(key, value)
		}
	}
	_ = scanner.Err()
}
