package logging

import (
	"io"
	"log/slog"
	"os"
	"strings"
)

const redactedValue = "[REDACTED]"

func New(level slog.Level) *slog.Logger {
	return NewWithWriter(os.Stdout, level)
}

func NewWithWriter(output io.Writer, level slog.Level) *slog.Logger {
	handler := slog.NewJSONHandler(output, &slog.HandlerOptions{
		AddSource:   true,
		Level:       level,
		ReplaceAttr: redactSensitiveAttributes,
	})

	return slog.New(handler)
}

func redactSensitiveAttributes(groups []string, attr slog.Attr) slog.Attr {
	for _, group := range groups {
		if isSensitiveKey(normalizeKey(group)) {
			return slog.String(attr.Key, redactedValue)
		}
	}

	if isSensitiveKey(normalizeKey(attr.Key)) {
		return slog.String(attr.Key, redactedValue)
	}

	return attr
}

func normalizeKey(key string) string {
	replacer := strings.NewReplacer("_", "", "-", "")
	return strings.ToLower(replacer.Replace(key))
}

func isSensitiveKey(key string) bool {
	switch key {
	case "headers",
		"header",
		"body",
		"rawbody",
		"payload",
		"query",
		"querystring",
		"dsn",
		"databaseurl",
		"connectionstring":
		return true
	}

	for _, marker := range []string{
		"password",
		"passwd",
		"token",
		"secret",
		"authorization",
		"cookie",
		"apikey",
		"privatekey",
		"signature",
		"credential",
	} {
		if strings.Contains(key, marker) {
			return true
		}
	}

	return false
}
