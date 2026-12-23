// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/docgen"
)

const (
	defaultRoot          = "."
	statPathErrorFormat  = "stat %s: %w"
	writeStdoutErrorText = "write stdout: %w"
)

// options describes the resolved CLI flags and positional arguments for
// [run].
//
// root is the repository root containing README.md, docs/ and the site
// content. check enables
// non-mutating CI mode that fails when any table would change. paths is
// the list of explicit files or directories to format; it falls back to
// {"README.md", "docs", "site/src/content/docs"} when empty.
type options struct {
	root  string
	check bool
	paths []string
	// pathsAreDefaults reports that paths came from defaultPaths rather than
	// the command line, which is what makes a missing entry skippable.
	pathsAreDefaults bool
}

// osExit is os.Exit behind a variable, so a test can drive main and read the
// status it asks the process to exit with; the sibling commands keep the same
// seam. It is worth a seam here because the status is the whole of what
// `make audit-docs` reads from `--check`: a main that reported a stale tree
// and exited zero would leave that gate green with nothing else to notice.
var osExit = os.Exit

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		osExit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	opts, err := parseOptions(args)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(opts.root)
	if err != nil {
		return fmt.Errorf("resolve root %s: %w", opts.root, err)
	}
	opts.root = root

	rootFS, err := os.OpenRoot(opts.root)
	if err != nil {
		return fmt.Errorf("open root %s: %w", opts.root, err)
	}
	defer rootFS.Close()

	files, err := discoverMarkdownFiles(rootFS, opts.root, opts.paths, opts.pathsAreDefaults)
	if err != nil {
		return err
	}

	changed := make([]string, 0)
	for _, file := range files {
		var fileChanged bool
		fileChanged, err = formatMarkdownTableFile(rootFS, file, opts.check)
		if err != nil {
			return err
		}
		if fileChanged {
			changed = append(changed, displayPath(file))
		}
	}

	if opts.check {
		if len(changed) > 0 {
			return fmt.Errorf("markdown tables are out of date in %d file(s): %s", len(changed), strings.Join(changed, ", "))
		}
		return writeStdout(stdout, "Markdown tables are up to date")
	}

	if len(changed) == 0 {
		return writeStdout(stdout, "Markdown tables already formatted")
	}
	if _, writeErr := fmt.Fprintf(stdout, "Formatted Markdown tables in %d file(s):\n", len(changed)); writeErr != nil {
		return fmt.Errorf(writeStdoutErrorText, writeErr)
	}
	for _, file := range changed {
		if _, writeErr := fmt.Fprintf(stdout, "- %s\n", file); writeErr != nil {
			return fmt.Errorf(writeStdoutErrorText, writeErr)
		}
	}
	return nil
}

func writeStdout(stdout io.Writer, message string) error {
	if _, err := fmt.Fprintln(stdout, message); err != nil {
		return fmt.Errorf(writeStdoutErrorText, err)
	}
	return nil
}

func parseOptions(args []string) (options, error) {
	flags := flag.NewFlagSet("format_md_tables", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	opts := options{}
	flags.StringVar(&opts.root, "root", defaultRoot, "repository root containing README.md, docs/ and site/src/content/docs")
	flags.BoolVar(&opts.check, "check", false, "fail if any Markdown table needs formatting")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	opts.paths = flags.Args()
	if len(opts.paths) == 0 {
		opts.paths = defaultPaths
		opts.pathsAreDefaults = true
	}
	return opts, nil
}

// defaultPaths are the trees formatted when the caller names none.
var defaultPaths = []string{"README.md", "docs", "site/src/content/docs"}

func discoverMarkdownFiles(rootFS *os.Root, root string, paths []string, optional bool) ([]string, error) {
	files := make([]string, 0)
	for _, item := range paths {
		discovered, err := markdownFilesForInput(rootFS, root, item)
		if err != nil {
			// A default path that is not present is skipped rather than
			// fatal: the defaults describe this repository's layout, and a
			// checkout without the documentation site should still be able to
			// format its Markdown. A path the caller named explicitly still
			// errors, so a typo never passes silently.
			if optional && errors.Is(err, iofs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		files = append(files, discovered...)
	}
	sort.Slice(files, func(i, j int) bool {
		return filepath.ToSlash(files[i]) < filepath.ToSlash(files[j])
	})
	return files, nil
}

func markdownFilesForInput(rootFS *os.Root, root, item string) ([]string, error) {
	rel, err := resolveInputPath(root, item)
	if err != nil {
		return nil, err
	}
	info, err := rootFS.Stat(rel)
	if err != nil {
		return nil, fmt.Errorf(statPathErrorFormat, item, err)
	}
	if info.IsDir() {
		return markdownFilesInDir(rootFS, rel, item)
	}
	if !isMarkdownFile(rel) {
		return nil, nil
	}
	return []string{rel}, nil
}

// isMarkdownFile reports whether name is a file this command formats. The Astro
// site authors its pages as .mdx, and its tables were previously aligned by
// hand because the walk only matched .md; the pipe-table syntax is identical in
// both, so they are treated alike.
func isMarkdownFile(name string) bool {
	ext := filepath.Ext(name)
	return strings.EqualFold(ext, ".md") || strings.EqualFold(ext, ".mdx")
}

func markdownFilesInDir(rootFS *os.Root, rel, item string) ([]string, error) {
	files := make([]string, 0)
	walkErr := iofs.WalkDir(rootFS.FS(), filepath.ToSlash(rel), func(path string, entry iofs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !isMarkdownFile(entry.Name()) {
			return err
		}
		relPath := filepath.FromSlash(path)
		fileInfo, statErr := rootFS.Stat(relPath)
		if statErr != nil {
			return fmt.Errorf(statPathErrorFormat, relPath, statErr)
		}
		if !fileInfo.IsDir() {
			files = append(files, relPath)
		}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("walk %s: %w", item, walkErr)
	}
	return files, nil
}

func resolveInputPath(root, item string) (string, error) {
	path := item
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, item)
	}
	path = filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", item, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %s escapes root %s", item, root)
	}
	return rel, nil
}

func formatMarkdownTableFile(rootFS *os.Root, path string, check bool) (bool, error) {
	content, err := rootFS.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	formatted, changed := docgen.FormatMarkdownTables(string(content))
	if !changed || check {
		return changed, nil
	}
	// The file is the one just read, and writing to a file that exists keeps
	// its mode: the one given here is only for a file it would create.
	writeErr := rootFS.WriteFile(path, []byte(formatted), 0o600)
	if writeErr != nil {
		return false, fmt.Errorf("write %s: %w", path, writeErr)
	}
	return true, nil
}

func displayPath(path string) string {
	return filepath.ToSlash(path)
}
