// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package envlimits

import (
	"bytes"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// TestUnsetUnreadable_EachLimit_IsNamedAndItsValueIsNot verifies that a limit
// holding something else is gone from the environment, named in the log and
// not quoted there, and that one holding an integer stays and says nothing.
func TestUnsetUnreadable_EachLimit_IsNamedAndItsValueIsNot(t *testing.T) {
	for _, name := range limits {
		for _, tt := range []struct {
			name, value string
			kept        bool
		}{
			{"a token", "glpat-FAKEfakeFAKEfake0001", false},
			{"an integer", "128", true},
			{"a negative integer", "-1", true},
			{"nothing", "", true},
		} {
			t.Run(name+" with "+tt.name, func(t *testing.T) {
				var logged bytes.Buffer
				previous := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
				t.Cleanup(func() { slog.SetDefault(previous) })
				t.Setenv(name, tt.value)

				unsetUnreadable()

				if got, set := os.LookupEnv(name); set != tt.kept || got != map[bool]string{true: tt.value}[tt.kept] {
					t.Errorf("after the call the variable is %q (set %t), want it kept: %t", got, set, tt.kept)
				}
				out := logged.String()
				if strings.Contains(out, name) == tt.kept {
					t.Errorf("log = %q, want the variable named exactly when it is dropped", out)
				}
				if strings.Contains(out, "fake0001") {
					t.Errorf("the value was printed: %s", out)
				}
			})
		}
	}
}
