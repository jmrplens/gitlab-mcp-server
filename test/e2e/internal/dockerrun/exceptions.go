// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// exceptions.go keeps what GitLab logged as an exception during a run.
//
// A scenario that meets a 500 learns only that GitLab raised something: the
// answer says "Internal server error", and the exception itself is written to
// /var/log/gitlab/gitlab-rails/exceptions_json.log inside the container, on a
// volume the teardown's `down -v` deletes. The saved view create answered
// that way on every surface of both complete runs of de1ab3b49, and nothing
// was left to say which exception it was, so whether GitLab, client-go's
// document or this server's input set it off could not be settled after the
// stack was gone.

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// exceptionsLog is where GitLab writes its exceptions inside the container.
const exceptionsLog = "/var/log/gitlab/gitlab-rails/exceptions_json.log"

// exceptionsTimeout bounds the copy of the log. It is the copy's own, so a
// copy that hangs never spends the time the stack's removal is given after it.
const exceptionsTimeout = 5 * time.Minute

// saveGitLabExceptions copies GitLab's exceptions log out of the gitlab
// service into the named file, one JSON object per line as GitLab writes it,
// and says how many it holds, counted as they are copied so that the count
// never depends on reading the file back. It never fails the run: a stack that
// never started, a container already gone, a log GitLab has not created or a
// copy that outlasts exceptionsTimeout leaves a warning and no file. A file an
// earlier run left under that name is removed first, since it would read as
// this run's, and one that could not be is named for what it is.
func (o *orchestrator) saveGitLabExceptions(ctx context.Context, cfg *runConfig, destination string) {
	ctx, cancel := context.WithTimeout(ctx, exceptionsTimeout)
	defer cancel()
	part := destination + ".part"
	_, _ = removeFile(destination), removeFile(part) // Both are asked again, and their answers said, when no log takes their place.
	warn := func() {
		fmt.Fprintln(o.stderr, "WARN: could not read GitLab's exceptions log from the gitlab service; none saved")
		for _, path := range []string{destination, part} {
			if err := removeFile(path); err != nil {
				fmt.Fprintf(o.stderr, "WARN: %s is there and is not this run's exceptions log; it could not be removed: %v\n", path, err)
			}
		}
	}
	// Every path here is a report under the run's own report directory.
	if err := os.MkdirAll(filepath.Dir(destination), 0o750); err != nil { // #nosec G703
		warn()
		return
	}
	out, err := os.Create(part) // #nosec G304,G703
	if err != nil {
		warn()
		return
	}
	args := append(append([]string{}, cfg.compose...), "exec", "-T", "gitlab", "cat", exceptionsLog)
	var entries lineCounter
	status, runErr := o.exec.run(ctx, command{name: "docker", args: args, env: o.environ(), stdout: io.MultiWriter(out, &entries)})
	closeErr := out.Close()
	if runErr != nil || status != 0 || closeErr != nil {
		warn()
		return
	}
	if os.Rename(part, destination) != nil { // #nosec G703
		warn()
		return
	}
	fmt.Fprintf(o.stdout, "    GitLab's exceptions log: %d entries, saved to %s\n", entries, destination)
}

// lineCounter counts the lines written to it.
type lineCounter int

// Write counts the lines p ends.
func (c *lineCounter) Write(p []byte) (int, error) {
	*c += lineCounter(bytes.Count(p, []byte("\n")))
	return len(p), nil
}
