// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// bash32_test.go holds every shell script of the repository to what the bash
// macOS ships, 3.2, reads differently from the one the Linux runners run the
// suites with. Both spellings it refuses pass there, and on macOS each stops
// a script with "unbound variable", one of them only under a locale whose
// character set is not ASCII, so the text is read rather than run.

package scripts

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/sourcewalk"
)

// neverEmpty is the comment, on the line above an array declared empty or
// from the arguments, that says why it holds something wherever it is read.
// The reason follows it.
const neverEmpty = "# never empty: "

var (
	// nameThenNonASCII is a variable written without braces right before a
	// character outside ASCII, whose first byte bash 3.2 takes as part of the
	// name.
	nameThenNonASCII = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)[^\x00-\x7F]`)
	// possiblyEmptyArray is an array declared empty or from the arguments.
	possiblyEmptyArray = regexp.MustCompile(`(?:^|[\s;])([A-Za-z_][A-Za-z0-9_]*)=\((?:"\$@")?\)`)
)

// bash32Problems names each line of a script that bash 3.2 reads otherwise
// than a later bash: a name running into a character outside ASCII, and an
// expansion of an array that may be empty, which bash before 4.4 calls
// unbound under set -u unless it is written ${A[@]+"${A[@]}"}. An array a
// neverEmpty comment accounts for is left alone.
func bash32Problems(script, content string) []string {
	lines := strings.Split(content, "\n")
	var arrays []string
	for i, line := range lines {
		if i > 0 && strings.HasPrefix(strings.TrimSpace(lines[i-1]), neverEmpty) {
			continue
		}
		for _, match := range possiblyEmptyArray.FindAllStringSubmatch(line, -1) {
			if !slices.Contains(arrays, match[1]) {
				arrays = append(arrays, match[1])
			}
		}
	}
	var problems []string
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		for _, match := range nameThenNonASCII.FindAllStringSubmatch(line, -1) {
			problems = append(problems, fmt.Sprintf("%s:%d: $%s runs into a character outside ASCII, which bash 3.2 reads as part of the name; write ${%[3]s}", script, i+1, match[1]))
		}
		for _, name := range arrays {
			all := "${" + name + "[@]"
			guarded := all + `+"` + all + `}"}`
			if strings.Contains(strings.ReplaceAll(line, guarded, ""), all) {
				problems = append(problems, fmt.Sprintf("%s:%d: %s may be empty, and bash 3.2 calls an empty array unbound under set -u; write %s, or say on the line above its declaration why it is %q",
					script, i+1, name, guarded, strings.TrimSpace(neverEmpty)+" <reason>"))
			}
		}
	}
	return problems
}

// TestBash32_EveryShellScript_AvoidsWhatItReadsDifferently reads every shell
// script of the repository, the dot-directory .github included.
func TestBash32_EveryShellScript_AvoidsWhatItReadsDifferently(t *testing.T) {
	root := rootPath(t)
	var scripts []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			name := entry.Name()
			if path != root && name != ".github" && (slices.Contains([]string{"node_modules", "dist", "plan"}, name) || sourcewalk.SkipDirBelowRoot(path)) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(entry.Name(), ".sh") {
			scripts = append(scripts, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the repository: %v", err)
	}
	for _, known := range []string{"scripts/install.sh", ".github/scripts/referrers-fallback-repair.sh", "test/e2e/scripts/wait-for-gitlab.sh"} {
		if !slices.Contains(scripts, rootPath(t, filepath.FromSlash(known))) {
			t.Errorf("the walk found %d scripts and not %s", len(scripts), known)
		}
	}
	for _, path := range scripts {
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("reading %s: %v", path, readErr)
		}
		relative, relErr := filepath.Rel(root, path)
		if relErr != nil {
			t.Fatalf("naming %s: %v", path, relErr)
		}
		for _, problem := range bash32Problems(filepath.ToSlash(relative), string(data)) {
			t.Error(problem)
		}
	}
}

// TestBash32Problems_Spellings_AreToldApart verifies what the check refuses
// and what it lets through, one script each.
func TestBash32Problems_Spellings_AreToldApart(t *testing.T) {
	for _, tc := range []struct {
		name, script, says string
	}{
		{name: "a name before an ellipsis", script: "echo \"Publishing $VERSION…\"\n", says: "s.sh:1: $VERSION runs into"},
		{name: "a braced name before an ellipsis", script: "echo \"Publishing ${VERSION}…\"\n"},
		{name: "a name apart from the character", script: "echo \"$VERSION … done\"\n"},
		{name: "a comment", script: "# $VERSION… is what is published\n"},
		{name: "an array declared empty", script: "A=()\necho \"${A[@]}\"\n", says: "s.sh:2: A may be empty"},
		{name: "an array of the arguments", script: "A=(\"$@\")\nfor a in \"${A[@]}\"; do :; done\n", says: "s.sh:2: A may be empty"},
		{name: "a local array", script: "f() {\n  local a=()\n  run \"${a[@]}\"\n}\n", says: "s.sh:3: a may be empty"},
		{name: "an array read before its declaration", script: "f() { run \"${A[@]}\"; }\nA=()\n", says: "s.sh:1: A may be empty"},
		{name: "a guarded expansion beside a bare one", script: "A=()\nrun ${A[@]+\"${A[@]}\"} \"${A[@]}\"\n", says: "s.sh:2: A may be empty"},
		{name: "a guarded expansion", script: "A=()\nrun ${A[@]+\"${A[@]}\"}\n"},
		{name: "a count", script: "A=()\n[ ${#A[@]} -eq 0 ]\n"},
		{name: "an array declared with elements", script: "A=(one)\nrun \"${A[@]}\"\n"},
		{name: "an array accounted for", script: "# never empty: filled below\nA=()\nrun \"${A[@]}\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(bash32Problems("s.sh", tc.script), "\n")
			if tc.says == "" && got != "" || !strings.Contains(got, tc.says) {
				t.Errorf("problems = %q, want %q", got, tc.says)
			}
		})
	}
}
