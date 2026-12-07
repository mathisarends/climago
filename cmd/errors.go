package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/mathisarends/climago/internal/broker"
	"github.com/mathisarends/climago/internal/config"
	"github.com/mathisarends/climago/internal/state"
)

const (
	exitFailure = 1
	exitUsage   = 2
	exitSetup   = 3
	exitNetwork = 4
)

const (
	codeUsage          = "usage"
	codeNotConfigured  = "not_configured"
	codeUnauthorized   = "unauthorized"
	codeNoData         = "no_data"
	codeNetwork        = "network"
	codeNotFound       = "not_found"
	codeAlreadyRunning = "already_running"
	codeDaemonFailed   = "daemon_failed"
	codeInternal       = "internal"
)

var exitCodes = map[string]int{
	codeUsage:         exitUsage,
	codeNotConfigured: exitSetup,
	codeUnauthorized:  exitSetup,
	codeNoData:        exitSetup,
	codeNetwork:       exitNetwork,
}

type codedError struct {
	code  string
	msg   string
	cause error
}

func (e *codedError) Error() string { return e.msg }

func (e *codedError) Unwrap() error { return e.cause }

func failf(code, format string, args ...any) error {
	return &codedError{code: code, msg: fmt.Sprintf(format, args...)}
}

func usageErrorf(format string, args ...any) error {
	return failf(codeUsage, format, args...)
}

type failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Retryable means repeating the exact same call may succeed.
	Retryable bool `json:"retryable"`
}

func describeFailure(err error, started bool) failure {
	code := errorCode(err, started)
	return failure{Code: code, Message: err.Error(), Retryable: code == codeNetwork}
}

func errorCode(err error, started bool) string {
	var coded *codedError
	var brokerErr *broker.Error
	switch {
	case errors.As(err, &coded):
		return coded.code
	case !started:
		return codeUsage
	case errors.Is(err, config.ErrNotConfigured):
		return codeNotConfigured
	case errors.Is(err, state.ErrNoState):
		return codeNoData
	case errors.Is(err, state.ErrAlreadyRunning):
		return codeAlreadyRunning
	case errors.As(err, &brokerErr) && brokerErr.Unauthorized:
		return codeUnauthorized
	case errors.As(err, &brokerErr), errors.Is(err, context.DeadlineExceeded):
		return codeNetwork
	}
	return codeInternal
}

func reportError(w io.Writer, f failure, asJSON bool, commandPath string) int {
	code, ok := exitCodes[f.Code]
	if !ok {
		code = exitFailure
	}
	if asJSON {
		_, _ = fmt.Fprintf(w, "%s\n", mustJSON(struct {
			OK    bool    `json:"ok"`
			Error failure `json:"error"`
		}{false, f}))
		return code
	}
	_, _ = fmt.Fprintln(w, "error:", f.Message)
	if f.Code == codeUsage {
		_, _ = fmt.Fprintf(w, "Run '%s --help' for usage.\n", commandPath)
	}
	return code
}
