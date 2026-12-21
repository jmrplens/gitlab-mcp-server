// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package envlimits

import (
	"log/slog"
	"os"
	"strconv"
)

// limits are the variables go.opentelemetry.io/auto/sdk reads as integers
// while it is initialized.
var limits = []string{
	"OTEL_SPAN_ATTRIBUTE_COUNT_LIMIT",
	"OTEL_ATTRIBUTE_COUNT_LIMIT",
	"OTEL_SPAN_ATTRIBUTE_VALUE_LENGTH_LIMIT",
	"OTEL_ATTRIBUTE_VALUE_LENGTH_LIMIT",
	"OTEL_SPAN_EVENT_COUNT_LIMIT",
	"OTEL_EVENT_ATTRIBUTE_COUNT_LIMIT",
	"OTEL_SPAN_LINK_COUNT_LIMIT",
	"OTEL_LINK_ATTRIBUTE_COUNT_LIMIT",
}

func init() { unsetUnreadable() }

// unsetUnreadable unsets every limit that is not an integer and names it. The
// limit in force is the one it would have had: each reader falls back to the
// next variable or to its default on a value it cannot read.
func unsetUnreadable() {
	for _, name := range limits {
		value := os.Getenv(name)
		if value == "" {
			continue
		}
		if _, err := strconv.Atoi(value); err != nil {
			_ = os.Unsetenv(name)
			slog.Warn("an OpenTelemetry limit is not an integer and is ignored; its value is not shown, since it may hold a credential", "variable", name)
		}
	}
}
