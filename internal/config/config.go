package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	dirName          = "climago"
	configFile       = "config.json"
	DefaultBaseTopic = "zigbee2mqtt"
)

var ErrNotConfigured = errors.New("no MQTT broker configured: run `climago broker setup --url mqtt://<host>:1883` or set CLIMAGO_MQTT_URL")

type Broker struct {
	URL       string `json:"url"`
	Username  string `json:"username,omitempty"`
	Password  string `json:"password,omitempty"`
	BaseTopic string `json:"base_topic"`
}

// Config is what config.json holds. Rooms maps a sensor's IEEE address to a
// room name that overrides the one derived from its friendly name.
type Config struct {
	Broker Broker            `json:"broker"`
	Rooms  map[string]string `json:"rooms,omitempty"`
}

// Dir returns the directory climago keeps its config, state, and lock in.
// CLIMAGO_CONFIG_DIR overrides the OS default.
func Dir() (string, error) {
	dir := os.Getenv("CLIMAGO_CONFIG_DIR")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, dirName)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func Path(name string) (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// Load reads config.json without applying environment overrides, so that
// saving it again never persists a value that only came from the environment.
func Load() (Config, error) {
	cfg := Config{Broker: Broker{BaseTopic: DefaultBaseTopic}}
	path, err := Path(configFile)
	if err != nil {
		return cfg, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	if cfg.Broker.BaseTopic == "" {
		cfg.Broker.BaseTopic = DefaultBaseTopic
	}
	return cfg, nil
}

func Save(cfg Config) (string, error) {
	path, err := Path(configFile)
	if err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	return path, WriteFileAtomic(path, append(data, '\n'), 0o600)
}

// LoadBroker applies CLIMAGO_MQTT_URL, CLIMAGO_MQTT_USERNAME,
// CLIMAGO_MQTT_PASSWORD, and CLIMAGO_BASE_TOPIC over config.json.
func LoadBroker() (Broker, error) {
	cfg, err := Load()
	if err != nil {
		return cfg.Broker, err
	}
	b := cfg.Broker
	if v := os.Getenv("CLIMAGO_MQTT_URL"); v != "" {
		b.URL = v
	}
	if v := os.Getenv("CLIMAGO_MQTT_USERNAME"); v != "" {
		b.Username = v
	}
	if v := os.Getenv("CLIMAGO_MQTT_PASSWORD"); v != "" {
		b.Password = v
	}
	if v := os.Getenv("CLIMAGO_BASE_TOPIC"); v != "" {
		b.BaseTopic = v
	}
	if b.URL == "" {
		return b, ErrNotConfigured
	}
	normalized, err := NormalizeURL(b.URL)
	if err != nil {
		return b, err
	}
	b.URL = normalized
	if err := ValidateBaseTopic(b.BaseTopic); err != nil {
		return b, err
	}
	return b, nil
}

var (
	plainSchemes  = []string{"mqtt", "tcp"}
	secureSchemes = []string{"mqtts", "ssl", "tls"}
)

// NormalizeURL accepts mqtt://, mqtts://, tcp://, ssl://, and tls:// URLs and
// a bare host[:port], and adds the protocol's default port when it is missing.
func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "mqtt://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("invalid broker URL %q: want mqtt://<host>[:port] or mqtts://<host>[:port]", raw)
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	switch {
	case slices.Contains(plainSchemes, scheme):
		if port == "" {
			port = "1883"
		}
	case slices.Contains(secureSchemes, scheme):
		if port == "" {
			port = "8883"
		}
	default:
		return "", fmt.Errorf("unsupported broker URL scheme %q: want mqtt or mqtts", u.Scheme)
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("invalid broker URL %q: a broker URL has no path", raw)
	}
	return scheme + "://" + net.JoinHostPort(u.Hostname(), port), nil
}

func ValidateBaseTopic(topic string) error {
	if topic == "" || strings.ContainsAny(topic, "#+") || strings.HasPrefix(topic, "/") || strings.HasSuffix(topic, "/") {
		return fmt.Errorf("invalid base topic %q: want the Zigbee2MQTT base topic, e.g. %s", topic, DefaultBaseTopic)
	}
	return nil
}

// WriteFileAtomic replaces path in one step, so a concurrent reader sees
// either the old or the new content, never a partial file.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(f.Name(), perm)
	}
	if err != nil {
		return err
	}
	return renameWithRetry(f.Name(), path)
}
