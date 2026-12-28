// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// framework9 is a second framework as a project's list names it.
const framework9 = `{"id":"gid://gitlab/ComplianceManagement::Framework/9","name":"ISO"}`

// projectJSON is the answer of the write, with what the project carries after.
func projectJSON(frameworks string) string {
	return `{"data":{"payload":{"object":{"id":"gid://gitlab/Project/42","name":"App","fullPath":"my-group/app","webUrl":"https://gitlab.example.com/my-group/app","complianceFrameworks":` + frameworks + `},"errors":[]}}}`
}

// setReply is the reply of the write whose answer carries frameworks.
func setReply(frameworks string) reply {
	return reply{field: "projectUpdateComplianceFrameworks(", body: projectJSON(frameworks)}
}

// TestSetProjectFrameworks_SendsTheSetAndPublishesTheOneAfter verifies the
// input, the set the project carries after the write, and a warning for each
// difference between the two, which GitLab reports no error for.
func TestSetProjectFrameworks_SendsTheSetAndPublishesTheOneAfter(t *testing.T) {
	confirmed(t)
	soc, iso := FrameworkRef{ID: 7, Name: "SOC 2"}, FrameworkRef{ID: 9, Name: "ISO"}
	const gid7, gid9 = "gid://gitlab/ComplianceManagement::Framework/7", "gid://gitlab/ComplianceManagement::Framework/9"
	tests := []struct {
		name  string
		input SetProjectFrameworksInput
		after string
		ids   []any
		want  []FrameworkRef
		warns []string
	}{
		{"both", SetProjectFrameworksInput{FrameworkIDs: []int64{7, 9}}, `{"nodes":[` + framework7 + `,` + framework9 + `]}`, []any{gid7, gid9}, []FrameworkRef{soc, iso}, nil},
		{"cleared", SetProjectFrameworksInput{ClearFrameworks: true}, `{"nodes":[]}`, []any{}, []FrameworkRef{}, nil},
		{"one skipped", SetProjectFrameworksInput{FrameworkIDs: []int64{7, 9}}, `{"nodes":[` + framework7 + `]}`, []any{gid7, gid9}, []FrameworkRef{soc}, []string{"does not carry framework 9"}},
		{"one kept", SetProjectFrameworksInput{FrameworkIDs: []int64{9}}, `{"nodes":[` + framework7 + `,` + framework9 + `]}`, []any{gid9}, []FrameworkRef{soc, iso}, []string{"still carries framework 7"}},
		{"one hidden", SetProjectFrameworksInput{FrameworkIDs: []int64{7, 9}}, `{"nodes":[` + framework7 + `,null]}`, []any{gid7, gid9}, []FrameworkRef{soc}, []string{"the set after the write is unknown"}},
		{"all hidden", SetProjectFrameworksInput{FrameworkIDs: []int64{7}}, `null`, []any{gid7}, []FrameworkRef{}, []string{"the set after the write is unknown"}},
		{"the list null", SetProjectFrameworksInput{ClearFrameworks: true}, `{"nodes":null}`, []any{}, []FrameworkRef{}, []string{"the set after the write is unknown"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.input.ProjectID = 42
			client, got := serve(t, setReply(tt.after))
			out, err := SetProjectFrameworks(t.Context(), client, tt.input)
			if err != nil {
				t.Fatalf("SetProjectFrameworks() error = %v", err)
			}
			wantInput(t, (*got)[0], map[string]any{"projectId": "gid://gitlab/Project/42", "complianceFrameworkIds": tt.ids})
			wantProject := ProjectRef{ID: 42, Name: "App", FullPath: "my-group/app", WebURL: "https://gitlab.example.com/my-group/app"}
			if out.Project != wantProject || !reflect.DeepEqual(out.Frameworks, tt.want) {
				t.Errorf("out = %+v, want %+v carrying %+v", out, wantProject, tt.want)
			}
			wantWarnings(t, out.Warnings, tt.warns...)
		})
	}
}

// TestSetProjectFrameworks_SaidBesideTheProject_IsAWarning verifies that an
// error GitLab wrote beside the project it did answer is kept.
func TestSetProjectFrameworks_SaidBesideTheProject_IsAWarning(t *testing.T) {
	confirmed(t)
	client, _ := serve(t, reply{field: "projectUpdateComplianceFrameworks(", body: `{"data":{"payload":{"object":{"id":"gid://gitlab/Project/42","complianceFrameworks":{"nodes":[` + framework7 + `]}},"errors":[]}},"errors":[{"message":"a field failed"}]}`})
	out, err := SetProjectFrameworks(t.Context(), client, SetProjectFrameworksInput{ProjectID: 42, FrameworkIDs: []int64{7}})
	if err != nil {
		t.Fatalf("SetProjectFrameworks() error = %v", err)
	}
	wantWarnings(t, out.Warnings, "a field failed")
}

// TestSetProjectFrameworks_StoppedPartWay_NamesWhatTheProjectCarries verifies
// the refusal of a set: GitLab adds the frameworks one by one and stops at the
// first it cannot, so the error says that part of the set may be written and,
// when GitLab answers the project whole beside its errors, what it carries.
func TestSetProjectFrameworks_StoppedPartWay_NamesWhatTheProjectCarries(t *testing.T) {
	confirmed(t)
	const stopped = "Error while adding framework ISO. Errors: Project cannot have more than 20 frameworks"
	tests := []struct {
		name   string
		object string
		want   string
	}{
		{"one added", `{"id":"gid://gitlab/Project/42","complianceFrameworks":{"nodes":[` + framework7 + `]}}`, "The project carries these frameworks after this call: 7"},
		{"several carried", `{"id":"gid://gitlab/Project/42","complianceFrameworks":{"nodes":[` + framework7 + `,` + framework9 + `]}}`, "The project carries these frameworks after this call: 7, 9"},
		{"none added", `{"id":"gid://gitlab/Project/42","complianceFrameworks":{"nodes":[]}}`, "The project carries no framework after this call"},
		{"a framework hidden", `{"id":"gid://gitlab/Project/42","complianceFrameworks":{"nodes":[` + framework7 + `,null]}}`, ""},
		{"the list null", `{"id":"gid://gitlab/Project/42","complianceFrameworks":{"nodes":null}}`, ""},
		{"project hidden", `null`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := serve(t, reply{field: "projectUpdateComplianceFrameworks(", body: `{"data":{"payload":{"object":` + tt.object + `,"errors":["` + stopped + `"]}}}`})
			out, err := SetProjectFrameworks(t.Context(), client, SetProjectFrameworksInput{ProjectID: 42, FrameworkIDs: []int64{7, 9}})
			wantError(t, err, opProjectFrameworkSet, stopped, "part of the set may be written", "compliance.framework_list_project", tt.want)
			if tt.want == "" && strings.Contains(err.Error(), "after this call") {
				t.Errorf("error = %q, want it to name no framework GitLab did not answer whole", err)
			}
			if !reflect.DeepEqual(out, SetProjectFrameworksOutput{}) {
				t.Errorf("out = %+v beside the error, want none", out)
			}
		})
	}
}

// TestSetProjectFrameworks_AsksOnlyWhenSomethingIsLost verifies the guard: the
// project's frameworks are read first, a call that only adds asks nothing, one
// that removes any names them, and one whose read fails or is answered in part
// asks rather than assumes.
func TestSetProjectFrameworks_AsksOnlyWhenSomethingIsLost(t *testing.T) {
	unconfirmed(t)
	const unknown = "Replace the compliance frameworks of project `42`? The ones it carries could not be read"
	tests := []struct {
		name  string
		input SetProjectFrameworksInput
		read  reply
		asks  string
	}{
		{"adds one", SetProjectFrameworksInput{FrameworkIDs: []int64{7}}, reply{body: carriersJSON(carrier("42", ""))}, ""},
		{"keeps the one it has", SetProjectFrameworksInput{FrameworkIDs: []int64{7}}, reply{body: carriersJSON(carrier("42", framework7))}, ""},
		{"clears", SetProjectFrameworksInput{ClearFrameworks: true}, reply{body: carriersJSON(carrier("42", framework7+","+framework9))}, "Remove these compliance frameworks from project `42`: `SOC 2`, `ISO`?"},
		{"replaces", SetProjectFrameworksInput{FrameworkIDs: []int64{7}}, reply{body: carriersJSON(carrier("42", framework9))}, "Remove these compliance frameworks from project `42`: `ISO`?"},
		{"read refused", SetProjectFrameworksInput{FrameworkIDs: []int64{7}}, reply{body: `{}`, status: http.StatusForbidden}, unknown},
		{"project not answered", SetProjectFrameworksInput{FrameworkIDs: []int64{7}}, reply{body: carriersJSON("")}, unknown},
		{"a framework hidden", SetProjectFrameworksInput{FrameworkIDs: []int64{7}}, reply{body: carriersJSON(carrier("42", "null"))}, unknown},
		{"the list null", SetProjectFrameworksInput{FrameworkIDs: []int64{7}}, reply{body: carriersJSON(`{"id":"gid://gitlab/Project/42","complianceFrameworks":{"nodes":null}}`)}, unknown},
		{"the list missing", SetProjectFrameworksInput{ClearFrameworks: true}, reply{body: carriersJSON(`{"id":"gid://gitlab/Project/42","complianceFrameworks":{}}`)}, unknown},
		{"the projects null", SetProjectFrameworksInput{FrameworkIDs: []int64{7}}, reply{body: `{"data":{"projects":{"nodes":null}}}`}, unknown},
		{"an error beside the list", SetProjectFrameworksInput{FrameworkIDs: []int64{7}}, reply{body: `{"data":{"projects":{"nodes":[` + carrier("42", framework7) + `]}},"errors":[{"message":"a field failed"}]}`}, unknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.input.ProjectID = 42
			tt.read.field = "projects(ids"
			replies := []reply{tt.read}
			if tt.asks == "" {
				replies = append(replies, setReply(`{"nodes":[`+framework7+`]}`))
			}
			client, _ := serve(t, replies...)
			_, err := SetProjectFrameworks(t.Context(), client, tt.input)
			if tt.asks != "" {
				wantError(t, err, opProjectFrameworkSet+": "+tt.asks, "confirm=true")
				return
			}
			if err != nil {
				t.Errorf("SetProjectFrameworks() error = %v, want the write to go out unasked", err)
			}
		})
	}
}

// TestSetProjectFrameworks_GuardReadAbandoned_ReturnsTheContextError verifies
// that a call abandoned while the guard reads ends there, rather than asking a
// question nobody waits for.
func TestSetProjectFrameworks_GuardReadAbandoned_ReturnsTheContextError(t *testing.T) {
	unconfirmed(t)
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"data":{}}`)
	})
	_, err := SetProjectFrameworks(ctx, client, SetProjectFrameworksInput{ProjectID: 42, FrameworkIDs: []int64{7}})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

// TestSetProjectFrameworks_BadInput_IsRefusedBeforeAnyRequest verifies that a
// call naming no set, two of them, or one GitLab refuses whole sends nothing.
func TestSetProjectFrameworks_BadInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	eleven := []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	tests := []struct {
		name  string
		input SetProjectFrameworksInput
		want  string
	}{
		{"no project", SetProjectFrameworksInput{FrameworkIDs: []int64{7}}, "project_id"},
		{"no set", SetProjectFrameworksInput{ProjectID: 42}, "clear_frameworks=true"},
		{"an empty set", SetProjectFrameworksInput{ProjectID: 42, FrameworkIDs: []int64{}}, "clear_frameworks=true"},
		{"both", SetProjectFrameworksInput{ProjectID: 42, FrameworkIDs: []int64{7}, ClearFrameworks: true}, "give one of them"},
		{"too many", SetProjectFrameworksInput{ProjectID: 42, FrameworkIDs: eleven}, "holds 11 frameworks and GitLab takes at most 10"},
		{"a bad ID", SetProjectFrameworksInput{ProjectID: 42, FrameworkIDs: []int64{0}}, "framework_ids"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := serve(t)
			_, err := SetProjectFrameworks(t.Context(), client, tt.input)
			wantError(t, err, opProjectFrameworkSet, tt.want)
		})
	}
}

// TestSetProjectFrameworks_TenFrameworks_AreOneCall verifies the largest set
// GitLab takes in a call.
func TestSetProjectFrameworks_TenFrameworks_AreOneCall(t *testing.T) {
	confirmed(t)
	client, got := serve(t, setReply(`{"nodes":[]}`))
	_, err := SetProjectFrameworks(t.Context(), client, SetProjectFrameworksInput{ProjectID: 42, FrameworkIDs: []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}})
	if err != nil || len(*got) != 1 {
		t.Errorf("error = %v after %d requests, want the one write", err, len(*got))
	}
}

// TestCarriedFrameworks_ManyProjects_AreReadAHundredAtATime verifies that more
// projects than a page of GitLab holds are read in as many requests as it
// takes, none of them left out.
func TestCarriedFrameworks_ManyProjects_AreReadAHundredAtATime(t *testing.T) {
	projects := make([]int64, 101)
	for i := range projects {
		projects[i] = int64(i + 1)
	}
	client, got := serve(
		t,
		reply{field: "projects(ids", body: carriersJSON(carrier("1", framework7))},
		reply{field: "projects(ids", body: carriersJSON(carrier("101", framework9))},
	)
	carried, err := carriedFrameworks(t.Context(), client, "op", projects)
	if err != nil {
		t.Fatalf("carriedFrameworks() error = %v", err)
	}
	if want := (map[int64][]FrameworkRef{1: {{ID: 7, Name: "SOC 2"}}, 101: {{ID: 9, Name: "ISO"}}}); !reflect.DeepEqual(carried, want) {
		t.Errorf("carried = %+v, want %+v", carried, want)
	}
	first, _ := (*got)[0].Variables["ids"].([]any)
	second, _ := (*got)[1].Variables["ids"].([]any)
	if len(first) != 100 || len(second) != 1 {
		t.Errorf("the requests name %d and %d projects, want 100 and 1", len(first), len(second))
	}
}
