// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// state_changes_test.go covers the changes to one finding: what each sends,
// what it refuses before sending anything, and the finding it answers with.
package securityfindings

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/graphqlschema"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// stateChange is one of the four changes that take a comment.
type stateChange struct {
	op   operation
	call func(ctx context.Context, client *gitlabclient.Client, projectPath, uuid string, comment *string) (StateChangeOutput, error)
}

// stateChanges are the four.
func stateChanges() []stateChange {
	commented := func(change func(context.Context, *gitlabclient.Client, StateChangeInput) (StateChangeOutput, error)) func(context.Context, *gitlabclient.Client, string, string, *string) (StateChangeOutput, error) {
		return func(ctx context.Context, client *gitlabclient.Client, projectPath, uuid string, comment *string) (StateChangeOutput, error) {
			return change(ctx, client, StateChangeInput{ProjectPath: projectPath, UUID: uuid, Comment: comment})
		}
	}
	return []stateChange{
		{confirmOperation, commented(Confirm)},
		{resolveOperation, commented(Resolve)},
		{revertOperation, commented(Revert)},
		{dismissOperation, func(ctx context.Context, client *gitlabclient.Client, projectPath, uuid string, comment *string) (StateChangeOutput, error) {
			return Dismiss(ctx, client, DismissInput{ProjectPath: projectPath, UUID: uuid, Comment: comment})
		}},
	}
}

// TestStateChanges_Comment_ReachesGitLabAsGiven verifies the three things a
// comment is: one left out is not sent, an empty one is, and one of the
// longest length GitLab takes passes while a longer one is refused before any
// request. The length is counted in characters, which a comment of two-byte
// ones tells from bytes.
func TestStateChanges_Comment_ReachesGitLabAsGiven(t *testing.T) {
	empty, longest, tooLong := "", strings.Repeat("ñ", 50_000), strings.Repeat("ñ", 50_001)
	for _, change := range stateChanges() {
		for _, tc := range []struct {
			name    string
			comment *string
			want    map[string]any
		}{
			{"left out", nil, map[string]any{"projectPath": testProjectPath, "uuid": testUUID}},
			{"empty", &empty, map[string]any{"projectPath": testProjectPath, "uuid": testUUID, "comment": ""}},
			{"as long as GitLab takes", &longest, map[string]any{"projectPath": testProjectPath, "uuid": testUUID, "comment": longest}},
			{"longer", &tooLong, nil},
		} {
			t.Run(change.op.name+" "+tc.name, func(t *testing.T) {
				var sent sentGraphQL
				client := testutil.NewTestClient(t, sent.answering(t, http.StatusOK, `{"data":{"`+change.op.field+`":{"securityFinding":`+sampleFindingNode+`,"errors":[]}}}`))
				out, err := change.call(t.Context(), client, testProjectPath, testUUID, tc.comment)
				if tc.want == nil {
					if err == nil || err.Error() != change.op.name+": comment is 50001 characters long, and GitLab takes at most 50000" || len(sent.requests) != 0 {
						t.Errorf("error = %v after %d requests, want the comment refused before any", err, len(sent.requests))
					}
					return
				}
				if err != nil {
					t.Fatalf("error = %v", err)
				}
				if got := sent.one(t); !reflect.DeepEqual(got.Variables, tc.want) || !strings.Contains(got.Query, change.op.field+"(") {
					t.Errorf("sent %v to %q, want %v to %s", got.Variables, got.Query, tc.want, change.op.field)
				}
				assertSampleSecurityFinding(t, out.Finding)
			})
		}
	}
}

// TestChanges_MissingInput_IsRefusedBeforeAnyRequest verifies the parameters
// each change cannot do without, and the values it does not know.
func TestChanges_MissingInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	type refusal struct {
		name, want string
		call       func(client *gitlabclient.Client) error
	}
	var cases []refusal
	for _, change := range stateChanges() {
		cases = append(cases,
			refusal{change.op.name + " no project", change.op.name + ": project_path is required", func(c *gitlabclient.Client) error {
				_, err := change.call(t.Context(), c, "", testUUID, nil)
				return err
			}},
			refusal{change.op.name + " no uuid", change.op.name + ": uuid is required", func(c *gitlabclient.Client) error {
				_, err := change.call(t.Context(), c, testProjectPath, "", nil)
				return err
			}})
	}
	severity := func(input SeverityOverrideInput) func(*gitlabclient.Client) error {
		return func(c *gitlabclient.Client) error {
			_, err := SeverityOverride(t.Context(), c, input)
			return err
		}
	}
	reason := func(value string) func(*gitlabclient.Client) error {
		return func(c *gitlabclient.Client) error {
			_, err := Dismiss(t.Context(), c, DismissInput{ProjectPath: testProjectPath, UUID: testUUID, DismissalReason: &value})
			return err
		}
	}
	cases = append(cases,
		refusal{"severity no project", "security_finding_detected_severity_replace: project_path is required", severity(SeverityOverrideInput{UUID: testUUID, Severity: "LOW"})},
		refusal{"severity none", "security_finding_detected_severity_replace: severity is required", severity(SeverityOverrideInput{ProjectPath: testProjectPath, UUID: testUUID})},
		refusal{"severity unknown", `security_finding_detected_severity_replace: invalid severity "low"`, severity(SeverityOverrideInput{ProjectPath: testProjectPath, UUID: testUUID, Severity: "low"})},
		refusal{"reason unknown", `security_finding_state_dismiss: invalid dismissal_reason "WONT_FIX"`, reason("WONT_FIX")},
		refusal{"reason empty", `security_finding_state_dismiss: invalid dismissal_reason ""`, reason("")},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sent sentGraphQL
			err := tc.call(testutil.NewTestClient(t, sent.answering(t, http.StatusOK, `{}`)))
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
			if len(sent.requests) != 0 {
				t.Errorf("%d requests were sent, want none", len(sent.requests))
			}
		})
	}
}

// TestDismiss_ReasonAndSeverityOverride_SendTheirEnum verifies the one argument
// each of the two changes adds.
func TestDismiss_ReasonAndSeverityOverride_SendTheirEnum(t *testing.T) {
	var sent sentGraphQL
	comment, reason := "why", "USED_IN_TESTS"
	client := testutil.NewTestClient(t, sent.answering(t, http.StatusOK, `{"data":{"securityFindingDismiss":{"securityFinding":`+sampleFindingNode+`,"errors":[]}}}`))
	if _, err := Dismiss(t.Context(), client, DismissInput{ProjectPath: testProjectPath, UUID: testUUID, Comment: &comment, DismissalReason: &reason}); err != nil {
		t.Fatalf("Dismiss() error = %v", err)
	}
	want := map[string]any{"projectPath": testProjectPath, "uuid": testUUID, "comment": "why", "dismissalReason": "USED_IN_TESTS"}
	if got := sent.one(t).Variables; !reflect.DeepEqual(got, want) {
		t.Errorf("dismiss sent %v, want %v", got, want)
	}

	sent = sentGraphQL{}
	client = testutil.NewTestClient(t, sent.answering(t, http.StatusOK, `{"data":{"securityFindingSeverityOverride":{"securityFinding":`+sampleFindingNode+`,"errors":[]}},"errors":[{"message":"evidence timed out"}]}`))
	out, err := SeverityOverride(t.Context(), client, SeverityOverrideInput{ProjectPath: testProjectPath, UUID: testUUID, Severity: "INFO"})
	if err != nil {
		t.Fatalf("SeverityOverride() error = %v", err)
	}
	want = map[string]any{"projectPath": testProjectPath, "uuid": testUUID, "severity": "INFO"}
	if got := sent.one(t).Variables; !reflect.DeepEqual(got, want) {
		t.Errorf("severity override sent %v, want %v", got, want)
	}
	if out.partial != "security_finding_detected_severity_replace GraphQL errors: evidence timed out" {
		t.Errorf("partial = %q, want what GitLab said beside the finding", out.partial)
	}
}

// TestSeverityOverride_ServerError_NamesItsTwoCauses verifies that a 500 of the
// severity override names the flag that hides it as the likely cause and the
// finding's report as another, and that the same answer to another change
// names neither.
func TestSeverityOverride_ServerError_NamesItsTwoCauses(t *testing.T) {
	for _, write := range writes() {
		t.Run(write.op.name, func(t *testing.T) {
			var sent sentGraphQL
			err := write.call(t.Context(), testutil.NewTestClient(t, sent.answering(t, http.StatusInternalServerError, `{"errors":[{"message":"Internal server error"}]}`)))
			if err == nil {
				t.Fatal("error = nil, want the failure")
			}
			for _, cause := range []struct{ name, text string }{
				{"the flag", "the likely cause is that an administrator has hidden severity overrides for the top-level group with the hide_vulnerability_severity_override feature flag"},
				{"the report", "another is that the security report the finding came from is no longer available"},
			} {
				t.Run(cause.name, func(t *testing.T) {
					if got, want := strings.Contains(err.Error(), cause.text), write.op.name == severityOperation.name; got != want {
						t.Errorf("naming it = %t, want %t: %v", got, want, err)
					}
				})
			}
		})
	}
}

// TestChangeEnums_HeldToThePinnedSchema holds the values the changes take, as
// the handlers check them and as the input schemas publish them, to the enums
// the pinned schema declares.
func TestChangeEnums_HeldToThePinnedSchema(t *testing.T) {
	schema, err := graphqlschema.Schema()
	if err != nil {
		t.Fatalf("graphqlschema.Schema() error: %v", err)
	}
	for _, tc := range []struct {
		action, field, enum string
		checked             []string
	}{
		{"state_dismiss", "dismissal_reason", "VulnerabilityDismissalReason", dismissalReasons},
		{"detected_severity_replace", "severity", "VulnerabilitySeverity", findingSeverities},
	} {
		t.Run(tc.field, func(t *testing.T) {
			want := sortedEnum(t, schema, tc.enum)
			checked := slices.Sorted(slices.Values(tc.checked))
			property := servedActionProperty(t, tc.action, tc.field)
			if !slices.Equal(checked, want) || !slices.Equal(enumStrings(property["enum"]), want) {
				t.Errorf("the handler takes %v and the schema publishes %v, want %v", checked, property["enum"], want)
			}
			for _, value := range want {
				if description, _ := property["description"].(string); !strings.Contains(description, value) {
					t.Errorf("the description %q does not name %s", description, value)
				}
			}
		})
	}
}
