package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mathisarends/climago/internal/testbroker"
)

func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CLIMAGO_CONFIG_DIR", dir)
	for _, key := range dotEnvKeys[:4] {
		t.Setenv(key, "")
	}
	return dir
}

func TestNormalizeURL(t *testing.T) {
	for raw, want := range map[string]string{
		"192.168.1.10":            "mqtt://192.168.1.10:1883",
		" mqtt://broker.local ":   "mqtt://broker.local:1883",
		"MQTT://broker:1884/":     "mqtt://broker:1884",
		"mqtts://broker":          "mqtts://broker:8883",
		"tcp://broker":            "tcp://broker:1883",
		"ssl://broker:9000":       "ssl://broker:9000",
		"mqtt://[fe80::1]":        "mqtt://[fe80::1]:1883",
		"tls://user@broker:8884/": "tls://broker:8884",
	} {
		if got, err := NormalizeURL(raw); err != nil || got != want {
			t.Errorf("NormalizeURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "http://broker", "mqtt://", "mqtt://broker/topic", "ws://broker"} {
		if got, err := NormalizeURL(raw); err == nil {
			t.Errorf("NormalizeURL(%q) = %q, want an error", raw, got)
		}
	}
}

func TestValidateBaseTopic(t *testing.T) {
	for _, ok := range []string{"zigbee2mqtt", "home/zigbee"} {
		if err := ValidateBaseTopic(ok); err != nil {
			t.Errorf("ValidateBaseTopic(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "zigbee/#", "+", "/zigbee", "zigbee/"} {
		if ValidateBaseTopic(bad) == nil {
			t.Errorf("ValidateBaseTopic(%q) = nil", bad)
		}
	}
}

func TestLoadBrokerLayersEnvironmentOverTheFile(t *testing.T) {
	isolate(t)
	if _, err := LoadBroker(); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("LoadBroker() error = %v", err)
	}
	if _, err := Save(Config{Broker: Broker{URL: "mqtt://file:1883", Username: "file", BaseTopic: "z2m"}, Rooms: map[string]string{"0x1": "Office"}}); err != nil {
		t.Fatal(err)
	}
	b, err := LoadBroker()
	if err != nil || b != (Broker{URL: "mqtt://file:1883", Username: "file", BaseTopic: "z2m"}) {
		t.Fatalf("LoadBroker() = %+v, %v", b, err)
	}

	t.Setenv("CLIMAGO_MQTT_URL", "env-host")
	t.Setenv("CLIMAGO_MQTT_USERNAME", "env-user")
	password := testbroker.Password()
	t.Setenv("CLIMAGO_MQTT_PASSWORD", password)
	t.Setenv("CLIMAGO_BASE_TOPIC", "env/topic")
	b, err = LoadBroker()
	if err != nil || b != (Broker{URL: "mqtt://env-host:1883", Username: "env-user", Password: password, BaseTopic: "env/topic"}) {
		t.Fatalf("LoadBroker() = %+v, %v", b, err)
	}
	cfg, err := Load()
	if err != nil || cfg.Broker.Username != "file" || cfg.Rooms["0x1"] != "Office" {
		t.Errorf("Load() = %+v, %v; the environment must not leak into the file", cfg, err)
	}

	t.Setenv("CLIMAGO_BASE_TOPIC", "bad/#")
	if _, err := LoadBroker(); err == nil {
		t.Error("an invalid base topic was accepted")
	}
	t.Setenv("CLIMAGO_MQTT_URL", "http://nope")
	if _, err := LoadBroker(); err == nil {
		t.Error("an invalid URL was accepted")
	}
}

func TestLoadRejectsBrokenJSONAndDefaultsTheBaseTopic(t *testing.T) {
	dir := isolate(t)
	path := filepath.Join(dir, configFile)
	if err := os.WriteFile(path, []byte(`{"broker":{"url":"mqtt://x:1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(); err != nil || cfg.Broker.BaseTopic != DefaultBaseTopic {
		t.Errorf("Load() = %+v, %v", cfg, err)
	}
	if err := os.WriteFile(path, []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Errorf("Load() error = %v", err)
	}
	if _, err := LoadBroker(); err == nil {
		t.Error("LoadBroker() accepted broken JSON")
	}
}

func TestDirDefaultsToTheUserConfigDir(t *testing.T) {
	t.Setenv("CLIMAGO_CONFIG_DIR", "")
	home := t.TempDir()
	t.Setenv("APPDATA", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("HOME", home)
	dir, err := Dir()
	if err != nil || filepath.Base(dir) != dirName {
		t.Errorf("Dir() = %q, %v", dir, err)
	}
}

func TestLoadDotEnv(t *testing.T) {
	isolate(t)
	t.Chdir(t.TempDir())
	LoadDotEnv()
	env := "# comment\nexport CLIMAGO_MQTT_URL=\"mqtt://dotenv\"\nCLIMAGO_MQTT_USERNAME = 'user'\nCLIMAGO_BASE_TOPIC=kept\nOTHER=x\nnot a pair\n"
	if err := os.WriteFile(".env", []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIMAGO_BASE_TOPIC", "exported")
	_ = os.Unsetenv("CLIMAGO_MQTT_URL")
	_ = os.Unsetenv("CLIMAGO_MQTT_USERNAME")
	t.Setenv("OTHER", "")
	_ = os.Unsetenv("OTHER")
	LoadDotEnv()
	if got := os.Getenv("CLIMAGO_MQTT_URL"); got != "mqtt://dotenv" {
		t.Errorf("CLIMAGO_MQTT_URL = %q", got)
	}
	if got := os.Getenv("CLIMAGO_MQTT_USERNAME"); got != "user" {
		t.Errorf("CLIMAGO_MQTT_USERNAME = %q", got)
	}
	if got := os.Getenv("CLIMAGO_BASE_TOPIC"); got != "exported" {
		t.Errorf("CLIMAGO_BASE_TOPIC = %q, exported variables must win", got)
	}
	if _, set := os.LookupEnv("OTHER"); set {
		t.Error("an unrelated key was loaded")
	}
}

func TestWriteFileAtomicReplacesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.json")
	for _, content := range []string{"one", "two"} {
		if err := WriteFileAtomic(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if data, err := ReadFileWithRetry(path); err != nil || string(data) != content {
			t.Errorf("content = %q, %v", data, err)
		}
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
	if _, err := ReadFileWithRetry(filepath.Join(t.TempDir(), "missing")); !os.IsNotExist(err) {
		t.Errorf("ReadFileWithRetry(missing) error = %v", err)
	}
	if err := WriteFileAtomic(filepath.Join(t.TempDir(), "no", "dir"), nil, 0o600); err == nil {
		t.Error("writing into a missing directory succeeded")
	}
}
