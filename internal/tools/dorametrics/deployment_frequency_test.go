// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// deployment_frequency_test.go covers the read of a project's deployment
// frequency, GET /projects/:id/analytics/deployment_frequency: the query it
// sends, the buckets it publishes, the inputs it refuses before any request,
// the correction each refusal of GitLab's points at, and its Markdown.
package dorametrics

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// deploymentFrequencyPath is the route a project addressed by its path is sent to.
const deploymentFrequencyPath = "/api/v4/projects/group%2Fapp/analytics/deployment_frequency"

// TestGetDeploymentFrequency_SendsEveryParam_PublishesTheBuckets asserts the
// handler escapes the project into the path, sends each of the four query
// params GitLab declares as the caller gave it (a date read as midnight UTC),
// and publishes every bucket GitLab answered with.
func TestGetDeploymentFrequency_SendsEveryParam_PublishesTheBuckets(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodGet)
		if r.URL.EscapedPath() != deploymentFrequencyPath {
			t.Errorf("path = %q, want %q", r.URL.EscapedPath(), deploymentFrequencyPath)
		}
		wantQuery := url.Values{
			"environment": {"production"},
			"from":        {"2026-01-01T00:00:00Z"},
			"to":          {"2026-01-03T12:30:00Z"},
			"interval":    {"daily"},
		}
		if got := r.URL.Query(); !reflect.DeepEqual(got, wantQuery) {
			t.Errorf("query = %v, want %v", got, wantQuery)
		}
		testutil.RespondJSON(w, http.StatusOK,
			`[{"value":2,"from":"2026-01-01","to":"2026-01-02"},{"value":1,"from":"2026-01-02","to":"2026-01-03"}]`)
	}))

	out, err := GetDeploymentFrequency(t.Context(), client, DeploymentFrequencyInput{
		ProjectID: "group/app", Environment: "production",
		From: "2026-01-01", To: "2026-01-03T12:30:00Z", Interval: "daily",
	})
	if err != nil {
		t.Fatalf("GetDeploymentFrequency() error: %v", err)
	}
	want := []DeploymentFrequencyOutput{
		{Value: 2, From: "2026-01-01", To: "2026-01-02"},
		{Value: 1, From: "2026-01-02", To: "2026-01-03"},
	}
	if !reflect.DeepEqual(out.Frequencies, want) {
		t.Errorf("frequencies = %+v, want %+v", out.Frequencies, want)
	}
}

// TestGetDeploymentFrequency_OptionalParamsLeftOut_AreNotSent asserts that a
// call naming neither to nor interval sends neither, so GitLab applies its
// own defaults (now and all) rather than an empty value it would refuse.
func TestGetDeploymentFrequency_OptionalParamsLeftOut_AreNotSent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wantQuery := url.Values{"environment": {"staging"}, "from": {"2026-02-01T08:00:00Z"}}
		if got := r.URL.Query(); !reflect.DeepEqual(got, wantQuery) {
			t.Errorf("query = %v, want %v, with to and interval left out", got, wantQuery)
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"value":0,"from":"2026-02-01","to":"2026-03-01"}]`)
	}))

	out, err := GetDeploymentFrequency(t.Context(), client, DeploymentFrequencyInput{
		ProjectID: "42", Environment: "staging", From: "2026-02-01T08:00:00Z",
	})
	if err != nil {
		t.Fatalf("GetDeploymentFrequency() error: %v", err)
	}
	if len(out.Frequencies) != 1 || out.Frequencies[0].Value != 0 {
		t.Errorf("frequencies = %+v, want the one zero bucket interval=all answers", out.Frequencies)
	}
}

// TestGetDeploymentFrequency_EmptyAnswer_IsAnEmptyList asserts that a window
// GitLab counts nothing in is published as an empty list, never as null,
// whether GitLab answered an empty array or null.
func TestGetDeploymentFrequency_EmptyAnswer_IsAnEmptyList(t *testing.T) {
	for _, body := range []string{`[]`, `null`} {
		t.Run(body, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, body)
			}))

			out, err := GetDeploymentFrequency(t.Context(), client, DeploymentFrequencyInput{
				ProjectID: "42", Environment: "production", From: "2026-01-01", Interval: "daily",
			})
			if err != nil {
				t.Fatalf("GetDeploymentFrequency() error: %v", err)
			}
			if out.Frequencies == nil || len(out.Frequencies) != 0 {
				t.Errorf("frequencies = %#v, want an empty non-nil list", out.Frequencies)
			}
		})
	}
}

// TestGetDeploymentFrequency_InvalidInput_IsRefusedBeforeAnyRequest asserts
// each required input left out, and each window bound that is not a date or
// timestamp, is refused naming the parameter, with no request sent.
func TestGetDeploymentFrequency_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	valid := DeploymentFrequencyInput{ProjectID: "42", Environment: "production", From: "2026-01-01"}
	cases := []struct {
		name   string
		mutate func(*DeploymentFrequencyInput)
		want   string
	}{
		{"missing project_id", func(in *DeploymentFrequencyInput) { in.ProjectID = "" }, "project_id"},
		{"missing environment", func(in *DeploymentFrequencyInput) { in.Environment = "" }, "environment"},
		{"missing from", func(in *DeploymentFrequencyInput) { in.From = "" }, "from"},
		{"unreadable from", func(in *DeploymentFrequencyInput) { in.From = "last week" }, "from must be"},
		{"unreadable to", func(in *DeploymentFrequencyInput) { in.To = "tomorrow" }, "to must be"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			in := valid
			tc.mutate(&in)
			_, err := GetDeploymentFrequency(t.Context(), client, in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// TestGetDeploymentFrequency_Refusals_NameTheirCorrection asserts each
// refusal GitLab answers with carries the correction it points at: the window
// and interval rules for a 400, the license and role for a permission
// refusal, and the project lookup for a 404.
func TestGetDeploymentFrequency_Refusals_NameTheirCorrection(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"window too long", http.StatusBadRequest, `{"message":"400 Bad request - Date range is greater than 91 days"}`, "within three months (91 days)"},
		{"no license", http.StatusForbidden, `{"message":"403 Forbidden"}`, "Ultimate license and at least the Reporter role"},
		{"no project", http.StatusNotFound, `{"message":"404 Project Not Found"}`, "verify project_id with project.get"},
		{"server error", http.StatusInternalServerError, `{"message":"500 Internal Server Error"}`, opDeploymentFrequency},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, tc.body)
			}))
			_, err := GetDeploymentFrequency(t.Context(), client, DeploymentFrequencyInput{
				ProjectID: "42", Environment: "production", From: "2025-01-01",
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestGetDeploymentFrequency_ContextCancelled_SendsNothing asserts a context
// already ended stops the call before any request.
func TestGetDeploymentFrequency_ContextCancelled_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetDeploymentFrequency(testutil.CancelledCtx(t), client, DeploymentFrequencyInput{
		ProjectID: "42", Environment: "production", From: "2026-01-01",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestGetDeploymentFrequency_RequestCarriesTheCallersContext asserts the one
// request the handler sends carries the caller's context, so ending the call
// abandons it.
func TestGetDeploymentFrequency_RequestCarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	_, err := GetDeploymentFrequency(ctx, client, DeploymentFrequencyInput{
		ProjectID: "42", Environment: "production", From: "2026-01-01",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestRawDeploymentFrequency_UnbuildableRequest_IsReturned drives the one way
// NewRequest refuses a GET, a path it cannot unescape, which no input reaches
// since the handler escapes the project.
func TestRawDeploymentFrequency_UnbuildableRequest_IsReturned(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := rawDeploymentFrequency(t.Context(), client, "projects/%zz/analytics/deployment_frequency", &deploymentFrequencyOptions{}); err == nil {
		t.Fatal("rawDeploymentFrequency() error = nil, want the refusal of an unescapable path")
	}
}

// TestFormatDeploymentFrequencyMarkdown asserts the table carries one row per
// bucket with its dates and count, escapes what GitLab wrote, and that an
// empty answer renders the empty-list sentence alone.
func TestFormatDeploymentFrequencyMarkdown(t *testing.T) {
	t.Run("buckets", func(t *testing.T) {
		md := FormatDeploymentFrequencyMarkdown(DeploymentFrequencyListOutput{Frequencies: []DeploymentFrequencyOutput{
			{Value: 3, From: "2026-01-01", To: "2026-02-01"},
			{Value: 0, From: "a|b", To: "2026-03-01"},
		}})
		for _, want := range []string{
			"Deployment Frequency",
			"| From | To (exclusive) | Deployments |",
			"| 2026-01-01 | 2026-02-01 | 3 |",
			"| a&#124;b | 2026-03-01 | 0 |",
			actionDeploymentList,
		} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(md, want) {
					t.Errorf("markdown missing %q:\n%s", want, md)
				}
			})
		}
	})
	t.Run("empty", func(t *testing.T) {
		md := FormatDeploymentFrequencyMarkdown(DeploymentFrequencyListOutput{})
		if md != toolutil.EmptyMessage("deployment frequency buckets") {
			t.Errorf("markdown = %q, want the empty-list sentence", md)
		}
	})
	t.Run("registry", func(t *testing.T) {
		out := DeploymentFrequencyListOutput{Frequencies: []DeploymentFrequencyOutput{{Value: 1, From: "2026-01-01", To: "2026-01-02"}}}
		result := toolutil.MarkdownForResult(out)
		if result == nil || len(result.Content) != 1 {
			t.Fatalf("MarkdownForResult() = %+v, want one content block", result)
		}
		text, ok := result.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("content block = %T, want *mcp.TextContent", result.Content[0])
		}
		if want := FormatDeploymentFrequencyMarkdown(out); text.Text != want {
			t.Errorf("registered formatter rendered\n got %q\nwant %q", text.Text, want)
		}
	})
}

// TestDeploymentFrequencySpec_Metadata pins what the catalog serves for the
// action: its name, individual tool, edition, read-only route, the interval
// enum GitLab validates against, and the prose forms the audits read.
func TestDeploymentFrequencySpec_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"value":1,"from":"2026-01-01","to":"2026-01-02"}]`)
	}))
	spec, ok := doraMetricSpecsByTool(ActionSpecs(client))[deploymentFrequencyTool]
	if !ok {
		t.Fatalf("missing ActionSpec for %s", deploymentFrequencyTool)
	}
	if spec.Name != "deployment_frequency" || !spec.ReadOnly || spec.Edition != "ultimate" || spec.OwnerPackage != "dorametrics" {
		t.Errorf("spec = name %q, read-only %v, edition %q, owner %q; want deployment_frequency, true, ultimate, dorametrics",
			spec.Name, spec.ReadOnly, spec.Edition, spec.OwnerPackage)
	}
	desc := spec.IndividualTool.Description
	if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also: gitlab_get_project_dora_metrics") {
		t.Errorf("description is not in the Returns:/See also: form: %q", desc)
	}
	if !slices.Contains(spec.RelatedActions, "dora_metrics.project") || !slices.Contains(spec.RelatedActions, "environment.deployment_list") {
		t.Errorf("related actions = %v, want dora_metrics.project and environment.deployment_list", spec.RelatedActions)
	}
	if len(spec.InputSchemaOverrides) != 1 || spec.InputSchemaOverrides[0].PropertyPath != "interval" {
		t.Errorf("input schema overrides = %+v, want the interval enum alone", spec.InputSchemaOverrides)
	}
	result, err := spec.Route.Handler(t.Context(), map[string]any{
		"project_id": "42", "environment": "production", "from": "2026-01-01",
	})
	if err != nil || result == nil {
		t.Fatalf("Route.Handler() = %v, %v; want a result", result, err)
	}
}
