// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// mirroring_test.go contains unit tests for project pull mirror operations.
package projects

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Test paths for mirroring operations.
const (
	pathProject42MirrorPull = "/api/v4/projects/42/mirror/pull"

	pullMirrorJSON = `{
		"id":5,
		"enabled":true,
		"url":"https://github.com/example/repo.git",
		"update_status":"finished",
		"mirror_trigger_builds":true,
		"only_mirror_protected_branches":false,
		"mirror_overwrites_diverged_branches":false
	}`
)

// TestGetPullMirror_Success verifies GetPullMirror returns the configured pull mirror for a project when the GitLab API responds with HTTP 200.
func TestGetPullMirror_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProject42MirrorPull {
			testutil.RespondJSON(w, http.StatusOK, pullMirrorJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := GetPullMirror(context.Background(), client, GetPullMirrorInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 5 {
		t.Errorf("ID = %d, want 5", out.ID)
	}
	if !out.Enabled {
		t.Error("Enabled = false, want true")
	}
	if out.URL != "https://github.com/example/repo.git" {
		t.Errorf("URL = %q, want %q", out.URL, "https://github.com/example/repo.git")
	}
	if out.UpdateStatus != "finished" {
		t.Errorf("UpdateStatus = %q, want %q", out.UpdateStatus, "finished")
	}
}

// TestGetPullMirror_EmptyProjectID verifies GetPullMirror returns an error when ProjectID is empty.
func TestGetPullMirror_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetPullMirror(context.Background(), client, GetPullMirrorInput{})
	if err == nil {
		t.Fatal(errEmptyProjID)
	}
}

// TestGetPullMirror_APIError verifies GetPullMirror returns an error when the GitLab API responds with HTTP 400.
func TestGetPullMirror_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := GetPullMirror(context.Background(), client, GetPullMirrorInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetPullMirror_NotMirroredHint verifies GitLab's 400 response for projects
// without pull mirroring points callers to the configure action.
func TestGetPullMirror_NotMirroredHint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"The project is not mirrored"}`)
	}))
	_, err := GetPullMirror(context.Background(), client, GetPullMirrorInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	for _, want := range []string{"not mirrored", "pull_mirror_configure", "pull_mirror_get"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error missing %q: %v", want, err)
			}
		})
	}
}

// TestConfigurePullMirror_Success verifies ConfigurePullMirror issues PUT to the pull mirror endpoint and returns the updated configuration on HTTP 200.
func TestConfigurePullMirror_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProject42MirrorPull {
			testutil.RespondJSON(w, http.StatusOK, pullMirrorJSON)
			return
		}
		http.NotFound(w, r)
	}))
	enabled := true
	out, err := ConfigurePullMirror(context.Background(), client, ConfigurePullMirrorInput{
		ProjectID: "42", Enabled: &enabled, URL: "https://github.com/example/repo.git",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 5 {
		t.Errorf("ID = %d, want 5", out.ID)
	}
	if !out.Enabled {
		t.Error("Enabled = false, want true")
	}
}

// TestConfigurePullMirror_EmptyProjectID verifies ConfigurePullMirror returns an error when ProjectID is empty.
func TestConfigurePullMirror_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := ConfigurePullMirror(context.Background(), client, ConfigurePullMirrorInput{})
	if err == nil {
		t.Fatal(errEmptyProjID)
	}
}

// TestConfigurePullMirror_APIError verifies ConfigurePullMirror returns the
// HTTP 400 GitLab answers its write with. The setting it sends is one that asks
// for no confirmation: with enabled, the call would end at the question, before
// the write.
func TestConfigurePullMirror_APIError(t *testing.T) {
	var writes atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			writes.Add(1)
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := ConfigurePullMirror(t.Context(), client, ConfigurePullMirrorInput{ProjectID: "42", MirrorTriggerBuilds: new(true)})
	if !toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
		t.Errorf("error = %v, want the 400 of the write", err)
	}
	if got := writes.Load(); got != 1 {
		t.Errorf("%d writes were sent, want 1", got)
	}
}

// TestConfigurePullMirror_NoSetting_IsRefusedBeforeAnyRequest holds a call that
// names no setting, with or without a confirmation, to a refusal that names
// every one it could have sent: GitLab requires at least one
// (at_least_one_of in ee/lib/api/project_mirror.rb), and the suggestion of its
// other 400 would send the caller after a url it never gave.
func TestConfigurePullMirror_NoSetting_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("%s %s was sent, want nothing sent", r.Method, r.URL)
		testutil.RespondJSON(w, http.StatusBadRequest, `{"error":"at least one parameter must be provided"}`)
	}))
	for _, testCase := range []struct {
		name  string
		input ConfigurePullMirrorInput
	}{
		{name: "the project alone", input: ConfigurePullMirrorInput{ProjectID: "42"}},
		{name: "a confirmation and no setting", input: ConfigurePullMirrorInput{ProjectID: "42", Confirm: true}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := ConfigurePullMirror(t.Context(), client, testCase.input)
			if err == nil {
				t.Fatal("no error for a call with no setting")
			}
			for _, setting := range []string{"enabled", "url", "auth_user", "auth_password", "mirror_branch_regex", "mirror_trigger_builds", "only_mirror_protected_branches", "mirror_overwrites_diverged_branches"} {
				if !strings.Contains(err.Error(), setting) {
					t.Errorf("error = %q, want it to name %s", err, setting)
				}
			}
			if strings.Contains(err.Error(), "verify url") {
				t.Errorf("error = %q, want no word about a url nobody gave", err)
			}
		})
	}
}

// TestConfigurePullMirror_ContextCancelled verifies ConfigurePullMirror returns an error when the request context is already cancelled.
func TestConfigurePullMirror_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := ConfigurePullMirror(ctx, client, ConfigurePullMirrorInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpectedCtxErr)
	}
}

// TestStartMirroring_Success verifies StartMirroring triggers an immediate pull mirror sync and succeeds on HTTP 200.
func TestStartMirroring_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProject42MirrorPull {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	err := StartMirroring(context.Background(), client, StartMirroringInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestStartMirroring_EmptyProjectID verifies StartMirroring returns an error when ProjectID is empty.
func TestStartMirroring_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	err := StartMirroring(context.Background(), client, StartMirroringInput{})
	if err == nil {
		t.Fatal(errEmptyProjID)
	}
}

// TestStartMirroring_APIError verifies StartMirroring returns an error when the GitLab API responds with HTTP 400.
func TestStartMirroring_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	err := StartMirroring(context.Background(), client, StartMirroringInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestFormatPullMirrorMarkdown_NonEmpty verifies the whole pull mirror card:
// the source URL as a code span, the flags as glyphs, and no row for anything
// GitLab did not send.
func TestFormatPullMirrorMarkdown_NonEmpty(t *testing.T) {
	md := FormatPullMirrorMarkdown(PullMirrorOutput{
		ID: 5, Enabled: true, URL: "https://github.com/example/repo.git",
	})
	want := "## Pull Mirror (ID: 5)\n\n" +
		"- **Enabled**: ✅\n" +
		"- **URL**: `https://github.com/example/repo.git`\n" +
		"- **Trigger Builds**: ❌\n" +
		"- **Only Protected Branches**: ❌\n" +
		"- **Overwrite Diverged Branches**: ❌\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Use action 'project.pull_mirror_configure' to modify the mirror settings\n" +
		"- Use action 'project.start_mirroring' to trigger an immediate update\n"
	if md != want {
		t.Errorf("FormatPullMirrorMarkdown()\n got: %q\nwant: %q", md, want)
	}
}

// TestFormatPullMirrorMarkdown_FullFields verifies the rows GitLab fills for a
// mirror that has run: the status, the remote's own error text, the three
// timestamps in the display form, and the branch regex as a code span.
func TestFormatPullMirrorMarkdown_FullFields(t *testing.T) {
	md := FormatPullMirrorMarkdown(PullMirrorOutput{
		ID: 5, Enabled: true, URL: "https://github.com/example/repo.git",
		UpdateStatus:           "failed",
		LastError:              "authentication failed",
		LastSuccessfulUpdateAt: "2026-03-10T09:00:00Z",
		LastUpdateAt:           "2026-03-11T09:00:00Z",
		LastUpdateStartedAt:    "2026-03-11T08:59:00Z",
		MirrorTriggerBuilds:    true,
		MirrorBranchRegex:      "^(main|release/.*)$",
	})
	want := "## Pull Mirror (ID: 5)\n\n" +
		"- **Enabled**: ✅\n" +
		"- **URL**: `https://github.com/example/repo.git`\n" +
		"- **Update Status**: failed\n" +
		"- **Last Error**: authentication failed\n" +
		"- **Last Successful Update**: 10 Mar 2026 09:00 UTC\n" +
		"- **Last Update**: 11 Mar 2026 09:00 UTC\n" +
		"- **Last Update Started**: 11 Mar 2026 08:59 UTC\n" +
		"- **Trigger Builds**: ✅\n" +
		"- **Only Protected Branches**: ❌\n" +
		"- **Overwrite Diverged Branches**: ❌\n" +
		"- **Branch Regex**: `^(main|release/.*)$`\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Use action 'project.pull_mirror_configure' to modify the mirror settings\n" +
		"- Use action 'project.start_mirroring' to trigger an immediate update\n"
	if md != want {
		t.Errorf("FormatPullMirrorMarkdown()\n got: %q\nwant: %q", md, want)
	}
}

// TestGetPullMirror_NotMirroredNeedsBothTheStatusAndTheMessage verifies that
// GitLab's "not mirrored" refusal is recognized only as the 400 that carries
// that text: a 400 about something else and a 404 that happens to say it are
// not a project without a mirror, and get the project verification hint
// instead of being told to configure mirroring.
func TestGetPullMirror_NotMirroredNeedsBothTheStatusAndTheMessage(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		status int
		body   string
	}{
		{"a bad request about something else", http.StatusBadRequest, `{"message":"url is blocked"}`},
		{"a not-found that mentions mirroring", http.StatusNotFound, `{"message":"404 not mirrored project not found"}`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, testCase.status, testCase.body)
			}))
			_, err := GetPullMirror(context.Background(), client, GetPullMirrorInput{ProjectID: "42"})
			if err == nil || strings.Contains(err.Error(), "configure pull mirroring first") {
				t.Errorf("error = %v, want a refusal that does not read as an unconfigured mirror", err)
			}
		})
	}
}

// TestPullMirror_Refusals_NameWhatTheStatusMeans holds the three pull mirror
// actions to the hint each refusal can be right about. GitLab answers 403 to a
// caller below Maintainer and to every caller of a project that has no pull
// mirroring at all, an unlicensed Enterprise Edition without registration
// features among them (measured on 19.7.0-ee), so that status names both, and
// a project nobody can find or a setting GitLab refuses names neither.
func TestPullMirror_Refusals_NameWhatTheStatusMeans(t *testing.T) {
	const denied = "pull mirroring requires the Maintainer role or higher. " + pullMirrorNeedHint
	calls := map[string]func(*gitlabclient.Client) error{
		"get": func(c *gitlabclient.Client) error {
			_, err := GetPullMirror(t.Context(), c, GetPullMirrorInput{ProjectID: "42"})
			return err
		},
		"configure": func(c *gitlabclient.Client) error {
			_, err := ConfigurePullMirror(t.Context(), c, ConfigurePullMirrorInput{ProjectID: "42", MirrorTriggerBuilds: new(true)})
			return err
		},
		"start": func(c *gitlabclient.Client) error {
			return StartMirroring(t.Context(), c, StartMirroringInput{ProjectID: "42"})
		},
	}
	for _, tt := range []struct {
		name, call string
		status     int
		body, want string
	}{
		{"get without the permission", "get", http.StatusForbidden, `{"message":"403 Forbidden"}`, denied},
		{"get of an unknown project", "get", http.StatusNotFound, `{"message":"404 Project Not Found"}`, "verify project_id with project.get"},
		{"configure without the permission", "configure", http.StatusForbidden, `{"message":"403 Forbidden"}`, denied},
		{"configure with a url GitLab refuses", "configure", http.StatusBadRequest, `{"message":"Import url is blocked"}`, "verify url, and send only one of only_mirror_protected_branches and mirror_branch_regex"},
		{"start without the permission", "start", http.StatusForbidden, `{"message":"403 Forbidden"}`, denied},
		{"start of an unknown project", "start", http.StatusNotFound, `{"message":"404 Project Not Found"}`, "verify project_id with project.get"},
		{"start of a project without a mirror", "start", http.StatusBadRequest, `{"message":"The project is not mirrored"}`, "configure pull mirroring first with project.pull_mirror_configure"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			err := calls[tt.call](client)
			if err == nil || !strings.Contains(err.Error(), "Suggestion: "+tt.want) {
				t.Fatalf("error = %v, want the suggestion %q", err, tt.want)
			}
			if named := strings.Contains(err.Error(), pullMirrorNeedHint); named != (tt.want == denied) {
				t.Errorf("error = %v, names what pull mirroring needs: %t, want that on a missing permission alone", err, named)
			}
		})
	}
}

// TestConfigurePullMirror_SendsExactlyWhatTheCallerSet holds the configure
// body to the caller's own settings: a call naming one setting sends that one
// alone, and one naming every setting sends each under its own key,
// the overwrite flag off so that the call arms nothing and needs no
// confirmation. A flag the caller cleared has to reach GitLab as false, which
// is what tells this from a call that never mentioned it.
func TestConfigurePullMirror_SendsExactlyWhatTheCallerSet(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		input ConfigurePullMirrorInput
		want  string
	}{
		{
			name:  "one setting",
			input: ConfigurePullMirrorInput{ProjectID: "42", MirrorTriggerBuilds: new(false)},
			want:  `{"mirror_trigger_builds":false}`,
		},
		{
			name: "every setting",
			input: ConfigurePullMirrorInput{
				ProjectID: "42", Enabled: new(true), URL: mirrorSourceURL,
				AuthUser: new("mirror-user"), AuthPassword: new("mirror-secret"), MirrorBranchRegex: new("^release/"),
				MirrorTriggerBuilds: new(true), OnlyMirrorProtectedBranches: new(false), MirrorOverwritesDivergedBranches: new(false),
			},
			want: `{"enabled":true,"url":"` + mirrorSourceURL + `","auth_user":"mirror-user","auth_password":"mirror-secret",` +
				`"mirror_branch_regex":"^release/","mirror_trigger_builds":true,"only_mirror_protected_branches":false,"mirror_overwrites_diverged_branches":false}`,
		},
		{
			// An empty credential or regex is the caller removing it, sent
			// as such rather than dropped as unset (issue 1306). Removing the
			// regex can widen the branches an overwriting mirror reaches, so
			// the overwrite goes off with it here, which needs no read.
			name: "credentials and regex emptied",
			input: ConfigurePullMirrorInput{
				ProjectID: "42", AuthUser: new(""), AuthPassword: new(""), MirrorBranchRegex: new(""),
				MirrorOverwritesDivergedBranches: new(false),
			},
			want: `{"auth_user":"","auth_password":"","mirror_branch_regex":"","mirror_overwrites_diverged_branches":false}`,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			client := bodyAssertingClient(t, http.MethodPut, pathProject42MirrorPull, testCase.want, http.StatusOK, pullMirrorJSON)
			if _, err := ConfigurePullMirror(t.Context(), client, testCase.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestGetPullMirror_EachKeyIsPublishedUnderItsOwnName holds the pull mirror
// to what GitLab sent: its four flags one at a time, and its scalars and
// three timestamps together with no two alike.
func TestGetPullMirror_EachKeyIsPublishedUnderItsOwnName(t *testing.T) {
	get := func(client *gitlabclient.Client) (any, error) {
		return GetPullMirror(t.Context(), client, GetPullMirrorInput{ProjectID: "42"})
	}
	assertFlagsPublishedOneAtATime(t, []reflect.Type{reflect.TypeFor[gl.ProjectPullMirrorDetails]()}, nil, nil, oneKeyJSON, get)
	fixture := distinctScalarFixture(reflect.TypeFor[gl.ProjectPullMirrorDetails]())
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, mustJSON(t, fixture))
	}))
	out, err := get(client)
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	assertPublishedAsSent(t, fixture, out, nil)
}
