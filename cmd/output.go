package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

type envelope struct {
	OK   bool `json:"ok"`
	Data any  `json:"data"`
}

func jsonEnabled(cmd *cobra.Command) bool {
	enabled, _ := cmd.Root().PersistentFlags().GetBool("json")
	return enabled
}

func mustJSON(value any) []byte {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		panic(err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

func writeEnvelope(cmd *cobra.Command, data any) error {
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\n", mustJSON(envelope{OK: true, Data: data}))
	return err
}

// writeRead reports the result of a read command.
func writeRead(cmd *cobra.Command, data any, text string) error {
	if jsonEnabled(cmd) {
		return writeEnvelope(cmd, data)
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), text)
	return err
}

// writeChange reports the outcome of a command that changes state.
func writeChange(cmd *cobra.Command, data any, message string) error {
	if quiet, _ := cmd.Root().PersistentFlags().GetBool("quiet"); quiet && !jsonEnabled(cmd) {
		return nil
	}
	return writeRead(cmd, data, message)
}

// list is the data of every command that returns several things.
type list[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

func writeList[T any](cmd *cobra.Command, items []T, line func(T) string) error {
	if items == nil {
		items = []T{}
	}
	if jsonEnabled(cmd) {
		return writeEnvelope(cmd, list[T]{Items: items, Total: len(items)})
	}
	for _, item := range items {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), line(item)); err != nil {
			return err
		}
	}
	if len(items) == 0 {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "No results.")
	}
	return nil
}
