// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// runner.go registers the compose stack's GitLab Runner with the instance, so
// the pipeline and job scenarios have a runner to run on. It is the port of
// test/e2e/scripts/register-runner.sh, with that script's two python3 reads
// now encoding/json.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// runnerDescription is what the runner is described as, which
// test/e2e/internal/fixture/pipeline.go looks it up by.
const runnerDescription = "e2e-docker-runner"

// runnerConfigEdit raises the runner's concurrency to four and makes it reuse
// a cached image, so a heavy job image is not pulled again on every run:
// single-job runners and cold pulls were the main source of flakes in the
// vulnerability lifecycle. It is idempotent, so a rerun leaves one canonical
// line of each, and it is sed because the runner image has no other editor.
const runnerConfigEdit = `
set -e
sed -i "s|^concurrent = [0-9]*$|concurrent = 4|" /etc/gitlab-runner/config.toml
sed -i "/^  pull_policy = /d" /etc/gitlab-runner/config.toml
sed -i "s|^  \[runners\.docker\]$|&\n  pull_policy = [\"if-not-present\"]|" /etc/gitlab-runner/config.toml
`

// runnerReadinessProbe asks GitLab's readiness probe from inside the runner
// container, with whichever of curl and wget the image carries. Each makes one
// try with a limit on it: the wait counts attempts, so an attempt with no end
// of its own would be a wait with none. curl's 30 seconds cover the whole
// try, and wget's bound the lookup, the connection and each silence of the
// answer, one at a time.
const runnerReadinessProbe = `
url="$1"
if command -v curl >/dev/null 2>&1; then
    curl -sf --max-time 30 "${url}/-/readiness?all=1" >/dev/null
elif command -v wget >/dev/null 2>&1; then
    wget -q -t 1 -T 30 --spider "${url}/-/readiness?all=1"
else
    exit 2
fi
`

// registerRunner creates an instance runner through the API and registers the
// compose stack's runner container with its token. A stack without a runner
// container, or a compose that cannot say which it is, is said so and is not a
// failure.
func (o *orchestrator) registerRunner(ctx context.Context, cfg *runConfig) error {
	base := strings.TrimSuffix(cfg.gitlabURL, "/")
	values, _ := godotenv.Read(o.envDockerFile())
	setting := func(key, fallback string) string {
		if value := values[key]; value != "" {
			return value
		}
		return o.getOr(key, fallback)
	}
	// The runner reaches GitLab by its name inside the compose network, not
	// by the address this machine reaches it at.
	internalURL := setting("E2E_GITLAB_INTERNAL_URL", "http://gitlab-e2e:80")

	fmt.Fprintln(o.stdout, "  [1/3] Selecting API credentials...")
	var header http.Header
	if token := setting("GITLAB_TOKEN", ""); token != "" {
		header = privateToken(token)
		fmt.Fprintf(o.stdout, "    Using admin PAT from %s\n", o.envDockerFile())
	} else {
		fmt.Fprintf(o.stdout, "    %s did not provide GITLAB_TOKEN; falling back to root bootstrap\n", o.envDockerFile())
		var err error
		if header, err = o.rootHeader(ctx, cfg); err != nil {
			return err
		}
	}

	fmt.Fprintln(o.stdout, "  [2/3] Creating runner via API...")
	token, refusal := o.createRunner(ctx, base, header)
	if token == "" {
		fmt.Fprintf(o.stdout, "    Runner creation failed with selected token (%s)\n", refusal)
		var err error
		if token, err = o.createRunnerAsRoot(ctx, cfg, base); err != nil {
			return err
		}
	}
	fmt.Fprintln(o.stdout, "    Runner authentication token obtained")

	fmt.Fprintln(o.stdout, "  [3/3] Configuring runner container...")
	container, ok := o.runnerContainer(ctx, cfg)
	if !ok {
		fmt.Fprintln(o.stderr, "WARN: docker compose could not say which container the gitlab-runner service runs in. Skipping runner registration.")
		return nil
	}
	if container == "" {
		fmt.Fprintln(o.stdout, "  WARN: gitlab-runner container not found. Skipping runner registration.")
		return nil
	}
	network := o.composeNetwork(ctx, cfg)

	fmt.Fprintf(o.stdout, "    Waiting for %s from runner container...\n", internalURL)
	if !o.waitForInternalGitLab(ctx, container, strings.TrimSuffix(internalURL, "/")) {
		return fmt.Errorf("GitLab internal URL %s is not reachable from gitlab-runner after %d attempts",
			internalURL, o.intSetting("E2E_RUNNER_INTERNAL_ATTEMPTS", 60))
	}

	if !o.succeeds(ctx, command{name: "docker", args: []string{
		"exec", container, "gitlab-runner", "register",
		"--non-interactive",
		"--url", internalURL,
		"--token", token,
		"--executor", "docker",
		"--docker-image", "alpine:latest",
		"--docker-network-mode", network,
		"--description", runnerDescription,
	}, stdout: o.stdout, stderr: o.stderr}) {
		return errors.New("gitlab-runner register failed")
	}

	// The runner's Docker socket is mounted read-only, so the runner cannot
	// pull; the host pre-pulls the job image every fixture uses, or a job's
	// first run can stall on a pull. A cached image makes this a no-op, and a
	// failure leaves the runner's if-not-present policy to try on first use.
	fmt.Fprintln(o.stdout, "    Pre-pulling runner job image...")
	if o.succeeds(ctx, command{name: "docker", args: []string{"pull", "alpine:latest"}}) {
		fmt.Fprintln(o.stdout, "    Pulled alpine:latest")
	} else {
		fmt.Fprintln(o.stdout, "    WARN: failed to pre-pull alpine:latest (network/DNS/rate-limit); runner will retry on first job")
	}

	if !o.succeeds(ctx, command{name: "docker", args: []string{"exec", container, "sh", "-c", runnerConfigEdit}, stdout: o.stdout, stderr: o.stderr}) {
		return errors.New("the runner's configuration could not be edited")
	}
	// The restart can fail for reasons that do not matter, the runner being
	// already up with the configuration register wrote; the next poll picks
	// the edit up, so a failure is a warning.
	if !o.succeeds(ctx, command{name: "docker", args: []string{"exec", container, "gitlab-runner", "restart"}, stdout: o.stdout}) {
		fmt.Fprintf(o.stderr, "WARN: gitlab-runner restart failed inside %s (runner is already running; the concurrent/pull_policy config edit will apply on the next poll)\n", container)
	}
	fmt.Fprintln(o.stdout)
	fmt.Fprintln(o.stdout, "=== Runner registration complete ===")
	return nil
}

// runnerContainer returns the container the stack's runner service runs in,
// empty when it runs in none, and whether compose could say.
func (o *orchestrator) runnerContainer(ctx context.Context, cfg *runConfig) (string, bool) {
	container, status, err := o.output(ctx, command{name: "docker", args: append(append([]string{}, cfg.compose...), "ps", "-q", "gitlab-runner")})
	return strings.TrimSpace(container), err == nil && status == 0
}

// rootHeader authenticates as root and returns the header that names the
// token it got.
func (o *orchestrator) rootHeader(ctx context.Context, cfg *runConfig) (http.Header, error) {
	token, isPAT, err := o.authenticateRoot(ctx, cfg, "e2e-runner-bootstrap")
	if err != nil {
		return nil, err
	}
	if isPAT {
		return privateToken(token), nil
	}
	return bearer(token), nil
}

// createRunnerAsRoot creates the runner again with a root token, minted
// through Rails or, failing that, from root's password, for a selected token
// GitLab refused to create a runner with.
func (o *orchestrator) createRunnerAsRoot(ctx context.Context, cfg *runConfig, base string) (string, error) {
	fmt.Fprintln(o.stdout, "    Bootstrapping root PAT via GitLab Rails and retrying...")
	var header http.Header
	if pat := o.bootstrapRootToken(ctx, cfg, "e2e-runner-bootstrap"); pat != "" {
		header = privateToken(pat)
	} else {
		var err error
		if header, err = o.rootHeader(ctx, cfg); err != nil {
			return "", errors.New("failed to obtain root API token for runner creation")
		}
	}
	token, refusal := o.createRunner(ctx, base, header)
	if token == "" {
		return "", fmt.Errorf("failed to create runner via API (%s)", refusal)
	}
	return token, nil
}

// createRunner creates an instance runner and returns its authentication
// token, or the empty string and what GitLab answered.
func (o *orchestrator) createRunner(ctx context.Context, base string, header http.Header) (token, refusal string) {
	answer, err := o.do(ctx, apiRequest{
		method: http.MethodPost, url: base + "/api/v4/user/runners", header: header,
		body: form(
			"runner_type", "instance_type",
			"description", runnerDescription,
			"tag_list", "e2e,docker",
			"run_untagged", "true",
		),
		contentType: formContentType, timeout: 30 * time.Second, retries: 3,
	})
	if token = jsonField(answer.body, "token"); err == nil && token != "" {
		return token, ""
	}
	return "", "HTTP " + statusText(answer, err) + ": " + clip(answer.body, 300)
}

// composeNetwork returns the network compose created for the stack, whose
// name follows the directory the compose file sits in, so the runner's job
// containers join it. It reads the first network of the first container
// compose lists, and falls back to e2e_default.
func (o *orchestrator) composeNetwork(ctx context.Context, cfg *runConfig) string {
	out, status, err := o.output(ctx, command{name: "docker", args: append(append([]string{}, cfg.compose...), "ps", "--format", "json")})
	if err != nil || status != 0 {
		return "e2e_default"
	}
	if network := firstComposeNetwork(out); network != "" {
		return network
	}
	return "e2e_default"
}

// composeContainer is the one field of a `docker compose ps --format json`
// row this needs.
type composeContainer struct {
	Networks string `json:"Networks"`
}

// firstComposeNetwork reads the first network compose names, from one JSON
// object per line as compose writes it today, or from one array as older
// releases did, and returns the empty string when it names none.
func firstComposeNetwork(listing string) string {
	for line := range strings.SplitSeq(listing, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rows []composeContainer
		var row composeContainer
		switch {
		case json.Unmarshal([]byte(line), &row) == nil:
			rows = []composeContainer{row}
		case json.Unmarshal([]byte(line), &rows) == nil:
		default:
			return ""
		}
		for _, row := range rows {
			for network := range strings.SplitSeq(row.Networks, ",") {
				if network = strings.TrimSpace(network); network != "" {
					return network
				}
			}
		}
	}
	return ""
}

// waitForInternalGitLab waits for GitLab to answer its readiness probe from
// inside the runner container, at the address the runner registers with.
func (o *orchestrator) waitForInternalGitLab(ctx context.Context, container, internalURL string) bool {
	attempts := o.intSetting("E2E_RUNNER_INTERNAL_ATTEMPTS", 60)
	interval := time.Duration(o.intSetting("E2E_RUNNER_INTERNAL_INTERVAL", 5)) * time.Second
	for attempt := 1; attempt <= attempts; attempt++ {
		if o.succeeds(ctx, command{name: "docker", args: []string{"exec", container, "sh", "-c", runnerReadinessProbe, "sh", internalURL}}) {
			return true
		}
		fmt.Fprintf(o.stdout, "    Internal GitLab URL not reachable from runner (%d/%d), retrying in %ds...\n", attempt, attempts, int(interval.Seconds()))
		if o.sleep(ctx, interval) != nil {
			return false
		}
	}
	return false
}
