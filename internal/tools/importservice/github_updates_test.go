// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// github_updates_test.go covers the restore of a project's GitHub updates:
// its body, the state it answers, the refusals before and after sending, its
// context and its card, and the continuous_sync stage of the import.
package importservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// newGitHubToken is the token the tests hand GitLab, which nothing may
// publish.
const newGitHubToken = "ghp_mustNotLeak"

// restoreInput restores the updates of project g/p.
var restoreInput = RestoreGitHubUpdatesInput{ProjectID: "g/p", PersonalAccessToken: newGitHubToken}

// TestRestoreGitHubUpdates_SendsTheTokenAndReadsTheState holds the request to
// its route and body and the answer to every field GitLab sends, an answer
// with no data to an empty map.
func TestRestoreGitHubUpdates_SendsTheTokenAndReadsTheState(t *testing.T) {
	tests := []struct {
		name, answer string
		want         GitHubUpdatesOutput
	}{
		{
			name: "restored without a webhook",
			answer: `{"state":"provider_canonical","read_only":true,"final_pass_incomplete":false,` +
				`"data":{"source":{"state":"current","last_updated_at":"2026-11-18T10:15:00Z","last_checked_at":"2026-11-18T10:16:00Z"}},"warning":"no webhook"}`,
			want: GitHubUpdatesOutput{
				State: "provider_canonical", ReadOnly: true, Warning: "no webhook",
				Data: map[string]GitHubUpdateState{"source": {State: "current", LastUpdatedAt: "2026-11-18T10:15:00Z", LastCheckedAt: "2026-11-18T10:16:00Z"}},
			},
		},
		{
			name:   "no data yet",
			answer: `{"state":"gitlab_canonical","read_only":false,"final_pass_incomplete":true}`,
			want:   GitHubUpdatesOutput{State: "gitlab_canonical", FinalPassIncomplete: true, Data: map[string]GitHubUpdateState{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var method, path string
			var sent map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				method, path = r.Method, r.URL.EscapedPath()
				if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
					t.Errorf("decoding the body: %v", err)
				}
				testutil.RespondJSON(w, http.StatusOK, tt.answer)
			}))
			out, err := RestoreGitHubUpdates(t.Context(), client, restoreInput)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if method != http.MethodPost || path != "/api/v4/projects/g%2Fp/import/github/sync/restore" {
				t.Errorf("sent %s %s, want the restore route", method, path)
			}
			if !reflect.DeepEqual(sent, map[string]any{"personal_access_token": newGitHubToken}) {
				t.Errorf("body keys differ from the one token GitLab takes: %d keys", len(sent))
			}
			if !reflect.DeepEqual(out, tt.want) {
				t.Errorf("answer = %+v, want %+v", out, tt.want)
			}
		})
	}
}

// TestRestoreGitHubUpdates_MissingInput_SendsNothing verifies a call without
// the project or the token is refused before any request.
func TestRestoreGitHubUpdates_MissingInput_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	for want, input := range map[string]RestoreGitHubUpdatesInput{
		"project_id":            {PersonalAccessToken: newGitHubToken},
		"personal_access_token": {ProjectID: "g/p", PersonalAccessToken: "  "},
	} {
		t.Run(want, func(t *testing.T) {
			if _, err := RestoreGitHubUpdates(t.Context(), client, input); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want it to name %s", err, want)
			}
		})
	}
}

// TestRestoreGitHubUpdates_Refusals_SayWhatToDo holds each documented status
// to what its hint has to say, every reason GitLab answers a 422 with
// included, another status to GitLab's own words, and none to carrying the
// token.
func TestRestoreGitHubUpdates_Refusals_SayWhatToDo(t *testing.T) {
	want := map[int][]string{
		http.StatusUnauthorized: {"GitHub rejected personal_access_token", "any other action of this session still works"},
		http.StatusForbidden:    {"Maintainer or Owner role", "Premium or Ultimate"},
		http.StatusNotFound:     {"no project of that ID or path", "optional_stages.continuous_sync", "older than 19.7"},
		http.StatusConflict:     {"not disconnected", "in progress"},
		http.StatusUnprocessableEntity: {
			"cannot read the GitHub repository", "reads a different one",
			"not imported with a personal access token", "import data is missing", "GitHub did not accept the request",
		},
		http.StatusTooManyRequests:     {"per minute and user"},
		http.StatusServiceUnavailable:  {"GitHub is not available"},
		http.StatusInternalServerError: {"refused"},
	}
	for status, texts := range want {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, status, `{"message":"refused"}`)
			}))
			_, err := RestoreGitHubUpdates(t.Context(), client, restoreInput)
			if err == nil || strings.Contains(err.Error(), newGitHubToken) {
				t.Fatalf("error = %v, want one without the token", err)
			}
			for _, text := range texts {
				if !strings.Contains(err.Error(), text) {
					t.Errorf("error = %v, want it to say %q", err, text)
				}
			}
		})
	}
}

// TestRestoreGitHubUpdates_CarriesTheHandlersContext proves the request
// carries the caller's context.
func TestRestoreGitHubUpdates_CarriesTheHandlersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	if _, err := RestoreGitHubUpdates(ctx, client, restoreInput); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestRestoreGitHubUpdates_RequestNotBuilt_EndsTheRestore verifies a request
// the client refuses to build ends the restore with that error under its
// operation, the restore's one request being the refused one, and without the
// token the request would have carried.
func TestRestoreGitHubUpdates_RequestNotBuilt_EndsTheRestore(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := RestoreGitHubUpdates(t.Context(), client, restoreInput)
	refused.AssertOnly(t, err, http.MethodPost, "/api/v4/projects/g%2Fp/import/github/sync/restore")
	if err == nil || !strings.HasPrefix(err.Error(), opRestoreGitHubUpdates+":") || strings.Contains(err.Error(), newGitHubToken) {
		t.Errorf("error = %v, want it under %q and without the token", err, opRestoreGitHubUpdates)
	}
}

// TestFormatGitHubUpdatesMarkdown_ListsEachTypeInOrder holds the card to the
// state, the warning and one escaped row per type of data, sorted.
func TestFormatGitHubUpdatesMarkdown_ListsEachTypeInOrder(t *testing.T) {
	md := FormatGitHubUpdatesMarkdown(GitHubUpdatesOutput{
		State: "provider_canonical", ReadOnly: true, Warning: "no webhook",
		Data: map[string]GitHubUpdateState{"source": {State: "current"}, "issues": {State: "a|b"}},
	})
	for _, want := range []string{"provider_canonical", "no webhook", "| issues | a&#124;b |", actionProjectGet} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("card lacks %q:\n%s", want, md)
			}
		})
	}
	if strings.Index(md, "| issues |") > strings.Index(md, "| source |") {
		t.Errorf("types are not in order:\n%s", md)
	}
	if bare := FormatGitHubUpdatesMarkdown(GitHubUpdatesOutput{State: "x"}); strings.Contains(bare, "Last checked") {
		t.Errorf("card has a table without data:\n%s", bare)
	}
}

// TestImportFromGitHub_ContinuousSync_IsSentOnlyWhenNamed holds the import's
// body: the stage client-go does not model is sent beside the others when the
// caller names it, and the body client-go writes goes out untouched otherwise.
func TestImportFromGitHub_ContinuousSync_IsSentOnlyWhenNamed(t *testing.T) {
	tests := []struct {
		name   string
		stages *GitHubOptionalStagesInput
		want   map[string]any
	}{
		{"named", &GitHubOptionalStagesInput{ContinuousSync: new(true), AttachmentsImport: new(false)}, map[string]any{"continuous_sync": true, "attachments_import": false}},
		{"left out", &GitHubOptionalStagesInput{AttachmentsImport: new(true)}, map[string]any{"attachments_import": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
					t.Errorf("decoding the body: %v", err)
				}
				testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"name":"p"}`)
			}))
			if _, err := ImportFromGitHub(t.Context(), client, ImportFromGitHubInput{RepoID: 7, TargetNamespace: "g", OptionalStages: tt.stages}); err != nil {
				t.Fatalf("error: %v", err)
			}
			if !reflect.DeepEqual(sent["optional_stages"], tt.want) {
				t.Errorf("optional_stages = %v, want %v", sent["optional_stages"], tt.want)
			}
			if sent["repo_id"] != float64(7) || sent["target_namespace"] != "g" {
				t.Errorf("the rest of the body changed: %v", sent)
			}
		})
	}
}
