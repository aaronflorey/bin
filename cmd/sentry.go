package cmd

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/getsentry/sentry-go"
)

func reportCommandError(command string, err error, exitCode int) {
	dsn := os.Getenv("SENTRY_DSN")
	if dsn == "" || err == nil {
		return
	}
	client, initErr := sentry.NewClient(sentry.ClientOptions{
		Dsn:        dsn,
		ServerName: "bin",
		BeforeSend: func(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			event.User = sentry.User{}
			event.Request = nil
			event.Contexts = nil
			event.Extra = nil
			event.Breadcrumbs = nil
			event.Exception = nil
			event.Release = ""
			event.Environment = ""
			return event
		},
	})
	if initErr != nil {
		return
	}
	defer client.Flush(2 * time.Second)

	cause := err
	var commandErr *exitError
	if errors.As(err, &commandErr) {
		cause = commandErr.err
	}
	typeName := fmt.Sprintf("%T", cause)
	event := sentry.NewEvent()
	event.Message = "bin command failed"
	event.Level = sentry.LevelError
	event.Tags = map[string]string{
		"command":    command,
		"error_type": typeName,
		"exit_code":  strconv.Itoa(exitCode),
	}
	client.CaptureEvent(event, nil, sentry.NewScope())
}
