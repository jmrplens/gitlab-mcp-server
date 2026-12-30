// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// request_test.go holds the stand-in GitLab the package's tests answer from,
// and what every action does with the answers GitLab gives instead of the one
// asked for: a transport failure, a refusal, a payload with errors, a write
// answered without its object, and nothing at all.
package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// reply is one answer of the stand-in: the field its request must select and
// the body it gets. A status of zero is 200.
type reply struct {
	field  string
	body   string
	status int
}

// sent is one request the stand-in got.
type sent struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

// serve answers each request with the next reply, in order, and returns the
// requests it got. A request beyond the replies, one that does not select its
// reply's field, and a reply nobody asked for each fail the test.
func serve(t *testing.T, replies ...reply) (*gitlabclient.Client, *[]sent) {
	t.Helper()
	got := &[]sent{}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request sent
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request %d: %v", len(*got)+1, err)
		}
		*got = append(*got, request)
		if len(*got) > len(replies) {
			t.Errorf("request %d is one more than expected: %s", len(*got), request.Query)
			testutil.RespondJSON(w, http.StatusOK, `{"data":null}`)
			return
		}
		answer := replies[len(*got)-1]
		if !strings.Contains(request.Query, answer.field) {
			t.Errorf("request %d does not select %s: %s", len(*got), answer.field, request.Query)
		}
		status := answer.status
		if status == 0 {
			status = http.StatusOK
		}
		testutil.RespondJSON(w, status, answer.body)
	}))
	t.Cleanup(func() {
		if len(*got) < len(replies) {
			t.Errorf("GitLab got %d requests, want %d", len(*got), len(replies))
		}
	})
	return client, got
}

// confirmed switches the confirmation prompts off, for a test whose subject is
// the write.
func confirmed(t *testing.T) {
	t.Helper()
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
}

// unconfirmed switches them on, whatever the environment of the run says.
func unconfirmed(t *testing.T) {
	t.Helper()
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
}

// wantInput fails unless a request's input is want.
func wantInput(t *testing.T, request sent, want map[string]any) {
	t.Helper()
	if got := request.Variables["input"]; !reflect.DeepEqual(got, want) {
		t.Errorf("input = %#v, want %#v", got, want)
	}
}

// wantError fails unless err holds every one of parts.
func wantError(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want one holding %q", parts)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to hold %q", err, part)
		}
	}
}

// call is an action with its input, for the tests whose subject is the error.
type call func(context.Context, *gitlabclient.Client) error

// with binds a handler to its input.
func with[I, O any](handler func(context.Context, *gitlabclient.Client, I) (O, error), input I) call {
	return func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := handler(ctx, client, input)
		return err
	}
}

// refusal is a call an action refuses before it asks GitLab anything, and
// what its error names.
type refusal struct {
	name string
	call call
	want string
}

// wantRefusals runs each call against a GitLab that expects no request.
func wantRefusals(t *testing.T, refusals []refusal) {
	t.Helper()
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := serve(t)
			wantError(t, tt.call(t.Context(), client), tt.want)
		})
	}
}

// domainCall is one action with arguments it accepts, for the tests that hold
// all of them to one answer.
type domainCall struct {
	name string
	// field is the field the action's first request selects.
	field string
	op    string
	call  call
}

// domainReads are the reads of the package.
func domainReads() []domainCall {
	return []domainCall{
		{"framework_list", "complianceFrameworks(", opFrameworkList, with(ListFrameworks, ListFrameworksInput{NamespacePath: "my-group"})},
		{"framework_list_project", "complianceFrameworks(", opFrameworkListProject, with(ListProjectFrameworks, ListProjectFrameworksInput{ProjectPath: "my-group/app"})},
		{"framework_get", "complianceFrameworks(", opFrameworkGet, with(GetFramework, GetFrameworkInput{NamespacePath: "my-group", FrameworkID: 7})},
		{"framework_template_list", "complianceFrameworkTemplates", opTemplateList, with(ListTemplates, ListTemplatesInput{})},
		{"framework_template_list of one", "complianceFrameworkTemplates", opTemplateList, with(ListTemplates, ListTemplatesInput{TemplateID: "soc2"})},
		{"control_library_list", "complianceRequirementControls", opControlLibrary, with(ListControlLibrary, ControlLibraryInput{})},
		{"violation_list", "projectComplianceViolations(", opViolationList, with(ListViolations, ListViolationsInput{GroupPath: "my-group"})},
		{"violation_get", "projectComplianceViolation(", opViolationGet, with(GetViolation, GetViolationInput{ViolationID: 31})},
		{"compliance_status_list", "projectComplianceRequirementsStatus(", opStatusList, with(ListStatuses, ListStatusesInput{GroupPath: "my-group"})},
		{"compliance_status_list_project", "complianceRequirementStatuses(", opStatusListProject, with(ListProjectStatuses, ListProjectStatusesInput{ProjectPath: "my-group/app"})},
		{"control_status_list_project", "complianceControlStatus(", opControlStatusList, with(ListControlStatuses, ListControlStatusesInput{ProjectPath: "my-group/app"})},
		{"framework_coverage_get", "complianceFrameworkCoverageSummary", opCoverageGet, with(GetCoverage, GetCoverageInput{GroupPath: "my-group"})},
	}
}

// domainWrites are the writes of the package that return an object.
func domainWrites() []domainCall {
	return []domainCall{
		{"framework_create", "createComplianceFramework(", opFrameworkCreate, with(CreateFramework, CreateFrameworkInput{NamespacePath: "my-group", Name: "SOC", Description: "d", Color: "#112233"})},
		{"framework_update", "updateComplianceFramework(", opFrameworkUpdate, with(UpdateFramework, UpdateFrameworkInput{FrameworkID: 7, Name: new("SOC")})},
		{"project_framework_set", "projectUpdateComplianceFrameworks(", opProjectFrameworkSet, with(SetProjectFrameworks, SetProjectFrameworksInput{ProjectID: 42, FrameworkIDs: []int64{7}})},
		{"framework_create_from_template", "createComplianceFrameworkFromTemplate(", opCreateFromTemplate, with(CreateFrameworkFromTemplate, CreateFromTemplateInput{NamespacePath: "my-group", TemplateID: "soc2"})},
		{"requirement_create", "createComplianceRequirement(", opRequirementCreate, with(CreateRequirement, CreateRequirementInput{FrameworkID: 7, Name: "Scanning", Description: "d"})},
		{"requirement_update", "updateComplianceRequirement(", opRequirementUpdate, with(UpdateRequirement, UpdateRequirementInput{RequirementID: 11, Name: new("Scanning")})},
		{"control_create", "createComplianceRequirementsControl(", opControlCreate, with(CreateControl, CreateControlInput{RequirementID: 11, Name: "has_forks"})},
		{"control_update", "updateComplianceRequirementsControl(", opControlUpdate, with(UpdateControl, UpdateControlInput{ControlID: 22, Name: "has_forks"})},
		{"violation_update", "updateProjectComplianceViolation(", opViolationUpdate, with(UpdateViolation, UpdateViolationInput{ViolationID: 31, Status: "RESOLVED"})},
		{"violation_issue_link_create", "linkProjectComplianceViolationIssue(", opIssueLink, with(LinkViolationIssue, ViolationIssueInput{ViolationID: 31, ProjectPath: "my-group/app", IssueIID: 5})},
		{"violation_issue_link_delete", "unlinkProjectComplianceViolationIssue(", opIssueUnlink, with(UnlinkViolationIssue, ViolationIssueInput{ViolationID: 31, ProjectPath: "my-group/app", IssueIID: 5})},
	}
}

// domainDeletes are the writes of the package that return no object.
func domainDeletes() []domainCall {
	return []domainCall{
		{"framework_delete", "destroyComplianceFramework(", opFrameworkDelete, with(DeleteFramework, DeleteFrameworkInput{FrameworkID: 7})},
		{"requirement_delete", "destroyComplianceRequirement(", opRequirementDelete, with(DeleteRequirement, DeleteRequirementInput{RequirementID: 11})},
		{"control_delete", "destroyComplianceRequirementsControl(", opControlDelete, with(DeleteControl, DeleteControlInput{ControlID: 22})},
	}
}

// domainCalls are all of them.
func domainCalls() []domainCall {
	return append(append(domainReads(), domainWrites()...), domainDeletes()...)
}

// fineGrained marks a client as one holding a fine-grained token.
func fineGrained(client *gitlabclient.Client) *gitlabclient.Client {
	client.SetAuthority(finegrained.Unevaluated(&finegrained.Table{Version: "19.7.0-ee"}, finegrained.FallbackNone, ""))
	return client
}

// denied is the top-level error GitLab answers a caller without the role.
const denied = `"errors":[{"message":"you don't have permission to perform this action"}]`

// TestEveryAction_TransportFailure_IsTheError verifies that an answer GitLab
// refused with an HTTP status is an error naming the action, on every action.
func TestEveryAction_TransportFailure_IsTheError(t *testing.T) {
	confirmed(t)
	for _, action := range domainCalls() {
		t.Run(action.name, func(t *testing.T) {
			client, _ := serve(t, reply{action.field, `{"message":"403 Forbidden"}`, http.StatusForbidden})
			wantError(t, action.call(t.Context(), client), action.op, "403")
		})
	}
}

// TestEveryAction_Refused_CarriesGitLabsWords verifies that a refusal GitLab
// answers with HTTP 200, no data and its reason beside it, is that reason on
// every action, and never an empty answer nor a write that ran.
func TestEveryAction_Refused_CarriesGitLabsWords(t *testing.T) {
	confirmed(t)
	for _, action := range domainCalls() {
		t.Run(action.name, func(t *testing.T) {
			client, _ := serve(t, reply{field: action.field, body: `{"data":{},` + denied + `}`})
			err := action.call(t.Context(), fineGrained(client))
			wantError(t, err, action.op, "you don't have permission to perform this action", "Suggestion")
			if errors.Is(err, finegrained.ErrUnconfirmedWrite) {
				t.Errorf("error = %v, want a refusal rather than a write that ran", err)
			}
		})
	}
}

// TestEveryRead_AnsweredNothing_IsNotFound verifies that a read GitLab
// answered null with no error is not found, never an empty page.
func TestEveryRead_AnsweredNothing_IsNotFound(t *testing.T) {
	for _, action := range domainReads() {
		t.Run(action.name, func(t *testing.T) {
			client, _ := serve(t, reply{field: action.field, body: `{"data":{}}`})
			wantError(t, action.call(t.Context(), client), action.op, "404 Not Found", "Suggestion")
		})
	}
}

// TestEveryWrite_PayloadErrors_AreTheError verifies that what GitLab puts in
// the errors of a mutation's payload is the error of the call, with what the
// caller can check beside it.
func TestEveryWrite_PayloadErrors_AreTheError(t *testing.T) {
	confirmed(t)
	for _, action := range append(domainWrites(), domainDeletes()...) {
		t.Run(action.name, func(t *testing.T) {
			client, _ := serve(t, reply{field: action.field, body: `{"data":{"payload":{"errors":["Name has already been taken"]}}}`})
			wantError(t, action.call(t.Context(), client), action.op, "Name has already been taken", "Suggestion")
		})
	}
}

// TestEveryWrite_NoPayloadAndNoError_IsUnknown verifies that a mutation
// answered with neither a payload nor a reason says that nobody knows whether
// it ran.
func TestEveryWrite_NoPayloadAndNoError_IsUnknown(t *testing.T) {
	confirmed(t)
	for _, action := range append(domainWrites(), domainDeletes()...) {
		t.Run(action.name, func(t *testing.T) {
			client, _ := serve(t, reply{field: action.field, body: `{"data":{"payload":null}}`})
			wantError(t, action.call(t.Context(), client), action.op, "whether it ran is unknown")
		})
	}
}

// TestEveryWrite_AnsweredWithoutItsObject_IsUnconfirmed verifies the answer to
// a write GitLab ran and answered without the object: a fine-grained session is
// told it was probably committed, since GitLab checks the object against the
// token only after the write, and a classic one that the object is missing,
// in GitLab's words when it gave any.
func TestEveryWrite_AnsweredWithoutItsObject_IsUnconfirmed(t *testing.T) {
	confirmed(t)
	const silent = `{"data":{"payload":{"object":null,"errors":[]}}}`
	for _, action := range domainWrites() {
		t.Run(action.name+" fine-grained", func(t *testing.T) {
			client, _ := serve(t, reply{field: action.field, body: silent})
			if err := action.call(t.Context(), fineGrained(client)); !errors.Is(err, finegrained.ErrUnconfirmedWrite) {
				t.Errorf("error = %v, want an unconfirmed write", err)
			}
		})
		t.Run(action.name+" classic", func(t *testing.T) {
			client, _ := serve(t, reply{field: action.field, body: silent})
			err := action.call(t.Context(), client)
			wantError(t, err, action.op, "GitLab answered the write without the")
			if errors.Is(err, finegrained.ErrUnconfirmedWrite) {
				t.Errorf("error = %v, want a classic session's own error", err)
			}
		})
		t.Run(action.name+" classic with a reason", func(t *testing.T) {
			client, _ := serve(t, reply{field: action.field, body: `{"data":{"payload":{"object":null,"errors":[]}},` + denied + `}`})
			wantError(t, action.call(t.Context(), client), action.op, "you don't have permission")
		})
	}
}

// TestEveryAction_AbandonedCall_EndsWithTheContext verifies that the first
// request of every action carries the caller's context.
func TestEveryAction_AbandonedCall_EndsWithTheContext(t *testing.T) {
	confirmed(t)
	for _, action := range domainCalls() {
		t.Run(action.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"data":{}}`)
			})
			if err := action.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestRead_NewerField_IsAskedForAndGivenUp verifies the fields a supported
// release may lack: they are asked for first, GitLab's answer that it has no
// such field is followed by the same document without it, and any other
// refusal is not.
func TestRead_NewerField_IsAskedForAndGivenUp(t *testing.T) {
	const document = `query($fullPath: ID!, $withOld: Boolean) { namespace(fullPath: $fullPath) { id name @include(if: $withOld) } }`
	type data struct {
		Namespace *struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"namespace"`
	}
	undefined := undefined("name")
	flag := []string{"withOld"}
	tests := []struct {
		name    string
		newer   []string
		replies []reply
		wantID  string
		wantErr string
	}{
		{"served", flag, []reply{{field: "name", body: `{"data":{"namespace":{"id":"1","name":"n"}}}`}}, "1", ""},
		{"not served", flag, []reply{{field: "name", body: undefined}, {field: "id", body: `{"data":{"namespace":{"id":"2"}}}`}}, "2", ""},
		{"not served twice", flag, []reply{{field: "name", body: undefined}, {field: "id", body: undefined}}, "", "doesn't exist on type"},
		{"not served and nothing to leave out", nil, []reply{{field: "id", body: undefined}}, "", "doesn't exist on type"},
		{"refused", flag, []reply{{field: "name", body: `{` + denied + `}`}}, "", "permission"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, got := serve(t, tt.replies...)
			answered, said, err := read[data](t.Context(), client, "op", document, map[string]any{"fullPath": "g"}, tt.newer...)
			if err != nil {
				t.Fatalf("read() error = %v", err)
			}
			if tt.wantErr != "" {
				wantError(t, toolutil.GraphQLTopLevelError("op", said), tt.wantErr)
			} else if len(said) != 0 || answered.Namespace.ID != tt.wantID {
				t.Errorf("read() = %+v, %v, want namespace %s", answered.Namespace, said, tt.wantID)
			}
			if len(*got) == 2 && strings.Contains((*got)[1].Query, "name @") {
				t.Errorf("the second document still selects the field: %s", (*got)[1].Query)
			}
		})
	}
}

// TestReadServed_FlagsOfSeveralReleases_AreGivenUpNewestFirst verifies that a
// release that has one newer field and not another keeps the one it has, and
// that the caller is told which ones were asked in the end.
func TestReadServed_FlagsOfSeveralReleases_AreGivenUpNewestFirst(t *testing.T) {
	const document = `query($withOld: Boolean, $withNew: Boolean) { namespace(fullPath: "g") { id path @include(if: $withOld) visibility @include(if: $withNew) } }`
	const answered = `{"data":{"namespace":{"id":"1"}}}`
	flags := []string{"withOld", "withNew"}
	tests := []struct {
		name    string
		replies []reply
		want    []string
	}{
		{"both served", []reply{{field: "visibility", body: answered}}, flags},
		{"the older one served", []reply{{field: "visibility", body: undefined("visibility")}, {field: "path", body: answered}}, flags[:1]},
		{"neither served", []reply{{field: "visibility", body: undefined("visibility")}, {field: "path", body: undefined("path")}, {field: "id", body: answered}}, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, got := serve(t, tt.replies...)
			data, said, served, err := readServed[map[string]any](t.Context(), client, "op", document, map[string]any{}, flags)
			if err != nil || len(said) != 0 || data["namespace"] == nil {
				t.Fatalf("readServed() = %v, %v, %v, want the answer", data, said, err)
			}
			if !slices.Equal(served, tt.want) {
				t.Errorf("served = %v, want %v", served, tt.want)
			}
			if last := (*got)[len(*got)-1].Query; strings.Contains(last, "path") != slices.Contains(tt.want, "withOld") {
				t.Errorf("the last document does not select what is served: %s", last)
			}
		})
	}
}

// TestGIDNumber_ReadsTheNumber verifies the number of a global ID, and zero for
// text that is none.
func TestGIDNumber_ReadsTheNumber(t *testing.T) {
	for gid, want := range map[string]int64{"gid://gitlab/ComplianceManagement::Framework/7": 7, "soc2": 0, "": 0} {
		t.Run(gid, func(t *testing.T) {
			if got := gidNumber(gid); got != want {
				t.Errorf("gidNumber(%q) = %d, want %d", gid, got, want)
			}
		})
	}
}
