// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// readiness.go waits for a GitLab that is booting to answer. It is the port of
// test/e2e/scripts/wait-for-gitlab.sh, which stays a shell script for
// ee-schema.yml, the one workflow that boots GitLab without this command.

package main

import (
	"context"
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
	apiTimeout        = 60 * time.Second
)

// waitForGitLab polls GitLab's readiness probe until it answers below 400 or
// the timeout runs out, then the REST API until it answers anything, since
// the probe can go green before nginx and puma accept a request. It returns
// why it stopped waiting, or nil once GitLab answers both.
func (o *orchestrator) waitForGitLab(ctx context.Context, gitlabURL string, timeout time.Duration) error {
	base := strings.TrimSuffix(gitlabURL, "/")
	fmt.Fprintf(o.stdout, "Waiting for GitLab at %s (timeout: %ds)...\n", gitlabURL, int(timeout.Seconds()))
	ready := false
	var elapsed time.Duration
	for elapsed < timeout {
		answer, err := o.doOnce(ctx, apiRequest{url: base + "/-/readiness?all=1", timeout: 30 * time.Second})
		if err == nil && answer.status < http.StatusBadRequest {
			fmt.Fprintf(o.stdout, "GitLab readiness probe OK after %ds\n", int(elapsed.Seconds()))
			ready = true
			break
		}
		fmt.Fprintf(o.stdout, "  ...not ready yet (%ds elapsed)\n", int(elapsed.Seconds()))
		if waitErr := o.sleep(ctx, readinessInterval); waitErr != nil {
			return waitErr
		}
		elapsed += readinessInterval
	}
	if !ready {
		return fmt.Errorf("GitLab did not become ready within %ds", int(timeout.Seconds()))
	}

	fmt.Fprintf(o.stdout, "Verifying API endpoint responds (timeout: %ds)...\n", int(apiTimeout.Seconds()))
	for elapsed = 0; elapsed < apiTimeout; elapsed += apiInterval {
		// Any answer, a 401 included, says the API accepts connections.
		answer, err := o.doOnce(ctx, apiRequest{url: base + "/api/v4/version", timeout: 30 * time.Second})
		if err == nil {
			fmt.Fprintf(o.stdout, "API verified after %ds (HTTP %d); GitLab is ready\n", int(elapsed.Seconds()), answer.status)
			return nil
		}
		if waitErr := o.sleep(ctx, apiInterval); waitErr != nil {
			return waitErr
		}
	}
	return fmt.Errorf("GitLab API did not respond within %ds after readiness", int(apiTimeout.Seconds()))
}
