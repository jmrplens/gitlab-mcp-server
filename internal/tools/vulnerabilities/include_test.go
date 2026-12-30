// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// include_test.go covers the fields a caller asks for by name: what each adds
// to the document and to its complexity, what is refused before GitLab is
// asked, what the answer publishes them as and how the card renders them.
package vulnerabilities

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// getScope is the get, driven the way the lists are.
func getScope(answer string) filterScope {
	return filterScope{
		action: "get", document: queryGetVulnerability, answer: `{"vulnerability": ` + answer + `}`,
		base: map[string]any{"id": "gid://gitlab/Vulnerability/42"},
	}
}

// queryCost sends params to scope and returns what GitLab would charge for
// the request.
func queryCost(t *testing.T, scope filterScope, params map[string]any) int {
	t.Helper()
	_, sent, err := runScope(t, scope, params)
	if err != nil {
		t.Fatalf("%s(%v) error = %v", scope.action, params, err)
	}
	return sentCost(t, sent)
}

// sentCost is what GitLab would charge for a request.
func sentCost(t *testing.T, sent *sentQuery) int {
	t.Helper()
	cost, err := testutil.GitLabQueryComplexity(sent.Query, sent.Variables)
	if err != nil {
		t.Fatalf("GitLabQueryComplexity() error = %v", err)
	}
	return cost
}

// names returns the names of fields as an include input carries them.
func names(fields toolutil.GraphQLOptionalFields) []any {
	out := make([]any, len(fields))
	for i, field := range fields {
		out[i] = field.Name
	}
	return out
}

// TestGet_IncludeEachField_AddsItAndTheCostItDeclares asks for every optional
// field on its own. The estimate is of the document as sent, so a field whose
// flag selected nothing would leave the cost where it was, and one that costs
// other than it declares would make a list refuse a page GitLab answers or
// send one it does not.
func TestGet_IncludeEachField_AddsItAndTheCostItDeclares(t *testing.T) {
	scope := getScope(sampleVulnNode)
	without := queryCost(t, scope, scope.base)
	for _, field := range getOptionalFields {
		t.Run(field.Name, func(t *testing.T) {
			if got := queryCost(t, scope, scope.with("include", []any{field.Name})) - without; got != field.Cost {
				t.Errorf("%s adds %d to what the query costs, and declares %d", field.Name, got, field.Cost)
			}
		})
	}
}

// TestGet_IncludeEveryField_StaysWithinWhatGitLabAllows holds the get to the
// limit with everything asked for, which is why it refuses no combination.
func TestGet_IncludeEveryField_StaysWithinWhatGitLabAllows(t *testing.T) {
	scope := getScope(sampleVulnNode)
	if got := queryCost(t, scope, scope.with("include", names(getOptionalFields))); got > testutil.GitLabAuthenticatedMaxComplexity {
		t.Errorf("the get costs %d with every field, above the %d GitLab allows", got, testutil.GitLabAuthenticatedMaxComplexity)
	}
}

// pageThatFits reads the page size a refusal says to send instead.
func pageThatFits(t *testing.T, refusal error) int {
	t.Helper()
	_, after, _ := strings.Cut(refusal.Error(), "send first ")
	size, _, _ := strings.Cut(after, " ")
	fits, err := strconv.Atoi(size)
	if err != nil {
		t.Fatalf("error = %v, want one naming the page size that fits", refusal)
	}
	return fits
}

// TestLists_Include_RefusesExactlyThePagesGitLabWould asks each list for the
// largest page it says fits and for one item more. GitLab's estimate of the
// first has to be within its limit, and the second has to be a page GitLab
// refuses, or the server is withholding one it would have answered.
func TestLists_Include_RefusesExactlyThePagesGitLabWould(t *testing.T) {
	for _, scope := range filterScopes() {
		if !scope.list {
			continue
		}
		for _, tt := range []struct {
			name    string
			include []any
		}{
			{"one collection", []any{"severity_overrides"}},
			{"some of each", []any{"due_date", "tracked_ref", "flags", "flags"}},
			{"everything", names(optionalFields)},
		} {
			t.Run(scope.action+"/"+tt.name, func(t *testing.T) {
				params := scope.with("include", tt.include)
				params["first"] = float64(100)
				_, sent, err := runScope(t, scope, params)
				if err == nil || sent != nil {
					t.Fatalf("a page of 100 was sent, error = %v, want it refused", err)
				}
				fits := pageThatFits(t, err)

				params["first"] = float64(fits)
				if got := queryCost(t, scope, params); got > testutil.GitLabAuthenticatedMaxComplexity {
					t.Errorf("a page of %d costs %d, above the %d GitLab allows", fits, got, testutil.GitLabAuthenticatedMaxComplexity)
				}
				_, sent, err = runScope(t, scope, params)
				if err != nil {
					t.Fatalf("a page of %d: %v", fits, err)
				}
				sent.Variables["first"] = float64(fits + 1)
				if got := sentCost(t, sent); got <= testutil.GitLabAuthenticatedMaxComplexity {
					t.Errorf("a page of %d costs %d, which GitLab answers and the list refuses", fits+1, got)
				}
			})
		}
	}
}

// TestInclude_UnknownField_IsRefusedBeforeAnyRequest covers a name that is no
// field, and one the lists do not read.
func TestInclude_UnknownField_IsRefusedBeforeAnyRequest(t *testing.T) {
	scopes := []filterScope{getScope(sampleVulnNode)}
	for _, scope := range filterScopes() {
		if scope.list {
			scopes = append(scopes, scope)
		}
	}
	for _, scope := range scopes {
		t.Run(scope.action, func(t *testing.T) {
			_, sent, err := runScope(t, scope, scope.with("include", []any{"due_date", "notes"}))
			if err == nil || !strings.Contains(err.Error(), `invalid include "notes"`) || !strings.Contains(err.Error(), "due_date") {
				t.Errorf("error = %v, want one naming the value and what it can be", err)
			}
			if sent != nil {
				t.Errorf("a request was sent: %s", sent.Query)
			}
		})
	}
	list := filterScopes()[0]
	if _, _, err := runScope(t, list, list.with("include", []any{"dependencies"})); err == nil {
		t.Error("list took include dependencies, which only the get reads")
	}
}

// TestInclude_Description_NamesTheReleaseOfEachNewerField holds the four
// inputs to saying which GitLab each field newer than 18.10 needs, since an
// older one refuses the whole document. ai_workflows is among them for a
// field below it: aiWorkflows is older, and the webUrl of its workflow came
// with 19.0, when GitLab's DuoWorkflow took the Todoable interface.
func TestInclude_Description_NamesTheReleaseOfEachNewerField(t *testing.T) {
	const want = "due_date and unverified need GitLab 18.11, malware and ai_workflows 19.0, ascp_component 19.4, " +
		"validity_display_state 19.5, ai_explanation_available 19.6 and custom_risk_score 19.7"
	for _, action := range []string{"get", "list", specGroupList, specInstanceList} {
		t.Run(action, func(t *testing.T) {
			if got := servedDescription(t, action, "include"); !strings.Contains(got, want) {
				t.Errorf("include description = %q, want it to hold %q", got, want)
			}
		})
	}
}

// optionalNode is a vulnerability GitLab answered with every optional field.
const optionalNode = `{
  "id": "gid://gitlab/Vulnerability/42", "title": "Leaked token", "severity": "HIGH", "state": "DISMISSED",
  "dueDate": "2027-01-15", "customRiskScore": 7.5, "malware": false, "reachability": "IN_USE", "unverified": true,
  "validityDisplayState": "ACTIVE", "policyViolations": "DISMISSED_IN_MR", "policyAutoDismissed": false,
  "aiExplanationAvailable": true, "aiResolutionAvailable": true, "aiResolutionEnabled": false,
  "archivalInformation": {"aboutToBeArchived": true, "expectedToBeArchivedOn": "2027-02-01"},
  "representationInformation": {"resolvedInCommitSha": "abc123"},
  "trackedRef": {"id": "gid://gitlab/Security::ProjectTrackedContext/3", "name": "main", "refType": "BRANCH", "state": "TRACKED", "isDefault": true, "trackedAt": "2026-01-01T00:00:00Z"},
  "ascpComponent": {"id": "gid://gitlab/Security::Ascp::Component/4", "title": "Login", "subDirectory": "app/login", "description": "Signs people in"},
  "initialDetectedPipeline": {"id": "gid://gitlab/Ci::Pipeline/10", "iid": "7", "status": "SUCCESS", "ref": "main", "sha": "aaa"},
  "latestDetectedPipeline": {"id": "gid://gitlab/Ci::Pipeline/11", "iid": "8", "status": "FAILED", "ref": "main", "sha": "bbb"},
  "stateTransitions": {"nodes": [
    {"fromState": "DETECTED", "toState": "DISMISSED", "createdAt": "2026-02-01T00:00:00Z", "comment": "a | b", "dismissalReason": "FALSE_POSITIVE", "author": {"username": "ana", "name": "Ana", "webUrl": "https://gitlab.example.com/ana"}},
    {"fromState": "CONFIRMED", "toState": "DETECTED", "createdAt": "2026-01-01T00:00:00Z", "author": null}
  ]},
  "severityOverrides": {"nodes": [{"originalSeverity": "LOW", "newSeverity": "HIGH", "createdAt": "2026-02-02T00:00:00Z", "author": {"username": "ana", "name": "Ana", "webUrl": "https://gitlab.example.com/ana"}}]},
  "mergeRequests": {"nodes": [{"iid": "34", "title": "Revoke it", "state": "merged", "webUrl": "https://gitlab.example.com/g/p/-/merge_requests/34"}]},
  "flags": {"nodes": [
    {"id": "gid://gitlab/Vulnerabilities::Flag/5", "status": "DETECTED_AS_FP", "origin": "ai_sast_fp_detection", "confidenceScore": 0.9, "description": "A test fixture", "createdAt": "2026-02-03T00:00:00Z", "updatedAt": "2026-02-04T00:00:00Z"},
    {"id": "gid://gitlab/Vulnerabilities::Flag/6", "confidenceScore": null}
  ]},
  "aiWorkflows": {"nodes": [
    {"workflowName": "RESOLVE_SAST_VULNERABILITY", "workflow": {"id": "gid://gitlab/Ai::DuoWorkflows::Workflow/9", "humanStatus": "finished", "webUrl": "https://gitlab.example.com/g/p/-/automate/9"}},
    {"workflowName": "SAST_FP_DETECTION", "workflow": null}
  ]},
  "externalIssueLinks": {"nodes": [
    {"id": "gid://gitlab/Vulnerabilities::ExternalIssueLink/1", "linkType": "CREATED", "externalIssue": {"title": "Rotate the token", "relativeReference": "SEC-1", "status": "To Do", "externalTracker": "jira", "webUrl": "https://jira.example.com/SEC-1", "createdAt": "2026-02-05T00:00:00Z", "updatedAt": "2026-02-06T00:00:00Z"}},
    {"id": "gid://gitlab/Vulnerabilities::ExternalIssueLink/2", "linkType": "CREATED", "externalIssue": null}
  ]},
  "dependencies": {"nodes": [
    {"id": "gid://gitlab/Sbom::Occurrence/1", "name": "left-pad", "version": "1.0.0", "packager": "NPM", "location": {"path": "package-lock.json", "blobPath": "/g/p/-/blob/main/package-lock.json"}},
    {"id": "gid://gitlab/Sbom::Occurrence/2", "name": "right-pad", "location": null}
  ]}
}`

// optionalItem is what [optionalNode] must be published as in the fields the
// lists read.
func optionalItem() OptionalItem {
	yes, no, risk, confidence := true, false, 7.5, 0.9
	ana := &toolutil.UserCoreRefOutput{Username: "ana", Name: "Ana", WebURL: "https://gitlab.example.com/ana"}
	return OptionalItem{
		DueDate: "2027-01-15", CustomRiskScore: &risk, Malware: &no, Reachability: "IN_USE", Unverified: &yes,
		ValidityDisplayState: "ACTIVE", PolicyViolations: "DISMISSED_IN_MR", PolicyAutoDismissed: &no,
		AIExplanationAvailable:    &yes,
		AIResolution:              &toolutil.AIResolutionOutput{Available: &yes, Enabled: &no},
		ArchivalInformation:       &ArchivalInformationItem{AboutToBeArchived: true, ExpectedToBeArchivedOn: "2027-02-01"},
		RepresentationInformation: &RepresentationInformationItem{ResolvedInCommitSHA: "abc123"},
		TrackedRef:                &TrackedRefItem{ID: "gid://gitlab/Security::ProjectTrackedContext/3", Name: "main", RefType: "BRANCH", State: "TRACKED", IsDefault: true, TrackedAt: "2026-01-01T00:00:00Z"},
		ASCPComponent:             &ASCPComponentItem{ID: "gid://gitlab/Security::Ascp::Component/4", Title: "Login", SubDirectory: "app/login", Description: "Signs people in"},
		InitialDetectedPipeline:   &PipelineItem{ID: "gid://gitlab/Ci::Pipeline/10", IID: 7, Status: "SUCCESS", Ref: "main", SHA: "aaa"},
		LatestDetectedPipeline:    &PipelineItem{ID: "gid://gitlab/Ci::Pipeline/11", IID: 8, Status: "FAILED", Ref: "main", SHA: "bbb"},
		StateTransitions: []StateTransitionItem{
			{FromState: "DETECTED", ToState: "DISMISSED", CreatedAt: "2026-02-01T00:00:00Z", Comment: "a | b", DismissalReason: "FALSE_POSITIVE", Author: ana},
			{FromState: "CONFIRMED", ToState: "DETECTED", CreatedAt: "2026-01-01T00:00:00Z"},
		},
		SeverityOverrides: []toolutil.VulnerabilitySeverityOverrideOutput{{OriginalSeverity: "LOW", NewSeverity: "HIGH", CreatedAt: "2026-02-02T00:00:00Z", Author: ana}},
		MergeRequests:     []ReferenceItem{{IID: 34, Title: "Revoke it", State: "merged", WebURL: "https://gitlab.example.com/g/p/-/merge_requests/34"}},
		Flags: []FlagItem{
			{ID: "gid://gitlab/Vulnerabilities::Flag/5", Status: "DETECTED_AS_FP", Origin: "ai_sast_fp_detection", ConfidenceScore: &confidence, Description: "A test fixture", CreatedAt: "2026-02-03T00:00:00Z", UpdatedAt: "2026-02-04T00:00:00Z"},
			{ID: "gid://gitlab/Vulnerabilities::Flag/6"},
		},
		AIWorkflows: []AIWorkflowItem{
			{Name: "RESOLVE_SAST_VULNERABILITY", ID: "gid://gitlab/Ai::DuoWorkflows::Workflow/9", Status: "finished", WebURL: "https://gitlab.example.com/g/p/-/automate/9"},
			{Name: "SAST_FP_DETECTION"},
		},
	}
}

// TestInclude_Answer_IsPublishedUnderTheNamesAskedFor decodes a vulnerability
// GitLab answered with everything, on the get and on each list.
func TestInclude_Answer_IsPublishedUnderTheNamesAskedFor(t *testing.T) {
	scope := getScope(optionalNode)
	answered, _, err := runScope(t, scope, scope.with("include", names(getOptionalFields)))
	if err != nil {
		t.Fatalf("get error = %v", err)
	}
	got := answered.(GetOutput).Vulnerability
	if want := optionalItem(); !reflect.DeepEqual(got.OptionalItem, want) {
		t.Errorf("optional fields =\n%+v\nwant\n%+v", got.OptionalItem, want)
	}
	wantLinks := []ExternalIssueLinkItem{
		{ID: "gid://gitlab/Vulnerabilities::ExternalIssueLink/1", LinkType: "CREATED", Issue: &ExternalIssueItem{Title: "Rotate the token", Reference: "SEC-1", Status: "To Do", Tracker: "jira", WebURL: "https://jira.example.com/SEC-1", CreatedAt: "2026-02-05T00:00:00Z", UpdatedAt: "2026-02-06T00:00:00Z"}},
		{ID: "gid://gitlab/Vulnerabilities::ExternalIssueLink/2", LinkType: "CREATED"},
	}
	if !reflect.DeepEqual(got.ExternalIssueLinks, wantLinks) {
		t.Errorf("external_issue_links = %+v, want %+v", got.ExternalIssueLinks, wantLinks)
	}
	wantDependencies := []DependencyItem{
		{ID: "gid://gitlab/Sbom::Occurrence/1", Name: "left-pad", Version: "1.0.0", Packager: "NPM", Path: "package-lock.json", BlobPath: "/g/p/-/blob/main/package-lock.json"},
		{ID: "gid://gitlab/Sbom::Occurrence/2", Name: "right-pad"},
	}
	if !reflect.DeepEqual(got.Dependencies, wantDependencies) {
		t.Errorf("dependencies = %+v, want %+v", got.Dependencies, wantDependencies)
	}

	for _, list := range filterScopes() {
		if !list.list {
			continue
		}
		t.Run(list.action, func(t *testing.T) {
			list.answer = strings.Replace(list.answer, `"nodes": []`, `"nodes": [`+optionalNode+`]`, 1)
			params := list.with("include", names(optionalFields))
			params["first"] = float64(1)
			page, _, listErr := runScope(t, list, params)
			if listErr != nil {
				t.Fatalf("%s error = %v", list.action, listErr)
			}
			if rows := page.(ListOutput).Vulnerabilities; len(rows) != 1 || !reflect.DeepEqual(rows[0].OptionalItem, optionalItem()) {
				t.Errorf("vulnerabilities = %+v, want the one GitLab answered", rows)
			}
		})
	}
}

// TestGet_ErrorsBesideTheAnswer_AreReported covers the two ways GitLab refuses
// a field: an instance that does not have it answers the whole document with
// errors and no data, and one that could not resolve it nulls the field and
// answers the rest.
func TestGet_ErrorsBesideTheAnswer_AreReported(t *testing.T) {
	const unknown = `"errors": [{"message": "Field 'malware' doesn't exist on type 'Vulnerability'"}]`
	input := GetInput{ID: "gid://gitlab/Vulnerability/42", Include: []string{"malware"}}

	_, err := Get(t.Context(), answering(t, http.StatusOK, `{`+unknown+`}`), input)
	if err == nil || !strings.Contains(err.Error(), "Field 'malware' doesn't exist") {
		t.Errorf("error = %v, want GitLab's refusal of the field", err)
	}

	out, err := Get(t.Context(), answering(t, http.StatusOK, `{"data": {"vulnerability": `+sampleVulnNode+`}, `+unknown+`}`), input)
	if err != nil {
		t.Fatalf("Get() error = %v, want the vulnerability GitLab answered", err)
	}
	if card := FormatGetMarkdown(out); !strings.Contains(card, "GitLab answered this vulnerability in part (") || !strings.Contains(card, "unknown rather than empty") {
		t.Errorf("the card does not say it is a partial answer:\n%s", card)
	}
}

// TestFormatGetMarkdown_OptionalFields_RenderAfterTheirKind holds the rows and
// the tables the fields asked for render as, escaped where a person or a
// report wrote them, and nothing for one that was not asked for.
func TestFormatGetMarkdown_OptionalFields_RenderAfterTheirKind(t *testing.T) {
	scope := getScope(optionalNode)
	answered, _, err := runScope(t, scope, scope.with("include", names(getOptionalFields)))
	if err != nil {
		t.Fatalf("get error = %v", err)
	}
	card := FormatGetMarkdown(answered.(GetOutput))
	for _, want := range []string{
		"- **Due Date**: 15 Jan 2027\n- **Custom Risk Score**: 7.5\n- **Malware**: ❌\n- **Reachability**: IN_USE\n- **Unverified**: ✅\n- **Validity**: ACTIVE\n",
		"- **Policy Violations**: DISMISSED_IN_MR\n- **Dismissed By A Policy**: ❌\n- **AI Explanation Available**: ✅\n- **AI Resolution Available**: ✅\n- **AI Resolution Enabled**: ❌\n",
		"- **About To Be Archived**: ✅\n- **Expected To Be Archived On**: 1 Feb 2027\n- **Resolved In Commit**: `abc123`\n",
		"- **Tracked Ref**:\n  - **Name**: `main`\n  - **Type**: BRANCH\n  - **State**: TRACKED\n  - **Default**: ✅\n",
		"- **Component**:\n  - **Title**: Login\n  - **Directory**: `app/login`\n  - **Description**: Signs people in\n",
		"- **First Detected In Pipeline**: #7 SUCCESS on main\n- **Last Detected In Pipeline**: #8 FAILED on main\n",
		"### State Transitions\n",
		`| DETECTED | DISMISSED | [@ana](https://gitlab.example.com/ana) | 1 Feb 2026 00:00 UTC | FALSE_POSITIVE | a &#124; b |`,
		"### Severity Overrides\n",
		"| LOW | HIGH | [@ana](https://gitlab.example.com/ana) | 2 Feb 2026 00:00 UTC |",
		"### Merge Requests\n",
		"[!34 Revoke it](https://gitlab.example.com/g/p/-/merge_requests/34)",
		"### Flags\n",
		"| 0.9 |",
		"### AI Workflows\n",
		"### External Issues\n",
		"[SEC-1 Rotate the token](https://jira.example.com/SEC-1)",
		"### Dependencies\n",
		"| left-pad | 1.0.0 | NPM | package-lock.json |",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(card, want) {
				t.Errorf("the card lacks %q:\n%s", want, card)
			}
		})
	}

	bare := FormatGetMarkdown(GetOutput{Vulnerability: DetailItem{BaseItem: BaseItem{ID: "gid://gitlab/Vulnerability/1", Title: "t"}}})
	for _, absent := range []string{"Due Date", "Malware", "Tracked Ref", "State Transitions", "Dependencies", "in part"} {
		t.Run(absent, func(t *testing.T) {
			if strings.Contains(bare, absent) {
				t.Errorf("a card nobody asked %q for names it:\n%s", absent, bare)
			}
		})
	}
}

// TestFormatGetMarkdown_Scores_AreWrittenWithTheDigitsTheyHave verifies that
// the custom risk score and the confidence of a flag are written as GitLab
// holds them, neither rounded to a fixed number of decimals nor padded to one.
func TestFormatGetMarkdown_Scores_AreWrittenWithTheDigitsTheyHave(t *testing.T) {
	card := FormatGetMarkdown(GetOutput{Vulnerability: DetailItem{
		BaseItem: BaseItem{ID: "gid://gitlab/Vulnerability/1", Title: "t"},
		OptionalItem: OptionalItem{
			CustomRiskScore: new(7.25),
			Flags:           []FlagItem{{Status: "DETECTED_AS_FP", ConfidenceScore: new(0.875)}, {Status: "NOT_STARTED", ConfidenceScore: new(1.0)}},
		},
	}})
	for _, want := range []string{"- **Custom Risk Score**: 7.25\n", "| DETECTED_AS_FP | 0.875 |", "| NOT_STARTED | 1 |"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(card, want) {
				t.Errorf("the card lacks %q:\n%s", want, card)
			}
		})
	}
}

// collectionNode is a vulnerability whose collections GitLab answered empty,
// all but the one of field, which it answered with answer.
func collectionNode(field, answer string) string {
	const empty = `{"nodes": []}`
	return strings.Replace(`{"id": "gid://gitlab/Vulnerability/42", "title": "t",
		"stateTransitions": {"nodes": []}, "severityOverrides": {"nodes": []}, "mergeRequests": {"nodes": []},
		"flags": {"nodes": []}, "aiWorkflows": {"nodes": []}, "externalIssueLinks": {"nodes": []},
		"dependencies": {"nodes": []}, "issueLinks": {"nodes": []}}`, `"`+field+`": `+empty, `"`+field+`": `+answer, 1)
}

// TestInclude_NullCollection_IsCountedAsOne verifies that the get counts a
// collection the call asked for and GitLab answered null, which is not one
// with nothing in it. The issue links are not among them: every call reads
// them and the schema types them non-null.
func TestInclude_NullCollection_IsCountedAsOne(t *testing.T) {
	for _, field := range []string{"stateTransitions", "severityOverrides", "mergeRequests", "flags", "aiWorkflows", "externalIssueLinks", "dependencies"} {
		for answer, want := range map[string]bool{`null`: true, `{"nodes": []}`: false} {
			t.Run(field+" "+answer, func(t *testing.T) {
				scope := getScope(collectionNode(field, answer))
				out, _, err := runScope(t, scope, scope.with("include", names(getOptionalFields)))
				if err != nil {
					t.Fatalf("get error = %v", err)
				}
				card := FormatGetMarkdown(out.(GetOutput))
				if counted := strings.Contains(card, "GitLab answered 1 of "+nestedEntries+" null with no error"); counted != want {
					t.Errorf("the card counts the null collection: %t, want %t\n%s", counted, want, card)
				}
			})
		}
	}
}

// TestInclude_NullEntriesOfACollection_AreLeftOutAndCounted verifies that an
// entry GitLab answered null, which its schema allows in every one of these
// collections, is left out rather than published as an empty record: an
// override of no severity by nobody, or a dependency with no name. A
// collection with nothing else in it is left out whole, and the card counts
// what was left out, so a missing collection is not read as an empty one. A
// list GitLab answered null is counted as one, and says nothing of whether the
// vulnerability has issues.
func TestInclude_NullEntriesOfACollection_AreLeftOutAndCounted(t *testing.T) {
	const (
		nothing  = `{"nodes": [null, null]}`
		nullList = `{"nodes": null}`
	)
	collections := []struct {
		field, entry string
		published    func(DetailItem) int
	}{
		{"stateTransitions", `{"fromState": "DETECTED", "toState": "RESOLVED"}`, func(v DetailItem) int { return len(v.StateTransitions) }},
		{"severityOverrides", `{"originalSeverity": "LOW", "newSeverity": "HIGH"}`, func(v DetailItem) int { return len(v.SeverityOverrides) }},
		{"mergeRequests", `{"iid": "34"}`, func(v DetailItem) int { return len(v.MergeRequests) }},
		{"flags", `{"id": "gid://gitlab/Vulnerabilities::Flag/5"}`, func(v DetailItem) int { return len(v.Flags) }},
		{"aiWorkflows", `{"workflowName": "SAST_FP_DETECTION"}`, func(v DetailItem) int { return len(v.AIWorkflows) }},
		{"externalIssueLinks", `{"id": "gid://gitlab/Vulnerabilities::ExternalIssueLink/1"}`, func(v DetailItem) int { return len(v.ExternalIssueLinks) }},
		{"dependencies", `{"id": "gid://gitlab/Sbom::Occurrence/1", "name": "left-pad"}`, func(v DetailItem) int { return len(v.Dependencies) }},
		{"issueLinks", `{"linkType": "CREATED", "issue": null}`, func(v DetailItem) int { return len(v.IssueLinks) }},
	}
	for _, collection := range collections {
		t.Run(collection.field, func(t *testing.T) {
			for answer, want := range map[string]int{`{"nodes": [null, ` + collection.entry + `, null]}`: 1, nothing: 0, nullList: 0} {
				scope := getScope(collectionNode(collection.field, answer))
				out, _, err := runScope(t, scope, scope.with("include", names(getOptionalFields)))
				if err != nil {
					t.Fatalf("get error = %v", err)
				}
				vulnerability := out.(GetOutput).Vulnerability
				if got := collection.published(vulnerability); got != want {
					t.Errorf("%s publishes %d entries, want %d", answer, got, want)
				}
				counted, linked := 2, collection.field == "issueLinks"
				if answer == nullList {
					counted, linked = 1, false
				}
				if vulnerability.HasIssues != linked {
					t.Errorf("has_issues = %t for %s, want %t: a null entry is an issue all the same and a null list is not", vulnerability.HasIssues, answer, linked)
				}
				card := FormatGetMarkdown(out.(GetOutput))
				if account := fmt.Sprintf("GitLab answered %d of the issue links and the included collections' entries null with no error", counted); !strings.Contains(card, account) {
					t.Errorf("the card of %s does not say %q:\n%s", answer, account, card)
				}
			}
		})
	}
}

// TestInclude_NullCollectionInAList_IsCountedWhereItWasAskedFor verifies that
// each list counts a collection GitLab answered null when the call named it,
// and says nothing of the ones it did not name, which the answer lacks.
func TestInclude_NullCollectionInAList_IsCountedWhereItWasAskedFor(t *testing.T) {
	const page = `{"nodes": [{"id": "gid://gitlab/Vulnerability/42", "title": "t", "mergeRequests": null}], "pageInfo": {}}`
	for _, scope := range filterScopes() {
		if !scope.list {
			continue
		}
		scope.answer = strings.Replace(scope.answer, emptyConnection, page, 1)
		for name, params := range map[string]map[string]any{"asked": scope.with("include", []any{"merge_requests"}), "not asked": scope.base} {
			t.Run(scope.action+", "+name, func(t *testing.T) {
				out, _, err := runScope(t, scope, params)
				if err != nil {
					t.Fatalf("list error = %v", err)
				}
				card := FormatListMarkdown(out.(ListOutput))
				if counted := strings.Contains(card, "GitLab answered 1 of "+nestedEntries+" null with no error"); counted != (name == "asked") {
					t.Errorf("the card counts the null collection: %t\n%s", counted, card)
				}
			})
		}
	}
}

// TestNullEntries_InsideWhatAnActionAnswered_AreCounted verifies that a list,
// a state change and a pipeline's report count the nested entries GitLab
// answered null as the get does, and say nothing of an answer that was whole.
func TestNullEntries_InsideWhatAnActionAnswered_AreCounted(t *testing.T) {
	const vulnerability = `{"id": "gid://gitlab/Vulnerability/42", "title": "t", "state": "DISMISSED", "issueLinks": {"nodes": [NULLS{"linkType": "CREATED", "issue": null}]}}`
	cases := []struct {
		name, answer, account string
		card                  func(context.Context, *gitlabclient.Client) (string, error)
	}{
		{
			"list", `{"project": {"vulnerabilities": {"nodes": [` + vulnerability + `], "pageInfo": {}}}}`,
			"GitLab answered 2 of the issue links and the included collections' entries null with no error",
			func(ctx context.Context, client *gitlabclient.Client) (string, error) {
				out, err := List(ctx, client, ListInput{ProjectPath: "g/p"})
				return FormatListMarkdown(out), err
			},
		},
		{
			"dismiss", `{"vulnerabilityDismiss": {"errors": [], "vulnerability": ` + vulnerability + `}}`,
			"GitLab answered 2 of the vulnerability's issue links null with no error",
			func(ctx context.Context, client *gitlabclient.Client) (string, error) {
				out, err := Dismiss(ctx, client, DismissInput{ID: "gid://gitlab/Vulnerability/42"})
				return FormatMutationMarkdown(out, "Dismissed"), err
			},
		},
		{
			// Every scan type holds one null, so one left out of the count
			// moves the total.
			"pipeline report", `{"project": {"pipeline": {"securityReportSummary": {
				"sast": {"vulnerabilitiesCount": 1, "scans": {"nodes": [NULL{"name": "sast", "status": "SUCCEEDED"}]}, "scannedResources": EMPTY},
				"dast": {"scans": EMPTY, "scannedResources": {"nodes": [NULL{"requestMethod": "GET", "url": "https://app.example"}]}},
				"dependencyScanning": {"scans": {"nodes": [NULL{"name": "dependency_scanning", "status": "SUCCEEDED"}]}, "scannedResources": EMPTY},
				"containerScanning": {"scans": {"nodes": [NULL{"name": "container_scanning", "status": "SUCCEEDED"}]}, "scannedResources": EMPTY},
				"secretDetection": {"scans": {"nodes": [NULL{"name": "secret_detection", "status": "SUCCEEDED"}]}, "scannedResources": EMPTY},
				"coverageFuzzing": {"scans": {"nodes": [NULL{"name": "coverage_fuzzing", "status": "SUCCEEDED"}]}, "scannedResources": EMPTY},
				"apiFuzzing": {"scans": EMPTY, "scannedResources": {"nodes": [NULL{"requestMethod": "POST", "url": "https://app.example/api"}]}},
				"clusterImageScanning": {"scans": {"nodes": [NULL{"name": "cluster_image_scanning", "status": "SUCCEEDED"}]}, "scannedResources": EMPTY}}}}}`,
			"GitLab answered 8 of the report's scans and scanned resources null with no error",
			func(ctx context.Context, client *gitlabclient.Client) (string, error) {
				out, err := PipelineSecuritySummary(ctx, client, PipelineSecuritySummaryInput{ProjectPath: "g/p", PipelineIID: "7"})
				return FormatPipelineSecuritySummaryMarkdown(out), err
			},
		},
	}
	for _, tc := range cases {
		for nulls, want := range map[string]bool{"null, ": true, "": false} {
			t.Run(fmt.Sprintf("%s, nulls %t", tc.name, want), func(t *testing.T) {
				answer := strings.NewReplacer("NULLS", nulls+nulls, "NULL{", nulls+"{", "EMPTY", `{"nodes": []}`).Replace(tc.answer)
				card, err := tc.card(t.Context(), answering(t, http.StatusOK, `{"data": `+answer+`}`))
				if err != nil {
					t.Fatalf("error = %v", err)
				}
				if strings.Contains(card, tc.account) != want || strings.Contains(card, "null with no error") != want {
					t.Errorf("the card counts the null entries: %t, want %t with %q:\n%s", !want, want, tc.account, card)
				}
			})
		}
	}
}

// TestNullEntries_BesideAnError_AreExplainedByIt verifies that what an action
// answered names the reason GitLab gave for what it could not resolve, and
// never says that GitLab gave none: a state change with a null issue link, and
// a pipeline's report with a null scan, with a whole scan type null, and with
// the scanned resources GitLab withholds from a caller it rate limits.
func TestNullEntries_BesideAnError_AreExplainedByIt(t *testing.T) {
	dismiss := func(ctx context.Context, client *gitlabclient.Client) (string, error) {
		out, err := Dismiss(ctx, client, DismissInput{ID: "gid://gitlab/Vulnerability/42"})
		return FormatMutationMarkdown(out, "Dismissed"), err
	}
	report := func(ctx context.Context, client *gitlabclient.Client) (string, error) {
		out, err := PipelineSecuritySummary(ctx, client, PipelineSecuritySummaryInput{ProjectPath: "g/p", PipelineIID: "7"})
		return FormatPipelineSecuritySummaryMarkdown(out), err
	}
	const sast = `"sast": {"vulnerabilitiesCount": 1, "scans": {"nodes": [{"name": "semgrep-sast", "status": "SUCCEEDED"}]}}`
	for _, tc := range []struct {
		name, answer, want string
		card               func(context.Context, *gitlabclient.Client) (string, error)
	}{
		{
			"dismiss, a null issue link",
			`{"vulnerabilityDismiss": {"errors": [], "vulnerability": {"id": "gid://gitlab/Vulnerability/42", "title": "t", "state": "DISMISSED", "issueLinks": {"nodes": [null]}}}}`,
			"GitLab answered this vulnerability in part (dismiss_vulnerability GraphQL errors: Timeout on GitLab)", dismiss,
		},
		{
			"report, a null scan",
			`{"project": {"pipeline": {"securityReportSummary": {"sast": {"vulnerabilitiesCount": 1, "scans": {"nodes": [null, {"name": "semgrep-sast", "status": "SUCCEEDED"}]}}}}}}`,
			"GitLab answered this report in part (pipeline_security_summary GraphQL errors: Timeout on GitLab)", report,
		},
		{
			"report, a null scan type",
			`{"project": {"pipeline": {"securityReportSummary": {` + sast + `, "dast": null}}}}`,
			"so a scan type missing from it, a count of 0 and the total may leave out what it could not resolve", report,
		},
		{
			"report, scanned resources withheld",
			`{"project": {"pipeline": {"securityReportSummary": {"dast": {"vulnerabilitiesCount": 0, "scannedResourcesCount": null, "scannedResources": null, "scans": {"nodes": []}}}}}}`,
			"GitLab answered this report in part (pipeline_security_summary GraphQL errors: Timeout on GitLab)", report,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card, err := tc.card(t.Context(), answering(t, http.StatusOK, `{"data": `+tc.answer+`, "errors": [{"message": "Timeout on GitLab"}]}`))
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if !strings.Contains(card, tc.want) || strings.Contains(card, "with no error") {
				t.Errorf("the card does not explain the nulls by GitLab's reason alone, want %q:\n%s", tc.want, card)
			}
		})
	}
}

// TestFormatListMarkdown_IncludedFields_AreUnderTheTable verifies that what a
// list was asked to include reaches a reader of the text: one section for
// each vulnerability GitLab answered any for, naming it by the ID the table
// does, and none for the others.
func TestFormatListMarkdown_IncludedFields_AreUnderTheTable(t *testing.T) {
	const plain = `{"id": "gid://gitlab/Vulnerability/7", "title": "Nothing asked for", "severity": "LOW", "state": "DETECTED"}`
	for _, list := range filterScopes() {
		if !list.list {
			continue
		}
		t.Run(list.action, func(t *testing.T) {
			list.answer = strings.Replace(list.answer, `"nodes": []`, `"nodes": [`+plain+`, `+optionalNode+`]`, 1)
			params := list.with("include", names(optionalFields))
			params["first"] = float64(1)
			page, _, err := runScope(t, list, params)
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			text := FormatListMarkdown(page.(ListOutput))
			_, sections, _ := strings.Cut(text, "\n\n### ")
			for _, want := range []string{
				"Vulnerability: Leaked token\n\n- **ID**: `gid://gitlab/Vulnerability/42`\n- **Due Date**: 15 Jan 2027\n- **Custom Risk Score**: 7.5\n",
				"\n#### State Transitions\n",
				"| LOW | HIGH | [@ana](https://gitlab.example.com/ana) | 2 Feb 2026 00:00 UTC |",
				"[!34 Revoke it](https://gitlab.example.com/g/p/-/merge_requests/34)",
				"\n#### Flags\n",
				"\n#### AI Workflows\n",
				"\n\nShowing 2 items | no more pages\n",
			} {
				t.Run(want, func(t *testing.T) {
					if !strings.Contains(sections, want) {
						t.Errorf("the sections lack %q:\n%s", want, text)
					}
				})
			}
			if strings.Contains(sections, "Vulnerability/7") {
				t.Errorf("a vulnerability with nothing included has a section:\n%s", text)
			}
		})
	}
}
