package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestNewWithWriterUsesJSONAndConfiguredLevel(t *testing.T) {
	var output bytes.Buffer

	logger := NewWithWriter(&output, slog.LevelInfo)

	logger.Debug("debug message")
	logger.Info("application ready")

	logOutput := output.String()

	if strings.Contains(logOutput, "debug message") {
		t.Fatal("debug message should not be logged at info level")
	}

	var record map[string]any
	if err := json.Unmarshal([]byte(logOutput), &record); err != nil {
		t.Fatalf("logger output is not valid JSON: %v", err)
	}

	if record["msg"] != "application ready" {
		t.Errorf("message = %v, want %q", record["msg"], "application ready")
	}

	if record["level"] != "INFO" {
		t.Errorf("level = %v, want INFO", record["level"])
	}
}

func TestNewWithWriterRedactsSensitiveAttributes(t *testing.T) {
	var output bytes.Buffer

	logger := NewWithWriter(&output, slog.LevelInfo)

	logger.Info(
		"request received",
		"password", "database-password",
		"endpoint_token", "endpoint-secret",
		"Authorization", "Bearer authorization-secret",
		"headers", map[string]string{
			"Authorization": "Bearer header-secret",
		},
		"raw_body", "sensitive-request-body",
	)

	logOutput := output.String()

	sensitiveValues := []string{
		"database-password",
		"endpoint-secret",
		"authorization-secret",
		"header-secret",
		"sensitive-request-body",
	}

	for _, value := range sensitiveValues {
		if strings.Contains(logOutput, value) {
			t.Errorf("sensitive value %q found in logger output", value)
		}
	}

	if !strings.Contains(logOutput, redactedValue) {
		t.Error("expected redacted values in logger output")
	}
}

func TestNewWithWriterFiltersRecordsByLevel(t *testing.T) {
	tests := []struct {
		name  string
		level slog.Level
		want  string
	}{
		{
			name:  "debug",
			level: slog.LevelDebug,
			want:  "debug message,info message,warn message,error message",
		},
		{
			name:  "info",
			level: slog.LevelInfo,
			want:  "info message,warn message,error message",
		},
		{
			name:  "warn",
			level: slog.LevelWarn,
			want:  "warn message,error message",
		},
		{
			name:  "error",
			level: slog.LevelError,
			want:  "error message",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer

			logger := NewWithWriter(&output, tt.level)
			logger.Debug("debug message")
			logger.Info("info message")
			logger.Warn("warn message")
			logger.Error("error message")

			var messages []string
			for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
				var record map[string]any
				if err := json.Unmarshal([]byte(line), &record); err != nil {
					t.Fatalf("logger output is not valid JSON: %v", err)
				}
				message, ok := record["msg"].(string)
				if !ok {
					t.Fatalf("record msg has unexpected type: %T", record["msg"])
				}
				messages = append(messages, message)
			}

			if got := strings.Join(messages, ","); got != tt.want {
				t.Errorf("logged messages = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewWithWriterRedactsSensitiveGroups(t *testing.T) {
	var output bytes.Buffer

	logger := NewWithWriter(&output, slog.LevelInfo)
	logger.Info(
		"request received",
		slog.Group("headers", slog.String("X-Custom-Header", "group-header-secret")),
	)
	logger.WithGroup("headers").Info("request received", "X-Other-Header", "with-group-secret")

	logOutput := output.String()

	for _, value := range []string{"group-header-secret", "with-group-secret"} {
		if strings.Contains(logOutput, value) {
			t.Errorf("sensitive value %q found in logger output", value)
		}
	}
	if strings.Count(logOutput, redactedValue) < 2 {
		t.Errorf("expected both grouped sensitive values to be redacted, output = %s", logOutput)
	}
}

func TestNewWithWriterRedactsSignatureAndCredentialAttributes(t *testing.T) {
	var output bytes.Buffer

	logger := NewWithWriter(&output, slog.LevelInfo)
	logger.Info(
		"webhook received",
		"signature", "signature-secret",
		"webhook_signature", "webhook-signature-secret",
		"credential", "credential-secret",
	)

	logOutput := output.String()

	for _, value := range []string{"signature-secret", "webhook-signature-secret", "credential-secret"} {
		if strings.Contains(logOutput, value) {
			t.Errorf("sensitive value %q found in logger output", value)
		}
	}
	if !strings.Contains(logOutput, redactedValue) {
		t.Error("expected redacted values in logger output")
	}
}
