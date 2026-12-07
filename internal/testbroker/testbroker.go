// Package testbroker runs a real MQTT broker in-process for tests. Only test
// files import it, so it never ends up in the climago binary.
package testbroker

import (
	"crypto/rand"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
)

type Broker struct {
	server *mqtt.Server
	close  sync.Once
	URL    string
}

// Start serves until the test ends. With a username, only that username and
// password may connect; otherwise anyone may.
func Start(t testing.TB, username, password string) *Broker {
	t.Helper()
	server := mqtt.New(&mqtt.Options{
		InlineClient: true,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	var err error
	if username == "" {
		err = server.AddHook(new(auth.AllowHook), nil)
	} else {
		err = server.AddHook(new(auth.Hook), &auth.Options{Ledger: &auth.Ledger{
			Auth: auth.AuthRules{{Username: auth.RString(username), Password: auth.RString(password), Allow: true}},
			ACL:  auth.ACLRules{{Filters: auth.Filters{"#": auth.ReadWrite}}},
		}})
	}
	if err != nil {
		t.Fatal(err)
	}
	address := FreeAddress(t)
	if err := server.AddListener(listeners.NewTCP(listeners.Config{ID: "tcp", Address: address})); err != nil {
		t.Fatal(err)
	}
	if err := server.Serve(); err != nil {
		t.Fatal(err)
	}
	b := &Broker{server: server, URL: "mqtt://" + address}
	t.Cleanup(b.Close)
	return b
}

// Close disconnects every client and stops listening.
func (b *Broker) Close() {
	b.close.Do(func() { _ = b.server.Close() })
}

func (b *Broker) Publish(t testing.TB, topic, payload string, retain bool) {
	t.Helper()
	if err := b.server.Publish(topic, []byte(payload), retain, 0); err != nil {
		t.Fatal(err)
	}
}

// Password returns a fresh random password, so that no credential literal
// ends up in the repository, where secret scanners would flag it.
func Password() string { return rand.Text() }

// FreeAddress returns a local address nothing listens on right now.
func FreeAddress(t testing.TB) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	_ = l.Close()
	return address
}

// Fixtures modeled on what Zigbee2MQTT 2.x publishes for a SONOFF SNZB-02P.
const (
	SensorIEEE = "0x00124b0029a1b2c3"
	OtherIEEE  = "0x00124b0029d4e5f6"
	PlugIEEE   = "0x00158d0001a2b3c4"

	Devices = `[
  {"ieee_address":"0x00124b00ffffffff","friendly_name":"Coordinator","type":"Coordinator","disabled":false,"definition":null},
  {"ieee_address":"` + SensorIEEE + `","friendly_name":"Living room","type":"EndDevice","disabled":false,
   "definition":{"model":"SNZB-02P","vendor":"SONOFF","description":"Temperature and humidity sensor","exposes":[
     {"type":"numeric","name":"battery","property":"battery","unit":"%"},
     {"type":"numeric","name":"temperature","property":"temperature","unit":"°C"},
     {"type":"numeric","name":"humidity","property":"humidity","unit":"%"},
     {"type":"numeric","name":"linkquality","property":"linkquality"}]}},
  {"ieee_address":"` + OtherIEEE + `","friendly_name":"Bedroom/climate","type":"EndDevice","disabled":false,
   "definition":{"model":"SNZB-02P","vendor":"SONOFF","exposes":[
     {"type":"numeric","property":"temperature"},{"type":"numeric","property":"humidity"}]}},
  {"ieee_address":"` + PlugIEEE + `","friendly_name":"Desk plug","type":"Router","disabled":false,
   "definition":{"model":"ZNCZ04LM","vendor":"Aqara","exposes":[
     {"type":"switch","features":[{"type":"binary","property":"state"}]},
     {"type":"numeric","property":"power"},{"type":"numeric","property":"temperature"}]}}
]`
	BridgeOnline = `{"state":"online"}`
)
