// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// execHelperEnv makes this test binary, started by exec, record the
// settings it was handed instead of running the tests.
const execHelperEnv = "ORBIT_FIXTURES_EXEC_HELPER"

// execRecordedSettings are the variables the helper records, in this order.
var execRecordedSettings = []string{"GITLAB_COM_TOKEN", "ORBIT_FIXTURES_NAMESPACE", "GITLAB_URL", "GITLAB_TOKEN"}

// TestExec_HelperProcess is not a test: it is the command exec runs in the
// tests below, which writes the settings it was handed to the file
// ORBIT_EXEC_RECORD names and exits with ORBIT_EXEC_EXIT.
func TestExec_HelperProcess(t *testing.T) {
	if os.Getenv(execHelperEnv) != "1" {
		t.Skip("run by the exec tests as the command exec starts")
	}
	var lines []string
	for _, name := range execRecordedSettings {
		lines = append(lines, name+"="+os.Getenv(name))
	}
	//#nosec G703 -- the path is the parent test's own t.TempDir file, handed to its own child process
	if err := os.WriteFile(os.Getenv("ORBIT_EXEC_RECORD"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(125)
	}
	code, _ := strconv.Atoi(os.Getenv("ORBIT_EXEC_EXIT"))
	os.Exit(code)
}

// TestRunExec_TheCommand_IsHandedTheSettingsAndItsStatusIsReturned checks
// what exec hands the command it starts: the token and the namespace as
// every subcommand resolves them, the default namespace when none is set,
// and with -gitlab-com GitLab.com and the token as GITLAB_URL and
// GITLAB_TOKEN; and that the command's exit status is exec's.
func TestRunExec_TheCommand_IsHandedTheSettingsAndItsStatusIsReturned(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		flags    []string
		settings map[string]string
		exit     string
		want     map[string]string
		wantCode int
	}{
		{
			name: "the default namespace", settings: map[string]string{"GITLAB_COM_TOKEN": "glpat-a"},
			want: map[string]string{"GITLAB_COM_TOKEN": "glpat-a", "ORBIT_FIXTURES_NAMESPACE": defaultNamespace, "GITLAB_URL": "", "GITLAB_TOKEN": ""},
		},
		{
			name: "a namespace of its own", settings: map[string]string{"GITLAB_COM_TOKEN": "glpat-b", "ORBIT_FIXTURES_NAMESPACE": "acme/fixtures"}, exit: "3",
			want:     map[string]string{"GITLAB_COM_TOKEN": "glpat-b", "ORBIT_FIXTURES_NAMESPACE": "acme/fixtures", "GITLAB_URL": "", "GITLAB_TOKEN": ""},
			wantCode: 3,
		},
		{
			name: "GitLab.com", flags: []string{"-gitlab-com"}, settings: map[string]string{"GITLAB_COM_TOKEN": "glpat-c", "ORBIT_FIXTURES_GITLAB_URL": "https://elsewhere.example.test"},
			want: map[string]string{"GITLAB_COM_TOKEN": "glpat-c", "ORBIT_FIXTURES_NAMESPACE": defaultNamespace, "GITLAB_URL": gitLabCom, "GITLAB_TOKEN": "glpat-c"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			record := filepath.Join(t.TempDir(), "settings")
			t.Setenv(execHelperEnv, "1")
			t.Setenv("ORBIT_EXEC_RECORD", record)
			t.Setenv("ORBIT_EXEC_EXIT", tc.exit)
			for _, name := range []string{"GITLAB_URL", "GITLAB_TOKEN"} {
				t.Setenv(name, "")
			}
			args := append(append([]string{}, tc.flags...), "--", self, "-test.run=^TestExec_HelperProcess$")
			var stderr bytes.Buffer
			if code := runExec(t.Context(), args, func(name string) string { return tc.settings[name] }, &stderr); code != tc.wantCode {
				t.Fatalf("exec = %d, want %d; stderr: %s", code, tc.wantCode, stderr.String())
			}
			data, readErr := os.ReadFile(record) //#nosec G304 -- a file of the test's own temporary directory
			if readErr != nil {
				t.Fatalf("the command was not started: %v", readErr)
			}
			got := map[string]string{}
			for line := range strings.Lines(string(data)) {
				name, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "=")
				got[name] = value
			}
			for name, want := range tc.want {
				if got[name] != want {
					t.Errorf("%s = %q, want %q", name, got[name], want)
				}
			}
		})
	}
}

// TestRunExec_WhatCannotRun_IsRefused checks the refusals that come before
// any command starts, and a command that cannot be started at all.
func TestRunExec_WhatCannotRun_IsRefused(t *testing.T) {
	withToken := func(name string) string { return map[string]string{"GITLAB_COM_TOKEN": "glpat-x"}[name] }
	cases := []struct {
		name       string
		args       []string
		getenv     func(string) string
		want       int
		wantStderr string
	}{
		{name: "no command", args: nil, getenv: withToken, want: 2, wantStderr: "names no command to run"},
		{name: "an unknown flag", args: []string{"-nope", "go"}, getenv: withToken, want: 2, wantStderr: "flag provided but not defined: -nope"},
		{name: "help", args: []string{"-h"}, getenv: withToken, want: 0, wantStderr: "-gitlab-com"},
		{name: "no token", args: []string{"go", "version"}, getenv: func(string) string { return "" }, want: 1, wantStderr: "cp .env.example .env"},
		{name: "a command that is not there", args: []string{filepath.Join(t.TempDir(), "absent")}, getenv: withToken, want: 1, wantStderr: "orbit_fixtures exec: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if got := runExec(t.Context(), tc.args, tc.getenv, &stderr); got != tc.want {
				t.Errorf("exec = %d, want %d; stderr: %s", got, tc.want, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}

// TestRunCheckToken_SaysWhetherTheTokenIsSet checks check-token: the length
// of a token that is set and never the token, where to set one that is not,
// and an argument refused.
func TestRunCheckToken_SaysWhetherTheTokenIsSet(t *testing.T) {
	cases := []struct {
		name                   string
		args                   []string
		token                  string
		want                   int
		wantStdout, wantStderr string
	}{
		{name: "set", token: "glpat-secret", want: 0, wantStdout: "GITLAB_COM_TOKEN is set (length=12)\n"},
		{name: "not set", want: 1, wantStderr: "GITLAB_COM_TOKEN is set neither in the environment nor in .env"},
		{name: "an argument", args: []string{"acme"}, token: "glpat-secret", want: 2, wantStderr: "takes no argument"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			getenv := func(name string) string { return map[string]string{"GITLAB_COM_TOKEN": tc.token}[name] }
			if got := runMain(t.Context(), append([]string{"check-token"}, tc.args...), getenv, &stdout, &stderr); got != tc.want {
				t.Errorf("check-token = %d, want %d", got, tc.want)
			}
			if stdout.String() != tc.wantStdout || !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("stdout %q, stderr %q", stdout.String(), stderr.String())
			}
			if strings.Contains(stdout.String()+stderr.String(), "glpat-secret") {
				t.Error("check-token printed the token")
			}
		})
	}
}

// TestRunMain_Exec_IsDispatched checks runMain hands exec its arguments.
func TestRunMain_Exec_IsDispatched(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if got := runMain(t.Context(), []string{"exec"}, func(string) string { return "glpat-x" }, &stdout, &stderr); got != 2 || !strings.Contains(stderr.String(), "names no command to run") {
		t.Errorf("runMain exec = %d, stderr %q", got, stderr.String())
	}
}

// TestSetupFromArgs_MirrorSetting_AsksForTheMirror checks
// ORBIT_FIXTURES_MIRROR=true mirrors as -mirror-cli does, another value does
// not, and -skip-mirror still wins.
func TestSetupFromArgs_MirrorSetting_AsksForTheMirror(t *testing.T) {
	cases := []struct {
		name  string
		value string
		args  []string
		want  bool
	}{
		{name: "true", value: "true", want: true},
		{name: "false", value: "false", want: false},
		{name: "true but skipped", value: "true", args: []string{"-skip-mirror"}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			cfg, _, ok := setupFromArgs(tc.args, func(name string) string {
				return map[string]string{"ORBIT_FIXTURES_MIRROR": tc.value}[name]
			}, &stderr)
			if !ok || cfg.mirror != tc.want {
				t.Errorf("mirror = %t (ok %t), want %t; %s", cfg.mirror, ok, tc.want, stderr.String())
			}
		})
	}
}

// TestMain_DotEnv_IsReadBehindTheEnvironment checks main reads .env in the
// working directory and refuses one it cannot parse, before any subcommand.
func TestMain_DotEnv_IsReadBehindTheEnvironment(t *testing.T) {
	previousExit, previousArgs := exitProcess, os.Args
	t.Cleanup(func() { exitProcess, os.Args = previousExit, previousArgs })
	code := -1
	exitProcess = func(c int) { code = c }
	t.Chdir(t.TempDir())
	t.Setenv("GITLAB_COM_TOKEN", "")
	if err := os.WriteFile(dotenvFile, []byte("GITLAB_COM_TOKEN=\"unterminated\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Args = []string{toolName, "check-token"}
	main()
	if code != 2 {
		t.Errorf("main with a broken .env exited %d, want 2", code)
	}
	if err := os.WriteFile(dotenvFile, []byte("GITLAB_COM_TOKEN=glpat-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	main()
	if code != 0 {
		t.Errorf("main with the token in .env exited %d, want 0", code)
	}
}
