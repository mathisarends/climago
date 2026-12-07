package broker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mathisarends/climago/internal/config"
	"github.com/mathisarends/climago/internal/testbroker"
)

func TestConnectSubscribesAndDeliversRetainedMessages(t *testing.T) {
	password := testbroker.Password()
	b := testbroker.Start(t, "climago", password)
	b.Publish(t, "zigbee2mqtt/bridge/state", testbroker.BridgeOnline, true)

	messages := make(chan Message, 4)
	connected := make(chan struct{}, 1)
	conn, err := Connect(context.Background(), config.Broker{URL: b.URL, Username: "climago", Password: password}, "zigbee2mqtt/#", Handlers{
		Message:   func(m Message) { messages <- m },
		Connected: func() { connected <- struct{}{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	select {
	case m := <-messages:
		if m.Topic != "zigbee2mqtt/bridge/state" || string(m.Payload) != testbroker.BridgeOnline || !m.Retained {
			t.Errorf("message = %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no retained message")
	}
	select {
	case <-connected:
	case <-time.After(5 * time.Second):
		t.Fatal("Connected was not called")
	}
}

func TestConnectErrors(t *testing.T) {
	password := testbroker.Password()
	b := testbroker.Start(t, "climago", password)
	var brokerErr *Error

	_, err := Connect(context.Background(), config.Broker{URL: b.URL, Username: "climago", Password: testbroker.Password()}, "#", Handlers{})
	if !errors.As(err, &brokerErr) || !brokerErr.Unauthorized {
		t.Errorf("wrong password: error = %v", err)
	}

	_, err = Connect(context.Background(), config.Broker{URL: "mqtt://" + testbroker.FreeAddress(t)}, "#", Handlers{})
	if !errors.As(err, &brokerErr) || brokerErr.Unauthorized || errors.Unwrap(brokerErr) == nil {
		t.Errorf("unreachable: error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Connect(ctx, config.Broker{URL: b.URL, Username: "climago", Password: password}, "#", Handlers{})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: error = %v", err)
	}
}

func TestIsTLS(t *testing.T) {
	for url, want := range map[string]bool{"mqtts://b:8883": true, "ssl://b:1": true, "tls://b:1": true, "mqtt://b:1883": false} {
		if isTLS(url) != want {
			t.Errorf("isTLS(%q) = %v", url, !want)
		}
	}
}
