// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry"
)

// everyKind binds one field of each type a flag can hold to a row of the
// settings table whose flag has that type, with a preset that is not the
// zero value where the type allows one, beside a field without the tag.
type everyKind struct {
	boolean   bool          `flag:"stateless"`
	text      string        `flag:"http-addr"`
	integer   int           `flag:"max-http-clients"`
	integer64 int64         `flag:"max-request-body-bytes"`
	float     float64       `flag:"rate-limit-rps"`
	duration  time.Duration `flag:"session-timeout"`
	list      repeatedFlag  `flag:"gitlab-url"`
	tristate  plaintextHTTP `flag:"allow-plaintext-http"`
	notAFlag  string
}

// freshFlagSet returns a flag set that reports a parse error rather than
// exiting and writes nothing.
func freshFlagSet(t *testing.T) *flag.FlagSet {
	t.Helper()
	fs := flag.NewFlagSet(t.Name(), flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// bindPanic binds target on a fresh flag set and returns what bindFlags
// panicked with, or "" when it did not.
func bindPanic(t *testing.T, target any) (message string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			message, _ = r.(string)
			if message == "" {
				t.Fatalf("bindFlags panicked with %v, want a message", r)
			}
		}
	}()
	bindFlags(freshFlagSet(t), target)
	return ""
}

// TestBindFlags_EveryKind_RegistersItsFlagWithThePreset covers each type a
// flag can hold: the flag is registered with the flag package's type for it,
// the field's preset as its default and the row's help text, and parsing a
// value writes the field.
func TestBindFlags_EveryKind_RegistersItsFlagWithThePreset(t *testing.T) {
	target := everyKind{
		boolean:   true,
		text:      ":9090",
		integer:   7,
		integer64: 1 << 20,
		float:     2.5,
		duration:  90 * time.Second,
		list:      repeatedFlag{"https://gitlab.example.test"},
		notAFlag:  "kept",
	}
	fs := freshFlagSet(t)
	bindFlags(fs, &target)

	for _, tc := range []struct {
		flag, typ, def string
	}{
		{"stateless", "bool", "true"},
		{"http-addr", "string", ":9090"},
		{"max-http-clients", "int", "7"},
		{"max-request-body-bytes", "int64", "1048576"},
		{"rate-limit-rps", "float", "2.5"},
		{"session-timeout", "duration", "1m30s"},
		{"gitlab-url", "list", "https://gitlab.example.test"},
		{"allow-plaintext-http", "bool", "true"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			f := fs.Lookup(tc.flag)
			if f == nil {
				t.Fatalf("-%s is not registered", tc.flag)
			}
			if got := settingsFlagType(f.Value); got != tc.typ {
				t.Errorf("-%s is registered as %s, want %s", tc.flag, got, tc.typ)
			}
			if f.DefValue != tc.def {
				t.Errorf("-%s has the default %q, want the preset %q", tc.flag, f.DefValue, tc.def)
			}
			if f.Usage != config.FlagUsage(tc.flag) {
				t.Errorf("-%s has the usage %q, want its row's", tc.flag, f.Usage)
			}
		})
	}
	if count := countFlags(fs); count != 8 {
		t.Errorf("bindFlags registered %d flags, want 8: one per tagged field and none for the others", count)
	}

	args := []string{
		"-stateless=false", "-http-addr=:1", "-max-http-clients=3", "-max-request-body-bytes=5",
		"-rate-limit-rps=0.5", "-session-timeout=2m", "-gitlab-url=https://other.example.test", "-allow-plaintext-http=false",
	}
	if err := fs.Parse(args); err != nil {
		t.Fatalf("parsing %v: %v", args, err)
	}
	want := everyKind{
		text: ":1", integer: 3, integer64: 5, float: 0.5, duration: 2 * time.Minute,
		list: repeatedFlag{"https://gitlab.example.test", "https://other.example.test"}, tristate: plaintextHTTPRefused,
		notAFlag: "kept",
	}
	if target.boolean != want.boolean || target.text != want.text || target.integer != want.integer ||
		target.integer64 != want.integer64 || target.float != want.float || target.duration != want.duration ||
		!slices.Equal(target.list, want.list) || target.tristate != want.tristate || target.notAFlag != want.notAFlag {
		t.Errorf("after parsing, the fields are %+v, want %+v", target, want)
	}
}

// countFlags is the number of flags fs has registered.
func countFlags(fs *flag.FlagSet) int {
	n := 0
	fs.VisitAll(func(*flag.Flag) { n++ })
	return n
}

// TestBindFlags_FieldWithoutTag_IsNoFlag covers a struct whose only fields
// carry no tag: nothing is registered and nothing is written.
func TestBindFlags_FieldWithoutTag_IsNoFlag(t *testing.T) {
	target := struct {
		addr    string
		enabled bool
	}{addr: "kept"}
	fs := freshFlagSet(t)
	bindFlags(fs, &target)
	if count := countFlags(fs); count != 0 {
		t.Errorf("bindFlags registered %d flags for fields without the tag", count)
	}
	if target.addr != "kept" || target.enabled {
		t.Errorf("an untagged field was written: %+v", target)
	}
}

// TestBindFlags_ShortSpelling_IsBoundToTheSameField covers a row carrying a
// short spelling: -help registers -h beside it, both with the row's help
// text, and either one sets the field.
func TestBindFlags_ShortSpelling_IsBoundToTheSameField(t *testing.T) {
	for _, spelling := range []string{"-help", "-h"} {
		t.Run(spelling, func(t *testing.T) {
			var cli processFlags
			fs := freshFlagSet(t)
			bindFlags(fs, &cli)
			for _, name := range []string{"help", "h"} {
				t.Run(name, func(t *testing.T) {
					if f := fs.Lookup(name); f == nil || f.Usage != config.FlagUsage(name) {
						t.Errorf("-%s is %+v, want it registered with its row's help text", name, f)
					}
				})
			}
			if err := fs.Parse([]string{spelling}); err != nil {
				t.Fatalf("parsing %s: %v", spelling, err)
			}
			if !cli.help {
				t.Errorf("%s did not set the help field", spelling)
			}
		})
	}
}

// TestBindFlags_ProgrammingErrors_PanicNamingTheField covers every
// registration bindFlags refuses: each panics, naming what is wrong, rather
// than registering a flag no row describes or one the parse cannot fill.
func TestBindFlags_ProgrammingErrors_PanicNamingTheField(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target any
		want   []string
	}{
		{
			name: "a flag two fields are bound to",
			target: &struct {
				first  string `flag:"tier"`
				second string `flag:"tier"`
			}{},
			want: []string{"first", "second", "-tier"},
		},
		{
			name: "a flag no row describes",
			target: &struct {
				nowhere string `flag:"no-such-flag"`
			}{},
			want: []string{"nowhere", "-no-such-flag", "settings table"},
		},
		{
			name: "a row's short spelling",
			target: &struct {
				short bool `flag:"h"`
			}{},
			want: []string{"short", "-h", "tag the row's flag"},
		},
		{
			name: "a type no flag can hold",
			target: &struct {
				odd []int `flag:"tier"`
			}{},
			want: []string{"odd", "[]int", "no flag can hold"},
		},
		{
			name:   "a struct rather than a pointer to one",
			target: processFlags{},
			want:   []string{"main.processFlags", "not a pointer to a struct"},
		},
		{
			name:   "a pointer to something else",
			target: new(string),
			want:   []string{"*string", "not a pointer to a struct"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := bindPanic(t, tc.target)
			if message == "" {
				t.Fatal("bindFlags registered it without a word")
			}
			for _, part := range tc.want {
				if !strings.Contains(message, part) {
					t.Errorf("the panic %q does not name %q", message, part)
				}
			}
		})
	}
}

// TestBindFlags_UsageArguments_FillTheRowsVerbs covers the two flags whose
// help text names a value only the running platform or another package
// knows: the registered usage has the value in place of the verb.
func TestBindFlags_UsageArguments_FillTheRowsVerbs(t *testing.T) {
	fs := freshFlagSet(t)
	var cli processFlags
	hcfg := defaultHTTPConfig()
	bindFlags(fs, &cli)
	bindFlags(fs, &hcfg)
	for _, tc := range []struct{ flag, value string }{
		{"transport", os.DevNull},
		{"revalidate-interval", flagUsageArgs["revalidate-interval"][0].(string)},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			usage := fs.Lookup(tc.flag).Usage
			if !strings.Contains(usage, tc.value) || strings.Contains(usage, "%!") {
				t.Errorf("-%s has the usage %q, want it to name %q", tc.flag, usage, tc.value)
			}
		})
	}
}

// TestFlagUsageArgs_NameFlagsWhoseRowHasAVerb holds every entry of
// [flagUsageArgs] to a row whose help text has a verb to fill, so an entry
// left behind by a reworded row is a failure.
func TestFlagUsageArgs_NameFlagsWhoseRowHasAVerb(t *testing.T) {
	for name := range flagUsageArgs {
		t.Run(name, func(t *testing.T) {
			row, ok := config.SettingForFlag(name)
			if !ok || !strings.Contains(row.Usage, "%") {
				t.Errorf("flagUsageArgs fills -%s, whose row (found %v) has no verb in %q", name, ok, row.Usage)
			}
		})
	}
}

// TestRegisterTelemetryFlags_PointsTheReadersAtTheFlags covers the telemetry
// flags: each is registered with the default internal/telemetry declares, and
// the package-level pointer its reader takes is the parsed flag.
func TestRegisterTelemetryFlags_PointsTheReadersAtTheFlags(t *testing.T) {
	saved := []any{telemetryFlag, telemetryToolNameFlag, telemetryIdentityFlag, telemetryIdentityRotationFlag}
	t.Cleanup(func() {
		telemetryFlag = saved[0].(*bool)
		telemetryToolNameFlag = saved[1].(*string)
		telemetryIdentityFlag = saved[2].(*string)
		telemetryIdentityRotationFlag = saved[3].(*string)
	})
	fs := freshFlagSet(t)
	registerTelemetryFlags(fs)

	if got := fs.Lookup("telemetry-tool-name").DefValue; got != string(telemetry.ToolNameAuto) {
		t.Errorf("-telemetry-tool-name defaults to %q, want %q", got, telemetry.ToolNameAuto)
	}
	if got := fs.Lookup("telemetry-identity").DefValue; got != string(telemetry.DefaultIdentityPolicy) {
		t.Errorf("-telemetry-identity defaults to %q, want %q", got, telemetry.DefaultIdentityPolicy)
	}
	args := []string{"-telemetry", "-telemetry-tool-name=off", "-telemetry-identity=none", "-telemetry-identity-rotation=24h"}
	if err := fs.Parse(args); err != nil {
		t.Fatalf("parsing %v: %v", args, err)
	}
	if !*telemetryFlag || *telemetryToolNameFlag != "off" || *telemetryIdentityFlag != "none" || *telemetryIdentityRotationFlag != "24h" {
		t.Errorf("the readers' pointers hold %v, %q, %q, %q; want the parsed values",
			*telemetryFlag, *telemetryToolNameFlag, *telemetryIdentityFlag, *telemetryIdentityRotationFlag)
	}
}

// TestDefaultHTTPConfig_FlagsAreItsRegistrations covers the HTTP
// configuration's presets through the binder: binding them leaves every
// field as it was, so a run passing no flag serves the preset, which is what
// TestFlags_AreTheSettingsTable holds to the documented default.
func TestDefaultHTTPConfig_FlagsAreItsRegistrations(t *testing.T) {
	preset := defaultHTTPConfig()
	bound := defaultHTTPConfig()
	fs := freshFlagSet(t)
	bindFlags(fs, &bound)
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if diff := differingFields(preset, bound); len(diff) != 0 {
		t.Errorf("binding the flags moved the fields %v off their presets", diff)
	}
}
