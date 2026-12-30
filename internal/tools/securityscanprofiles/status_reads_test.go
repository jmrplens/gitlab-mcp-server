// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// status_reads_test.go holds the list of a project's scan profile statuses to
// what it adds to client-go's, and to the older document it falls back to.
package securityscanprofiles

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// undefinedFieldBody is how GitLab refuses a document naming a field it does
// not have.
const undefinedFieldBody = `{"errors":[{"message":"Field 'projectCount' doesn't exist on type 'ScanProfileType'","extensions":{"code":"undefinedField"}}]}`

// statusJSON is one status as GitLab 19.0 answers it, open at the end of its
// profile for what 19.7 adds.
const statusJSON = `{"status":"FAILED","consecutiveFailureCount":3,"consecutiveSuccessCount":0,"lastScanAt":"2026-05-06T07:08:09Z","buildId":"gid://gitlab/Ci::Build/90",
	"scanProfile":{"id":"gid://gitlab/Security::ScanProfile/31","name":"SAST (default)","scanType":"SAST","description":"Finds flaws.","gitlabRecommended":true,
	"createdAt":"2026-01-02T03:04:05Z","updatedAt":"2026-02-03T04:05:06Z","triggers":["DEFAULT_BRANCH_PIPELINE","MERGE_REQUEST_PIPELINE"]`

// wantStatus is [statusJSON] converted.
func wantStatus() ScanProfileStatus {
	return ScanProfileStatus{
		Status: "FAILED", ConsecutiveFailureCount: 3, LastScanAt: "2026-05-06T07:08:09Z", BuildID: 90,
		ScanProfile: ScanProfile{
			ID: "gid://gitlab/Security::ScanProfile/31", Name: "SAST (default)", ScanType: "SAST", Description: "Finds flaws.", GitLabRecommended: true,
			Triggers:  []string{"DEFAULT_BRANCH_PIPELINE", "MERGE_REQUEST_PIPELINE"},
			CreatedAt: "2026-01-02T03:04:05Z", UpdatedAt: "2026-02-03T04:05:06Z",
		},
	}
}

// statusesServer answers each document with its body, recording what it was
// sent, and an undefined field for a document it is given no body for.
func statusesServer(t *testing.T, sent *[]string, bodies map[string]string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decoding the GraphQL envelope: %v", err)
		}
		*sent = append(*sent, request.Query)
		body, served := bodies[request.Query]
		if !served {
			body = undefinedFieldBody
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	})
}

// TestListProjectStatuses_Release197_PublishesTheTriggerSettings verifies the
// newest document's answer: the settings of each trigger under GitLab's names,
// without the ones GitLab answered as null, and a trigger with no typed
// configuration as the trigger alone.
func TestListProjectStatuses_Release197_PublishesTheTriggerSettings(t *testing.T) {
	var sent []string
	client := testutil.NewTestClient(t, statusesServer(t, &sent, map[string]string{
		statusesQuery197: `{"data":{"project":{"scanProfileStatuses":[` + statusJSON + `,"projectCount":0,"triggerSettings":[
			{"triggerType":"DEFAULT_BRANCH_PIPELINE","configuration":{"excludedPaths":["spec"],"gitlabAdvSastIncrScan":false,"imageSuffix":null}},
			{"triggerType":"MERGE_REQUEST_PIPELINE","configuration":{"imageSuffix":null}},
			{"triggerType":"GIT_PUSH_EVENT","configuration":null}]}}]}}}`,
	}))
	out, err := ListProjectStatuses(t.Context(), client, ListProjectStatusesInput{ProjectFullPath: "group/project"})
	if err != nil {
		t.Fatalf("ListProjectStatuses() unexpected error: %v", err)
	}
	want := wantStatus()
	want.ScanProfile.ProjectCount = new(0)
	want.ScanProfile.TriggerSettings = []TriggerSetting{
		{TriggerType: "DEFAULT_BRANCH_PIPELINE", Configuration: map[string]any{"excludedPaths": []any{"spec"}, "gitlabAdvSastIncrScan": false}},
		{TriggerType: "MERGE_REQUEST_PIPELINE"},
		{TriggerType: "GIT_PUSH_EVENT"},
	}
	if !reflect.DeepEqual(out.Statuses, []ScanProfileStatus{want}) {
		t.Errorf("Statuses =\n%+v\nwant:\n%+v", out.Statuses, want)
	}
	if len(sent) != 1 {
		t.Errorf("sent %d documents, want the newest alone", len(sent))
	}
}

// TestListProjectStatuses_Release190_IsAskedAgainWithoutTheSettings verifies
// that a release without the newest fields still answers, and that its project
// count is left out rather than published as zero.
func TestListProjectStatuses_Release190_IsAskedAgainWithoutTheSettings(t *testing.T) {
	var sent []string
	client := testutil.NewTestClient(t, statusesServer(t, &sent, map[string]string{
		statusesQuery190: `{"data":{"project":{"scanProfileStatuses":[` + statusJSON + `}}]}}}`,
	}))
	out, err := ListProjectStatuses(t.Context(), client, ListProjectStatusesInput{ProjectFullPath: "group/project"})
	if err != nil {
		t.Fatalf("ListProjectStatuses() unexpected error: %v", err)
	}
	if !reflect.DeepEqual(out.Statuses, []ScanProfileStatus{wantStatus()}) {
		t.Errorf("Statuses =\n%+v\nwant:\n%+v", out.Statuses, wantStatus())
	}
	if !reflect.DeepEqual(sent, []string{statusesQuery197, statusesQuery190}) {
		t.Errorf("sent %d documents, want the newest and then the 19.0 one", len(sent))
	}
}

// TestListProjectStatuses_Refusals_ExplainOnlyWhatGitLabAnswered verifies that
// a project GitLab does not answer is reported with what the path has to be,
// that a null in place of the statuses is reported as the missing role or
// license it means, and that a refused document, an older release and a request
// that failed over HTTP blame none of them.
func TestListProjectStatuses_Refusals_ExplainOnlyWhatGitLabAnswered(t *testing.T) {
	const pathHint, roleOrLicense = "namespace/project path", "Security Manager role on it, or without an Ultimate license"
	tests := []struct {
		name     string
		status   int
		body     string
		want     []string
		unwanted []string
	}{
		{"request failed", http.StatusNotFound, `{"message":"404 Not Found"}`, []string{"404"}, []string{pathHint, "role", "Ultimate"}},
		{"document refused", http.StatusOK, `{"errors":[{"message":"Query is too complex"}]}`, []string{"Query is too complex"}, []string{pathHint, "role", "Ultimate"}},
		{"release with no statuses", http.StatusOK, undefinedFieldBody, []string{"doesn't exist on type", "GitLab 19.0 or later"}, []string{pathHint, "role", "Ultimate"}},
		{"no project", http.StatusOK, `{"data":{"project":null}}`, []string{pathHint}, []string{"role", "Ultimate"}},
		{"no statuses", http.StatusOK, `{"data":{"project":{"scanProfileStatuses":null}}}`, []string{`"group/project"`, roleOrLicense}, []string{pathHint}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := ListProjectStatuses(t.Context(), client, ListProjectStatusesInput{ProjectFullPath: "group/project"})
			if err == nil {
				t.Fatal("ListProjectStatuses() error = nil, want one")
			}
			for _, want := range append(tt.want, listOperation) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to carry %q", err, want)
				}
			}
			for _, unwanted := range tt.unwanted {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("error = %q, want no %q in it", err, unwanted)
				}
			}
		})
	}
}

// statusesComplexity is what each document costs, by the estimate.
var statusesComplexity = map[string]int{"19.7": 46, "19.0": 16}

// TestStatusesDocuments_Complexity_AreTheRecordedFiguresUnderGitLabsLimit
// verifies each document still costs the figure recorded above, and that the
// figure is under the limit GitLab refuses a query above.
func TestStatusesDocuments_Complexity_AreTheRecordedFiguresUnderGitLabsLimit(t *testing.T) {
	for name, document := range map[string]string{"19.7": statusesQuery197, "19.0": statusesQuery190} {
		t.Run(name, func(t *testing.T) {
			got, err := testutil.GitLabQueryComplexity(document, map[string]any{"fullPath": "group/project"})
			if err != nil {
				t.Fatalf("GitLabQueryComplexity() error = %v", err)
			}
			if got != statusesComplexity[name] || got > testutil.GitLabAuthenticatedMaxComplexity {
				t.Errorf("costs %d, want the recorded %d, under GitLab's %d", got, statusesComplexity[name], testutil.GitLabAuthenticatedMaxComplexity)
			}
		})
	}
}
