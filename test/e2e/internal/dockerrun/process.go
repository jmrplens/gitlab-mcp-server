// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// process.go is how the orchestrator starts another program and what
// environment it hands it: one seam, so the tests drive every step with a
// stand-in that answers what a real docker, go or gotestsum answered, and
// one environment, which the steps add to and every child inherits.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"time"
)

// command is one program to start.
type command struct {
	// name and args are the program and its arguments.
	name string
	args []string
	// dir is the working directory, the orchestrator's own when empty.
	dir string
	// env is the whole environment the program is given, as KEY=value
	// pairs; nil hands it the orchestrator's environment.
	env []string
	// stdin is what the program reads, nothing when nil.
	stdin io.Reader
	// stdout and stderr receive what it writes; nil discards it.
	stdout io.Writer
	stderr io.Writer
	// grace is how long a program asked to stop by an interrupt is given to
	// end on its own before it is killed. Zero kills it at once.
	grace time.Duration
}

// heldOutputDelay is how long the output of a program with no grace is read
// after the program is gone, when something it started still holds it open. The
// docker CLI runs compose and buildx as programs of their own, so killing it
// at a deadline can leave one behind with the pipe open, and reading until
// that one ends too would make the deadline none at all.
const heldOutputDelay = 5 * time.Second

// commandRunner starts programs. run returns the status the program exited
// with, and an error only when it could not be started at all.
type commandRunner interface {
	run(ctx context.Context, c command) (int, error)
}

// execRunner starts real programs.
type execRunner struct{}

// run starts the command and waits for it. A context that ends interrupts
// the program, which a test pass needs to run its exit hooks, and kills it
// once its grace has run out. A program that exits while something it
// started still holds its output open is given the same grace, or
// heldOutputDelay when it has none, and then reported with its own status and
// a warning rather than as one that could not be started. A program that
// exits 0 after the interrupt fails, with a line that says it was
// interrupted.
func (execRunner) run(ctx context.Context, c command) (int, error) {
	cmd := exec.CommandContext(ctx, c.name, c.args...) // #nosec G204 -- the programs are this orchestrator's own steps, named in its source.
	cmd.Dir = c.dir
	cmd.Env = c.env
	cmd.Stdin = c.stdin
	cmd.Stdout = c.stdout
	cmd.Stderr = c.stderr
	cmd.WaitDelay = heldOutputDelay
	if c.grace > 0 {
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = c.grace
	}
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil:
		// The program exited, and a process it started still held its
		// output open when the wait for it ran out. The program's own
		// status stands: it was started, and it ended.
		if c.stderr != nil {
			fmt.Fprintf(c.stderr, "WARN: %s exited, and a process it started still held its output open %s later\n",
				c.name, cmd.WaitDelay)
		}
		return cmd.ProcessState.ExitCode(), nil
	case errors.As(err, &exitErr) && exitErr.ExitCode() >= 0:
		return exitErr.ExitCode(), nil
	case errors.As(err, &exitErr):
		// Ended by a signal, which a shell reports as a failure too.
		return 1, nil
	case ctx.Err() != nil && cmd.ProcessState != nil:
		// The program was interrupted and then exited 0, which Wait reports
		// as the context's end: it was started, and the run it belonged to
		// did not finish, so it fails.
		if c.stderr != nil {
			fmt.Fprintf(c.stderr, "ERROR: %s was interrupted (%v)\n", c.name, ctx.Err())
		}
		return 1, nil
	default:
		return -1, err
	}
}

// output runs a command with its standard output captured and returns that
// output, the status, and the error that kept it from starting. Its standard
// error is discarded unless the command names a writer for it.
func (o *orchestrator) output(ctx context.Context, c command) (out string, status int, err error) {
	var stdout bytes.Buffer
	c.stdout = &stdout
	if c.env == nil {
		c.env = o.environ()
	}
	status, err = o.exec.run(ctx, c)
	return stdout.String(), status, err
}

// succeeds runs a command and reports whether it started and exited 0, its
// output going where the command says.
func (o *orchestrator) succeeds(ctx context.Context, c command) bool {
	if c.env == nil {
		c.env = o.environ()
	}
	status, err := o.exec.run(ctx, c)
	return err == nil && status == 0
}

// environ is the environment every child is handed: the one the
// orchestrator started with, and what its steps set since.
func (o *orchestrator) environ() []string {
	return environOf(o.vars)
}

// environOf renders a set of variables as KEY=value pairs, sorted so a test
// can compare one.
func environOf(vars map[string]string) []string {
	keys := slices.Sorted(maps.Keys(vars))
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, key+"="+vars[key])
	}
	return env
}

// get returns a variable of the orchestrator's environment, or the empty
// string.
func (o *orchestrator) get(key string) string { return o.vars[key] }

// getOr returns a variable of the orchestrator's environment, or fallback
// when it is unset or empty, as ${key:-fallback} reads it.
func (o *orchestrator) getOr(key, fallback string) string {
	if value := o.vars[key]; value != "" {
		return value
	}
	return fallback
}

// set gives every child started from now on a variable.
func (o *orchestrator) set(key, value string) { o.vars[key] = value }
