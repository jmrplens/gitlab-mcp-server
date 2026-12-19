// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// readiness.go waits for a GitLab that is booting to answer. It is the port of
// test/e2e/scripts/wait-for-gitlab.sh, which stays a shell script for
// ee-schema.yml, the one workflow that boots GitLab without this command.
//
// That script counts the pauses between its questions and not the questions,
// so a GitLab that accepts a connection and never answers holds it far past
// the limit it prints. Here a limit is the whole phase's, questions and pauses
// together.

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// The intervals the wait polls at: the readiness probe every ten seconds, and
// once it is green the REST API every two.
const (
	readinessInterval = 10 * time.Second
	apiInterval       = 2 * time.Second
)

// How long each phase of the wait is given, its questions included. A boot is
// refused at once while nothing listens and answered 502 at once while Puma
// starts, so nearly all of the 600 seconds it was given here were pauses;
// twice that leaves the sixty questions between them ten seconds each, and is
// what ee-schema.yml gives the script. The final pass, which finds the
// instance up already, and the API get twice the pauses they were given for
// the same reason.
const (
	bootTimeout      = 20 * time.Minute
	finalPassTimeout = 4 * time.Minute
	apiTimeout       = 2 * time.Minute
)

// errWaitedOut is what waitUntil returns when its limit ran out.
var errWaitedOut = errors.New("the wait ran out")

// waitUntil asks every interval until ask answers true, and gives up with
// errWaitedOut once limit has passed, or with the context's error when ctx
// ended first. The limit is wall-clock time: the context ask is handed ends
// with it, so a question still unanswered then is cut short rather than waited
// for. ask is told how long the wait has run.
func (o *orchestrator) waitUntil(ctx context.Context, limit, interval time.Duration, ask func(ctx context.Context, elapsed time.Duration) bool) error {
	phase, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	start := o.now()
	for {
		if ask(phase, o.now().Sub(start)) {
			return nil
		}
		if o.sleep(phase, interval) != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			return errWaitedOut
		}
	}
}

// waitForGitLab polls GitLab's readiness probe until it answers below 400 or
// the timeout runs out, then the REST API until it answers anything, since
// the probe can go green before nginx and puma accept a request. It returns
// why it stopped waiting, or nil once GitLab answers both.
func (o *orchestrator) waitForGitLab(ctx context.Context, gitlabURL string, timeout time.Duration) error {
	base := strings.TrimSuffix(gitlabURL, "/")
	fmt.Fprintf(o.stdout, "Waiting for GitLab at %s (timeout: %ds)...\n", gitlabURL, int(timeout.Seconds()))
	err := o.waitUntil(ctx, timeout, readinessInterval, func(ctx context.Context, elapsed time.Duration) bool {
		answer, err := o.doOnce(ctx, apiRequest{url: base + "/-/readiness?all=1", timeout: 30 * time.Second})
		if err == nil && answer.status < http.StatusBadRequest {
			fmt.Fprintf(o.stdout, "GitLab readiness probe OK after %ds\n", int(elapsed.Seconds()))
			return true
		}
		fmt.Fprintf(o.stdout, "  ...not ready yet (%ds elapsed)\n", int(elapsed.Seconds()))
		return false
	})
	if errors.Is(err, errWaitedOut) {
		return fmt.Errorf("GitLab did not become ready within %ds", int(timeout.Seconds()))
	}
	if err != nil {
		return err
	}

	fmt.Fprintf(o.stdout, "Verifying API endpoint responds (timeout: %ds)...\n", int(apiTimeout.Seconds()))
	err = o.waitUntil(ctx, apiTimeout, apiInterval, func(ctx context.Context, elapsed time.Duration) bool {
		// Any answer, a 401 included, says the API accepts connections.
		answer, askErr := o.doOnce(ctx, apiRequest{url: base + "/api/v4/version", timeout: 30 * time.Second})
		if askErr != nil {
			return false
		}
		fmt.Fprintf(o.stdout, "API verified after %ds (HTTP %d); GitLab is ready\n", int(elapsed.Seconds()), answer.status)
		return true
	})
	if errors.Is(err, errWaitedOut) {
		return fmt.Errorf("GitLab API did not respond within %ds after readiness", int(apiTimeout.Seconds()))
	}
	return err
}
