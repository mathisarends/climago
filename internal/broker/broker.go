// Package broker is the thin layer over the MQTT client: one connection, one
// subscription, renewed on every reconnect.
package broker

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
	"github.com/mathisarends/climago/internal/config"
)

type Message struct {
	Topic    string
	Payload  []byte
	Retained bool
}

type Handlers struct {
	Message   func(Message)
	Connected func()
	// Lost is called when the connection drops or the subscription is refused.
	Lost func(error)
}

// Error is a failed connection attempt. Unauthorized means the broker
// rejected the credentials; anything else is a network problem.
type Error struct {
	Err          error
	Unauthorized bool
}

func (e *Error) Error() string { return e.Err.Error() }

func (e *Error) Unwrap() error { return e.Err }

type Conn struct{ client mqtt.Client }

// Connect makes one connection attempt bounded by ctx. Once connected, the
// client reconnects and resubscribes on its own until Close.
func Connect(ctx context.Context, b config.Broker, filter string, h Handlers) (*Conn, error) {
	opts := mqtt.NewClientOptions().
		AddBroker(b.URL).
		SetClientID(clientID()).
		SetUsername(b.Username).
		SetPassword(b.Password).
		SetCleanSession(true).
		SetAutoReconnect(true).
		SetConnectRetry(false).
		SetKeepAlive(30 * time.Second).
		SetMaxReconnectInterval(time.Minute).
		SetConnectTimeout(10 * time.Second)
	if isTLS(b.URL) {
		opts.SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12})
	}
	onMessage := func(_ mqtt.Client, m mqtt.Message) {
		if h.Message != nil {
			h.Message(Message{Topic: m.Topic(), Payload: m.Payload(), Retained: m.Retained()})
		}
	}
	opts.SetOnConnectHandler(func(c mqtt.Client) {
		token := c.Subscribe(filter, 0, onMessage)
		// Waiting inside the handler would block the client's message loop.
		go func() {
			if token.Wait(); token.Error() != nil {
				if h.Lost != nil {
					h.Lost(fmt.Errorf("subscribing to %s: %w", filter, token.Error()))
				}
				return
			}
			if h.Connected != nil {
				h.Connected()
			}
		}()
	})
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		if h.Lost != nil {
			h.Lost(err)
		}
	})

	client := mqtt.NewClient(opts)
	token := client.Connect()
	select {
	case <-token.Done():
	case <-ctx.Done():
		client.Disconnect(0)
		return nil, &Error{Err: fmt.Errorf("connecting to %s: %w", b.URL, ctx.Err())}
	}
	if err := token.Error(); err != nil {
		return nil, &Error{
			Err:          fmt.Errorf("connecting to %s: %w", b.URL, err),
			Unauthorized: errors.Is(err, packets.ErrorRefusedBadUsernameOrPassword) || errors.Is(err, packets.ErrorRefusedNotAuthorised),
		}
	}
	return &Conn{client}, nil
}

func (c *Conn) Close() { c.client.Disconnect(250) }

func isTLS(url string) bool {
	for _, scheme := range []string{"mqtts://", "ssl://", "tls://"} {
		if strings.HasPrefix(url, scheme) {
			return true
		}
	}
	return false
}

func clientID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "climago-" + hex.EncodeToString(b)
}
