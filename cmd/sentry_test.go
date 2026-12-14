package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReportCommandErrorSendsSanitizedEventToConfiguredDSN(t *testing.T) {
	var envelope string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err == nil {
			envelope = string(body)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	t.Setenv("SENTRY_DSN", "http://public@"+strings.TrimPrefix(server.URL, "http://")+"/1")

	reportCommandError("bin install", wrapErrorWithCode(io.ErrUnexpectedEOF, 4), 4)

	if !strings.Contains(envelope, "\"command\":\"bin install\"") || !strings.Contains(envelope, "\"exit_code\":\"4\"") {
		t.Fatalf("Sentry envelope missing safe command metadata: %s", envelope)
	}
	if !strings.Contains(envelope, "\"error_type\":\"*errors.errorString\"") {
		t.Fatalf("Sentry envelope missing error type: %s", envelope)
	}
	if strings.Contains(envelope, "unexpected EOF") {
		t.Fatalf("Sentry envelope contains raw error text: %s", envelope)
	}
}

func TestReportCommandErrorIgnoresInvalidDSN(t *testing.T) {
	t.Setenv("SENTRY_DSN", "not-a-dsn")
	reportCommandError("bin install", io.ErrUnexpectedEOF, 1)
}
