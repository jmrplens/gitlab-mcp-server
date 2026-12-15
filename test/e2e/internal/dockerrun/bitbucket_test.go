// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestSetupBitbucket_Fixture_IsProvisionedAndItsVariablesWritten holds the
// Bitbucket provisioning to the project, the repository, the commit and the
// token, made as the admin, and to the variables the import scenario reads.
func TestSetupBitbucket_Fixture_IsProvisionedAndItsVariablesWritten(t *testing.T) {
	stub := &stubInstance{}
	server := httptest.NewServer(stub)
	defer server.Close()
	to := newTestOrchestrator(t, nil)
	to.set("E2E_BITBUCKET_ADMIN_PASSWORD", "pw")
	writeFile(t, to.envDockerFile(), "")
	to.setupBitbucket(context.Background(), server.URL+"/", 420*time.Second)
	env, _ := os.ReadFile(to.envDockerFile())
	want := "BITBUCKET_SERVER_URL=http://e2e-bitbucket:7990\nBITBUCKET_SERVER_USERNAME=admin\nBITBUCKET_SERVER_TOKEN=bbt-e2e\n" +
		"BITBUCKET_SERVER_PROJECT_KEY=E2E\nBITBUCKET_SERVER_REPO_SLUG=fixture\n"
	if string(env) != want {
		t.Fatalf(".env.docker = %q, want %q", env, want)
	}
	if !strings.Contains(to.out.String(), "Bitbucket fixture ready: http://e2e-bitbucket:7990 E2E/fixture") {
		t.Fatalf("stdout = %q", to.out.String())
	}
}

// TestSetupBitbucket_Failures_SkipTheImportCoverage holds every failure of
// the provisioning to a warning that the import will skip, and nothing
// written.
func TestSetupBitbucket_Failures_SkipTheImportCoverage(t *testing.T) {
	cases := []struct {
		name, failing, password, want string
	}{
		{name: "no password", want: "E2E_BITBUCKET_ADMIN_PASSWORD is not set"},
		{name: "never running", failing: "GET /status", password: "pw", want: "Bitbucket did not reach RUNNING within 30s (last state: unreachable)"},
		{name: "project refused", failing: "POST /rest/api/1.0/projects", password: "pw", want: "project creation failed (HTTP 403)"},
		{name: "repository refused", failing: "POST /rest/api/1.0/projects/E2E/repos", password: "pw", want: "repository creation failed (HTTP 403)"},
		{name: "commit refused", failing: "PUT /rest/api/1.0/projects/E2E/repos/fixture/browse/README.md", password: "pw", want: "initial commit failed (HTTP 403)"},
		{name: "token refused", failing: "PUT /rest/access-tokens/1.0/users/admin", password: "pw", want: "access token creation failed"},
		{name: "variables unwritable", password: "pw", want: "the fixture's variables could not be written"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubInstance{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method+" "+r.URL.Path == tc.failing {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				stub.ServeHTTP(w, r)
			}))
			defer server.Close()
			to := newTestOrchestrator(t, nil)
			clock := time.Unix(1_700_000_000, 0)
			to.now = func() time.Time { clock = clock.Add(10 * time.Second); return clock }
			to.set("E2E_BITBUCKET_ADMIN_PASSWORD", tc.password)
			to.setupBitbucket(context.Background(), server.URL, 30*time.Second)
			if !strings.Contains(to.out.String(), "WARNING: "+tc.want) || !strings.Contains(to.out.String(), "; import_bitbucket_server e2e coverage will skip\n") {
				t.Fatalf("stdout = %q, want %q", to.out.String(), tc.want)
			}
			if _, err := os.Stat(to.envDockerFile()); !os.IsNotExist(err) {
				t.Fatal("variables were written")
			}
		})
	}
}

// TestMultipartForm_Fields_AreWrittenInOrder holds the commit body to the
// fields curl's -F arguments sent, in their order.
func TestMultipartForm_Fields_AreWrittenInOrder(t *testing.T) {
	body, contentType := multipartForm(map[string]string{"content": "# x", "message": "m", "branch": "main"}, []string{"content", "message", "branch"})
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatal(err)
	}
	reader := multipart.NewReader(strings.NewReader(string(body)), params["boundary"])
	var names []string
	for {
		part, partErr := reader.NextPart()
		if partErr != nil {
			break
		}
		names = append(names, part.FormName())
	}
	if strings.Join(names, ",") != "content,message,branch" {
		t.Fatalf("fields = %q", names)
	}
}
