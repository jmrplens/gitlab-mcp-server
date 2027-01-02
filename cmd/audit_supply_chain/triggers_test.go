// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestCheckTriggers_Workflows_ReportsWhatRule9Refuses runs rule 9 over small
// workflows, one per case. The first case is the regression the rule exists
// for: auto-assign.yml triggered by pull_request_target while its condition
// still named pull_request, which skips the job on every pull request and
// reports success. Each case lists the fragments the problems must carry, one
// per problem, and an empty list means the workflow passes.
func TestCheckTriggers_Workflows_ReportsWhatRule9Refuses(t *testing.T) {
	cases := []struct {
		name     string
		workflow string
		want     []string
	}{
		{
			name: "condition naming an event the workflow is not triggered by",
			workflow: `
on:
  pull_request_target:
    types: [opened]
jobs:
  assign:
    if: github.event_name == 'pull_request'
    steps:
      - run: gh api --method POST /repos/o/r/issues/1/assignees
`,
			want: []string{"job assign tests github.event_name == 'pull_request'"},
		},
		{
			name: "condition naming the trigger",
			workflow: `
on:
  issues:
    types: [opened]
  pull_request_target:
    types: [opened]
jobs:
  assign:
    if: >-
      (github.event_name == 'issues' && github.event.issue.user.login != 'x') ||
      (github.event_name == "pull_request_target" && github.event.pull_request.user.login != 'x')
    steps:
      - run: gh api --method POST /repos/o/r/issues/1/assignees
`,
		},
		{
			name: "step condition naming an event the list form leaves out",
			workflow: `
on: [push, pull_request]
jobs:
  build:
    steps:
      - if: github.event_name == 'schedule'
        run: make all
`,
			want: []string{"job build step 1 tests github.event_name == 'schedule'"},
		},
		{
			name: "condition naming two events the workflow is not triggered by",
			workflow: `
on: push
jobs:
  build:
    if: github.event_name == 'schedule' || github.event_name == 'release'
    steps:
      - run: make all
`,
			want: []string{
				"job build tests github.event_name == 'schedule'",
				"job build tests github.event_name == 'release'",
			},
		},
		{
			name: "single event spelled as a string",
			workflow: `
on: push
jobs:
  build:
    if: github.event_name == 'push'
    steps:
      - run: make all
`,
		},
		{
			name: "checkout under pull_request_target",
			workflow: `
on:
  pull_request_target:
jobs:
  label:
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7
      - uses: actions/labeler@bf12e9b00b37c5c0ca2b87b79b2daf7891dbda13 # v7
`,
			want: []string{"job label step 1 checks out code in a workflow triggered by pull_request_target"},
		},
		{
			name: "checkout under pull_request",
			workflow: `
on:
  pull_request:
jobs:
  build:
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7
`,
		},
		{
			name: "caller values written into run under pull_request_target",
			workflow: `
on:
  pull_request_target:
  workflow_dispatch:
    inputs:
      pr-number:
        type: string
jobs:
  label:
    steps:
      - run: echo "${{ inputs.pr-number }}"
      - run: |
          echo "${{ github.event.pull_request.title }}"
          git log "${{github.head_ref}}"
      - run: echo "${{ github.event['pull_request'].body }}"
`,
			want: []string{
				"job label step 1 writes an expression reading inputs into its run: script",
				"job label step 2 writes an expression reading github.event into its run: script",
				"job label step 2 writes an expression reading github.head_ref into its run: script",
				"job label step 3 writes an expression reading github.event into its run: script",
			},
		},
		{
			name: "caller values behind a brace, an index or the whole context under pull_request_target",
			workflow: `
on:
  pull_request_target:
jobs:
  label:
    steps:
      - run: echo "${{ format('{0}', github.event.pull_request.title) }}"
      - run: echo "${{ format('{{ {0} }}', inputs.pr-number) }}"
      - run: echo "${{ github['event'].pull_request.title }} ${{ GitHub [ "HEAD_REF" ] }}"
      - run: echo '${{ toJSON(github) }}' "${{ github[format('{0}', 'event')] }}"
      - run: echo "${{ github.event_name }} ${{ github.event_path }} ${{ contains('inputs github', 'x') }}"
`,
			want: []string{
				"job label step 1 writes an expression reading github.event into its run: script",
				"job label step 2 writes an expression reading inputs into its run: script",
				"job label step 3 writes an expression reading github.event into its run: script",
				"job label step 3 writes an expression reading github.head_ref into its run: script",
				"job label step 4 writes an expression reading github into its run: script",
				"job label step 4 writes an expression reading github into its run: script",
			},
		},
		{
			name: "caller value written into a github-script script under pull_request_target",
			workflow: `
on:
  pull_request_target:
jobs:
  label:
    steps:
      - uses: actions/github-script@ed597411d8f924073f98dfc5c65a23a2325f34cd # v8
        with:
          script: |
            core.info("${{ github.event.pull_request.title }}")
      - uses: actions/github-script@ed597411d8f924073f98dfc5c65a23a2325f34cd # v8
        env:
          TITLE: ${{ github.event.pull_request.title }}
        with:
          script: core.info(process.env.TITLE)
      - uses: actions/labeler@bf12e9b00b37c5c0ca2b87b79b2daf7891dbda13 # v7
        with:
          script: ${{ inputs.pr-number }}
`,
			want: []string{
				"job label step 1 writes an expression reading github.event into its script: input of actions/github-script",
			},
		},
		{
			name: "github-script input spelled in another letter case under pull_request_target",
			workflow: `
on:
  pull_request_target:
jobs:
  label:
    steps:
      - uses: actions/github-script@ed597411d8f924073f98dfc5c65a23a2325f34cd # v8
        with:
          Script: core.info("${{ github.head_ref }}")
`,
			want: []string{
				"job label step 1 writes an expression reading github.head_ref into its script: input of actions/github-script",
			},
		},
		{
			name: "caller value in another input of github-script, and a script that is not text, under pull_request_target",
			workflow: `
on:
  pull_request_target:
jobs:
  label:
    steps:
      - uses: actions/github-script@ed597411d8f924073f98dfc5c65a23a2325f34cd # v8
        with:
          result-encoding: ${{ github.head_ref }}
          script: 1
`,
		},
		{
			name: "caller value reaching a script through an env expression under pull_request_target",
			workflow: `
on:
  pull_request_target:
env:
  WIDE: ${{ github.event.pull_request.body }}
jobs:
  label:
    env:
      TITLE: ${{ github.event.pull_request.title }}
      CLEARED: ${{ inputs.pr-number }}
    steps:
      - run: echo "${{ env.TITLE }} ${{ env.WIDE }} ${{ env.REPOSITORY }}"
      - env:
          CLEARED: constant
        run: echo "${{ env.CLEARED }}"
      - uses: actions/github-script@ed597411d8f924073f98dfc5c65a23a2325f34cd # v8
        with:
          script: core.info(${{ toJSON(env) }})
`,
			want: []string{
				"job label step 1 writes an expression reading env.TITLE, which env: sets from github.event, into its run: script",
				"job label step 1 writes an expression reading env.WIDE, which env: sets from github.event, into its run: script",
				"job label step 3 writes an expression reading env into its script: input of actions/github-script",
			},
		},
		{
			name: "env entries forwarded, and told apart by case, under pull_request_target",
			workflow: `
on:
  pull_request_target:
env:
  TITLE: ${{ github.event.pull_request.title }}
jobs:
  label:
    env:
      FORWARDED: ${{ env.TITLE }}
    steps:
      - env:
          title: constant
          TITLE: ${{ env.TITLE }}
        run: echo "${{ env.FORWARDED }} ${{ env.TITLE }}"
`,
			want: []string{
				"job label step 1 writes an expression reading env.FORWARDED, which env: sets from env.TITLE, which env: sets from github.event,, into its run: script",
				"job label step 1 writes an expression reading env.TITLE, which env: sets from env.TITLE, which env: sets from github.event,, into its run: script",
			},
		},
		{
			name: "outputs and a matrix written into scripts under pull_request_target",
			workflow: `
on:
  pull_request_target:
jobs:
  label:
    steps:
      - run: echo "${{ steps.prs.outputs.numbers }}"
      - run: echo "${{ needs.resolve.outputs.title }} ${{ matrix.name }}"
`,
			want: []string{
				"job label step 1 writes an expression reading steps into its run: script",
				"job label step 2 writes an expression reading needs into its run: script",
				"job label step 2 writes an expression reading matrix into its run: script",
			},
		},
		{
			name: "caller values passed through env under pull_request_target",
			workflow: `
on:
  pull_request_target:
jobs:
  label:
    steps:
      - env:
          TITLE: ${{ github.event.pull_request.title }}
          NUMBERS: ${{ steps.prs.outputs.numbers }}
          FROM_EVENT: ${{ github.event_name == 'pull_request_target' }}
        run: |
          echo "$TITLE $NUMBERS ${{ github.event_name }} ${{ github.repository }}"
`,
		},
		{
			name: "caller value written into run under pull_request",
			workflow: `
on:
  pull_request:
jobs:
  build:
    steps:
      - run: echo "${{ github.event.pull_request.title }}"
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, _, err := parseWorkflow(tc.workflow)
			if err != nil {
				t.Fatalf("parseWorkflow() error = %v", err)
			}
			problems := checkTriggers("w.yml", doc)
			if len(problems) != len(tc.want) {
				t.Fatalf("checkTriggers() = %q, want %d problems carrying %q", problems, len(tc.want), tc.want)
			}
			for i, fragment := range tc.want {
				if !strings.Contains(problems[i], fragment) {
					t.Errorf("checkTriggers()[%d] = %q, want it to carry %q", i, problems[i], fragment)
				}
			}
		})
	}
}

// TestWorkflowEvents_EachSpelling_NamesTheEvents verifies the three spellings
// of an on: key GitHub accepts, and that an item of the list that is not text
// names no event.
func TestWorkflowEvents_EachSpelling_NamesTheEvents(t *testing.T) {
	cases := []struct {
		name string
		on   any
		want []string
	}{
		{name: "one event", on: "push", want: []string{"push"}},
		{name: "a list", on: []any{"push", 1, "pull_request"}, want: []string{"pull_request", "push"}},
		{name: "a mapping", on: map[string]any{"push": nil, "issues": map[string]any{}}, want: []string{"issues", "push"}},
		{name: "no key", want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := slices.Sorted(maps.Keys(workflowEvents(tc.on))); !slices.Equal(got, tc.want) {
				t.Errorf("workflowEvents(%v) = %q, want %q", tc.on, got, tc.want)
			}
		})
	}
}

// TestInputValues_AnInputThatIsNotText_IsLeftOut verifies that the values of an
// input are its texts alone, under any letter case of its name.
func TestInputValues_AnInputThatIsNotText_IsLeftOut(t *testing.T) {
	with := map[string]any{"Script": "one", "script": 2, "SCRIPT": "three", "result-encoding": "four"}

	if got := inputValues(with, "script"); !slices.Equal(got, []string{"three", "one"}) {
		t.Errorf("inputValues = %q, want the two texts under the name, in the order of their keys", got)
	}
}

// TestCallerReferences_Expressions_NameWhatTheCallerChooses verifies the
// expression reader on what no workflow above spells: an expression or a
// string literal never closed, a dot or an index that names no property, and
// a property that follows another, so a malformed expression is read as far
// as it goes and an unresolvable access to github is named as the whole
// context rather than passed.
func TestCallerReferences_Expressions_NameWhatTheCallerChooses(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		script string
		env    map[string]string
		want   []string
	}{
		{name: "no expression", script: `echo "$TITLE"`},
		{name: "env with no entry set from a caller value", script: `${{ env.TITLE }} ${{ toJSON(env) }}`},
		{
			name:   "env entry set from a caller value",
			script: `${{ env.TITLE }} ${{ ENV['title'] }} ${{ env.OTHER }}`,
			env:    map[string]string{"title": "github.event"},
			want: []string{
				"env.title, which env: sets from github.event,",
				"env.title, which env: sets from github.event,",
			},
		},
		{
			name:   "whole env context while an entry is set from a caller value",
			script: `${{ toJSON(env) }}`,
			env:    map[string]string{"title": "github.event"},
			want:   []string{"env"},
		},
		{name: "expression never closed", script: `echo "${{ github.head_ref"`, want: []string{"github.head_ref"}},
		{name: "literal never closed", script: `echo "${{ format('{0}, github.event) }}"`},
		{name: "dot naming nothing", script: `${{ github. }}`, want: []string{"github"}},
		{name: "index by a number", script: `${{ github[0] }}`, want: []string{"github"}},
		{name: "index at the end", script: `${{ github[`, want: []string{"github"}},
		{name: "index literal never closed", script: `${{ github['event }}`, want: []string{"github"}},
		{name: "index literal not closed by a bracket", script: `${{ github['event' }}`, want: []string{"github"}},
		{name: "a context's property named like a caller context", script: `${{ steps.github.outputs.inputs }}`, want: []string{"steps"}},
		{name: "a context nobody reads as a caller's", script: `${{ runner.os }} ${{ vars.inputs }}`},
		{
			name:   "one expression read twice",
			script: `${{ github.event.a || github.event.b || inputs.x }}`,
			want:   []string{"github.event", "inputs"},
		},
		{
			name:   "doubled quote inside a literal",
			script: `${{ format('it''s {0}', github.event.title) }}`,
			want:   []string{"github.event"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := callerReferences(tc.script, tc.env)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("callerReferences(%q) = %q, want %q", tc.script, got, tc.want)
			}
		})
	}
}

// TestCheckTriggers_RepositoryWorkflows_Pass holds this repository's own
// workflows to rule 9, so auto-assign.yml and labeler.yml, the two triggered
// by pull_request_target, keep naming that event, checking out nothing, and
// handing a dispatch input or a pull request's title to a script only through
// env:.
func TestCheckTriggers_RepositoryWorkflows_Pass(t *testing.T) {
	workflows, err := loadWorkflows(repositoryRoot(t))
	if err != nil {
		t.Fatalf("loadWorkflows() error = %v", err)
	}
	for _, file := range workflows {
		if file.doc == nil {
			continue
		}
		if problems := checkTriggers(file.path, file.doc); len(problems) != 0 {
			t.Errorf("checkTriggers(%s) = %q, want none", file.path, problems)
		}
	}
}

// labelerStepScript returns the run: script of the step of labeler.yml's label
// job named name, which the tests below run as the workflow would.
func labelerStepScript(t *testing.T, name string) string {
	t.Helper()

	text, err := os.ReadFile(filepath.Join(repositoryRoot(t), ".github", "workflows", "labeler.yml"))
	if err != nil {
		t.Fatalf("read labeler.yml: %v", err)
	}
	doc, _, err := parseWorkflow(string(text))
	if err != nil {
		t.Fatalf("parseWorkflow(labeler.yml) error = %v", err)
	}
	jobs, _ := doc["jobs"].(map[string]any)
	job, _ := jobs["label"].(map[string]any)
	steps, _ := job["steps"].([]any)
	for _, raw := range steps {
		step, _ := raw.(map[string]any)
		if step["name"] == name {
			script, _ := step["run"].(string)
			return script
		}
	}
	t.Fatalf("labeler.yml: job label has no step named %q", name)
	return ""
}

// labelerStubGh is a gh that records each call on a line of $GH_LOG, answers
// pr view N with $TITLE_N or refuses it when that variable is unset, and
// refuses pr edit N when $FAIL_EDIT is N.
const labelerStubGh = `#!/usr/bin/env bash
printf '%s\n' "$*" >> "$GH_LOG"
case "$1 $2" in
  "pr view")
    var="TITLE_$3"
    if [ -z "${!var+x}" ]; then echo "no pull request $3" >&2; exit 1; fi
    printf '%s\n' "${!var}" ;;
  "pr edit")
    if [ "${FAIL_EDIT:-}" = "$3" ]; then echo "refused" >&2; exit 1; fi ;;
esac
`

// runLabelerStep runs script under bash -e, as GitHub runs a run: step, with
// the stub gh first on PATH and env added to the environment, and returns its
// exit code, what it wrote to $GITHUB_OUTPUT, the gh calls it made and its
// combined output.
func runLabelerStep(t *testing.T, script string, env ...string) (code int, output, calls, combined string) {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("labeler.yml runs on ubuntu-latest; its bash scripts are not run on Windows")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	dir := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(dir, "gh"), []byte(labelerStubGh), 0o700); writeErr != nil { //nolint:gosec // G306: the stub gh must be executable, below the test's own t.TempDir
		t.Fatalf("write stub gh: %v", writeErr)
	}
	outputFile := filepath.Join(dir, "output")
	logFile := filepath.Join(dir, "gh.log")
	cmd := exec.CommandContext(t.Context(), bash, "-e", "-c", script)
	cmd.Env = append([]string{
		"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GITHUB_OUTPUT=" + outputFile,
		"GH_LOG=" + logFile,
	}, env...)
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	case err != nil:
		t.Fatalf("run step: %v", err)
	}
	written, _ := os.ReadFile(outputFile)
	logged, _ := os.ReadFile(logFile)
	return code, string(written), string(logged), string(out)
}

// TestLabelerWorkflow_ResolveStep_AcceptsOnlyPullRequestNumbers runs the
// Resolve the pull requests step of labeler.yml: the event's own number, or a
// dispatch's list in either separator, becomes the newline list actions/labeler
// reads as one number per line, and a list naming anything but numbers, naming
// none, or naming more than fifty is refused before anything reads it.
func TestLabelerWorkflow_ResolveStep_AcceptsOnlyPullRequestNumbers(t *testing.T) {
	t.Parallel()

	script := labelerStepScript(t, "Resolve the pull requests")
	fifty := strings.TrimSpace(strings.Repeat("7 ", 50))
	cases := []struct {
		name      string
		event     string
		requested string
		wantCode  int
		wantList  string
		wantError string
	}{
		{name: "event number", event: "42", requested: "1", wantList: "42\n"},
		{name: "mixed separators", requested: "12, 13 14,15", wantList: "12\n13\n14\n15\n"},
		{name: "fifty numbers", requested: fifty, wantList: strings.Repeat("7\n", 50)},
		{name: "fifty-one numbers", requested: fifty + " 8", wantCode: 1, wantError: "51 numbers named, at most 50"},
		{name: "not a number", requested: "12 1a", wantCode: 1, wantError: "not a pull request number: 1a"},
		{name: "leading zero", requested: "012", wantCode: 1, wantError: "not a pull request number: 012"},
		{name: "glob stays a word", requested: "*", wantCode: 1, wantError: "not a pull request number: *"},
		{name: "command substitution stays a word", requested: "$(id)", wantCode: 1, wantError: "not a pull request number: $(id)"},
		{name: "nothing named", requested: " , ", wantCode: 1, wantError: "no pull request number to label"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code, output, _, combined := runLabelerStep(t, script, "EVENT_NUMBER="+tc.event, "REQUESTED="+tc.requested)
			if code != tc.wantCode {
				t.Fatalf("exit code = %d, want %d; output:\n%s", code, tc.wantCode, combined)
			}
			if tc.wantCode != 0 {
				if !strings.Contains(combined, "::error::"+tc.wantError) {
					t.Errorf("output = %q, want it to carry ::error::%s", combined, tc.wantError)
				}
				if output != "" {
					t.Errorf("GITHUB_OUTPUT = %q, want nothing written by a refused dispatch", output)
				}
				return
			}
			if want := "numbers<<NUMBERS\n" + tc.wantList + "NUMBERS\n"; output != want {
				t.Errorf("GITHUB_OUTPUT = %q, want %q", output, want)
			}
		})
	}
}

// TestLabelerWorkflow_KindStep_LabelsEveryNumberItCan runs the Label the kind
// from the title step of labeler.yml with a stub gh: a run of the event labels
// from the payload's title without reading it again, and a dispatch reads each
// title, adds bug for fix and feature for feat, and goes on past a number it
// cannot read and a label it cannot add, ending red so the miss is seen.
func TestLabelerWorkflow_KindStep_LabelsEveryNumberItCan(t *testing.T) {
	t.Parallel()

	script := labelerStepScript(t, "Label the kind from the title")
	cases := []struct {
		name      string
		env       []string
		wantCode  int
		wantCalls []string
	}{
		{
			name:      "event title",
			env:       []string{"FROM_EVENT=true", "NUMBERS=7\n", "EVENT_TITLE=fix(pipelines): x"},
			wantCalls: []string{"pr edit 7 --add-label bug"},
		},
		{
			name:     "event title with no prefix",
			env:      []string{"FROM_EVENT=true", "NUMBERS=7\n", "EVENT_TITLE=docs: x"},
			wantCode: 0,
		},
		{
			name: "dispatch past a refused read and a refused edit",
			env: []string{
				"FROM_EVENT=false", "NUMBERS=5\n6\n7\n8\n9\n",
				"TITLE_6=feat: a", "TITLE_7=docs: b", "TITLE_8=fix!: c", "TITLE_9=feat(x)!: d",
				"FAIL_EDIT=6",
			},
			wantCode: 1,
			wantCalls: []string{
				"pr view 5 --json title --jq .title",
				"pr view 6 --json title --jq .title",
				"pr edit 6 --add-label feature",
				"pr view 7 --json title --jq .title",
				"pr view 8 --json title --jq .title",
				"pr edit 8 --add-label bug",
				"pr view 9 --json title --jq .title",
				"pr edit 9 --add-label feature",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code, _, calls, combined := runLabelerStep(t, script, tc.env...)
			if code != tc.wantCode {
				t.Fatalf("exit code = %d, want %d; output:\n%s", code, tc.wantCode, combined)
			}
			want := strings.Join(tc.wantCalls, "\n")
			if want != "" {
				want += "\n"
			}
			if calls != want {
				t.Errorf("gh calls =\n%s\nwant\n%s", calls, want)
			}
		})
	}
}
