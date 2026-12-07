# climago

An agent-first CLI for room climate: temperature and humidity per room from
Zigbee sensors such as the SONOFF SNZB-02P, read through
[Zigbee2MQTT](https://www.zigbee2mqtt.io/). A single static binary with a small,
uniform command set that behaves predictably, modeled after
[spoti](https://github.com/mathisarends/spoti) and
[huego](https://github.com/mathisarends/huego).

```
SNZB-02P ──Zigbee──▶ coordinator ──▶ Zigbee2MQTT ──▶ MQTT broker ◀── climago daemon ──▶ state.json ◀── climago room list
```

Battery-powered sensors report only when a value changes, and Zigbee2MQTT does
not retain their messages by default, so a CLI that connects on demand would
see nothing. Instead, `climago daemon` stays connected and records every
reading in a state file, and every other command answers instantly from it.

## Requirements

- A Zigbee coordinator (e.g. a USB dongle) with the sensors paired in
  Zigbee2MQTT 1.30 or later.
- The MQTT broker Zigbee2MQTT publishes to, e.g. Mosquitto.

Recommended in Zigbee2MQTT's `configuration.yaml`, so that ages are exact even
for readings that arrived before the daemon started:

```yaml
advanced:
  last_seen: ISO_8601
```

Without it, climago times a reading when it arrives, so the cached values
Zigbee2MQTT re-sends when it restarts look fresh, and it reports retained
readings it saw on connecting as of unknown age, which counts as stale.

## Install

Download the archive for your OS/arch from the
[latest release](https://github.com/mathisarends/climago/releases/latest),
extract it, and put `climago` (or `climago.exe`) on your `PATH`. Or build from
source:

```sh
go install github.com/mathisarends/climago@latest
```

## Setup

```sh
climago broker setup --url mqtt://192.168.1.10:1883 --username climago --password secret
climago broker status     # finds the Zigbee2MQTT bridge and lists the climate sensors
climago daemon start      # records readings in the background from now on
climago room list
```

The broker settings live in `config.json` in the user config directory
(`~/.config/climago` on Linux, `~/Library/Application Support/climago` on
macOS, `%AppData%\climago` on Windows), next to the daemon's `state.json`,
`daemon.log`, and `daemon.lock`. `CLIMAGO_MQTT_URL`, `CLIMAGO_MQTT_USERNAME`,
`CLIMAGO_MQTT_PASSWORD`, and `CLIMAGO_BASE_TOPIC` override the saved values,
as environment variables or in a `.env` file in the working directory (see
`.env.example`). `CLIMAGO_CONFIG_DIR` moves the directory.

### Rooms

Every Zigbee2MQTT device that exposes both temperature and humidity is a
sensor. Its room is its friendly name, up to the last slash if there is one, so
`Kitchen` and `Kitchen/climate` are both in the room `Kitchen`. To use another
room without renaming the device in Zigbee2MQTT:

```sh
climago sensor list                                      # find the IEEE address
climago sensor assign 0x00124b0029a1b2c3 "Living room"
```

A room with several sensors reports their average.

### Keeping the daemon running

`daemon start` does not survive a reboot. To keep the daemon running, let the
init system run `climago daemon run` in the foreground. With systemd, as
`~/.config/systemd/user/climago.service`:

```ini
[Unit]
Description=climago daemon
After=network-online.target

[Service]
ExecStart=%h/.local/bin/climago daemon run
Restart=on-failure

[Install]
WantedBy=default.target
```

```sh
systemctl --user enable --now climago
```

On Windows, a scheduled task at logon does the same:

```powershell
schtasks /Create /TN climago /SC ONLOGON /TR "climago.exe daemon start"
```

## Rules

1. **Reads never connect to the broker.** `room` and `sensor list` answer from
   the daemon's state file, in milliseconds, whether or not the daemon runs.
2. **Every value says how old it is.** `updated_at` and `age_s` come with each
   reading; one older than `--max-age` (default `2h`) or of unknown age is
   `stale`. A stale room averages all its sensors, a fresh one only its fresh
   ones.
3. **Nothing is guessed.** Sensors are IEEE addresses from `sensor list`. Rooms
   match ignoring case, never partially.
4. **Every command answers in the same JSON envelope** with `--json`.
5. **Commands set a state instead of toggling it.** `daemon start` and
   `daemon stop` report with `already` whether there was anything to do.

There are no aliases, and flags mean the same thing on every command.

## Commands

| Command                                  | What it does                                                         |
| ---------------------------------------- | -------------------------------------------------------------------- |
| `room list`                              | Temperature and humidity of every room                               |
| `room get <room>`                        | One room                                                             |
| `sensor list`                            | Every sensor with its room, reading, battery, and link quality       |
| `sensor assign <ieee-address> <room>`    | Put a sensor in a room regardless of its friendly name               |
| `sensor unassign <ieee-address>`         | Let the room follow the friendly name again                          |
| `daemon start` / `stop`                  | Run the recording daemon in the background, or end it               |
| `daemon status`                          | Whether it runs, is connected, and when it last wrote                |
| `daemon run`                             | The daemon in the foreground, for systemd and the like               |
| `broker setup`                           | `--url`, `--username`, `--password`, `--base-topic`                  |
| `broker status`                          | Connect once and look for the Zigbee2MQTT bridge, without the daemon |

## JSON contract

`climago --help --json` returns the whole command tree with arguments, flags,
and the effect of every command: `read` or `idempotent`. It works on every
command, and so does `--json` everywhere else.

Success goes to stdout, errors go to stderr:

```json
{"ok": true, "data": {"room": "Living room", "temperature_c": 21.5, "humidity_pct": 47, "updated_at": "2026-12-07T19:55:00Z", "age_s": 300, "stale": false, "sensors": ["0x00124b0029a1b2c3"]}}
{"ok": false, "error": {"code": "no_data", "message": "...", "retryable": false}}
```

- **Lists** are always `{"items": [], "total": 0}`.
- **Missing values are `null`**, never omitted: a sensor without a battery
  reading has `"battery_pct": null`. `available` is `null` unless Zigbee2MQTT's
  availability feature is on.
- **`retryable`** means repeating the exact same call may succeed.

| Exit code | `code`                                                     |
| --------- | ---------------------------------------------------------- |
| 1         | `not_found`, `already_running`, `daemon_failed`, `internal` |
| 2         | `usage`                                                    |
| 3         | `not_configured`, `unauthorized`, `no_data`                |
| 4         | `network`                                                  |

Without `--json`, output is plain text, errors are `error: <message>`, and
`--quiet` suppresses confirmations.

## Development

```sh
go build ./...
go test ./...                # runs a real MQTT broker in-process
./scripts/format.sh          # gofumpt + gci
./scripts/lint.sh            # golangci-lint
./scripts/check-coverage.sh  # go test -cover, threshold defaults to 90
```
