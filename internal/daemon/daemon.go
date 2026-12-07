// Package daemon keeps a connection to the broker open and mirrors every
// temperature and humidity sensor into the state file the CLI reads.
package daemon

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/mathisarends/climago/internal/broker"
	"github.com/mathisarends/climago/internal/config"
	"github.com/mathisarends/climago/internal/state"
	"github.com/mathisarends/climago/internal/z2m"
)

type Options struct {
	Broker config.Broker
	// Flush is how often pending changes are written, Heartbeat how often
	// the state file is rewritten without any.
	Flush     time.Duration
	Heartbeat time.Duration
	// RetryMin and RetryMax bound the wait between failed first connections.
	RetryMin time.Duration
	RetryMax time.Duration
	Log      io.Writer
	Now      func() time.Time
}

func (o *Options) defaults() {
	if o.Flush <= 0 {
		o.Flush = time.Second
	}
	if o.Heartbeat <= 0 {
		o.Heartbeat = 30 * time.Second
	}
	if o.RetryMin <= 0 {
		o.RetryMin = 2 * time.Second
	}
	if o.RetryMax <= 0 {
		o.RetryMax = time.Minute
	}
	if o.Log == nil {
		o.Log = io.Discard
	}
	if o.Now == nil {
		o.Now = time.Now
	}
}

type runner struct {
	opts    Options
	tracker *z2m.Tracker

	mu    sync.Mutex
	info  state.Daemon
	dirty bool
}

// Run holds the daemon lock until ctx is cancelled. A broker that cannot be
// reached is retried with backoff; the reason is kept in the state file.
func Run(ctx context.Context, opts Options) error {
	opts.defaults()
	lock, err := state.Acquire()
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()

	r := &runner{
		opts:    opts,
		tracker: z2m.NewTracker(opts.Broker.BaseTopic, opts.Now),
		info: state.Daemon{
			PID:       os.Getpid(),
			StartedAt: opts.Now().UTC(),
			BrokerURL: opts.Broker.URL,
			BaseTopic: opts.Broker.BaseTopic,
		},
	}
	if previous, err := state.Load(); err == nil &&
		previous.Daemon.BrokerURL == opts.Broker.URL && previous.Daemon.BaseTopic == opts.Broker.BaseTopic {
		r.tracker.Seed(previous.Sensors)
	}
	if err := r.save(); err != nil {
		return err
	}
	r.logf("climago daemon %d watching %s on %s", r.info.PID, r.tracker.Filter(), opts.Broker.URL)

	conn, err := r.connect(ctx)
	if conn != nil {
		defer conn.Close()
	}
	if err == nil {
		err = r.loop(ctx)
	}
	r.mu.Lock()
	r.info.Connected = false
	r.mu.Unlock()
	if saveErr := r.save(); err == nil {
		err = saveErr
	}
	r.logf("climago daemon %d stopped", r.info.PID)
	return err
}

func (r *runner) connect(ctx context.Context) (*broker.Conn, error) {
	handlers := broker.Handlers{
		Message: func(m broker.Message) {
			if r.tracker.Handle(m.Topic, m.Payload, m.Retained) {
				r.markDirty(nil)
			}
		},
		Connected: func() {
			r.logf("connected and subscribed")
			r.markDirty(func(d *state.Daemon) { d.Connected, d.LastError = true, "" })
		},
		Lost: func(err error) {
			r.logf("connection lost: %v", err)
			r.markDirty(func(d *state.Daemon) { d.Connected, d.LastError = false, err.Error() })
		},
	}
	wait := r.opts.RetryMin
	for {
		attempt, cancel := context.WithTimeout(ctx, 15*time.Second)
		conn, err := broker.Connect(attempt, r.opts.Broker, r.tracker.Filter(), handlers)
		cancel()
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, nil
		}
		r.logf("%v; retrying in %s", err, wait)
		r.markDirty(func(d *state.Daemon) { d.LastError = err.Error() })
		if err := r.flushIfDirty(); err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, nil
		case <-time.After(wait):
		}
		wait = min(wait*2, r.opts.RetryMax)
	}
}

func (r *runner) loop(ctx context.Context) error {
	flush := time.NewTicker(r.opts.Flush)
	defer flush.Stop()
	heartbeat := time.NewTicker(r.opts.Heartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-flush.C:
			if err := r.flushIfDirty(); err != nil {
				return err
			}
		case <-heartbeat.C:
			if err := r.save(); err != nil {
				return err
			}
		}
	}
}

func (r *runner) markDirty(update func(*state.Daemon)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if update != nil {
		update(&r.info)
	}
	r.dirty = true
}

func (r *runner) flushIfDirty() error {
	r.mu.Lock()
	dirty := r.dirty
	r.mu.Unlock()
	if !dirty {
		return nil
	}
	return r.save()
}

func (r *runner) save() error {
	snap := r.tracker.Snapshot()
	r.mu.Lock()
	r.dirty = false
	r.info.HeartbeatAt = r.opts.Now().UTC()
	r.info.BridgeState = snap.BridgeState
	r.info.DevicesSeen = snap.DevicesSeen
	info := r.info
	r.mu.Unlock()
	if err := state.Save(state.State{Daemon: info, Sensors: snap.Sensors}); err != nil {
		return fmt.Errorf("writing the state file: %w", err)
	}
	return nil
}

func (r *runner) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(r.opts.Log, "%s %s\n", r.opts.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}
