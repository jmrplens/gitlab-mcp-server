// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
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
			name: "caller values passed through env under pull_request_target",
			workflow: `
on:
  pull_request_target:
jobs:
  label:
    steps:
      - env:
          TITLE: ${{ github.event.pull_request.title }}
          FROM_EVENT: ${{ github.event_name == 'pull_request_target' }}
        run: |
          echo "$TITLE ${{ github.event_name }} ${{ steps.prs.outputs.numbers }} ${{ github.repository }}"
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
		want   []string
	}{
		{name: "no expression", script: `echo "$TITLE"`},
		{name: "expression never closed", script: `echo "${{ github.head_ref"`, want: []string{"github.head_ref"}},
		{name: "literal never closed", script: `echo "${{ format('{0}, github.event) }}"`},
		{name: "dot naming nothing", script: `${{ github. }}`, want: []string{"github"}},
		{name: "index by a number", script: `${{ github[0] }}`, want: []string{"github"}},
		{name: "index at the end", script: `${{ github[`, want: []string{"github"}},
		{name: "index literal never closed", script: `${{ github['event }}`, want: []string{"github"}},
		{name: "index literal not closed by a bracket", script: `${{ github['event' }}`, want: []string{"github"}},
		{name: "property of another context", script: `${{ steps.github.outputs.inputs }}`},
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
			got := callerReferences(tc.script)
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
