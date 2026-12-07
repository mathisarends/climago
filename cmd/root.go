package cmd

import (
	"context"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mathisarends/climago/internal/config"
	"github.com/spf13/cobra"
)

// version is set at build time via -ldflags "-X ...cmd.version=...".
var version = "dev"

const effectAnnotation = "climago_effect"

// Effects tell callers whether repeating a command is safe.
const (
	effectRead       = "read"
	effectIdempotent = "idempotent"
)

// now is a var so tests can pin the clock that ages are measured against.
var now = time.Now

func Execute() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	if code != 0 {
		os.Exit(code)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	started := false
	root := newRootCmd(&started)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return 0
	}
	asJSON := jsonEnabled(cmd) || (!started && jsonRequested(args))
	return reportError(stderr, describeFailure(err, started), asJSON, cmd.CommandPath())
}

// jsonRequested finds --json when parsing stopped at an earlier bad flag.
func jsonRequested(args []string) bool {
	enabled := false
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--json" {
			enabled = true
		} else if raw, ok := strings.CutPrefix(arg, "--json="); ok {
			if value, err := strconv.ParseBool(raw); err == nil {
				enabled = value
			}
		}
	}
	return enabled
}

// newRootCmd sets started once flags and arguments are valid, so any earlier
// error is known to be a usage error.
func newRootCmd(started *bool) *cobra.Command {
	root := group("climago", "Temperature and humidity per room from Zigbee2MQTT sensors",
		newRoomCmd(), newSensorCmd(), newDaemonCmd(), newBrokerCmd())
	root.Long = `Temperature and humidity per room from Zigbee sensors behind Zigbee2MQTT.

A background daemon keeps a connection to the MQTT broker open and records
every reading, so that reads answer instantly from its state file instead of
waiting for battery-powered sensors to report again.

Every command accepts --json. For the complete command contract, run
climago --help --json.`
	root.Example = `  climago broker setup --url mqtt://192.168.1.10:1883
  climago daemon start
  climago room list
  climago room get Bedroom --json`
	root.Version = version
	root.SilenceUsage = true
	root.SilenceErrors = true
	root.CompletionOptions.HiddenDefaultCmd = true
	root.SetHelpCommand(&cobra.Command{Use: "no-help", Hidden: true, Args: cobra.ArbitraryArgs, RunE: func(*cobra.Command, []string) error {
		return usageErrorf("use --help on a command instead")
	}})
	root.PersistentFlags().Bool("json", false, "write one JSON document (errors go to stderr as JSON too)")
	root.PersistentFlags().Bool("quiet", false, "suppress confirmations of state-changing commands in text mode")
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if err := cmd.ValidateRequiredFlags(); err != nil {
			return err
		}
		*started = true
		config.LoadDotEnv()
		return nil
	}

	textHelp := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if jsonEnabled(cmd) {
			_ = writeEnvelope(cmd, describeCommand(cmd))
			return
		}
		textHelp(cmd, args)
	})
	cobra.AddTemplateFunc("climagoVersion", func(cmd *cobra.Command) string {
		if jsonEnabled(cmd) {
			return string(mustJSON(envelope{OK: true, Data: map[string]string{"version": cmd.Version}}))
		}
		return "climago version " + cmd.Version
	})
	root.SetVersionTemplate("{{climagoVersion .}}\n")
	return root
}

// group builds a parent command that rejects missing and unknown subcommands
// with a usage error instead of printing help with exit status 0.
func group(name, short string, subcommands ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use:   name,
		Short: short,
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			names := make([]string, len(subcommands))
			for i, sub := range subcommands {
				names[i] = sub.Name()
			}
			want := strings.Join(names, "|")
			if len(args) == 0 {
				return usageErrorf("missing command for %q (want %s)", cmd.CommandPath(), want)
			}
			return usageErrorf("unknown command %q for %q (want %s)", args[0], cmd.CommandPath(), want)
		},
	}
	cmd.AddCommand(subcommands...)
	return cmd
}

func leaf(effect string, cmd *cobra.Command) *cobra.Command {
	cmd.Annotations = map[string]string{effectAnnotation: effect}
	return cmd
}
