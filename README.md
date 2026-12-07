# climago

Temperature and humidity per room, straight from your Zigbee sensors (such as
the SONOFF SNZB-02P), for you and your AI agents.

```console
$ climago room list
Bathroom          23.4 °C    71 %  2m ago
Bedroom           17.9 °C    58 %  5h00m ago [stale]
Living room       21.7 °C    48 %  41s ago
```

Ask an agent _"How humid is the bathroom?"_ and it runs
`climago room get bathroom --json`, which answers (formatted here for reading):

```json
{
  "ok": true,
  "data": {
    "room": "Bathroom",
    "temperature_c": 23.4,
    "humidity_pct": 71,
    "updated_at": "2026-12-07T20:26:41Z",
    "age_s": 121,
    "stale": false,
    "sensors": ["0x00124b0029d4e5f6"]
  }
}
```

climago is a single static binary for Linux, macOS, and Windows. It reads your
sensors through [Zigbee2MQTT](https://www.zigbee2mqtt.io/) and needs nothing
else.

## How it works

```mermaid
flowchart LR
  subgraph network["Your Zigbee network"]
    direction TB
    sensors["🌡️ SNZB-02P sensors"] -->|Zigbee| z2m["Zigbee2MQTT"]
    z2m -->|publishes| broker[("MQTT broker")]
  end
  subgraph climago["climago"]
    direction TB
    daemon["climago daemon"] -->|records| state[("state.json")]
    state -->|answers instantly| cli["climago room list"]
  end
  network -->|subscribed| climago
```

Battery-powered sensors only report when a value changes, often minutes
apart, and Zigbee2MQTT does not keep their last message by default. A command
that connected only when asked would therefore see nothing.

So the **daemon** stays connected in the background and writes every reading to
a state file. Every other command reads that file and answers in milliseconds,
whether the daemon runs or not.

## Get started

You need a Zigbee coordinator (e.g. a USB dongle) with your sensors paired in
Zigbee2MQTT 1.30 or later, and the MQTT broker it publishes to, e.g. Mosquitto.

**1. Install.** Download the archive for your system from the
[latest release](https://github.com/mathisarends/climago/releases/latest) and
put `climago` (or `climago.exe`) on your `PATH`. Or build it yourself:

```sh
go install github.com/mathisarends/climago@latest
```

**2. Point it at your broker** and check that it finds the sensors. Add
`--username` and `--password` if your broker requires them.

```console
$ climago broker setup --url mqtt://192.168.1.10:1883
$ climago broker status
Connected to mqtt://192.168.1.10:1883.
Zigbee2MQTT bridge under zigbee2mqtt: online.
5 devices, 4 with temperature and humidity: Bathroom/climate, Bedroom, …
```

**3. Start recording**, then ask:

```console
$ climago daemon start
Started the daemon (PID 4242). Its log is ~/.config/climago/daemon.log.
$ climago room list
```

**Recommended:** Zigbee2MQTT can stamp each message with the time the sensor
was last heard from. With it, climago knows exactly how old every reading is,
even after a restart. Add this to Zigbee2MQTT's `configuration.yaml`:

```yaml
advanced:
  last_seen: ISO_8601
```

## Rooms

climago finds every device that measures both temperature and humidity. Its room
comes from its name in Zigbee2MQTT. If the name contains a slash, everything
before the last slash is the room:

| Name in Zigbee2MQTT  | Room          |
| -------------------- | ------------- |
| `Bedroom`            | Bedroom       |
| `Bathroom/climate`   | Bathroom      |
| `Living room/sofa`   | Living room   |
| `Living room/window` | Living room   |

A room with several sensors shows their average: above, `Living room` is
21.7 °C, between the sofa's 22.0 °C and the window's 21.4 °C.

To put a sensor in another room without renaming it in Zigbee2MQTT, assign it
by its IEEE address, which `sensor list` shows along with its battery level:

```sh
climago sensor list
climago sensor assign 0x00124b0029000001 "Guest room"
```

## Fresh or stale?

Every reading comes with its age. If it is older than `--max-age` (2 hours by
default), or its age is unknown, it is marked **stale**, like the bedroom
above, whose sensor has not reported for five hours. That usually means an
empty battery or a sensor out of range.

A room averages only its fresh sensors. Only when all of them are stale does it
fall back to the stale values, and then the room is stale too.

```sh
climago room list --max-age 30m    # be stricter
```

## Commands

| Command                               | What it does                                                   |
| ------------------------------------- | -------------------------------------------------------------- |
| `room list`                           | Temperature and humidity of every room                         |
| `room get <room>`                     | One room, matched ignoring case                                |
| `sensor list`                         | Every sensor with its room, reading, battery, and link quality |
| `sensor assign <ieee-address> <room>` | Put a sensor in another room                                   |
| `sensor unassign <ieee-address>`      | Let its room follow its Zigbee2MQTT name again                 |
| `daemon start` / `daemon stop`        | Run the recording daemon in the background, or end it          |
| `daemon status`                       | Whether it runs, is connected, and when it last wrote          |
| `daemon run`                          | The daemon in the foreground, for systemd and the like         |
| `broker setup`                        | Save `--url`, `--username`, `--password`, `--base-topic`       |
| `broker status`                       | Connect once and look for the Zigbee2MQTT bridge               |

## For agents and scripts

Every command accepts `--json` and answers with one JSON document on one line:

- **Success** goes to stdout as `{"ok": true, "data": …}`.
- **Errors** go to stderr as `{"ok": false, "error": {"code": …, "message": …, "retryable": …}}`.
- **Lists** are `{"items": […], "total": n}`.
- **Missing values** are `null`, never left out.

`climago --help --json` describes every command, argument, and flag, and
whether a command only reads (`read`) or is safe to repeat (`idempotent`).

Nothing is guessed: sensors are always IEEE addresses, and rooms match their
full name, ignoring case. A wrong name lists the right ones:

```console
$ climago room get garage
error: no room "garage" (rooms: Bathroom, Bedroom, Living room)
```

| Exit code | Meaning                     | `code`                                                      |
| --------- | --------------------------- | ----------------------------------------------------------- |
| 0         | Success                     |                                                             |
| 1         | The command failed          | `not_found`, `already_running`, `daemon_failed`, `internal` |
| 2         | Invalid arguments           | `usage`                                                     |
| 3         | Something isn't set up      | `not_configured`, `unauthorized`, `no_data`                 |
| 4         | The broker can't be reached | `network`                                                   |

## Configuration

`broker setup` saves its settings to `config.json` in the user config directory,
next to the daemon's state file and log:

| System  | Directory                               |
| ------- | --------------------------------------- |
| Linux   | `~/.config/climago`                     |
| macOS   | `~/Library/Application Support/climago` |
| Windows | `%AppData%\climago`                     |

Environment variables override the saved values, also from a `.env` file in the
working directory (see `.env.example`):

| Variable                | Overrides           |
| ----------------------- | ------------------- |
| `CLIMAGO_MQTT_URL`      | `--url`             |
| `CLIMAGO_MQTT_USERNAME` | `--username`        |
| `CLIMAGO_MQTT_PASSWORD` | `--password`        |
| `CLIMAGO_BASE_TOPIC`    | `--base-topic`      |
| `CLIMAGO_CONFIG_DIR`    | The directory above |

## Keep the daemon running

`daemon start` lasts until the next reboot. To start the daemon automatically,
let your system run `climago daemon run`.

**Linux (systemd).** Save as `~/.config/systemd/user/climago.service`:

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

**Windows.** Start it at every logon:

```powershell
schtasks /Create /TN climago /SC ONLOGON /TR "climago.exe daemon start"
```

## Development

```sh
go build ./...
go test ./...                # runs a real MQTT broker in-process
./scripts/format.sh          # gofumpt + gci
./scripts/lint.sh            # golangci-lint
./scripts/check-coverage.sh  # coverage, threshold defaults to 90
```
