// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/fileheader"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// stagedRows are rows of every kind the two lists choose among: a prefixed
// variable both transports read, one only HTTP mode reads, the dotenv file's
// variable, a bare one, a variable only stdio reads and a flag without a
// variable. They are out of name order, so the lists' order is the
// generator's.
func stagedRows() []config.Setting {
	return []config.Setting{
		{Variable: "GITLAB_MCP_ZETA", Transport: config.TransportBoth},
		{Variable: "GITLAB_MCP_TRUSTED", Transport: config.TransportHTTP},
		{Variable: config.EnvFileVar, Transport: config.TransportBoth},
		{Variable: "GITLAB_URL", Transport: config.TransportStdio},
		{Variable: "GITLAB_MCP_ALPHA", Transport: config.TransportStdio},
		{Flag: "version"},
		{Variable: "GITLAB_MCP_AUTH", Transport: config.TransportHTTP},
	}
}

// listsOf parses src as a Go file and returns the string elements of each
// package-level composite literal it declares, by the variable's name.
func listsOf(t *testing.T, src []byte) (*ast.File, map[string][]string) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), envNamesPath, src, parser.ParseComments)
	if err != nil {
		t.Fatalf("the generated file does not parse: %v\n%s", err, src)
	}
	lists := map[string][]string{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			value := spec.(*ast.ValueSpec)
			lit := value.Values[0].(*ast.CompositeLit)
			var names []string
			for _, elt := range lit.Elts {
				name, unquoteErr := strconv.Unquote(elt.(*ast.BasicLit).Value)
				if unquoteErr != nil {
					t.Fatal(unquoteErr)
				}
				names = append(names, name)
			}
			lists[value.Names[0].Name] = names
		}
	}
	return file, lists
}

// TestRenderEnvNames_ListsTheRows_ByVariableAndTransport covers the file the
// staged rows generate: the prefixed list holds every GITLAB_MCP_ variable
// but the dotenv file's, the HTTP-only list every variable only HTTP mode
// reads, both without the prefix and in name order, and nothing else is
// declared.
func TestRenderEnvNames_ListsTheRows_ByVariableAndTransport(t *testing.T) {
	_, lists := listsOf(t, renderEnvNames(stagedRows()))
	want := map[string][]string{
		"prefixedNames": {"ALPHA", "AUTH", "TRUSTED", "ZETA"},
		"httpOnlyNames": {"AUTH", "TRUSTED"},
	}
	if len(lists) != len(want) {
		t.Errorf("the file declares %v, want exactly %v", lists, want)
	}
	for name, names := range want {
		t.Run(name, func(t *testing.T) {
			if !slices.Equal(lists[name], names) {
				t.Errorf("%s = %v, want %v", name, lists[name], names)
			}
		})
	}
}

// TestHTTPOnlyVariables_KeepsABareName_Whole covers a row only HTTP mode
// reads whose variable lacks the prefix: it stays on the list under its full
// name, so internal/config's tests name it rather than the generator dropping
// it.
func TestHTTPOnlyVariables_KeepsABareName_Whole(t *testing.T) {
	got := httpOnlyVariables([]config.Setting{{Variable: "BARE", Transport: config.TransportHTTP}})
	if !slices.Equal(got, []string{"BARE"}) {
		t.Errorf("httpOnlyVariables = %v, want [BARE]", got)
	}
}

// TestRenderEnvNames_OpensWithTheHeaders covers the file's opening: the
// copyright and license header every source file carries, then the line Go's
// tools read as generated, and the package clause of internal/config.
func TestRenderEnvNames_OpensWithTheHeaders(t *testing.T) {
	src := string(renderEnvNames(stagedRows()))
	if !strings.HasPrefix(src, fileheader.Go+envNamesHeader) {
		t.Errorf("the file opens\n%s\nwant it to open with the file header and\n%s", src[:min(len(src), 200)], envNamesHeader)
	}
	file, _ := listsOf(t, []byte(src))
	if !ast.IsGenerated(file) {
		t.Error("go/ast does not read the file as generated")
	}
	if file.Name.Name != "config" {
		t.Errorf("the file is in package %s, want config", file.Name.Name)
	}
}

// TestRenderEnvNames_EveryList_HasItsDocComment covers the doc comment of
// each list, which make check-godocs requires and which sends its reader to
// env_name.go.
func TestRenderEnvNames_EveryList_HasItsDocComment(t *testing.T) {
	file, _ := listsOf(t, renderEnvNames(stagedRows()))
	for _, decl := range file.Decls {
		gen := decl.(*ast.GenDecl)
		name := gen.Specs[0].(*ast.ValueSpec).Names[0].Name
		t.Run(name, func(t *testing.T) {
			doc := gen.Doc.Text()
			if !strings.HasPrefix(doc, name+" are ") || !strings.Contains(doc, "env_name.go") {
				t.Errorf("the doc comment of %s reads %q, want it to open with its name and send the reader to env_name.go", name, doc)
			}
		})
	}
}

// TestGoFiles_AreTheVariableLists covers the one Go file the command writes:
// the lists of the settings table as it is, at the path internal/config
// compiles.
func TestGoFiles_AreTheVariableLists(t *testing.T) {
	files := goFiles()
	if len(files) != 1 || files[0].path != envNamesPath {
		t.Fatalf("goFiles = %v, want the one file %s", files, envNamesPath)
	}
	_, lists := listsOf(t, files[0].content)
	if !slices.Equal(lists["prefixedNames"], config.PrefixedEnvNames()) {
		t.Errorf("the generated prefixedNames is %v; the compiled list is %v", lists["prefixedNames"], config.PrefixedEnvNames())
	}
}
