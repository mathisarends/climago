package cmd

import (
	"errors"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const defaultMaxAge = 2 * time.Hour

type durationValue struct{ value time.Duration }

func (v *durationValue) String() string { return v.value.String() }

func (v *durationValue) Type() string { return "duration" }

func (v *durationValue) Set(value string) error {
	d, err := time.ParseDuration(value)
	// A sign would suggest a relative change, which no flag supports.
	if err != nil || d <= 0 || strings.HasPrefix(value, "+") {
		return errors.New("must be a positive duration such as 90s, 30m, or 2h")
	}
	v.value = d
	return nil
}

func durationFlag(cmd *cobra.Command, name string, defaultValue time.Duration, usage string) *durationValue {
	value := &durationValue{value: defaultValue}
	cmd.Flags().Var(value, name, usage)
	return value
}

func maxAgeFlag(cmd *cobra.Command) *durationValue {
	return durationFlag(cmd, "max-age", defaultMaxAge, "readings older than this are reported as stale")
}

type textValue struct{ value *string }

func (v *textValue) String() string {
	if v.value == nil {
		return ""
	}
	return *v.value
}

func (v *textValue) Type() string { return "string" }

func (v *textValue) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("must not be empty")
	}
	v.value = &value
	return nil
}

func textFlag(cmd *cobra.Command, name, usage string) *textValue {
	value := &textValue{}
	cmd.Flags().Var(value, name, usage)
	return value
}
