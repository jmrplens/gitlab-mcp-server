// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/sourcewalk"
)

// absentForTest makes each name genuinely absent for one test and restores
// whatever the process had afterwards.
//
// The order is the whole point and is easy to get backwards. t.Setenv is what
// registers the restore, so it has to run first: unsetting a name the test
// never claimed leaves a developer's own inherited value gone for every test
// that follows, and a case asserting that neither spelling is set claims
// neither of them, so nothing would be put back. The unset after it is what
// makes the name absent rather than present and empty, which is the state
// these cases are about: Getenv cannot tell those apart and the tests can.
//
// clearOverlayEnv in http_overlay_test.go does the same for the whole overlay
// list; this is the same reasoning for the two or three names one case names.
func absentForTest(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatalf("unsetting %s: %v", name, err)
		}
	}
}

// TestGetenv_EveryPrefixedName_ResolvesUnderThePrefixedNameAlone verifies both
// halves of the 3.1.0 contract for each variable individually rather than for
// a sample: the prefixed name is read, and the retired one is not.
//
// A spot check would pass while one name in the middle of the list was never
// wired, and that name's operator would find their setting silently ignored
// after an upgrade. The table is generated from the list itself, so a variable
// added to the list without being wired fails here rather than in someone's
// deployment.
//
// The second half is what this release is: a retired name left readable by one
// setting would be a shim nobody knew was still there, and the only place that
// could be noticed is here.
func TestGetenv_EveryPrefixedName_ResolvesUnderThePrefixedNameAlone(t *testing.T) {
	for _, name := range PrefixedEnvNames() {
		t.Run(name, func(t *testing.T) {
			t.Setenv(EnvPrefix+name, "from-prefixed")
			if got := Getenv(name); got != "from-prefixed" {
				t.Errorf("Getenv(%q) = %q with only the prefixed name set, want %q", name, got, "from-prefixed")
			}

			absentForTest(t, EnvPrefix+name)
			t.Setenv(RetiredEnvName(name), "from-retired")
			if got := Getenv(name); got != "" {
				t.Errorf("Getenv(%q) = %q with only %s set, want the retired name read by nothing",
					name, got, RetiredEnvName(name))
			}
		})
	}
}

// TestGetenv_ReadsThePrefixedNameAndNothingElse verifies that the retired name
// contributes nothing, whether it is set alone or beside the prefixed one.
//
// There used to be a precedence to verify here, because both spellings were
// read and one had to win. There is no precedence now, and the case worth
// keeping is the one that used to be the interesting half of it: with the
// retired name set and the prefixed one absent, the answer is empty rather
// than the value the operator can plainly see in their environment.
func TestGetenv_ReadsThePrefixedNameAndNothingElse(t *testing.T) {
	const name = "LOG_LEVEL"

	for _, tc := range []struct {
		name     string
		prefixed string
		retired  string
		want     string
	}{
		{name: "only the prefixed name", prefixed: "debug", want: "debug"},
		{name: "only the retired name", retired: "warn", want: ""},
		{name: "both, the retired one contributes nothing", prefixed: "debug", retired: "warn", want: "debug"},
		{name: "neither", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			absentForTest(t, EnvPrefix+name, name)
			if tc.prefixed != "" {
				t.Setenv(EnvPrefix+name, tc.prefixed)
			}
			if tc.retired != "" {
				t.Setenv(name, tc.retired)
			}

			if got := Getenv(name); got != tc.want {
				t.Errorf("Getenv(%q) = %q, want %q", name, got, tc.want)
			}
		})
	}
}

// TestGetenv_UnlistedName_IsReadVerbatim verifies that a name outside the
// migration is not given a prefixed spelling behind the caller's back.
//
// GITLAB_URL and GITLAB_TOKEN stay bare on purpose, and OTEL_* must stay bare
// because the OpenTelemetry exporters read those names themselves and would
// never see a prefixed one. Reading them through the same helper has to be
// safe, or every call site needs to remember which list its variable is on.
func TestGetenv_UnlistedName_IsReadVerbatim(t *testing.T) {
	for _, name := range []string{"GITLAB_URL", "GITLAB_TOKEN", "OTEL_EXPORTER_OTLP_ENDPOINT"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "bare")
			t.Setenv(EnvPrefix+name, "prefixed")

			if got := Getenv(name); got != "bare" {
				t.Errorf("Getenv(%q) = %q, want the bare value; this name is not part of the migration", name, got)
			}
			refuse, warn := RetiredEnvUses()
			if len(refuse) != 0 || len(warn) != 0 {
				t.Errorf("reading %q reported it as retired: refuse=%v warn=%v", name, refuse, warn)
			}
		})
	}
}

// TestGetenv_Language_IsNeverGettextsVariable pins why the language is on
// [prefixedNames] rather than a detail of it. GNU gettext reads a bare
// LANGUAGE, and many Linux desktops export one (es_ES:es), so a reader of the
// bare name would take that list for this server's setting and refuse to
// start on such a machine. Read under its prefixed name alone, the bare one
// is ignored, and since the setting never had another spelling it is not on
// [hadOldSpelling] either: a report of it as "no longer read" would send an
// operator renaming a variable their desktop owns. Nor is it on
// [httpOnlyNames], since both transports read it.
func TestGetenv_Language_IsNeverGettextsVariable(t *testing.T) {
	absentForTest(t, EnvPrefix+"LANGUAGE")
	t.Setenv("LANGUAGE", "es_ES:es")

	if got := Getenv("LANGUAGE"); got != "" {
		t.Errorf(`Getenv("LANGUAGE") = %q with only gettext's variable set, want nothing`, got)
	}
	if !slices.Contains(PrefixedEnvNames(), "LANGUAGE") {
		t.Error("LANGUAGE is not on prefixedNames, so the language would be read from gettext's variable")
	}
	if slices.Contains(hadOldSpelling, "LANGUAGE") {
		t.Error("LANGUAGE is on hadOldSpelling, so gettext's variable would be reported as a spelling this server removed")
	}
	if slices.Contains(httpOnlyNames, "LANGUAGE") {
		t.Error("LANGUAGE is on httpOnlyNames, so a stdio run would name a setting it reads as one it ignores")
	}
	refuse, warn := RetiredEnvUses()
	for _, line := range slices.Concat(refuse, warn) {
		if strings.HasPrefix(line, "LANGUAGE ") {
			t.Errorf("RetiredEnvUses() reports gettext's variable: %q", line)
		}
	}
}

// TestRetiredEnvUses_SplitsByWhatIgnoringOneWouldCost verifies that a retired
// name present in the environment is reported, that it names the replacement,
// and that the three which withhold part of what a deployment serves are
// reported apart from the rest.
//
// The retired exclusion is held twice. It is the one bare name among the
// three, so it is the one a reader would expect to have been left a warning,
// and a refusal decided by presence alone is what makes the retired
// GITLAB_READ_ONLY=false refuse too: the value is never read, so nothing
// about it can make ignoring the variable safe.
//
// It reports what is **set**, which is the opposite of the warning it replaces.
// That one could report only what had been read, because reading was still
// happening; nothing reads these now, so a check of what was consulted would
// report nothing at all and an operator would learn of the change by watching
// their deployment behave differently.
func TestRetiredEnvUses_SplitsByWhatIgnoringOneWouldCost(t *testing.T) {
	for _, tc := range []struct {
		name        string
		env         map[string]string
		wantRefuse  int
		wantWarn    int
		wantMention []string
	}{
		{
			name:     "nothing retired is set",
			env:      map[string]string{EnvPrefix + "TOOL_SURFACE": "meta"},
			wantWarn: 0,
		},
		{
			name:        "an ordinary retired name is a warning that says what to rename it to",
			env:         map[string]string{"AUTH_MODE": "oauth"},
			wantWarn:    1,
			wantMention: []string{"AUTH_MODE", EnvPrefix + "AUTH_MODE", "3.1.0"},
		},
		{
			name:        "the renamed switch is named as the operator spelled it",
			env:         map[string]string{"GITLAB_TIER": "premium"},
			wantWarn:    1,
			wantMention: []string{"GITLAB_TIER", EnvPrefix + "TIER"},
		},
		{
			name:        "a retired read-only switch refuses",
			env:         map[string]string{"GITLAB_READ_ONLY": "true"},
			wantRefuse:  1,
			wantMention: []string{"GITLAB_READ_ONLY", EnvPrefix + "READ_ONLY"},
		},
		{
			name:       "a retired safe-mode switch refuses",
			env:        map[string]string{"GITLAB_SAFE_MODE": "true"},
			wantRefuse: 1,
		},
		{
			name:        "a retired exclusion refuses",
			env:         map[string]string{"EXCLUDE_TOOLS": "project.delete"},
			wantRefuse:  1,
			wantMention: []string{"EXCLUDE_TOOLS is no longer read", EnvPrefix + "EXCLUDE_TOOLS"},
		},
		{
			name:       "a retired exclusion naming nothing refuses too, since its value is never read",
			env:        map[string]string{"EXCLUDE_TOOLS": ""},
			wantRefuse: 1,
		},
		{
			name:       "the prefixed spelling of an exclusion is not a retired name",
			env:        map[string]string{EnvPrefix + "EXCLUDE_TOOLS": "project.delete"},
			wantRefuse: 0,
		},
		{
			name:       "the prefixed spelling of a protection is not a retired name",
			env:        map[string]string{EnvPrefix + "READ_ONLY": "true"},
			wantRefuse: 0,
		},
		{
			// The authentication budgets became settings in 3.1.0, after the
			// release's own removal of the old spellings had landed, so they
			// were read under the prefixed name from their first day.
			name: "the authentication budgets were born with the prefix and have no old spelling",
			env: map[string]string{
				"AUTH_FAILURE_LIMIT": "5", "AUTH_FAILURE_WINDOW": "1m",
				"AUTH_DISTINCT_TOKEN_LIMIT": "5", "AUTH_DISTINCT_TOKEN_WINDOW": "1m",
			},
			wantWarn: 0,
		},
		{
			// And so were the discovery documents' two, in 3.4.0: a setting
			// added later needs nothing for its bare suffix to go unreported.
			name:     "a setting added after the removal has no old spelling",
			env:      map[string]string{"DISCOVERY_RATE_LIMIT_RPS": "5", "DISCOVERY_RATE_LIMIT_BURST": "50"},
			wantWarn: 0,
		},
		{
			// Issue 1404 removed the setting altogether: its prefixed name is
			// reported as removed, never as a name to rename into.
			name:        "a removed setting under its prefixed name is a warning that says to remove it",
			env:         map[string]string{EnvPrefix + "CLIENT_COMPAT": "off"},
			wantWarn:    1,
			wantMention: []string{EnvPrefix + "CLIENT_COMPAT is no longer read (removed in 3.9.0): ", "issue 1404", "remove it"},
		},
		{
			// The bare spelling stopped being read in 3.1.0, six releases
			// before the setting, so its line dates the spelling by that
			// release and names the setting's removal beside it.
			name:     "a removed setting under the spelling it lost in 3.1.0 names both removals",
			env:      map[string]string{"CLIENT_COMPAT": "auto"},
			wantWarn: 1,
			wantMention: []string{
				"CLIENT_COMPAT is no longer read (removed in 3.1.0, and the setting in 3.9.0): ",
				"issue 1404", "remove it",
			},
		},
		{
			name:     "both spellings of a removed setting are each reported",
			env:      map[string]string{EnvPrefix + "CLIENT_COMPAT": "auto", "CLIENT_COMPAT": "off"},
			wantWarn: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range PrefixedEnvNames() {
				absentForTest(t, RetiredEnvName(name), EnvPrefix+name)
			}
			for _, removed := range RemovedSettings() {
				absentForTest(t, EnvPrefix+removed.Name, removed.OldSpelling)
			}
			for name, value := range tc.env {
				t.Setenv(name, value)
			}

			refuse, warn := RetiredEnvUses()

			if len(refuse) != tc.wantRefuse {
				t.Fatalf("RetiredEnvUses() refuse = %v, want %d", refuse, tc.wantRefuse)
			}
			if len(warn) != tc.wantWarn {
				t.Fatalf("RetiredEnvUses() warn = %v, want %d", warn, tc.wantWarn)
			}
			reported := strings.Join(append(append([]string{}, refuse...), warn...), "\n")
			for _, want := range tc.wantMention {
				if !strings.Contains(reported, want) {
					t.Errorf("the report %q does not mention %q", reported, want)
				}
			}
		})
	}
}

// TestRetiredEnvUses_ARemovedSettingWithNoOldSpelling_IsReportedOnce holds a
// removed setting that carried the prefix from its first day to one warning,
// for the one name it ever had. None is in [removedSettings] yet, so the test
// lends it one.
func TestRetiredEnvUses_ARemovedSettingWithNoOldSpelling_IsReportedOnce(t *testing.T) {
	previous := removedSettings
	t.Cleanup(func() { removedSettings = previous })
	removedSettings = []RemovedSetting{{Name: "SHORT_LIVED", Flag: "short-lived", RemovedIn: "9.9.0", Why: "nothing reads it; remove it"}}
	for _, name := range hadOldSpelling {
		absentForTest(t, RetiredEnvName(name))
	}
	t.Setenv(EnvPrefix+"SHORT_LIVED", "on")

	refuse, warn := RetiredEnvUses()
	if len(refuse) != 0 {
		t.Errorf("RetiredEnvUses() refuse = %q, want none", refuse)
	}
	if want := []string{EnvPrefix + "SHORT_LIVED is no longer read (removed in 9.9.0): nothing reads it; remove it"}; !slices.Equal(warn, want) {
		t.Errorf("RetiredEnvUses() warn = %q, want %q", warn, want)
	}
}

// TestHadOldSpelling_HoldsTheSettings300ReadAndNoOthers pins the settings an
// old spelling is looked for under to the twenty-eight 3.0.0 read, every one
// of them still a setting this server defines or one it removed since. The
// list is closed: no setting added since ever answered to another name, so a
// further entry would report a name nobody's deployment was ever configured
// with. A setting dropped from the server leaves the list for
// [removedSettings], since an entry here would tell an operator to rename a
// variable into one nothing reads.
func TestHadOldSpelling_HoldsTheSettings300ReadAndNoOthers(t *testing.T) {
	var removedWithOldSpelling int
	for _, removed := range RemovedSettings() {
		if removed.OldSpelling != "" {
			removedWithOldSpelling++
		}
	}
	if got := len(hadOldSpelling) + removedWithOldSpelling; got != 28 {
		t.Errorf("hadOldSpelling holds %d settings and %d removed ones kept their old spelling, %d in all; want the 28 that 3.0.0 read",
			len(hadOldSpelling), removedWithOldSpelling, got)
	}
	names := PrefixedEnvNames()
	for _, name := range hadOldSpelling {
		t.Run(name, func(t *testing.T) {
			if !slices.Contains(names, name) {
				t.Errorf("%s has an old spelling looked for, but it is not a setting this server defines", name)
			}
		})
	}
}

// TestRemovedSettings_AreNoLongerSettings holds each removed setting to being
// gone: off the list of names this server reads, off the list of old spellings
// that point at a replacement, and out of the settings table the reference
// pages and the flags are built from. A removed setting still on any of them
// would be read, renamed into or documented while the startup report says
// nothing reads it.
func TestRemovedSettings_AreNoLongerSettings(t *testing.T) {
	for _, removed := range RemovedSettings() {
		t.Run(removed.Name, func(t *testing.T) {
			if slices.Contains(PrefixedEnvNames(), removed.Name) {
				t.Errorf("%s is removed and still on prefixedNames", removed.Name)
			}
			if slices.Contains(hadOldSpelling, removed.Name) {
				t.Errorf("%s is removed and still on hadOldSpelling, which tells an operator to rename it", removed.Name)
			}
			if _, ok := SettingForFlag(removed.Flag); ok {
				t.Errorf("-%s is removed and still a row of the settings table", removed.Flag)
			}
			for _, row := range Settings() {
				if row.Variable == EnvPrefix+removed.Name {
					t.Errorf("%s%s is removed and still a row of the settings table", EnvPrefix, removed.Name)
				}
			}
			if line := removed.FlagLine(); !strings.HasPrefix(line, "--"+removed.Flag+" is no longer read (removed in "+removed.RemovedIn+")") {
				t.Errorf("FlagLine() = %q, want it to name --%s and the release that removed it", line, removed.Flag)
			}
		})
	}
}

// movedByIssue957 are the settings issue 957 put on the list, which the
// server read around it until then, under their prefixed name alone: with
// os.Getenv or os.LookupEnv where they were used, or, for
// ALLOW_PRIVATE_INSTANCES, through [TrimmedGetenv] handed the full name,
// which it reads verbatim. None ever answered to another spelling.
// GITLAB_MCP_ENV_FILE stays off the list, the one read issue 957 keeps: it
// names the dotenv file to load and is read once, before any file is.
var movedByIssue957 = []string{
	"ALLOWED_DOWNLOAD_DIRS",
	"ALLOWED_IMPORT_DIRS",
	"ALLOWED_UPLOAD_DIRS",
	"ALLOW_PRIVATE_INSTANCES",
	"DESCRIPTION_SUBSTITUTIONS",
	"MAX_LISTEN_STREAMS",
	"STDIO_MAX_LINE_BYTES",
	"TELEMETRY",
	"TELEMETRY_IDENTITY",
	"TELEMETRY_IDENTITY_KEY",
	"TELEMETRY_IDENTITY_ROTATION",
	"TELEMETRY_TOOL_NAME",
}

// TestPrefixedEnvNames_HoldTheSettingsIssue957Moved verifies that each setting
// issue 957 moved is on the list, so [Getenv] reads it under its prefixed name,
// and that none is among the settings an old spelling is looked for under: a
// bare TELEMETRY or ALLOWED_UPLOAD_DIRS is somebody else's variable if it is
// anybody's, since this server never read one.
func TestPrefixedEnvNames_HoldTheSettingsIssue957Moved(t *testing.T) {
	names := PrefixedEnvNames()
	for _, name := range movedByIssue957 {
		t.Run(name, func(t *testing.T) {
			if !slices.Contains(names, name) {
				t.Errorf("%s is not on prefixedNames, so Getenv reads it bare, under a name no operator sets", name)
			}
			if slices.Contains(hadOldSpelling, name) {
				t.Errorf("%s has an old spelling looked for, but it never had one", name)
			}
		})
	}
	if slices.Contains(names, "ENV_FILE") {
		t.Error("ENV_FILE is on prefixedNames; it is read once from the process environment before any file loads, outside the list")
	}
	if !slices.IsSorted(prefixedNames) {
		t.Errorf("prefixedNames is not in name order: %v", prefixedNames)
	}
}

// TestRetiredEnvUses_ASettingIssue957Moved_HasNoOldSpelling sets the bare
// suffix of every setting issue 957 moved onto the list, alone and beside its
// prefixed name, and expects no report: the closed list of the settings 3.0.0
// read ([hadOldSpelling]) is what keeps a name the list gains from being
// reported as a spelling this server removed, which would send an operator
// renaming another tool's variable.
func TestRetiredEnvUses_ASettingIssue957Moved_HasNoOldSpelling(t *testing.T) {
	for _, name := range PrefixedEnvNames() {
		absentForTest(t, RetiredEnvName(name), EnvPrefix+name)
	}
	for _, name := range movedByIssue957 {
		t.Setenv(name, "set-by-another-tool")
	}
	if refuse, warn := RetiredEnvUses(); len(refuse) != 0 || len(warn) != 0 {
		t.Errorf("RetiredEnvUses() = %v, %v with only the bare suffixes set, want nothing reported", refuse, warn)
	}
	for _, name := range movedByIssue957 {
		t.Setenv(EnvPrefix+name, "set-by-the-operator")
	}
	if refuse, warn := RetiredEnvUses(); len(refuse) != 0 || len(warn) != 0 {
		t.Errorf("RetiredEnvUses() = %v, %v with both spellings set, want nothing reported", refuse, warn)
	}
}

// TestPrefixedEnvNames_IsACopy verifies that a caller cannot reorder or empty
// the list the whole migration is driven from.
// TestRetiredEnvName_SpellsTheRemovedNameOfEachSetting pins the two shapes a
// retired name takes: the bare suffix for the settings that were generic, and
// the GITLAB_-prefixed name for the switches that already carried one and were
// renamed in 2.8.0 so that every variable of this server starts alike.
//
// Nothing reads a setting under these any more. They are still spelled here
// because [RetiredEnvUses] looks for them, and a report that named the bare
// suffix of a switch the operator set as GITLAB_TIER would send them looking
// for a variable they never set.
func TestRetiredEnvName_SpellsTheRemovedNameOfEachSetting(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{name: "TOOL_SURFACE", want: "TOOL_SURFACE"},
		{name: "LOG_LEVEL", want: "LOG_LEVEL"},
		{name: "TIER", want: "GITLAB_TIER"},
		{name: "READ_ONLY", want: "GITLAB_READ_ONLY"},
		{name: "SAFE_MODE", want: "GITLAB_SAFE_MODE"},
		{name: "IGNORE_SCOPES", want: "GITLAB_IGNORE_SCOPES"},
		{name: "SKIP_TLS_VERIFY", want: "GITLAB_SKIP_TLS_VERIFY"},
		{name: "YOLO_MODE", want: "YOLO_MODE"},
		{name: "NOT_A_SETTING", want: "NOT_A_SETTING"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RetiredEnvName(tt.name); got != tt.want {
				t.Errorf("RetiredEnvName(%q) = %q, want %q", tt.name, got, tt.want)
			}
		})
	}
}

// TestGetenv_RenamedGitLabSwitch_NoLongerFallsBackToItsOldSpelling verifies
// the renamed switches through the whole path, on the terms 3.1.0 sets: the
// old GITLAB_TIER decides nothing, the prefixed name is what is read, and the
// report names the spelling the operator actually used rather than the bare
// suffix, since "TIER is no longer read" would send them looking for a
// variable they never set.
//
// This is the test that used to assert the fallback. It is kept rather than
// deleted because the behavior it describes is the one an operator upgrading
// into this release is most likely to be relying on, and a removal is only
// really made when something says the old answer is gone.
func TestGetenv_RenamedGitLabSwitch_NoLongerFallsBackToItsOldSpelling(t *testing.T) {
	tests := []struct {
		name       string
		old, new   string
		want       string
		wantReport string
	}{
		{
			name: "only the old spelling set", old: "premium", new: "",
			want:       "",
			wantReport: "GITLAB_TIER is no longer read (removed in 3.1.0): rename it to GITLAB_MCP_TIER",
		},
		{
			name: "both set, the old one contributes nothing", old: "premium", new: "ultimate",
			want:       "ultimate",
			wantReport: "GITLAB_TIER is no longer read",
		},
		{
			name: "only the prefixed one set", old: "", new: "free",
			want:       "free",
			wantReport: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			absentForTest(t, "GITLAB_TIER", "GITLAB_MCP_TIER")
			if tt.old != "" {
				t.Setenv("GITLAB_TIER", tt.old)
			}
			if tt.new != "" {
				t.Setenv("GITLAB_MCP_TIER", tt.new)
			}
			if got := Getenv("TIER"); got != tt.want {
				t.Errorf("Getenv(TIER) = %q, want %q", got, tt.want)
			}
			refuse, warn := RetiredEnvUses()
			reported := strings.Join(append(append([]string{}, refuse...), warn...), "\n")
			if tt.wantReport == "" {
				if reported != "" {
					t.Errorf("report = %q, want none", reported)
				}
				return
			}
			if !strings.Contains(reported, tt.wantReport) {
				t.Errorf("report = %q, want %q", reported, tt.wantReport)
			}
			if strings.Contains(reported, "TIER is no longer") && !strings.Contains(reported, "GITLAB_TIER is no longer") {
				t.Errorf("the report names the bare suffix, which the operator never set: %q", reported)
			}
		})
	}
}

func TestPrefixedEnvNames_IsACopy(t *testing.T) {
	names := PrefixedEnvNames()
	if len(names) == 0 {
		t.Fatal("PrefixedEnvNames() is empty")
	}
	names[0] = "MUTATED"

	if PrefixedEnvNames()[0] == "MUTATED" {
		t.Error("PrefixedEnvNames() handed out the backing array")
	}
}

// TestPrefixedEnvNames_NoCallerReadsThemThroughOsGetenv is the guard that makes
// the migration hold for names nobody thinks about again.
//
// [Getenv] only helps a setting whose reader calls it. A call site left on
// os.Getenv keeps working under the deprecated spelling and silently ignores
// the prefixed one, which is the worst of the three possible states: the
// operator migrated, the documentation says the new name is read, and the
// server reads the old one. Scanning the source is the only way to see that,
// because a reader that was never converted behaves correctly in every test
// that sets the old name.
func TestPrefixedEnvNames_NoCallerReadsThemThroughOsGetenv(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolving the repository root: %v", err)
	}
	sources := moduleGoSources(t, root)

	for _, name := range PrefixedEnvNames() {
		t.Run(name, func(t *testing.T) {
			// Every spelling: a reader left on the retired GITLAB_TIER is as
			// wrong as one left on the bare TOOL_SURFACE, and one that reads
			// the prefixed name directly bypasses this package the same way.
			bare := `os.Getenv("` + name + `")`
			legacy := `os.Getenv("` + RetiredEnvName(name) + `")`
			prefixed := `os.Getenv("` + EnvPrefix + name + `")`
			for path, body := range sources {
				if !strings.Contains(body, bare) && !strings.Contains(body, legacy) && !strings.Contains(body, prefixed) {
					continue
				}
				rel, relErr := filepath.Rel(root, path)
				if relErr != nil {
					rel = path
				}
				t.Errorf("%s reads %s through os.Getenv; use Getenv or TrimmedGetenv "+
					"so both spellings are honored", rel, EnvPrefix+name)
			}
		})
	}
}

// moduleGoSources reads every non-test Go file of this module, keyed by path.
//
// test/ is excluded: those are separate modules that drive the built binary as
// a client would, so they configure it through whichever spelling they mean to
// exercise, the deprecated one included.
//
// The walk collects paths and the reads happen after it returns, rather than
// inside the callback, because a path handed to a WalkDir callback has already
// been resolved once and reading it there re-resolves it through whatever the
// directory contains by then.
func moduleGoSources(t *testing.T, root string) map[string]string {
	t.Helper()

	// These names are this walk's own disinterest: the built site, the test
	// trees that configure the binary through whichever spelling they mean to
	// exercise, and generated output.
	//
	// What is not this repository's source at all is sourcewalk's rule rather
	// than this list's. It used to be spelled here as ".claude", which named
	// where the agent tooling puts its worktrees instead of what one is: a
	// checkout added anywhere else was still read as ours, and every file in
	// it judged, so this guard could report a reader that was converted here
	// and not on whatever branch that copy sat on.
	skip := map[string]bool{"node_modules": true, "site": true, "test": true, "dist": true}

	var paths []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if skip[entry.Name()] {
				return filepath.SkipDir
			}
			// Never asked of root, which is this repository's own checkout and
			// would prune the walk down to nothing.
			if path != root && sourcewalk.SkipDirBelowRoot(path) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the module sources under %s: %v", root, err)
	}
	if len(paths) == 0 {
		t.Fatalf("no Go sources found under %s; the guard would pass by finding nothing", root)
	}

	sources := make(map[string]string, len(paths))
	for _, path := range paths {
		body, readErr := os.ReadFile(path) // paths come from walking this module's own checkout
		if readErr != nil {
			t.Fatalf("reading %s: %v", path, readErr)
		}
		sources[path] = string(body)
	}
	return sources
}

// TestModuleGoSources_ANestedCheckout_IsNotRead holds the os.Getenv guard to
// this repository's own source.
//
// The guard walks from the repository root, and a checkout can hold other
// checkouts: the parallel-agent tooling puts a git worktree per agent under
// .claude/worktrees, and a developer can put one anywhere with `git worktree
// add`. Each is a complete copy of this repository on some other branch, so a
// reader converted here and not there would be reported against a path that
// is not in this tree, and with two hundred worktrees on disk the walk reads
// two hundred copies before it reports anything.
//
// The assertion is that a file inside a nested checkout is not read, rather
// than that the walk survives one, and the ordinary directory is the control:
// without a file that must be found, a walk that pruned everything would pass
// this too, which is also why moduleGoSources fails on an empty result.
func TestModuleGoSources_ANestedCheckout_IsNotRead(t *testing.T) {
	base := t.TempDir()
	const reader = "package p\n\nimport \"os\"\n\nvar v = os.Getenv(\"GITLAB_MCP_TOOL_SURFACE\")\n"

	// sequential: setup steps building one fixture tree, asserted below
	plant := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(base, dir), 0o750); err != nil {
			t.Fatalf("MkdirAll(%s) error = %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(base, dir, "reader.go"), []byte(reader), 0o600); err != nil {
			t.Fatalf("WriteFile(%s/reader.go) error = %v", dir, err)
		}
	}
	// The control: ordinary source of ours, which must be read.
	plant("ours")
	// A linked worktree where the agent tooling leaves one. Either rule alone
	// excludes it: it sits under a dot-directory and carries a .git file.
	worktree := filepath.Join(".claude", "worktrees", "agent")
	plant(worktree)
	if err := os.WriteFile(filepath.Join(base, worktree, ".git"), []byte("gitdir: /elsewhere\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(%s/.git) error = %v", worktree, err)
	}
	// A checkout under a name that gives nothing away, which `git worktree
	// add ./scratch` produces. Only the marker rule excludes it, so this is
	// the one a skip list naming .claude would still have read.
	plant("scratch")
	if err := os.MkdirAll(filepath.Join(base, "scratch", ".git"), 0o750); err != nil {
		t.Fatalf("MkdirAll(scratch/.git) error = %v", err)
	}

	sources := moduleGoSources(t, base)

	want := filepath.Join(base, "ours", "reader.go")
	if _, ok := sources[want]; !ok {
		t.Errorf("moduleGoSources() did not read the control %s; the walk read nothing of ours", want)
	}
	for path := range sources {
		if path != want {
			t.Errorf("moduleGoSources() read %s, which is inside a nested checkout", path)
		}
	}
}
