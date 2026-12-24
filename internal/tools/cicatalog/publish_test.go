// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// publish_test.go covers the catalog publish: the route and method of
// POST /projects/:id/catalog/publish, the body it sends with and without
// components, the refusals and their hints, the context the request carries,
// the spec the catalog projects and the card the result renders as.
package cicatalog

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// publishRoute is the path the publish sends for project 42.
const publishRoute = "/api/v4/projects/42/catalog/publish"

// publishAnswer is what GitLab answers a publish with: the Version entity,
// which exposes the resource's catalog page and nothing else.
const publishAnswer = `{"catalog_url":"https://gitlab.example.com/explore/catalog/my-group/go-pipeline"}`

// TestPublish_Route_IsThePostGitLabMounts holds the publish to the method and
// path of the route and to the catalog page GitLab answers.
func TestPublish_Route_IsThePostGitLabMounts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+publishRoute, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, publishAnswer)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := Publish(t.Context(), client, PublishInput{ProjectID: "42", Version: "1.0.0"})
	if err != nil {
		t.Fatalf("Publish() error: %v", err)
	}
	if want := "https://gitlab.example.com/explore/catalog/my-group/go-pipeline"; out.CatalogURL != want {
		t.Errorf("CatalogURL = %q, want %q", out.CatalogURL, want)
	}
}

// TestPublish_ProjectPath_IsOneEscapedSegment holds a project named by its
// path to the one segment the route takes.
func TestPublish_ProjectPath_IsOneEscapedSegment(t *testing.T) {
	var gotPath string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		testutil.RespondJSON(w, http.StatusCreated, publishAnswer)
	}))

	if _, err := Publish(t.Context(), client, PublishInput{ProjectID: "my-group/go-pipeline", Version: "1.0.0"}); err != nil {
		t.Fatalf("Publish() error: %v", err)
	}
	if want := "/api/v4/projects/my-group%2Fgo-pipeline/catalog/publish"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
}

// TestPublish_Body_CarriesTheVersionAndTheMetadata holds the body to what
// GitLab requires: the version always, and the metadata always, as an empty
// object when the caller gave no components, which is what asks GitLab to
// read them from the repository, and with the components as given otherwise.
// An empty components list is sent too: GitLab publishes a version with no
// component for it, where a list left out has it read them.
func TestPublish_Body_CarriesTheVersionAndTheMetadata(t *testing.T) {
	tests := []struct {
		name         string
		metadata     *PublishMetadata
		wantMetadata string
	}{
		{name: "no metadata", metadata: nil, wantMetadata: `{}`},
		{name: "metadata without components", metadata: &PublishMetadata{}, wantMetadata: `{}`},
		{name: "metadata with no component", metadata: &PublishMetadata{Components: []PublishComponent{}}, wantMetadata: `{"components":[]}`},
		{
			name: "metadata with components",
			metadata: &PublishMetadata{Components: []PublishComponent{{
				Name:          "build",
				Spec:          map[string]any{"inputs": map[string]any{"stage": map[string]any{"default": "test"}}},
				ComponentType: "template",
			}}},
			wantMetadata: `{"components":[{"name":"build","spec":{"inputs":{"stage":{"default":"test"}}},"component_type":"template"}]}`,
		},
		{
			name:         "a component without a spec",
			metadata:     &PublishMetadata{Components: []PublishComponent{{Name: "lint", ComponentType: "template"}}},
			wantMetadata: `{"components":[{"name":"lint","component_type":"template"}]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, recorder := testutil.RecordWrites(t, `{}`, publishAnswer)
			if _, err := Publish(t.Context(), client, PublishInput{ProjectID: "42", Version: "2.1.0", Metadata: tt.metadata}); err != nil {
				t.Fatalf("Publish() error: %v", err)
			}
			recorder.AssertMembers(t, map[string]string{
				"version":  `"2.1.0"`,
				"metadata": tt.wantMetadata,
			})
		})
	}
}

// TestPublish_Errors covers the refusals of the publish: the two required
// fields before any request, and each status the route answers with the hint
// that names what the caller can change, GitLab's own message beside it.
func TestPublish_Errors(t *testing.T) {
	tests := []struct {
		name     string
		input    PublishInput
		status   int
		message  string
		wantText []string
	}{
		{name: "missing project_id", input: PublishInput{Version: "1.0.0"}, wantText: []string{"project_id"}},
		{name: "missing version", input: PublishInput{ProjectID: "42"}, wantText: []string{"version"}},
		{
			name: "forbidden", input: PublishInput{ProjectID: "42", Version: "1.0.0"},
			status: http.StatusForbidden, message: "403 Forbidden",
			wantText: []string{"Developer role", "protected tag", "publish_catalog_version"},
		},
		{
			name: "already published", input: PublishInput{ProjectID: "42", Version: "1.0.0"},
			status: http.StatusUnprocessableEntity, message: "Release has already been published",
			wantText: []string{"Release has already been published", "only once", "authored the release", actionCatalogGet},
		},
		{
			name: "release or project not found", input: PublishInput{ProjectID: "42", Version: "9.9.9"},
			status: http.StatusNotFound, message: "404 Not found",
			wantText: []string{"project.get", actionReleaseGet, "existing release"},
		},
		{
			name: "server error", input: PublishInput{ProjectID: "42", Version: "1.0.0"},
			status: http.StatusInternalServerError, message: "500 Internal Server Error",
			wantText: []string{"ci_catalog_publish"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"`+tt.message+`"}`)
			}))
			_, err := Publish(t.Context(), client, tt.input)
			if err == nil {
				t.Fatal("Publish() error = nil, want a refusal")
			}
			for _, want := range tt.wantText {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", err, want)
				}
			}
			if n := requests.Load(); tt.status == 0 && n != 0 {
				t.Errorf("requests = %d, want none before the input is valid", n)
			}
		})
	}
}

// TestPublish_UnencodableSpec_IsRefusedBeforeAnyRequest holds the publish to
// refusing a body it cannot encode, such as a spec holding NaN, which JSON
// has no spelling for, without sending anything: the request is never built.
func TestPublish_UnencodableSpec_IsRefusedBeforeAnyRequest(t *testing.T) {
	var requests atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusCreated, publishAnswer)
	}))
	_, err := Publish(t.Context(), client, PublishInput{ProjectID: "42", Version: "1.0.0", Metadata: &PublishMetadata{
		Components: []PublishComponent{{Name: "build", Spec: map[string]any{"weight": math.NaN()}, ComponentType: "template"}},
	}})
	if err == nil || !strings.Contains(err.Error(), "ci_catalog_publish") {
		t.Fatalf("Publish() error = %v, want the encoding refused under ci_catalog_publish", err)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("requests = %d, want none for a body that cannot be encoded", n)
	}
}

// TestPublish_ServerError_GetsNoNotFoundHint holds the not-found hint to the
// status it is about: a 500 is not a missing release, and a hint sending the
// caller to check one would send it after the wrong cause.
func TestPublish_ServerError_GetsNoNotFoundHint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusInternalServerError, `{"message":"500 Internal Server Error"}`)
	}))
	_, err := Publish(t.Context(), client, PublishInput{ProjectID: "42", Version: "1.0.0"})
	if err == nil {
		t.Fatal("Publish() error = nil, want the server error")
	}
	if strings.Contains(err.Error(), actionReleaseGet) {
		t.Errorf("error = %q, want no not-found hint on a 500", err)
	}
}

// TestPublish_Request_CarriesTheHandlersContext proves the publish request
// carries the caller's context: the context ends when the request reaches the
// mock, so the handler returns context.Canceled only if the request was sent
// with it.
func TestPublish_Request_CarriesTheHandlersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, publishAnswer)
	})
	if _, err := Publish(ctx, client, PublishInput{ProjectID: "42", Version: "1.0.0"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
	}
}

// TestActionSpecs_Publish_IsAWriteThatIsNotIdempotent holds the publish spec
// to what the route is: a write, never read-only, and not idempotent, since
// GitLab publishes a release once and answers a second call with 422. It is
// not destructive either: nothing it does removes anything. The route runs
// through the spec to the request.
func TestActionSpecs_Publish_IsAWriteThatIsNotIdempotent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != publishRoute {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusCreated, publishAnswer)
	}))
	var spec toolutil.ActionSpec
	for _, candidate := range ActionSpecs(client) {
		if candidate.IndividualTool.Name == "gitlab_ci_catalog_publish" {
			spec = candidate
		}
	}
	if spec.Name != "publish" {
		t.Fatalf("no publish spec among the catalog specs, found %+v", spec)
	}
	if spec.ReadOnly || spec.Idempotent || spec.Destructive || spec.OwnerPackage != "cicatalog" || spec.Edition != "" {
		t.Errorf("publish spec semantics = read-only %v, idempotent %v, destructive %v, owner %q, edition %q; want a Free, non-idempotent write owned by cicatalog",
			spec.ReadOnly, spec.Idempotent, spec.Destructive, spec.OwnerPackage, spec.Edition)
	}
	result, err := spec.Route.Handler(t.Context(), map[string]any{"project_id": "42", "version": "1.0.0"})
	if err != nil {
		t.Fatalf("Route.Handler() error: %v", err)
	}
	out, ok := result.(PublishOutput)
	if !ok || out.CatalogURL == "" {
		t.Errorf("Route.Handler() = %#v, want a PublishOutput with the catalog page", result)
	}
}

// TestFormatPublishMarkdown renders the publish card: the catalog page as an
// autolink with the next steps, and a dash in its place when GitLab sent no
// URL.
func TestFormatPublishMarkdown(t *testing.T) {
	hints := "\n---\n💡 **Next steps:**\n" +
		"- Use action 'ci_catalog.get' to read the resource with the version's components and inputs\n" +
		"- Use action 'ci_catalog.list' to browse the catalog the version now appears in\n"
	tests := []struct {
		name string
		out  PublishOutput
		want string
	}{
		{
			name: "with the catalog page",
			out:  PublishOutput{CatalogURL: "https://gitlab.example.com/explore/catalog/my-group/go-pipeline"},
			want: "## CI/CD Catalog Version Published\n\n" +
				"- **Catalog page**: <https://gitlab.example.com/explore/catalog/my-group/go-pipeline>\n" +
				hints,
		},
		{
			name: "without one",
			out:  PublishOutput{},
			want: "## CI/CD Catalog Version Published\n\n" +
				"- **Catalog page**: -\n" +
				hints,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatPublishMarkdown(tt.out); got != tt.want {
				t.Errorf("FormatPublishMarkdown()\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}
