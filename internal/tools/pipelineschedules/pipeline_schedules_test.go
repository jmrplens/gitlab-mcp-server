// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// pipeline_schedules_test.go contains unit tests for the pipeline schedule MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package pipelineschedules

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// errExpMissingProjectID identifies the err exp missing project ID constant used by this package.
const errExpMissingProjectID = "expected error for missing project_id"

// errExpZeroScheduleID identifies the err exp zero schedule ID constant used by this package.
const errExpZeroScheduleID = "expected error for zero schedule_id"

// errExpMissingKey identifies the err exp missing key constant used by this package.
const errExpMissingKey = "expected error for missing key"

const (
	// testPathSchedules identifies the test path schedules constant used by this package.
	testPathSchedules = "/api/v4/projects/123/pipeline_schedules"
	// testPathSchedule1 identifies the test path schedule 1 constant used by this package.
	testPathSchedule1 = "/api/v4/projects/123/pipeline_schedules/1"
	// testUpdatedDesc identifies the test updated desc constant used by this package.
	testUpdatedDesc = "Updated desc"
)

// ---------------------------------------------------------------------------
// Pipeline Schedule List
// ---------------------------------------------------------------------------.

// fullScheduleJSON is a schedule as GitLab lists one, with no two scalar
// values alike and a null element in each array, so that a converter reading a
// neighbor's field, dropping one, or keeping a null entry is told apart from
// one reading its own.
const fullScheduleJSON = `{
	"id":11,"description":"Nightly build","ref":"release/2026","cron":"15 3 * * 2","cron_timezone":"Europe/Madrid","active":true,
	"next_run_at":"2026-06-15T01:00:00Z","created_at":"2026-01-10T08:00:00Z","updated_at":"2026-03-20T12:30:00Z",
	"owner":{"id":7,"username":"admin","name":"Admin User","state":"active","avatar_url":"https://gitlab.example.com/avatar/7.png","web_url":"https://gitlab.example.com/admin"},
	"last_pipeline":{"id":99,"iid":17,"project_id":123,"sha":"a1b2c3d4","ref":"main","status":"success","source":"schedule",
		"created_at":"2026-03-19T03:15:00Z","updated_at":"2026-03-19T03:40:00Z","web_url":"https://gitlab.example.com/p/99"},
	"variables":[{"key":"DEPLOY_ENV","value":"prod","variable_type":"env_var"},null],
	"inputs":[{"name":"version","value":"1.2.3"},null]
}`

// fullScheduleOutput is what the handlers publish for fullScheduleJSON, its
// timestamps formatted to RFC3339 and a raw flag the fixture does not send read
// as false. The list publishes the last pipeline's keys client-go models, and a
// route answering with one schedule the rest of it as well
// ([fullScheduleDetailsOutput]).
func fullScheduleOutput() Output {
	return Output{
		ID:           11,
		Description:  "Nightly build",
		Ref:          "release/2026",
		Cron:         "15 3 * * 2",
		CronTimezone: "Europe/Madrid",
		Active:       true,
		NextRunAt:    "2026-06-15T01:00:00Z",
		CreatedAt:    "2026-01-10T08:00:00Z",
		UpdatedAt:    "2026-03-20T12:30:00Z",
		Owner: &OwnerOutput{
			ID: 7, Username: "admin", Name: "Admin User", State: "active",
			AvatarURL: "https://gitlab.example.com/avatar/7.png", WebURL: "https://gitlab.example.com/admin",
		},
		LastPipeline: &LastPipelineOutput{ID: 99, SHA: "a1b2c3d4", Ref: "main", Status: "success", WebURL: "https://gitlab.example.com/p/99"},
		Variables:    []VariableObject{{Key: "DEPLOY_ENV", Value: "prod", VariableType: "env_var"}},
		Inputs:       []ScheduleInputOutput{{Name: "version", Value: "1.2.3"}},
	}
}

// fullScheduleDetailsOutput is what a route answering with one schedule
// publishes for fullScheduleJSON: the last pipeline whole, the keys
// gl.LastPipeline does not model read from the captured answer.
func fullScheduleDetailsOutput() Output {
	out := fullScheduleOutput()
	out.LastPipeline = &LastPipelineOutput{
		ID: 99, IID: 17, ProjectID: 123, SHA: "a1b2c3d4", Ref: "main", Status: "success", Source: "schedule",
		CreatedAt: "2026-03-19T03:15:00Z", UpdatedAt: "2026-03-19T03:40:00Z", WebURL: "https://gitlab.example.com/p/99",
	}
	return out
}

// TestPipelineScheduleList_Success holds the whole page a list answers to the
// schedule GitLab sent, field for field, and the pagination block to the
// headers: the SDK converter is a run of straight assignments no gate can
// flip, and only a fixture where no two values agree tells a field read from
// its neighbor from one read from itself. The null array elements are
// skipped rather than published as empty entries, and the input's destroy
// flag is a request-only field GitLab does not echo, so it is not published.
func TestPipelineScheduleList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathSchedules && r.Method == http.MethodGet {
			if got := r.URL.Query().Get("page") + "/" + r.URL.Query().Get("per_page"); got != "2/5" {
				t.Errorf("page/per_page = %q, want 2/5", got)
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+fullScheduleJSON+`]`,
				testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "12", TotalPages: "3", NextPage: "3", PrevPage: "1"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "123",
		Page:      2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	want := ListOutput{
		Schedules:  []Output{fullScheduleOutput()},
		Pagination: toolutil.PaginationOutput{Page: 2, PerPage: 5, TotalItems: 12, TotalPages: 3, NextPage: 3, PrevPage: 1, HasMore: true},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("List() =\n%#v\nwant\n%#v", out, want)
	}
}

// TestPipelineScheduleList_WithScope verifies PipelineScheduleList when with scope.
func TestPipelineScheduleList_WithScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathSchedules {
			if r.URL.Query().Get("scope") != "active" {
				t.Errorf("expected scope=active, got %q", r.URL.Query().Get("scope"))
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	_, err := List(context.Background(), client, ListInput{
		ProjectID: "123",
		Scope:     "active",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestPipelineScheduleList_MissingProjectID verifies PipelineScheduleList when missing project ID.
func TestPipelineScheduleList_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal(errExpMissingProjectID)
	}
}

// TestPipelineScheduleList_CancelledContext verifies PipelineScheduleList when cancelled context.
func TestPipelineScheduleList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	ctx := testutil.CancelledCtx(t)
	_, err := List(ctx, client, ListInput{ProjectID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Pipeline Schedule Get
// ---------------------------------------------------------------------------.

// assertLastPipelineWhole verifies that a last_pipeline reference carries
// the keys ::API::Entities::Ci::PipelineBasic sends, web_url among them,
// in its serialized output.
func assertLastPipelineWhole(t *testing.T, lp *LastPipelineOutput) {
	t.Helper()
	if lp == nil || lp.ID != 99 || lp.Status != "success" || lp.Ref != "main" {
		t.Errorf("last_pipeline = %+v, want id 99 status success ref main", lp)
	}
	blob, err := json.Marshal(lp)
	if err != nil {
		t.Fatalf("marshal last_pipeline: %v", err)
	}
	for _, key := range []string{`"web_url"`, `"iid"`, `"source"`, `"created_at"`} {
		if !strings.Contains(string(blob), key) {
			t.Errorf("last_pipeline JSON = %s, want it to carry %s", blob, key)
		}
	}
}

// TestPipelineScheduleGet_WholeSchedule_IsPublishedFieldForField holds what a
// get publishes to the schedule GitLab answered, field for field. It is the same
// fixture the list test uses, with variables[].raw added: no two values agree,
// so a converter reading a neighbor's field is told from one reading its own,
// and the null array elements must be skipped rather than published as empty
// entries.
func TestPipelineScheduleGet_WholeSchedule_IsPublishedFieldForField(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathSchedule1 && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK,
				strings.Replace(fullScheduleJSON, `"variable_type":"env_var"`, `"variable_type":"env_var","raw":true`, 1))
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "123", ScheduleID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	want := fullScheduleDetailsOutput()
	want.Variables[0].Raw = true
	if !reflect.DeepEqual(out, want) {
		t.Errorf("Get() =\n%#v\nwant\n%#v", out, want)
	}
}

// TestPipelineScheduleGet_Success verifies PipelineScheduleGet when success.
func TestPipelineScheduleGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathSchedule1 && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,"description":"Nightly build","ref":"main","cron":"0 1 * * *","cron_timezone":"UTC","active":true,
				"owner":{"id":7,"username":"admin","name":"Admin User","state":"active","avatar_url":"http://av","web_url":"http://u"},
				"last_pipeline":{"id":99,"iid":4,"sha":"abc","ref":"main","status":"success","source":"schedule",
					"created_at":"2026-01-01T00:00:00Z","web_url":"http://p"},
				"variables":[{"key":"DEPLOY_ENV","value":"prod","variable_type":"env_var"},null],
				"inputs":[{"name":"version","value":"1.2.3"},null]
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID:  "123",
		ScheduleID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 1 {
		t.Errorf("id = %d, want 1", out.ID)
	}
	if out.Cron != "0 1 * * *" {
		t.Errorf("cron = %q, want %q", out.Cron, "0 1 * * *")
	}
	if out.Owner == nil || out.Owner.ID != 7 || out.Owner.Name != "Admin User" || out.Owner.State != "active" {
		t.Errorf("owner = %+v, want full user object", out.Owner)
	}
	assertLastPipelineWhole(t, out.LastPipeline)
	if len(out.Variables) != 1 || out.Variables[0].Key != "DEPLOY_ENV" || out.Variables[0].VariableType != "env_var" {
		t.Errorf("variables = %+v, want one DEPLOY_ENV env_var", out.Variables)
	}
	if len(out.Inputs) != 1 || out.Inputs[0].Name != "version" || out.Inputs[0].Value != "1.2.3" {
		t.Errorf("inputs = %+v, want one version=1.2.3", out.Inputs)
	}
}

// TestPipelineScheduleGet_RawVariableSurfaced verifies that the documented
// variables[].raw boolean is published as GitLab sent it whichever way it reads:
// a false that was sent is a statement about the value.
func TestPipelineScheduleGet_RawVariableSurfaced(t *testing.T) {
	for _, raw := range []bool{true, false} {
		t.Run(strconv.FormatBool(raw), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == testPathSchedule1 && r.Method == http.MethodGet {
					testutil.RespondJSON(w, http.StatusOK, `{
						"id":1,"description":"Nightly build","ref":"main","cron":"0 1 * * *","cron_timezone":"UTC","active":true,
						"variables":[{"key":"TOKEN","value":"$secret","variable_type":"env_var","raw":`+strconv.FormatBool(raw)+`}]
					}`)
					return
				}
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
			}))

			out, err := Get(context.Background(), client, GetInput{ProjectID: "123", ScheduleID: 1})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if len(out.Variables) != 1 || out.Variables[0].Raw != raw {
				t.Fatalf("variables = %+v, want one variable with raw=%t", out.Variables, raw)
			}
			blob, err := json.Marshal(out.Variables[0])
			if err != nil {
				t.Fatalf("marshal variable: %v", err)
			}
			if want := `"raw":` + strconv.FormatBool(raw); !strings.Contains(string(blob), want) {
				t.Errorf("variable JSON missing %s: %s", want, blob)
			}
		})
	}
}

// TestPipelineScheduleGet_RawVariableAbsent_VersionTolerance verifies that a
// schedule whose variables[] entries omit the raw field (older GitLab versions)
// still decodes successfully, reading raw as false as client-go does.
func TestPipelineScheduleGet_RawVariableAbsent_VersionTolerance(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathSchedule1 && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,"description":"Nightly build","ref":"main","cron":"0 1 * * *","cron_timezone":"UTC","active":true,
				"variables":[{"key":"DEPLOY_ENV","value":"prod","variable_type":"env_var"}]
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "123", ScheduleID: 1})
	if err != nil {
		t.Fatalf("version-tolerant decode must not fail: %v", err)
	}
	if len(out.Variables) != 1 || out.Variables[0].Key != "DEPLOY_ENV" {
		t.Fatalf("variables = %+v, want one DEPLOY_ENV variable", out.Variables)
	}
	if out.Variables[0].Raw {
		t.Errorf("raw = true, want false when the field is absent")
	}
}

// TestToOutput_SDKConverter_FullSchedule exercises the toOutput converter across
// all of its sub-object and timestamp branches: owner, last_pipeline, variables,
// inputs, next_run_at, created_at, and updated_at.
//
// The input carries a destroy pointer on purpose: gl.PipelineInput has one,
// and API::Entities::Ci::Input never sends it, so the converter must leave it
// out of the response even when the SDK value holds one.
func TestToOutput_SDKConverter_FullSchedule(t *testing.T) {
	now := time.Date(2026, 3, 8, 1, 0, 0, 0, time.UTC)
	destroy := true
	s := &gitlab.PipelineSchedule{
		ID:           1,
		Description:  "Nightly",
		Ref:          "main",
		Cron:         "0 1 * * *",
		CronTimezone: "UTC",
		Active:       true,
		NextRunAt:    &now,
		CreatedAt:    &now,
		UpdatedAt:    &now,
		Owner:        &gitlab.User{ID: 7, Username: "admin", Name: "Admin User", State: "active"},
		LastPipeline: &gitlab.LastPipeline{ID: 99, SHA: "abc", Ref: "main", Status: "success"},
		Variables: []*gitlab.PipelineVariable{
			{Key: "DEPLOY_ENV", Value: "prod", VariableType: gitlab.EnvVariableType},
			nil,
		},
		Inputs: []*gitlab.PipelineInput{
			{Name: "version", Value: "1.2.3", Destroy: &destroy},
			nil,
		},
	}

	out := toOutput(s)

	if out.Owner == nil || out.Owner.ID != 7 {
		t.Errorf("owner = %+v, want id 7", out.Owner)
	}
	if out.LastPipeline == nil || out.LastPipeline.ID != 99 {
		t.Errorf("last_pipeline = %+v, want id 99", out.LastPipeline)
	}
	if len(out.Variables) != 1 || out.Variables[0].Key != "DEPLOY_ENV" {
		t.Errorf("variables = %+v, want one DEPLOY_ENV variable (nil skipped)", out.Variables)
	}
	switch {
	case len(out.Inputs) != 1:
		t.Errorf("inputs = %+v, want one version input (nil skipped)", out.Inputs)
	case out.Inputs[0].Name != "version" || out.Inputs[0].Value != "1.2.3":
		t.Errorf("input name/value = %q/%v, want %q/%q", out.Inputs[0].Name, out.Inputs[0].Value, "version", "1.2.3")
	case out.Inputs[0] != (ScheduleInputOutput{Name: "version", Value: "1.2.3"}):
		t.Errorf("input = %+v, want the name and value alone", out.Inputs[0])
	}
	if out.NextRunAt == "" || out.CreatedAt == "" || out.UpdatedAt == "" {
		t.Errorf("timestamps not formatted: %+v", out)
	}
}

// TestPipelineSchedule_GetZeroID verifies PipelineSchedule when get zero ID.
func TestPipelineSchedule_GetZeroID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	_, err := Get(context.Background(), client, GetInput{
		ProjectID: "123", ScheduleID: 0,
	})
	if err == nil {
		t.Fatal(errExpZeroScheduleID)
	}
}

// TestPipelineScheduleGet_CancelledContext verifies PipelineScheduleGet when cancelled context.
func TestPipelineScheduleGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	ctx := testutil.CancelledCtx(t)
	_, err := Get(ctx, client, GetInput{ProjectID: "1", ScheduleID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Pipeline Schedule Create
// ---------------------------------------------------------------------------.

// TestPipelineScheduleCreate_Success verifies PipelineScheduleCreate when success.
func TestPipelineScheduleCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathSchedules && r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"name":"version"`) {
				t.Errorf("create body missing inputs: %s", body)
			}
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":10,"description":"Weekly deploy","ref":"main","cron":"0 9 * * 1","cron_timezone":"UTC","active":true,
				"inputs":[{"name":"version","value":"1.0.0"}]
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	active := true
	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:    "123",
		Description:  "Weekly deploy",
		Ref:          "main",
		Cron:         "0 9 * * 1",
		CronTimezone: "UTC",
		Active:       &active,
		Inputs:       []InputObject{{Name: "version", Value: "1.0.0"}},
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 10 {
		t.Errorf("id = %d, want 10", out.ID)
	}
	if len(out.Inputs) != 1 || out.Inputs[0].Name != "version" {
		t.Errorf("inputs = %+v, want one version input", out.Inputs)
	}
}

// TestPipelineScheduleCreate_MissingFields covers PipelineScheduleCreate with table-driven subtests for missing fields.
func TestPipelineScheduleCreate_MissingFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	tests := []struct {
		name  string
		input CreateInput
	}{
		{"missing project_id", CreateInput{Description: "d", Ref: "r", Cron: "c"}},
		{"missing description", CreateInput{ProjectID: "1", Ref: "r", Cron: "c"}},
		{"missing ref", CreateInput{ProjectID: "1", Description: "d", Cron: "c"}},
		{"missing cron", CreateInput{ProjectID: "1", Description: "d", Ref: "r"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Create(context.Background(), client, tc.input)
			if err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

// TestPipelineScheduleCreate_CancelledContext verifies PipelineScheduleCreate when cancelled context.
func TestPipelineScheduleCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{
		ProjectID: "1", Description: "d", Ref: "r", Cron: "c",
	})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Pipeline Schedule Update
// ---------------------------------------------------------------------------.

// TestPipelineScheduleUpdate_Success verifies PipelineScheduleUpdate when success.
func TestPipelineScheduleUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathSchedule1 && r.Method == http.MethodPut {
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"name":"old_input"`) {
				t.Errorf("update body missing inputs: %s", body)
			}
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,"description":"Updated desc","ref":"develop","cron":"0 2 * * *","cron_timezone":"UTC","active":false
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	destroy := true
	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:   "123",
		ScheduleID:  1,
		Description: testUpdatedDesc,
		Inputs:      []InputObject{{Name: "old_input", Destroy: &destroy}},
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Description != testUpdatedDesc {
		t.Errorf("description = %q, want %q", out.Description, testUpdatedDesc)
	}
}

// TestPipelineSchedule_UpdateZeroID verifies PipelineSchedule when update zero ID.
func TestPipelineSchedule_UpdateZeroID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "123", ScheduleID: 0,
	})
	if err == nil {
		t.Fatal(errExpZeroScheduleID)
	}
}

// TestPipelineScheduleUpdate_CancelledContext verifies PipelineScheduleUpdate when cancelled context.
func TestPipelineScheduleUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	ctx := testutil.CancelledCtx(t)
	_, err := Update(ctx, client, UpdateInput{
		ProjectID: "1", ScheduleID: 1,
	})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Pipeline Schedule Delete
// ---------------------------------------------------------------------------.

// TestPipelineScheduleDelete_Success verifies PipelineScheduleDelete when success.
func TestPipelineScheduleDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathSchedule1 && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		ProjectID: "123", ScheduleID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestPipelineSchedule_DeleteZeroID verifies PipelineSchedule when delete zero ID.
func TestPipelineSchedule_DeleteZeroID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	err := Delete(context.Background(), client, DeleteInput{
		ProjectID: "123", ScheduleID: 0,
	})
	if err == nil {
		t.Fatal(errExpZeroScheduleID)
	}
}

// TestPipelineScheduleDelete_CancelledContext verifies PipelineScheduleDelete when cancelled context.
func TestPipelineScheduleDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	ctx := testutil.CancelledCtx(t)
	err := Delete(ctx, client, DeleteInput{
		ProjectID: "1", ScheduleID: 1,
	})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Pipeline Schedule Run
// ---------------------------------------------------------------------------.

// TestPipelineScheduleRun_Success verifies PipelineScheduleRun when success.
func TestPipelineScheduleRun_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v4/projects/123/pipeline_schedules/1/play" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
		case r.URL.Path == testPathSchedule1 && r.Method == http.MethodGet:
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,"description":"Triggered","ref":"main","cron":"0 1 * * *","cron_timezone":"UTC","active":true
			}`)
		default:
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
		}
	}))

	out, err := Run(context.Background(), client, RunInput{
		ProjectID: "123", ScheduleID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 1 {
		t.Errorf("id = %d, want 1", out.ID)
	}
}

// TestPipelineSchedule_RunZeroID verifies PipelineSchedule when run zero ID.
func TestPipelineSchedule_RunZeroID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	_, err := Run(context.Background(), client, RunInput{
		ProjectID: "123", ScheduleID: 0,
	})
	if err == nil {
		t.Fatal(errExpZeroScheduleID)
	}
}

// TestPipelineScheduleRun_CancelledContext verifies PipelineScheduleRun when cancelled context.
func TestPipelineScheduleRun_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	ctx := testutil.CancelledCtx(t)
	_, err := Run(ctx, client, RunInput{
		ProjectID: "1", ScheduleID: 1,
	})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Take Ownership
// ---------------------------------------------------------------------------.

// scheduleJSON identifies the schedule JSON constant used by this package.
const scheduleJSON = `{"id":1,"description":"Nightly","ref":"main","cron":"0 1 * * *","cron_timezone":"UTC","active":true,"owner":{"username":"newowner"}}`

// TestTakeOwnership_Success verifies TakeOwnership when success.
func TestTakeOwnership_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/pipeline_schedules/1/take_ownership" {
			testutil.RespondJSON(w, http.StatusOK, scheduleJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := TakeOwnership(context.Background(), client, TakeOwnershipInput{ProjectID: "42", ScheduleID: 1})
	if err != nil {
		t.Fatalf("TakeOwnership() error: %v", err)
	}
	if out.Owner == nil || out.Owner.Username != "newowner" {
		t.Errorf("Owner = %+v, want username %q", out.Owner, "newowner")
	}
}

// TestTakeOwnership_MissingProjectID verifies TakeOwnership when missing project ID.
func TestTakeOwnership_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	_, err := TakeOwnership(context.Background(), client, TakeOwnershipInput{ScheduleID: 1})
	if err == nil {
		t.Fatal(errExpMissingProjectID)
	}
}

// TestTakeOwnership_ZeroScheduleID verifies TakeOwnership when zero schedule ID.
func TestTakeOwnership_ZeroScheduleID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	_, err := TakeOwnership(context.Background(), client, TakeOwnershipInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpZeroScheduleID)
	}
}

// ---------------------------------------------------------------------------
// Create Variable
// ---------------------------------------------------------------------------.

// TestCreateVariable_Success verifies CreateVariable when success.
func TestCreateVariable_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/pipeline_schedules/1/variables" {
			testutil.RespondJSON(w, http.StatusCreated, `{"key":"DEPLOY_ENV","value":"production","variable_type":"env_var","raw":true}`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := CreateVariable(context.Background(), client, CreateVariableInput{
		ProjectID: "42", ScheduleID: 1, Key: "DEPLOY_ENV", Value: "production",
	})
	if err != nil {
		t.Fatalf("CreateVariable() error: %v", err)
	}
	if out.Key != "DEPLOY_ENV" {
		t.Errorf("Key = %q, want %q", out.Key, "DEPLOY_ENV")
	}
	if out.Value != "production" {
		t.Errorf("Value = %q, want %q", out.Value, "production")
	}
	if !out.Raw {
		t.Errorf("Raw = %v, want true: GitLab said the value is not expanded", out.Raw)
	}
}

// TestVariableWrites_UndecodableRaw_IsAnError asserts that both variable writes
// report an answer whose raw flag is not a boolean, under their own operation
// label, rather than publishing it as false.
func TestVariableWrites_UndecodableRaw_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"key":"K","value":"V","variable_type":"env_var","raw":"yes"}`)
	}))
	cases := []struct {
		name string
		call func() error
		op   string
	}{
		{name: "create", op: "create_pipeline_schedule_variable", call: func() error {
			_, err := CreateVariable(context.Background(), client, CreateVariableInput{ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V"})
			return err
		}},
		{name: "edit", op: "edit_pipeline_schedule_variable", call: func() error {
			_, err := EditVariable(context.Background(), client, EditVariableInput{ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V"})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); err == nil || !strings.Contains(err.Error(), tc.op) {
				t.Fatalf("error = %v, want one naming %s", err, tc.op)
			}
		})
	}
}

// TestCreateVariable_MissingKey verifies CreateVariable when missing key.
func TestCreateVariable_MissingKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	_, err := CreateVariable(context.Background(), client, CreateVariableInput{
		ProjectID: "42", ScheduleID: 1, Value: "val",
	})
	if err == nil {
		t.Fatal(errExpMissingKey)
	}
}

// TestCreateVariable_MissingValue verifies CreateVariable when missing value.
func TestCreateVariable_MissingValue(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	_, err := CreateVariable(context.Background(), client, CreateVariableInput{
		ProjectID: "42", ScheduleID: 1, Key: "K",
	})
	if err == nil {
		t.Fatal("expected error for missing value")
	}
}

// ---------------------------------------------------------------------------
// Edit Variable
// ---------------------------------------------------------------------------.

// TestEditVariable_Success holds every field of the variable an edit returns to
// the answer GitLab sent. The return is three straight assignments no gate can
// flip, and no two fixture values agree, so a key read from the value or from
// the variable type fails here instead of passing as a field nothing looks at.
func TestEditVariable_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/42/pipeline_schedules/1/variables/DEPLOY_ENV" {
			testutil.RespondJSON(w, http.StatusOK, `{"key":"DEPLOY_ENV","value":"staging","variable_type":"env_var"}`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := EditVariable(context.Background(), client, EditVariableInput{
		ProjectID: "42", ScheduleID: 1, Key: "DEPLOY_ENV", Value: "staging",
	})
	if err != nil {
		t.Fatalf("EditVariable() error: %v", err)
	}
	if out.Key != "DEPLOY_ENV" {
		t.Errorf("Key = %q, want %q", out.Key, "DEPLOY_ENV")
	}
	if out.Value != "staging" {
		t.Errorf("Value = %q, want %q", out.Value, "staging")
	}
	if out.VariableType != "env_var" {
		t.Errorf("VariableType = %q, want %q", out.VariableType, "env_var")
	}
	if out.Raw {
		t.Error("Raw = true, want false: GitLab sent no raw flag")
	}
}

// TestEditVariable_MissingKey verifies EditVariable when missing key.
func TestEditVariable_MissingKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	_, err := EditVariable(context.Background(), client, EditVariableInput{
		ProjectID: "42", ScheduleID: 1, Value: "val",
	})
	if err == nil {
		t.Fatal(errExpMissingKey)
	}
}

// ---------------------------------------------------------------------------
// Delete Variable
// ---------------------------------------------------------------------------.

// TestDeleteVariable_Success verifies DeleteVariable when success.
func TestDeleteVariable_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/projects/42/pipeline_schedules/1/variables/DEPLOY_ENV" {
			testutil.RespondJSON(w, http.StatusOK, `{"key":"DEPLOY_ENV","value":"production","variable_type":"env_var"}`)
			return
		}
		http.NotFound(w, r)
	}))
	err := DeleteVariable(context.Background(), client, DeleteVariableInput{
		ProjectID: "42", ScheduleID: 1, Key: "DEPLOY_ENV",
	})
	if err != nil {
		t.Fatalf("DeleteVariable() error: %v", err)
	}
}

// TestDeleteVariable_MissingKey verifies DeleteVariable when missing key.
func TestDeleteVariable_MissingKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	err := DeleteVariable(context.Background(), client, DeleteVariableInput{
		ProjectID: "42", ScheduleID: 1,
	})
	if err == nil {
		t.Fatal(errExpMissingKey)
	}
}

// TestDeleteVariable_APIError verifies DeleteVariable when API error.
func TestDeleteVariable_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	err := DeleteVariable(context.Background(), client, DeleteVariableInput{
		ProjectID: "42", ScheduleID: 1, Key: "K",
	})
	if err == nil {
		t.Fatal("expected error for API error")
	}
}

// ---------------------------------------------------------------------------
// List Triggered Pipelines
// ---------------------------------------------------------------------------.

// TestListTriggeredPipelines_Success verifies ListTriggeredPipelines when success.
func TestListTriggeredPipelines_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/pipeline_schedules/1/pipelines" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":100,"iid":10,"project_id":42,"ref":"main","sha":"abc","status":"success","source":"schedule","web_url":"https://example.com/p/100","created_at":"2016-08-11T11:28:34.085Z","updated_at":"2016-08-11T11:32:35.169Z"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))
	out, err := ListTriggeredPipelines(context.Background(), client, ListTriggeredPipelinesInput{
		ProjectID: "42", ScheduleID: 1,
	})
	if err != nil {
		t.Fatalf("ListTriggeredPipelines() error: %v", err)
	}
	if len(out.Pipelines) != 1 {
		t.Fatalf("len(Pipelines) = %d, want 1", len(out.Pipelines))
	}
	p := out.Pipelines[0]
	if p.ID != 100 {
		t.Errorf("ID = %d, want 100", p.ID)
	}
	if p.Source != "schedule" {
		t.Errorf("Source = %q, want %q", p.Source, "schedule")
	}
	if p.ProjectID != 42 {
		t.Errorf("ProjectID = %d, want 42", p.ProjectID)
	}
	if p.CreatedAt != "2016-08-11T11:28:34Z" {
		t.Errorf("CreatedAt = %q, want 2016-08-11T11:28:34Z", p.CreatedAt)
	}
	if p.UpdatedAt != "2016-08-11T11:32:35Z" {
		t.Errorf("UpdatedAt = %q, want 2016-08-11T11:32:35Z", p.UpdatedAt)
	}
}

// TestListTriggeredPipelines_WholeRow_IsPublishedFieldForField holds every
// field of a triggered pipeline to what GitLab sent, with no two values alike
// and the query held to the page the caller asked for.
//
// The converter is a run of straight assignments, so no gate can see a row
// whose iid is read from its id or whose ref is read from its sha; a fixture
// where the values repeat cannot either. The two timestamps are reformatted to
// RFC3339 rather than passed through, which is asserted here and nowhere else.
func TestListTriggeredPipelines_WholeRow_IsPublishedFieldForField(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/pipeline_schedules/1/pipelines" {
			q := r.URL.Query()
			if q.Get("page") != "3" || q.Get("per_page") != "7" {
				t.Errorf("page/per_page = %q/%q, want 3/7", q.Get("page"), q.Get("per_page"))
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":100,"iid":10,"project_id":42,"ref":"release/2026","sha":"a1b2c3d4","status":"success","source":"schedule",
				 "web_url":"https://gitlab.example.com/p/100","created_at":"2016-08-11T11:28:34.085Z","updated_at":"2016-08-11T11:32:35.169Z"}
			]`, testutil.PaginationHeaders{Page: "3", PerPage: "7", Total: "15", TotalPages: "3", PrevPage: "2"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListTriggeredPipelines(context.Background(), client, ListTriggeredPipelinesInput{
		ProjectID: "42", ScheduleID: 1,
		Page: 3, PerPage: 7,
	})
	if err != nil {
		t.Fatalf("ListTriggeredPipelines() error: %v", err)
	}
	want := TriggeredPipelinesListOutput{
		Pipelines: []TriggeredPipelineOutput{{
			ID: 100, IID: 10, ProjectID: 42,
			Ref: "release/2026", SHA: "a1b2c3d4", Status: "success", Source: "schedule",
			WebURL:    "https://gitlab.example.com/p/100",
			CreatedAt: "2016-08-11T11:28:34Z",
			UpdatedAt: "2016-08-11T11:32:35Z",
		}},
		Pagination: toolutil.PaginationOutput{Page: 3, PerPage: 7, TotalItems: 15, TotalPages: 3, PrevPage: 2},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("ListTriggeredPipelines() =\n%#v\nwant\n%#v", out, want)
	}
}

// TestListTriggeredPipelines_Filters_ReachTheQueryOnlyWhenGiven verifies each
// filter of the list goes out under its own name and that a call without one
// sends none.
func TestListTriggeredPipelines_Filters_ReachTheQueryOnlyWhenGiven(t *testing.T) {
	cases := []struct {
		name  string
		input ListTriggeredPipelinesInput
		want  string
	}{
		{"every filter", ListTriggeredPipelinesInput{
			Scope: "finished", Status: "failed",
			CreatedAfter: "2026-01-01", CreatedBefore: "2026-02-01T10:00:00Z",
			UpdatedAfter: "2026-01-02T00:00:00Z", UpdatedBefore: "2026-02-02T00:00:00Z",
		}, "created_after=2026-01-01T00%3A00%3A00Z&created_before=2026-02-01T10%3A00%3A00Z&scope=finished&status=failed&updated_after=2026-01-02T00%3A00%3A00Z&updated_before=2026-02-02T00%3A00%3A00Z"},
		{"none", ListTriggeredPipelinesInput{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RawQuery != tc.want {
					t.Errorf("query = %q, want %q", r.URL.RawQuery, tc.want)
				}
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			tc.input.ProjectID, tc.input.ScheduleID = "42", 1
			if _, err := ListTriggeredPipelines(t.Context(), client, tc.input); err != nil {
				t.Fatalf("ListTriggeredPipelines() error: %v", err)
			}
		})
	}
}

// TestListTriggeredPipelines_UnreadableDate_IsRefusedBeforeAnyRequest verifies
// that a date GitLab could not read is refused under the name of its field.
func TestListTriggeredPipelines_UnreadableDate_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListTriggeredPipelines(t.Context(), client, ListTriggeredPipelinesInput{ProjectID: "42", ScheduleID: 1, UpdatedAfter: "last week"})
	if err == nil || !strings.Contains(err.Error(), "updated_after must be an ISO 8601 timestamp") {
		t.Errorf("error = %v, want updated_after refused", err)
	}
}

// TestListTriggeredPipelines_MissingProjectID verifies ListTriggeredPipelines when missing project ID.
func TestListTriggeredPipelines_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { /* no response body needed */ }))
	_, err := ListTriggeredPipelines(context.Background(), client, ListTriggeredPipelinesInput{ScheduleID: 1})
	if err == nil {
		t.Fatal(errExpMissingProjectID)
	}
}

// TestListTriggeredPipelines_ZeroScheduleID verifies that schedule_id 0 is
// refused by the handler before any request leaves it.
//
// The mock forbids every request, which is what separates the two refusals a
// caller cannot otherwise tell apart: with the guard's boundary moved to
// schedule_id < 0, zero reaches GitLab as /pipeline_schedules/0/pipelines and
// the refusal becomes GitLab's 404 rather than the handler's own message. A
// permissive mock answered both the same way and the boundary survived.
func TestListTriggeredPipelines_ZeroScheduleID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListTriggeredPipelines(context.Background(), client, ListTriggeredPipelinesInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpZeroScheduleID)
	}
	assertContains(t, err, "schedule_id is required")
}

// ---------------------------------------------------------------------------
// Which hint each refusal carries
// ---------------------------------------------------------------------------.

// TestScheduleHandlers_EachStatus_CarriesItsOwnHint holds every
// status-specific remedy this package offers to the status that produces it
// and to the words it says, and holds a status no branch names to carrying no
// suggestion at all.
//
// Nothing saw these before. An IsHTTPStatus call has no operator for the
// mutation gate to flip and the condition gate cannot read this package, so a
// branch is held by a test or by nothing; and the tests there were answered
// 403 to handlers whose one special case is 404, then asserted only that an
// error came back, which the fallthrough satisfies just as well. A model reads
// the hint to decide what to do next, so a delete that tells it to take
// ownership and an edit that tells it to check the project are two different
// wrong answers.
func TestScheduleHandlers_EachStatus_CarriesItsOwnHint(t *testing.T) {
	const (
		hintOwnerManagesVariables = "only the schedule owner can create or edit its variables, and the project may also limit who can set pipeline variables, which taking ownership does not change. If you are a Maintainer and not the owner, use pipeline.schedule_take_ownership first"
		hintVariableKeyExists     = "verify the variable key exists on this schedule with pipeline.schedule_get"
	)
	ctx := context.Background()

	cases := []struct {
		name   string
		status int
		// hint is the text the refusal must carry; empty means the refusal
		// must carry no suggestion, which is the fallthrough.
		hint string
		call func(client *gitlabclient.Client) error
	}{
		{"list/404", http.StatusNotFound, "verify the project exists with project.get; its schedules need the Reporter role or higher unless its pipelines are public", func(c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{ProjectID: "1"})
			return err
		}},
		{"list/403", http.StatusForbidden, "listing pipeline schedules requires the Reporter role or higher, unless the project's pipelines are public", func(c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{ProjectID: "1"})
			return err
		}},
		{"list/500 carries no suggestion", http.StatusInternalServerError, "", func(c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{ProjectID: "1"})
			return err
		}},
		{"get/404", http.StatusNotFound, "verify schedule_id with pipeline.schedule_list. schedule_id is the database ID, not a name", func(c *gitlabclient.Client) error {
			_, err := Get(ctx, c, GetInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
		{"get/500 carries no suggestion", http.StatusInternalServerError, "", func(c *gitlabclient.Client) error {
			_, err := Get(ctx, c, GetInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
		{"create/400", http.StatusBadRequest, "check cron expression format", func(c *gitlabclient.Client) error {
			_, err := Create(ctx, c, CreateInput{ProjectID: "1", Description: "d", Ref: "main", Cron: "0 4 * * *"})
			return err
		}},
		{"create/403", http.StatusForbidden, "creating pipeline schedules requires Developer+ role on the project", func(c *gitlabclient.Client) error {
			_, err := Create(ctx, c, CreateInput{ProjectID: "1", Description: "d", Ref: "main", Cron: "0 4 * * *"})
			return err
		}},
		{"create/404", http.StatusNotFound, "verify the project exists with project.get", func(c *gitlabclient.Client) error {
			_, err := Create(ctx, c, CreateInput{ProjectID: "1", Description: "d", Ref: "main", Cron: "0 4 * * *"})
			return err
		}},
		{"create/500 carries no suggestion", http.StatusInternalServerError, "", func(c *gitlabclient.Client) error {
			_, err := Create(ctx, c, CreateInput{ProjectID: "1", Description: "d", Ref: "main", Cron: "0 4 * * *"})
			return err
		}},
		{"update/403", http.StatusForbidden, "only the schedule owner can edit. Use pipeline.schedule_take_ownership first", func(c *gitlabclient.Client) error {
			_, err := Update(ctx, c, UpdateInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
		{"update/404", http.StatusNotFound, hintVerifyScheduleID, func(c *gitlabclient.Client) error {
			_, err := Update(ctx, c, UpdateInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
		{"update/500 carries no suggestion", http.StatusInternalServerError, "", func(c *gitlabclient.Client) error {
			_, err := Update(ctx, c, UpdateInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
		{"delete/403", http.StatusForbidden, "only the schedule owner or a Maintainer+ can delete a pipeline schedule", func(c *gitlabclient.Client) error {
			return Delete(ctx, c, DeleteInput{ProjectID: "1", ScheduleID: 1})
		}},
		{"delete/404", http.StatusNotFound, hintVerifyScheduleID, func(c *gitlabclient.Client) error {
			return Delete(ctx, c, DeleteInput{ProjectID: "1", ScheduleID: 1})
		}},
		{"delete/500 carries no suggestion", http.StatusInternalServerError, "", func(c *gitlabclient.Client) error {
			return Delete(ctx, c, DeleteInput{ProjectID: "1", ScheduleID: 1})
		}},
		{"run/403", http.StatusForbidden, "running a schedule requires the Developer role or higher and, when its ref is protected, the right to run pipelines on that ref; it does not take the schedule's ownership", func(c *gitlabclient.Client) error {
			_, err := Run(ctx, c, RunInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
		{"run/429", http.StatusTooManyRequests, "manual schedule runs are rate-limited", func(c *gitlabclient.Client) error {
			_, err := Run(ctx, c, RunInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
		{"run/404", http.StatusNotFound, hintVerifyScheduleID, func(c *gitlabclient.Client) error {
			_, err := Run(ctx, c, RunInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
		{"take_ownership/403", http.StatusForbidden, "taking ownership of a pipeline schedule requires Maintainer+ role on the project", func(c *gitlabclient.Client) error {
			_, err := TakeOwnership(ctx, c, TakeOwnershipInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
		{"take_ownership/404", http.StatusNotFound, hintVerifyScheduleID, func(c *gitlabclient.Client) error {
			_, err := TakeOwnership(ctx, c, TakeOwnershipInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
		{"create_variable/400", http.StatusBadRequest, "variable key must match", func(c *gitlabclient.Client) error {
			_, err := CreateVariable(ctx, c, CreateVariableInput{ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V"})
			return err
		}},
		{"create_variable/403", http.StatusForbidden, hintOwnerManagesVariables, func(c *gitlabclient.Client) error {
			_, err := CreateVariable(ctx, c, CreateVariableInput{ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V"})
			return err
		}},
		{"create_variable/404", http.StatusNotFound, hintVerifyScheduleID, func(c *gitlabclient.Client) error {
			_, err := CreateVariable(ctx, c, CreateVariableInput{ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V"})
			return err
		}},
		{"edit_variable/403", http.StatusForbidden, hintOwnerManagesVariables, func(c *gitlabclient.Client) error {
			_, err := EditVariable(ctx, c, EditVariableInput{ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V"})
			return err
		}},
		{"edit_variable/404 names the key, not the schedule", http.StatusNotFound, hintVariableKeyExists, func(c *gitlabclient.Client) error {
			_, err := EditVariable(ctx, c, EditVariableInput{ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V"})
			return err
		}},
		{"delete_variable/403", http.StatusForbidden, "only the schedule owner or a Maintainer can delete a schedule variable, and the project may also limit who can set pipeline variables", func(c *gitlabclient.Client) error {
			return DeleteVariable(ctx, c, DeleteVariableInput{ProjectID: "1", ScheduleID: 1, Key: "K"})
		}},
		{"delete_variable/404 names the key, not the schedule", http.StatusNotFound, hintVariableKeyExists, func(c *gitlabclient.Client) error {
			return DeleteVariable(ctx, c, DeleteVariableInput{ProjectID: "1", ScheduleID: 1, Key: "K"})
		}},
		{"list_triggered_pipelines/404", http.StatusNotFound, hintVerifyScheduleID, func(c *gitlabclient.Client) error {
			_, err := ListTriggeredPipelines(ctx, c, ListTriggeredPipelinesInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
		{"list_triggered_pipelines/500 carries no suggestion", http.StatusInternalServerError, "", func(c *gitlabclient.Client) error {
			_, err := ListTriggeredPipelines(ctx, c, ListTriggeredPipelinesInput{ProjectID: "1", ScheduleID: 1})
			return err
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			err := tc.call(client)
			if err == nil {
				t.Fatalf("status %d: expected a refusal, got nil", tc.status)
			}
			if tc.hint == "" {
				if strings.Contains(err.Error(), "Suggestion:") {
					t.Errorf("status %d carries a suggestion it has no branch for: %v", tc.status, err)
				}
				return
			}
			if !strings.Contains(err.Error(), "Suggestion: "+tc.hint) {
				t.Errorf("status %d = %v, want the suggestion %q", tc.status, err, tc.hint)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// What the mutating handlers put on the wire
// ---------------------------------------------------------------------------.

// captureScheduleRequest answers every request with the reply body and hands
// back the JSON object the handler sent, so an assertion can be made about the
// request GitLab receives rather than about the fixture the mock replies with.
func captureScheduleRequest(t *testing.T, reply string, call func(client *gitlabclient.Client) error) map[string]any {
	t.Helper()

	var raw []byte
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "read request body", http.StatusInternalServerError)
			return
		}
		raw = body
		testutil.RespondJSON(w, http.StatusOK, reply)
	}))

	if err := call(client); err != nil {
		t.Fatalf("handler returned an unexpected error: %v", err)
	}
	sent := map[string]any{}
	if err := json.Unmarshal(raw, &sent); err != nil {
		t.Fatalf("request body %q is not a JSON object: %v", raw, err)
	}
	return sent
}

// assertScheduleRequestFields fails when the captured body does not carry each
// present key with its value, or carries any of the absent keys at all.
func assertScheduleRequestFields(t *testing.T, sent, present map[string]any, absent []string) {
	t.Helper()
	for key, want := range present {
		got, ok := sent[key]
		if !ok {
			t.Errorf("request body omits %q; body = %v", key, sent)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("request body %q = %#v, want %#v", key, got, want)
		}
	}
	for _, key := range absent {
		if got, ok := sent[key]; ok {
			t.Errorf("request body carries %q = %#v, want the key omitted; body = %v", key, got, sent)
		}
	}
}

// TestPipelineScheduleCreate_OptionalFields_ReachTheBodyOnlyWhenSupplied
// asserts what Create puts in the POST body, which nothing did: the mock
// answered the same schedule whatever it was sent, so every assertion about
// the response passed with the optional guards inverted.
//
// Both directions matter to a caller. A timezone that never leaves the handler
// is a schedule that runs on the instance's clock rather than the caller's, and
// an active flag sent where the input asked for none is not the same request,
// since GitLab defaults an omitted one to true. Each optional field is set
// alone, so a handler pairing the wrong input with the wrong option is told
// apart from one pairing them correctly.
func TestPipelineScheduleCreate_OptionalFields_ReachTheBodyOnlyWhenSupplied(t *testing.T) {
	inactive := false
	required := map[string]any{"description": "Nightly", "ref": "main", "cron": "0 4 * * *"}
	base := CreateInput{ProjectID: "1", Description: "Nightly", Ref: "main", Cron: "0 4 * * *"}

	withTimezone := base
	withTimezone.CronTimezone = "Europe/Madrid"
	withActive := base
	withActive.Active = &inactive
	withInputs := base
	withInputs.Inputs = []InputObject{{Name: "version", Value: "1.2.3"}}

	cases := []struct {
		name    string
		input   CreateInput
		present map[string]any
		absent  []string
	}{
		{
			name:    "no optional field set",
			input:   base,
			present: required,
			absent:  []string{"cron_timezone", "active", "inputs"},
		},
		{
			name:    "cron timezone alone",
			input:   withTimezone,
			present: map[string]any{"cron_timezone": "Europe/Madrid"},
			absent:  []string{"active", "inputs"},
		},
		{
			name:    "active alone, and false",
			input:   withActive,
			present: map[string]any{"active": false},
			absent:  []string{"cron_timezone", "inputs"},
		},
		{
			name:    "inputs alone",
			input:   withInputs,
			present: map[string]any{"inputs": []any{map[string]any{"name": "version", "value": "1.2.3"}}},
			absent:  []string{"cron_timezone", "active"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sent := captureScheduleRequest(t, fullScheduleJSON, func(client *gitlabclient.Client) error {
				_, err := Create(context.Background(), client, tc.input)
				return err
			})
			assertScheduleRequestFields(t, sent, required, nil)
			assertScheduleRequestFields(t, sent, tc.present, tc.absent)
		})
	}
}

// TestPipelineScheduleUpdate_OptionalFields_ReachTheBodyOnlyWhenSupplied
// asserts the same of Update, where every field is optional and the stakes are
// the other way round: an edit that sends a key the caller did not set
// overwrites what the schedule already had, so a description sent as "" would
// erase one and a cron sent empty would be refused. Each field is set alone
// against a body carrying nothing else, which is what tells a handler pairing
// the wrong input with the wrong option from one pairing them correctly.
func TestPipelineScheduleUpdate_OptionalFields_ReachTheBodyOnlyWhenSupplied(t *testing.T) {
	active := true
	base := UpdateInput{ProjectID: "1", ScheduleID: 1}
	every := []string{"description", "ref", "cron", "cron_timezone", "active", "inputs"}

	withDescription := base
	withDescription.Description = "Weekly deploy"
	withRef := base
	withRef.Ref = "release/2026"
	withCron := base
	withCron.Cron = "15 3 * * 2"
	withTimezone := base
	withTimezone.CronTimezone = "Europe/Madrid"
	withActive := base
	withActive.Active = &active
	destroy := true
	withInputs := base
	withInputs.Inputs = []InputObject{{Name: "version", Destroy: &destroy}}

	cases := []struct {
		name    string
		input   UpdateInput
		present map[string]any
	}{
		{name: "nothing set", input: base},
		{name: "description alone", input: withDescription, present: map[string]any{"description": "Weekly deploy"}},
		{name: "ref alone", input: withRef, present: map[string]any{"ref": "release/2026"}},
		{name: "cron alone", input: withCron, present: map[string]any{"cron": "15 3 * * 2"}},
		{name: "cron timezone alone", input: withTimezone, present: map[string]any{"cron_timezone": "Europe/Madrid"}},
		{name: "active alone", input: withActive, present: map[string]any{"active": true}},
		{
			// The null value is client-go's own doing: PipelineInput.Value
			// carries no omitempty, so the key travels whatever the caller
			// set, and GitLab marks inputs[value] required on this route.
			name:    "inputs alone, with a destroy",
			input:   withInputs,
			present: map[string]any{"inputs": []any{map[string]any{"name": "version", "value": nil, "destroy": true}}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sent := captureScheduleRequest(t, fullScheduleJSON, func(client *gitlabclient.Client) error {
				_, err := Update(context.Background(), client, tc.input)
				return err
			})
			absent := make([]string, 0, len(every))
			for _, key := range every {
				if _, set := tc.present[key]; !set {
					absent = append(absent, key)
				}
			}
			assertScheduleRequestFields(t, sent, tc.present, absent)
		})
	}
}

// TestScheduleVariable_VariableType_ReachesTheBodyOnlyWhenSupplied asserts
// that the create and the edit send variable_type exactly when the caller
// named one. GitLab defaults an omitted type to env_var, so a type that never
// leaves the handler silently makes a file variable an environment variable,
// and the mock answered the same variable either way.
func TestScheduleVariable_VariableType_ReachesTheBodyOnlyWhenSupplied(t *testing.T) {
	const reply = `{"key":"SECRET","value":"/tmp/secret","variable_type":"file"}`
	cases := []struct {
		name    string
		call    func(client *gitlabclient.Client) error
		present map[string]any
		absent  []string
	}{
		{
			name: "create with a type",
			call: func(client *gitlabclient.Client) error {
				_, err := CreateVariable(context.Background(), client, CreateVariableInput{
					ProjectID: "1", ScheduleID: 1, Key: "SECRET", Value: "/tmp/secret", VariableType: "file",
				})
				return err
			},
			present: map[string]any{"key": "SECRET", "value": "/tmp/secret", "variable_type": "file"},
		},
		{
			name: "create without a type",
			call: func(client *gitlabclient.Client) error {
				_, err := CreateVariable(context.Background(), client, CreateVariableInput{
					ProjectID: "1", ScheduleID: 1, Key: "SECRET", Value: "/tmp/secret",
				})
				return err
			},
			present: map[string]any{"key": "SECRET", "value": "/tmp/secret"},
			absent:  []string{"variable_type"},
		},
		{
			name: "edit with a type",
			call: func(client *gitlabclient.Client) error {
				_, err := EditVariable(context.Background(), client, EditVariableInput{
					ProjectID: "1", ScheduleID: 1, Key: "SECRET", Value: "/tmp/secret", VariableType: "file",
				})
				return err
			},
			// The key travels in the path rather than the body on an edit.
			present: map[string]any{"value": "/tmp/secret", "variable_type": "file"},
			absent:  []string{"key"},
		},
		{
			name: "edit without a type",
			call: func(client *gitlabclient.Client) error {
				_, err := EditVariable(context.Background(), client, EditVariableInput{
					ProjectID: "1", ScheduleID: 1, Key: "SECRET", Value: "/tmp/secret",
				})
				return err
			},
			present: map[string]any{"value": "/tmp/secret"},
			absent:  []string{"key", "variable_type"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sent := captureScheduleRequest(t, reply, tc.call)
			assertScheduleRequestFields(t, sent, tc.present, tc.absent)
		})
	}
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

// TestScheduleIDRequired_Validation ensures all handlers that require schedule_id
// reject zero and negative values.
func TestScheduleIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const pid = "my/project"

	tests := []struct {
		name string
		fn   func() error
	}{
		{"Get_zero", func() error { _, e := Get(ctx, client, GetInput{ProjectID: pid, ScheduleID: 0}); return e }},
		{"Get_negative", func() error { _, e := Get(ctx, client, GetInput{ProjectID: pid, ScheduleID: -1}); return e }},
		{"Update_zero", func() error { _, e := Update(ctx, client, UpdateInput{ProjectID: pid, ScheduleID: 0}); return e }},
		{"Update_negative", func() error { _, e := Update(ctx, client, UpdateInput{ProjectID: pid, ScheduleID: -3}); return e }},
		{"Delete_zero", func() error { return Delete(ctx, client, DeleteInput{ProjectID: pid, ScheduleID: 0}) }},
		{"Delete_negative", func() error { return Delete(ctx, client, DeleteInput{ProjectID: pid, ScheduleID: -1}) }},
		{"Run_zero", func() error { _, e := Run(ctx, client, RunInput{ProjectID: pid, ScheduleID: 0}); return e }},
		{"Run_negative", func() error { _, e := Run(ctx, client, RunInput{ProjectID: pid, ScheduleID: -5}); return e }},
		{"TakeOwnership_zero", func() error {
			_, e := TakeOwnership(ctx, client, TakeOwnershipInput{ProjectID: pid, ScheduleID: 0})
			return e
		}},
		{"TakeOwnership_negative", func() error {
			_, e := TakeOwnership(ctx, client, TakeOwnershipInput{ProjectID: pid, ScheduleID: -1})
			return e
		}},
		{"CreateVariable_zero", func() error {
			_, e := CreateVariable(ctx, client, CreateVariableInput{ProjectID: pid, ScheduleID: 0, Key: "k", Value: "v"})
			return e
		}},
		{"CreateVariable_negative", func() error {
			_, e := CreateVariable(ctx, client, CreateVariableInput{ProjectID: pid, ScheduleID: -2, Key: "k", Value: "v"})
			return e
		}},
		{"EditVariable_zero", func() error {
			_, e := EditVariable(ctx, client, EditVariableInput{ProjectID: pid, ScheduleID: 0, Key: "k", Value: "v"})
			return e
		}},
		{"EditVariable_negative", func() error {
			_, e := EditVariable(ctx, client, EditVariableInput{ProjectID: pid, ScheduleID: -1, Key: "k", Value: "v"})
			return e
		}},
		{"DeleteVariable_zero", func() error {
			return DeleteVariable(ctx, client, DeleteVariableInput{ProjectID: pid, ScheduleID: 0, Key: "k"})
		}},
		{"DeleteVariable_negative", func() error {
			return DeleteVariable(ctx, client, DeleteVariableInput{ProjectID: pid, ScheduleID: -1, Key: "k"})
		}},
		{"ListTriggeredPipelines_zero", func() error {
			_, e := ListTriggeredPipelines(ctx, client, ListTriggeredPipelinesInput{ProjectID: pid, ScheduleID: 0})
			return e
		}},
		{"ListTriggeredPipelines_negative", func() error {
			_, e := ListTriggeredPipelines(ctx, client, ListTriggeredPipelinesInput{ProjectID: pid, ScheduleID: -1})
			return e
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertContains(t, tt.fn(), "schedule_id")
		})
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpCancelledCtx identifies the err exp cancelled ctx constant used by this package.
const errExpCancelledCtx = "expected error for canceled context"

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// ---------------------------------------------------------------------------
// List — API error
// ---------------------------------------------------------------------------.

// TestPipelineScheduleList_APIError verifies PipelineScheduleList when API error.
func TestPipelineScheduleList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := List(context.Background(), client, ListInput{ProjectID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// Get — API error, missing project_id
// ---------------------------------------------------------------------------.

// TestPipelineScheduleGet_APIError verifies PipelineScheduleGet when API error.
func TestPipelineScheduleGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Get(context.Background(), client, GetInput{ProjectID: "1", ScheduleID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestPipelineScheduleGet_MissingProjectID verifies PipelineScheduleGet when missing project ID.
func TestPipelineScheduleGet_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := Get(context.Background(), client, GetInput{ScheduleID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// Create — API error, with optional fields
// ---------------------------------------------------------------------------.

// TestPipelineScheduleCreate_APIError verifies PipelineScheduleCreate when API error.
func TestPipelineScheduleCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: "1", Description: "d", Ref: "main", Cron: "0 * * * *",
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestPipelineScheduleCreate_StatusErrorBranches verifies create status-specific hints.
func TestPipelineScheduleCreate_StatusErrorBranches(t *testing.T) {
	testCases := []struct {
		name       string
		statusCode int
		wantText   string
	}{
		{name: "bad request", statusCode: http.StatusBadRequest, wantText: "check cron expression"},
		{name: "not found", statusCode: http.StatusNotFound, wantText: "project.get"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, testCase.statusCode, `{"message":"failed"}`)
			}))
			_, err := Create(context.Background(), client, CreateInput{ProjectID: "1", Description: "d", Ref: "main", Cron: "0 * * * *"})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.Contains(err.Error(), testCase.wantText) {
				t.Fatalf("error = %v, want %q", err, testCase.wantText)
			}
		})
	}
}

// TestPipelineScheduleCreate_WithOptionalFields verifies PipelineScheduleCreate when with optional fields.
func TestPipelineScheduleCreate_WithOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/1/pipeline_schedules" {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":5,"description":"Deploy","ref":"main","cron":"0 9 * * 1","cron_timezone":"America/New_York","active":false
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))

	active := false
	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:    "1",
		Description:  "Deploy",
		Ref:          "main",
		Cron:         "0 9 * * 1",
		CronTimezone: "America/New_York",
		Active:       &active,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.CronTimezone != "America/New_York" {
		t.Errorf("CronTimezone = %q, want %q", out.CronTimezone, "America/New_York")
	}
	if out.Active {
		t.Error("Active should be false")
	}
}

// ---------------------------------------------------------------------------
// Update — API error, missing project_id, with optional fields
// ---------------------------------------------------------------------------.

// TestPipelineScheduleUpdate_APIError verifies PipelineScheduleUpdate when API error.
func TestPipelineScheduleUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "1", ScheduleID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestPipelineScheduleUpdate_NotFound verifies update not-found hints.
func TestPipelineScheduleUpdate_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "1", ScheduleID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), hintVerifyScheduleID) {
		t.Fatalf("error = %v, want schedule hint", err)
	}
}

// TestPipelineScheduleUpdate_MissingProjectID verifies PipelineScheduleUpdate when missing project ID.
func TestPipelineScheduleUpdate_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := Update(context.Background(), client, UpdateInput{ScheduleID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestPipelineScheduleUpdate_AllOptionalFields verifies PipelineScheduleUpdate when all optional fields.
func TestPipelineScheduleUpdate_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/1/pipeline_schedules/1" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,"description":"New desc","ref":"develop","cron":"30 2 * * *","cron_timezone":"Europe/Berlin","active":true
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))

	active := true
	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:    "1",
		ScheduleID:   1,
		Description:  "New desc",
		Ref:          "develop",
		Cron:         "30 2 * * *",
		CronTimezone: "Europe/Berlin",
		Active:       &active,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.CronTimezone != "Europe/Berlin" {
		t.Errorf("CronTimezone = %q, want %q", out.CronTimezone, "Europe/Berlin")
	}
	if out.Ref != "develop" {
		t.Errorf("Ref = %q, want %q", out.Ref, "develop")
	}
}

// ---------------------------------------------------------------------------
// Delete — API error, missing project_id
// ---------------------------------------------------------------------------.

// TestPipelineScheduleDelete_APIError verifies PipelineScheduleDelete when API error.
func TestPipelineScheduleDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: "1", ScheduleID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestPipelineScheduleDelete_NotFound verifies delete not-found hints.
func TestPipelineScheduleDelete_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: "1", ScheduleID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), hintVerifyScheduleID) {
		t.Fatalf("error = %v, want schedule hint", err)
	}
}

// TestPipelineScheduleDelete_MissingProjectID verifies PipelineScheduleDelete when missing project ID.
func TestPipelineScheduleDelete_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	err := Delete(context.Background(), client, DeleteInput{ScheduleID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// Run — API error, missing project_id
// ---------------------------------------------------------------------------.

// TestPipelineScheduleRun_APIError verifies PipelineScheduleRun when API error.
func TestPipelineScheduleRun_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Run(context.Background(), client, RunInput{ProjectID: "1", ScheduleID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestPipelineScheduleRun_StatusErrorBranches verifies run status-specific hints.
func TestPipelineScheduleRun_StatusErrorBranches(t *testing.T) {
	testCases := []struct {
		name       string
		statusCode int
		wantText   string
	}{
		{name: "rate limited", statusCode: http.StatusTooManyRequests, wantText: "rate-limited"},
		{name: "not found", statusCode: http.StatusNotFound, wantText: hintVerifyScheduleID},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, testCase.statusCode, `{"message":"failed"}`)
			}))
			_, err := Run(context.Background(), client, RunInput{ProjectID: "1", ScheduleID: 1})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.Contains(err.Error(), testCase.wantText) {
				t.Fatalf("error = %v, want %q", err, testCase.wantText)
			}
		})
	}
}

// TestPipelineScheduleRun_MissingProjectID verifies PipelineScheduleRun when missing project ID.
func TestPipelineScheduleRun_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := Run(context.Background(), client, RunInput{ScheduleID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestPipelineSchedule_RunGetAfterPlayFails verifies that a play GitLab
// accepted, followed by a refetch it refuses, is reported as the refetch
// rather than as the trigger.
//
// Naming the failing step is what a caller needs here and what asserting only
// that an error came back leaves out: the schedule did run, so a message that
// reads like a refused trigger invites a model to trigger it a second time.
func TestPipelineSchedule_RunGetAfterPlayFails(t *testing.T) {
	callCount := 0
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			// Play succeeds
			w.WriteHeader(http.StatusCreated)
			return
		}
		// Get after play fails
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Run(context.Background(), client, RunInput{ProjectID: "1", ScheduleID: 1})
	if err == nil {
		t.Fatal("expected error when get after run fails, got nil")
	}
	assertContains(t, err, "get pipeline schedule after run")
	if callCount != 2 {
		t.Errorf("GitLab was called %d time(s), want the play and then the refetch", callCount)
	}
}

// ---------------------------------------------------------------------------
// TakeOwnership — API error, canceled context
// ---------------------------------------------------------------------------.

// TestTakeOwnership_APIError verifies TakeOwnership when API error.
func TestTakeOwnership_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := TakeOwnership(context.Background(), client, TakeOwnershipInput{ProjectID: "1", ScheduleID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestTakeOwnership_CancelledContext verifies TakeOwnership when cancelled context.
func TestTakeOwnership_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := TakeOwnership(ctx, client, TakeOwnershipInput{ProjectID: "1", ScheduleID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// CreateVariable — API error, missing fields, canceled context
// ---------------------------------------------------------------------------.

// TestCreateVariable_APIError verifies CreateVariable when API error.
func TestCreateVariable_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := CreateVariable(context.Background(), client, CreateVariableInput{
		ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V",
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreateVariable_BadRequest verifies invalid variable key hints.
func TestCreateVariable_BadRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"bad key"}`)
	}))
	_, err := CreateVariable(context.Background(), client, CreateVariableInput{ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), "variable key must match") {
		t.Fatalf("error = %v, want variable key hint", err)
	}
}

// TestCreateVariable_MissingProjectID verifies CreateVariable when missing project ID.
func TestCreateVariable_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := CreateVariable(context.Background(), client, CreateVariableInput{
		ScheduleID: 1, Key: "K", Value: "V",
	})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestCreateVariable_ZeroScheduleID verifies CreateVariable when zero schedule ID.
func TestCreateVariable_ZeroScheduleID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := CreateVariable(context.Background(), client, CreateVariableInput{
		ProjectID: "1", Key: "K", Value: "V",
	})
	if err == nil {
		t.Fatal("expected error for zero schedule_id")
	}
}

// TestCreateVariable_CancelledContext verifies CreateVariable when cancelled context.
func TestCreateVariable_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := CreateVariable(ctx, client, CreateVariableInput{
		ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V",
	})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestCreateVariable_WithVariableType verifies CreateVariable when with variable type.
func TestCreateVariable_WithVariableType(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/1/pipeline_schedules/1/variables" {
			testutil.RespondJSON(w, http.StatusCreated, `{"key":"SECRET","value":"/tmp/secret","variable_type":"file"}`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := CreateVariable(context.Background(), client, CreateVariableInput{
		ProjectID: "1", ScheduleID: 1, Key: "SECRET", Value: "/tmp/secret", VariableType: "file",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.VariableType != "file" {
		t.Errorf("VariableType = %q, want %q", out.VariableType, "file")
	}
}

// ---------------------------------------------------------------------------
// EditVariable — API error, missing fields, canceled context
// ---------------------------------------------------------------------------.

// TestEditVariable_APIError verifies EditVariable when API error.
func TestEditVariable_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := EditVariable(context.Background(), client, EditVariableInput{
		ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V",
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestEditVariable_MissingProjectID verifies EditVariable when missing project ID.
func TestEditVariable_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := EditVariable(context.Background(), client, EditVariableInput{
		ScheduleID: 1, Key: "K", Value: "V",
	})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestEditVariable_ZeroScheduleID verifies EditVariable when zero schedule ID.
func TestEditVariable_ZeroScheduleID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := EditVariable(context.Background(), client, EditVariableInput{
		ProjectID: "1", Key: "K", Value: "V",
	})
	if err == nil {
		t.Fatal("expected error for zero schedule_id")
	}
}

// TestEditVariable_MissingValue verifies EditVariable when missing value.
func TestEditVariable_MissingValue(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := EditVariable(context.Background(), client, EditVariableInput{
		ProjectID: "1", ScheduleID: 1, Key: "K",
	})
	if err == nil {
		t.Fatal("expected error for missing value")
	}
}

// TestEditVariable_CancelledContext verifies EditVariable when cancelled context.
func TestEditVariable_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := EditVariable(ctx, client, EditVariableInput{
		ProjectID: "1", ScheduleID: 1, Key: "K", Value: "V",
	})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestEditVariable_WithVariableType verifies EditVariable when with variable type.
func TestEditVariable_WithVariableType(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/1/pipeline_schedules/1/variables/SECRET" {
			testutil.RespondJSON(w, http.StatusOK, `{"key":"SECRET","value":"new-val","variable_type":"file"}`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := EditVariable(context.Background(), client, EditVariableInput{
		ProjectID: "1", ScheduleID: 1, Key: "SECRET", Value: "new-val", VariableType: "file",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.VariableType != "file" {
		t.Errorf("VariableType = %q, want %q", out.VariableType, "file")
	}
}

// ---------------------------------------------------------------------------
// DeleteVariable — missing project_id, zero schedule_id, canceled context
// ---------------------------------------------------------------------------.

// TestDeleteVariable_MissingProjectID verifies DeleteVariable when missing project ID.
func TestDeleteVariable_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	err := DeleteVariable(context.Background(), client, DeleteVariableInput{
		ScheduleID: 1, Key: "K",
	})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestDeleteVariable_ZeroScheduleID verifies DeleteVariable when zero schedule ID.
func TestDeleteVariable_ZeroScheduleID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	err := DeleteVariable(context.Background(), client, DeleteVariableInput{
		ProjectID: "1", Key: "K",
	})
	if err == nil {
		t.Fatal("expected error for zero schedule_id")
	}
}

// TestDeleteVariable_CancelledContext verifies DeleteVariable when cancelled context.
func TestDeleteVariable_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := DeleteVariable(ctx, client, DeleteVariableInput{
		ProjectID: "1", ScheduleID: 1, Key: "K",
	})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// ListTriggeredPipelines — API error, canceled context
// ---------------------------------------------------------------------------.

// TestListTriggeredPipelines_APIError verifies ListTriggeredPipelines when API error.
func TestListTriggeredPipelines_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := ListTriggeredPipelines(context.Background(), client, ListTriggeredPipelinesInput{
		ProjectID: "1", ScheduleID: 1,
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestListTriggeredPipelines_CancelledContext verifies ListTriggeredPipelines when cancelled context.
func TestListTriggeredPipelines_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListTriggeredPipelines(ctx, client, ListTriggeredPipelinesInput{
		ProjectID: "1", ScheduleID: 1,
	})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestListTriggeredPipelines_WithPagination verifies ListTriggeredPipelines when with pagination.
func TestListTriggeredPipelines_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/1/pipeline_schedules/1/pipelines" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":100,"iid":10,"ref":"main","sha":"abc","status":"success","source":"schedule","web_url":"https://example.com/p/100"},
				{"id":101,"iid":11,"ref":"main","sha":"def","status":"failed","source":"schedule","web_url":"https://example.com/p/101"}
			]`, testutil.PaginationHeaders{Page: "2", PerPage: "2", Total: "5", TotalPages: "3", NextPage: "3", PrevPage: "1"})
			return
		}
		http.NotFound(w, r)
	}))
	out, err := ListTriggeredPipelines(context.Background(), client, ListTriggeredPipelinesInput{
		ProjectID: "1", ScheduleID: 1,
		Page: 2, PerPage: 2,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Pipelines) != 2 {
		t.Fatalf("len(Pipelines) = %d, want 2", len(out.Pipelines))
	}
	if out.Pagination.TotalPages != 3 {
		t.Errorf("TotalPages = %d, want 3", out.Pagination.TotalPages)
	}
}

// TestListTriggeredPipelines_Sort_IsForwardedWithoutAnOrderBy verifies the
// one ordering field the triggered pipelines list keeps reaches GitLab: GET
// /projects/:id/pipeline_schedules/:pipeline_schedule_id/pipelines declares
// sort, asc or desc (lib/api/ci/pipeline_schedules.rb:107), and no order_by,
// so the request carries the direction and nothing to order by.
func TestListTriggeredPipelines_Sort_IsForwardedWithoutAnOrderBy(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/1/pipeline_schedules/1/pipelines" {
			q := r.URL.Query()
			if q.Get("sort") != "desc" || q.Has("order_by") {
				t.Errorf("query = %q, want sort=desc and no order_by", r.URL.RawQuery)
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
			return
		}
		http.NotFound(w, r)
	}))
	if _, err := ListTriggeredPipelines(context.Background(), client, ListTriggeredPipelinesInput{ProjectID: "1", ScheduleID: 1, Sort: "desc"}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown: the whole card, variables and inputs included
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_AllFields checks the whole card of a schedule
// GitLab answered in full, the variables and inputs included: a reader
// deciding whether to run a schedule needs to know which are set, and the card
// used to show neither. The values never appear, since a schedule variable may
// be a secret.
//
// It was called TestToOutput_AllOptionalFields, which named the SDK converter
// this body never calls, so a reader counting what covers toOutput counted
// this.
func TestFormatOutputMarkdown_AllFields(t *testing.T) {
	out := FormatOutputMarkdown(Output{
		ID:           1,
		Description:  "Nightly",
		Ref:          "main",
		Cron:         "0 1 * * *",
		CronTimezone: "UTC",
		Active:       true,
		Owner:        &OwnerOutput{Username: "admin", WebURL: "https://gitlab.example.com/admin"},
		LastPipeline: &LastPipelineOutput{ID: 99, Status: "success"},
		Variables:    []VariableObject{{Key: "DEPLOY_TOKEN", Value: "s3cret", VariableType: "env_var"}, {Key: "CONFIG", Value: "x", VariableType: "file"}},
		Inputs:       []ScheduleInputOutput{{Name: "environment", Value: "staging"}},
		NextRunAt:    "2026-03-08T01:00:00Z",
		CreatedAt:    "2026-01-01T00:00:00Z",
		UpdatedAt:    "2026-03-07T12:00:00Z",
	})
	want := "## Pipeline Schedule #1\n\n" +
		"- **Description**: Nightly\n" +
		"- **Ref**: main\n" +
		"- **Cron**: `0 1 * * *`\n" +
		"- **Timezone**: UTC\n" +
		"- **Active**: ✅\n" +
		"- **Next Run**: 8 Mar 2026 01:00 UTC\n" +
		"- **Owner**: [@admin](https://gitlab.example.com/admin)\n" +
		"- **Last Pipeline**: #99 (success)\n" +
		"- **Variables**: DEPLOY_TOKEN (env_var), CONFIG (file)\n" +
		"- **Inputs**: environment\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Updated**: 7 Mar 2026 12:00 UTC\n" +
		scheduleCardHints
	if out != want {
		t.Errorf("FormatOutputMarkdown(all fields)\n got %q\nwant %q", out, want)
	}
	if strings.Contains(out, "s3cret") {
		t.Errorf("a schedule variable's value reached the Markdown:\n%s", out)
	}
}

// scheduleCardHints is the guidance section a schedule card closes with.
const scheduleCardHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'pipeline.schedule_update' to change this schedule\n" +
	"- Use action 'pipeline.schedule_run' to trigger it now\n" +
	"- Use action 'pipeline.schedule_delete' to remove it\n"

// ---------------------------------------------------------------------------
// FormatOutputMarkdown
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_ZeroID verifies FormatOutputMarkdown when zero ID.
func TestFormatOutputMarkdown_ZeroID(t *testing.T) {
	md := FormatOutputMarkdown(Output{})
	if md != "" {
		t.Errorf("expected empty string for zero ID, got %q", md)
	}
}

// TestFormatOutputMarkdown_MinimalFields checks that a schedule GitLab said
// little about renders only the rows it answered: no label stands without a
// value.
func TestFormatOutputMarkdown_MinimalFields(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		ID:          5,
		Description: "Weekly",
		Ref:         "develop",
		Cron:        "0 9 * * 1",
		Active:      false,
	})
	want := "## Pipeline Schedule #5\n\n" +
		"- **Description**: Weekly\n" +
		"- **Ref**: develop\n" +
		"- **Cron**: `0 9 * * 1`\n" +
		"- **Active**: ❌\n" +
		scheduleCardHints
	if md != want {
		t.Errorf("FormatOutputMarkdown(minimal)\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_WithSchedules verifies FormatListMarkdown when with schedules.
func TestFormatListMarkdown_WithSchedules(t *testing.T) {
	out := ListOutput{
		Schedules: []Output{
			{ID: 1, Description: "Nightly", Ref: "main", Cron: "0 1 * * *", Active: true, Owner: &OwnerOutput{Username: "admin"}},
			{ID: 2, Description: "Weekly", Ref: "develop", Cron: "0 9 * * 1", Active: false, Owner: &OwnerOutput{Username: "user1"}},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}
	// The table carries no link, so the footer carries no instruction to keep
	// links the reader cannot see.
	want := "## Pipeline Schedules (2)\n\n" +
		"| ID | Description | Ref | Cron | Active | Owner |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | Nightly | main | `0 1 * * *` | ✅ | @admin |\n" +
		"| 2 | Weekly | develop | `0 9 * * 1` | ❌ | @user1 |\n" +
		"\nPage 1 of 1 | 2 items total | 20 per page\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'pipeline.schedule_get' to see one schedule in full\n" +
		"- Use action 'pipeline.schedule_create' to add a schedule\n"
	if got := FormatListMarkdown(out); got != want {
		t.Errorf("FormatListMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestFormatListMarkdown_Empty checks that an empty page is the one sentence
// and nothing else.
func TestFormatListMarkdown_Empty(t *testing.T) {
	const want = "No pipeline schedules found.\n"
	if got := FormatListMarkdown(ListOutput{}); got != want {
		t.Errorf("FormatListMarkdown(empty)\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatVariableMarkdown
// ---------------------------------------------------------------------------.

// variableCardHints is the guidance section a schedule variable closes with.
const variableCardHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'pipeline.schedule_edit_variable' to change this variable\n" +
	"- Use action 'pipeline.schedule_delete_variable' to remove it\n"

// TestFormatVariableMarkdown_WithType checks the whole card of one schedule
// variable.
func TestFormatVariableMarkdown_WithType(t *testing.T) {
	md := FormatVariableMarkdown(VariableOutput{Key: "MY_VAR", Value: "hello", VariableType: "env_var", Raw: true})
	want := "## Pipeline Schedule Variable\n\n" +
		"- **Key**: MY_VAR\n" +
		"- **Value**: hello\n" +
		"- **Type**: env_var\n" +
		"- **Raw (not expanded)**: " + toolutil.BoolEmoji(true) + "\n" +
		variableCardHints
	if md != want {
		t.Errorf("FormatVariableMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatVariableMarkdown_WithoutType checks that a variable GitLab sent no
// type for shows no row rather than a label with nothing after it.
func TestFormatVariableMarkdown_WithoutType(t *testing.T) {
	md := FormatVariableMarkdown(VariableOutput{Key: "K", Value: "V"})
	want := "## Pipeline Schedule Variable\n\n" +
		"- **Key**: K\n" +
		"- **Value**: V\n" +
		"- **Raw (not expanded)**: " + toolutil.BoolEmoji(false) + "\n" +
		variableCardHints
	if md != want {
		t.Errorf("FormatVariableMarkdown(no type)\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatTriggeredPipelinesMarkdown
// ---------------------------------------------------------------------------.

// TestFormatTriggeredPipelinesMarkdown_WithData verifies FormatTriggeredPipelinesMarkdown when with data.
func TestFormatTriggeredPipelinesMarkdown_WithData(t *testing.T) {
	out := TriggeredPipelinesListOutput{
		Pipelines: []TriggeredPipelineOutput{
			{ID: 100, IID: 10, Ref: "main", SHA: "abc", Status: "success", Source: "schedule", WebURL: "https://example.com/100"},
			{ID: 101, IID: 11, Ref: "main", SHA: "def", Status: "failed", Source: "schedule", WebURL: "https://example.com/101"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}
	// The status carries the glyph every pipeline row in the tree shows, which
	// this table was the one place not to.
	want := "## Triggered Pipelines (2)\n\n" +
		"| ID | IID | Ref | Status | Source |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| [#100](https://example.com/100) | 10 | main | ✅ success | schedule |\n" +
		"| [#101](https://example.com/101) | 11 | main | ❌ failed | schedule |\n" +
		"\nPage 1 of 1 | 2 items total | 20 per page\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- When presenting these results, always include the clickable links from the table so the user can navigate to GitLab\n" +
		"- Use action 'pipeline.get' to see one pipeline in full\n" +
		"- Use action 'pipeline.schedule_list' to see the schedules of this project\n"
	if got := FormatTriggeredPipelinesMarkdown(out); got != want {
		t.Errorf("FormatTriggeredPipelinesMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestMarkdownCells_WhatGitLabDidNotSend_WritesNothingInItsPlace holds the
// cells that have to say nothing when GitLab said nothing: a pipeline with no
// status writes an empty status cell rather than a glyph beside a blank, a
// schedule variable with no type is named alone rather than with an empty
// parenthesis after it, and a schedule whose owner GitLab did not send writes
// an empty owner cell rather than a bare "@".
func TestMarkdownCells_WhatGitLabDidNotSend_WritesNothingInItsPlace(t *testing.T) {
	t.Run("schedule with no owner", func(t *testing.T) {
		got := FormatListMarkdown(ListOutput{
			Schedules: []Output{{ID: 7, Description: "Orphaned", Ref: "main", Cron: "0 3 * * *", Active: true}},
		})
		const row = "| 7 | Orphaned | main | `0 3 * * *` | ✅ |  |\n"
		if !strings.Contains(got, row) {
			t.Errorf("FormatListMarkdown() missing %q:\n%s", row, got)
		}
	})
	t.Run("pipeline with no status", func(t *testing.T) {
		got := FormatTriggeredPipelinesMarkdown(TriggeredPipelinesListOutput{
			Pipelines: []TriggeredPipelineOutput{{ID: 100, IID: 10, Ref: "main", Source: "schedule", WebURL: "https://example.com/100"}},
		})
		const row = "| [#100](https://example.com/100) | 10 | main |  | schedule |\n"
		if !strings.Contains(got, row) {
			t.Errorf("FormatTriggeredPipelinesMarkdown() missing %q:\n%s", row, got)
		}
	})
	t.Run("variable with no type", func(t *testing.T) {
		got := variableKeySummary([]VariableObject{{Key: "PLAIN"}, {Key: "TYPED", VariableType: "file"}})
		if want := "PLAIN, TYPED (file)"; got != want {
			t.Errorf("variableKeySummary() = %q, want %q", got, want)
		}
	})
}

// TestFormatTriggeredPipelinesMarkdown_Empty checks that an empty page is the
// one sentence and nothing else.
func TestFormatTriggeredPipelinesMarkdown_Empty(t *testing.T) {
	const want = "No triggered pipelines found.\n"
	if got := FormatTriggeredPipelinesMarkdown(TriggeredPipelinesListOutput{}); got != want {
		t.Errorf("FormatTriggeredPipelinesMarkdown(empty)\n got %q\nwant %q", got, want)
	}
}

// TestPipelineScheduleGet_WithTimestamps holds the three timestamps a get
// publishes to the three the response carried, each a different instant. They go
// through the != nil branches of toOutput, and each has to land on its own field:
// asserting they are merely non-empty left a converter that reads created_at into
// updated_at passing.
func TestPipelineScheduleGet_WithTimestamps(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testPathSchedule1 && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,"description":"Nightly","ref":"main","cron":"0 1 * * *",
				"cron_timezone":"UTC","active":true,"owner":{"username":"admin"},
				"next_run_at":"2026-06-15T01:00:00Z",
				"created_at":"2026-01-10T08:00:00Z",
				"updated_at":"2026-03-20T12:00:00Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "123", ScheduleID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.NextRunAt != "2026-06-15T01:00:00Z" {
		t.Errorf("NextRunAt = %q, want 2026-06-15T01:00:00Z", out.NextRunAt)
	}
	if out.CreatedAt != "2026-01-10T08:00:00Z" {
		t.Errorf("CreatedAt = %q, want 2026-01-10T08:00:00Z", out.CreatedAt)
	}
	if out.UpdatedAt != "2026-03-20T12:00:00Z" {
		t.Errorf("UpdatedAt = %q, want 2026-03-20T12:00:00Z", out.UpdatedAt)
	}
}

// pathArgCases are the variable keys the edit and delete tests below pass:
// the forms with a "." or ".." segment, which the handlers refuse, each with
// the segment the refusal must report, and a key with a dot inside a segment,
// which they send and which has none. client-go places the key into the
// request path without escaping it.
var pathArgCases = []struct {
	name    string
	value   string
	segment string
}{
	{"dot dot between names", "a/../b", `".."`},
	{"bare dot dot", "..", `".."`},
	{"bare dot", ".", `"."`},
	{"encoded dot dot", "%2e%2e", `".." once its percent-encoding is undone`},
	{"dot between names", "x/./y", `"."`},
	{"dot inside a segment", "v1.2", ""},
}

// assertPathArgOutcome checks what a handler did with one of [pathArgCases]:
// a key with a segment to report returns the whole refusal of key under
// operation naming that segment and sends nothing, and any other key is sent
// once.
func assertPathArgOutcome(t *testing.T, err error, operation, segment string, requests int) {
	t.Helper()
	if segment == "" {
		if err != nil {
			t.Fatalf("%s with a key that has a dot inside a segment = %v, want it sent", operation, err)
		}
		if requests != 1 {
			t.Errorf("%s sent %d requests, want 1", operation, requests)
		}
		return
	}
	if err == nil {
		t.Fatalf("%s accepted a key with a dot segment, want a refusal", operation)
	}
	want := operation + ": key has the segment " + segment +
		`; pass a value with no "." or ".." segment, written plainly or percent-encoded`
	if got := err.Error(); got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	if requests != 0 {
		t.Errorf("%s sent %d requests for a refused key, want none", operation, requests)
	}
}

// TestEditVariable_DotSegmentKey_IsRefused asserts that a variable key with a
// "." or ".." segment is refused before any request is sent, with an error
// that names key, and that a key with a dot inside a segment is sent.
func TestEditVariable_DotSegmentKey_IsRefused(t *testing.T) {
	for _, tc := range pathArgCases {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordQueries(t, `{"key":"v1.2","value":"staging","variable_type":"env_var"}`)
			_, err := EditVariable(t.Context(), client, EditVariableInput{ProjectID: "42", ScheduleID: 1, Key: tc.value, Value: "staging"})
			assertPathArgOutcome(t, err, "edit_pipeline_schedule_variable", tc.segment, recorder.Requests())
		})
	}
}

// TestDeleteVariable_DotSegmentKey_IsRefused asserts the same check on the
// delete route, which also places the key into the request path without
// escaping it.
func TestDeleteVariable_DotSegmentKey_IsRefused(t *testing.T) {
	for _, tc := range pathArgCases {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordQueries(t, `{"key":"v1.2","value":"staging","variable_type":"env_var"}`)
			err := DeleteVariable(t.Context(), client, DeleteVariableInput{ProjectID: "42", ScheduleID: 1, Key: tc.value})
			assertPathArgOutcome(t, err, "delete_pipeline_schedule_variable", tc.segment, recorder.Requests())
		})
	}
}

// keyEncodings are keys with a byte a request path segment cannot carry as
// it is, each with the exact form it must reach the path in: percent-encoded
// as one segment, a "/" included. The last case has no such byte and must
// reach the path unchanged.
var keyEncodings = []struct {
	name    string
	key     string
	escaped string
}{
	{"a space", "my key", "my%20key"},
	{"a non-ASCII byte", "clé", "cl%C3%A9"},
	{"a slash", "a/b", "a%2Fb"},
	{"a percent sign", "100%", "100%25"},
	{"no byte to escape", "DEPLOY_ENV", "DEPLOY_ENV"},
}

// assertKeyPath checks that exactly one request reached the recorder and
// that its path is the schedule variable route for the escaped key, with the
// full-path project_id still one escaped segment.
func assertKeyPath(t *testing.T, recorder *testutil.QueryRecorder, escaped string) {
	t.Helper()
	if recorder.Requests() != 1 {
		t.Fatalf("sent %d requests, want 1", recorder.Requests())
	}
	if got, want := recorder.Path(), "/api/v4/projects/group%2Fproj/pipeline_schedules/3/variables/"+escaped; got != want {
		t.Errorf("request path = %q, want %q", got, want)
	}
}

// TestEditVariable_Key_IsEscapedAsOneSegment asserts the exact path the edit
// route is requested at: the key is percent-encoded as one path segment, a
// "/" in it included, the full-path project_id stays one escaped segment, and
// a key with no byte to escape is sent unchanged. client-go places the key
// into the request path as given, so the handler escapes it first.
func TestEditVariable_Key_IsEscapedAsOneSegment(t *testing.T) {
	for _, tc := range keyEncodings {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordQueries(t, `{"key":"DEPLOY_ENV","value":"staging","variable_type":"env_var"}`)
			if _, err := EditVariable(t.Context(), client, EditVariableInput{ProjectID: "group/proj", ScheduleID: 3, Key: tc.key, Value: "staging"}); err != nil {
				t.Fatalf("EditVariable(%q) = %v, want it sent", tc.key, err)
			}
			assertKeyPath(t, recorder, tc.escaped)
		})
	}
}

// TestGetVariable_Success_ReadsTheVariableWithItsValue holds the read of one
// schedule variable to GET /projects/:id/pipeline_schedules/:id/variables/
// :key and its output to every key the entity sends for it.
func TestGetVariable_Success_ReadsTheVariableWithItsValue(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/42/pipeline_schedules/7/variables/DEPLOY_ENV", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"key":"DEPLOY_ENV","value":"staging","variable_type":"file","raw":true}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetVariable(t.Context(), client, GetVariableInput{ProjectID: "42", ScheduleID: 7, Key: "DEPLOY_ENV"})
	if err != nil {
		t.Fatalf("GetVariable() error: %v", err)
	}
	if out.Key != "DEPLOY_ENV" || out.Value != "staging" || out.VariableType != "file" || !out.Raw {
		t.Errorf("output = %+v, want DEPLOY_ENV=staging, a raw file variable", out)
	}
}

// TestGetVariable_Key_IsEscapedAsOneSegment asserts the read escapes the key
// as one path segment, as the edit and the delete do.
func TestGetVariable_Key_IsEscapedAsOneSegment(t *testing.T) {
	for _, tc := range keyEncodings {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordQueries(t, `{"key":"DEPLOY_ENV","value":"staging","variable_type":"env_var"}`)
			if _, err := GetVariable(t.Context(), client, GetVariableInput{ProjectID: "group/proj", ScheduleID: 3, Key: tc.key}); err != nil {
				t.Fatalf("GetVariable(%q) = %v, want it sent", tc.key, err)
			}
			assertKeyPath(t, recorder, tc.escaped)
		})
	}
}

// TestGetVariable_DotSegmentKey_IsRefused asserts the read refuses a key that
// is a dot segment before any request, as the edit and the delete do.
func TestGetVariable_DotSegmentKey_IsRefused(t *testing.T) {
	for _, tc := range pathArgCases {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordQueries(t, `{"key":"v1.2","value":"staging","variable_type":"env_var"}`)
			_, err := GetVariable(t.Context(), client, GetVariableInput{ProjectID: "42", ScheduleID: 1, Key: tc.value})
			assertPathArgOutcome(t, err, opGetScheduleVariable, tc.segment, recorder.Requests())
		})
	}
}

// TestGetVariable_MissingArguments_SendNothing verifies each required
// argument is refused, by name, before any request.
func TestGetVariable_MissingArguments_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	tests := []struct {
		name  string
		input GetVariableInput
		want  string
	}{
		{name: "project_id", input: GetVariableInput{ScheduleID: 1, Key: "K"}, want: "project_id"},
		{name: "schedule_id", input: GetVariableInput{ProjectID: "42", Key: "K"}, want: "schedule_id"},
		{name: "key", input: GetVariableInput{ProjectID: "42", ScheduleID: 1}, want: "key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := GetVariable(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
}

// TestGetVariable_Refusals_CarryTheirHints drives the read against the
// refusals it names a hint for.
func TestGetVariable_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		status int
		want   string
	}{
		{name: "not the owner", status: http.StatusForbidden, want: "Maintainer role"},
		{name: "unknown key", status: http.StatusNotFound, want: "pipeline.schedule_get"},
		{name: "server error", status: http.StatusInternalServerError, want: opGetScheduleVariable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := GetVariable(t.Context(), client, GetVariableInput{ProjectID: "42", ScheduleID: 1, Key: "K"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to say %q", err, tt.want)
			}
		})
	}
}

// TestGetVariable_RequestNotBuilt_EndsTheRead verifies a request the client
// refuses to build ends the read with that error under its operation, the
// read's one request being the refused one.
func TestGetVariable_RequestNotBuilt_EndsTheRead(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := GetVariable(t.Context(), client, GetVariableInput{ProjectID: "42", ScheduleID: 1, Key: "K"})
	refused.AssertOnly(t, err, http.MethodGet, "/api/v4/projects/42/pipeline_schedules/1/variables/K")
	if err == nil || !strings.HasPrefix(err.Error(), opGetScheduleVariable+":") {
		t.Errorf("error = %v, want it under %q", err, opGetScheduleVariable)
	}
}

// TestGetVariable_Request_CarriesTheHandlersContext proves the read sends its
// request with the caller's context, and that a context already cancelled
// sends nothing.
func TestGetVariable_Request_CarriesTheHandlersContext(t *testing.T) {
	t.Run("cancelled in flight", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `{"key":"K","value":"V"}`)
		})
		if _, err := GetVariable(ctx, client, GetVariableInput{ProjectID: "42", ScheduleID: 1, Key: "K"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
		}
	})
	t.Run("cancelled before", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		if _, err := GetVariable(testutil.CancelledCtx(t), client, GetVariableInput{ProjectID: "42", ScheduleID: 1, Key: "K"}); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	})
}

// TestPipelineScheduleGet_UndecodableLastPipeline_ReturnsError verifies that
// a captured last pipeline the reader cannot hold is an error rather than a
// schedule whose last pipeline silently loses the keys client-go leaves out.
// client-go decodes the answer, since gl.LastPipeline models no iid.
func TestPipelineScheduleGet_UndecodableLastPipeline_ReturnsError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"last_pipeline":{"id":99,"iid":"seventeen"}}`)
	}))
	if _, err := Get(t.Context(), client, GetInput{ProjectID: "123", ScheduleID: 1}); err == nil {
		t.Fatal("Get() error = nil, want the undecodable last pipeline refused")
	}
}

// TestDeleteVariable_Key_IsEscapedAsOneSegment asserts the same on the delete
// route.
func TestDeleteVariable_Key_IsEscapedAsOneSegment(t *testing.T) {
	for _, tc := range keyEncodings {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordQueries(t, `{"key":"DEPLOY_ENV","value":"staging","variable_type":"env_var"}`)
			if err := DeleteVariable(t.Context(), client, DeleteVariableInput{ProjectID: "group/proj", ScheduleID: 3, Key: tc.key}); err != nil {
				t.Fatalf("DeleteVariable(%q) = %v, want it sent", tc.key, err)
			}
			assertKeyPath(t, recorder, tc.escaped)
		})
	}
}
