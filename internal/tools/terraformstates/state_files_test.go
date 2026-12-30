// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// state_files_test.go covers the three Terraform state file actions: the
// download of the latest version and of one version by serial, read under the
// download ceiling, and the write of a state document with the lock ID in its
// query. It holds each to its route and body, the refusals before any
// request, the hints GitLab's refusals carry and the context each request
// carries.
package terraformstates

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// stateDocument is a state as terraform writes it.
const stateDocument = `{"version":4,"serial":3,"lineage":"6e2c","resources":[]}`

// fileRequest is what one request carried.
type fileRequest struct {
	method, path, query, body string
}

// fileClient answers every request with status and body as raw bytes and
// stores what the request carried.
func fileClient(t *testing.T, status int, body string, got *atomic.Value) *gitlab.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		got.Store(fileRequest{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(sent)})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
}

// TestStateFile_Downloads_SendTheRouteAndPublishTheDocument holds both
// downloads to their route and to the document they publish as text.
func TestStateFile_Downloads_SendTheRouteAndPublishTheDocument(t *testing.T) {
	tests := []struct {
		name   string
		call   func(context.Context, *gitlab.Client) (StateFileOutput, error)
		path   string
		serial uint64
	}{
		{name: "latest", call: func(ctx context.Context, c *gitlab.Client) (StateFileOutput, error) {
			return Download(ctx, c, DownloadInput{ProjectID: "group/project", Name: "prod env"})
		}, path: "/api/v4/projects/group%2Fproject/terraform/state/prod%20env"},
		{name: "version", call: func(ctx context.Context, c *gitlab.Client) (StateFileOutput, error) {
			return DownloadVersion(ctx, c, DownloadVersionInput{ProjectID: "42", Name: "prod", Serial: 3})
		}, path: "/api/v4/projects/42/terraform/state/prod/versions/3", serial: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			out, err := tt.call(t.Context(), fileClient(t, http.StatusOK, stateDocument, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(fileRequest); sent.method != http.MethodGet || sent.path != tt.path {
				t.Errorf("request = %+v, want GET %s", sent, tt.path)
			}
			if out.Content != stateDocument || out.ContentBase64 != "" || out.SizeBytes != len(stateDocument) || out.Serial != tt.serial {
				t.Errorf("output = %+v, want the document as text, its size and serial %d", out, tt.serial)
			}
		})
	}
}

// TestStateFile_Download_NotUTF8_IsPublishedBase64 holds a body that is not
// text to the base64 field, leaving the text field empty.
func TestStateFile_Download_NotUTF8_IsPublishedBase64(t *testing.T) {
	var got atomic.Value
	out, err := Download(t.Context(), fileClient(t, http.StatusOK, "\xff\xfe", &got), DownloadInput{ProjectID: "1", Name: "s"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if out.Content != "" || out.ContentBase64 != "//4=" || out.SizeBytes != 2 {
		t.Errorf("output = %+v, want the two bytes base64-encoded", out)
	}
}

// TestStateFile_Download_NoVersion_IsAnEmptyDocument holds the 204 GitLab
// answers a state with no version to an empty document rather than an error.
func TestStateFile_Download_NoVersion_IsAnEmptyDocument(t *testing.T) {
	var got atomic.Value
	out, err := Download(t.Context(), fileClient(t, http.StatusNoContent, "", &got), DownloadInput{ProjectID: "1", Name: "s"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if out.SizeBytes != 0 || out.Content != "" || out.ContentBase64 != "" {
		t.Errorf("output = %+v, want an empty document", out)
	}
}

// TestStateFile_Download_NotFound_CarriesTheHint holds a 404 of either
// download to the hint naming the list.
func TestStateFile_Download_NotFound_CarriesTheHint(t *testing.T) {
	var got atomic.Value
	client := fileClient(t, http.StatusNotFound, `{"message":"404 Not Found"}`, &got)
	_, err := DownloadVersion(t.Context(), client, DownloadVersionInput{ProjectID: "1", Name: "s", Serial: 9})
	if err == nil || !strings.Contains(err.Error(), "admin.terraform_state_list") {
		t.Errorf("error = %v, want the hint naming admin.terraform_state_list", err)
	}
}

// TestStateFile_Downloads_Ceiling_IsTheLargestStateReturned holds both
// downloads to the shared ceiling from both sides: a state of exactly that
// many bytes is returned whole, and one byte more is refused with the way out
// named, never answered as a prefix of the document. The client's own ceiling,
// below the shared one, is refused the same way.
func TestStateFile_Downloads_Ceiling_IsTheLargestStateReturned(t *testing.T) {
	serve := func(t *testing.T, size int) *gitlab.Client {
		t.Helper()
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(make([]byte, size))
		}))
	}
	refused := func(t *testing.T, out StateFileOutput, err error) {
		t.Helper()
		if !errors.Is(err, gitlab.ErrResponseTooLarge) || !strings.Contains(err.Error(), hintStateDownloadTooLarge) || out.SizeBytes != 0 {
			t.Errorf("got %d bytes, error = %v, want the ceiling refused with its hint", out.SizeBytes, err)
		}
	}
	for name, call := range map[string]func(context.Context, *gitlab.Client) (StateFileOutput, error){
		"latest": func(ctx context.Context, c *gitlab.Client) (StateFileOutput, error) {
			return Download(ctx, c, DownloadInput{ProjectID: "1", Name: "s"})
		},
		"version": func(ctx context.Context, c *gitlab.Client) (StateFileOutput, error) {
			return DownloadVersion(ctx, c, DownloadVersionInput{ProjectID: "1", Name: "s", Serial: 3})
		},
	} {
		t.Run(name+" at the ceiling", func(t *testing.T) {
			out, err := call(t.Context(), serve(t, toolutil.MaxDownloadBytes))
			if err != nil || out.SizeBytes != toolutil.MaxDownloadBytes || len(out.Content) != toolutil.MaxDownloadBytes {
				t.Fatalf("got %d bytes, %v, want the %d of the whole state", out.SizeBytes, err, toolutil.MaxDownloadBytes)
			}
		})
		t.Run(name+" one byte over", func(t *testing.T) {
			out, err := call(t.Context(), serve(t, toolutil.MaxDownloadBytes+1))
			refused(t, out, err)
		})
		t.Run(name+" over the client's own ceiling", func(t *testing.T) {
			client := serve(t, 4096)
			client.SetMaxResponseBytes(1024)
			out, err := call(t.Context(), client)
			refused(t, out, err)
		})
	}
}

// TestStateFile_BrokenBody_IsReported holds a body that breaks off to an error
// naming the read, rather than to the part that arrived.
func TestStateFile_BrokenBody_IsReported(t *testing.T) {
	out, err := stateFile(opDownload, iotest.ErrReader(io.ErrUnexpectedEOF), StateFileOutput{Name: "s"})
	if !errors.Is(err, io.ErrUnexpectedEOF) || out.Name != "" {
		t.Errorf("stateFile() = %+v, error = %v, want the read error and no output", out, err)
	}
}

// TestStateFile_Write_StateThatDoesNotEncode_SendsNothing holds a state the
// JSON encoder refuses to an error before any request.
func TestStateFile_Write_StateThatDoesNotEncode_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Write(t.Context(), client, WriteInput{ProjectID: "1", Name: "s", State: map[string]any{"serial": make(chan int)}})
	if err == nil {
		t.Error("Write() error = nil, want the encoding refused")
	}
}

// TestStateFile_Write_SendsTheDocumentAndTheLockID holds the write to its
// route, the state document as its body and the lock ID in its query.
func TestStateFile_Write_SendsTheDocumentAndTheLockID(t *testing.T) {
	var state map[string]any
	if err := json.Unmarshal([]byte(stateDocument), &state); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, lockID, query string
	}{
		{name: "unlocked", lockID: "", query: ""},
		{name: "locked", lockID: "abc-123", query: "ID=abc-123"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			out, err := Write(t.Context(), fileClient(t, http.StatusOK, "", &got), WriteInput{ProjectID: "group/project", Name: "prod", State: state, LockID: tt.lockID})
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			sent := got.Load().(fileRequest)
			if sent.method != http.MethodPost || sent.path != "/api/v4/projects/group%2Fproject/terraform/state/prod" || sent.query != tt.query {
				t.Errorf("request = %+v, want POST of the state with query %q", sent, tt.query)
			}
			var body map[string]any
			if err = json.Unmarshal([]byte(sent.body), &body); err != nil || body["serial"] != float64(3) || body["lineage"] != "6e2c" {
				t.Errorf("body = %s, want the state document", sent.body)
			}
			if !out.Success || out.Name != "prod" {
				t.Errorf("output = %+v, want success naming the state", out)
			}
		})
	}
}

// TestStateFile_Write_Refusals_CarryTheirHints holds each refusal GitLab
// answers a write with to the way out it names, and keeps each hint away
// from the refusals it does not explain. A lock ID that does not match the
// state's lock is a 500, since the route rescues no StateLockedError, and the
// three 403s are told apart by GitLab's words: the protection rule's, the
// role check's bare one, and the API guard's refusal of a blocked account.
func TestStateFile_Write_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		want    string
		notWant []string
	}{
		{name: "lock mismatch", status: http.StatusInternalServerError, body: `{"message":"500 Internal Server Error"}`, want: "lock_id"},
		{name: "protected", status: http.StatusForbidden, body: `{"message":"403 Forbidden - Write access to this Terraform state is restricted by a protection rule"}`, want: "admin.terraform_state_protection_rule_list", notWant: []string{hintStateWriteRole}},
		{name: "role", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: hintStateWriteRole, notWant: []string{"protection_rule_list"}},
		{name: "role through a 401", status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`, want: hintStateWriteRole},
		{name: "blocked account", status: http.StatusForbidden, body: `{"message":"403 Forbidden - Your account has been blocked."}`, want: "blocked", notWant: []string{hintStateWriteRole, "protection_rule_list"}},
		{name: "conflict", status: http.StatusConflict, body: `{"message":"refused"}`, want: "refused", notWant: []string{"lock_id"}},
		{name: "no serial", status: http.StatusUnprocessableEntity, body: `{"message":"refused"}`, want: "serial"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			_, err := Write(t.Context(), fileClient(t, tt.status, tt.body, &got),
				WriteInput{ProjectID: "1", Name: "s", State: map[string]any{"serial": 1}})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want a hint naming %q", err, tt.want)
			}
			for _, absent := range tt.notWant {
				if strings.Contains(err.Error(), absent) {
					t.Errorf("error = %v, want none naming %q", err, absent)
				}
			}
		})
	}
}

// TestStateFile_Refusals_SendNothing holds every refusal before a request to
// the parameter it names, with a client that fails any request it gets.
func TestStateFile_Refusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "download without project", want: "project_id", call: func(ctx context.Context) error {
			_, err := Download(ctx, client, DownloadInput{Name: "s"})
			return err
		}},
		{name: "download without name", want: "name", call: func(ctx context.Context) error {
			_, err := Download(ctx, client, DownloadInput{ProjectID: "1", Name: " "})
			return err
		}},
		{name: "version without serial", want: "serial", call: func(ctx context.Context) error {
			_, err := DownloadVersion(ctx, client, DownloadVersionInput{ProjectID: "1", Name: "s"})
			return err
		}},
		{name: "version without name", want: "name", call: func(ctx context.Context) error {
			_, err := DownloadVersion(ctx, client, DownloadVersionInput{ProjectID: "1", Serial: 1})
			return err
		}},
		{name: "write without state", want: "state", call: func(ctx context.Context) error {
			_, err := Write(ctx, client, WriteInput{ProjectID: "1", Name: "s"})
			return err
		}},
		{name: "write without name", want: "name", call: func(ctx context.Context) error {
			_, err := Write(ctx, client, WriteInput{ProjectID: "1", State: map[string]any{"serial": 1}})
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

// TestStateFile_CancelledContext_SendsNothing holds each action to a context
// that has already ended.
func TestStateFile_CancelledContext_SendsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var got atomic.Value
	client := fileClient(t, http.StatusOK, stateDocument, &got)
	if _, err := Write(ctx, client, WriteInput{ProjectID: "1", Name: "s", State: map[string]any{"serial": 1}}); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if got.Load() != nil {
		t.Error("a request was sent on an ended context")
	}
}

// TestStateFile_Requests_CarryTheCallersContext proves each action hands its
// context to the request it sends.
func TestStateFile_Requests_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "download", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Download(ctx, c, DownloadInput{ProjectID: "1", Name: "s"})
			return err
		}},
		{name: "version", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := DownloadVersion(ctx, c, DownloadVersionInput{ProjectID: "1", Name: "s", Serial: 1})
			return err
		}},
		{name: "write", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Write(ctx, c, WriteInput{ProjectID: "1", Name: "s", State: map[string]any{"serial": 1}})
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
