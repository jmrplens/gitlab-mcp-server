// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/docgen"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/mcpsurface"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

const (
	// toolName names the flag set, so a usage message names this command
	// rather than the test binary that drove it.
	toolName = "gen_settings_reference"

	// regenerateHint is what a stale page tells its reader to run.
	regenerateHint = "make gen-settings-reference"
)

// osExit is a seam over os.Exit, so the exit code main hands the process is
// reachable from a test.
var osExit = os.Exit

// main writes the tables and the variable lists, or with -check reports the
// stale pages and files.
func main() {
	osExit(runMain(os.Args[1:], os.Stdout, os.Stderr, mcpsurface.ProjectRoot))
}

// runMain parses args, the command line with the program name removed, and
// returns the process exit code. The flag set is ContinueOnError, so a bad
// flag is an exit code rather than an os.Exit the seam never sees, and -h is
// the one parse failure that exits clean.
func runMain(args []string, stdout, stderr io.Writer, root func() (string, error)) int {
	fs := flag.NewFlagSet(toolName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	check := fs.Bool("check", false, "report the pages whose settings tables, and the generated Go files whose variable lists, differ from what the settings table generates, without writing them")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	dir, err := root()
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 1
	}
	if err = run(dir, sitePages(), goFiles(), *check, stdout); err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 1
	}
	return 0
}

// goFile is one Go source file this command writes whole: where it lives
// under the repository root, and what it holds now.
type goFile struct {
	path    string
	content []byte
}

// goFiles are the Go files the settings table generates: the variable lists
// internal/config reads through.
func goFiles() []goFile {
	return []goFile{{path: envNamesPath, content: renderEnvNames(config.Settings())}}
}

// run generates the tables of every page under root and writes the page, and
// writes every Go file whole, or under check compares each with the committed
// one. Everything is looked at before the run fails, so one run names every
// stale page and file.
func run(root string, pages []page, files []goFile, check bool, stdout io.Writer) error {
	var problems []string
	tables := 0
	for _, p := range pages {
		path := filepath.Join(root, filepath.FromSlash(p.path))
		existing, err := os.ReadFile(path) //#nosec G304 -- the page paths are compile-time constants under the repository root
		if err != nil {
			return fmt.Errorf("read %s: %w", p.path, err)
		}
		content, err := p.generate(string(docgen.NormalizeNewlines(existing)))
		if err != nil {
			return fmt.Errorf("%s: %w", p.path, err)
		}
		tables += len(p.regions)
		if writeErr := docgen.WriteOrCheck(path, []byte(content), check, regenerateHint); writeErr != nil {
			problems = append(problems, writeErr.Error())
		}
	}
	for _, f := range files {
		path := filepath.Join(root, filepath.FromSlash(f.path))
		if writeErr := docgen.WriteOrCheck(path, f.content, check, regenerateHint); writeErr != nil {
			problems = append(problems, writeErr.Error())
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	verb := "wrote"
	if check {
		verb = "checked"
	}
	fmt.Fprintf(stdout, "%s: %s %d tables on %d pages and %d Go files\n", toolName, verb, tables, len(pages), len(files))
	return nil
}
