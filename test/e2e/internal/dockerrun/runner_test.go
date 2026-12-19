// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestFirstComposeNetwork_Listings_GiveTheFirstNetwork holds the reader to
// both shapes compose has written its listing in, and to nothing when no
// container names a network.
func TestFirstComposeNetwork_Listings_GiveTheFirstNetwork(t *testing.T) {
	cases := []struct {
		name, listing, want string
	}{
		{name: "one object per line", listing: `{"Name":"e2e-gitlab-1","Networks":"e2e_default"}` + "\n" + `{"Networks":"other"}`, want: "e2e_default"},
		{name: "array", listing: `[{"Networks":" e2e_default , x"}]`, want: "e2e_default"},
		{name: "first container names none", listing: "\n" + `{"Networks":""}` + "\n" + `{"Networks":"later"}`, want: "later"},
		{name: "empty", listing: "", want: ""},
		{name: "not JSON", listing: "e2e_default", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := firstComposeNetwork(tc.listing); got != tc.want {
				t.Fatalf("firstComposeNetwork = %q, want %q", got, tc.want)
			}
		})
	}
}

// runnerDocker answers the docker commands the runner registration runs: the
// runner container is abc, the stack's network e2e_custom, and the step named
// failing exits 1.
func runnerDocker(failing string) func(c command) fakeAnswer {
	return func(c command) fakeAnswer {
		line := commandLine(c)
		if failing != "" && strings.Contains(line, failing) {
			return fakeAnswer{status: 1}
		}
		switch {
		case strings.HasSuffix(line, "ps -q gitlab-runner"):
			return fakeAnswer{stdout: "abc\n"}
		case strings.HasSuffix(line, "ps --format json"):
			return fakeAnswer{stdout: `{"Networks":"e2e_custom"}` + "\n"}
		}
		return fakeAnswer{}
	}
}

// TestRegisterRunner_Container_IsRegisteredOnTheStacksNetwork holds the
// registration to creating the runner with the provisioned token, waiting for
// GitLab from inside the container, and registering it on the stack's
// network with the internal URL.
func TestRegisterRunner_Container_IsRegisteredOnTheStacksNetwork(t *testing.T) {
	var header string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Get("Private-Token")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"token":"glrt-e2e"}`))
	}))
	defer server.Close()
	to := newTestOrchestrator(t, runnerDocker(""))
	writeFile(t, to.envDockerFile(), "GITLAB_TOKEN=glpat-e2e\nE2E_GITLAB_INTERNAL_URL=http://gitlab-e2e\n")
	cfg := to.testConfig(t)
	cfg.gitlabURL = server.URL
	if err := to.registerRunner(context.Background(), cfg); err != nil {
		t.Fatalf("registerRunner: %v", err)
	}
	if header != "glpat-e2e" {
		t.Fatalf("runner created with %q", header)
	}
	lines := to.runner.lines()
	want := "docker exec abc gitlab-runner register --non-interactive --url http://gitlab-e2e --token glrt-e2e --executor docker " +
		"--docker-image alpine:latest --docker-network-mode e2e_custom --description e2e-docker-runner"
	if !slices.Contains(lines, want) {
		t.Fatalf("no registration %q in %q", want, lines)
	}
	if !slices.Contains(lines, "docker exec abc sh -c "+runnerReadinessProbe+" sh http://gitlab-e2e") {
		t.Fatalf("GitLab was not awaited from inside the container: %q", lines)
	}
	if !strings.Contains(to.out.String(), "=== Runner registration complete ===") {
		t.Fatalf("stdout = %q", to.out.String())
	}
}

// TestRegisterRunner_Failures_AreReportedOrTolerated holds each step's
// failure to what the run does about it: a missing container, a compose that
// cannot name it and a failed pull or restart are tolerated, each said for
// what it is, and a GitLab the container cannot reach and a refused
// registration are not.
func TestRegisterRunner_Failures_AreReportedOrTolerated(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"token":"glrt-e2e"}`))
	}))
	defer server.Close()
	cases := []struct {
		name, failing, wantErr, wantOut string
		noContainer                     bool
	}{
		{name: "no container", noContainer: true, wantOut: "gitlab-runner container not found"},
		{name: "container query failed", failing: "ps -q gitlab-runner", wantOut: "docker compose could not say which container the gitlab-runner service runs in"},
		{name: "unreachable", failing: "sh -c", wantErr: "is not reachable from gitlab-runner after 2 attempts"},
		{name: "register refused", failing: "gitlab-runner register", wantErr: "gitlab-runner register failed"},
		{name: "pull failed", failing: "docker pull alpine", wantOut: "failed to pre-pull alpine:latest"},
		{name: "restart failed", failing: "gitlab-runner restart", wantOut: "=== Runner registration complete ==="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			docker := runnerDocker(tc.failing)
			if tc.noContainer {
				docker = nil // Every command succeeds and names nothing.
			}
			to := newTestOrchestrator(t, docker)
			to.set("E2E_RUNNER_INTERNAL_ATTEMPTS", "2")
			writeFile(t, to.envDockerFile(), "GITLAB_TOKEN=glpat-e2e\n")
			cfg := to.testConfig(t)
			cfg.gitlabURL = server.URL
			err := to.registerRunner(context.Background(), cfg)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("registerRunner = %v, want %q", err, tc.wantErr)
			}
			if printed := to.out.String() + to.errOut.String(); tc.wantOut != "" && !strings.Contains(printed, tc.wantOut) {
				t.Fatalf("printed %q, want %q", printed, tc.wantOut)
			}
		})
	}
}

// TestRegisterRunner_RefusedToken_FallsBackToRoot holds a token GitLab
// refuses to create a runner with to a retry as root, and an env file with no
// token to root from the start.
func TestRegisterRunner_RefusedToken_FallsBackToRoot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/oauth/token":
			_, _ = w.Write([]byte(`{"access_token":"root-oauth"}`))
		case r.Header.Get("Authorization") == "Bearer root-oauth" || r.Header.Get("Private-Token") == "glpat-root":
			_, _ = w.Write([]byte(`{"token":"glrt-root"}`))
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"403 Forbidden"}`))
		}
	}))
	defer server.Close()
	cases := []struct {
		name, env string
		rails     bool
	}{
		{name: "refused token, rails", env: "GITLAB_TOKEN=glpat-weak\n", rails: true},
		{name: "refused token, password", env: "GITLAB_TOKEN=glpat-weak\n"},
		{name: "no token", env: "E2E_MODE=docker\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, func(c command) fakeAnswer {
				line := commandLine(c)
				switch {
				case strings.Contains(line, "gitlab-rails runner"):
					if tc.rails {
						return fakeAnswer{stdout: "E2E_ROOT_TOKEN=glpat-root\n"}
					}
					return fakeAnswer{status: 1}
				case strings.HasSuffix(line, "ps -q gitlab-runner"):
					return fakeAnswer{}
				}
				return fakeAnswer{stdout: "x\n"}
			})
			writeFile(t, to.envDockerFile(), tc.env)
			cfg := to.testConfig(t)
			cfg.gitlabURL = server.URL
			if err := to.registerRunner(context.Background(), cfg); err != nil {
				t.Fatalf("registerRunner: %v\n%s", err, to.out)
			}
			if !strings.Contains(to.out.String(), "Runner authentication token obtained") {
				t.Fatalf("stdout = %q", to.out.String())
			}
		})
	}
}

// TestComposeNetwork_ListingThatFails_FallsBackToTheDefault holds the network
// to e2e_default when compose cannot list the stack or lists no network.
func TestComposeNetwork_ListingThatFails_FallsBackToTheDefault(t *testing.T) {
	for name, answer := range map[string]fakeAnswer{"fails": {status: 1}, "no network": {stdout: `{"Networks":""}`}} {
		t.Run(name, func(t *testing.T) {
			to := newTestOrchestrator(t, func(command) fakeAnswer { return answer })
			if got := to.composeNetwork(context.Background(), to.testConfig(t)); got != "e2e_default" {
				t.Fatalf("composeNetwork = %q", got)
			}
		})
	}
}
