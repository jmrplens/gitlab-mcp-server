// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// issue_links_test.go contains unit tests for the issue link MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package issuelinks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// testPathIssueLinks identifies the test path issue links constant used by this package.
const testPathIssueLinks = "/api/v4/projects/10/issues/5/links"

// testFieldIssueLinkID is the field name the link handlers spell in their
// refusals; the handlers keep it as a literal rather than a constant of their
// own, so the tests hold the spelling once here.
const testFieldIssueLinkID = "issue_link_id"

// testProjectID identifies the test project ID constant used by this package.
const testProjectID = "10"

// fmtLinkTypeWant identifies the fmt link type want constant used by this package.
const fmtLinkTypeWant = "LinkType = %q, want %q"

// testLinkRelatesTo identifies the test link relates to constant used by this package.
const testLinkRelatesTo = "relates_to"

// ---------------------------------------------------------------------------
// Issue Link List
// ---------------------------------------------------------------------------.

// TestIssueLinkList_Success verifies IssueLinkList when success.
func TestIssueLinkList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathIssueLinks && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"id":100,"iid":8,"title":"Related issue","state":"opened","project_id":10,"issue_link_id":1,"link_type":"relates_to","web_url":"https://gitlab.example.com/group/project/-/issues/8"}
			]`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID,
		IssueIID:  5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Relations) != 1 {
		t.Fatalf("expected 1 relation, got %d", len(out.Relations))
	}
	r := out.Relations[0]
	if r.ID != 100 {
		t.Errorf("ID = %d, want 100", r.ID)
	}
	if r.IID != 8 {
		t.Errorf("IID = %d, want 8", r.IID)
	}
	if r.Title != "Related issue" {
		t.Errorf("Title = %q, want %q", r.Title, "Related issue")
	}
	if r.LinkType != testLinkRelatesTo {
		t.Errorf(fmtLinkTypeWant, r.LinkType, testLinkRelatesTo)
	}
	if r.IssueLinkID != 1 {
		t.Errorf("IssueLinkID = %d, want 1", r.IssueLinkID)
	}
}

// TestIssueLinkList_Empty verifies IssueLinkList when empty.
func TestIssueLinkList_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathIssueLinks && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID,
		IssueIID:  5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Relations) != 0 {
		t.Fatalf("expected 0 relations, got %d", len(out.Relations))
	}
}

// TestIssueLinkList_PublishesTheCapturedKeys verifies that the keys
// API::Entities::RelatedIssue sends and client-go's IssueRelation does not
// model reach the caller through the handler, off the same bytes the SDK
// decoded. The body carries a licensed key and a content-gated one beside the
// unconditional ones, so a shape that dropped the capture would fail here and
// not only in the reader's own test.
func TestIssueLinkList_PublishesTheCapturedKeys(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathIssueLinks && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, relationCaptureBody)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, IssueIID: 5})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Relations) != 1 {
		t.Fatalf("expected 1 relation, got %d", len(out.Relations))
	}
	got := out.Relations[0]
	scalars := map[string][2]any{
		"severity":              {got.Severity, "HIGH"},
		"type":                  {got.Type, "ISSUE"},
		"issue_type":            {got.IssueType, "issue"},
		"closed_at":             {got.ClosedAt, "2026-01-06T09:00:00Z"},
		"epic_iid":              {got.EpicIID, int64(2)},
		"health_status":         {got.HealthStatus, "on_track"},
		"task_status":           {got.TaskStatus, "2 of 4 tasks completed"},
		"blocking_issues_count": {got.BlockingIssuesCount, int64(2)},
		"merge_requests_count":  {got.MergeRequestsCount, int64(5)},
		"upvotes":               {got.Upvotes, int64(6)},
		"downvotes":             {got.Downvotes, int64(3)},
		"imported":              {got.Imported, true},
		"imported_from":         {got.ImportedFrom, "github"},
		"has_tasks":             {got.HasTasks, true},
		"discussion_locked":     {got.DiscussionLocked, true},
		"moved_to_id":           {got.MovedToID, int64(44)},
		"start_date":            {got.StartDate, "2026-01-03"},
		"service_desk_reply_to": {got.ServiceDeskReplyTo, "desk@e.com"},
	}
	for name, pair := range scalars {
		t.Run(name, func(t *testing.T) {
			if pair[0] != pair[1] {
				t.Errorf("List() published %s = %v, want %v", name, pair[0], pair[1])
			}
		})
	}
	assertRelationObjectsPublished(t, got)
}

// assertRelationObjectsPublished checks the five objects the relation carries,
// each dereferenced through its own guard so a nil never panics the test.
func assertRelationObjectsPublished(t *testing.T, got RelationOutput) {
	t.Helper()
	t.Run("epic", func(t *testing.T) {
		if got.Epic == nil || got.Epic.IID != 2 {
			t.Errorf("epic = %+v, want the EpicBaseEntity object", got.Epic)
		}
	})
	t.Run("iteration", func(t *testing.T) {
		if got.Iteration == nil || got.Iteration.Title != "Sprint 4" {
			t.Errorf("iteration = %+v", got.Iteration)
		}
	})
	t.Run("_links", func(t *testing.T) {
		if got.Links == nil || got.Links.Notes == "" {
			t.Errorf("_links = %+v", got.Links)
		}
	})
	t.Run("closed_by", func(t *testing.T) {
		if got.ClosedBy == nil || got.ClosedBy.Username != "cara" {
			t.Errorf("closed_by = %+v", got.ClosedBy)
		}
	})
	t.Run("the two stat objects", func(t *testing.T) {
		if got.TimeStats == nil || got.TaskCompletionStatus == nil {
			t.Errorf("time_stats/task_completion_status = %+v/%+v", got.TimeStats, got.TaskCompletionStatus)
		}
	})
}

// TestIssueLinkList_CaptureUnreadable verifies the handler reports a body the
// relation reader cannot hold rather than serving a relation with the keys
// silently missing. GitLab cannot send this, so the mock is where it is
// reachable: the SDK decodes a list of objects and the reader is handed the
// same bytes with a key typed as something it is not.
func TestIssueLinkList_CaptureUnreadable(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathIssueLinks && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":100,"blocking_issues_count":"two"}]`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))

	_, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, IssueIID: 5})
	if err == nil {
		t.Fatal("expected an error for a captured body the relation reader cannot hold")
	}
	if !strings.Contains(err.Error(), toolListIssueLinks) {
		t.Errorf("error = %v, want it to name the operation", err)
	}
}

// TestIssueLinkList_MissingProjectID verifies that List refuses a call naming
// no project without reaching GitLab, and says which field it refused on.
func TestIssueLinkList_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := List(context.Background(), client, ListInput{IssueIID: 5})
	assertContains(t, err, fieldProjectID)
}

// TestIssueLinkList_MissingIssueIID verifies that an unset issue_iid is refused
// by the handler rather than sent to GitLab as issue 0, which is the shape a
// missing field arrives in: the zero value, not a negative one.
func TestIssueLinkList_MissingIssueIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	assertContains(t, err, fieldIssueIID)
}

// TestIssueLinkList_CancelledContext verifies that a context already cancelled
// ends the call in the handler, before a request is issued, and that the
// refusal names the operation.
func TestIssueLinkList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := List(ctx, client, ListInput{ProjectID: testProjectID, IssueIID: 5})
	assertContains(t, err, toolListIssueLinks)
}

// ---------------------------------------------------------------------------
// Issue Link Get
// ---------------------------------------------------------------------------.

// TestIssueLinkGet_Success verifies IssueLinkGet when success.
func TestIssueLinkGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/10/issues/5/links/1" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,
				"source_issue":{"id":50,"iid":5,"project_id":10,"title":"Source","state":"opened","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"},
				"target_issue":{"id":80,"iid":8,"project_id":10,"title":"Target","state":"opened","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"},
				"link_type":"blocks"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID:   testProjectID,
		IssueIID:    5,
		IssueLinkID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 1 {
		t.Errorf("ID = %d, want 1", out.ID)
	}
	if out.SourceIssue == nil || out.SourceIssue.IID != 5 {
		t.Errorf("SourceIssue.IID = %v, want 5", out.SourceIssue)
	}
	if out.TargetIssue == nil || out.TargetIssue.IID != 8 {
		t.Errorf("TargetIssue.IID = %v, want 8", out.TargetIssue)
	}
	if out.LinkType != "blocks" {
		t.Errorf(fmtLinkTypeWant, out.LinkType, "blocks")
	}
}

// linkBodyBeyondIssueBasic is a link whose two issues carry, beside what
// API::Entities::IssueBasic renders, every key of client-go's Issue that the
// entity does not. GitLab never sends the second set on this route; the body
// carries it so the SDK decodes it and the test can show that nothing of it
// reaches the published link.
const linkBodyBeyondIssueBasic = `{
	"id":1,
	"source_issue":{"id":50,"iid":5,"project_id":10,"title":"Source","state":"opened",
		"type":"ISSUE","start_date":"2026-01-02","blocking_issues_count":2,
		"external_id":"EXT-1","health_status":"on_track","moved_to_id":9,"subscribed":true,
		"label_details":[{"id":1,"name":"bug"}],"references":{"short":"#5"},
		"_links":{"self":"s"},"issue_link_id":7,"epic_issue_id":8,"epic":{"id":3},
		"iteration":{"id":4},"service_desk_reply_to":"desk@e.com"},
	"target_issue":{"id":80,"iid":8,"project_id":10,"title":"Target","state":"opened",
		"type":"INCIDENT","start_date":"2026-02-03","blocking_issues_count":0},
	"link_type":"blocks"
}`

// TestIssueLinkGet_PublishesWhatIssueBasicRendersAndNothingElse checks both
// halves of the reshape through the handler: the three keys IssueBasic sends
// and client-go does not model arrive at the position they were sent at, and
// the twelve the entity never renders are absent from the published JSON even
// when the SDK decoded them. A zero blocking count is published as zero on
// the target, since an Enterprise build reports it and zero is an answer.
func TestIssueLinkGet_PublishesWhatIssueBasicRendersAndNothingElse(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/10/issues/5/links/1" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, linkBodyBeyondIssueBasic)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 5, IssueLinkID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.SourceIssue == nil || out.TargetIssue == nil {
		t.Fatalf("Get() = %+v, want both issues", out)
	}
	source, target := out.SourceIssue, out.TargetIssue
	if source.Type != "ISSUE" || source.StartDate != "2026-01-02" ||
		source.BlockingIssuesCount == nil || *source.BlockingIssuesCount != 2 {
		t.Errorf("source issue captured keys = %q/%q/%v", source.Type, source.StartDate, source.BlockingIssuesCount)
	}
	if target.Type != "INCIDENT" || target.StartDate != "2026-02-03" ||
		target.BlockingIssuesCount == nil || *target.BlockingIssuesCount != 0 {
		t.Errorf("target issue captured keys = %q/%q/%v", target.Type, target.StartDate, target.BlockingIssuesCount)
	}

	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal Get() output: %v", err)
	}
	var published struct {
		SourceIssue map[string]any `json:"source_issue"`
	}
	if err = json.Unmarshal(raw, &published); err != nil {
		t.Fatalf("unmarshal Get() output: %v", err)
	}
	for _, key := range []string{
		"external_id", "health_status", "moved_to_id", "label_details", "references", "subscribed",
		"_links", "issue_link_id", "epic_issue_id", "epic", "iteration", "service_desk_reply_to",
	} {
		t.Run(key, func(t *testing.T) {
			if value, ok := published.SourceIssue[key]; ok {
				t.Errorf("source_issue published %s = %v, a key IssueBasic never renders", key, value)
			}
		})
	}
}

// TestIssueLinkGetAndList_Weight_IsPublishedAsGitLabSendsIt holds the weight
// of both issues of a link, and of a related issue, to what GitLab sent: 0 is
// a weight and is published as 0, null is an issue without one and publishes
// no key. client-go's int64 reads both as 0, and the output tagged it
// omitempty, so a weight of 0 used to vanish (issue 1390).
func TestIssueLinkGetAndList_Weight_IsPublishedAsGitLabSendsIt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case testPathIssueLinks + "/1":
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"link_type":"relates_to",
				"source_issue":{"id":50,"iid":5,"weight":0},"target_issue":{"id":51,"iid":6,"weight":null}}`)
		case testPathIssueLinks:
			testutil.RespondJSON(w, http.StatusOK, `[{"id":52,"iid":7,"weight":0,"issue_link_id":1,"link_type":"relates_to"},
				{"id":53,"iid":8,"weight":null,"issue_link_id":2,"link_type":"relates_to"},
				{"id":54,"iid":9,"weight":3,"issue_link_id":3,"link_type":"relates_to"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	link, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 5, IssueLinkID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if got := publishedWeight(t, link.SourceIssue); got != "0" {
		t.Errorf("source issue publishes weight %q, want 0", got)
	}
	if got := publishedWeight(t, link.TargetIssue); got != "" {
		t.Errorf("target issue publishes weight %q, want none", got)
	}
	related, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, IssueIID: 5})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(related.Relations) != 3 {
		t.Fatalf("List() = %d relations, want 3", len(related.Relations))
	}
	for i, want := range []string{"0", "", "3"} {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			if got := publishedWeight(t, related.Relations[i]); got != want {
				t.Errorf("relation %d publishes weight %q, want %q", i, got, want)
			}
		})
	}
}

// publishedWeight marshals one output as a client receives it and returns its
// weight's JSON, or "" when no weight is published.
func publishedWeight(t *testing.T, output any) string {
	t.Helper()
	raw, err := json.Marshal(output)
	if err != nil {
		t.Fatalf("marshal the output: %v", err)
	}
	var published map[string]json.RawMessage
	if err = json.Unmarshal(raw, &published); err != nil {
		t.Fatalf("decode the published output: %v", err)
	}
	return string(published["weight"])
}

// TestIssueLinkGet_CaptureUnreadable verifies the handler reports a body the
// link reader cannot hold rather than serving a link with the captured keys
// silently missing. GitLab cannot send this, so the mock is where it is
// reachable: the SDK ignores the key and the reader is handed the same bytes
// with it typed as something it is not.
func TestIssueLinkGet_CaptureUnreadable(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"source_issue":{"id":50,"blocking_issues_count":"two"},"link_type":"blocks"}`)
	}))
	_, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 5, IssueLinkID: 1})
	assertContains(t, err, toolGetIssueLink)
}

// TestIssueLinkCreate_CaptureUnreadable is the same refusal on the create
// path, which reads the link GitLab answers the POST with through the same
// reader: the link exists by then, and the error says the answer could not be
// read rather than pretending the create failed at GitLab.
func TestIssueLinkCreate_CaptureUnreadable(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":2,"target_issue":{"id":80,"start_date":7},"link_type":"relates_to"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID, IssueIID: 5, TargetProjectID: "20", TargetIssueIID: "12",
	})
	assertContains(t, err, toolCreateIssueLink)
}

// TestIssueLinkGet_MissingProjectID verifies that Get refuses a call naming no
// project without reaching GitLab, and says which field it refused on.
func TestIssueLinkGet_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Get(context.Background(), client, GetInput{IssueIID: 5, IssueLinkID: 1})
	assertContains(t, err, fieldProjectID)
}

// TestIssueLinkGet_MissingIssueIID verifies that an unset issue_iid is refused
// by the handler rather than sent to GitLab as issue 0.
func TestIssueLinkGet_MissingIssueIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueLinkID: 1})
	assertContains(t, err, fieldIssueIID)
}

// TestIssueLinkGet_MissingLinkID verifies that an unset issue_link_id is
// refused by the handler rather than fetched as link 0.
func TestIssueLinkGet_MissingLinkID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 5})
	assertContains(t, err, testFieldIssueLinkID)
}

// TestIssueLinkGet_CancelledContext verifies that a context already cancelled
// ends the call in the handler, before a request is issued.
func TestIssueLinkGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := Get(ctx, client, GetInput{ProjectID: testProjectID, IssueIID: 5, IssueLinkID: 1})
	assertContains(t, err, toolGetIssueLink)
}

// ---------------------------------------------------------------------------
// Issue Link Create
// ---------------------------------------------------------------------------.

// TestIssueLinkCreate_Success verifies IssueLinkCreate when success.
func TestIssueLinkCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathIssueLinks && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":2,
				"source_issue":{"id":50,"iid":5,"project_id":10,"title":"Source","state":"opened","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"},
				"target_issue":{"id":120,"iid":12,"project_id":20,"title":"Target","state":"opened","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"},
				"link_type":"is_blocked_by"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:       testProjectID,
		IssueIID:        5,
		TargetProjectID: "20",
		TargetIssueIID:  "12",
		LinkType:        "is_blocked_by",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 2 {
		t.Errorf("ID = %d, want 2", out.ID)
	}
	if out.TargetIssue == nil || out.TargetIssue.IID != 12 {
		t.Errorf("TargetIssue.IID = %v, want 12", out.TargetIssue)
	}
	if out.TargetIssue == nil || out.TargetIssue.ProjectID != 20 {
		t.Errorf("TargetIssue.ProjectID = %v, want 20", out.TargetIssue)
	}
	if out.LinkType != "is_blocked_by" {
		t.Errorf(fmtLinkTypeWant, out.LinkType, "is_blocked_by")
	}
}

// TestIssueLinkCreate_WithoutLinkType verifies IssueLinkCreate when without link type.
func TestIssueLinkCreate_WithoutLinkType(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathIssueLinks && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":3,
				"source_issue":{"id":50,"iid":5,"project_id":10,"title":"Source","state":"opened","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"},
				"target_issue":{"id":70,"iid":7,"project_id":10,"title":"Target","state":"opened","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"},
				"link_type":"relates_to"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:       testProjectID,
		IssueIID:        5,
		TargetProjectID: testProjectID,
		TargetIssueIID:  "7",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.LinkType != testLinkRelatesTo {
		t.Errorf(fmtLinkTypeWant, out.LinkType, testLinkRelatesTo)
	}
}

// createSentBody drives Create against a stub instance and returns the
// top-level fields of the JSON body that reached it.
//
// link_type is the one optional field of the create request, guarded by
// `if input.LinkType != ""`, and the link these tests get back is a fixture of
// their own writing, so no assertion on the output can tell whether the guard
// fired. Inverting it drops the type the caller asked for and sends an empty
// one instead, which GitLab would store as the default relationship, and the
// request is the only place that is visible.
func createSentBody(t *testing.T, input CreateInput) map[string]any {
	t.Helper()
	var captured string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "unreadable body", http.StatusInternalServerError)
			return
		}
		captured = string(raw)
		testutil.RespondJSON(w, http.StatusCreated, `{"id":3,"link_type":"relates_to"}`)
	}))
	if _, err := Create(context.Background(), client, input); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	fields := map[string]any{}
	if err := json.Unmarshal([]byte(captured), &fields); err != nil {
		t.Fatalf("request body %q is not a JSON object: %v", captured, err)
	}
	return fields
}

// TestIssueLinkCreate_SendsTheLinkTypeTheCallerAsked checks that a link_type
// the caller supplied reaches GitLab as that value, and that the two target
// fields travel with it. Without this the handler could send no link_type at
// all and every assertion on the response, which the fixture writes, would
// still pass.
func TestIssueLinkCreate_SendsTheLinkTypeTheCallerAsked(t *testing.T) {
	body := createSentBody(t, CreateInput{
		ProjectID:       testProjectID,
		IssueIID:        5,
		TargetProjectID: "20",
		TargetIssueIID:  "12",
		LinkType:        "is_blocked_by",
	})
	sent := map[string]any{
		"link_type":         "is_blocked_by",
		"target_project_id": "20",
		"target_issue_iid":  "12",
	}
	for field, want := range sent {
		t.Run(field, func(t *testing.T) {
			if body[field] != want {
				t.Errorf("request sent %s = %v, want %v", field, body[field], want)
			}
		})
	}
}

// TestIssueLinkCreate_SendsNoLinkTypeWhenUnset checks that a caller who named
// no link type has none chosen for them: the SDK's field carries no omitempty,
// so the key is on the wire either way, and what the guard decides is whether
// it carries null or the empty string GitLab has no relationship for.
func TestIssueLinkCreate_SendsNoLinkTypeWhenUnset(t *testing.T) {
	body := createSentBody(t, CreateInput{
		ProjectID:       testProjectID,
		IssueIID:        5,
		TargetProjectID: "20",
		TargetIssueIID:  "12",
	})
	if got, ok := body["link_type"]; !ok || got != nil {
		t.Errorf("request sent link_type = %v (present: %t), want null", got, ok)
	}
}

// TestIssueLinkCreate_MissingProjectID verifies that Create refuses a call
// naming no source project without reaching GitLab.
func TestIssueLinkCreate_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Create(context.Background(), client, CreateInput{IssueIID: 5, TargetProjectID: "20", TargetIssueIID: "12"})
	assertContains(t, err, fieldProjectID)
}

// TestIssueLinkCreate_MissingIssueIID verifies that an unset issue_iid is
// refused by the handler rather than sent to GitLab as issue 0, which would
// link the target issue to nothing.
func TestIssueLinkCreate_MissingIssueIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: testProjectID, TargetProjectID: "20", TargetIssueIID: "12"})
	assertContains(t, err, fieldIssueIID)
}

// TestIssueLinkCreate_MissingTargetProject verifies that a call naming no
// target project is refused by the handler, not by GitLab.
func TestIssueLinkCreate_MissingTargetProject(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: testProjectID, IssueIID: 5, TargetIssueIID: "12"})
	assertContains(t, err, "target_project_id")
}

// TestIssueLinkCreate_MissingTargetIssue verifies that a call naming no target
// issue is refused by the handler, not by GitLab.
func TestIssueLinkCreate_MissingTargetIssue(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: testProjectID, IssueIID: 5, TargetProjectID: "20"})
	assertContains(t, err, "target_issue_iid")
}

// TestIssueLinkCreate_CancelledContext verifies that a context already
// cancelled ends the call in the handler, before a link is created.
func TestIssueLinkCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{ProjectID: testProjectID, IssueIID: 5, TargetProjectID: "20", TargetIssueIID: "12"})
	assertContains(t, err, toolCreateIssueLink)
}

// ---------------------------------------------------------------------------
// Issue Link Delete
// ---------------------------------------------------------------------------.

// TestIssueLinkDelete_Success verifies IssueLinkDelete when success.
func TestIssueLinkDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/10/issues/5/links/1" && r.Method == http.MethodDelete {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,
				"source_issue":{"id":50,"iid":5,"project_id":10,"title":"Source","state":"opened","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"},
				"target_issue":{"id":80,"iid":8,"project_id":10,"title":"Target","state":"opened","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"},
				"link_type":"relates_to"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		ProjectID:   testProjectID,
		IssueIID:    5,
		IssueLinkID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestIssueLinkDelete_MissingProjectID verifies that Delete refuses a call
// naming no project without reaching GitLab.
func TestIssueLinkDelete_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	err := Delete(context.Background(), client, DeleteInput{IssueIID: 5, IssueLinkID: 1})
	assertContains(t, err, fieldProjectID)
}

// TestIssueLinkDelete_MissingIssueIID verifies that an unset issue_iid is
// refused by the handler rather than sent as issue 0 on a DELETE.
func TestIssueLinkDelete_MissingIssueIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID, IssueLinkID: 1})
	assertContains(t, err, fieldIssueIID)
}

// TestIssueLinkDelete_MissingLinkID verifies that an unset issue_link_id is
// refused by the handler rather than sent as link 0 on a DELETE.
func TestIssueLinkDelete_MissingLinkID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID, IssueIID: 5})
	assertContains(t, err, testFieldIssueLinkID)
}

// TestIssueLinkDelete_CancelledContext verifies that a context already
// cancelled ends the call in the handler, before a link is removed.
func TestIssueLinkDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)
	err := Delete(ctx, client, DeleteInput{ProjectID: testProjectID, IssueIID: 5, IssueLinkID: 1})
	assertContains(t, err, toolDeleteIssueLink)
}

// ---------------------------------------------------------------------------
// assertContains verifies that err is non-nil and its message contains substr.
// ---------------------------------------------------------------------------.
func assertContains(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", substr)
	}
	if !strings.Contains(err.Error(), substr) {
		t.Errorf("error %q does not contain %q", err.Error(), substr)
	}
}

// TestIssueIIDNegative_Validation ensures negative issue_iid is rejected by all handlers.
func TestIssueIIDNegative_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const pid = "my/project"

	tests := []struct {
		name string
		fn   func() error
	}{
		{"List", func() error { _, e := List(ctx, client, ListInput{ProjectID: pid, IssueIID: -1}); return e }},
		{"Get", func() error {
			_, e := Get(ctx, client, GetInput{ProjectID: pid, IssueIID: -5, IssueLinkID: 1})
			return e
		}},
		{"Create", func() error {
			_, e := Create(ctx, client, CreateInput{ProjectID: pid, IssueIID: -3, TargetProjectID: "other", TargetIssueIID: "10"})
			return e
		}},
		{"Delete", func() error {
			return Delete(ctx, client, DeleteInput{ProjectID: pid, IssueIID: -2, IssueLinkID: 1})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertContains(t, tt.fn(), "issue_iid")
		})
	}
}

// TestIssueLinkIDNegative_Validation ensures negative issue_link_id is rejected.
func TestIssueLinkIDNegative_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const pid = "my/project"

	tests := []struct {
		name string
		fn   func() error
	}{
		{"Get", func() error {
			_, e := Get(ctx, client, GetInput{ProjectID: pid, IssueIID: 10, IssueLinkID: -1})
			return e
		}},
		{"Delete", func() error {
			return Delete(ctx, client, DeleteInput{ProjectID: pid, IssueIID: 10, IssueLinkID: -5})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertContains(t, tt.fn(), testFieldIssueLinkID)
		})
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// FormatOutputMarkdown
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_Populated checks the whole card of one issue link:
// the link's own rows, the two issues as nested objects with their titles
// linked and the confidential marker one of them carries, and the guidance
// section naming the canonical action.
func TestFormatOutputMarkdown_Populated(t *testing.T) {
	out := Output{
		ID: 42,
		SourceIssue: &IssueRefOutput{
			IID: 5, ProjectID: 10, Title: "Source", State: "opened",
			WebURL: "https://gitlab.example.com/g/p/-/issues/5",
		},
		TargetIssue: &IssueRefOutput{
			IID: 8, ProjectID: 20, Title: "Target", State: "closed",
			WebURL: "https://gitlab.example.com/g/p/-/issues/8", Confidential: true,
		},
		LinkType: "blocks",
	}
	want := "## Issue Link\n\n" +
		"- **ID**: 42\n" +
		"- **Link Type**: blocks\n" +
		"- **Source Issue**:\n" +
		"  - **IID**: 5\n" +
		"  - **Project ID**: 10\n" +
		"  - **Title**: [Source](https://gitlab.example.com/g/p/-/issues/5)\n" +
		"  - **State**: 🟢 opened\n" +
		"- **Target Issue**:\n" +
		"  - **IID**: 8\n" +
		"  - **Project ID**: 20\n" +
		"  - **Title**: [Target](https://gitlab.example.com/g/p/-/issues/8)\n" +
		"  - **State**: 🔴 closed\n" +
		"  - 🔒 **Confidential**\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'issue.link_list' to see all links for this issue\n"
	if got := FormatOutputMarkdown(out); got != want {
		t.Errorf("FormatOutputMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestFormatOutputMarkdown_Empty verifies FormatOutputMarkdown when empty.
func TestFormatOutputMarkdown_Empty(t *testing.T) {
	md := FormatOutputMarkdown(Output{})
	if md != "" {
		t.Errorf("expected empty string for zero-ID output, got %q", md)
	}
}

// TestFormatOutputMarkdown_NilIssueObjects checks the whole card of a link
// whose two issue objects the response omitted: each side says so on its own
// row rather than opening a nested object with nothing under it.
func TestFormatOutputMarkdown_NilIssueObjects(t *testing.T) {
	want := "## Issue Link\n\n" +
		"- **ID**: 7\n" +
		"- **Link Type**: relates_to\n" +
		"- **Source Issue**: (not available)\n" +
		"- **Target Issue**: (not available)\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'issue.link_list' to see all links for this issue\n"
	if got := FormatOutputMarkdown(Output{ID: 7, LinkType: "relates_to"}); got != want {
		t.Errorf("FormatOutputMarkdown(nil issues)\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_Populated checks the whole rendering of the related
// issues: the heading, the header row, one row per relation with the state
// emoji and the confidential marker, and the guidance section.
func TestFormatListMarkdown_Populated(t *testing.T) {
	out := ListOutput{
		Relations: []RelationOutput{
			{
				ID: 100, IID: 8, Title: "Related issue", State: "opened", LinkType: "relates_to",
				IssueLinkID: 1, WebURL: "https://gitlab.example.com/g/p/-/issues/8",
				Author: &UserOutput{Username: "alice"},
			},
			{
				ID: 200, IID: 9, Title: "Blocking issue", State: "closed", LinkType: "blocks",
				IssueLinkID: 2, WebURL: "https://gitlab.example.com/g/p/-/issues/9", Confidential: true,
			},
		},
	}
	want := "## Issue Relations (2)\n\n" +
		"| ID | IID | Title | State | Link Type | Link ID | Author |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| 100 | 8 | [Related issue](https://gitlab.example.com/g/p/-/issues/8) | 🟢 opened | relates_to | 1 | @alice |\n" +
		"| 200 | 9 | [Blocking issue](https://gitlab.example.com/g/p/-/issues/9) 🔒 | 🔴 closed | blocks | 2 |  |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'issue.link_create' to add a new link between issues\n"
	if got := FormatListMarkdown(out); got != want {
		t.Errorf("FormatListMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestFormatListMarkdown_Empty checks that an empty list is the one sentence
// and nothing else: no heading counting zero above it.
func TestFormatListMarkdown_Empty(t *testing.T) {
	want := "No linked issues found.\n"
	if got := FormatListMarkdown(ListOutput{}); got != want {
		t.Errorf("FormatListMarkdown(empty) = %q, want %q", got, want)
	}
}

// TestFormatListMarkdown_NoState checks the row of a relation whose state the
// response did not carry: the State cell is empty. Without the guard the cell
// would read "❓", the emoji for a state that is none of the ones GitLab
// names, which claims an unknown state where GitLab said nothing at all.
func TestFormatListMarkdown_NoState(t *testing.T) {
	want := "## Issue Relations (1)\n\n" +
		"| ID | IID | Title | State | Link Type | Link ID | Author |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| 3 | 4 | [Stateless](https://gitlab.example.com/g/p/-/issues/4) |  | blocks | 6 |  |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'issue.link_create' to add a new link between issues\n"
	got := FormatListMarkdown(ListOutput{Relations: []RelationOutput{
		{
			ID: 3, IID: 4, Title: "Stateless", LinkType: "blocks", IssueLinkID: 6,
			WebURL: "https://gitlab.example.com/g/p/-/issues/4",
		},
	}})
	if got != want {
		t.Errorf("FormatListMarkdown(no state)\n got %q\nwant %q", got, want)
	}
}

// TestFormatOutputMarkdown_NoState checks the card of a link whose issue
// carries no state: the nested object has no State row rather than one holding
// the emoji for an unknown state.
func TestFormatOutputMarkdown_NoState(t *testing.T) {
	want := "## Issue Link\n\n" +
		"- **ID**: 11\n" +
		"- **Link Type**: relates_to\n" +
		"- **Source Issue**:\n" +
		"  - **IID**: 5\n" +
		"  - **Project ID**: 10\n" +
		"  - **Title**: [Stateless](https://gitlab.example.com/g/p/-/issues/5)\n" +
		"- **Target Issue**: (not available)\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'issue.link_list' to see all links for this issue\n"
	got := FormatOutputMarkdown(Output{
		ID:       11,
		LinkType: testLinkRelatesTo,
		SourceIssue: &IssueRefOutput{
			IID: 5, ProjectID: 10, Title: "Stateless",
			WebURL: "https://gitlab.example.com/g/p/-/issues/5",
		},
	})
	if got != want {
		t.Errorf("FormatOutputMarkdown(no state)\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// toOutput converter
// ---------------------------------------------------------------------------.

// TestToOutput_FullFields verifies ToOutput when full fields.
func TestToOutput_FullFields(t *testing.T) {
	link := &gl.IssueLink{
		ID:       42,
		LinkType: "blocks",
		SourceIssue: &gl.Issue{
			IID:       5,
			ProjectID: 10,
		},
		TargetIssue: &gl.Issue{
			IID:       8,
			ProjectID: 20,
		},
	}
	out := toOutput(link, linkExtra{})

	if out.ID != 42 {
		t.Errorf("ID = %d, want 42", out.ID)
	}
	if out.LinkType != "blocks" {
		t.Errorf("LinkType = %q, want %q", out.LinkType, "blocks")
	}
	if out.SourceIssue == nil || out.SourceIssue.IID != 5 || out.SourceIssue.ProjectID != 10 {
		t.Errorf("SourceIssue = %+v, want IID 5 project 10", out.SourceIssue)
	}
	if out.TargetIssue == nil || out.TargetIssue.IID != 8 || out.TargetIssue.ProjectID != 20 {
		t.Errorf("TargetIssue = %+v, want IID 8 project 20", out.TargetIssue)
	}
}

// TestToOutput_NilSourceIssue verifies ToOutput when nil source issue.
func TestToOutput_NilSourceIssue(t *testing.T) {
	link := &gl.IssueLink{
		ID:       1,
		LinkType: "relates_to",
		TargetIssue: &gl.Issue{
			IID:       8,
			ProjectID: 20,
		},
	}
	out := toOutput(link, linkExtra{})

	if out.SourceIssue != nil {
		t.Errorf("SourceIssue = %+v, want nil for nil source", out.SourceIssue)
	}
	if out.TargetIssue == nil || out.TargetIssue.IID != 8 {
		t.Errorf("TargetIssue.IID = %v, want 8", out.TargetIssue)
	}
}

// TestToOutput_NilTargetIssue verifies ToOutput when nil target issue.
func TestToOutput_NilTargetIssue(t *testing.T) {
	link := &gl.IssueLink{
		ID:       2,
		LinkType: "is_blocked_by",
		SourceIssue: &gl.Issue{
			IID:       5,
			ProjectID: 10,
		},
	}
	out := toOutput(link, linkExtra{})

	if out.TargetIssue != nil {
		t.Errorf("TargetIssue = %+v, want nil for nil target", out.TargetIssue)
	}
	if out.SourceIssue == nil || out.SourceIssue.IID != 5 {
		t.Errorf("SourceIssue.IID = %v, want 5", out.SourceIssue)
	}
}

// TestToOutputBoth_Nil verifies ToOutputBoth when nil.
func TestToOutputBoth_Nil(t *testing.T) {
	link := &gl.IssueLink{
		ID:       3,
		LinkType: "relates_to",
	}
	out := toOutput(link, linkExtra{})

	if out.ID != 3 {
		t.Errorf("ID = %d, want 3", out.ID)
	}
	if out.SourceIssue != nil {
		t.Errorf("expected nil source issue object")
	}
	if out.TargetIssue != nil {
		t.Errorf("expected nil target issue object")
	}
}

// ---------------------------------------------------------------------------
// toRelationOutput converter
// ---------------------------------------------------------------------------.

// TestToRelationOutput_FullFields verifies ToRelationOutput when full fields.
func TestToRelationOutput_FullFields(t *testing.T) {
	r := &gl.IssueRelation{
		ID:          100,
		IID:         8,
		Title:       "Related issue",
		State:       "opened",
		ProjectID:   10,
		LinkType:    "relates_to",
		IssueLinkID: 1,
		WebURL:      "https://gitlab.example.com/group/project/-/issues/8",
	}
	out := toRelationOutput(r, relationExtra{})

	if out.ID != 100 {
		t.Errorf("ID = %d, want 100", out.ID)
	}
	if out.IID != 8 {
		t.Errorf("IID = %d, want 8", out.IID)
	}
	if out.Title != "Related issue" {
		t.Errorf("Title = %q, want %q", out.Title, "Related issue")
	}
	if out.State != "opened" {
		t.Errorf("State = %q, want %q", out.State, "opened")
	}
	if out.ProjectID != 10 {
		t.Errorf("ProjectID = %d, want 10", out.ProjectID)
	}
	if out.LinkType != "relates_to" {
		t.Errorf("LinkType = %q, want %q", out.LinkType, "relates_to")
	}
	if out.IssueLinkID != 1 {
		t.Errorf("IssueLinkID = %d, want 1", out.IssueLinkID)
	}
	if out.WebURL != "https://gitlab.example.com/group/project/-/issues/8" {
		t.Errorf("WebURL = %q", out.WebURL)
	}
}

// ---------------------------------------------------------------------------
// Handler API error paths
// ---------------------------------------------------------------------------.

// TestList_APIError verifies List when API error.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := List(context.Background(), client, ListInput{ProjectID: "42", IssueIID: 10})
	if err == nil {
		t.Fatal("expected error for API 500 response")
	}
	if !strings.Contains(err.Error(), "list issue links") {
		t.Errorf("error should contain context, got: %v", err)
	}
}

// TestGet_APIError verifies Get when API error.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", IssueIID: 10, IssueLinkID: 100})
	if err == nil {
		t.Fatal("expected error for API 500 response")
	}
	if !strings.Contains(err.Error(), "get issue link") {
		t.Errorf("error should contain context, got: %v", err)
	}
}

// TestCreate_APIError verifies Create when API error.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42", IssueIID: 10, TargetProjectID: "42", TargetIssueIID: "20",
	})
	if err == nil {
		t.Fatal("expected error for API 500 response")
	}
	if !strings.Contains(err.Error(), "create issue link") {
		t.Errorf("error should contain context, got: %v", err)
	}
}

// TestDelete_APIError verifies Delete when API error.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", IssueIID: 10, IssueLinkID: 100})
	if err == nil {
		t.Fatal("expected error for API 500 response")
	}
	if !strings.Contains(err.Error(), "delete issue link") {
		t.Errorf("error should contain context, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// MCP integration — RegisterTools
// ---------------------------------------------------------------------------.

const (
	// pathIssueLinks identifies the path issue links constant used by this package.
	pathIssueLinks = "/api/v4/projects/42/issues/10/links"
	// pathIssueLink99 identifies the path issue link 99 constant used by this package.
	pathIssueLink99 = "/api/v4/projects/42/issues/10/links/99"

	// issueLinkJSON identifies the issue link JSON constant used by this package.
	issueLinkJSON = `{
		"id":99,
		"source_issue":{"id":50,"iid":10,"project_id":42,"title":"Source","state":"opened","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"},
		"target_issue":{"id":80,"iid":20,"project_id":42,"title":"Target","state":"opened","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"},
		"link_type":"relates_to"
	}`

	// issueRelationJSON identifies the issue relation JSON constant used by this package.
	issueRelationJSON = `[{
		"id":100,"iid":8,"title":"Related issue","state":"opened",
		"project_id":42,"issue_link_id":99,"link_type":"relates_to",
		"web_url":"https://gitlab.example.com/group/project/-/issues/8"
	}]`
)

// ---------------------------------------------------------------------------
// FormatListMarkdown with special characters
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_SpecialChars verifies FormatListMarkdown when special chars.
func TestFormatListMarkdown_SpecialChars(t *testing.T) {
	out := ListOutput{
		Relations: []RelationOutput{
			{ID: 1, IID: 2, Title: "Title with | pipe", State: "opened", LinkType: "relates_to", IssueLinkID: 1},
		},
	}
	md := FormatListMarkdown(out)
	if strings.Contains(md, "| pipe |") {
		t.Error("pipe character in title should be escaped in table cell")
	}
}

// TestList_EmbeddedUsers_ArePublishedWhole pins that the author and assignees
// of a related issue, and the authors of one link's source and target
// issues, which GitLab renders with UserBasic, carry the public_email and
// locked client-go's IssueAuthor and IssueAssignee do not model.
func TestList_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/42/issues/1/links":
			testutil.RespondJSON(w, http.StatusOK, `[{"id":2,"iid":2,"project_id":42,"issue_link_id":5,"link_type":"relates_to",`+
				`"author":`+testutil.EmbeddedUserJSON+`,"assignees":[`+testutil.EmbeddedUserJSON+`]}]`)
		case "/api/v4/projects/42/issues/1/links/5":
			testutil.RespondJSON(w, http.StatusOK, `{"id":5,"link_type":"relates_to",`+
				`"source_issue":{"id":50,"iid":1,"project_id":42,"author":`+testutil.EmbeddedUserJSON+`},`+
				`"target_issue":{"id":51,"iid":2,"project_id":42,"author":`+testutil.EmbeddedUserJSON+`}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "list", Users: 2, Call: func() (any, error) { return List(t.Context(), client, ListInput{ProjectID: "42", IssueIID: 1}) }},
		{Name: "get", Users: 2, Call: func() (any, error) {
			return Get(t.Context(), client, GetInput{ProjectID: "42", IssueIID: 1, IssueLinkID: 5})
		}},
	})
}
