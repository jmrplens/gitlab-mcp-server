// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"os"
	"reflect"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/serverpool"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry"
)

// flagTag is the struct tag that binds a field to the flag of a row of the
// settings table, by the name the row gives in Flag (issue 2043).
//
// # What a binding is
//
// A tagged field is the flag's destination, and everything else about the
// registration follows from it or from the row. The flag's type is the
// field's Go type, so a flag cannot be registered as one type and read as
// another. Its default is the value the field already holds when
// [bindFlags] runs, which the struct's constructor presets
// ([defaultHTTPConfig], [defaultTelemetryFlags]): a default that comes from
// the tenant policy register (ADR-0023) stays a constant of internal/config
// or internal/tenancy read here, never a string of the settings table parsed
// back into a number, and a default only this package or internal/telemetry
// knows stays where it is known. Its help text is the row's ([config.FlagUsage]).
// The row's FlagType and FlagDefault are what the command-line reference
// prints, and TestFlags_AreTheSettingsTable holds every registration to them,
// so the two can disagree only in a test that fails.
//
// Adding a flag is therefore its row in the settings table and a tagged field
// with its preset, when the preset is not the zero value. A field without the
// tag is not a flag ([httpConfig.setFlags] is the parsed record of which flags
// were passed, for one), and a row whose ShortFlag is set registers that
// spelling beside the flag, bound to the same field.
const flagTag = "flag"

// flagUsageArgs are the values the help text of a flag names that only the
// running platform or another package knows, filling the %s verbs of the
// row's Usage.
var flagUsageArgs = map[string][]any{
	"revalidate-interval": {serverpool.DefaultMaxCredentialAge.String()},
	"transport":           {os.DevNull},
}

// processFlags are the flags main reads itself rather than handing to a
// server: the commands that run and exit, the dotenv file to load and the
// transport to serve.
type processFlags struct {
	help       bool   `flag:"help"`
	version    bool   `flag:"version"`
	shutdown   bool   `flag:"shutdown"`
	probe      bool   `flag:"probe"`
	check      bool   `flag:"check"`
	envFile    string `flag:"env-file"`
	toolSearch string `flag:"tool-search"`
	http       bool   `flag:"http"`
	transport  string `flag:"transport"`
}

// telemetryFlags are the telemetry flags both transports read. Their readers
// take the four package-level pointers [registerTelemetryFlags] points into
// this struct, so that a pointer left nil says the flags were never
// registered, which is what a test of a reader starts from.
type telemetryFlags struct {
	enabled          bool   `flag:"telemetry"`
	toolName         string `flag:"telemetry-tool-name"`
	identity         string `flag:"telemetry-identity"`
	identityRotation string `flag:"telemetry-identity-rotation"`
}

// defaultTelemetryFlags returns the telemetry flags at their defaults, which
// internal/telemetry declares.
func defaultTelemetryFlags() telemetryFlags {
	return telemetryFlags{
		toolName: string(telemetry.ToolNameAuto),
		identity: string(telemetry.DefaultIdentityPolicy),
	}
}

// registerTelemetryFlags binds the telemetry flags on fs and points the
// readers' package-level pointers at them.
func registerTelemetryFlags(fs *flag.FlagSet) {
	flags := defaultTelemetryFlags()
	bindFlags(fs, &flags)
	telemetryFlag = &flags.enabled
	telemetryToolNameFlag = &flags.toolName
	telemetryIdentityFlag = &flags.identity
	telemetryIdentityRotationFlag = &flags.identityRotation
}

// bindFlags registers on fs a flag for every field of the struct target
// points to that carries [flagTag], in field order. It panics, naming the
// field and the flag, on a target that is not a pointer to a struct, a tag
// that names no row of the settings table or names a row's short spelling, a
// flag two fields are bound to, and a field of a type no flag can hold:
// each is a programming error the first test that registers the flags finds,
// as [config.FlagUsage] treats a flag without a row.
func bindFlags(fs *flag.FlagSet, target any) {
	v := reflect.ValueOf(target)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		panic(fmt.Sprintf("bindFlags: %T is not a pointer to a struct", target))
	}
	s := v.Elem()
	bound := map[string]string{}
	for i := range s.NumField() {
		field := s.Type().Field(i)
		name, tagged := field.Tag.Lookup(flagTag)
		if !tagged {
			continue
		}
		if other, twice := bound[name]; twice {
			panic(fmt.Sprintf("bindFlags: %s.%s and %s.%s are both bound to -%s", s.Type().Name(), other, s.Type().Name(), field.Name, name))
		}
		bound[name] = field.Name
		row, ok := config.SettingForFlag(name)
		if !ok || row.Flag != name {
			panic(fmt.Sprintf("bindFlags: %s.%s is bound to -%s, which is not the flag of any row of the settings table; tag the row's flag, and add the row when there is none",
				s.Type().Name(), field.Name, name))
		}
		// The fields are unexported, so reflection reads them but cannot hand
		// out a pointer to one through Interface; NewAt rebuilds the pointer
		// from the field's address, which is what the flag package writes.
		destination := reflect.NewAt(field.Type, s.Field(i).Addr().UnsafePointer()).Interface()
		usage := config.FlagUsage(name, flagUsageArgs[name]...)
		for _, spelling := range []string{row.Flag, row.ShortFlag} {
			if spelling == "" {
				continue
			}
			if !bindFlag(fs, spelling, destination, usage) {
				panic(fmt.Sprintf("bindFlags: %s.%s is a %s, which no flag can hold", s.Type().Name(), field.Name, field.Type))
			}
		}
	}
}

// bindFlag registers the flag name on fs, writing destination, with the value
// destination already holds as its default, and reports whether destination
// is a type a flag can hold. A [flag.Value] is checked first, since a custom
// value ([repeatedFlag], [plaintextHTTP]) can have a builtin kind beneath it.
func bindFlag(fs *flag.FlagSet, name string, destination any, usage string) bool {
	switch p := destination.(type) {
	case flag.Value:
		fs.Var(p, name, usage)
	case *bool:
		fs.BoolVar(p, name, *p, usage)
	case *string:
		fs.StringVar(p, name, *p, usage)
	case *int:
		fs.IntVar(p, name, *p, usage)
	case *int64:
		fs.Int64Var(p, name, *p, usage)
	case *float64:
		fs.Float64Var(p, name, *p, usage)
	case *time.Duration:
		fs.DurationVar(p, name, *p, usage)
	default:
		return false
	}
	return true
}
