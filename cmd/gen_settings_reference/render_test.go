// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// TestReplaceRegion_RewritesOnlyTheTableAfterTheMarker covers the region
// rule: the table after the marker is replaced up to the first line that is
// not a row, and the lines on either side stay as they were.
func TestReplaceRegion_RewritesOnlyTheTableAfterTheMarker(t *testing.T) {
	lines := strings.Split("before\n"+markerComment("x")+"\n\n| old |\n| --- |\n| row |\nafter\n| other |", "\n")
	got, err := replaceRegion(lines, "x", "| new |\n| --- |\n")
	if err != nil {
		t.Fatalf("replaceRegion: %v", err)
	}
	want := "before\n" + markerComment("x") + "\n\n| new |\n| --- |\nafter\n| other |"
	if strings.Join(got, "\n") != want {
		t.Errorf("replaceRegion gave\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}
}

// TestReplaceRegion_ATableThatEndsThePage_IsReplacedToTheEnd covers a page
// whose last line is a row of the table: every row goes, and nothing follows.
func TestReplaceRegion_ATableThatEndsThePage_IsReplacedToTheEnd(t *testing.T) {
	lines := strings.Split(markerComment("x")+"\n\n| old |\n| --- |\n| row |", "\n")
	got, err := replaceRegion(lines, "x", "| new |\n| --- |\n")
	if err != nil {
		t.Fatalf("replaceRegion: %v", err)
	}
	if want := markerComment("x") + "\n\n| new |\n| --- |"; strings.Join(got, "\n") != want {
		t.Errorf("replaceRegion gave\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}
}

// TestReplaceRegion_RefusesAMarkerItCannotTrust covers each shape of a
// marker the command refuses rather than guess at.
func TestReplaceRegion_RefusesAMarkerItCannotTrust(t *testing.T) {
	m := markerComment("x")
	for _, tc := range []struct {
		name, page, says string
	}{
		{name: "missing", page: "| a |\n| - |", says: "no line is the marker of x"},
		{name: "written twice", page: m + "\n\n| a |\n" + m + "\n\n| b |", says: "written twice, on lines 2 and 7"},
		{name: "no blank line", page: m + "\n| a |", says: "is not followed by a blank line and a table"},
		{name: "no table", page: m + "\n\nprose", says: "is not followed by a blank line and a table"},
		{name: "at the end", page: "text\n" + m, says: "is not followed by a blank line and a table"},
		{name: "another marker's id", page: markerComment("y") + "\n\n| a |", says: "no line is the marker of x"},
		{name: "text outside a comment", page: marker("x") + "\n\n| a |", says: "is not a comment of its own"},
		{name: "comment not closed", page: commentOpen + "\n" + marker("x") + "\n\n| a |", says: "is not a comment of its own"},
		{name: "comment not opened", page: "text\n" + marker("x") + "\n" + commentClose + "\n\n| a |", says: "is not a comment of its own"},
		{name: "the page ends at the marker", page: commentOpen + "\n" + marker("x"), says: "is not a comment of its own"},
		{name: "text where the blank line goes", page: m + "\nprose\n| a |", says: "is not followed by a blank line and a table"},
		{name: "on one line", page: commentOpen + marker("x") + commentClose + "\n\n| a |", says: "no line is the marker of x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := replaceRegion(strings.Split(tc.page, "\n"), "x", "| t |\n")
			if err == nil || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("replaceRegion returned %v, want an error saying %q", err, tc.says)
			}
		})
	}
}

// TestGenerate_Figure_MustBeStatedOnce covers the figures: one statement is
// rewritten, and none or two stop the run, since either means the page no
// longer says what the generator thinks it says.
func TestGenerate_Figure_MustBeStatedOnce(t *testing.T) {
	f := statedFigure{pattern: regexp.MustCompile(`[0-9]+ flags`), text: "7 flags"}
	p := page{figures: []statedFigure{f}}
	for _, tc := range []struct {
		name, content, want, says string
	}{
		{name: "once", content: "has 3 flags here", want: "has 7 flags here"},
		{name: "never", content: "has flags", says: "stated 0 times"},
		{name: "twice", content: "3 flags and 4 flags", says: "stated 2 times"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := p.generate(tc.content)
			if tc.says != "" {
				if err == nil || !strings.Contains(err.Error(), tc.says) {
					t.Errorf("generate returned %v, want an error saying %q", err, tc.says)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("generate = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// TestCountSettings_CountsEveryFlagOnce holds the figures to the table: every
// flag a row names, a short spelling included, falls in exactly one group,
// and every GITLAB_MCP_ variable is counted.
func TestCountSettings_CountsEveryFlagOnce(t *testing.T) {
	flags, variables := 0, 0
	for _, row := range config.Settings() {
		if row.Flag != "" {
			flags++
		}
		if row.ShortFlag != "" {
			flags++
		}
		if strings.HasPrefix(row.Variable, config.EnvPrefix) {
			variables++
		}
	}
	c := countSettings()
	if c.total() != flags {
		t.Errorf("the figures count %d flags, the settings table names %d", c.total(), flags)
	}
	if c.variables != variables {
		t.Errorf("the figures count %d variables, the settings table names %d", c.variables, variables)
	}
	if c.general == 0 || c.envBacked == 0 || c.telemetry == 0 || c.http == 0 {
		t.Errorf("a group counts no flag: %+v", c)
	}
}

// TestLanguages_RenderTheirOwnWords covers the cells the generator derives,
// in each language: a page in one language must not carry the other's words.
func TestLanguages_RenderTheirOwnWords(t *testing.T) {
	for _, tc := range []struct {
		name               string
		lang               language
		header, both, none string
	}{
		{name: "english", lang: english, header: "| Variable", both: " (both)", none: "None"},
		{name: "spanish", lang: spanish, header: "| Variable", both: " (ambos)", none: "Ninguno"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := envTable(tc.lang, config.EnvTransportLimits)
			if !strings.HasPrefix(env, tc.header) {
				t.Errorf("the table opens %q", env[:min(len(env), 40)])
			}
			if !strings.Contains(env, tc.both) {
				t.Errorf("the transport limits table carries no flag read by both transports, marked %q", tc.both)
			}
			row := config.Setting{Variable: "GITLAB_MCP_X"}
			if got := envFlagCell(tc.lang, row); got != tc.none {
				t.Errorf("a variable without a flag reads %q, want %q", got, tc.none)
			}
			row.NoFlagOnPurpose = true
			if got := envFlagCell(tc.lang, row); got != tc.lang.noFlagOnPurpose {
				t.Errorf("a variable without a flag on purpose reads %q", got)
			}
			// No table says who reads a flag none of them lists.
			if got := envFlagCell(tc.lang, config.Setting{Flag: "no-such-flag"}); got != "`--no-such-flag`" {
				t.Errorf("a flag no command-line table lists reads %q, want it unmarked", got)
			}
			if cli := cliTable(tc.lang, config.CLIGeneral); !strings.Contains(cli, "`-h`, `--help`") {
				t.Errorf("the general flags table does not spell -h beside --help:\n%s", cli)
			}
			if eq := equivalenceTable(tc.lang); !strings.Contains(eq, tc.lang.eqNoFlag) {
				t.Errorf("the equivalences carry no variable without a flag, spelled %q", tc.lang.eqNoFlag)
			}
		})
	}
}

// TestSitePages_AreTheFourReferencePages pins what the command owns, so a
// page dropped from the list is a failing test rather than a page nobody
// regenerates.
func TestSitePages_AreTheFourReferencePages(t *testing.T) {
	want := map[string]int{
		"site/src/content/docs/reference/environment.mdx":    len(config.EnvSections()) + 1,
		"site/src/content/docs/reference/cli.mdx":            len(config.CLILayout()),
		"site/src/content/docs/es/reference/environment.mdx": len(config.EnvSections()) + 1,
		"site/src/content/docs/es/reference/cli.mdx":         len(config.CLILayout()),
	}
	pages := sitePages()
	if len(pages) != len(want) {
		t.Fatalf("%d pages, want %d", len(pages), len(want))
	}
	for _, p := range pages {
		t.Run(p.path, func(t *testing.T) {
			regions, ok := want[p.path]
			if !ok {
				t.Fatalf("the command writes %s, which is not one of the reference pages", p.path)
			}
			if len(p.regions) != regions || len(p.figures) != 1 {
				t.Errorf("%d tables and %d figures, want %d and 1", len(p.regions), len(p.figures), regions)
			}
		})
	}
}
