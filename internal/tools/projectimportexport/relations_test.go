// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// relations_test.go covers the relations export and import and the imports
// GitLab fetches itself: the request each sends, what it maps, the hints its
// refusals carry, the refusals before any request, the confirmation an
// overwrite asks for, and the Markdown of each output.
package projectimportexport

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// recorded is what one request carried.
type recorded struct {
	method, path, query, contentType string
	body                             []byte
}

// recorder is a mock that answers every request with status and body and
// records the last one.
type recorder struct {
	mu   sync.Mutex
	last recorded
	hits int
}

// newRecorder returns a client for a mock answering status and body.
func newRecorder(t *testing.T, status int, body string) (*gitlab.Client, *recorder) {
	t.Helper()
	r := &recorder{}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.last = recorded{method: req.Method, path: req.URL.EscapedPath(), query: req.URL.RawQuery, contentType: req.Header.Get("Content-Type"), body: raw}
		r.hits++
		r.mu.Unlock()
		testutil.RespondJSON(w, status, body)
	}))
	return client, r
}

// request returns the last request and how many were sent.
func (r *recorder) request() (recorded, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last, r.hits
}

// importStatusJSON is GitLab's API::Entities::ProjectImportStatus of a
// scheduled import.
const importStatusJSON = `{"id":11,"name":"app","path":"app","path_with_namespace":"acme/app","import_status":"scheduled","failed_relations":[]}`

// TestRelationsAndImports_SendTheirRoute holds each action to the verb, the
// route, the query and the body GitLab reads, and to what it maps.
func TestRelationsAndImports_SendTheirRoute(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	tests := []struct {
		name         string
		status       int
		answer       string
		call         func(context.Context, *gitlab.Client) (any, error)
		method, path string
		query        string
		bodyHas      []string
		bodyLacks    []string
		multipartHas []string
		check        func(t *testing.T, out any)
	}{
		{
			name: "export schedule", status: http.StatusAccepted, answer: `{"message":"202 Accepted"}`,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return RelationsExportSchedule(ctx, c, RelationsExportScheduleInput{ProjectID: "acme/app", Batched: new(true)})
			},
			method: http.MethodPost, path: "/api/v4/projects/acme%2Fapp/export_relations", bodyHas: []string{`"batched":true`},
			check: func(t *testing.T, out any) {
				t.Helper()
				if got := out.(MessageOutput); got.Message != "202 Accepted" {
					t.Errorf("message = %q, want GitLab's", got.Message)
				}
			},
		},
		{
			name: "export status one relation", status: http.StatusOK,
			answer: `{"relation":"issues","status":"finished","batched":true,"batches_count":2,"total_objects_count":7,"batches":[{"status":"finished","batch_number":1,"objects_count":4}]}`,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return RelationsExportStatus(ctx, c, RelationsExportStatusInput{ProjectID: "5", Relation: "issues"})
			},
			method: http.MethodGet, path: "/api/v4/projects/5/export_relations/status", query: "relation=issues",
			check: func(t *testing.T, out any) {
				t.Helper()
				got := out.(RelationsExportStatusOutput)
				if len(got.Relations) != 1 || got.Relations[0].Relation != "issues" || got.Relations[0].Status != "finished" ||
					len(got.Relations[0].Batches) != 1 || got.Relations[0].Batches[0].Status != "finished" || got.Relations[0].Batches[0].ObjectsCount != 4 {
					t.Errorf("relations = %+v, want the one status as a list", got.Relations)
				}
			},
		},
		{
			name: "export status every relation", status: http.StatusOK,
			answer: `[{"relation":"labels","status":"started"},{"relation":"issues","status":"finished"}]`,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return RelationsExportStatus(ctx, c, RelationsExportStatusInput{ProjectID: "5"})
			},
			method: http.MethodGet, path: "/api/v4/projects/5/export_relations/status",
			check: func(t *testing.T, out any) {
				t.Helper()
				if got := out.(RelationsExportStatusOutput); len(got.Relations) != 2 {
					t.Errorf("relations = %+v, want both", got.Relations)
				}
			},
		},
		{
			name: "export download", status: http.StatusOK, answer: `"archive"`,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return RelationsExportDownload(ctx, c, RelationsExportDownloadInput{ProjectID: "5", Relation: "issues", Batched: new(true), BatchNumber: new(int64(2))})
			},
			method: http.MethodGet, path: "/api/v4/projects/5/export_relations/download", query: "batch_number=2&batched=true&relation=issues",
			check: func(t *testing.T, out any) {
				t.Helper()
				got := out.(ExportDownloadOutput)
				decoded, _ := base64.StdEncoding.DecodeString(got.ContentBase64)
				if string(decoded) != `"archive"` || got.SizeBytes != len(`"archive"`) {
					t.Errorf("download = %+v, want the body's bytes", got)
				}
			},
		},
		{
			name: "relation import", status: http.StatusCreated,
			answer: `{"id":3,"project_path":"acme/app","relation":"issues","status":"created","created_at":"2026-12-01T10:00:00Z"}`,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return RelationImport(ctx, c, RelationImportInput{Path: "acme/app", Relation: "issues", ContentBase64: base64.StdEncoding.EncodeToString([]byte("tgz"))})
			},
			method: http.MethodPost, path: "/api/v4/projects/import-relation",
			multipartHas: []string{`name="file"`, "tgz", `name="path"`, "acme/app", `name="relation"`, "issues"},
			check: func(t *testing.T, out any) {
				t.Helper()
				if got := out.(RelationImportOutput); got.ID != 3 || got.Relation != "issues" {
					t.Errorf("import = %+v, want tracker 3", got)
				}
			},
		},
		{
			name: "relation import status", status: http.StatusOK,
			answer: `[{"id":3,"project_path":"acme/app","relation":"issues","status":"finished"}]`,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return RelationImportStatus(ctx, c, RelationImportStatusInput{ProjectID: "acme/app"})
			},
			method: http.MethodGet, path: "/api/v4/projects/acme%2Fapp/relation-imports",
			check: func(t *testing.T, out any) {
				t.Helper()
				if got := out.(RelationImportListOutput); len(got.Imports) != 1 || got.Imports[0].Status != "finished" {
					t.Errorf("imports = %+v, want the one tracker", got.Imports)
				}
			},
		},
		{
			name: "import from url", status: http.StatusCreated, answer: importStatusJSON,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return ImportFromURL(ctx, c, ImportFromURLInput{
					URL: "https://files.example.com/app.tar.gz", Path: "app", NamespacePath: "acme", Overwrite: new(true),
					OverrideParams: &ImportOverrideParamsInput{Description: "imported"},
				})
			},
			method: http.MethodPost, path: "/api/v4/projects/remote-import",
			bodyHas: []string{`"url":"https://files.example.com/app.tar.gz"`, `"path":"app"`, `"namespace_path":"acme"`, `"overwrite":true`, `"override_params":{"description":"imported"}`},
			check:   checkImportStatus,
		},
		{
			name: "import from s3", status: http.StatusCreated, answer: importStatusJSON,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return ImportFromS3(ctx, c, ImportFromS3Input{
					Region: "eu-west-1", BucketName: "b", FileKey: "app.tar.gz", AccessKeyID: "AKIA", SecretAccessKey: "s3cr3t",
					Path: "app", NamespaceID: new(int64(4)),
				})
			},
			method: http.MethodPost, path: "/api/v4/projects/remote-import-s3",
			bodyHas:   []string{`"region":"eu-west-1"`, `"bucket_name":"b"`, `"file_key":"app.tar.gz"`, `"access_key_id":"AKIA"`, `"secret_access_key":"s3cr3t"`, `"namespace_id":4`},
			bodyLacks: []string{`"override_params"`, `"overwrite"`},
			check:     checkImportStatus,
		},
		{
			name: "import git", status: http.StatusCreated, answer: importStatusJSON,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return ImportGit(ctx, c, ImportGitInput{ProjectID: "acme/app", ImportURL: "https://git.example.com/r.git", ImportURLUser: "u", ImportURLPassword: "p"})
			},
			method: http.MethodPost, path: "/api/v4/projects/acme%2Fapp/import/git",
			bodyHas: []string{`"import_url":"https://git.example.com/r.git"`, `"import_url_user":"u"`, `"import_url_password":"p"`},
			check:   checkImportStatus,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, rec := newRecorder(t, tt.status, tt.answer)
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			got, _ := rec.request()
			if got.method != tt.method || got.path != tt.path || got.query != tt.query {
				t.Errorf("request = %s %s?%s, want %s %s?%s", got.method, got.path, got.query, tt.method, tt.path, tt.query)
			}
			assertBody(t, got, append(tt.bodyHas, tt.multipartHas...), tt.bodyLacks, len(tt.multipartHas) > 0)
			tt.check(t, out)
		})
	}
}

// remoteImport is one of the two imports GitLab fetches the archive of
// itself: its route, the source params it sends beside the target, and the
// call that sends them.
type remoteImport struct {
	name, path string
	source     map[string]string
	call       func(context.Context, *gitlab.Client, RemoteImportTarget) error
}

// remoteImports are the import from a URL and the import from an S3 bucket.
func remoteImports() []remoteImport {
	return []remoteImport{
		{
			name: "url", path: "/api/v4/projects/remote-import",
			source: map[string]string{"url": "https://files.example.com/app.tar.gz"},
			call: func(ctx context.Context, c *gitlab.Client, target RemoteImportTarget) error {
				_, err := ImportFromURL(ctx, c, ImportFromURLInput{URL: "https://files.example.com/app.tar.gz", RemoteImportTarget: target})
				return err
			},
		},
		{
			name: "s3", path: "/api/v4/projects/remote-import-s3",
			source: map[string]string{
				"region": "eu-west-1", "bucket_name": "b", "file_key": "app.tar.gz", "access_key_id": "AKIA", "secret_access_key": "s3cr3t",
			},
			call: func(ctx context.Context, c *gitlab.Client, target RemoteImportTarget) error {
				_, err := ImportFromS3(ctx, c, ImportFromS3Input{
					Region: "eu-west-1", BucketName: "b", FileKey: "app.tar.gz", AccessKeyID: "AKIA", SecretAccessKey: "s3cr3t",
					RemoteImportTarget: target,
				})
				return err
			},
		},
	}
}

// TestRemoteImports_SendEveryParamTheInputOffers holds both imports GitLab
// fetches itself to sending every param their input offers, under the key
// lib/api/project_import.rb declares and with the value given: the source,
// the path, name and overwrite, each of the three namespace params, and every
// override_params key, which a JSON body nests under override_params where
// the file import sends each as a form field of its own. The deprecated
// namespace and the namespace_id and namespace_path that replace it are
// mutually exclusive, so each is sent by a call of its own, and nothing the
// input was not given reaches the body.
func TestRemoteImports_SendEveryParamTheInputOffers(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	namespaces := []struct {
		key, value string
		set        func(*RemoteImportTarget)
	}{
		{key: "namespace_id", value: "4", set: func(target *RemoteImportTarget) { target.NamespaceID = new(int64(4)) }},
		{key: "namespace_path", value: "acme", set: func(target *RemoteImportTarget) { target.NamespacePath = "acme" }},
		{key: "namespace", value: "acme", set: func(target *RemoteImportTarget) { target.Namespace = "acme" }},
	}
	for _, imported := range remoteImports() {
		for _, namespace := range namespaces {
			t.Run(imported.name+" "+namespace.key, func(t *testing.T) {
				target := RemoteImportTarget{Path: "app", Name: "App", Overwrite: new(true), OverrideParams: everyOverride()}
				namespace.set(&target)
				client, rec := newRecorder(t, http.StatusCreated, importStatusJSON)
				if err := imported.call(t.Context(), client, target); err != nil {
					t.Fatalf("error: %v", err)
				}
				got, _ := rec.request()
				if got.method != http.MethodPost || got.path != imported.path {
					t.Errorf("request = %s %s, want POST %s", got.method, got.path, imported.path)
				}
				want := map[string]string{"path": "app", "name": "App", "overwrite": "true", namespace.key: namespace.value}
				maps.Copy(want, imported.source)
				maps.Copy(want, everyOverrideKey)
				assertParams(t, sentParams(t, got.body), want)
			})
		}
	}
}

// assertParams holds the params a request sent to the ones wanted, each
// with its value, a param sent and not wanted failing as one wanted and
// missing does.
func assertParams(t *testing.T, sent, want map[string]string) {
	t.Helper()
	keys := slices.Sorted(maps.Keys(want))
	for key := range sent {
		if _, wanted := want[key]; !wanted {
			keys = append(keys, key)
		}
	}
	for _, key := range keys {
		if sent[key] != want[key] {
			t.Errorf("%s = %q, want %q", key, sent[key], want[key])
		}
	}
}

// sentParams flattens a JSON body into the params GitLab reads from it, a
// key nested in an object spelled as Grape spells it (override_params[name]),
// each value as its text.
func sentParams(t *testing.T, body []byte) map[string]string {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var fields map[string]any
	if err := decoder.Decode(&fields); err != nil {
		t.Fatalf("body %s is not a JSON object: %v", body, err)
	}
	params := map[string]string{}
	for key, value := range fields {
		nested, isObject := value.(map[string]any)
		if !isObject {
			params[key] = fmt.Sprint(value)
			continue
		}
		for member, memberValue := range nested {
			params[key+"["+member+"]"] = fmt.Sprint(memberValue)
		}
	}
	return params
}

// assertBody holds a recorded body to what it must and must not carry, and
// a multipart upload to its content type.
func assertBody(t *testing.T, got recorded, has, lacks []string, multipart bool) {
	t.Helper()
	for _, want := range has {
		if !strings.Contains(string(got.body), want) {
			t.Errorf("body %s lacks %s", got.body, want)
		}
	}
	for _, unwanted := range lacks {
		if strings.Contains(string(got.body), unwanted) {
			t.Errorf("body %s carries %s", got.body, unwanted)
		}
	}
	if multipart && !strings.HasPrefix(got.contentType, "multipart/form-data") {
		t.Errorf("content type = %q, want a multipart upload", got.contentType)
	}
}

// checkImportStatus holds an import's answer to the scheduled project.
func checkImportStatus(t *testing.T, out any) {
	t.Helper()
	if got := out.(ImportStatusOutput); got.ID != 11 || got.ImportStatus != "scheduled" || got.PathWithNamespace != "acme/app" {
		t.Errorf("status = %+v, want the scheduled import of acme/app", got)
	}
}

// TestRelationsAndImports_Refusals_CarryTheirHint covers what each refusal
// says.
func TestRelationsAndImports_Refusals_CarryTheirHint(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	tests := []struct {
		name   string
		status int
		call   func(context.Context, *gitlab.Client) error
		want   string
	}{
		{name: "export forbidden", status: http.StatusForbidden, want: "Owner role", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportSchedule(ctx, c, RelationsExportScheduleInput{ProjectID: "5"})
			return err
		}},
		{name: "export not found", status: http.StatusNotFound, want: "Owner role", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportSchedule(ctx, c, RelationsExportScheduleInput{ProjectID: "5"})
			return err
		}},
		{name: "export conflict", status: http.StatusConflict, want: "project_relations_export_schedule", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportSchedule(ctx, c, RelationsExportScheduleInput{ProjectID: "5"})
			return err
		}},
		{name: "status not found", status: http.StatusNotFound, want: "never exported", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportStatus(ctx, c, RelationsExportStatusInput{ProjectID: "5", Relation: "x"})
			return err
		}},
		{name: "download not found", status: http.StatusNotFound, want: "must be finished", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportDownload(ctx, c, RelationsExportDownloadInput{ProjectID: "5", Relation: "issues"})
			return err
		}},
		{name: "relation import refused", status: http.StatusBadRequest, want: "ci_pipelines", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImport(ctx, c, RelationImportInput{Path: "a/b", Relation: "issues", ContentBase64: "eA=="})
			return err
		}},
		{name: "relation import not found", status: http.StatusNotFound, want: "ci_pipelines", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImport(ctx, c, RelationImportInput{Path: "a/b", Relation: "issues", ContentBase64: "eA=="})
			return err
		}},
		{name: "relation import forbidden", status: http.StatusForbidden, want: "ci_pipelines", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImport(ctx, c, RelationImportInput{Path: "a/b", Relation: "issues", ContentBase64: "eA=="})
			return err
		}},
		{name: "relation import error", status: http.StatusInternalServerError, want: "project_relation_import", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImport(ctx, c, RelationImportInput{Path: "a/b", Relation: "issues", ContentBase64: "eA=="})
			return err
		}},
		{name: "relation imports forbidden", status: http.StatusForbidden, want: "Maintainer", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImportStatus(ctx, c, RelationImportStatusInput{ProjectID: "5"})
			return err
		}},
		{name: "relation imports not found", status: http.StatusNotFound, want: "Maintainer", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImportStatus(ctx, c, RelationImportStatusInput{ProjectID: "5"})
			return err
		}},
		{name: "remote import refused", status: http.StatusBadRequest, want: "without authentication", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportFromURL(ctx, c, ImportFromURLInput{URL: "https://x", Path: "a"})
			return err
		}},
		{name: "s3 import refused", status: http.StatusBadRequest, want: "from AWS S3", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportFromS3(ctx, c, ImportFromS3Input{Region: "r", BucketName: "b", FileKey: "k", AccessKeyID: "a", SecretAccessKey: "s", Path: "a"})
			return err
		}},
		{name: "git import refused", status: http.StatusUnprocessableEntity, want: "empty project", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportGit(ctx, c, ImportGitInput{ProjectID: "5", ImportURL: "https://x"})
			return err
		}},
		{name: "git import bad request", status: http.StatusBadRequest, want: "empty project", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportGit(ctx, c, ImportGitInput{ProjectID: "5", ImportURL: "https://x"})
			return err
		}},
		{name: "git import forbidden", status: http.StatusForbidden, want: "empty project", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportGit(ctx, c, ImportGitInput{ProjectID: "5", ImportURL: "https://x"})
			return err
		}},
		{name: "git import error", status: http.StatusInternalServerError, want: "project_import_git", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportGit(ctx, c, ImportGitInput{ProjectID: "5", ImportURL: "https://x"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := newRecorder(t, tt.status, `{"message":"refused"}`)
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to say %q", err, tt.want)
			}
		})
	}
}

// TestRelationsExportStatus_IntegerStatuses_AreNamedByTheirState verifies
// that the integers GitLab sends for a relation's export status and each
// batch's are published as the names of the states they store: GitLab's
// entities expose the status columns as stored, and the two models number
// their states differently. An integer no state stores is kept as its text,
// and a status that is null or left out is empty.
func TestRelationsExportStatus_IntegerStatuses_AreNamedByTheirState(t *testing.T) {
	client, _ := newRecorder(t, http.StatusOK,
		`[{"relation":"issues","status":1,"batched":true,"batches_count":3,"batches":[{"status":2,"batch_number":1},{"status":0,"batch_number":2},{"status":-1,"batch_number":3,"error":"boom"}]},`+
			`{"relation":"labels","status":-2},{"relation":"milestones","status":0},{"relation":"releases","status":-1},{"relation":"boards","status":7},{"relation":"wikis","status":null},{"relation":"snippets"}]`)
	got, err := RelationsExportStatus(t.Context(), client, RelationsExportStatusInput{ProjectID: "5"})
	if err != nil {
		t.Fatalf("RelationsExportStatus() error = %v", err)
	}
	statuses := make([]string, 0, len(got.Relations))
	for _, r := range got.Relations {
		statuses = append(statuses, r.Relation+"="+r.Status)
	}
	if want := []string{"issues=finished", "labels=pending", "milestones=started", "releases=failed", "boards=7", "wikis=", "snippets="}; !slices.Equal(statuses, want) {
		t.Errorf("statuses = %v, want %v", statuses, want)
	}
	batches := make([]string, 0, len(got.Relations[0].Batches))
	for _, b := range got.Relations[0].Batches {
		batches = append(batches, b.Status)
	}
	if want := []string{"started", "created", "failed"}; !slices.Equal(batches, want) || got.Relations[0].Batches[2].Error != "boom" {
		t.Errorf("batches = %+v, want %v with the failed batch's error", got.Relations[0].Batches, want)
	}
}

// TestRelationsExportStatus_StatusNeitherNameNorInteger_IsAnError verifies
// that a status that is neither a state's name nor a stored integer, on a
// relation or on one of its batches, fails the read with the relation it
// belongs to named, rather than being published as an empty state.
func TestRelationsExportStatus_StatusNeitherNameNorInteger_IsAnError(t *testing.T) {
	tests := []struct {
		name   string
		answer string
		want   []string
	}{
		{name: "relation status", answer: `[{"relation":"issues","status":true}]`, want: []string{`"issues"`, "neither a name nor a stored value"}},
		{name: "fractional status", answer: `{"relation":"labels","status":1.5}`, want: []string{`"labels"`, "neither a name nor a stored value"}},
		{name: "batch status", answer: `{"relation":"issues","status":1,"batches":[{"status":{},"batch_number":4}]}`, want: []string{`"issues"`, "batch 4"}},
		{name: "one status of the wrong shape", answer: `{"relation":1,"status":1}`, want: []string{"decode the export status"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := newRecorder(t, http.StatusOK, tt.answer)
			_, err := RelationsExportStatus(t.Context(), client, RelationsExportStatusInput{ProjectID: "5"})
			if err == nil {
				t.Fatal("RelationsExportStatus() succeeded, want the status refused")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to say %s", err, want)
				}
			}
		})
	}
}

// TestRelationsAndImports_RefuseBeforeAnyRequest covers the inputs refused
// before anything is sent, an overwrite the user did not confirm among them.
func TestRelationsAndImports_RefuseBeforeAnyRequest(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{"schedule without project", func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportSchedule(ctx, c, RelationsExportScheduleInput{})
			return err
		}},
		{"status with traversal", func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportStatus(ctx, c, RelationsExportStatusInput{ProjectID: ".."})
			return err
		}},
		{"download without project", func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportDownload(ctx, c, RelationsExportDownloadInput{Relation: "issues"})
			return err
		}},
		{"download without relation", func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportDownload(ctx, c, RelationsExportDownloadInput{ProjectID: "5"})
			return err
		}},
		{"relation import without path", func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImport(ctx, c, RelationImportInput{Relation: "issues", ContentBase64: "eA=="})
			return err
		}},
		{"relation import without relation", func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImport(ctx, c, RelationImportInput{Path: "a/b", ContentBase64: "eA=="})
			return err
		}},
		{"relation import without archive", func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImport(ctx, c, RelationImportInput{Path: "a/b", Relation: "issues"})
			return err
		}},
		{"relation import with both archives", func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImport(ctx, c, RelationImportInput{Path: "a/b", Relation: "issues", ContentBase64: "eA==", FilePath: "/tmp/x.tar.gz"})
			return err
		}},
		{"relation import with bad base64", func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImport(ctx, c, RelationImportInput{Path: "a/b", Relation: "issues", ContentBase64: "!!"})
			return err
		}},
		{"relation import outside the import directories", func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImport(ctx, c, RelationImportInput{Path: "a/b", Relation: "issues", FilePath: "/nonexistent/x.tar.gz"})
			return err
		}},
		{"relation imports without project", func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImportStatus(ctx, c, RelationImportStatusInput{})
			return err
		}},
		{"url import without url", func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportFromURL(ctx, c, ImportFromURLInput{Path: "a"})
			return err
		}},
		{"url import without path", func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportFromURL(ctx, c, ImportFromURLInput{URL: "https://x"})
			return err
		}},
		{"url import overwrite unconfirmed", func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportFromURL(ctx, c, ImportFromURLInput{URL: "https://x", Path: "a", Namespace: "acme", Overwrite: new(true)})
			return err
		}},
		{"s3 import without secret", func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportFromS3(ctx, c, ImportFromS3Input{Region: "r", BucketName: "b", FileKey: "k", AccessKeyID: "a", Path: "a"})
			return err
		}},
		{"s3 import overwrite unconfirmed", func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportFromS3(ctx, c, ImportFromS3Input{
				Region: "r", BucketName: "b", FileKey: "k", AccessKeyID: "a", SecretAccessKey: "s",
				Path: "a", NamespaceID: new(int64(3)), Overwrite: new(true),
			})
			return err
		}},
		{"git import without url", func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportGit(ctx, c, ImportGitInput{ProjectID: "5"})
			return err
		}},
		{"git import without project", func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportGit(ctx, c, ImportGitInput{ImportURL: "https://x"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, rec := newRecorder(t, http.StatusOK, `{}`)
			if err := tt.call(t.Context(), client); err == nil {
				t.Fatal("error = nil, want a refusal")
			}
			if _, hits := rec.request(); hits != 0 {
				t.Errorf("%d requests sent, want none", hits)
			}
		})
	}
	t.Run("cancelled relation import", func(t *testing.T) {
		client, _ := newRecorder(t, http.StatusOK, `{}`)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := RelationImport(ctx, client, RelationImportInput{Path: "a/b", Relation: "issues", ContentBase64: "eA=="}); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	})
	t.Run("cancelled url import", func(t *testing.T) {
		client, _ := newRecorder(t, http.StatusOK, `{}`)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := ImportFromURL(ctx, client, ImportFromURLInput{URL: "https://x", Path: "a"}); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	})
}

// TestSendJSON_UnbuildableRequest_IsReturned covers what no route of the
// package can give: a path with an invalid percent escape, which fails the
// build of the request and is returned before anything is sent.
func TestSendJSON_UnbuildableRequest_IsReturned(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	err := sendJSON(t.Context(), client, http.MethodGet, "projects/%zz", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid URL escape") {
		t.Fatalf("error = %v, want the path the request could not be built from", err)
	}
}

// TestRelationsExportDownload_ArchiveAtTheCeiling_ComesBackWhole holds an
// archive of exactly the size one response carries to coming back.
func TestRelationsExportDownload_ArchiveAtTheCeiling_ComesBackWhole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, toolutil.MaxDownloadBytes))
	}))
	out, err := RelationsExportDownload(t.Context(), client, RelationsExportDownloadInput{ProjectID: "5", Relation: "issues"})
	if err != nil || out.SizeBytes != toolutil.MaxDownloadBytes {
		t.Fatalf("archive = %d bytes, %v, want it whole", out.SizeBytes, err)
	}
}

// TestRelationsExportDownload_ArchiveOverTheCeiling_SaysWhereToGetIt holds a
// relation's archive to the size one response carries: one a byte over it is
// refused with the way to download it from GitLab, and not cut short.
func TestRelationsExportDownload_ArchiveOverTheCeiling_SaysWhereToGetIt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, toolutil.MaxDownloadBytes+1))
	}))
	_, err := RelationsExportDownload(t.Context(), client, RelationsExportDownloadInput{ProjectID: "5", Relation: "issues"})
	if err == nil || !toolutil.IsDownloadTooLarge(err) || !strings.Contains(err.Error(), "download it from GitLab directly") {
		t.Fatalf("error = %v, want the ceiling's refusal and where to download the archive", err)
	}
}

// TestRelationsAndImports_UnexpectedAnswers covers an answer that does not
// decode, an empty body among them, one that is an empty list, a schedule
// GitLab answers without a message, and an import whose caller said no to the
// overwrite, which asks for no confirmation.
func TestRelationsAndImports_UnexpectedAnswers(t *testing.T) {
	t.Run("overwrite false asks nothing", func(t *testing.T) {
		t.Setenv("GITLAB_MCP_YOLO_MODE", "")
		client, rec := newRecorder(t, http.StatusCreated, `{"id":11}`)
		out, err := ImportFromURL(t.Context(), client, ImportFromURLInput{URL: "https://x", Path: "a", Overwrite: new(false)})
		if _, hits := rec.request(); err != nil || hits != 1 || out.ID != 11 {
			t.Fatalf("import = %+v, %v after %d requests, want it started by one", out, err, hits)
		}
	})
	for _, body := range []string{`{"relation":`, `"text"`, ``} {
		t.Run("status "+body, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, body)
			}))
			if _, err := RelationsExportStatus(t.Context(), client, RelationsExportStatusInput{ProjectID: "5"}); err == nil {
				t.Fatal("error = nil, want the decode failure")
			}
		})
	}
	t.Run("empty status list", func(t *testing.T) {
		client, _ := newRecorder(t, http.StatusOK, `null`)
		out, err := RelationsExportStatus(t.Context(), client, RelationsExportStatusInput{ProjectID: "5"})
		if err != nil || out.Relations == nil || len(out.Relations) != 0 {
			t.Fatalf("status = %+v, %v; want an empty list", out, err)
		}
	})
	t.Run("schedule without a message", func(t *testing.T) {
		client, _ := newRecorder(t, http.StatusAccepted, `{}`)
		out, err := RelationsExportSchedule(t.Context(), client, RelationsExportScheduleInput{ProjectID: "5"})
		if err != nil || out.Message != "Relations export scheduled" {
			t.Fatalf("schedule = %+v, %v; want the export said to be scheduled", out, err)
		}
	})
}

// TestRelationsAndImports_CarryTheCallersContext holds each request to the
// handler's context.
func TestRelationsAndImports_CarryTheCallersContext(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	calls := map[string]func(context.Context, *gitlab.Client) error{
		"schedule": func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportSchedule(ctx, c, RelationsExportScheduleInput{ProjectID: "5"})
			return err
		},
		"status": func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportStatus(ctx, c, RelationsExportStatusInput{ProjectID: "5"})
			return err
		},
		"download": func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationsExportDownload(ctx, c, RelationsExportDownloadInput{ProjectID: "5", Relation: "issues"})
			return err
		},
		"relation import": func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImport(ctx, c, RelationImportInput{Path: "a/b", Relation: "issues", ContentBase64: "eA=="})
			return err
		},
		"relation imports": func(ctx context.Context, c *gitlab.Client) error {
			_, err := RelationImportStatus(ctx, c, RelationImportStatusInput{ProjectID: "5"})
			return err
		},
		"url import": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportFromURL(ctx, c, ImportFromURLInput{URL: "https://x", Path: "a"})
			return err
		},
		"s3 import": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportFromS3(ctx, c, ImportFromS3Input{Region: "r", BucketName: "b", FileKey: "k", AccessKeyID: "a", SecretAccessKey: "s", Path: "a"})
			return err
		},
		"git import": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportGit(ctx, c, ImportGitInput{ProjectID: "5", ImportURL: "https://x"})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestRelationsMarkdown renders each output, escapes what GitLab authored
// and names the next step.
func TestRelationsMarkdown(t *testing.T) {
	text := func(t *testing.T, got *mcp.CallToolResult) string {
		t.Helper()
		var b strings.Builder
		for _, content := range got.Content {
			if text, ok := content.(*mcp.TextContent); ok {
				b.WriteString(text.Text)
			}
		}
		return b.String()
	}
	tests := []struct {
		name string
		got  string
		want []string
	}{
		{"message", text(t, FormatMessageMarkdown(MessageOutput{Message: "202 Accepted"})), []string{"Relations Export", "202 Accepted", "project.relations_export_status"}},
		{
			"status", text(t, FormatRelationsExportStatusMarkdown(RelationsExportStatusOutput{Relations: []RelationExportOutput{{Relation: "issues", Status: "failed", Error: "a | b"}}})),
			[]string{"issues", "a &#124; b", "project.relations_export_download"},
		},
		{"status empty", text(t, FormatRelationsExportStatusMarkdown(RelationsExportStatusOutput{})), []string{"No relation has been exported"}},
		{
			"import", text(t, FormatRelationImportMarkdown(RelationImportOutput{ID: 3, Relation: "issues", ProjectPath: "acme/app"})),
			[]string{"Relation Import 3", "acme/app", "project.relation_import_status"},
		},
		{"imports", text(t, FormatRelationImportListMarkdown(RelationImportListOutput{Imports: []RelationImportItem{{ID: 3, Relation: "issues", Status: "finished"}}})), []string{"finished"}},
		{"imports empty", text(t, FormatRelationImportListMarkdown(RelationImportListOutput{})), []string{"no relation import"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.want {
				if !strings.Contains(tt.got, want) {
					t.Errorf("markdown lacks %q: %s", want, tt.got)
				}
			}
		})
	}
	if FormatMessageMarkdown(MessageOutput{}) != nil || FormatRelationImportMarkdown(RelationImportOutput{}) != nil {
		t.Error("an empty message or import rendered a result, want none")
	}
}

// TestRemoteImportTarget_NamesWhereTheImportGoes holds the confirmation's
// target to the namespace the call names, however it names it.
func TestRemoteImportTarget_NamesWhereTheImportGoes(t *testing.T) {
	tests := []struct {
		target RemoteImportTarget
		want   string
	}{
		{RemoteImportTarget{Path: "app"}, "app"},
		{RemoteImportTarget{Path: "app", NamespacePath: "acme"}, "acme/app"},
		{RemoteImportTarget{Path: "app", Namespace: "legacy"}, "legacy/app"},
		{RemoteImportTarget{Path: "app", NamespaceID: new(int64(9))}, "namespace 9/app"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := tt.target.target(); got != tt.want {
				t.Errorf("target() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRelationImport_InlineArchiveOverTheCeiling_IsRefusedBeforeAnyRequest
// holds an inline archive to the configured upload ceiling, which a file
// path is held to as well: an archive one byte over it is refused before
// anything is sent, and one at the ceiling is sent.
func TestRelationImport_InlineArchiveOverTheCeiling_IsRefusedBeforeAnyRequest(t *testing.T) {
	original := toolutil.GetUploadConfig()
	toolutil.SetUploadConfig(4)
	t.Cleanup(func() { toolutil.SetUploadConfig(original.MaxFileSize) })

	var hits sync.Map
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Store(r.URL.Path, true)
		testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"relation":"issues","status":"created"}`)
	}))
	over := base64.StdEncoding.EncodeToString([]byte("12345"))
	if _, err := RelationImport(t.Context(), client, RelationImportInput{Path: "a/b", Relation: "issues", ContentBase64: over}); err == nil || !strings.Contains(err.Error(), "maximum allowed size") {
		t.Fatalf("error = %v, want the upload ceiling's refusal", err)
	}
	if _, sent := hits.Load("/api/v4/projects/import-relation"); sent {
		t.Fatal("the oversized archive was sent")
	}
	at := base64.StdEncoding.EncodeToString([]byte("1234"))
	if _, err := RelationImport(t.Context(), client, RelationImportInput{Path: "a/b", Relation: "issues", ContentBase64: at}); err != nil {
		t.Fatalf("an archive at the ceiling was refused: %v", err)
	}
}

// TestRelationImport_FileArchiveOverTheCeiling_IsRefusedBeforeAnyRequest
// holds an archive named by file_path to the configured upload ceiling, as
// an inline one is: a file one byte over it is refused before anything is
// sent, and one at the ceiling is sent whole.
func TestRelationImport_FileArchiveOverTheCeiling_IsRefusedBeforeAnyRequest(t *testing.T) {
	original := toolutil.GetUploadConfig()
	toolutil.SetUploadConfig(4)
	t.Cleanup(func() { toolutil.SetUploadConfig(original.MaxFileSize) })

	var sent sync.Map
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent.Store(r.URL.Path, string(body))
		testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"relation":"issues","status":"created"}`)
	}))
	dir := t.TempDir()
	over := filepath.Join(dir, "over.tar.gz")
	at := filepath.Join(dir, "at.tar.gz")
	if err := errors.Join(os.WriteFile(over, []byte("12345"), 0o600), os.WriteFile(at, []byte("1234"), 0o600)); err != nil {
		t.Fatalf("write archives: %v", err)
	}
	if _, err := RelationImport(t.Context(), client, RelationImportInput{Path: "a/b", Relation: "issues", FilePath: over}); err == nil || !strings.Contains(err.Error(), "maximum allowed size") {
		t.Fatalf("error = %v, want the upload ceiling's refusal", err)
	}
	if _, ok := sent.Load("/api/v4/projects/import-relation"); ok {
		t.Fatal("the oversized archive was sent")
	}
	if _, err := RelationImport(t.Context(), client, RelationImportInput{Path: "a/b", Relation: "issues", FilePath: at}); err != nil {
		t.Fatalf("an archive at the ceiling was refused: %v", err)
	}
	if body, _ := sent.Load("/api/v4/projects/import-relation"); !strings.Contains(body.(string), "1234") {
		t.Errorf("the request body does not carry the whole archive: %v", body)
	}
}

// TestRelationImport_ArchiveThatGrowsAfterItsCheck_IsRefusedBeforeAnyRequest
// holds a file that grows past the ceiling between the size check of its
// path and its read to the ceiling: the read that crosses it fails the body
// before it is built, and GitLab is sent nothing.
func TestRelationImport_ArchiveThatGrowsAfterItsCheck_IsRefusedBeforeAnyRequest(t *testing.T) {
	withUploadCeiling(t, 4)
	growingArchive(t)
	archive := filepath.Join(t.TempDir(), "relation.tar.gz")
	if err := os.WriteFile(archive, []byte("1234"), 0o600); err != nil {
		t.Fatalf("write archive: %v", err)
	}
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := RelationImport(t.Context(), client, RelationImportInput{Path: "a/b", Relation: "issues", FilePath: archive})
	if err == nil || !strings.Contains(err.Error(), "project_relation_import: file exceeds maximum allowed size of 4 bytes") {
		t.Fatalf("error = %v, want the read past the ceiling refused", err)
	}
}

// TestRelationImport_ArchiveThatWillNotRead_IsRefusedBeforeAnyRequest holds
// an archive that passed its check and fails its read, handed over already
// closed, which fails on every platform: the failure is the read's rather
// than the ceiling's, and GitLab is sent nothing.
func TestRelationImport_ArchiveThatWillNotRead_IsRefusedBeforeAnyRequest(t *testing.T) {
	original := openArchive
	t.Cleanup(func() { openArchive = original })
	openArchive = func(name string) (*os.File, error) {
		f, err := original(name)
		if err != nil {
			return nil, err
		}
		return f, f.Close()
	}
	archive := filepath.Join(t.TempDir(), "relation.tar.gz")
	if err := os.WriteFile(archive, []byte("1234"), 0o600); err != nil {
		t.Fatalf("write archive: %v", err)
	}
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := RelationImport(t.Context(), client, RelationImportInput{Path: "a/b", Relation: "issues", FilePath: archive})
	if err == nil || !strings.HasPrefix(err.Error(), "project_relation_import: ") || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("error = %v, want the read of the closed archive named", err)
	}
}
