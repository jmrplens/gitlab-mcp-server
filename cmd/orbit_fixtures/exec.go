// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
)

// tokenMissing is what check-token and exec say when no token is set: where
// the token is read from, and how to give one.
//
// #nosec G101 -- a message naming the variable, not a credential
const tokenMissing = `GITLAB_COM_TOKEN is set neither in the environment nor in .env
  cp .env.example .env  # then add: GITLAB_COM_TOKEN=glpat-...`

// gitLabCom is the instance -gitlab-com names as GITLAB_URL: the one the
// token is for, whatever ORBIT_FIXTURES_GITLAB_URL says.
const gitLabCom = "https://gitlab.com"

// runCheckToken is check-token: whether GITLAB_COM_TOKEN is set, read as every
// subcommand reads it, without printing it. It is what make orbit-ensure-token
// runs before the steps that need the token, so a missing one stops the chain
// at its first step.
func runCheckToken(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(stderr, "%s check-token: takes no argument, was given %q\n", toolName, args)
		return 2
	}
	token := getenv("GITLAB_COM_TOKEN")
	if token == "" {
		fmt.Fprintf(stderr, "%s: %s\n", toolName, tokenMissing)
		return 1
	}
	fmt.Fprintf(stdout, "GITLAB_COM_TOKEN is set (length=%d)\n", len(token))
	return 0
}

// runExec is exec: the command its arguments name, run with the settings the
// Orbit suite and the live GraphQL check read in its environment, and the exit
// status the command ended with. It is how a make target hands those settings
// to go test and to another command without sourcing .env in a shell: the
// token and the namespace as every subcommand resolves them, the environment
// first, then .env, then the namespace's default, and, with -gitlab-com,
// GITLAB_URL and GITLAB_TOKEN naming GitLab.com and that token, which is how
// cmd/internal/graphqlintrospect is handed a credential.
func runExec(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer) int {
	flags := flag.NewFlagSet(toolName+" exec", flag.ContinueOnError)
	flags.SetOutput(stderr)
	gitlabCom := flags.Bool("gitlab-com", false, "also set GITLAB_URL="+gitLabCom+" and GITLAB_TOKEN to GITLAB_COM_TOKEN")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	command := flags.Args()
	if len(command) == 0 {
		fmt.Fprintf(stderr, "%s exec: names no command to run\n%s", toolName, usage)
		return 2
	}
	token := getenv("GITLAB_COM_TOKEN")
	if token == "" {
		fmt.Fprintf(stderr, "%s: %s\n", toolName, tokenMissing)
		return 1
	}
	env := append(os.Environ(),
		"GITLAB_COM_TOKEN="+token,
		"ORBIT_FIXTURES_NAMESPACE="+firstNonEmpty(getenv("ORBIT_FIXTURES_NAMESPACE"), defaultNamespace))
	if *gitlabCom {
		env = append(env, "GITLAB_URL="+gitLabCom, "GITLAB_TOKEN="+token)
	}
	cmd := exec.CommandContext(ctx, command[0], command[1:]...) //#nosec G204 -- the command the operator's make target names
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return max(exit.ExitCode(), 1)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s exec: %v\n", toolName, err)
		return 1
	}
	return 0
}
