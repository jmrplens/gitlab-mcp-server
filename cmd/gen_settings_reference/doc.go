// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_settings_reference writes the environment variable and
// command-line flag tables of the documentation site, in English and Spanish,
// and the variable lists internal/config reads through, from the settings
// table in internal/config (issues 1108 and 2043).
//
// # What it owns
//
// Not whole pages. The environment variable reference
// (site/src/content/docs/reference/environment.mdx) and the command-line
// reference (reference/cli.mdx), each with its twin under es/, keep their
// prose by hand; what this command writes is every table that lists a setting
// and the figures that count them. A table it owns follows a marker comment,
// written over three lines
//
//	{/*
//	generated:settings:env-connection (edit internal/config/settings_table.go, then run make gen-settings-reference)
//	*/}
//
// because on one line markdownlint reads the comment's asterisks as emphasis.
// Everything from the first table row after the marker to the first line that
// is not one is rewritten. A marker that is missing, written twice, outside a
// comment of its own or followed by no table stops the run, naming the page
// and the marker, rather than leaving a table nobody regenerates.
//
// What a cell says is the row's: the Default, Accepts and Effect text of a
// variable, the Description of a flag, the note of an HTTP mode equivalence,
// in the page's language. What a cell can derive is derived: the Transport
// column from which transport reads the variable, the Flag column from the
// flag and whether a stdio server reads it, the Type, Default and Variable
// columns of the command-line reference from the flag's registration as the
// table records it, which cmd/server holds to the registered flags.
//
// # The variable lists
//
// It also writes one Go file whole, internal/config/env_names_gen.go (issue
// 2043): the two lists internal/config reads through, prefixedNames (every
// GITLAB_MCP_ variable a row names, GITLAB_MCP_ENV_FILE aside) and
// httpOnlyNames (every variable whose row says only HTTP mode reads it), each
// without the prefix and in name order. The file opens with the copyright and
// license header and the line Go's tools read as generated, and holds the
// lists as literals of string constants, the form the tenancy gate (G14 of
// cmd/audit_tenancy) folds prefixedNames out of by its package and name. What
// each list decides is explained in internal/config/env_name.go, beside the
// code that reads it.
//
// # Usage
//
//	go run ./cmd/gen_settings_reference/          # write the tables and the lists
//	go run ./cmd/gen_settings_reference/ -check   # report the stale pages and files
//
// make gen-settings-reference and make check-settings-reference run the two.
// The check is a freshness gate: CI defers it on a stacked layer, like every
// gate that compares a committed artifact. internal/config's
// TestSettingsTable_IsTheVariableListsGetenvReads is not deferred, so a row
// changed without regenerating the lists still fails in its own layer.
package main
