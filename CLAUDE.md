# climago

Go CLI for room temperature and humidity from Zigbee sensors (e.g. SONOFF
SNZB-02P) behind Zigbee2MQTT. Command contract and layout modeled after
mathisarends/spoti, project tooling after mathisarends/huego.

## Architecture

- `daemon run` is the only code that talks to the broker continuously; it
  mirrors sensors into `state.json`. Every read command answers from that file.
- `internal/z2m` knows Zigbee2MQTT topics and payloads, `internal/climate`
  rooms, ages, and averages, `internal/broker` the MQTT client, and
  `internal/state` the state file and the daemon lock.
- `internal/testbroker` runs a real MQTT broker in tests; only `_test.go` files
  may import it.

## Command contract

- Agent-first: `<namespace> <verb>`, no aliases. The rules in README.md apply to every command.
- Reads never mutate and never connect to the broker, except `broker status`.
- Validate all input before changing anything.
- A new command needs an effect (`leaf`) and an entry in `cmd/contract_test.go`.

## Code style

- No comments explaining what code does — names and structure should make that obvious.
- Only comment the non-obvious: a hidden constraint, why a workaround exists, a subtle invariant.
