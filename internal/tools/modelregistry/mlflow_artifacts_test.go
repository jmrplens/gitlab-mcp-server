// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// mlflow_artifacts_test.go contains unit tests for the download of an
// artifact file through the MLflow artifacts API, against an httptest mock of
// GitLab.
package modelregistry

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// wantMLflowOp opens every error the MLflow artifact download wraps.
const wantMLflowOp = opDownloadMLflowArtifact + ": "

// TestDownloadMLflowArtifact_Success_SendsTheRouteAndEncodesTheBody verifies
// the exact request path each kind of value reaches and the output built from
// the body: a model version and a candidate run, a file at the package root
// and a nested one, a project named by its path, and a file name with bytes a
// path cannot carry as they are. The file path's slashes stay the segments of
// the route's glob, and a leading, trailing or doubled one is dropped.
func TestDownloadMLflowArtifact_Success_SendsTheRouteAndEncodesTheBody(t *testing.T) {
	const prefix = "/api/v4/projects/"
	const artifacts = "/ml/mlflow/api/2.0/mlflow-artifacts/artifacts/"
	cases := []struct {
		name         string
		project      string
		version      string
		filePath     string
		wantPath     string
		wantFilePath string
	}{
		{"model version file at the root", "42", "7", "MLmodel", prefix + "42" + artifacts + "7/MLmodel", "MLmodel"},
		{"nested file", "42", "7", "model/model.pkl", prefix + "42" + artifacts + "7/model/model.pkl", "model/model.pkl"},
		{"candidate run", "42", "candidate:5", "MLmodel", prefix + "42" + artifacts + "candidate:5/MLmodel", "MLmodel"},
		{"project by path", "group/proj", "7", "MLmodel", prefix + "group%2Fproj" + artifacts + "7/MLmodel", "MLmodel"},
		{"bytes escaped per segment", "42", "7", "my dir/modèle.bin", prefix + "42" + artifacts + "7/my%20dir/mod%C3%A8le.bin", "my dir/modèle.bin"},
		{"empty segments dropped", "42", "7", "/model//model.pkl/", prefix + "42" + artifacts + "7/model/model.pkl", "/model//model.pkl/"},
		{"encoded slash decoded once", "42", "7", "model%2Fmodel.pkl", prefix + "42" + artifacts + "7/model/model.pkl", "model/model.pkl"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordQueries(t, `"weights"`)
			out, err := DownloadMLflowArtifact(t.Context(), client, MLflowArtifactDownloadInput{
				ProjectID: toolutil.StringOrInt(tc.project), ModelVersion: tc.version, FilePath: tc.filePath,
			})
			if err != nil {
				t.Fatalf("DownloadMLflowArtifact() error = %v", err)
			}
			if got := recorder.Path(); got != tc.wantPath {
				t.Errorf("request path = %q, want %q", got, tc.wantPath)
			}
			want := MLflowArtifactDownloadOutput{
				ProjectID:     tc.project,
				ModelVersion:  tc.version,
				FilePath:      tc.wantFilePath,
				ContentBase64: base64.StdEncoding.EncodeToString([]byte(`"weights"`)),
				SizeBytes:     len(`"weights"`),
			}
			if !reflect.DeepEqual(out, want) {
				t.Errorf("output = %+v, want %+v", out, want)
			}
		})
	}
}

// TestDownloadMLflowArtifact_MissingOrRefusedArgument_SendsNothing verifies
// every refusal that comes before a request: each required argument, a file
// path with no segment at all, and a model version or file path with a "." or
// ".." segment, written plainly or percent-encoded. Each pins the whole error
// and runs against a mock that fails the test if any request reaches it.
func TestDownloadMLflowArtifact_MissingOrRefusedArgument_SendsNothing(t *testing.T) {
	dotRefusal := func(field, segment string) string {
		return wantMLflowOp + field + " has the segment " + segment +
			`; pass a value with no "." or ".." segment, written plainly or percent-encoded`
	}
	cases := []struct {
		name  string
		input MLflowArtifactDownloadInput
		want  string
	}{
		{"no project", MLflowArtifactDownloadInput{ModelVersion: "7", FilePath: "MLmodel"}, toolutil.ErrFieldRequired("project_id").Error()},
		{"no model version", MLflowArtifactDownloadInput{ProjectID: "42", FilePath: "MLmodel"}, toolutil.ErrFieldRequired("model_version").Error()},
		{"blank model version", MLflowArtifactDownloadInput{ProjectID: "42", ModelVersion: "  ", FilePath: "MLmodel"}, toolutil.ErrFieldRequired("model_version").Error()},
		{"no file path", MLflowArtifactDownloadInput{ProjectID: "42", ModelVersion: "7"}, toolutil.ErrFieldRequired("file_path").Error()},
		{"file path of slashes only", MLflowArtifactDownloadInput{ProjectID: "42", ModelVersion: "7", FilePath: "//"}, toolutil.ErrFieldRequired("file_path").Error()},
		{"dot dot model version", MLflowArtifactDownloadInput{ProjectID: "42", ModelVersion: "..", FilePath: "MLmodel"}, dotRefusal("model_version", `".."`)},
		{"dot dot in the file path", MLflowArtifactDownloadInput{ProjectID: "42", ModelVersion: "7", FilePath: "model/../../secrets"}, dotRefusal("file_path", `".."`)},
		{"dot in the file path", MLflowArtifactDownloadInput{ProjectID: "42", ModelVersion: "7", FilePath: "./MLmodel"}, dotRefusal("file_path", `"."`)},
		{"encoded dot dot in the file path", MLflowArtifactDownloadInput{ProjectID: "42", ModelVersion: "7", FilePath: "%2e%2e/MLmodel"}, dotRefusal("file_path", `".." once its percent-encoding is undone`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := DownloadMLflowArtifact(t.Context(), client, tc.input)
			if err == nil {
				t.Fatal("DownloadMLflowArtifact() error = nil, want a refusal")
			}
			if got := err.Error(); got != tc.want {
				t.Errorf("error = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestDownloadMLflowArtifact_CancelledContext_SendsNothing verifies a context
// already done is returned as it is, before any request.
func TestDownloadMLflowArtifact_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := DownloadMLflowArtifact(ctx, client, MLflowArtifactDownloadInput{ProjectID: "42", ModelVersion: "7", FilePath: "MLmodel"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

// TestDownloadMLflowArtifact_RequestCarriesTheContext verifies the GET is sent
// with the caller's context: the mock ends it when the request arrives, so the
// handler returns context.Canceled promptly only if the request carried it.
func TestDownloadMLflowArtifact_RequestCarriesTheContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("weights"))
	})
	_, err := DownloadMLflowArtifact(ctx, client, MLflowArtifactDownloadInput{ProjectID: "42", ModelVersion: "7", FilePath: "MLmodel"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

// TestDownloadMLflowArtifact_GitLabRefusal_NamesWhatToCheck verifies how a
// refusal is wrapped: a 404 carries the hint that names the three arguments,
// and any other status carries GitLab's message without it.
func TestDownloadMLflowArtifact_GitLabRefusal_NamesWhatToCheck(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		wantHint bool
		wantText string
	}{
		{"not found", http.StatusNotFound, `{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"Resource Does Not Exist"}`, true, "404"},
		{"forbidden", http.StatusForbidden, `{"message":"403 Forbidden"}`, false, "403"},
		{"server error", http.StatusInternalServerError, `{"message":"500 Internal Server Error"}`, false, "500"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, tc.body)
			}))
			_, err := DownloadMLflowArtifact(t.Context(), client, MLflowArtifactDownloadInput{ProjectID: "42", ModelVersion: "7", FilePath: "MLmodel"})
			if err == nil {
				t.Fatal("DownloadMLflowArtifact() error = nil, want the refusal")
			}
			msg := err.Error()
			if !strings.HasPrefix(msg, wantMLflowOp) {
				t.Errorf("error = %q, want it to open with %q", msg, wantMLflowOp)
			}
			if !toolutil.IsHTTPStatus(err, tc.status) {
				t.Errorf("error = %q, want it to keep status %d", msg, tc.status)
			}
			if got := strings.Contains(msg, errMLflowArtifactNotFound); got != tc.wantHint {
				t.Errorf("error = %q carries the not-found hint: %t, want %t", msg, got, tc.wantHint)
			}
		})
	}
}

// TestDownloadMLflowArtifact_OverTheCeiling_IsRefusedNotTruncated verifies a
// body above the shared download ceiling is refused whole with the way out,
// whether the client-wide response ceiling stops the read or the action's
// own ceiling does, and that a body exactly at the ceiling is returned.
func TestDownloadMLflowArtifact_OverTheCeiling_IsRefusedNotTruncated(t *testing.T) {
	cases := []struct {
		name      string
		size      int
		clientMax int64
		wantErr   bool
	}{
		{"at the download ceiling", toolutil.MaxDownloadBytes, 0, false},
		{"one byte over the download ceiling", toolutil.MaxDownloadBytes + 1, 0, true},
		{"over the client ceiling", 4096, 1024, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(make([]byte, tc.size))
			}))
			if tc.clientMax > 0 {
				client.SetMaxResponseBytes(tc.clientMax)
			}
			out, err := DownloadMLflowArtifact(t.Context(), client, MLflowArtifactDownloadInput{ProjectID: "42", ModelVersion: "7", FilePath: "model.safetensors"})
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("DownloadMLflowArtifact() error = %v, want the body returned", err)
				}
				if out.SizeBytes != tc.size {
					t.Errorf("size_bytes = %d, want %d", out.SizeBytes, tc.size)
				}
				return
			}
			if err == nil {
				t.Fatal("DownloadMLflowArtifact() error = nil, want the body refused")
			}
			if msg := err.Error(); !strings.HasPrefix(msg, wantMLflowOp) || !strings.Contains(msg, errMLflowArtifactTooLarge) {
				t.Errorf("error = %q, want it to open with %q and name the way out", msg, wantMLflowOp)
			}
		})
	}
}

// TestGetMLflowArtifact_RouteNewRequestRefuses_IsAnError verifies the request
// returns what client-go's NewRequest refuses rather than sending anything.
// getMLflowArtifact takes the route so this branch can be driven:
// DownloadMLflowArtifact escapes every value a caller supplies, so no real
// input reaches it.
func TestGetMLflowArtifact_RouteNewRequestRefuses_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	body, err := getMLflowArtifact(t.Context(), client, "projects/%zz/ml/mlflow/api/2.0/mlflow-artifacts/artifacts/7/MLmodel")
	if err == nil {
		t.Fatal("getMLflowArtifact() error = nil, want the unreadable route refused")
	}
	if body != nil {
		t.Errorf("body = %v, want none alongside the error", body)
	}
}

// TestEscapeArtifactPath_Segments verifies the file path is written as the
// glob's segments, each escaped on its own, with the empty ones dropped.
func TestEscapeArtifactPath_Segments(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"one segment", "MLmodel", "MLmodel"},
		{"nested", "a/b/c.txt", "a/b/c.txt"},
		{"escaped bytes", "a b/c%d", "a%20b/c%25d"},
		{"empty segments", "/a//b/", "a/b"},
		{"nothing", "", ""},
		{"slashes only", "///", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := escapeArtifactPath(tc.in); got != tc.want {
				t.Errorf("escapeArtifactPath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
