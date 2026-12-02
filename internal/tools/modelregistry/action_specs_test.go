// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains integration tests for the model registry tool
// closures in ActionSpecs routes with a mock GitLab API.
package modelregistry

import (
	"encoding/base64"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestActionSpecs_Metadata verifies model registry action spec metadata: the
// two downloads, in order, each a read with its usage, natural-language
// aliases, related actions and an individual tool description in the
// Returns:/See also: form.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)
	wantNames := []string{"download", "mlflow_artifact_download"}
	if len(specs) != len(wantNames) {
		t.Fatalf("len(ActionSpecs) = %d, want %d", len(specs), len(wantNames))
	}
	for i, spec := range specs {
		t.Run(wantNames[i], func(t *testing.T) {
			if spec.Name != wantNames[i] {
				t.Fatalf("ActionSpecs()[%d].Name = %q, want %q", i, spec.Name, wantNames[i])
			}
			if spec.OwnerPackage != "modelregistry" || !spec.ReadOnly || !spec.Idempotent {
				t.Fatalf("unexpected ActionSpec metadata: %+v", spec)
			}
			if spec.Usage == "" {
				t.Fatalf("Usage for %s is empty", spec.Name)
			}
			if len(spec.Aliases) == 0 {
				t.Fatalf("Aliases for %s are empty", spec.Name)
			}
			if !hasNaturalLanguageAlias(spec) {
				t.Fatalf("Aliases for %s carry only the tool name; want distinctive natural-language aliases: %v", spec.Name, spec.Aliases)
			}
			if len(spec.RelatedActions) == 0 {
				t.Fatalf("RelatedActions for %s are empty", spec.Name)
			}
			desc := spec.IndividualTool.Description
			if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
				t.Fatalf("IndividualTool.Description for %s missing Returns:/See also: form: %q", spec.Name, desc)
			}
		})
	}
}

// TestActionSpecs_MLflowArtifactRoute_CarriesTheArgumentsToTheEndpoint
// verifies the MLflow artifact download route decodes the caller's three
// arguments by their json names, sends the GET to the artifacts route with
// the nested file path as its own segments, and hands back the typed output.
func TestActionSpecs_MLflowArtifactRoute_CarriesTheArgumentsToTheEndpoint(t *testing.T) {
	const wantPath = "/api/v4/projects/42/ml/mlflow/api/2.0/mlflow-artifacts/artifacts/7/model/model.pkl"
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodGet)
		testutil.AssertRequestPath(t, r, wantPath)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("pickled-model"))
	}))
	specs := ActionSpecs(client)

	result, err := specs[1].Route.Handler(t.Context(), map[string]any{
		"project_id":    "42",
		"model_version": "7",
		"file_path":     "model/model.pkl",
	})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(MLflowArtifactDownloadOutput)
	if !ok {
		t.Fatalf("Route.Handler returned %T, want MLflowArtifactDownloadOutput", result)
	}
	want := MLflowArtifactDownloadOutput{
		ProjectID:     "42",
		ModelVersion:  "7",
		FilePath:      "model/model.pkl",
		ContentBase64: base64.StdEncoding.EncodeToString([]byte("pickled-model")),
		SizeBytes:     len("pickled-model"),
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("Route.Handler output = %+v, want %+v", out, want)
	}
}

// hasNaturalLanguageAlias reports whether the spec carries at least one alias
// that is neither the canonical action name nor the individual tool name,
// mirroring the R-META audit's aliases_only_toolname check.
func hasNaturalLanguageAlias(spec toolutil.ActionSpec) bool {
	canonical := strings.ToLower(strings.TrimSpace(spec.Name))
	tool := strings.ToLower(strings.TrimSpace(spec.IndividualTool.Name))
	for _, alias := range spec.Aliases {
		normalized := strings.ToLower(strings.TrimSpace(alias))
		if normalized == "" || normalized == canonical || normalized == tool {
			continue
		}
		return true
	}
	return false
}

// TestActionSpecs_CallRoute verifies the model registry download route carries
// the caller's four arguments to the endpoint and hands back the typed output.
//
// The route is what a model reaches through every surface, and it decodes the
// argument map itself, so a name that does not match the input struct's json
// tag arrives empty here and nowhere else. The path is asserted rather than
// pattern-matched, and the result is type-asserted rather than checked for
// non-nil: a route that reached some endpoint and returned some value was all
// this test used to demand.
func TestActionSpecs_CallRoute(t *testing.T) {
	const wantPath = "/api/v4/projects/42/packages/ml_models/7/files/models/model.bin"
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodGet)
		testutil.AssertRequestPath(t, r, wantPath)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("model-binary-data"))
	})
	client := testutil.NewTestClient(t, mux)
	specs := ActionSpecs(client)

	result, err := specs[0].Route.Handler(t.Context(), map[string]any{
		"project_id":       "42",
		"model_version_id": "7",
		"path":             "models",
		"filename":         "model.bin",
	})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(DownloadOutput)
	if !ok {
		t.Fatalf("Route.Handler returned %T, want DownloadOutput", result)
	}
	want := DownloadOutput{
		ProjectID:      "42",
		ModelVersionID: "7",
		Path:           "models",
		Filename:       "model.bin",
		ContentBase64:  base64.StdEncoding.EncodeToString([]byte("model-binary-data")),
		SizeBytes:      len("model-binary-data"),
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("Route.Handler output = %+v, want %+v", out, want)
	}
}
