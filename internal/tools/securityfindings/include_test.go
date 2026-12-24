// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// include_test.go covers the fields of a finding a caller asks for by name:
// what each adds to the document and to its complexity, which pages are
// refused, and what the answer publishes them as.
package securityfindings

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// sentFindings is one request of the list as it reached the mock.
type sentFindings struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

// listIncluding lists one page of nodes with include and a page of first, and
// returns the request GitLab received, nil when none was sent.
func listIncluding(t *testing.T, nodes string, include []string, first int) (ListOutput, *sentFindings, error) {
	t.Helper()
	requests := make(chan sentFindings, 1)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sent sentFindings
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("the request is not a GraphQL one: %v", err)
		}
		requests <- sent
		testutil.RespondGraphQL(w, http.StatusOK, `{"project": {"pipeline": {"securityReportFindings": {"nodes": [`+nodes+`],
			"pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""}}}}}`)
	}))
	input := ListInput{ProjectPath: "g/p", PipelineIID: "1", Include: include, First: &first}
	out, err := List(t.Context(), client, input)
	select {
	case sent := <-requests:
		return out, &sent, err
	default:
		return out, nil, err
	}
}

// findingsCost is what GitLab would charge for sent with a page of first.
func findingsCost(t *testing.T, sent *sentFindings, first int) int {
	t.Helper()
	sent.Variables["first"] = float64(first)
	cost, err := testutil.GitLabQueryComplexity(sent.Query, sent.Variables)
	if err != nil {
		t.Fatalf("GitLabQueryComplexity() error = %v", err)
	}
	return cost
}

// TestList_Include_RefusesExactlyThePagesGitLabWould asks for each optional
// field on its own and for all of them, at the largest page. Where the list
// refuses it, the page it names has to be the largest GitLab answers; where it
// does not, the page has to be within GitLab's limit. A field is held to the
// cost it declares by the difference it makes to a page of one.
func TestList_Include_RefusesExactlyThePagesGitLabWould(t *testing.T) {
	_, plain, err := listIncluding(t, sampleFindingNode, nil, 1)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	cases := map[string][]string{}
	for _, field := range optionalFields {
		cases[field.Name] = []string{field.Name}
		cases["everything"] = append(cases["everything"], field.Name)
	}
	for name, include := range cases {
		t.Run(name, func(t *testing.T) {
			_, sent, listErr := listIncluding(t, sampleFindingNode, include, 1)
			_, declared, selectErr := optionalFields.Select(include)
			if failed := errors.Join(listErr, selectErr); failed != nil {
				t.Fatalf("listing with %v: %v", include, failed)
			}
			if added, want := findingsCost(t, sent, 1)-findingsCost(t, plain, 1), listCostOf(declared, 1)-listCostOf(0, 1); added != want {
				t.Errorf("a page of one costs %d more, and the declared cost makes it %d", added, want)
			}

			largest := largestPage(t, include)
			if got := findingsCost(t, sent, largest+1); largest < 100 && got <= testutil.GitLabAuthenticatedMaxComplexity {
				t.Errorf("a page of %d costs %d, which GitLab answers and the list refuses", largest+1, got)
			}
			if got := findingsCost(t, sent, largest); got > testutil.GitLabAuthenticatedMaxComplexity {
				t.Errorf("a page of %d costs %d, above the %d GitLab allows", largest, got, testutil.GitLabAuthenticatedMaxComplexity)
			}
		})
	}
}

// largestPage is the largest page the list sends with include: a hundred, or
// the one it names when it refuses that.
func largestPage(t *testing.T, include []string) int {
	t.Helper()
	_, sent, err := listIncluding(t, sampleFindingNode, include, 100)
	if err == nil {
		return 100
	}
	if sent != nil {
		t.Errorf("a refused page was sent: %v", err)
	}
	_, after, _ := strings.Cut(err.Error(), "send first ")
	size, _, _ := strings.Cut(after, " ")
	largest, convErr := strconv.Atoi(size)
	if convErr != nil {
		t.Fatalf("error = %v, want one naming the page size that fits", err)
	}
	return largest
}

// listCostOf is the complexity [listCost] gives a page of size items whose
// nodes cost extra more.
func listCostOf(extra, size int) int {
	return listCost.Fixed + (listCost.PerPage+extra)*(100+size)/100
}

// TestList_IncludeUnknownField_IsRefusedBeforeAnyRequest covers a name that is
// no optional field of a finding.
func TestList_IncludeUnknownField_IsRefusedBeforeAnyRequest(t *testing.T) {
	_, sent, err := listIncluding(t, sampleFindingNode, []string{"dependencies"}, 1)
	if err == nil || !strings.Contains(err.Error(), `invalid include "dependencies"`) || !strings.Contains(err.Error(), "merge_request") {
		t.Errorf("error = %v, want one naming the value and what it can be", err)
	}
	if sent != nil {
		t.Errorf("a request was sent: %s", sent.Query)
	}
}

// TestList_IncludedFields_ArePublishedUnderTheNamesAskedFor decodes a finding
// GitLab answered with every optional field.
func TestList_IncludedFields_ArePublishedUnderTheNamesAskedFor(t *testing.T) {
	const node = `{"uuid": "u", "title": "t", "severity": "HIGH", "reportType": "SAST", "state": "DETECTED", "unverified": true,
		"validityDisplayState": "ACTIVE", "aiResolutionAvailable": true, "aiResolutionEnabled": false,
		"severityOverrides": {"nodes": [{"originalSeverity": "LOW", "newSeverity": "HIGH", "createdAt": "2026-02-02T00:00:00Z", "author": null}]},
		"issueLinks": {"nodes": [{"linkType": "RELATED", "issue": {"iid": "7", "title": "Fix it", "state": "opened", "webUrl": "https://gitlab.example.com/g/p/-/issues/7"}}, {"linkType": "CREATED", "issue": null}]},
		"mergeRequest": {"iid": "8", "title": "Fix", "state": "merged", "webUrl": "https://gitlab.example.com/g/p/-/merge_requests/8"}}`
	include := make([]string, len(optionalFields))
	for i, field := range optionalFields {
		include[i] = field.Name
	}
	out, _, err := listIncluding(t, node, include, 1)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	yes, no := true, false
	want := OptionalItem{
		Unverified: &yes, ValidityDisplayState: "ACTIVE",
		AIResolution:      &toolutil.AIResolutionOutput{Available: &yes, Enabled: &no},
		SeverityOverrides: []toolutil.VulnerabilitySeverityOverrideOutput{{OriginalSeverity: "LOW", NewSeverity: "HIGH", CreatedAt: "2026-02-02T00:00:00Z"}},
		IssueLinks: []toolutil.VulnerabilityIssueLinkOutput{
			{LinkType: "RELATED", Issue: &toolutil.VulnerabilityReferenceOutput{IID: 7, Title: "Fix it", State: "opened", WebURL: "https://gitlab.example.com/g/p/-/issues/7"}},
			{LinkType: "CREATED"},
		},
		MergeRequest: &toolutil.VulnerabilityReferenceOutput{IID: 8, Title: "Fix", State: "merged", WebURL: "https://gitlab.example.com/g/p/-/merge_requests/8"},
	}
	if len(out.Findings) != 1 || !reflect.DeepEqual(out.Findings[0].OptionalItem, want) {
		t.Errorf("findings = %+v, want one with %+v", out.Findings, want)
	}
}
