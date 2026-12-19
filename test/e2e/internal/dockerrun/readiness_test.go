// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestWaitForGitLab_Probe_IsPolledUntilGreenThenTheAPI holds the wait to
// polling the readiness probe every ten seconds until it answers below 400,
// and then the REST API until it answers anything, a 401 included.
func TestWaitForGitLab_Probe_IsPolledUntilGreenThenTheAPI(t *testing.T) {
	var probes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/-/readiness" {
			if probes.Add(1) < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	to := newTestOrchestrator(t, nil)
	if err := to.waitForGitLab(context.Background(), server.URL+"/", 600*time.Second); err != nil {
		t.Fatalf("waitForGitLab: %v", err)
	}
	if len(to.slept) != 2 || to.slept[0] != readinessInterval {
		t.Fatalf("slept %v, want two readiness intervals", to.slept)
	}
	assertLines(t, to.out.String(), []string{"GitLab readiness probe OK after 20s", "API verified after 0s (HTTP 401); GitLab is ready"}, nil)
}

// TestWaitForGitLab_NeverReady_GivesUpAtTheTimeout holds a probe that never
// goes green, and an API that never answers, to the error that names the
// wait.
func TestWaitForGitLab_NeverReady_GivesUpAtTheTimeout(t *testing.T) {
	t.Run("probe", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer server.Close()
		to := newTestOrchestrator(t, nil)
		err := to.waitForGitLab(context.Background(), server.URL, 30*time.Second)
		if err == nil || err.Error() != "GitLab did not become ready within 30s" {
			t.Fatalf("waitForGitLab = %v", err)
		}
	})
	t.Run("api", func(t *testing.T) {
		to := newTestOrchestrator(t, nil)
		to.http = &http.Client{Transport: probeOnly{}}
		err := to.waitForGitLab(context.Background(), "http://gitlab.invalid", 30*time.Second)
		if err == nil || err.Error() != "GitLab API did not respond within 60s after readiness" {
			t.Fatalf("waitForGitLab = %v", err)
		}
	})
	t.Run("interrupted", func(t *testing.T) {
		to := newTestOrchestrator(t, nil)
		to.http = &http.Client{Transport: refusingTransport{}}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := to.waitForGitLab(ctx, "http://gitlab.invalid", 30*time.Second); err == nil {
			t.Fatal("an interrupted wait succeeded")
		}
	})
}

// probeOnly answers the readiness probe and refuses every other request.
type probeOnly struct{}

// RoundTrip answers the probe alone.
func (probeOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/-/readiness" {
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	}
	return refusingTransport{}.RoundTrip(r)
}
