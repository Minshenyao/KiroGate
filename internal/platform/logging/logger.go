package logging

import (
	"os"
	"strings"

	clog "github.com/charmbracelet/log"
)

var Logger = newLogger()

func newLogger() *clog.Logger {
	level := clog.InfoLevel
	if raw := strings.TrimSpace(os.Getenv("LOG_LEVEL")); raw != "" {
		if parsed, err := clog.ParseLevel(raw); err == nil {
			level = parsed
		}
	}

	return clog.NewWithOptions(os.Stderr, clog.Options{
		Prefix:          "kiro-go",
		Level:           level,
		ReportTimestamp: true,
		TimeFormat:      "15:04:05",
		ReportCaller:    true,
		CallerOffset:    1,
	})
}
