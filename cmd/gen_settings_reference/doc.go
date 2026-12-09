// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_settings_reference writes the environment variable and
// command-line flag tables of the documentation site, in English and Spanish,
// from the settings table in internal/config (issue 1108).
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
// # Usage
//
//	go run ./cmd/gen_settings_reference/          # write the tables
//	go run ./cmd/gen_settings_reference/ -check   # report the stale pages
//
// make gen-settings-reference and make check-settings-reference run the two.
// The check is a freshness gate: CI defers it on a stacked layer, like every
// gate that compares a committed artifact.
package main
