// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// TestHTTPOnlyFlags_AreTheFlagsBoundToHTTPConfig holds [httpOnlyFlags] to the
// flags this package registers into [httpConfig], in both directions.
//
// The table is what decides whether a stdio run says anything about a flag,
// and the defect it closes is a flag accepted and ignored in silence. A flag
// added to the HTTP configuration and not to the table would be exactly that
// defect again, and nothing else would notice: the flag parses, HTTP mode
// reads it, and the stdio run that ignores it passes every test. So the set is
// read from the flag tags of [httpConfig], which are the registrations
// ([bindFlags]), rather than kept as a second list here. The table's keys come
// from the settings table, so this is what holds the two declarations of an
// HTTP-only flag, its row's section and its field's tag, to each other. The
// other direction matters too: an entry for a flag that no longer lands in the
// HTTP configuration would warn a stdio user about a flag stdio now reads.
func TestHTTPOnlyFlags_AreTheFlagsBoundToHTTPConfig(t *testing.T) {
	bound := slices.Sorted(maps.Keys(flagFieldsBoundToHTTPConfig(t)))
	// A floor rather than a count: the read has to have found the
	// registrations at all, or the comparison below proves nothing.
	if len(bound) < 40 {
		t.Fatalf("found %d flags bound into httpConfig; the tag read is not seeing the fields bindFlags registers: %v", len(bound), bound)
	}

	t.Run("every bound flag is in the table", func(t *testing.T) {
		for _, name := range bound {
			if _, listed := httpOnlyFlags[name]; !listed {
				t.Errorf("-%s is registered into httpConfig, which a stdio run never reads, but httpOnlyFlags does not name it, so a stdio run ignores it in silence", name)
			}
		}
	})
	t.Run("every table entry is a bound flag", func(t *testing.T) {
		for _, name := range slices.Sorted(maps.Keys(httpOnlyFlags)) {
			if !slices.Contains(bound, name) {
				t.Errorf("httpOnlyFlags names -%s, which is not registered into httpConfig, so a stdio run would call a flag it reads ignored", name)
			}
		}
	})
}

// flagFieldsBoundToHTTPConfig returns the field of [httpConfig] each flag
// writes, keyed by the flag's name: every field carrying [flagTag], which is
// what [bindFlags] registers a flag for, with the flag's short spelling
// beside it when its row has one.
func flagFieldsBoundToHTTPConfig(t *testing.T) map[string]string {
	t.Helper()
	fields := map[string]string{}
	for field := range reflect.TypeFor[httpConfig]().Fields() {
		name, tagged := field.Tag.Lookup(flagTag)
		if !tagged {
			continue
		}
		fields[name] = field.Name
		if row, ok := config.SettingForFlag(name); ok && row.ShortFlag != "" {
			fields[row.ShortFlag] = field.Name
		}
	}
	return fields
}

// TestHTTPOnlyFlags_BoundFlags_AreTheRegisteredOnes holds the tag read above
// to what [bindFlags] registers from the same struct, so the comparisons that
// rely on it compare against the registrations and not a reading of them.
func TestHTTPOnlyFlags_BoundFlags_AreTheRegisteredOnes(t *testing.T) {
	fs := flag.NewFlagSet(t.Name(), flag.ContinueOnError)
	hcfg := defaultHTTPConfig()
	bindFlags(fs, &hcfg)
	var registered []string
	fs.VisitAll(func(f *flag.Flag) { registered = append(registered, f.Name) })
	if read := slices.Sorted(maps.Keys(flagFieldsBoundToHTTPConfig(t))); !slices.Equal(registered, read) {
		t.Errorf("bindFlags registers %v from httpConfig; its flag tags name %v", registered, read)
	}
}

// TestStdioCounterparts_AreHTTPOnlyFlags holds every flag [stdioCounterparts]
// says something about to a flag the settings table files under HTTP mode.
// [httpOnlyFlagsFromSettings] reads an entry only for such a flag, so an entry
// for one that moved to a section a stdio run reads, or was renamed, would
// otherwise drop out in silence, taking its refusal with it.
func TestStdioCounterparts_AreHTTPOnlyFlags(t *testing.T) {
	for _, name := range slices.Sorted(maps.Keys(stdioCounterparts)) {
		t.Run(name, func(t *testing.T) {
			section, ok := config.CLISectionOf(name)
			if !ok || !section.HTTPOnly() {
				t.Errorf("stdioCounterparts describes -%s, which the settings table does not file under an HTTP mode table (section %q)", name, section)
			}
			if _, kept := httpOnlyFlags[name]; !kept {
				t.Errorf("httpOnlyFlags has no entry for -%s, which stdioCounterparts describes", name)
			}
		})
	}
}

// TestHTTPOnlyFlagsFromSettings_KeepsOnlyTheHTTPModeFlags covers the
// derivation on its own: every flag of an HTTP mode table gets an entry, the
// one the counterparts give it or the empty one, and a counterpart for a flag
// outside those tables gets none.
func TestHTTPOnlyFlagsFromSettings_KeepsOnlyTheHTTPModeFlags(t *testing.T) {
	counterparts := map[string]httpOnlyFlag{
		"tier":    {stdioVariable: "GITLAB_MCP_TIER"},
		"version": {stdioVariable: "NOT_HTTP_ONLY"},
	}
	flags := httpOnlyFlagsFromSettings(counterparts)
	if got := flags["tier"].stdioVariable; got != "GITLAB_MCP_TIER" {
		t.Errorf("-tier carries the stdio variable %q, want the counterpart's", got)
	}
	if entry, ok := flags["http-addr"]; !ok || entry.stdioVariable != "" || entry.refusal != nil {
		t.Errorf("-http-addr = %+v (present %v), want the empty entry of a flag stdio has no setting for", entry, ok)
	}
	if _, ok := flags["version"]; ok {
		t.Error("-version, a flag every transport reads, is in the HTTP-only set")
	}
	if got := httpOnlyFlagsFromSettings(nil)["tier"].stdioVariable; got != "GITLAB_MCP_TIER" {
		t.Errorf("with no counterparts -tier carries the stdio variable %q, want GITLAB_MCP_TIER, the variable its row says both transports read", got)
	}
}

// TestHTTPOnlyFlags_SharedVariable_IsTheRowsVariable holds the stdio variable
// of every HTTP-only flag to its settings row, so a flag added to an HTTP
// mode table with a row both transports read needs nothing beside the row
// for a stdio run to name the variable to set instead. The flag whose stdio
// counterpart is another row's variable is the one exception, and
// [stdioOnlySpellings] gives its reason. A flag whose row has no variable
// both transports read names none, unless it is that exception.
func TestHTTPOnlyFlags_SharedVariable_IsTheRowsVariable(t *testing.T) {
	for _, name := range slices.Sorted(maps.Keys(httpOnlyFlags)) {
		t.Run(name, func(t *testing.T) {
			row, ok := config.SettingForFlag(name)
			if !ok {
				t.Fatalf("-%s has no row in the settings table", name)
			}
			got := httpOnlyFlags[name].stdioVariable
			if _, exception := stdioOnlySpellings[name]; exception {
				if got == "" || got == row.Variable {
					t.Errorf("-%s names the stdio variable %q; stdioOnlySpellings says its counterpart is another row's variable", name, got)
				}
				return
			}
			want := ""
			if row.Transport == config.TransportBoth {
				want = row.Variable
			}
			if got != want {
				t.Errorf("-%s names the stdio variable %q; its row (variable %q, transport %d) says %q", name, got, row.Variable, row.Transport, want)
			}
		})
	}
}

// TestSharedVariable_FlagWithoutARow_NamesNothing covers the name the
// settings table has no row for: every HTTP mode flag has one today, so only
// a direct call reaches it, and a stdio run must then be told no variable
// rather than an empty one being read as a setting.
func TestSharedVariable_FlagWithoutARow_NamesNothing(t *testing.T) {
	const name = "no-such-flag"
	if _, ok := config.SettingForFlag(name); ok {
		t.Fatalf("-%s has a row in the settings table; pick a name it does not hold", name)
	}
	if got := sharedVariable(name); got != "" {
		t.Errorf("sharedVariable(%q) = %q, want no variable", name, got)
	}
}

// TestStdioCounterparts_RefusalsNameAVariable holds every refusal to a flag
// whose entry names a variable, since a refusal tells the operator to set
// that variable in the flag's place, and an entry whose row stopped naming
// one would refuse with nothing to set instead.
func TestStdioCounterparts_RefusalsNameAVariable(t *testing.T) {
	for _, name := range slices.Sorted(maps.Keys(httpOnlyFlags)) {
		entry := httpOnlyFlags[name]
		if entry.refusal == nil {
			continue
		}
		t.Run(name, func(t *testing.T) {
			if entry.stdioVariable == "" {
				t.Errorf("-%s refuses a stdio start but names no variable to set instead", name)
			}
		})
	}
}

// stdioVariableValues gives every variable [httpOnlyFlags] names two values
// that configure different things, so a variable a reader honors moves what
// it reads between the two.
var stdioVariableValues = map[string][2]string{
	"GITLAB_URL":                            {"https://gitlab.example.test", "https://other.example.test"},
	config.EnvPrefix + "SKIP_TLS_VERIFY":    {"true", "false"},
	config.EnvPrefix + "TIER":               {"premium", "ultimate"},
	config.EnvPrefix + "IGNORE_SCOPES":      {"true", "false"},
	config.EnvPrefix + "TOOL_SURFACE":       {config.ToolSurfaceMeta, config.ToolSurfaceIndividual},
	config.EnvPrefix + "CAPABILITY_SURFACE": {"minimal", "full"},
	config.EnvPrefix + "META_PARAM_SCHEMA":  {config.MetaParamSchemaFull, config.MetaParamSchemaCompact},
	config.EnvPrefix + "EMBEDDED_RESOURCES": {"false", "true"},
	config.EnvPrefix + "EXCLUDE_TOOLS":      {"gitlab_admin", "gitlab_user"},
	config.EnvPrefix + "READ_ONLY":          {"true", "false"},
	config.EnvPrefix + "SAFE_MODE":          {"true", "false"},
	config.EnvPrefix + "ACTION_TIMEOUT":     {"5m", "10m"},
	config.EnvPrefix + "RATE_LIMIT_RPS":     {"5", "6"},
	config.EnvPrefix + "RATE_LIMIT_BURST":   {"7", "8"},
	stdioMaxLineBytesEnv:                    {"65536", "131072"},
	// The fine-grained token's re-read interval, which stdio honors since
	// issue 1171.
	config.EnvPrefix + "SESSION_REVALIDATE_INTERVAL": {"5m", "10m"},
}

// stdioOnlySpellings names the flags whose stdio variable HTTP mode has no
// variable for, so the HTTP overlay cannot show that the variable is the
// flag's own, with the reason each is its counterpart anyway.
var stdioOnlySpellings = map[string]string{
	"max-request-body-bytes": "stdio's line ceiling and HTTP's body ceiling bound the same thing, the largest " +
		"inbound JSON-RPC message, and share a 4 MiB default so the two transports refuse the same messages (stdio.go)",
}

// isolateStdioVariables clears every variable [stdioVariableValues] names and
// every file a loader could read one from, so a case sets exactly one.
func isolateStdioVariables(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvFileVar, "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GITLAB_TOKEN", "glpat-stdio-flags")
	for variable := range stdioVariableValues {
		t.Setenv(variable, "")
	}
}

// stdioReads is everything a stdio run reads from the environment at startup:
// what [config.Load] returns and the limits the stdio transport reads itself.
type stdioReads struct {
	cfg    config.Config
	limits stdioLimits
}

func readStdio(t *testing.T) stdioReads {
	t.Helper()
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("loading stdio's configuration: %v", err)
	}
	return stdioReads{cfg: *cfg, limits: stdioLimitsFromEnv()}
}

// namedStdioVariables returns every variable the table names, keyed by the
// flag naming it.
func namedStdioVariables() map[string]string {
	named := map[string]string{}
	for name, entry := range httpOnlyFlags {
		if entry.stdioVariable != "" {
			named[name] = entry.stdioVariable
		}
	}
	return named
}

// TestHTTPOnlyFlags_NameVariablesStdioReads holds the advice the startup line
// gives, "on stdio set X", to what a stdio run actually reads.
//
// Each variable the table names is set, alone, to each of two values, and what
// stdio reads at startup, [config.Load] and the transport's own limits, has to
// differ between them. A variable misspelled here, or one stdio stopped
// reading, would send an operator to set something that changes nothing, which
// is the same silence the warning exists to end.
func TestHTTPOnlyFlags_NameVariablesStdioReads(t *testing.T) {
	named := namedStdioVariables()
	for _, name := range slices.Sorted(maps.Keys(named)) {
		variable := named[name]
		t.Run(name, func(t *testing.T) {
			values, ok := stdioVariableValues[variable]
			if !ok {
				t.Fatalf("httpOnlyFlags names %s for --%s and this test has no values for it; add two that configure different things", variable, name)
			}
			isolateStdioVariables(t)
			t.Setenv(variable, values[0])
			first := readStdio(t)
			t.Setenv(variable, values[1])
			second := readStdio(t)
			if reflect.DeepEqual(first, second) {
				t.Errorf("%s=%s and %s=%s leave stdio's configuration the same, so the startup line would send an operator to a variable stdio does not read",
					variable, values[0], variable, values[1])
			}
		})
	}
}

// overlaidHTTPConfig is the HTTP configuration a run given no flags builds
// from the environment, through the overlay HTTP mode applies.
func overlaidHTTPConfig(t *testing.T) httpConfig {
	t.Helper()
	overlay, err := config.LoadHTTPEnvOverlay()
	if err != nil {
		t.Fatalf("loading the HTTP environment overlay: %v", err)
	}
	hcfg := httpConfig{setFlags: map[string]bool{}}
	applyHTTPEnvOverlay(&hcfg, overlay)
	return hcfg
}

// differingFields names the fields of two HTTP configurations that differ.
func differingFields(a, b httpConfig) []string {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	var names []string
	for i := range va.NumField() {
		if fmt.Sprint(va.Field(i)) != fmt.Sprint(vb.Field(i)) {
			names = append(names, va.Type().Field(i).Name)
		}
	}
	return names
}

// TestHTTPOnlyFlags_NameEachFlagsOwnVariable holds each variable the table
// names to the flag it is named for, which the stdio read above cannot: a
// table sending --tier to GITLAB_MCP_TOOL_SURFACE would pass it, since stdio
// does read that variable.
//
// HTTP mode already pairs each flag with its variable: when the flag is not
// passed, the environment overlay writes the variable into the field the flag
// writes. So each variable is set to each of its two values, the overlay is
// applied to a configuration given no flags, and the one field that moves has
// to be the field the flag is registered into. A flag whose variable HTTP mode
// has no variable for is declared in [stdioOnlySpellings] with the reason it is
// the counterpart anyway, and the declaration is held to that: the overlay
// must move nothing for it.
func TestHTTPOnlyFlags_NameEachFlagsOwnVariable(t *testing.T) {
	fields := flagFieldsBoundToHTTPConfig(t)
	named := namedStdioVariables()
	for _, name := range slices.Sorted(maps.Keys(named)) {
		variable := named[name]
		t.Run(name, func(t *testing.T) {
			values, ok := stdioVariableValues[variable]
			if !ok {
				t.Fatalf("no values for %s; TestHTTPOnlyFlags_NameVariablesStdioReads says which to add", variable)
			}
			isolateStdioVariables(t)
			t.Setenv(variable, values[0])
			first := overlaidHTTPConfig(t)
			t.Setenv(variable, values[1])
			moved := differingFields(first, overlaidHTTPConfig(t))

			if _, declared := stdioOnlySpellings[name]; declared {
				if len(moved) != 0 {
					t.Errorf("--%s is declared to have no HTTP variable, but %s moves %v through the overlay; name the flag's own variable and drop the declaration",
						name, variable, moved)
				}
				return
			}
			if want := []string{fields[name]}; !slices.Equal(moved, want) {
				t.Errorf("%s moves the fields %v in HTTP mode, want only %v, the field --%s writes; the startup line names the wrong variable for it",
					variable, moved, want, name)
			}
		})
	}
	t.Run("every declaration names a flag with a stdio variable", func(t *testing.T) {
		for _, name := range slices.Sorted(maps.Keys(stdioOnlySpellings)) {
			if _, ok := named[name]; !ok {
				t.Errorf("stdioOnlySpellings declares --%s, which httpOnlyFlags gives no stdio variable", name)
			}
		}
	})
}

// TestHTTPOnlyFlags_RefuseWhereIgnoringCostsMoreThanASetting pins which flags
// can refuse a stdio start and what each reads: the three that withhold part
// of what the server serves, register row AUT-004's --read-only, --safe-mode
// and --exclude-tools, and --gitlab-url, whose being ignored sends the token
// to an instance it did not name. Each reads its own field, asks for nothing
// at its empty value, and names the setting to write instead.
//
// Every other flag ignored on stdio costs a setting and is only reported, so
// a flag added to the set is a decision about cost, taken here.
func TestHTTPOnlyFlags_RefuseWhereIgnoringCostsMoreThanASetting(t *testing.T) {
	var refusing []string
	for _, name := range slices.Sorted(maps.Keys(httpOnlyFlags)) {
		if httpOnlyFlags[name].refusal != nil {
			refusing = append(refusing, name)
		}
	}
	if want := []string{"exclude-tools", "gitlab-url", "read-only", "safe-mode"}; !slices.Equal(refusing, want) {
		t.Fatalf("flags that can refuse a stdio start = %v, want %v", refusing, want)
	}

	cases := []struct {
		name           string
		flag           string
		hcfg           httpConfig
		wantLine       string
		wantSetInstead string
	}{
		{name: "read-only on", flag: "read-only", hcfg: httpConfig{readOnly: true}, wantLine: stdioWithheldLine, wantSetInstead: "GITLAB_MCP_READ_ONLY=true"},
		{name: "read-only reads its own field", flag: "read-only", hcfg: httpConfig{safeMode: true, excludeTools: "gitlab_admin"}},
		{name: "safe-mode on", flag: "safe-mode", hcfg: httpConfig{safeMode: true}, wantLine: stdioWithheldLine, wantSetInstead: "GITLAB_MCP_SAFE_MODE=true"},
		{name: "safe-mode reads its own field", flag: "safe-mode", hcfg: httpConfig{readOnly: true, excludeTools: "gitlab_admin"}},
		{
			name: "exclude-tools naming tools", flag: "exclude-tools", hcfg: httpConfig{excludeTools: " project.delete , gitlab_admin,"},
			wantLine: stdioWithheldLine, wantSetInstead: "GITLAB_MCP_EXCLUDE_TOOLS, to the list the flag was given",
		},
		{name: "exclude-tools of blanks and commas names nothing", flag: "exclude-tools", hcfg: httpConfig{excludeTools: " , ,"}},
		{name: "exclude-tools reads its own field", flag: "exclude-tools", hcfg: httpConfig{readOnly: true, safeMode: true}},
		{
			name: "gitlab-url naming another instance", flag: "gitlab-url", hcfg: httpConfig{gitlabURLs: repeatedFlag{"https://gitlab.corp.example.test"}},
			wantLine: stdioInstanceLine, wantSetInstead: "GITLAB_URL",
		},
		{name: "gitlab-url naming the instance stdio connects to", flag: "gitlab-url", hcfg: httpConfig{gitlabURLs: repeatedFlag{"https://gitlab.example.test"}}},
		{name: "gitlab-url naming nothing", flag: "gitlab-url", hcfg: httpConfig{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITLAB_URL", "https://gitlab.example.test")
			entry := httpOnlyFlags[tc.flag]
			line, setInstead := entry.refusal(entry.stdioVariable, &tc.hcfg)
			if line != tc.wantLine {
				t.Errorf("refusal line = %q, want %q", line, tc.wantLine)
			}
			if setInstead != tc.wantSetInstead {
				t.Errorf("setting named instead = %q, want %q", setInstead, tc.wantSetInstead)
			}
		})
	}
}

// TestNamesStdioInstance_ComparesTheCanonicalInstances covers the comparison
// behind the --gitlab-url refusal: the instance a stdio run connects to
// against the ones the flag names, in the canonical form the HTTP allow-list
// uses, with a spelling either side cannot canonicalize matching nothing.
func TestNamesStdioInstance_ComparesTheCanonicalInstances(t *testing.T) {
	cases := []struct {
		name      string
		gitlabURL string
		named     []string
		want      bool
	}{
		{name: "GITLAB_URL unset connects to the default", named: []string{config.DefaultGitLabURL}, want: true},
		{name: "GITLAB_URL unset and the flag names another", named: []string{"https://gitlab.corp.example.test"}},
		{name: "spelled differently, same instance", gitlabURL: "  https://GitLab.Corp.Example.test:443/  ", named: []string{"https://gitlab.corp.example.test"}, want: true},
		{name: "one of several", gitlabURL: "https://gitlab.corp.example.test", named: []string{"https://other.example.test", "https://gitlab.corp.example.test"}, want: true},
		{name: "none of several", gitlabURL: "https://gitlab.corp.example.test", named: []string{"https://other.example.test", "https://third.example.test"}},
		{name: "a GITLAB_URL the allow-list cannot read", gitlabURL: "ftp://gitlab.corp.example.test", named: []string{"ftp://gitlab.corp.example.test"}},
		{name: "a flag the allow-list cannot read", gitlabURL: "https://gitlab.corp.example.test", named: []string{"https://gitlab.corp.example.test", "ftp://other.example.test"}},
		// stdio dials this GITLAB_URL as xn--gitlab-qyd.corp.example.test,
		// so a flag naming the ASCII host names another instance, however
		// strings.ToLower would fold the two together.
		{name: "a GITLAB_URL with a dotted capital I", gitlabURL: "https://gİtlab.corp.example.test", named: []string{"https://gitlab.corp.example.test"}},
		{name: "a flag with a dotted capital I", gitlabURL: "https://gitlab.corp.example.test", named: []string{"https://g%C4%B0tlab.corp.example.test"}},
		{name: "both written with a dotted capital I", gitlabURL: "https://gİtlab.corp.example.test", named: []string{"https://g%C4%B0tlab.corp.example.test"}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITLAB_URL", tc.gitlabURL)
			if got := namesStdioInstance(tc.named); got != tc.want {
				t.Errorf("namesStdioInstance(%v) with GITLAB_URL=%q = %v, want %v", tc.named, tc.gitlabURL, got, tc.want)
			}
		})
	}
}

// TestStdioInstance_IsTheOneConfigLoadResolves holds [stdioInstance] to the
// instance [config.Load] resolves for a stdio run, which keeps its resolution
// unexported: a refusal that compared the flag against a different instance
// than the one the token is sent to would be comparing against nothing.
func TestStdioInstance_IsTheOneConfigLoadResolves(t *testing.T) {
	for _, gitlabURL := range []string{"", "   ", " https://gitlab.corp.example.test ", "https://gitlab.corp.example.test/"} {
		t.Run(strconv.Quote(gitlabURL), func(t *testing.T) {
			isolateStdioVariables(t)
			t.Setenv("GITLAB_URL", gitlabURL)
			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("config.Load: %v", err)
			}
			if got := stdioInstance(); got != cfg.GitLabURL {
				t.Errorf("stdioInstance() = %q, want %q, the instance config.Load resolves", got, cfg.GitLabURL)
			}
		})
	}
}

// TestStdioInstanceLine_NamesTheDefaultInstance holds the instance the
// --gitlab-url refusal names for an unset GITLAB_URL to the one config falls
// back to, since the line spells it out rather than building it.
func TestStdioInstanceLine_NamesTheDefaultInstance(t *testing.T) {
	if want := config.DefaultGitLabURL + " when it is unset"; !strings.Contains(stdioInstanceLine, want) {
		t.Errorf("the --gitlab-url refusal does not say %q: %q", want, stdioInstanceLine)
	}
}

// TestStdioIgnoredFlags_SortsRefusalsFromTheRest covers the split: which of
// the flags a run was given only HTTP mode reads, which of those refuse the
// start, and the order they are named in.
func TestStdioIgnoredFlags_SortsRefusalsFromTheRest(t *testing.T) {
	cases := []struct {
		name        string
		hcfg        httpConfig
		wantRefuse  []stdioRefusal
		wantIgnored []string
	}{
		{name: "nothing passed", hcfg: httpConfig{}},
		{
			name: "only flags stdio reads",
			hcfg: httpConfig{setFlags: map[string]bool{"transport": true, "log-level": true, "telemetry": true}},
		},
		{
			name:        "HTTP-only flags are named in order",
			hcfg:        httpConfig{setFlags: map[string]bool{"rate-limit-rps": true, "http-addr": true, "log-level": true}},
			wantIgnored: []string{"http-addr", "rate-limit-rps"},
		},
		{
			name:       "read-only asking for reads is refused",
			hcfg:       httpConfig{setFlags: map[string]bool{"read-only": true}, readOnly: true},
			wantRefuse: []stdioRefusal{{flag: "--read-only", line: stdioWithheldLine, setInstead: "GITLAB_MCP_READ_ONLY=true"}},
		},
		{
			name:        "read-only=false asks for nothing and is only named",
			hcfg:        httpConfig{setFlags: map[string]bool{"read-only": true}},
			wantIgnored: []string{"read-only"},
		},
		{
			name: "refusals of both kinds and an ignored flag together",
			hcfg: httpConfig{
				setFlags:   map[string]bool{"tool-surface": true, "safe-mode": true, "gitlab-url": true},
				safeMode:   true,
				gitlabURLs: repeatedFlag{"https://gitlab.corp.example.test"},
			},
			wantRefuse: []stdioRefusal{
				{flag: "--gitlab-url", line: stdioInstanceLine, setInstead: "GITLAB_URL"},
				{flag: "--safe-mode", line: stdioWithheldLine, setInstead: "GITLAB_MCP_SAFE_MODE=true"},
			},
			wantIgnored: []string{"tool-surface"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITLAB_URL", "https://gitlab.example.test")
			refuse, ignored := stdioIgnoredFlags(&tc.hcfg)
			if !slices.Equal(refuse, tc.wantRefuse) {
				t.Errorf("refuse = %v, want %v", refuse, tc.wantRefuse)
			}
			if !slices.Equal(ignored, tc.wantIgnored) {
				t.Errorf("ignored = %v, want %v", ignored, tc.wantIgnored)
			}
		})
	}
}

// TestDescribeIgnoredFlag_NamesTheStdioVariableWhereThereIsOne covers both
// spellings of an ignored flag on the startup line.
func TestDescribeIgnoredFlag_NamesTheStdioVariableWhereThereIsOne(t *testing.T) {
	cases := map[string]string{
		"rate-limit-rps":         "--rate-limit-rps (on stdio set GITLAB_MCP_RATE_LIMIT_RPS)",
		"gitlab-url":             "--gitlab-url (on stdio set GITLAB_URL)",
		"max-request-body-bytes": "--max-request-body-bytes (on stdio set GITLAB_MCP_STDIO_MAX_LINE_BYTES)",
		"http-addr":              "--http-addr (stdio has no such setting)",
		// The one pair whose names differ, and a setting stdio has since
		// issue 1171.
		"revalidate-interval": "--revalidate-interval (on stdio set GITLAB_MCP_SESSION_REVALIDATE_INTERVAL)",
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			if got := describeIgnoredFlag(name); got != want {
				t.Errorf("describeIgnoredFlag(%q) = %q, want %q", name, got, want)
			}
		})
	}
}

// loggedRecords installs a JSON logger over a buffer for the rest of the test
// and returns a function that decodes what it has recorded, one map per line.
func loggedRecords(t *testing.T) func() []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return func() []map[string]any {
		var records []map[string]any
		for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
			if line == "" {
				continue
			}
			var record map[string]any
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatalf("a log line is not JSON: %q: %v", line, err)
			}
			records = append(records, record)
		}
		return records
	}
}

// startupLine is one line [reportStdioIgnoredFlags] or
// [reportStdioIgnoredVariables] is expected to write: its level, its message,
// and the flags or the variables it names when it names a list.
type startupLine struct {
	level, msg string
	flags      []any
	variables  []any
}

// TestReportStdioIgnoredFlags_SaysWhatARunIgnoresAndRefusesWhatItCannot drives
// the reporting through each shape of run it distinguishes, reading every
// line it writes and the verdict it leaves behind.
//
// Not parallel: it replaces the default logger.
func TestReportStdioIgnoredFlags_SaysWhatARunIgnoresAndRefusesWhatItCannot(t *testing.T) {
	stdio := transportDecision{}
	auto := transportDecision{Inference: "stdin is a pipe"}
	httpRun := transportDecision{HTTP: true}
	listener := "--http-addr (stdio has no such setting)"
	limiter := "--rate-limit-rps (on stdio set GITLAB_MCP_RATE_LIMIT_RPS)"

	cases := []struct {
		name      string
		choice    transportDecision
		hcfg      httpConfig
		wantStart bool
		wantLines []startupLine
	}{
		{name: "an HTTP run reads them all", choice: httpRun, hcfg: httpConfig{setFlags: map[string]bool{"read-only": true}, readOnly: true}, wantStart: true},
		{name: "a stdio run given none", choice: stdio, hcfg: httpConfig{setFlags: map[string]bool{"log-level": true}}, wantStart: true},
		{
			name: "a stdio run the operator chose warns about every flag", choice: stdio,
			hcfg:      httpConfig{setFlags: map[string]bool{"rate-limit-rps": true, "http-addr": true}},
			wantStart: true,
			wantLines: []startupLine{{level: "WARN", msg: stdioIgnoredFlagsLine, flags: []any{listener, limiter}}},
		},
		{
			name: "auto names a flag stdio has no setting for at INFO", choice: auto,
			hcfg:      httpConfig{setFlags: map[string]bool{"http-addr": true}},
			wantStart: true,
			wantLines: []startupLine{{level: "INFO", msg: stdioAutoIgnoredFlagsLine, flags: []any{listener}}},
		},
		{
			name: "auto still warns about a flag stdio has a variable for", choice: auto,
			hcfg:      httpConfig{setFlags: map[string]bool{"rate-limit-rps": true}},
			wantStart: true,
			wantLines: []startupLine{{level: "WARN", msg: stdioIgnoredFlagsLine, flags: []any{limiter}}},
		},
		{
			name: "auto splits the two", choice: auto,
			hcfg:      httpConfig{setFlags: map[string]bool{"rate-limit-rps": true, "http-addr": true}},
			wantStart: true,
			wantLines: []startupLine{
				{level: "INFO", msg: stdioAutoIgnoredFlagsLine, flags: []any{listener}},
				{level: "WARN", msg: stdioIgnoredFlagsLine, flags: []any{limiter}},
			},
		},
		{
			name: "a gitlab-url naming the instance stdio connects to is only named", choice: stdio,
			hcfg:      httpConfig{setFlags: map[string]bool{"gitlab-url": true}, gitlabURLs: repeatedFlag{"https://gitlab.example.test/"}},
			wantStart: true,
			wantLines: []startupLine{{level: "WARN", msg: stdioIgnoredFlagsLine, flags: []any{"--gitlab-url (on stdio set GITLAB_URL)"}}},
		},
		{
			name: "read-only is refused", choice: stdio,
			hcfg:      httpConfig{setFlags: map[string]bool{"read-only": true}, readOnly: true},
			wantLines: []startupLine{{level: "ERROR", msg: stdioWithheldLine}},
		},
		{
			name: "a gitlab-url naming another instance is refused", choice: stdio,
			hcfg:      httpConfig{setFlags: map[string]bool{"gitlab-url": true}, gitlabURLs: repeatedFlag{"https://gitlab.corp.example.test"}},
			wantLines: []startupLine{{level: "ERROR", msg: stdioInstanceLine}},
		},
		{
			name: "safe-mode is refused under auto too", choice: auto,
			hcfg: httpConfig{setFlags: map[string]bool{"safe-mode": true, "tier": true, "http-addr": true}, safeMode: true},
			wantLines: []startupLine{
				{level: "INFO", msg: stdioAutoIgnoredFlagsLine, flags: []any{listener}},
				{level: "WARN", msg: stdioIgnoredFlagsLine, flags: []any{"--tier (on stdio set GITLAB_MCP_TIER)"}},
				{level: "ERROR", msg: stdioWithheldLine},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITLAB_URL", "https://gitlab.example.test")
			records := loggedRecords(t)

			if got := reportStdioIgnoredFlags(tc.choice, &tc.hcfg); got != tc.wantStart {
				t.Errorf("reportStdioIgnoredFlags() = %v, want %v", got, tc.wantStart)
			}

			assertStartupLines(t, records(), tc.wantLines)
		})
	}
}

// assertStartupLines holds the records a report wrote to the lines expected,
// one subtest per line: its level, its message, and the flags or the
// variables it names when the expected line names a list.
func assertStartupLines(t *testing.T, logged []map[string]any, want []startupLine) {
	t.Helper()
	if len(logged) != len(want) {
		t.Fatalf("logged %d lines, want %d: %v", len(logged), len(want), logged)
	}
	for i, line := range want {
		t.Run(line.level, func(t *testing.T) {
			if level, _ := logged[i]["level"].(string); level != line.level {
				t.Errorf("line %d is at %s, want %s", i, level, line.level)
			}
			if msg, _ := logged[i]["msg"].(string); msg != line.msg {
				t.Errorf("line %d reads %q, want %q", i, msg, line.msg)
			}
			assertNamesList(t, i, logged[i], "flags", line.flags)
			assertNamesList(t, i, logged[i], "variables", line.variables)
		})
	}
}

// assertNamesList holds the list a logged line carries under key to the one
// expected, when one is expected.
func assertNamesList(t *testing.T, i int, record map[string]any, key string, want []any) {
	t.Helper()
	if want == nil {
		return
	}
	if got, _ := record[key].([]any); !reflect.DeepEqual(got, want) {
		t.Errorf("line %d names the %s %v, want %v", i, key, got, want)
	}
}

// clearConfigurationEnv leaves the environment setting nothing this project
// defines, under its prefixed name or the one it had before 3.1.0, so a case
// sets exactly what it names and the retired-name report says nothing.
func clearConfigurationEnv(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvFileVar, "")
	for _, name := range config.PrefixedEnvNames() {
		t.Setenv(config.EnvPrefix+name, "")
		// Unset rather than emptied: the retired-name report asks whether
		// the name is set at all.
		retired := config.RetiredEnvName(name)
		t.Setenv(retired, "")
		if err := os.Unsetenv(retired); err != nil {
			t.Fatalf("unsetting %s: %v", retired, err)
		}
	}
}

// TestReportStdioIgnoredVariables_NamesWhatAStdioRunDoesNotRead drives the
// variables' report through each shape of run it distinguishes (issue 1171):
// an HTTP run reads them all and says nothing; a stdio run the operator chose
// warns, naming each setting only HTTP mode has that is set, under the name it
// was exported by and in name order; under --transport=auto the same line is
// INFO; and nothing is said when none of them is set. A setting stdio reads is
// never named, the revalidation interval among them.
//
// Not parallel: it sets environment variables and replaces the default logger.
func TestReportStdioIgnoredVariables_NamesWhatAStdioRunDoesNotRead(t *testing.T) {
	set := map[string]string{
		"GITLAB_MCP_MAX_HTTP_CLIENTS":            "0",
		"GITLAB_MCP_AUTH_MODE":                   "oauth",
		"GITLAB_MCP_TOOL_SURFACE":                config.ToolSurfaceMeta,
		"GITLAB_MCP_SESSION_REVALIDATE_INTERVAL": "5m",
	}
	named := []any{"GITLAB_MCP_AUTH_MODE", "GITLAB_MCP_MAX_HTTP_CLIENTS"}
	cases := []struct {
		name   string
		choice transportDecision
		env    map[string]string
		want   []startupLine
	}{
		{name: "an HTTP run reads them all", choice: transportDecision{HTTP: true}, env: set},
		{name: "a stdio run with none of them set", choice: transportDecision{}, env: map[string]string{"GITLAB_MCP_TOOL_SURFACE": config.ToolSurfaceMeta}},
		{
			name: "a stdio run the operator chose warns", choice: transportDecision{}, env: set,
			want: []startupLine{{level: "WARN", msg: stdioIgnoredVariablesLine, variables: named}},
		},
		{
			name: "auto names them at INFO", choice: transportDecision{Inference: "stdin is a pipe"}, env: set,
			want: []startupLine{{level: "INFO", msg: stdioAutoIgnoredVariablesLine, variables: named}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigurationEnv(t)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			records := loggedRecords(t)

			reportStdioIgnoredVariables(tc.choice)

			assertStartupLines(t, records(), tc.want)
		})
	}
}

// TestReportStartupConfiguration_NamesTheVariablesBeforeTheFlags holds the
// variables' line to its place in what startup says: after the transport,
// whose choice the line under --transport=auto refers to, and before the
// flags, whose refusal ends the run. A stdio run with a variable only HTTP
// mode reads starts, and one also given a flag it cannot ignore is refused
// with both said.
//
// Not parallel: it sets environment variables and replaces the default logger.
func TestReportStartupConfiguration_NamesTheVariablesBeforeTheFlags(t *testing.T) {
	cases := []struct {
		name      string
		hcfg      httpConfig
		wantStart bool
		want      []startupLine
	}{
		{
			name: "named, and the run goes on", wantStart: true,
			want: []startupLine{{level: "WARN", msg: stdioIgnoredVariablesLine, variables: []any{"GITLAB_MCP_AUTH_MODE"}}},
		},
		{
			name: "named before a flag the run is refused for",
			hcfg: httpConfig{setFlags: map[string]bool{"read-only": true}, readOnly: true},
			want: []startupLine{
				{level: "WARN", msg: stdioIgnoredVariablesLine, variables: []any{"GITLAB_MCP_AUTH_MODE"}},
				{level: "ERROR", msg: stdioWithheldLine},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigurationEnv(t)
			t.Setenv("GITLAB_MCP_AUTH_MODE", "oauth")
			records := loggedRecords(t)

			if got := reportStartupConfiguration(transportDecision{}, &tc.hcfg); got != tc.wantStart {
				t.Errorf("reportStartupConfiguration() = %v, want %v", got, tc.wantStart)
			}

			assertStartupLines(t, records(), tc.want)
		})
	}
}

// TestReportStdioIgnoredFlags_RefusalNamesTheFlagAndWhatToSet reads the
// refusal lines themselves: the flag each refused, the setting to write in its
// place, and a message that says the server was not started.
func TestReportStdioIgnoredFlags_RefusalNamesTheFlagAndWhatToSet(t *testing.T) {
	t.Setenv("GITLAB_URL", "")
	records := loggedRecords(t)
	hcfg := httpConfig{
		setFlags:     map[string]bool{"read-only": true, "safe-mode": true, "exclude-tools": true, "gitlab-url": true},
		readOnly:     true,
		safeMode:     true,
		excludeTools: "project.delete",
		gitlabURLs:   repeatedFlag{"https://gitlab.corp.example.test"},
	}

	if reportStdioIgnoredFlags(transportDecision{}, &hcfg) {
		t.Fatal("reportStdioIgnoredFlags() = true for a stdio run given flags it cannot ignore, want the start refused")
	}

	logged := records()
	want := []struct{ flag, set, msg string }{
		{"--exclude-tools", "GITLAB_MCP_EXCLUDE_TOOLS, to the list the flag was given", stdioWithheldLine},
		{"--gitlab-url", "GITLAB_URL", stdioInstanceLine},
		{"--read-only", "GITLAB_MCP_READ_ONLY=true", stdioWithheldLine},
		{"--safe-mode", "GITLAB_MCP_SAFE_MODE=true", stdioWithheldLine},
	}
	if len(logged) != len(want) {
		t.Fatalf("logged %d lines, want one refusal per flag: %v", len(logged), logged)
	}
	for i, w := range want {
		t.Run(w.flag, func(t *testing.T) {
			if got := logged[i]["flag"]; got != w.flag {
				t.Errorf("flag = %v, want %q", got, w.flag)
			}
			if got := logged[i]["set_instead"]; got != w.set {
				t.Errorf("set_instead = %v, want %q", got, w.set)
			}
			msg, _ := logged[i]["msg"].(string)
			if msg != w.msg {
				t.Errorf("msg = %q, want %q", msg, w.msg)
			}
			if !strings.Contains(msg, "will not be started") {
				t.Errorf("the refusal does not say the deployment was not started: %q", msg)
			}
			if level, _ := logged[i]["level"].(string); level != "ERROR" {
				t.Errorf("the refusal is logged at %s, want ERROR", level)
			}
		})
	}
}

// TestMain_StdioRunGivenAFlagItCannotIgnore_IsRefusedBeforeServing drives the
// refusals through main, which is the only place the flags a run was given
// and the transport it chose meet: a stdio run with credentials that would
// otherwise start exits 1, having said why, and never serves.
//
// The flag is refused even when the variable it stands for already asks for
// the same thing: the refusal is about a flag that does nothing on stdio, the
// rule [config.RetiredEnvUses] applies to a retired name set beside its
// replacement, and its line is worded to hold in that case too.
//
// stdin is a closed pipe, so the run is not mistaken for a person at a
// terminal and a serve that did start would end at once rather than hang.
func TestMain_StdioRunGivenAFlagItCannotIgnore_IsRefusedBeforeServing(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		env      map[string]string
		wantFlag string
		wantSet  string
	}{
		{name: "read-only", args: []string{"-read-only"}, wantFlag: "--read-only", wantSet: "GITLAB_MCP_READ_ONLY=true"},
		{
			name: "read-only beside the variable asking the same", args: []string{"-read-only"},
			env:      map[string]string{"GITLAB_MCP_READ_ONLY": "true"},
			wantFlag: "--read-only", wantSet: "GITLAB_MCP_READ_ONLY=true",
		},
		{name: "exclude-tools", args: []string{"-exclude-tools", "project.delete"}, wantFlag: "--exclude-tools", wantSet: "GITLAB_MCP_EXCLUDE_TOOLS, to the list the flag was given"},
		{name: "gitlab-url naming another instance", args: []string{"-gitlab-url", "https://gitlab.corp.example.test"}, wantFlag: "--gitlab-url", wantSet: "GITLAB_URL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withFreshFlagSet(t)
			t.Setenv(config.EnvFileVar, "")
			t.Setenv("GITLAB_URL", "https://gitlab.example.test")
			t.Setenv("GITLAB_TOKEN", testToken)
			t.Setenv("GITLAB_MCP_LOG_LEVEL", "")
			t.Setenv("GITLAB_MCP_TELEMETRY", "")
			t.Setenv("GITLAB_MCP_READ_ONLY", "")
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			closedStdin(t)

			var exits []int
			originalArgs, originalExit := os.Args, exitProcess
			originalLogger, originalBase := slog.Default(), baseLogHandler
			os.Args = append([]string{"gitlab-mcp-server"}, tc.args...)
			exitProcess = func(code int) { exits = append(exits, code) }
			t.Cleanup(func() {
				os.Args, exitProcess = originalArgs, originalExit
				slog.SetDefault(originalLogger)
				baseLogHandler = originalBase
			})
			stderr := captureStderr(t)

			main()

			logged := stderr()
			if !slices.Equal(exits, []int{1}) {
				t.Fatalf("exit codes = %v, want [1] for a stdio run given %v\nstderr: %s", exits, tc.args, logged)
			}
			for _, want := range []string{`"flag":"` + tc.wantFlag + `"`, `"set_instead":"` + tc.wantSet + `"`} {
				t.Run(want, func(t *testing.T) {
					if !strings.Contains(logged, want) {
						t.Errorf("stderr does not carry %s:\n%s", want, logged)
					}
				})
			}
			if strings.Contains(logged, "starting MCP server") {
				t.Errorf("the refused run started serving:\n%s", logged)
			}
		})
	}
}
