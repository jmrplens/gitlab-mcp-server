// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"regexp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// english and spanish are the two languages the pages are written in.
//
// They live in a file of their own, as cmd/gen_tool_reference's words do,
// because they are one table in two languages: the same fields in the same
// order with each language's words. Copy-paste detection, which normalizes
// string literals, reads the second as the first written again, and
// sonar-project.properties leaves this file out of it for that reason.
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
