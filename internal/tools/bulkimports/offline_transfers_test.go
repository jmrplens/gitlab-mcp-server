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
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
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

// TestOfflineImportList_SendsTheFiltersAndPublishesThePage holds the import
// list to its route and query, to the fields of its entity, and an answer of
// null to an empty list.
func TestOfflineImportList_SendsTheFiltersAndPublishesThePage(t *testing.T) {
	var got atomic.Value
	out, err := OfflineImportList(t.Context(), offlineClient(t, http.StatusOK, `[{"id":9,"status":"timeout","bucket":"transfer","export_prefix":"export_4","has_failures":true,"created_at":"2026-12-04T10:00:00Z","updated_at":"2026-12-04T10:01:00Z"}]`, &got),
		OfflineImportListInput{Status: "timeout", Sort: "asc", Page: 2, PerPage: 5})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(offlineRequest); req.method != http.MethodGet || req.path != "/api/v4/offline_imports" || req.query != "page=2&per_page=5&sort=asc&status=timeout" {
		t.Errorf("request = %+v", req)
	}
	want := OfflineImport{ID: 9, Status: "timeout", Bucket: "transfer", ExportPrefix: "export_4", HasFailures: true, CreatedAt: "2026-12-04T10:00:00Z", UpdatedAt: "2026-12-04T10:01:00Z"}
	if len(out.Imports) != 1 || out.Imports[0] != want {
		t.Errorf("output = %+v, want %+v", out.Imports, want)
	}
	if md := FormatOfflineImportListMarkdown(out); !strings.Contains(md, "| 9 | timeout | transfer | export_4 |") || !strings.Contains(md, "admin.bulk_import_get") {
		t.Errorf("markdown = %s", md)
	}
	if empty := FormatOfflineImportListMarkdown(OfflineImportListOutput{}); empty != toolutil.EmptyMessage("offline transfer imports") {
		t.Errorf("empty = %q", empty)
	}
}

// TestOfflineExportCancel_SendsTheIDAndPublishesTheExport holds the cancel to
// its route and to the export GitLab answers with.
func TestOfflineExportCancel_SendsTheIDAndPublishesTheExport(t *testing.T) {
	var got atomic.Value
	out, err := OfflineExportCancel(t.Context(), offlineClient(t, http.StatusOK, `{"id":4,"status":"canceled","has_failures":false}`, &got), OfflineExportGetInput{ID: 4})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(offlineRequest); req.method != http.MethodPost || req.path != "/api/v4/offline_exports/4/cancel" || req.body != "" {
		t.Errorf("request = %+v", req)
	}
	if out.ID != 4 || out.Status != "canceled" {
		t.Errorf("output = %+v, want export 4 canceled", out)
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

// offlineConfiguration is one of the five object storage configurations,
// every field set, and the params GitLab reads from it.
type offlineConfiguration struct {
	name    string
	storage ObjectStorageInput
	params  map[string]string
}

// offlineConfigurations are the five configurations an offline transfer
// reaches its bucket with, each with every field its input offers.
func offlineConfigurations() []offlineConfiguration {
	yes, no := true, false
	return []offlineConfiguration{
		{
			name: "aws s3",
			storage: ObjectStorageInput{AWSS3: &AWSS3Configuration{
				AccessKeyID: "AKIA", SecretAccessKey: offlineSecret, Region: "eu-west-1", PathStyle: &yes,
			}},
			params: map[string]string{
				"aws_s3_configuration[aws_access_key_id]": "AKIA", "aws_s3_configuration[aws_secret_access_key]": offlineSecret,
				"aws_s3_configuration[region]": "eu-west-1", "aws_s3_configuration[path_style]": "true",
			},
		},
		{
			name: "s3 compatible",
			storage: ObjectStorageInput{S3Compatible: &S3CompatibleConfiguration{
				AccessKeyID: "minio", SecretAccessKey: offlineSecret, Region: "local", Endpoint: "https://minio.example", PathStyle: &no,
			}},
			params: map[string]string{
				"s3_compatible_configuration[aws_access_key_id]": "minio", "s3_compatible_configuration[aws_secret_access_key]": offlineSecret,
				"s3_compatible_configuration[region]": "local", "s3_compatible_configuration[endpoint]": "https://minio.example",
				"s3_compatible_configuration[path_style]": "false",
			},
		},
		{
			name:    "gcs",
			storage: ObjectStorageInput{GCS: &GCSConfiguration{GoogleProject: "proj", GoogleJSONKeyString: offlineSecret}},
			params: map[string]string{
				"gcs_configuration[google_project]": "proj", "gcs_configuration[google_json_key_string]": offlineSecret,
			},
		},
		{
			name: "gcs hmac",
			storage: ObjectStorageInput{GCSHMAC: &GCSHMACConfiguration{
				AccessKeyID: "GOOG", SecretAccessKey: offlineSecret, Region: "auto", PathStyle: &yes,
			}},
			params: map[string]string{
				"gcs_hmac_configuration[google_storage_access_key_id]": "GOOG", "gcs_hmac_configuration[google_storage_secret_access_key]": offlineSecret,
				"gcs_hmac_configuration[region]": "auto", "gcs_hmac_configuration[path_style]": "true",
			},
		},
		{
			name:    "gcs adc",
			storage: ObjectStorageInput{GCSADC: &GCSADCConfiguration{GoogleProject: "proj"}},
			params:  map[string]string{"gcs_adc_configuration[google_project]": "proj"},
		},
	}
}

// TestOfflineCreates_SendEveryParamTheInputOffers holds the export and the
// import to sending every param their input offers, under the name GitLab
// declares and with the value given: the bucket, every field of each of the
// five storage configurations, every field of an entity, and the import's
// prefix and either of its two scopes, each scope by a call of its own since
// GitLab takes one.
func TestOfflineCreates_SendEveryParamTheInputOffers(t *testing.T) {
	importEntity := OfflineImportEntity{SourceType: "project_entity", SourceFullPath: "g/p", DestinationNamespace: "imported", DestinationSlug: "p2"}
	for _, configuration := range offlineConfigurations() {
		storage := configuration.storage
		storage.Bucket = "transfer"
		calls := []struct {
			name   string
			params map[string]string
			call   func(context.Context, *gitlabclient.Client) error
		}{
			{
				name: "export", params: map[string]string{"entities[full_path]": "g/p"},
				call: func(ctx context.Context, client *gitlabclient.Client) error {
					_, err := OfflineExportCreate(ctx, client, OfflineExportCreateInput{ObjectStorageInput: storage, Entities: []OfflineExportEntity{{FullPath: "g/p"}}})
					return err
				},
			},
			{
				name: "import of entities",
				params: map[string]string{
					"export_prefix": "export_4", "entities[source_type]": "project_entity", "entities[source_full_path]": "g/p",
					"entities[destination_namespace]": "imported", "entities[destination_slug]": "p2",
				},
				call: func(ctx context.Context, client *gitlabclient.Client) error {
					_, err := OfflineImportCreate(ctx, client, OfflineImportCreateInput{ObjectStorageInput: storage, ExportPrefix: "export_4", Entities: []OfflineImportEntity{importEntity}})
					return err
				},
			},
			{
				name:   "import of everything",
				params: map[string]string{"export_prefix": "export_4", "import_all[destination_namespace]": "imported"},
				call: func(ctx context.Context, client *gitlabclient.Client) error {
					_, err := OfflineImportCreate(ctx, client, OfflineImportCreateInput{ObjectStorageInput: storage, ExportPrefix: "export_4", ImportAll: &OfflineImportAll{DestinationNamespace: "imported"}})
					return err
				},
			},
		}
		for _, tc := range calls {
			t.Run(tc.name+" through "+configuration.name, func(t *testing.T) {
				var got atomic.Value
				if err := tc.call(t.Context(), offlineClient(t, http.StatusCreated, offlineExportJSON, &got)); err != nil {
					t.Fatalf("error: %v", err)
				}
				want := map[string]string{"bucket": "transfer"}
				maps.Copy(want, configuration.params)
				maps.Copy(want, tc.params)
				assertOfflineParams(t, offlineParams(t, got.Load().(offlineRequest).body), want)
			})
		}
	}
}

// assertOfflineParams holds the params a request sent to the ones wanted,
// each with its value, a param sent and not wanted failing as one wanted and
// missing does.
func assertOfflineParams(t *testing.T, sent, want map[string]string) {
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

// offlineParams flattens a JSON body into the params GitLab reads from it, a
// member of an object, or of each object of an array, spelled as Grape
// spells it (aws_s3_configuration[region], entities[full_path]), each value
// as its text.
func offlineParams(t *testing.T, body string) map[string]string {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(body))
	decoder.UseNumber()
	var fields map[string]any
	if err := decoder.Decode(&fields); err != nil {
		t.Fatalf("body %s is not a JSON object: %v", body, err)
	}
	params := map[string]string{}
	for key, value := range fields {
		members := []any{value}
		if list, isList := value.([]any); isList {
			members = list
		}
		for _, member := range members {
			object, isObject := member.(map[string]any)
			if !isObject {
				params[key] = fmt.Sprint(member)
				continue
			}
			for name, memberValue := range object {
				params[key+"["+name+"]"] = fmt.Sprint(memberValue)
			}
		}
	}
	return params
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
		{name: "cancel without id", want: "id", call: func(ctx context.Context) error {
			_, err := OfflineExportCancel(ctx, client, OfflineExportGetInput{})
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
}

// offlineCall is one offline transfer action called with valid input, the
// operation its errors name and the request it sends.
type offlineCall struct {
	name, op, method, path string
	call                   func(context.Context, *gitlabclient.Client) error
}

// offlineCalls is every offline transfer action.
func offlineCalls() []offlineCall {
	return []offlineCall{
		{name: "list", op: opOfflineExportList, method: http.MethodGet, path: "/api/v4/offline_exports", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := OfflineExportList(ctx, c, OfflineExportListInput{})
			return err
		}},
		{name: "get", op: opOfflineExportGet, method: http.MethodGet, path: "/api/v4/offline_exports/1", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := OfflineExportGet(ctx, c, OfflineExportGetInput{ID: 1})
			return err
		}},
		{name: "cancel", op: opOfflineExportCancel, method: http.MethodPost, path: "/api/v4/offline_exports/1/cancel", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := OfflineExportCancel(ctx, c, OfflineExportGetInput{ID: 1})
			return err
		}},
		{name: "import list", op: opOfflineImportList, method: http.MethodGet, path: "/api/v4/offline_imports", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := OfflineImportList(ctx, c, OfflineImportListInput{})
			return err
		}},
		{name: "export", op: opOfflineExportCreate, method: http.MethodPost, path: "/api/v4/offline_exports", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := OfflineExportCreate(ctx, c, OfflineExportCreateInput{ObjectStorageInput: awsStorage(), Entities: []OfflineExportEntity{{FullPath: "g"}}})
			return err
		}},
		{name: "import", op: opOfflineImportCreate, method: http.MethodPost, path: "/api/v4/offline_imports", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := OfflineImportCreate(ctx, c, OfflineImportCreateInput{ObjectStorageInput: awsStorage(), ExportPrefix: "e", ImportAll: &OfflineImportAll{DestinationNamespace: "d"}})
			return err
		}},
	}
}

// TestOfflineRequests_NotBuilt_EndTheAction verifies a request client-go does
// not build ends the action with that error under the action's name, and is
// the only one asked for.
func TestOfflineRequests_NotBuilt_EndTheAction(t *testing.T) {
	for _, tt := range offlineCalls() {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want it under %q", err, tt.op)
			}
		})
	}
}

// TestOfflineRequests_OnAnEndedContext_AnswerItsErrorAlone verifies every
// action called after its context ended answers the context's error with
// nothing around it, and sends nothing.
func TestOfflineRequests_OnAnEndedContext_AnswerItsErrorAlone(t *testing.T) {
	for _, tt := range offlineCalls() {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := tt.call(testutil.CancelledCtx(t), client); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %q alone", err, context.Canceled)
			}
		})
	}
}

// TestOfflineRefusals_CarryTheirHints holds GitLab's 404, 400, 422, 429 and
// 403 to the way out each names.
func TestOfflineRefusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{status: http.StatusNotFound, want: "offline_transfer_exports"},
		{status: http.StatusBadRequest, want: "credentials given"},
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
	for _, tt := range offlineCalls() {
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
