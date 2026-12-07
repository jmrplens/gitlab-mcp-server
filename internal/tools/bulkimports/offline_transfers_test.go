// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// offline_transfers_test.go covers the four offline transfer actions: the
// route, query and body each sends, the one storage configuration and one
// import scope each demands before any request, what they publish with no
// credential in it, the table and card, the hints of GitLab's refusals and
// the context each request carries.
package bulkimports

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// offlineSecret is the credential the tests hand GitLab, which no output may
// carry.
const offlineSecret = "SecretAccessKeyThatMustNotLeak"

// offlineExportJSON is one API::Entities::Import::Offline::Export.
const offlineExportJSON = `{"id":4,"status":"started","source_hostname":"https://gitlab.example","bucket":"transfer","export_prefix":"export_4","has_failures":false,"created_at":"2026-12-04T10:00:00Z","updated_at":"2026-12-04T10:01:00Z"}`

// offlineRequest is what one request carried.
type offlineRequest struct {
	method, path, query, body string
}

// offlineClient answers every request with status and body and stores what
// the request carried.
func offlineClient(t *testing.T, status int, body string, got *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		got.Store(offlineRequest{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, body: strings.TrimSpace(string(payload))})
		testutil.RespondJSON(w, status, body)
	}))
}

// awsStorage is a bucket reached through AWS S3.
func awsStorage() ObjectStorageInput {
	return ObjectStorageInput{Bucket: "transfer", AWSS3: &AWSS3Configuration{AccessKeyID: "AKIA", SecretAccessKey: offlineSecret, Region: "eu-west-1"}}
}

// TestOfflineExportList_SendsTheFiltersAndPublishesThePage holds the list to
// its route and query and to the page it publishes.
func TestOfflineExportList_SendsTheFiltersAndPublishesThePage(t *testing.T) {
	var got atomic.Value
	out, err := OfflineExportList(t.Context(), offlineClient(t, http.StatusOK, "["+offlineExportJSON+"]", &got),
		OfflineExportListInput{Status: "started", Sort: "asc", Page: 1, PerPage: 5})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(offlineRequest); req.method != http.MethodGet || req.path != "/api/v4/offline_exports" || req.query != "page=1&per_page=5&sort=asc&status=started" {
		t.Errorf("request = %+v", req)
	}
	if len(out.Exports) != 1 || out.Exports[0].ExportPrefix != "export_4" {
		t.Errorf("output = %+v", out)
	}
	if md := FormatOfflineExportListMarkdown(out); !strings.Contains(md, "| 4 | started | transfer | export_4 |") || !strings.Contains(md, actionOfflineExportGet) {
		t.Errorf("markdown = %s", md)
	}
	if empty := FormatOfflineExportListMarkdown(OfflineExportListOutput{}); empty != toolutil.EmptyMessage("offline transfer exports") {
		t.Errorf("empty = %q", empty)
	}
}

// TestOfflineExportGet_SendsTheID holds the read to its route and card.
func TestOfflineExportGet_SendsTheID(t *testing.T) {
	var got atomic.Value
	out, err := OfflineExportGet(t.Context(), offlineClient(t, http.StatusOK, offlineExportJSON, &got), OfflineExportGetInput{ID: 4})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(offlineRequest); req.method != http.MethodGet || req.path != "/api/v4/offline_exports/4" {
		t.Errorf("request = %+v", req)
	}
	if md := FormatOfflineExportMarkdown(out); !strings.Contains(md, "`export_4`") || !strings.Contains(md, actionOfflineExportList) {
		t.Errorf("card = %s", md)
	}
}

// TestOfflineCreates_SendTheBucketAndPublishNoCredential holds the export
// and the import to their route and body, the credentials in the body only,
// and their outputs to carrying none.
func TestOfflineCreates_SendTheBucketAndPublishNoCredential(t *testing.T) {
	var got atomic.Value
	exported, err := OfflineExportCreate(t.Context(), offlineClient(t, http.StatusCreated, offlineExportJSON, &got),
		OfflineExportCreateInput{ObjectStorageInput: awsStorage(), Entities: []OfflineExportEntity{{FullPath: "g/p"}}})
	if err != nil {
		t.Fatalf("export error: %v", err)
	}
	req := got.Load().(offlineRequest)
	if req.method != http.MethodPost || req.path != "/api/v4/offline_exports" || req.query != "" ||
		req.body != `{"bucket":"transfer","aws_s3_configuration":{"aws_access_key_id":"AKIA","aws_secret_access_key":"`+offlineSecret+`","region":"eu-west-1"},"entities":[{"full_path":"g/p"}]}` {
		t.Errorf("export request = %+v", req)
	}
	imported, err := OfflineImportCreate(t.Context(), offlineClient(t, http.StatusCreated,
		`{"id":9,"status":"created","source_type":"offline","created_at":"2026-12-04T10:00:00Z","updated_at":"2026-12-04T10:00:00Z"}`, &got),
		OfflineImportCreateInput{ObjectStorageInput: awsStorage(), ExportPrefix: "export_4", ImportAll: &OfflineImportAll{DestinationNamespace: "imported"}})
	if err != nil {
		t.Fatalf("import error: %v", err)
	}
	req = got.Load().(offlineRequest)
	if req.path != "/api/v4/offline_imports" || !strings.Contains(req.body, `"export_prefix":"export_4","import_all":{"destination_namespace":"imported"}`) {
		t.Errorf("import request = %+v", req)
	}
	if imported.ID != 9 || imported.SourceType != "offline" {
		t.Errorf("import output = %+v", imported)
	}
	assertNoCredential(t, exported)
	assertNoCredential(t, imported)
}

// assertNoCredential fails the test when an output carries the credential
// the call was given.
func assertNoCredential(t *testing.T, out any) {
	t.Helper()
	published, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("encoding the output: %v", err)
	}
	if strings.Contains(string(published), offlineSecret) {
		t.Errorf("a credential was published: %s", published)
	}
}

// TestOfflineCreates_Refusals_SendNothing holds a missing bucket, other than
// one storage configuration, no entity, and an import with neither or both
// scopes to a refusal before any request.
func TestOfflineCreates_Refusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	twoStorages := awsStorage()
	twoStorages.GCSADC = &GCSADCConfiguration{GoogleProject: "p"}
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "no bucket", want: "bucket", call: func(ctx context.Context) error {
			_, err := OfflineExportCreate(ctx, client, OfflineExportCreateInput{Entities: []OfflineExportEntity{{FullPath: "g"}}})
			return err
		}},
		{name: "no storage", want: "exactly one of aws_s3_configuration", call: func(ctx context.Context) error {
			_, err := OfflineExportCreate(ctx, client, OfflineExportCreateInput{Bucket: "b", Entities: []OfflineExportEntity{{FullPath: "g"}}})
			return err
		}},
		{name: "two storages", want: "exactly one of aws_s3_configuration", call: func(ctx context.Context) error {
			_, err := OfflineExportCreate(ctx, client, OfflineExportCreateInput{ObjectStorageInput: twoStorages, Entities: []OfflineExportEntity{{FullPath: "g"}}})
			return err
		}},
		{name: "no entity", want: "entities", call: func(ctx context.Context) error {
			_, err := OfflineExportCreate(ctx, client, OfflineExportCreateInput{ObjectStorageInput: awsStorage()})
			return err
		}},
		{name: "blank entity", want: "full_path", call: func(ctx context.Context) error {
			_, err := OfflineExportCreate(ctx, client, OfflineExportCreateInput{ObjectStorageInput: awsStorage(), Entities: []OfflineExportEntity{{}}})
			return err
		}},
		{name: "import without prefix", want: "export_prefix", call: func(ctx context.Context) error {
			_, err := OfflineImportCreate(ctx, client, OfflineImportCreateInput{ObjectStorageInput: awsStorage(), ImportAll: &OfflineImportAll{}})
			return err
		}},
		{name: "import without scope", want: "entities or import_all", call: func(ctx context.Context) error {
			_, err := OfflineImportCreate(ctx, client, OfflineImportCreateInput{ObjectStorageInput: awsStorage(), ExportPrefix: "e"})
			return err
		}},
		{name: "import all without a destination", want: "import_all.destination_namespace", call: func(ctx context.Context) error {
			_, err := OfflineImportCreate(ctx, client, OfflineImportCreateInput{ObjectStorageInput: awsStorage(), ExportPrefix: "e", ImportAll: &OfflineImportAll{}})
			return err
		}},
		{name: "import all with a blank destination", want: "import_all.destination_namespace", call: func(ctx context.Context) error {
			_, err := OfflineImportCreate(ctx, client, OfflineImportCreateInput{ObjectStorageInput: awsStorage(), ExportPrefix: "e", ImportAll: &OfflineImportAll{DestinationNamespace: "  "}})
			return err
		}},
		{name: "import with both scopes", want: "entities or import_all", call: func(ctx context.Context) error {
			_, err := OfflineImportCreate(ctx, client, OfflineImportCreateInput{
				ObjectStorageInput: awsStorage(), ExportPrefix: "e", ImportAll: &OfflineImportAll{DestinationNamespace: "d"},
				Entities: []OfflineImportEntity{{SourceType: "group_entity", SourceFullPath: "g", DestinationNamespace: "d"}},
			})
			return err
		}},
		{name: "get without id", want: "id", call: func(ctx context.Context) error {
			_, err := OfflineExportGet(ctx, client, OfflineExportGetInput{})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := OfflineExportList(ended, client, OfflineExportListInput{}); !errors.Is(err, context.Canceled) {
		t.Errorf("error on an ended context = %v, want context.Canceled", err)
	}
}

// TestOfflineRefusals_CarryTheirHints holds GitLab's 404, 422, 429 and 403
// to the way out each names.
func TestOfflineRefusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{status: http.StatusNotFound, want: "offline_transfer_exports"},
		{status: http.StatusUnprocessableEntity, want: "credentials given"},
		{status: http.StatusTooManyRequests, want: "Wait before"},
		{status: http.StatusForbidden, want: "refused"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var got atomic.Value
			_, err := OfflineExportCreate(t.Context(), offlineClient(t, tt.status, `{"message":"refused"}`, &got),
				OfflineExportCreateInput{ObjectStorageInput: awsStorage(), Entities: []OfflineExportEntity{{FullPath: "g"}}})
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), offlineSecret) {
				t.Errorf("error = %v, want one naming %q and no credential", err, tt.want)
			}
		})
	}
}

// TestOfflineRequests_CarryTheCallersContext proves each action hands its
// context to the request it sends.
func TestOfflineRequests_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := OfflineExportList(ctx, c, OfflineExportListInput{})
			return err
		}},
		{name: "get", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := OfflineExportGet(ctx, c, OfflineExportGetInput{ID: 1})
			return err
		}},
		{name: "export", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := OfflineExportCreate(ctx, c, OfflineExportCreateInput{ObjectStorageInput: awsStorage(), Entities: []OfflineExportEntity{{FullPath: "g"}}})
			return err
		}},
		{name: "import", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := OfflineImportCreate(ctx, c, OfflineImportCreateInput{ObjectStorageInput: awsStorage(), ExportPrefix: "e", ImportAll: &OfflineImportAll{DestinationNamespace: "d"}})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}
