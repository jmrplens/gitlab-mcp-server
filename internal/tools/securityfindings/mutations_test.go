// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// mutations_test.go covers how every write of the package reads what GitLab
// answered it: a refusal, a document an older GitLab does not take, a failure,
// and a write answered without its object.
package securityfindings

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// writeCase is one write of the package, for what every one of them shares.
type writeCase struct {
	op operation
	// call makes the write with every required input.
	call func(ctx context.Context, client *gitlabclient.Client) error
	// null is the payload GitLab answers when it ran the write and gives no
	// object back.
	null string
	// object is what the write is told to have answered without.
	object string
	// older is the release its refusal by an older GitLab names, empty for a
	// mutation every supported release has.
	older string
	// refusal is a fragment of what a missing permission is answered with.
	refusal string
	// notDone is a fragment of what a refusal in the payload is answered with
	// beside GitLab's reasons, empty when those are all there is to say.
	notDone string
}

// writes are the writes of the package.
func writes() []writeCase {
	ptr := StateChangeInput{ProjectPath: testProjectPath, UUID: testUUID}
	const null, object, maintainer = `{"securityFinding":null,"errors":[]}`, "finding", "needs the Maintainer or the Security Manager role"
	const developer = "needs the Developer or the Security Manager role"
	inProject := CreateIssueInput{ProjectID: "42", UUID: testUUID}
	return []writeCase{
		{confirmOperation, func(ctx context.Context, c *gitlabclient.Client) error { _, err := Confirm(ctx, c, ptr); return err }, null, object, "19.6", maintainer, ""},
		{resolveOperation, func(ctx context.Context, c *gitlabclient.Client) error { _, err := Resolve(ctx, c, ptr); return err }, null, object, "19.6", maintainer, ""},
		{revertOperation, func(ctx context.Context, c *gitlabclient.Client) error { _, err := Revert(ctx, c, ptr); return err }, null, object, "19.7", maintainer, ""},
		{dismissOperation, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Dismiss(ctx, c, DismissInput{ProjectPath: testProjectPath, UUID: testUUID})
			return err
		}, null, object, "19.7", maintainer, ""},
		{severityOperation, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SeverityOverride(ctx, c, SeverityOverrideInput{ProjectPath: testProjectPath, UUID: testUUID, Severity: "LOW"})
			return err
		}, null, object, "19.7", maintainer, ""},
		{createIssueOperation, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateIssue(ctx, c, inProject)
			return err
		}, `{"issue":null,"errors":[]}`, "issue", "", developer, "issues enabled"},
		{createMergeRequestOperation, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateMergeRequest(ctx, c, CreateMergeRequestInput{ProjectPath: testProjectPath, UUID: testUUID})
			return err
		}, `{"mergeRequest":null,"errors":[]}`, "merge request", "19.7", maintainer, "answers as remediations"},
		{createExternalIssueOperation, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateExternalIssue(ctx, c, inProject)
			return err
		}, `{"externalIssueLink":null,"errors":[]}`, "external issue link", "", developer, "Jira integration"},
		{refreshTokenStatusOperation, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := RefreshTokenStatus(ctx, c, RefreshTokenStatusInput{ProjectPath: testProjectPath, UUID: testUUID})
			return err
		}, `{"findingTokenStatus":null,"errors":[]}`, "token status", "19.7", "validity checks turned on", "only a finding of secret detection"},
		{setDueDatesOperation, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SetDueDates(ctx, c, SetDueDatesInput{ProjectPath: testProjectPath, Updates: []DueDateUpdate{{FindingUUID: testUUID, ClearDueDate: true}}})
			return err
		}, `{"assigned":null,"removed":null,"skipped":null,"errors":[]}`, "counts", "18.11", "On 18.11 it also needs the vulnerability_finding_set_due_dates_api feature flag", ""},
	}
}

// refusedAnswer is one way GitLab refuses a write, with what the write's error
// says of it and, when set, what it does not.
type refusedAnswer struct {
	name, body string
	status     int
	want       []string
	without    string
}

// refusals are the ways GitLab refuses write.
func (write writeCase) refusals() []refusedAnswer {
	reasons := []string{"first reason; second reason"}
	beyondReasons := "Suggestion"
	if write.notDone != "" {
		reasons, beyondReasons = append(reasons, "Suggestion: ", write.notDone), ""
	}
	body := `{"errors":["first reason","second reason"]}`
	if write.op.name == setDueDatesOperation.name {
		// Its reasons are of one finding each, and beside the counts.
		body, reasons = write.null, []string{"without the counts"}
	}
	answers := []refusedAnswer{
		{"the caller", `{"data":{"` + write.op.field + `":null},"errors":[` + unavailable + `]}`, http.StatusOK, []string{"Suggestion: ", write.refusal}, ""},
		{"the arguments", `{"data":{"` + write.op.field + `":` + body + `}}`, http.StatusOK, reasons, beyondReasons},
		{"for a reason of its own", `{"data":{"` + write.op.field + `":null},"errors":[{"message":"boom"}]}`, http.StatusOK, []string{"GraphQL errors: boom"}, "Suggestion"},
		{"with nothing said", `{"data":{"` + write.op.field + `":null}}`, http.StatusOK, []string{"GitLab answered with no " + write.op.field + " payload and no error, so whether anything changed is unknown"}, ""},
		{"by the endpoint", `{"message":"403 Forbidden"}`, http.StatusForbidden, []string{"403"}, "hide_vulnerability_severity_override"},
	}
	for _, code := range []string{undefinedFieldCode, argumentNotAcceptedCode} {
		answers = append(answers, refusedAnswer{
			"as too new, " + code, `{"errors":[{"message":"not here","extensions":{"code":"` + code + `"}}]}`, http.StatusOK, []string{"not here", write.older}, "",
		})
	}
	return answers
}

// TestWrites_Refused_SayWhatToLookAt runs every write against each way GitLab
// refuses one and holds its error to naming what was refused and why.
func TestWrites_Refused_SayWhatToLookAt(t *testing.T) {
	for _, write := range writes() {
		for _, tc := range write.refusals() {
			t.Run(write.op.name+" "+tc.name, func(t *testing.T) {
				var sent sentGraphQL
				err := write.call(t.Context(), testutil.NewTestClient(t, sent.answering(t, tc.status, tc.body)))
				if err == nil || !strings.HasPrefix(err.Error(), write.op.name) {
					t.Fatalf("error = %v, want one of %s", err, write.op.name)
				}
				for _, want := range tc.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error = %v, want it to name %q", err, want)
					}
				}
				if tc.without != "" && strings.Contains(err.Error(), tc.without) {
					t.Errorf("error = %v, want nothing about %q", err, tc.without)
				}
			})
		}
	}
}

// TestWrites_AnsweredWithoutTheirObject_AreNotReportedAsDone verifies a write
// GitLab ran and gave no object back for: a fine-grained session is told it
// probably committed, and any other one is told how to see, with what GitLab
// said when it said anything.
func TestWrites_AnsweredWithoutTheirObject_AreNotReportedAsDone(t *testing.T) {
	for _, write := range writes() {
		t.Run(write.op.name, func(t *testing.T) {
			answer := `{"data":{"` + write.op.field + `":` + write.null + `}`
			var sent sentGraphQL
			fine := testutil.NewTestClient(t, sent.answering(t, http.StatusOK, answer+`}`))
			fine.SetAuthority(finegrained.Unevaluated(&finegrained.Table{Version: "19.7.0-ee"}, finegrained.FallbackNone, ""))
			err := write.call(t.Context(), fine)
			if !errors.Is(err, finegrained.ErrUnconfirmedWrite) || !strings.HasPrefix(err.Error(), write.op.name+": GitLab answered without the "+write.object+" this write returns.") {
				t.Errorf("fine-grained error = %v, want an unconfirmed write of the %s", err, write.object)
			}
			for _, said := range []struct{ name, errors, want string }{
				{"nothing", ``, "GitLab answered without the " + write.object + " and gave no error. The write may have taken effect: "},
				{"why", `,"errors":[{"message":"boom"}]`, "GraphQL errors: boom. The write may have taken effect: "},
			} {
				t.Run(said.name, func(t *testing.T) {
					var classicSent sentGraphQL
					classic := testutil.NewTestClient(t, classicSent.answering(t, http.StatusOK, answer+said.errors+`}`))
					classicErr := write.call(t.Context(), classic)
					if classicErr == nil || !strings.Contains(classicErr.Error(), said.want) || !strings.HasSuffix(classicErr.Error(), "before repeating it") {
						t.Errorf("with %s said, error = %v, want %q and how to check", said.name, classicErr, said.want)
					}
				})
			}
		})
	}
}

// TestWrites_EveryOne_CarriesTheCallersContext verifies that an abandoned call
// ends its request.
func TestWrites_EveryOne_CarriesTheCallersContext(t *testing.T) {
	for _, write := range writes() {
		t.Run(write.op.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"data":{"`+write.op.field+`":`+write.null+`}}`)
			})
			if err := write.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want the caller's cancellation", err)
			}
		})
	}
}
