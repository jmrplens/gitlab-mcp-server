// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/docgen"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// language is the vocabulary a page is generated in: its table headers and
// the words of the cells this command derives rather than reads from a row.
type language struct {
	// pick chooses the page's half of a row's text.
	pick func(config.Text) string

	envHeader []string
	cliHeader []string
	eqHeader  []string

	// transport spells the Transport column.
	transport map[config.Transport]string
	// bothSuffix follows a flag a stdio server reads too.
	bothSuffix string
	// noFlag and noFlagOnPurpose fill the Flag column of a variable without
	// one.
	noFlag          string
	noFlagOnPurpose string

	// eqNoVariable and eqNoFlag fill an equivalence without one.
	eqNoVariable string
	eqNoFlag     string

	// cliEmpty is the Default column of a flag registered with "", cliNone
	// the Variable column of one without a variable, and cliSets the word
	// before the variable a flag writes.
	cliEmpty string
	cliNone  string
	cliSets  string

	// variableFigure and flagFigure find and write the sentences that count
	// the settings; each must match exactly one place on its page.
	variableFigure figure
	flagFigure     figure
}

// figure is a count the prose states, rewritten from the table.
type figure struct {
	pattern *regexp.Regexp
	render  func(counts) string
}

// counts are the figures the pages state about the table.
type counts struct {
	// variables is the number of GITLAB_MCP_ variables.
	variables int
	// general, envBacked, telemetry and http are the flags of each group
	// the command-line reference names, a short spelling counted as a flag.
	general, envBacked, telemetry, http int
}

// total is every flag the binary defines.
func (c counts) total() int { return c.general + c.envBacked + c.telemetry + c.http }

// english and spanish are the two languages the pages are written in.
//
//nolint:dupl // the two are the same fields with each language's words, which is what a language is; a field one of them misses is a compile error rather than a page that drifts
var english = language{
	pick:            func(t config.Text) string { return t.En },
	envHeader:       []string{"Variable", "Default", "Accepts", "Transport", "Flag", "What it does"},
	cliHeader:       []string{"Flag", "Type", "Default", "Variable", "Description"},
	eqHeader:        []string{"Variable", "Flag", "Notes"},
	transport:       map[config.Transport]string{config.TransportBoth: "Both", config.TransportStdio: "stdio", config.TransportHTTP: "HTTP"},
	bothSuffix:      " (both)",
	noFlag:          "None",
	noFlagOnPurpose: "None, on purpose",
	eqNoVariable:    "None",
	eqNoFlag:        "None",
	cliEmpty:        "_(empty)_",
	cliNone:         "_none_",
	cliSets:         "Sets",
	variableFigure: figure{
		pattern: regexp.MustCompile("the \\d+ `GITLAB_MCP_\\*` settings"),
		render:  func(c counts) string { return fmt.Sprintf("the %d `GITLAB_MCP_*` settings", c.variables) },
	},
	flagFigure: figure{
		pattern: regexp.MustCompile(`\*\*[0-9]+ flags in four groups\*\*: [0-9]+ general flags, [0-9]+ environment-backed flags, [0-9]+ telemetry flags, and [0-9]+ flags read only in HTTP mode`),
		render: func(c counts) string {
			return fmt.Sprintf("**%d flags in four groups**: %d general flags, %d environment-backed flags, %d telemetry flags, and %d flags read only in HTTP mode",
				c.total(), c.general, c.envBacked, c.telemetry, c.http)
		},
	},
}

//nolint:dupl // see english: the same fields with Spanish words
var spanish = language{
	pick:            func(t config.Text) string { return t.Es },
	envHeader:       []string{"Variable", "Predeterminado", "Acepta", "Transporte", "Flag", "Qué hace"},
	cliHeader:       []string{"Flag", "Tipo", "Predeterminado", "Variable", "Descripción"},
	eqHeader:        []string{"Variable", "Flag", "Notas"},
	transport:       map[config.Transport]string{config.TransportBoth: "Ambos", config.TransportStdio: "stdio", config.TransportHTTP: "HTTP"},
	bothSuffix:      " (ambos)",
	noFlag:          "Ninguno",
	noFlagOnPurpose: "Ninguno, a propósito",
	eqNoVariable:    "Ninguna",
	eqNoFlag:        "Ninguno",
	cliEmpty:        "_(vacío)_",
	cliNone:         "_ninguna_",
	cliSets:         "Fija",
	variableFigure: figure{
		pattern: regexp.MustCompile("los \\d+ ajustes `GITLAB_MCP_\\*`"),
		render:  func(c counts) string { return fmt.Sprintf("los %d ajustes `GITLAB_MCP_*`", c.variables) },
	},
	flagFigure: figure{
		pattern: regexp.MustCompile(`\*\*[0-9]+ flags en cuatro grupos\*\*: [0-9]+ flags generales, [0-9]+ flags respaldados por variables de entorno, [0-9]+ flags de telemetría y [0-9]+ flags que solo se leen en modo HTTP`),
		render: func(c counts) string {
			return fmt.Sprintf("**%d flags en cuatro grupos**: %d flags generales, %d flags respaldados por variables de entorno, %d flags de telemetría y %d flags que solo se leen en modo HTTP",
				c.total(), c.general, c.envBacked, c.telemetry, c.http)
		},
	},
}

// region is one table a page owns: the marker it follows and how to render
// it in a language.
type region struct {
	id     string
	render func(language) string
}

// page is one page this command writes the tables of.
type page struct {
	path    string
	lang    language
	regions []region
	figures []statedFigure
}

// sitePages are the four pages: the environment variable and command-line
// references, each in English and Spanish.
func sitePages() []page {
	tally := countSettings()
	pages := make([]page, 0, 4)
	for _, lang := range []struct {
		dir string
		l   language
	}{{"", english}, {"es/", spanish}} {
		pages = append(pages,
			page{
				path:    "site/src/content/docs/" + lang.dir + "reference/environment.mdx",
				lang:    lang.l,
				regions: envRegions(),
				figures: []statedFigure{state(lang.l.variableFigure, tally)},
			},
			page{
				path:    "site/src/content/docs/" + lang.dir + "reference/cli.mdx",
				lang:    lang.l,
				regions: cliRegions(),
				figures: []statedFigure{state(lang.l.flagFigure, tally)},
			},
		)
	}
	return pages
}

// statedFigure is a figure with its text written: where the page states it,
// and what it states now.
type statedFigure struct {
	pattern *regexp.Regexp
	text    string
}

// state writes f with the counts c.
func state(f figure, c counts) statedFigure {
	return statedFigure{pattern: f.pattern, text: f.render(c)}
}

// countSettings counts what the figures state.
func countSettings() counts {
	var c counts
	for _, row := range config.Settings() {
		if strings.HasPrefix(row.Variable, config.EnvPrefix) {
			c.variables++
		}
	}
	for _, group := range config.CLILayout() {
		n := 0
		for _, name := range group.Flags {
			n++
			if row, ok := config.SettingForFlag(name); ok && row.ShortFlag != "" {
				n++
			}
		}
		switch group.Section {
		case config.CLIGeneral:
			c.general += n
		case config.CLIEnvBacked:
			c.envBacked += n
		case config.CLITelemetry:
			c.telemetry += n
		default:
			c.http += n
		}
	}
	return c
}

// envRegions are the environment reference's tables: one per section, then
// the HTTP mode equivalents.
func envRegions() []region {
	var regions []region
	for _, section := range config.EnvSections() {
		regions = append(regions, region{id: "env-" + string(section), render: func(l language) string { return envTable(l, section) }})
	}
	return append(regions, region{id: "env-equivalences", render: equivalenceTable})
}

// cliRegions are the command-line reference's tables, one per section.
func cliRegions() []region {
	var regions []region
	for _, group := range config.CLILayout() {
		regions = append(regions, region{id: "cli-" + string(group.Section), render: func(l language) string { return cliTable(l, group.Section) }})
	}
	return regions
}

// envTable renders the variables of one section of the environment
// reference.
func envTable(l language, section config.EnvSection) string {
	var rows [][]string
	for _, row := range config.Settings() {
		if row.Variable == "" || row.EnvSection != section {
			continue
		}
		rows = append(rows, []string{
			code(row.Variable),
			l.pick(row.Default),
			l.pick(row.Accepts),
			l.transport[row.Transport],
			envFlagCell(l, row),
			l.pick(row.Effect),
		})
	}
	return docgen.RenderMarkdownTable(l.envHeader, nil, rows)
}

// envFlagCell is the environment reference's Flag column: the flag, marked
// when a stdio server reads it too, or why there is none.
func envFlagCell(l language, row config.Setting) string {
	if row.Flag == "" {
		if row.NoFlagOnPurpose {
			return l.noFlagOnPurpose
		}
		return l.noFlag
	}
	cell := code("--" + row.Flag)
	if section, ok := config.CLISectionOf(row.Flag); ok && !section.HTTPOnly() {
		cell += l.bothSuffix
	}
	return cell
}

// equivalenceTable renders the HTTP mode equivalents.
func equivalenceTable(l language) string {
	var rows [][]string
	for _, eq := range config.HTTPEquivalences() {
		variables := l.eqNoVariable
		if len(eq.Variables) > 0 {
			variables = codeList(eq.Variables, "")
		}
		flags := l.eqNoFlag
		if len(eq.Flags) > 0 {
			flags = codeList(eq.Flags, "--")
		}
		rows = append(rows, []string{variables, flags, l.pick(eq.Notes)})
	}
	return docgen.RenderMarkdownTable(l.eqHeader, nil, rows)
}

// cliTable renders the flags of one section of the command-line reference.
func cliTable(l language, section config.CLISection) string {
	var rows [][]string
	for _, row := range config.SettingsInCLISection(section) {
		flagCell := code("--" + row.Flag)
		if row.ShortFlag != "" {
			flagCell = code("-"+row.ShortFlag) + ", " + flagCell
		}
		defaultCell := l.cliEmpty
		if row.FlagDefault != "" {
			defaultCell = code(row.FlagDefault)
		}
		variableCell := l.cliNone
		switch {
		case row.Variable != "" && row.FlagWritesVariable:
			variableCell = l.cliSets + " " + code(row.Variable)
		case row.Variable != "":
			variableCell = code(row.Variable)
		}
		rows = append(rows, []string{flagCell, row.FlagType, defaultCell, variableCell, l.pick(row.Description)})
	}
	return docgen.RenderMarkdownTable(l.cliHeader, nil, rows)
}

// code writes s as inline code.
func code(s string) string { return "`" + s + "`" }

// codeList writes each name as inline code with prefix before it, separated
// by commas.
func codeList(names []string, prefix string) string {
	cells := make([]string, len(names))
	for i, name := range names {
		cells[i] = code(prefix + name)
	}
	return strings.Join(cells, ", ")
}

const (
	// commentOpen and commentClose are the lines a marker's text sits
	// between. The comment spans three lines because on one line markdownlint
	// reads its asterisks as emphasis: MD037 when a space sits inside them,
	// and MD049 on a page whose other emphasis is written with underscores,
	// which the reference pages' "_(empty)_" defaults are, when none does.
	commentOpen  = "{/*"
	commentClose = "*/}"
)

// marker is the text of the comment a region's table follows, the line
// between [commentOpen] and [commentClose].
func marker(id string) string {
	return "generated:settings:" + id + " (edit internal/config/settings_table.go, then run " + regenerateHint + ")"
}

// markerComment is the whole comment a region's table follows, as the page
// writes it.
func markerComment(id string) string {
	return commentOpen + "\n" + marker(id) + "\n" + commentClose
}

// generate rewrites every table and figure the page owns in content and
// returns the page.
func (p page) generate(content string) (string, error) {
	lines := strings.Split(content, "\n")
	for _, r := range p.regions {
		var err error
		lines, err = replaceRegion(lines, r.id, r.render(p.lang))
		if err != nil {
			return "", err
		}
	}
	out := strings.Join(lines, "\n")
	for _, f := range p.figures {
		matches := f.pattern.FindAllStringIndex(out, -1)
		if len(matches) != 1 {
			return "", fmt.Errorf("the figure %q is stated %d times on the page, want once", f.pattern, len(matches))
		}
		out = out[:matches[0][0]] + f.text + out[matches[0][1]:]
	}
	return out, nil
}

// replaceRegion replaces the table after the marker of id with table: the
// marker comment, one blank line, then every line up to the first one that
// is not a table row.
func replaceRegion(lines []string, id, table string) ([]string, error) {
	want := marker(id)
	at := -1
	for i, line := range lines {
		if line != want {
			continue
		}
		if at >= 0 {
			return nil, fmt.Errorf("the marker of %s is written twice, on lines %d and %d", id, at+1, i+1)
		}
		at = i
	}
	if at < 0 {
		return nil, fmt.Errorf("no line is the marker of %s; write\n%s\nabove the table", id, markerComment(id))
	}
	if at == 0 || lines[at-1] != commentOpen || at+1 >= len(lines) || lines[at+1] != commentClose {
		return nil, fmt.Errorf("the marker of %s on line %d is not a comment of its own, a %s line above it and a %s line below", id, at+1, commentOpen, commentClose)
	}
	start := at + 3
	if start >= len(lines) || lines[at+2] != "" || !strings.HasPrefix(lines[start], "|") {
		return nil, fmt.Errorf("the marker of %s on line %d is not followed by a blank line and a table", id, at+1)
	}
	end := start
	for end < len(lines) && strings.HasPrefix(lines[end], "|") {
		end++
	}
	rendered := strings.Split(strings.TrimSuffix(table, "\n"), "\n")
	out := make([]string, 0, len(lines)-(end-start)+len(rendered))
	out = append(out, lines[:start]...)
	out = append(out, rendered...)
	return append(out, lines[end:]...), nil
}
