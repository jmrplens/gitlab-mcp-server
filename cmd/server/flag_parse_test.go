// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// flag_parse_test.go verifies that a command line that does not parse is
// reported by its flags and never by what was written in them.

package main

import (
	"errors"
	"flag"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestParseCommandLine_ReportsWithoutQuoting verifies what is said of each way
// a command line fails to parse, and that no part of what was typed is in it.
func TestParseCommandLine_ReportsWithoutQuoting(t *testing.T) {
	t.Parallel()
	const pasted = "glpat-FAKEfakeFAKEfake0001"
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"a number", []string{"-count=" + pasted}, "invalid value for --count"},
		{"a number too long", []string{"-count=99999999999999999999"}, "value out of range"},
		{"a duration", []string{"-wait", pasted}, "invalid value for --wait"},
		{"a boolean", []string{"-on=" + pasted}, "invalid value for --on"},
		{"a value of this program's own", []string{"-plain=" + pasted}, "invalid syntax"},
		{"a flag at the end with no value", []string{"-on", "-wait"}, "--wait needs a value"},
		{"a flag that is not one", []string{"-on", "-" + pasted}, "argument 2 is not a flag"},
		{"a flag that is not one, with a value", []string{"--tokn=" + pasted}, "argument 1 is not a flag"},
		{"dashes and nothing else", []string{"---" + pasted}, "argument 1 is not a flag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			set := flag.NewFlagSet("test", flag.PanicOnError)
			var said strings.Builder
			set.SetOutput(&said)
			set.Int("count", 0, "")
			set.Duration("wait", time.Second, "")
			set.Bool("on", false, "")
			var plain plaintextHTTP
			set.Var(&plain, "plain", "")

			err := parseCommandLine(set, tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("parseCommandLine() = %v, want it to say %q", err, tc.want)
			}
			if strings.Contains(err.Error()+said.String(), "ake0001") {
				t.Errorf("the value was printed: %v %s", err, said.String())
			}
		})
	}
}

// TestParseCommandLine_LeavesTheFlagSetAsItWas verifies that a command line
// that parses sets what it names and nothing else is changed: the values
// behind the flags, how a later parse fails and where it writes.
func TestParseCommandLine_LeavesTheFlagSetAsItWas(t *testing.T) {
	t.Parallel()
	set := flag.NewFlagSet("test", flag.PanicOnError)
	var said strings.Builder
	set.SetOutput(&said)
	on := set.Bool("on", false, "")
	before := set.Lookup("on").Value

	if err := parseCommandLine(set, []string{"-on", "rest"}); err != nil {
		t.Fatalf("parseCommandLine() = %v", err)
	}
	if !*on || !slices.Equal(set.Args(), []string{"rest"}) {
		t.Errorf("on = %v, args = %q, want the flag set and the rest kept", *on, set.Args())
	}
	if set.Lookup("on").Value != before || set.ErrorHandling() != flag.PanicOnError || set.Output() != &said {
		t.Error("the flag set is not as it was before it was parsed")
	}
}

// TestFlagCause_KeepsTheFlagPackagesOwnReasons verifies that the two reasons
// the flag package words itself are kept, and that any other error goes
// through config.CauseOf.
func TestFlagCause_KeepsTheFlagPackagesOwnReasons(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, text, want string }{
		{"not parsed", "parse error", "parse error"},
		{"out of range", "value out of range", "value out of range"},
		{"anything else", "bad value secret", "the error is not shown, since it may quote the value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := flagCause(errors.New(tc.text)).Error(); got != tc.want {
				t.Errorf("flagCause() = %q, want %q", got, tc.want)
			}
		})
	}
}
