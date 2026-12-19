// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// bitbucket.go provisions the ephemeral Bitbucket Data Center fixture the
// Bitbucket Server import scenario imports from. It is the port of
// test/e2e/scripts/setup-bitbucket.sh, with that script's python3 read of the
// access token now encoding/json.
//
// It waits for the e2e-bitbucket service, whose unattended setup the compose
// file drives, to report RUNNING, then creates over REST the project E2E, the
// repository "fixture" with one commit (through the browse edit API, so no
// git client is involved), and an admin HTTP access token for GitLab's
// importer, and appends the BITBUCKET_SERVER_* variables to
// test/e2e/.env.docker. The URL written is the compose network's
// (http://e2e-bitbucket:7990), since GitLab, not the test process,
// dereferences it.
//
// It is best effort by design: a failure is a warning, and the import
// scenario falls back to its declared skip instead of failing the whole run.

package main

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The fixture Bitbucket provisions and the account it provisions it with.
const (
	bitbucketAdmin   = "admin"
	bitbucketProject = "E2E"
	bitbucketRepo    = "fixture"
)

// bitbucketPoll is how often the wait asks Bitbucket for its state.
const bitbucketPoll = 10 * time.Second

// setupBitbucket provisions the Bitbucket fixture at the address this machine
// reaches it on, waiting up to wait for it to start.
func (o *orchestrator) setupBitbucket(ctx context.Context, bitbucketURL string, wait time.Duration) {
	base := strings.TrimSuffix(bitbucketURL, "/")
	internal := o.getOr("E2E_BITBUCKET_INTERNAL_URL", "http://e2e-bitbucket:7990")
	password := o.get("E2E_BITBUCKET_ADMIN_PASSWORD")
	skip := func(reason string) {
		fmt.Fprintf(o.stdout, "      WARNING: %s; import_bitbucket_server e2e coverage will skip\n", reason)
	}
	if password == "" {
		skip("E2E_BITBUCKET_ADMIN_PASSWORD is not set (each run generates an ephemeral one)")
		return
	}

	fmt.Fprintf(o.stdout, "  Waiting for Bitbucket at %s (up to %ds)...\n", bitbucketURL, int(wait.Seconds()))
	if reason := o.waitForBitbucket(ctx, base, wait); reason != "" {
		skip(reason)
		return
	}
	fmt.Fprintln(o.stdout, "  Bitbucket is RUNNING")

	call := func(method, path string, body []byte, contentType string) (apiAnswer, error) {
		return o.do(ctx, apiRequest{
			method: method, url: base + path, body: body, contentType: contentType,
			basicUser: bitbucketAdmin, basicPassword: password, timeout: 60 * time.Second,
		})
	}
	// Creating the project and the repository again is as good as creating
	// them: a 409 from an earlier provisioning attempt passes.
	accepted := func(answer apiAnswer, err error, statuses ...int) bool {
		return err == nil && slices.Contains(statuses, answer.status)
	}
	fmt.Fprintf(o.stdout, "  Creating project %s and repository %s...\n", bitbucketProject, bitbucketRepo)
	answer, err := call(http.MethodPost, "/rest/api/1.0/projects",
		[]byte(`{"key":"`+bitbucketProject+`","name":"E2E Import Fixtures"}`), "application/json")
	if !accepted(answer, err, http.StatusCreated, http.StatusConflict) {
		skip("project creation failed (HTTP " + statusText(answer, err) + ")")
		return
	}
	answer, err = call(http.MethodPost, "/rest/api/1.0/projects/"+bitbucketProject+"/repos",
		[]byte(`{"name":"`+bitbucketRepo+`","scmId":"git","defaultBranch":"main"}`), "application/json")
	if !accepted(answer, err, http.StatusCreated, http.StatusConflict) {
		skip("repository creation failed (HTTP " + statusText(answer, err) + ")")
		return
	}

	// The initial commit, so the imported project has real content. A 409
	// means the file is there from an earlier run.
	body, contentType := multipartForm(map[string]string{
		"content": "# e2e import fixture", "message": "Initial commit", "branch": "main",
	}, []string{"content", "message", "branch"})
	answer, err = call(http.MethodPut, "/rest/api/1.0/projects/"+bitbucketProject+"/repos/"+bitbucketRepo+"/browse/README.md", body, contentType)
	if !accepted(answer, err, http.StatusOK, http.StatusCreated, http.StatusConflict) {
		skip("initial commit failed (HTTP " + statusText(answer, err) + ")")
		return
	}

	fmt.Fprintln(o.stdout, "  Minting HTTP access token for the importer...")
	name := "e2e-import-" + strconv.FormatInt(o.now().Unix(), 10)
	answer, err = call(http.MethodPut, "/rest/access-tokens/1.0/users/"+bitbucketAdmin,
		[]byte(`{"name":"`+name+`","permissions":["REPO_ADMIN","PROJECT_ADMIN"]}`), "application/json")
	token := ""
	if err == nil {
		token = jsonField(answer.body, "token")
	}
	if token == "" {
		skip("access token creation failed")
		return
	}
	if !o.appendEnv(
		"BITBUCKET_SERVER_URL="+internal,
		"BITBUCKET_SERVER_USERNAME="+bitbucketAdmin,
		"BITBUCKET_SERVER_TOKEN="+token,
		"BITBUCKET_SERVER_PROJECT_KEY="+bitbucketProject,
		"BITBUCKET_SERVER_REPO_SLUG="+bitbucketRepo,
	) {
		skip("the fixture's variables could not be written")
		return
	}
	fmt.Fprintf(o.stdout, "  Bitbucket fixture ready: %s %s/%s (vars appended to .env.docker)\n", internal, bitbucketProject, bitbucketRepo)
}

// waitForBitbucket asks Bitbucket for its state every bitbucketPoll until it
// reports RUNNING, and returns why it stopped waiting otherwise, or the empty
// string once it runs.
func (o *orchestrator) waitForBitbucket(ctx context.Context, base string, wait time.Duration) string {
	deadline := o.now().Add(wait)
	for {
		answer, err := o.doOnce(ctx, apiRequest{url: base + "/status", timeout: 10 * time.Second})
		state := ""
		if err == nil && answer.status < http.StatusBadRequest {
			state = string(answer.body)
		}
		if strings.Contains(state, "RUNNING") {
			return ""
		}
		if !o.now().Before(deadline) {
			if state == "" {
				state = "unreachable"
			}
			return fmt.Sprintf("Bitbucket did not reach RUNNING within %ds (last state: %s)", int(wait.Seconds()), state)
		}
		if o.sleep(ctx, bitbucketPoll) != nil {
			return "the wait for Bitbucket was interrupted"
		}
	}
}

// multipartForm encodes fields as multipart/form-data in the order given, as
// curl's -F arguments sent them, and returns the body and its content type.
func multipartForm(fields map[string]string, order []string) (body []byte, contentType string) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for _, key := range order {
		_ = writer.WriteField(key, fields[key])
	}
	_ = writer.Close()
	return buf.Bytes(), writer.FormDataContentType()
}
