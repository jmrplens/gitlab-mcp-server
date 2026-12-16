// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

import (
	"fmt"
	"slices"
)

// The settings table is the one declaration of every setting an operator can
// give this server: its environment variable, its command-line flag, which
// transport reads each, the flag's type and default, the help text the flag is
// registered with, and the reference text the documentation site prints about
// it, in English and Spanish (issue 1108).
//
// # Who reads it
//
// cmd/server registers every flag with the help text the table gives it
// ([FlagUsage]): a flag the server parses into a field is bound to it by the
// field's struct tag, which names the row's flag, with the value the field
// is preset to as its default (issue 2043), and the environment-backed flags
// are built from the table ([SettingsInCLISection] with [CLIEnvBacked]). It
// derives the flags a stdio run reports as ignored from the rows of the HTTP
// mode tables ([CLISection.HTTPOnly]). A test there holds every registered
// flag, its type and its default to the row that describes it, in both
// directions; the row's FlagDefault is the text the reference prints and is
// never parsed into the value a flag starts at. cmd/gen_settings_reference
// writes the site's environment variable and command-line tables, both
// languages, from it, and the variable lists this package reads through,
// [prefixedNames] and [httpOnlyNames], into env_names_gen.go (issue 2043).
// They are generated as literals because the tenancy gate reads
// [prefixedNames] out of the source. make check-settings-reference fails when
// a page or the lists are not what the table generates, and
// TestSettingsTable_IsTheVariableListsGetenvReads holds the compiled lists to
// the table in the same package, where no gate is deferred.
//
// # Adding a setting
//
// Add its row to settingsTable in settings_table.go, at the place its
// environment table lists it, and its flag to [cliLayout] in the section of
// the command-line reference it belongs to, then run make
// gen-settings-reference, which puts a GITLAB_MCP_ variable on
// [prefixedNames] and, when only HTTP mode reads it, on [httpOnlyNames]. A
// flag cmd/server parses into a field also needs that field, tagged
// flag:"<name>" in the struct cmd/server/flag_bindings.go binds or in
// httpConfig, with its preset in the struct's constructor when the default is
// not the zero value. The tests name whatever else the setting still lacks: a
// list not regenerated, a flag registered without a row, a row whose Spanish
// text is missing.

// Text is a piece of the settings reference in the two languages the
// documentation site is written in. Both halves are Markdown as a table cell
// holds it: a pipe inside one is escaped.
type Text struct {
	// En is the English text.
	En string
	// Es is the Spanish text.
	Es string
}

// Transport names which transport reads a setting's environment variable.
type Transport int

const (
	// TransportNone marks a setting with no variable: a flag and nothing else.
	TransportNone Transport = iota
	// TransportBoth is a variable both transports read.
	TransportBoth
	// TransportStdio is a variable only a stdio server reads.
	TransportStdio
	// TransportHTTP is a variable only HTTP mode reads; a stdio start that
	// finds one set names it and ignores it ([HTTPOnlyEnvUses]).
	TransportHTTP
)

// EnvSection names the table of the environment variable reference a
// variable is listed in.
type EnvSection string

// The environment variable reference's tables, in page order.
const (
	EnvConnection      EnvSection = "connection"
	EnvSurface         EnvSection = "surface"
	EnvLocalFiles      EnvSection = "local-files"
	EnvTransportLimits EnvSection = "transport-limits"
	EnvHTTPListener    EnvSection = "http-listener"
	EnvHTTPPool        EnvSection = "http-pool"
	EnvHTTPAuth        EnvSection = "http-auth"
	EnvRateLimits      EnvSection = "rate-limits"
	EnvTelemetry       EnvSection = "telemetry"
)

// EnvSections returns the environment variable reference's tables in page
// order.
func EnvSections() []EnvSection {
	return []EnvSection{
		EnvConnection, EnvSurface, EnvLocalFiles, EnvTransportLimits,
		EnvHTTPListener, EnvHTTPPool, EnvHTTPAuth, EnvRateLimits, EnvTelemetry,
	}
}

// CLISection names the table of the command-line reference a flag is listed
// in. The first three are flags a stdio server reads; the rest are read in
// HTTP mode only.
type CLISection string

// The command-line reference's tables, in page order.
const (
	CLIGeneral      CLISection = "general"
	CLIEnvBacked    CLISection = "env-backed"
	CLITelemetry    CLISection = "telemetry"
	CLIHTTPListener CLISection = "http-listener"
	CLIHTTPGitLab   CLISection = "http-gitlab"
	CLIHTTPSurface  CLISection = "http-surface"
	CLIHTTPAuth     CLISection = "http-auth"
	CLIHTTPLimits   CLISection = "http-limits"
)

// HTTPOnly reports whether the flags of the section are read in HTTP mode
// only.
func (s CLISection) HTTPOnly() bool {
	switch s {
	case CLIGeneral, CLIEnvBacked, CLITelemetry:
		return false
	default:
		return true
	}
}

// Setting is one row of the settings table: a variable, a flag, or a variable
// and the flag that carries the same setting.
type Setting struct {
	// Variable is the environment variable, spelled in full
	// (GITLAB_MCP_TOOL_SURFACE, GITLAB_URL, AUTOPILOT); empty for a setting
	// only a flag carries.
	Variable string
	// Flag is the flag's name without its dashes; empty for a setting only
	// a variable carries.
	Flag string
	// ShortFlag is a second spelling of the flag registered beside it (h for
	// help), or empty.
	ShortFlag string
	// Transport is which transport reads Variable.
	Transport Transport
	// EnvSection is the environment reference table that lists Variable.
	EnvSection EnvSection
	// NoFlagOnPurpose marks a variable left without a flag deliberately,
	// because a value on a command line is readable by every user of the
	// machine (GITLAB_TOKEN, the telemetry identity key).
	NoFlagOnPurpose bool
	// OneShot marks a flag that runs a command and exits rather than
	// configuring a server (--help, --version, --shutdown, --probe,
	// --tool-search, --check); it has no HTTP mode equivalent.
	OneShot bool
	// FlagType is the flag's value type as the command-line reference prints
	// it: bool, string, int, int64, float, duration or list.
	FlagType string
	// FlagDefault is the flag's registered default as the reference prints
	// it, empty for the empty string; a duration is written the short way
	// (30m, not 30m0s).
	FlagDefault string
	// FlagWritesVariable marks a flag that writes Variable before anything
	// reads configuration, rather than being read in its place.
	FlagWritesVariable bool
	// Usage is the help text the flag is registered with. It may hold %s
	// verbs, filled by the arguments cmd/server passes [FlagUsage] where the
	// text names a value only the running platform knows.
	Usage string
	// Default is what an unset variable means, as the environment reference
	// prints it.
	Default Text
	// Accepts is what the variable accepts, as the environment reference
	// prints it.
	Accepts Text
	// Effect is what the variable does, as the environment reference prints
	// it.
	Effect Text
	// Description is what the flag does, as the command-line reference prints
	// it.
	Description Text
}

// CLIGroup is one table of the command-line reference: its section and the
// flags it lists, in order.
type CLIGroup struct {
	// Section is the table.
	Section CLISection
	// Flags are the flags it lists, by the name a [Setting] gives in Flag.
	Flags []string
}

// Equivalence is one row of the environment reference's HTTP mode
// equivalents: the variables and the flags that carry the same settings, and
// what is worth knowing about the pairing.
type Equivalence struct {
	// Variables are the variables of the row; empty for flags without one.
	Variables []string
	// Flags are the flags of the row, without their dashes; empty for
	// variables without one.
	Flags []string
	// Notes is the row's note, empty when the pairing needs none.
	Notes Text
}

// Settings returns a copy of the settings table, in the order the
// environment variable reference lists the variables.
func Settings() []Setting {
	return slices.Clone(settingsTable)
}

// SettingForFlag returns the row of the flag named name, without its dashes;
// a ShortFlag spelling finds its row too.
func SettingForFlag(name string) (Setting, bool) {
	for _, s := range settingsTable {
		if name != "" && (s.Flag == name || s.ShortFlag == name) {
			return s, true
		}
	}
	return Setting{}, false
}

// SettingForVariable returns the row of the variable named name, spelled in
// full.
func SettingForVariable(name string) (Setting, bool) {
	for _, s := range settingsTable {
		if name != "" && s.Variable == name {
			return s, true
		}
	}
	return Setting{}, false
}

// FlagUsage returns the help text the flag named name is registered with,
// with args filling the %s verbs of a text that names a value only the running
// platform knows. It panics on a flag the table has no row for: registering one
// is a programming error, and the panic names the row to add.
func FlagUsage(name string, args ...any) string {
	s, ok := SettingForFlag(name)
	if !ok {
		panic("config: no row of the settings table describes the flag -" + name + "; add one to settingsTable")
	}
	if len(args) == 0 {
		return s.Usage
	}
	return fmt.Sprintf(s.Usage, args...)
}

// CLILayout returns the command-line reference's tables in page order, each
// with the flags it lists.
func CLILayout() []CLIGroup {
	layout := make([]CLIGroup, len(cliLayout))
	for i, group := range cliLayout {
		layout[i] = CLIGroup{Section: group.Section, Flags: slices.Clone(group.Flags)}
	}
	return layout
}

// SettingsInCLISection returns the rows of the flags the command-line
// reference lists in section, in the order it lists them.
func SettingsInCLISection(section CLISection) []Setting {
	var rows []Setting
	for _, group := range cliLayout {
		if group.Section != section {
			continue
		}
		for _, name := range group.Flags {
			if s, ok := SettingForFlag(name); ok {
				rows = append(rows, s)
			}
		}
	}
	return rows
}

// CLISectionOf returns the command-line reference table that lists the flag
// named name, without its dashes.
func CLISectionOf(name string) (CLISection, bool) {
	for _, group := range cliLayout {
		if slices.Contains(group.Flags, name) {
			return group.Section, true
		}
	}
	return "", false
}

// HTTPEquivalences returns the rows of the environment reference's HTTP mode
// equivalents, in page order.
func HTTPEquivalences() []Equivalence {
	rows := make([]Equivalence, len(httpEquivalences))
	for i, row := range httpEquivalences {
		rows[i] = Equivalence{
			Variables: slices.Clone(row.Variables),
			Flags:     slices.Clone(row.Flags),
			Notes:     row.Notes,
		}
	}
	return rows
}
