package cmd

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mathisarends/climago/internal/testbroker"
	"github.com/spf13/cobra"
)

type contractCase struct {
	args   []string
	fields []string
	isList bool
	// needs is the error the command fails with before any setup, or "" if
	// it works without.
	needs string
}

var (
	roomFields   = []string{"room", "temperature_c", "humidity_pct", "updated_at", "age_s", "stale", "sensors"}
	sensorFields = []string{
		"ieee_address", "name", "room", "model", "vendor", "temperature_c", "humidity_pct",
		"battery_pct", "linkquality", "available", "updated_at", "age_s", "stale",
	}
)

// contract lists every command once with the exact data fields it returns.
var contract = map[string]contractCase{
	"room list":       {nil, roomFields, true, codeNoData},
	"room get":        {[]string{"living room"}, roomFields, false, codeNoData},
	"sensor list":     {nil, sensorFields, true, codeNoData},
	"sensor assign":   {[]string{testbroker.SensorIEEE, "Office"}, []string{"ieee_address", "room"}, false, codeNoData},
	"sensor unassign": {[]string{testbroker.SensorIEEE}, []string{"ieee_address", "room"}, false, codeNoData},
	"daemon start":    {nil, []string{"pid", "already", "log_path"}, false, codeNotConfigured},
	"daemon stop":     {nil, []string{"pid", "already"}, false, ""},
	"daemon status": {nil, []string{
		"running", "pid", "connected", "started_at", "heartbeat_at", "broker_url",
		"base_topic", "bridge_state", "sensors", "last_error", "state_path", "log_path",
	}, false, ""},
	"daemon run":    {nil, []string{"pid"}, false, codeNotConfigured},
	"broker setup":  {[]string{"--url", "mqtt://broker.local"}, []string{"broker_url", "username", "base_topic", "config_path"}, false, ""},
	"broker status": {nil, []string{"broker_url", "base_topic", "bridge_state", "devices", "climate_sensors"}, false, codeNotConfigured},
}

func contractFixture(t *testing.T) {
	t.Helper()
	isolate(t)
	writeState(t, fixtureState())
	stubDaemon(t)
	startBroker(t)
}

func leaves(cmd *cobra.Command) []*cobra.Command {
	if !cmd.HasSubCommands() {
		return []*cobra.Command{cmd}
	}
	var out []*cobra.Command
	for _, sub := range cmd.Commands() {
		if !sub.Hidden {
			out = append(out, leaves(sub)...)
		}
	}
	return out
}

func commandName(cmd *cobra.Command) string {
	return strings.TrimPrefix(cmd.CommandPath(), "climago ")
}

func testRoot() *cobra.Command {
	started := false
	return newRootCmd(&started)
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func TestContractCoversEveryCommand(t *testing.T) {
	var names []string
	for _, cmd := range leaves(testRoot()) {
		name := commandName(cmd)
		names = append(names, name)
		if _, ok := contract[name]; !ok {
			t.Errorf("%q has no contract entry", name)
		}
	}
	if len(names) != len(contract) {
		t.Errorf("%d commands but %d contract entries", len(names), len(contract))
	}
}

func TestEveryCommandFollowsTheConventions(t *testing.T) {
	for _, cmd := range leaves(testRoot()) {
		name := commandName(cmd)
		if strings.Count(name, " ") != 1 {
			t.Errorf("%q is not <namespace> <verb>", name)
		}
		if len(cmd.Aliases) > 0 || len(cmd.Parent().Aliases) > 0 {
			t.Errorf("%q has aliases", name)
		}
		if cmd.Short == "" || cmd.Example == "" || cmd.Args == nil {
			t.Errorf("%q lacks a summary, an example, or an argument rule", name)
		}
		if !slices.Contains([]string{effectRead, effectIdempotent}, cmd.Annotations[effectAnnotation]) {
			t.Errorf("%q has no effect", name)
		}
		if !strings.Contains(cmd.Example, "climago "+name) {
			t.Errorf("%q has an example for another command", name)
		}
	}
}

func TestEveryCommandReturnsItsContract(t *testing.T) {
	for name, tt := range contract {
		t.Run(name, func(t *testing.T) {
			contractFixture(t)
			data := runData(t, append(strings.Fields(name), tt.args...)...)
			if tt.isList {
				if got := sortedKeys(data); !slices.Equal(got, []string{"items", "total"}) {
					t.Fatalf("list fields = %v", got)
				}
				items, _ := data["items"].([]any)
				if len(items) == 0 || data["total"] != float64(len(items)) {
					t.Fatalf("items = %v, total = %v", data["items"], data["total"])
				}
				data = items[0].(map[string]any)
			}
			if got, want := sortedKeys(data), slices.Sorted(slices.Values(tt.fields)); !slices.Equal(got, want) {
				t.Errorf("fields = %v, want %v", got, want)
			}
		})
	}
}

func TestEveryCommandNamesWhatSetupIsMissing(t *testing.T) {
	for name, tt := range contract {
		t.Run(name, func(t *testing.T) {
			isolate(t)
			stubDaemon(t)
			args := append(strings.Fields(name), tt.args...)
			if tt.needs == "" {
				runData(t, args...)
				return
			}
			f, code := runError(t, args...)
			if f.Code != tt.needs || code != exitSetup || f.Retryable {
				t.Errorf("failure = %+v, code = %d", f, code)
			}
		})
	}
}

func TestEveryCommandRejectsUnknownFlags(t *testing.T) {
	for name, tt := range contract {
		t.Run(name, func(t *testing.T) {
			isolate(t)
			args := append(strings.Fields(name), tt.args...)
			if f, code := runError(t, append(slices.Clone(args), "--bogus")...); f.Code != codeUsage || code != exitUsage {
				t.Errorf("bad flag: failure = %+v, code = %d", f, code)
			}
			// Flags after the failing one are never parsed, so --json must still count.
			if f, _ := runError(t, append(strings.Fields(name), "--bogus")...); f.Code != codeUsage {
				t.Errorf("early bad flag: failure = %+v", f)
			}
		})
	}
}

func TestReadsNeverMutate(t *testing.T) {
	for _, cmd := range leaves(testRoot()) {
		if cmd.Annotations[effectAnnotation] != effectRead {
			continue
		}
		name := commandName(cmd)
		t.Run(name, func(t *testing.T) {
			contractFixture(t)
			dir, _ := os.Getwd()
			before := snapshotDir(t, dir)
			runData(t, append(strings.Fields(name), contract[name].args...)...)
			if after := snapshotDir(t, dir); !maps.Equal(before, after) {
				t.Errorf("files changed: before %v, after %v", sortedNames(before), sortedNames(after))
			}
		})
	}
}

func snapshotDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || e.Name() == "daemon.lock" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = string(data)
	}
	return files
}

func sortedNames(m map[string]string) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

func TestTextModeWritesConfirmationsUnlessQuiet(t *testing.T) {
	for name, tt := range contract {
		args := append(strings.Fields(name), tt.args...)
		t.Run(name, func(t *testing.T) {
			contractFixture(t)
			if stdout, stderr, code := runCLI(args...); code != 0 || strings.TrimSpace(stdout) == "" || stderr != "" {
				t.Errorf("text: code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
			}
			contractFixture(t)
			cmd, _, _ := testRoot().Find(strings.Fields(name))
			stdout, _, _ := runCLI(append(args, "--quiet")...)
			if isRead := cmd.Annotations[effectAnnotation] == effectRead; isRead != (stdout != "") {
				t.Errorf("quiet stdout = %q", stdout)
			}
		})
	}
}

func TestGroupsRequireAKnownCommand(t *testing.T) {
	isolate(t)
	for _, args := range [][]string{{}, {"room"}, {"rooms"}, {"room", "lst"}, {"help"}, {"daemon", "restart"}} {
		f, code := runError(t, args...)
		if f.Code != codeUsage || code != exitUsage || !strings.Contains(f.Message, "want ") {
			t.Errorf("%v: failure = %+v, code = %d", args, f, code)
		}
	}
	_, stderr, _ := runCLI("room", "lst")
	if !strings.Contains(stderr, "want list|get") || !strings.Contains(stderr, "Run 'climago room --help'") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestHelpAndVersionHonorJSON(t *testing.T) {
	isolate(t)
	if got := runData(t, "--version")["version"]; got != version {
		t.Errorf("version = %v", got)
	}
	root := runData(t, "--help")
	if groups, _ := root["commands"].([]any); len(groups) != 4 {
		t.Errorf("groups = %v", root["commands"])
	}
	get := runData(t, "room", "get", "--help")
	if get["effect"] != effectRead {
		t.Errorf("effect = %v", get["effect"])
	}
	flag := get["flags"].([]any)[0].(map[string]any)
	if flag["name"] != "max-age" || flag["type"] != "duration" || flag["default"] != "2h0m0s" {
		t.Errorf("max-age flag = %v", flag)
	}
	if stdout, _, code := runCLI("room", "--help"); code != 0 || !strings.Contains(stdout, "Usage:") {
		t.Errorf("text help = %q", stdout)
	}
	if stdout, _, _ := runCLI("--version"); stdout != "climago version "+version+"\n" {
		t.Errorf("text version = %q", stdout)
	}
	if f, _ := runError(t, "--json=false", "--json", "room", "get"); f.Code != codeUsage {
		t.Errorf("failure = %+v", f)
	}
	if !jsonRequested([]string{"--json=true"}) || jsonRequested([]string{"--json", "--json=false"}) || jsonRequested([]string{"--", "--json"}) {
		t.Error("jsonRequested does not follow the last --json before --")
	}
}
