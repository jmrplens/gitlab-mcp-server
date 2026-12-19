// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// onTheBubblesClock makes a test orchestrator wait on the clock of the
// synctest bubble the test runs in, with the sleeps still recorded, and ask
// its questions of transport, so what a wait takes is measured rather than
// added up from its pauses.
func (to *testOrchestrator) onTheBubblesClock(transport http.RoundTripper) {
	to.now = time.Now
	to.sleep = func(ctx context.Context, d time.Duration) error {
		to.slept = append(to.slept, d)
		return sleepContext(ctx, d)
	}
	to.http = &http.Client{Transport: transport}
}

// silentTransport takes every request and answers none, as a GitLab that
// accepts the connection and hangs: a request ends when its own time does.
type silentTransport struct{}

// RoundTrip waits for the request to be given up.
func (silentTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

// probeThen answers the readiness probe and leaves every other request to
// another transport.
type probeThen struct{ rest http.RoundTripper }

// RoundTrip answers the probe itself.
func (p probeThen) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/-/readiness" {
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	}
	return p.rest.RoundTrip(r)
}

// TestWaitForGitLab_Probe_IsPolledUntilGreenThenTheAPI holds the wait to
// polling the readiness probe every ten seconds until it answers below 400,
// and then the REST API until it answers anything, a 401 included.
func TestWaitForGitLab_Probe_IsPolledUntilGreenThenTheAPI(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		probes := 0
		to := newTestOrchestrator(t, nil)
		to.onTheBubblesClock(handlerTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/-/readiness" {
				if probes++; probes < 3 {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		})})
		if err := to.waitForGitLab(context.Background(), "http://gitlab.invalid/", bootTimeout); err != nil {
			t.Fatalf("waitForGitLab: %v", err)
		}
		if !slices.Equal(to.slept, []time.Duration{readinessInterval, readinessInterval}) {
			t.Fatalf("slept %v, want two readiness intervals", to.slept)
		}
		assertLines(t, to.out.String(), []string{"GitLab readiness probe OK after 20s", "API verified after 0s (HTTP 401); GitLab is ready"}, nil)
	})
}

// TestWaitForGitLab_NeverReady_GivesUpAtTheTimeout holds a probe that never
// goes green, and an API that never answers, to the error that names the
// wait, and to the wait ending when it says it does: the time the questions
// take is part of it, so an instance that hangs on each is given up as soon as
// one that refuses each.
func TestWaitForGitLab_NeverReady_GivesUpAtTheTimeout(t *testing.T) {
	const probeOut, apiOut = "GitLab did not become ready within 120s", "GitLab API did not respond within 120s after readiness"
	cases := []struct {
		name      string
		transport http.RoundTripper
		want      string
	}{
		{name: "probe refused", transport: refusingTransport{}, want: probeOut},
		{name: "probe hangs", transport: silentTransport{}, want: probeOut},
		{name: "api refused", transport: probeThen{refusingTransport{}}, want: apiOut},
		{name: "api hangs", transport: probeThen{silentTransport{}}, want: apiOut},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				to := newTestOrchestrator(t, nil)
				to.onTheBubblesClock(tc.transport)
				start := time.Now()
				err := to.waitForGitLab(context.Background(), "http://gitlab.invalid", 2*time.Minute)
				if err == nil || err.Error() != tc.want {
					t.Fatalf("waitForGitLab = %v, want %q", err, tc.want)
				}
				if took := time.Since(start); took != 2*time.Minute {
					t.Fatalf("the wait took %v, want the two minutes it names", took)
				}
			})
		})
	}
}

// TestWaitForGitLab_Interrupted_ReturnsTheContextsError holds a run that is
// interrupted while it waits to stopping at once, in either phase, with the
// context's error rather than one that says the wait ran out.
func TestWaitForGitLab_Interrupted_ReturnsTheContextsError(t *testing.T) {
	for name, transport := range map[string]http.RoundTripper{"probe": silentTransport{}, "api": probeThen{silentTransport{}}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				to := newTestOrchestrator(t, nil)
				to.onTheBubblesClock(transport)
				ctx, cancel := context.WithCancel(context.Background())
				time.AfterFunc(time.Second, cancel)
				start := time.Now()
				if err := to.waitForGitLab(ctx, "http://gitlab.invalid", bootTimeout); err != context.Canceled { //nolint:errorlint // The error itself is the contract.
					t.Fatalf("waitForGitLab = %v, want the context's error", err)
				}
				if took := time.Since(start); took != time.Second {
					t.Fatalf("the wait went on for %v", took)
				}
			})
		})
	}
}
