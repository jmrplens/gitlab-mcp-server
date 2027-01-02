// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// flagTypes are the value types the command-line reference prints, one for
// each kind of flag cmd/server registers. cmd/server's
// TestFlags_AreTheSettingsTable holds every row's type to the registered
// flag's.
var flagTypes = []string{"bool", "duration", "float", "int", "int64", "list", "string"}

// settingsWithVariable returns the variables of the rows that pass keep,
// named without EnvPrefix, in name order. A variable outside the prefix is
// returned whole, so a list compared against it names it as it is.
func settingsWithVariable(keep func(Setting) bool) []string {
	var names []string
	for _, row := range settingsTable {
		if row.Variable == "" || !keep(row) {
			continue
		}
		names = append(names, strings.TrimPrefix(row.Variable, EnvPrefix))
	}
	slices.Sort(names)
	return names
}

// TestSettingsTable_IsTheVariableListsGetenvReads holds the two lists [Getenv]
// and [HTTPOnlyEnvUses] read through to the settings table, in both
// directions. make gen-settings-reference generates the lists from the table
// (env_names_gen.go), and make check-settings-reference compares the
// committed file, but that gate is deferred on a stacked layer; this test is
// not, so a row changed without regenerating fails here, in the layer that
// changed it. It is what keeps a variable the reference documents from being
// one the server reads bare, and a variable the server reads from being
// missing from the reference.
func TestSettingsTable_IsTheVariableListsGetenvReads(t *testing.T) {
	prefixed := settingsWithVariable(func(row Setting) bool {
		return strings.HasPrefix(row.Variable, EnvPrefix) && row.Variable != EnvFileVar
	})
	if !slices.Equal(prefixed, prefixedNames) {
		t.Errorf("the settings table's GITLAB_MCP_ variables, GITLAB_MCP_ENV_FILE aside, are %v; prefixedNames is %v", prefixed, prefixedNames)
	}

	httpOnly := settingsWithVariable(func(row Setting) bool { return row.Transport == TransportHTTP })
	if !slices.Equal(httpOnly, httpOnlyNames) {
		t.Errorf("the settings table's variables only HTTP mode reads are %v; httpOnlyNames is %v", httpOnly, httpOnlyNames)
	}
	for _, name := range httpOnly {
		t.Run(name, func(t *testing.T) {
			if !slices.Contains(prefixedNames, name) {
				t.Errorf("%s is a variable only HTTP mode reads and is not a GITLAB_MCP_ setting", name)
			}
		})
	}

	if _, ok := SettingForVariable(EnvFileVar); !ok {
		t.Errorf("the settings table has no row for %s, which the dotenv loader reads", EnvFileVar)
	}
}

// TestSettingsTable_RowsAreWellFormed holds every row to the shape the
// generator and cmd/server rely on: a row names a variable or a flag, no name
// is described twice, a variable has its transport, its section and its three
// cells in both languages, and a flag has its type, its help text and its
// description in both languages.
func TestSettingsTable_RowsAreWellFormed(t *testing.T) {
	variables := map[string]int{}
	flags := map[string]int{}
	for _, row := range settingsTable {
		name := row.Variable
		if name == "" {
			name = "--" + row.Flag
		}
		t.Run(name, func(t *testing.T) {
			checkRow(t, row, variables, flags)
		})
	}
	for name, count := range variables {
		if count > 1 {
			t.Errorf("%d rows describe the variable %s", count, name)
		}
	}
	for name, count := range flags {
		if count > 1 {
			t.Errorf("%d rows describe the flag -%s", count, name)
		}
	}
}

// checkRow holds one row to its shape and counts the names it describes in
// variables and flags, so the caller can find a name two rows describe.
func checkRow(t *testing.T, row Setting, variables, flags map[string]int) {
	t.Helper()
	if row.Variable == "" && row.Flag == "" {
		t.Fatal("the row names neither a variable nor a flag")
	}
	if row.Variable != "" {
		variables[row.Variable]++
		checkVariableRow(t, row)
	} else if row.Transport != TransportNone || row.EnvSection != "" || row.Default != (Text{}) || row.Accepts != (Text{}) || row.Effect != (Text{}) {
		t.Error("a row without a variable carries the environment reference's cells")
	}
	if row.Flag != "" {
		flags[row.Flag]++
		checkFlagRow(t, row)
	} else if row.FlagType != "" || row.FlagDefault != "" || row.Usage != "" || row.Description != (Text{}) || row.ShortFlag != "" || row.FlagWritesVariable || row.OneShot {
		t.Error("a row without a flag carries the command-line reference's cells")
	}
	if row.ShortFlag != "" {
		flags[row.ShortFlag]++
	}
}

// checkVariableRow holds the environment reference's half of a row.
func checkVariableRow(t *testing.T, row Setting) {
	t.Helper()
	if row.Transport == TransportNone {
		t.Error("the variable has no transport")
	}
	if !slices.Contains(EnvSections(), row.EnvSection) {
		t.Errorf("the variable is in the section %q, which the environment reference does not have", row.EnvSection)
	}
	checkText(t, "Default", row.Default)
	checkText(t, "Accepts", row.Accepts)
	checkText(t, "Effect", row.Effect)
	if row.NoFlagOnPurpose && row.Flag != "" {
		t.Error("the variable is marked as left without a flag on purpose, and has one")
	}
}

// checkFlagRow holds the command-line reference's half of a row.
func checkFlagRow(t *testing.T, row Setting) {
	t.Helper()
	if !slices.Contains(flagTypes, row.FlagType) {
		t.Errorf("the flag's type %q is not one the reference prints (%v)", row.FlagType, flagTypes)
	}
	if strings.TrimSpace(row.Usage) == "" {
		t.Error("the flag has no help text")
	}
	checkText(t, "Description", row.Description)
	if row.FlagWritesVariable && row.Variable == "" {
		t.Error("the flag writes a variable and the row names none")
	}
	if row.OneShot && row.Variable != "" {
		t.Error("a one-shot flag runs a command and exits, and the row gives it a variable")
	}
	if strings.HasPrefix(row.Flag, "-") || strings.HasPrefix(row.ShortFlag, "-") {
		t.Error("a flag is named without its dashes")
	}
}

// checkText fails a cell missing in either language. A pipe in a cell must be
// escaped, or it splits the table row the generator prints the cell into.
func checkText(t *testing.T, field string, text Text) {
	t.Helper()
	for language, value := range map[string]string{"English": text.En, "Spanish": text.Es} {
		if strings.TrimSpace(value) == "" {
			t.Errorf("%s has no %s text", field, language)
		}
		if strings.Contains(strings.ReplaceAll(value, `\|`, ""), "|") {
			t.Errorf("the %s text of %s holds an unescaped pipe, which would split its table row", language, field)
		}
		if strings.Contains(value, "\n") {
			t.Errorf("the %s text of %s spans lines, which a table cell cannot", language, field)
		}
	}
}

// defaultDiffersFromFlag names the rows whose variable's default is not the
// default the flag is registered with, each with the reason. The two
// references print both, the environment reference the variable's and the
// command-line reference the flag's, so a row whose two figures drift apart
// would have each page contradict the other.
var defaultDiffersFromFlag = map[string]string{
	// The variable is read by both transports and is off on stdio; the flag
	// is HTTP mode's and on by default there, because an HTTP deployment is
	// shared. The row's Default says both.
	EnvPrefix + "RATE_LIMIT_RPS": "0 on stdio, 10 in HTTP mode",
}

// TestSettingsTable_VariableDefault_IsTheFlagDefault holds every row that
// carries both a variable and a flag with a registered default, and whose
// English Default is a single code span, to the same value in both: the span
// equals FlagDefault, as durations when both parse as one, so `60m` and
// `1h0m0s` are the same figure. A row the two defaults differ on by design is
// declared in [defaultDiffersFromFlag], and a declaration that no longer
// differs fails too.
func TestSettingsTable_VariableDefault_IsTheFlagDefault(t *testing.T) {
	compared := 0
	for _, row := range settingsTable {
		if row.Variable == "" || row.Flag == "" || row.FlagDefault == "" {
			continue
		}
		span, ok := singleCodeSpan(row.Default.En)
		if !ok {
			continue
		}
		compared++
		same := sameDefault(span, row.FlagDefault)
		_, declared := defaultDiffersFromFlag[row.Variable]
		switch {
		case !same && !declared:
			t.Errorf("%s defaults to %q, but --%s is registered with %q; make them agree or declare the difference in defaultDiffersFromFlag",
				row.Variable, span, row.Flag, row.FlagDefault)
		case same && declared:
			t.Errorf("%s and --%s both default to %q; remove it from defaultDiffersFromFlag", row.Variable, row.Flag, span)
		}
	}
	if compared == 0 {
		t.Fatal("no row carried a variable, a flag default and a single code span Default; the comparison held nothing")
	}
	for variable := range defaultDiffersFromFlag {
		row, ok := SettingForVariable(variable)
		if !ok || row.Flag == "" || row.FlagDefault == "" {
			t.Errorf("defaultDiffersFromFlag declares %s, which has no row with a flag default", variable)
			continue
		}
		if _, ok = singleCodeSpan(row.Default.En); ok {
			continue
		}
		// A declared row whose Default is prose is compared by nobody, so the
		// declaration would excuse nothing.
		if !strings.Contains(row.Default.En, "`"+row.FlagDefault+"`") {
			t.Errorf("defaultDiffersFromFlag declares %s, whose Default %q does not name the flag's %q", variable, row.Default.En, row.FlagDefault)
		}
	}
}

// singleCodeSpan returns the content of s when s is one Markdown code span
// and nothing else.
func singleCodeSpan(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 3 || s[0] != '`' || s[len(s)-1] != '`' {
		return "", false
	}
	inner := s[1 : len(s)-1]
	if strings.Contains(inner, "`") {
		return "", false
	}
	return inner, true
}

// sameDefault reports whether two printed defaults are the same value:
// equal as text, or equal as durations when both parse as one.
func sameDefault(a, b string) bool {
	if a == b {
		return true
	}
	da, errA := time.ParseDuration(a)
	db, errB := time.ParseDuration(b)
	return errA == nil && errB == nil && da == db
}

// TestSettingsTable_EveryFlagIsInOneCLITable holds [cliLayout] to the rows:
// every flag is listed in exactly one table of the command-line reference and
// nothing else is, the tables are the reference's, each once, and the
// environment-backed table holds exactly the flags that write a variable a
// stdio server reads. --env-file writes GITLAB_MCP_ENV_FILE too, but it is a
// general flag: the variable names a file to load rather than a setting, and
// it is read once, before any of the others.
func TestSettingsTable_EveryFlagIsInOneCLITable(t *testing.T) {
	listed := map[string]int{}
	var sections []CLISection
	for _, group := range cliLayout {
		sections = append(sections, group.Section)
		for _, name := range group.Flags {
			listed[name]++
			if _, ok := SettingForFlag(name); !ok {
				t.Errorf("the %s table lists -%s, which no row describes", group.Section, name)
			}
		}
	}
	wantSections := []CLISection{CLIGeneral, CLIEnvBacked, CLITelemetry, CLIHTTPListener, CLIHTTPGitLab, CLIHTTPSurface, CLIHTTPAuth, CLIHTTPLimits}
	if !slices.Equal(sections, wantSections) {
		t.Errorf("the command-line reference's tables are %v, want %v", sections, wantSections)
	}
	for _, row := range settingsTable {
		if row.Flag == "" {
			continue
		}
		t.Run(row.Flag, func(t *testing.T) {
			if listed[row.Flag] != 1 {
				t.Errorf("-%s is listed in %d tables of the command-line reference, want 1", row.Flag, listed[row.Flag])
			}
			section, _ := CLISectionOf(row.Flag)
			if (section == CLIEnvBacked) != (row.FlagWritesVariable && row.Flag != "env-file") {
				t.Errorf("-%s is in the %s table and writes its variable %v; the environment-backed table is the flags that write one", row.Flag, section, row.FlagWritesVariable)
			}
			if section.HTTPOnly() && row.OneShot {
				t.Errorf("-%s is a one-shot flag in a table of flags read in HTTP mode only", row.Flag)
			}
		})
	}
}

// TestSettingsTable_EverySettingIsInOneEquivalence holds the HTTP mode
// equivalents to the rows: every setting but the one-shot flags is in exactly
// one row, a variable and the flag that carries it share that row, and no row
// names something the table does not describe.
func TestSettingsTable_EverySettingIsInOneEquivalence(t *testing.T) {
	seen, rowOfVariable, rowOfFlag := indexEquivalences(t)
	for _, row := range settingsTable {
		if row.Variable != "" && seen["$"+row.Variable] != 1 {
			t.Errorf("%s is in %d equivalences, want 1", row.Variable, seen["$"+row.Variable])
		}
		if row.Flag == "" {
			continue
		}
		want := 1
		if row.OneShot {
			want = 0
		}
		if seen["-"+row.Flag] != want {
			t.Errorf("-%s is in %d equivalences, want %d", row.Flag, seen["-"+row.Flag], want)
		}
		if row.Variable != "" && rowOfVariable[row.Variable] != rowOfFlag[row.Flag] {
			t.Errorf("%s and -%s carry one setting and sit in different equivalences", row.Variable, row.Flag)
		}
	}
}

// indexEquivalences reads [httpEquivalences], failing an equivalence that
// names nothing, names what no row describes or has a note in one language
// only. It returns how many equivalences name each setting ("$" before a
// variable, "-" before a flag) and the equivalence each variable and flag was
// last seen in.
func indexEquivalences(t *testing.T) (seen, rowOfVariable, rowOfFlag map[string]int) {
	t.Helper()
	seen, rowOfVariable, rowOfFlag = map[string]int{}, map[string]int{}, map[string]int{}
	for i, eq := range httpEquivalences {
		if len(eq.Variables) == 0 && len(eq.Flags) == 0 {
			t.Errorf("equivalence %d names nothing", i)
		}
		for _, name := range eq.Variables {
			seen["$"+name]++
			rowOfVariable[name] = i
			if _, ok := SettingForVariable(name); !ok {
				t.Errorf("equivalence %d names the variable %s, which no row describes", i, name)
			}
		}
		for _, name := range eq.Flags {
			seen["-"+name]++
			rowOfFlag[name] = i
			if _, ok := SettingForFlag(name); !ok {
				t.Errorf("equivalence %d names the flag -%s, which no row describes", i, name)
			}
		}
		if (eq.Notes.En == "") != (eq.Notes.Es == "") {
			t.Errorf("equivalence %d has a note in one language only: %+v", i, eq.Notes)
		}
	}
	return seen, rowOfVariable, rowOfFlag
}

// TestFlagUsage_ReturnsTheRowsHelpText covers the three ways a registration
// reads its help text: a plain row, a row found by its short spelling, and a
// row whose text names a platform value the caller fills in.
func TestFlagUsage_ReturnsTheRowsHelpText(t *testing.T) {
	help, _ := SettingForFlag("help")
	transport, _ := SettingForFlag("transport")
	cases := []struct {
		name string
		flag string
		args []any
		want string
	}{
		{name: "plain", flag: "help", want: help.Usage},
		{name: "short spelling", flag: "h", want: help.Usage},
		{name: "platform value", flag: "transport", args: []any{"/dev/null"}, want: strings.Replace(transport.Usage, "%s", "/dev/null", 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FlagUsage(tc.flag, tc.args...); got != tc.want {
				t.Errorf("FlagUsage(%q) = %q, want %q", tc.flag, got, tc.want)
			}
		})
	}
	if !strings.Contains(transport.Usage, "%s") {
		t.Error("the transport row's help text names no platform value, so this test proves nothing about the arguments")
	}
}

// TestFlagUsage_UnknownFlag_Panics pins the failure of a registration the
// table has no row for: it stops the program at startup, naming the row to
// add, rather than registering a flag with no help text.
func TestFlagUsage_UnknownFlag_Panics(t *testing.T) {
	defer func() {
		recovered := recover()
		message, _ := recovered.(string)
		if !strings.Contains(message, "-no-such-flag") {
			t.Errorf("FlagUsage of an unknown flag recovered %v, want a panic naming the flag", recovered)
		}
	}()
	FlagUsage("no-such-flag")
	t.Error("FlagUsage of an unknown flag returned")
}

// TestSettingsLookups_FindTheirRows covers the lookups the generator and
// cmd/server use, and that none of them finds anything for an empty name.
func TestSettingsLookups_FindTheirRows(t *testing.T) {
	if row, ok := SettingForVariable("GITLAB_MCP_TOOL_SURFACE"); !ok || row.Flag != "tool-surface" {
		t.Errorf("SettingForVariable(GITLAB_MCP_TOOL_SURFACE) = %+v, %v", row, ok)
	}
	if row, ok := SettingForFlag("revalidate-interval"); !ok || row.Variable != "GITLAB_MCP_SESSION_REVALIDATE_INTERVAL" {
		t.Errorf("SettingForFlag(revalidate-interval) = %+v, %v", row, ok)
	}
	for name, lookup := range map[string]func(string) (Setting, bool){"SettingForFlag": SettingForFlag, "SettingForVariable": SettingForVariable} {
		t.Run(name, func(t *testing.T) {
			if row, ok := lookup(""); ok {
				t.Errorf("%s(\"\") found %+v", name, row)
			}
			if row, ok := lookup("NO_SUCH"); ok {
				t.Errorf("%s(NO_SUCH) found %+v", name, row)
			}
		})
	}
	if section, ok := CLISectionOf("telemetry"); !ok || section != CLITelemetry {
		t.Errorf("CLISectionOf(telemetry) = %q, %v", section, ok)
	}
	if section, ok := CLISectionOf("no-such-flag"); ok {
		t.Errorf("CLISectionOf(no-such-flag) = %q", section)
	}
	backed := SettingsInCLISection(CLIEnvBacked)
	if len(backed) == 0 || backed[0].Flag != cliLayout[1].Flags[0] {
		t.Errorf("SettingsInCLISection(env-backed) = %+v, want the rows of %v in order", backed, cliLayout[1].Flags)
	}
}

// TestSettingsInCLISection_AFlagWithNoRow_IsLeftOut verifies that a flag a
// table lists and no row describes is left out rather than returned as a row
// with no name, which the reference would print as an empty line. No compiled
// table lists one ([TestSettingsTable_EveryFlagIsInOneCLITable]), so the table
// read here is the test's own.
func TestSettingsInCLISection_AFlagWithNoRow_IsLeftOut(t *testing.T) {
	previous := cliLayout
	t.Cleanup(func() { cliLayout = previous })
	cliLayout = []CLIGroup{{Section: CLIGeneral, Flags: []string{"help", "no-such-flag", "transport"}}}

	var flags []string
	for _, row := range SettingsInCLISection(CLIGeneral) {
		flags = append(flags, row.Flag)
	}
	if want := []string{"help", "transport"}; !slices.Equal(flags, want) {
		t.Errorf("SettingsInCLISection(general) lists %q, want %q", flags, want)
	}
}

// TestCLISection_HTTPOnly_IsTheHTTPModeTables pins which tables a stdio
// server reads: the first three, and none of the HTTP mode ones.
func TestCLISection_HTTPOnly_IsTheHTTPModeTables(t *testing.T) {
	for _, group := range cliLayout {
		t.Run(string(group.Section), func(t *testing.T) {
			want := strings.HasPrefix(string(group.Section), "http-")
			if got := group.Section.HTTPOnly(); got != want {
				t.Errorf("HTTPOnly() = %v, want %v", got, want)
			}
		})
	}
}

// TestSettingsAccessors_HandOutCopies verifies that a caller of the three
// accessors that return the table's lists cannot change the table.
func TestSettingsAccessors_HandOutCopies(t *testing.T) {
	rows := Settings()
	rows[0].Variable = "MUTATED"
	layout := CLILayout()
	layout[0].Flags[0] = "mutated"
	equivalences := HTTPEquivalences()
	equivalences[0].Flags = append(equivalences[0].Flags[:0], "mutated")
	equivalences[0].Variables = append(equivalences[0].Variables[:0], "MUTATED")

	if settingsTable[0].Variable == "MUTATED" {
		t.Error("Settings() handed out the table's backing array")
	}
	if cliLayout[0].Flags[0] == "mutated" {
		t.Error("CLILayout() handed out a table's flag list")
	}
	if slices.Contains(httpEquivalences[0].Flags, "mutated") || slices.Contains(httpEquivalences[0].Variables, "MUTATED") {
		t.Error("HTTPEquivalences() handed out a row's lists")
	}
}
