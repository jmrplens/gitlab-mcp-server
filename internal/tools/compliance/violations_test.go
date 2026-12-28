// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// violationJSON is a violation as GitLab answers it in a list, and
// wantViolation what it is published as.
const violationJSON = `"id":"gid://gitlab/ComplianceManagement::Projects::ComplianceViolation/31","status":"DETECTED","createdAt":"2026-12-01T10:00:00Z",
	"webUrl":"https://gitlab.example.com/my-group/app/-/security/compliance_violations/31","project":` + projectRefJSON + `,"complianceControl":` + controlRefJSON

// violationEventJSON is its audit event with what every document selects.
const violationEventJSON = `"id":"gid://gitlab/AuditEvents::ProjectAuditEvent/90","eventName":"merge_request_merged","createdAt":"2026-12-01T09:59:00Z","targetType":"MergeRequest","targetDetails":"Fix it","author":{"username":"ana"}`

func wantViolation() Violation {
	return Violation{
		ID: 31, GID: "gid://gitlab/ComplianceManagement::Projects::ComplianceViolation/31", Status: "DETECTED", CreatedAt: "2026-12-01T10:00:00Z",
		WebURL:  "https://gitlab.example.com/my-group/app/-/security/compliance_violations/31",
		Project: wantProjectRef(), Control: wantControlRef(),
		AuditEvent: ViolationEvent{
			GID: "gid://gitlab/AuditEvents::ProjectAuditEvent/90", Name: "merge_request_merged", CreatedAt: "2026-12-01T09:59:00Z",
			AuthorUsername: "ana", TargetType: "MergeRequest", TargetDetails: "Fix it",
		},
	}
}

// issuesJSON is the issues of a violation with more after them, and wantIssues
// what they are published as.
const issuesJSON = `{"nodes":[{"id":"gid://gitlab/Issue/500","iid":"5","title":"Review it","state":"opened","webUrl":"https://gitlab.example.com/my-group/app/-/issues/5","reference":"my-group/app#5"}],"pageInfo":{"hasNextPage":true}}`

func wantIssues() LinkedIssues {
	return LinkedIssues{
		Issues:     []ViolationIssue{{ID: 500, IID: 5, Title: "Review it", State: "opened", Reference: "my-group/app#5", WebURL: "https://gitlab.example.com/my-group/app/-/issues/5"}},
		MoreIssues: true,
	}
}

// TestListViolations_SendsItsFilters verifies that each filter reaches GitLab
// as given, that no filter sends none, and that an empty list of statuses is
// not the same as none.
func TestListViolations_SendsItsFilters(t *testing.T) {
	tests := []struct {
		name  string
		input ListViolationsInput
		want  map[string]any
	}{
		{"none", ListViolationsInput{GroupPath: " my-group "}, map[string]any{"fullPath": "my-group", "first": float64(20)}},
		{
			"all",
			ListViolationsInput{
				GroupPath: "g", ProjectID: new(int64(42)), ControlID: new(int64(21)), Status: []string{"DETECTED", "IN_REVIEW"},
				CreatedAfter: "2026-12-01", CreatedBefore: "2026-12-24", Last: new(5), Before: "c",
			},
			map[string]any{"fullPath": "g", "last": float64(5), "before": "c", "filters": map[string]any{
				"projectId": "gid://gitlab/Project/42", "controlId": "gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirementsControl/21",
				"status": []any{"DETECTED", "IN_REVIEW"}, "createdAfter": "2026-12-01", "createdBefore": "2026-12-24",
			}},
		},
		{"no status at all", ListViolationsInput{GroupPath: "g", Status: []string{}}, map[string]any{"fullPath": "g", "first": float64(20), "filters": map[string]any{"status": []any{}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, got := serve(t, reply{field: "projectComplianceViolations(", body: `{"data":{"owner":{"list":{"nodes":[{` + violationJSON + `,"auditEvent":{` + violationEventJSON + `}}],` + pageJSON + `}}}}`})
			out, err := ListViolations(t.Context(), client, tt.input)
			if err != nil {
				t.Fatalf("ListViolations() error = %v", err)
			}
			if want := (ListViolationsOutput{Violations: []Violation{wantViolation()}, Pagination: wantPage()}); !reflect.DeepEqual(out, want) {
				t.Errorf("out = %+v, want %+v", out, want)
			}
			if !reflect.DeepEqual((*got)[0].Variables, tt.want) {
				t.Errorf("variables = %#v, want %#v", (*got)[0].Variables, tt.want)
			}
		})
	}
}

// violationAnswer is the answer of a violation read whole, with more after its
// own fields.
func violationAnswer(more string) string {
	return `{"data":{"projectComplianceViolation":{` + violationJSON + more + `}}}`
}

// TestGetViolation_PublishesWhatItHas verifies every part of a violation: the
// whole audit event, its issues and a page of its notes, one of a person and
// one GitLab wrote for a user it no longer knows.
func TestGetViolation_PublishesWhatItHas(t *testing.T) {
	client, got := serve(t, reply{field: "notes(filter", body: violationAnswer(`,
		"auditEvent":{` + violationEventJSON + `,"details":"{\"change\":\"x\"}","targetId":"77","entityType":"Project","entityId":"42","entityPath":"my-group/app","ipAddress":"203.0.113.9"},
		"issues":` + issuesJSON + `,
		"notes":{"nodes":[
			{"id":"gid://gitlab/Note/1","body":"Why?","system":false,"internal":true,"createdAt":"2026-12-02T10:00:00Z","updatedAt":"2026-12-02T11:00:00Z",
				"lastEditedAt":"2026-12-02T10:30:00Z","url":"https://gitlab.example.com/v/31#note_1","author":{"username":"ana"},"lastEditedBy":{"username":"leo"},
				"resolvable":true,"resolved":true,"resolvedAt":"2026-12-02T10:50:00Z","resolvedBy":{"username":"eva"},"discussion":{"id":"gid://gitlab/Discussion/abc"}},
			{"id":"gid://gitlab/Note/2","body":"changed status","system":true,"createdAt":"2026-12-03T10:00:00Z","author":null}],` + pageJSON + `}`)})
	out, err := GetViolation(t.Context(), client, GetViolationInput{ViolationID: 31, NotesFilter: "ALL_NOTES", First: new(2), After: "c"})
	if err != nil {
		t.Fatalf("GetViolation() error = %v", err)
	}
	want := GetViolationOutput{
		Violation: wantViolation(), LinkedIssues: wantIssues(),
		Notes: []ViolationNote{
			{
				ID: 1, Body: "Why?", Internal: true, AuthorUsername: "ana", CreatedAt: "2026-12-02T10:00:00Z", UpdatedAt: "2026-12-02T11:00:00Z",
				LastEditedAt: "2026-12-02T10:30:00Z", LastEditedBy: "leo", DiscussionID: "gid://gitlab/Discussion/abc",
				Resolvable: true, Resolved: true, ResolvedAt: "2026-12-02T10:50:00Z", ResolvedBy: "eva", URL: "https://gitlab.example.com/v/31#note_1",
			},
			{ID: 2, Body: "changed status", System: true, CreatedAt: "2026-12-03T10:00:00Z"},
		},
		NotesPagination: wantPage(),
	}
	event := &want.AuditEvent
	event.Details, event.TargetID, event.IPAddress = `{"change":"x"}`, "77", "203.0.113.9"
	event.EntityType, event.EntityID, event.EntityPath = "Project", "42", "my-group/app"
	if !reflect.DeepEqual(out, want) {
		t.Errorf("out = %+v, want %+v", out, want)
	}
	if want := map[string]any{"id": want.GID, "filter": "ALL_NOTES", "first": float64(2), "after": "c"}; !reflect.DeepEqual((*got)[0].Variables, want) {
		t.Errorf("variables = %#v, want %#v", (*got)[0].Variables, want)
	}
}

// TestGetViolation_BarePlace_IsPublishedAsItIs verifies a control whose
// requirement, and a requirement whose framework, GitLab does not show, and
// that no filter of the notes is sent when none was given.
func TestGetViolation_BarePlace_IsPublishedAsItIs(t *testing.T) {
	const requirement = `{"id":"gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/11","name":"Reviews","framework":null}`
	tests := []struct {
		name, requirement string
		want              ControlRef
	}{
		{"no requirement", `null`, ControlRef{ID: 21, Name: "external_control", ExternalControlName: "Vault"}},
		{"no framework", requirement, ControlRef{ID: 21, Name: "external_control", ExternalControlName: "Vault", Requirement: &RequirementRef{ID: 11, Name: "Reviews"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, got := serve(t, reply{field: "projectComplianceViolation(", body: `{"data":{"projectComplianceViolation":{"complianceControl":{
				"id":"gid://gitlab/Control/21","name":"external_control","externalControlName":"Vault","complianceRequirement":` + tt.requirement + `},
				"issues":{"nodes":[],"pageInfo":{}},"notes":{"nodes":[],"pageInfo":{}}}}}`})
			out, err := GetViolation(t.Context(), client, GetViolationInput{ViolationID: 31})
			if err != nil {
				t.Fatalf("GetViolation() error = %v", err)
			}
			if want := (GetViolationOutput{Control: tt.want, Notes: []ViolationNote{}}); !reflect.DeepEqual(out, want) {
				t.Errorf("out = %+v, want %+v", out, want)
			}
			if _, sent := (*got)[0].Variables["filter"]; sent {
				t.Errorf("variables = %#v, want no filter", (*got)[0].Variables)
			}
		})
	}
}

// TestGetViolation_HiddenPart_IsCounted verifies that each part GitLab answers
// null is counted rather than read as something the violation does not have.
func TestGetViolation_HiddenPart_IsCounted(t *testing.T) {
	const issues, notes = `"issues":{"nodes":[],"pageInfo":{}}`, `"notes":{"nodes":[],"pageInfo":{}}`
	tests := []struct{ name, parts, want string }{
		{"nothing", issues + `,` + notes, ""},
		{"the issues", `"issues":null,` + notes, "answered 1 of"},
		{"two issues", `"issues":{"nodes":[null,null],"pageInfo":{}},` + notes, "answered 2 of"},
		{"the notes", issues + `,"notes":null`, "answered 1 of"},
		{"an issue and two notes", `"issues":{"nodes":[null],"pageInfo":{}},"notes":{"nodes":[null,null],"pageInfo":{}}`, "answered 3 of"},
		{"both lists", `"issues":{"nodes":null,"pageInfo":{}},"notes":{"nodes":null,"pageInfo":{}}`, "answered 2 of"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := serve(t, reply{field: "projectComplianceViolation(", body: violationAnswer(`,` + tt.parts)})
			out, err := GetViolation(t.Context(), client, GetViolationInput{ViolationID: 31})
			if err != nil || !strings.Contains(out.partial, tt.want) || (tt.want == "") != (out.partial == "") {
				t.Errorf("partial = %q, error = %v, want %q", out.partial, err, tt.want)
			}
			if out.Notes == nil {
				t.Error("Notes = nil, want an empty list")
			}
		})
	}
}

// TestViolationWrites_SendTheirInput verifies what each write sends and the
// violation it returns.
func TestViolationWrites_SendTheirInput(t *testing.T) {
	const gid = "gid://gitlab/ComplianceManagement::Projects::ComplianceViolation/31"
	issue := map[string]any{"violationId": gid, "projectPath": "my-group/app", "issueIid": "5"}
	link := ViolationIssueInput{ViolationID: 31, ProjectPath: " my-group/app ", IssueIID: 5}
	tests := []struct {
		name, field string
		call        func(*testing.T, string) (ViolationWriteOutput, sent, error)
		want        map[string]any
	}{
		{"update", "updateProjectComplianceViolation(", func(t *testing.T, body string) (ViolationWriteOutput, sent, error) {
			t.Helper()
			client, got := serve(t, reply{field: "updateProjectComplianceViolation(", body: body})
			out, err := UpdateViolation(t.Context(), client, UpdateViolationInput{ViolationID: 31, Status: "DISMISSED"})
			return out, (*got)[0], err
		}, map[string]any{"id": gid, "status": "DISMISSED"}},
		{"link", "linkProjectComplianceViolationIssue(", func(t *testing.T, body string) (ViolationWriteOutput, sent, error) {
			t.Helper()
			client, got := serve(t, reply{field: ": linkProjectComplianceViolationIssue(", body: body})
			out, err := LinkViolationIssue(t.Context(), client, link)
			return out, (*got)[0], err
		}, issue},
		{"unlink", "unlinkProjectComplianceViolationIssue(", func(t *testing.T, body string) (ViolationWriteOutput, sent, error) {
			t.Helper()
			client, got := serve(t, reply{field: ": unlinkProjectComplianceViolationIssue(", body: body})
			out, err := UnlinkViolationIssue(t.Context(), client, link)
			return out, (*got)[0], err
		}, issue},
	}
	const written = `{"data":{"payload":{"object":{` + violationJSON + `,"auditEvent":{` + violationEventJSON + `},"issues":`
	const hidden = "GitLab does not show this credential every issue linked to the violation"
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, request, err := tt.call(t, written+issuesJSON+`},"errors":[]}}}`)
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if want := (ViolationWriteOutput{Violation: wantViolation(), LinkedIssues: wantIssues()}); !reflect.DeepEqual(out, want) {
				t.Errorf("out = %+v, want %+v", out, want)
			}
			wantInput(t, request, tt.want)
		})
		t.Run(tt.name+" with something said beside it", func(t *testing.T) {
			out, _, err := tt.call(t, written+`null},"errors":[]}},`+denied+`}`)
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if len(out.Warnings) != 2 || !strings.Contains(out.Warnings[0], "you don't have permission") || !strings.HasPrefix(out.Warnings[1], hidden) {
				t.Errorf("Warnings = %q, want what GitLab said and the hidden issues", out.Warnings)
			}
		})
		t.Run(tt.name+" with a hidden issue", func(t *testing.T) {
			out, _, err := tt.call(t, written+`{"nodes":[null],"pageInfo":{}}},"errors":[]}}}`)
			if err != nil || len(out.Warnings) != 1 || !strings.HasPrefix(out.Warnings[0], hidden) || out.Issues != nil {
				t.Errorf("out = %+v, error = %v, want the hidden issue named", out, err)
			}
		})
	}
}

// violationFields are the rows of the card of [wantViolation], and eventRows
// those of its audit event.
const (
	violationFields = "## Compliance Violation 31\n\n- **Status**: DETECTED\n- **Project**: [my-group/app](https://gitlab.example.com/my-group/app)\n- **Project ID**: 42\n" +
		"- **Control**: minimum_approvals_required_2 (21)\n- **Requirement**: Reviews (11)\n- **Framework**: SOC 2 (7)\n- **Detected**: 1 Dec 2026 10:00 UTC\n" +
		"- **URL**: <https://gitlab.example.com/my-group/app/-/security/compliance_violations/31>\n"
	eventRows = "- **Audit event**:\n  - **Type**: `merge_request_merged`\n  - **ID**: `gid://gitlab/AuditEvents::ProjectAuditEvent/90`\n  - **Author**: ana\n  - **Target**: MergeRequest Fix it\n"
	issueRows = "\n### Linked Issues\n\n| Issue | Title | State |\n| --- | --- | --- |\n| [my-group/app#5](https://gitlab.example.com/my-group/app/-/issues/5) | Review it | opened |\n"
)

// TestFormatViolationMarkdown_RendersItsParts verifies the card of a violation
// with every part, and of one GitLab says little of.
func TestFormatViolationMarkdown_RendersItsParts(t *testing.T) {
	out := GetViolationOutput{
		Violation: wantViolation(), LinkedIssues: wantIssues(), partial: "one hidden", NotesPagination: wantPage(),
		Notes: []ViolationNote{
			{ID: 1, Body: "Why?", AuthorUsername: "ana", CreatedAt: "2026-12-02T10:00:00Z", Internal: true, Resolved: true},
			{ID: 2, Body: "changed status", System: true, CreatedAt: "2026-12-03T10:00:00Z"},
		},
	}
	event := &out.AuditEvent
	event.Details, event.TargetID, event.IPAddress = `{"change":"x"}`, "77", "203.0.113.9"
	event.EntityType, event.EntityID, event.EntityPath = "Project", "42", "my-group/app"
	wantMarkdown(t, FormatViolationMarkdown(out), violationFields+eventRows+
		"  - **Target ID**: `77`\n  - **Recorded in**: Project my-group/app\n  - **Recorded in ID**: `42`\n  - **IP address**: `203.0.113.9`\n  - **Created**: 1 Dec 2026 09:59 UTC\n"+issueRows+
		"\n### Event Details\n\n```json\n{\"change\":\"x\"}\n```\n"+
		"\n### Notes\n\n- **@ana, 2 Dec 2026 10:00 UTC, internal, resolved**: Why?\n- **Change by Unknown author, 3 Dec 2026 10:00 UTC**: changed status\n\nShowing 2 items | next page cursor: `end` | prev page cursor: `start`\n",
		"clickable links", "one hidden", "first 100 issues", actionViolationUpdate, actionViolationIssueLink)

	wantMarkdown(t, FormatViolationMarkdown(GetViolationOutput{ID: 32, Control: ControlRef{ID: 21, Name: "has_forks"}}),
		"## Compliance Violation 32\n\n- **Project ID**: 0\n- **Control**: has_forks (21)\n- **Audit event**:\n", actionViolationUpdate, actionViolationIssueLink)
}

// TestFormatViolationWriteMarkdown_ShowsTheIssuesAndTheWarnings verifies the
// card of a violation after a write, and that it asks for its links to be kept
// whichever of its addresses GitLab gave.
func TestFormatViolationWriteMarkdown_ShowsTheIssuesAndTheWarnings(t *testing.T) {
	out := ViolationWriteOutput{Violation: wantViolation(), LinkedIssues: wantIssues(), Warnings: []string{"first"}}
	wantMarkdown(t, FormatViolationWriteMarkdown(out), violationFields+eventRows+"  - **Created**: 1 Dec 2026 09:59 UTC\n- **Warning**: first\n"+issueRows,
		"clickable links", "first 100 issues", actionViolationGet, actionViolationUpdate)

	addresses := map[string]ViolationWriteOutput{
		"its own":     {Violation: Violation{WebURL: "https://gitlab.example.com/v"}},
		"its project": {Violation: Violation{Project: ProjectRef{FullPath: "g/p", WebURL: "https://gitlab.example.com/g/p"}}},
		"an issue":    {LinkedIssues: LinkedIssues{Issues: wantIssues().Issues}},
	}
	for name, linked := range addresses {
		t.Run(name, func(t *testing.T) {
			if got := FormatViolationWriteMarkdown(linked); !strings.Contains(got, toolutil.HintPreserveLinks) {
				t.Errorf("no hint to keep the links: %s", got)
			}
		})
	}
	if got := FormatViolationWriteMarkdown(ViolationWriteOutput{}); strings.Contains(got, toolutil.HintPreserveLinks) {
		t.Errorf("a card with no link asks to keep it: %s", got)
	}
}

// TestFormatViolationListMarkdown_RendersThePage verifies the table, that an
// external control goes by its own name, and what the last page of the capped
// report says.
func TestFormatViolationListMarkdown_RendersThePage(t *testing.T) {
	external := wantViolation()
	external.WebURL, external.AuditEvent = "", ViolationEvent{TargetDetails: "app"}
	external.Control.ExternalControlName = "Vault"
	const row = "| [31](https://gitlab.example.com/my-group/app/-/security/compliance_violations/31) | DETECTED | [my-group/app](https://gitlab.example.com/my-group/app) | minimum_approvals_required_2 | ana | MergeRequest Fix it | 1 Dec 2026 10:00 UTC |\n"
	const head = "## Compliance Violations (2)\n\n| Violation | Status | Project | Control | Author | Target | Detected |\n| --- | --- | --- | --- | --- | --- | --- |\n" + row +
		"| 31 | DETECTED | [my-group/app](https://gitlab.example.com/my-group/app) | Vault |  | app | 1 Dec 2026 10:00 UTC |\n"
	out := ListViolationsOutput{Violations: []Violation{wantViolation(), external}, Pagination: wantPage()}
	wantMarkdown(t, FormatViolationListMarkdown(out), head+"\nShowing 2 items | next page cursor: `end` | prev page cursor: `start`\n",
		"clickable links", actionViolationGet, actionViolationUpdate)
	out.Pagination, out.partial = toolutil.GraphQLPaginationOutput{HasPreviousPage: true, StartCursor: "start"}, "one hidden"
	wantMarkdown(t, FormatViolationListMarkdown(out), head+"\nShowing 2 items | prev page cursor: `start`\n",
		"clickable links", "one hidden", "at most 100 records", actionViolationGet, actionViolationUpdate)
	if got := FormatViolationListMarkdown(ListViolationsOutput{}); !strings.Contains(got, "No compliance violations found") {
		t.Errorf("an empty page = %q", got)
	}
}
