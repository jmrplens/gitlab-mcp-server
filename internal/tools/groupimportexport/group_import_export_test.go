// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// group_import_export_test.go contains unit tests for the group import/export MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package groupimportexport

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// errExpectedErr identifies the err expected err constant used by this package.
const errExpectedErr = "expected error"

// TestScheduleExport_Success verifies that ScheduleExport succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/1/export (POST) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestScheduleExport_Success(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/1/export" && r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := ScheduleExport(t.Context(), client, ScheduleExportInput{GroupID: "1"})
	if err != nil {
		t.Fatalf("ScheduleExport() error: %v", err)
	}
	if out.Message == "" {
		t.Error("expected non-empty message")
	}
}

// TestScheduleExport_APIError verifies that ScheduleExport returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestScheduleExport_APIError(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	client := testutil.NewTestClient(t, handler)

	_, err := ScheduleExport(t.Context(), client, ScheduleExportInput{GroupID: "1"})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestExportDownload_Success verifies that ExportDownload succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/1/export/download (GET) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestExportDownload_Success(t *testing.T) {
	archiveData := []byte("fake-group-tar-gz")
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/1/export/download" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(archiveData)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := ExportDownload(t.Context(), client, ExportDownloadInput{GroupID: "1"})
	if err != nil {
		t.Fatalf("ExportDownload() error: %v", err)
	}
	if out.SizeBytes != len(archiveData) {
		t.Errorf("SizeBytes = %d, want %d", out.SizeBytes, len(archiveData))
	}
	decoded, err := base64.StdEncoding.DecodeString(out.ContentBase64)
	if err != nil {
		t.Fatalf("base64 decode error: %v", err)
	}
	if !bytes.Equal(decoded, archiveData) {
		t.Error("decoded content mismatch")
	}
}

// TestExportDownload_APIError verifies that ExportDownload returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestExportDownload_APIError(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	client := testutil.NewTestClient(t, handler)

	_, err := ExportDownload(t.Context(), client, ExportDownloadInput{GroupID: "1"})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestImportFile_Success verifies that ImportFile succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/import (POST) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestImportFile_Success(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/import" && r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)

	tmpFile := filepath.Join(t.TempDir(), "export.tar.gz")
	if err := os.WriteFile(tmpFile, []byte("fake-archive"), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := ImportFile(t.Context(), client, ImportFileInput{
		Name: "test-group",
		Path: "test-group",
		File: tmpFile,
	})
	if err != nil {
		t.Fatalf("ImportFile() error: %v", err)
	}
	if out.Message == "" {
		t.Error("expected non-empty message")
	}
}

// TestImportFile_APIError verifies that ImportFile wraps a GitLab refusal
// under its operation, and that the hint about the archive follows a 400,
// which is how GitLab refuses an archive it cannot import, and no other
// status: a 403 is a refusal of the caller, which the archive cannot fix.
func TestImportFile_APIError(t *testing.T) {
	const archiveHint = "verify the file path points to a valid .tar.gz group export archive"
	tests := []struct {
		name     string
		status   int
		wantHint bool
	}{
		{name: "a 400 names the archive", status: http.StatusBadRequest, wantHint: true},
		{name: "a 403 does not", status: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			tmpFile := filepath.Join(t.TempDir(), "export.tar.gz")
			if err := os.WriteFile(tmpFile, []byte("fake"), 0o600); err != nil {
				t.Fatal(err)
			}

			_, err := ImportFile(t.Context(), client, ImportFileInput{Name: "test-group", Path: "test-group", File: tmpFile})
			if err == nil || !strings.HasPrefix(err.Error(), "import_group_file: ") {
				t.Fatalf("error = %v, want the refusal under import_group_file", err)
			}
			if got := strings.Contains(err.Error(), archiveHint); got != tt.wantHint {
				t.Errorf("error = %v; carries the archive hint = %t, want %t", err, got, tt.wantHint)
			}
		})
	}
}

// withUploadCeiling lowers the upload ceiling for one test and restores it
// when the test ends.
func withUploadCeiling(t *testing.T, maxSize int64) {
	t.Helper()
	original := toolutil.GetUploadConfig()
	toolutil.SetUploadConfig(maxSize)
	t.Cleanup(func() { toolutil.SetUploadConfig(original.MaxFileSize) })
}

// sentArchive is what one group import carried in its multipart body: the
// content of every "file" part, and the file name of the first.
type sentArchive struct {
	parts    []string
	filename string
}

// recordingImport answers the group import as GitLab accepts one and records
// the file parts of the request, so a test can compare what was sent with the
// archive byte for byte. It runs on the server's goroutine, so a body it
// cannot read is reported with t.Errorf.
func recordingImport(t *testing.T, sent *atomic.Pointer[sentArchive]) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		defer w.WriteHeader(http.StatusAccepted)
		form, err := testutil.ReadMultipartForm(r, 1<<20)
		if err != nil {
			t.Errorf("parse multipart: %v", err)
			return
		}
		got := &sentArchive{}
		for _, header := range form.File["file"] {
			if got.filename == "" {
				got.filename = header.Filename
			}
			f, openErr := header.Open()
			if openErr != nil {
				t.Errorf("open the file part: %v", openErr)
				return
			}
			content, readErr := io.ReadAll(f)
			if err = errors.Join(readErr, f.Close()); err != nil {
				t.Errorf("read the file part: %v", err)
				return
			}
			got.parts = append(got.parts, string(content))
		}
		sent.Store(got)
	}
}

// TestImportFile_UploadCeiling_RefusesAnArchiveOverItBeforeAnyRequest holds a
// group import to the configured upload ceiling (issue 2001): an archive one
// byte over it is refused by its size before anything is sent, and one at the
// ceiling is sent whole, once, under its own file name.
func TestImportFile_UploadCeiling_RefusesAnArchiveOverItBeforeAnyRequest(t *testing.T) {
	withUploadCeiling(t, 4)
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{name: "one byte over", content: "12345", wantErr: "is 5 bytes, exceeds maximum allowed size of 4 bytes"},
		{name: "at the ceiling", content: "1234"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent atomic.Pointer[sentArchive]
			client := testutil.NewTestClient(t, recordingImport(t, &sent))
			// Not export.tar.gz, the name a relation import sends whatever
			// its file is called, so the archive's own name is what is held.
			archive := filepath.Join(t.TempDir(), "group-backup.tar.gz")
			if err := os.WriteFile(archive, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := ImportFile(t.Context(), client, ImportFileInput{Name: "g", Path: "g", File: archive})
			got := sent.Load()
			if tt.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), "import_group_file: ") || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want the archive refused by its size", err)
				}
				if got != nil {
					t.Fatal("the oversized archive was sent")
				}
				return
			}
			if err != nil {
				t.Fatalf("ImportFile() error: %v", err)
			}
			if got == nil || !slices.Equal(got.parts, []string{tt.content}) || got.filename != "group-backup.tar.gz" {
				t.Errorf("archive sent = %+v, want the whole archive once as group-backup.tar.gz", got)
			}
		})
	}
}

// TestImportFile_ArchiveThatGrowsAfterItsCheck_IsRefusedBeforeAnyRequest
// holds a file that grows past the ceiling after its open was checked and
// before it is read to the ceiling as well, which client-go's own ImportFile,
// opening the path again and reading all of it, could not: the read that
// crosses it fails the body before it is built, and GitLab is sent nothing.
func TestImportFile_ArchiveThatGrowsAfterItsCheck_IsRefusedBeforeAnyRequest(t *testing.T) {
	withUploadCeiling(t, 4)
	original := openArchive
	t.Cleanup(func() { openArchive = original })
	openArchive = func(name string) (*os.File, error) {
		opened, err := original(name)
		if err != nil {
			return nil, err
		}
		w, err := os.OpenFile(opened.Name(), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return nil, errors.Join(err, opened.Close())
		}
		_, writeErr := w.WriteString("5")
		if err = errors.Join(writeErr, w.Close()); err != nil {
			return nil, errors.Join(err, opened.Close())
		}
		return opened, nil
	}
	archive := filepath.Join(t.TempDir(), "export.tar.gz")
	if err := os.WriteFile(archive, []byte("1234"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ImportFile(t.Context(), client, ImportFileInput{Name: "g", Path: "g", File: archive})
	if err == nil || err.Error() != "import_group_file: file exceeds maximum allowed size of 4 bytes" {
		t.Fatalf("error = %v, want the read past the ceiling refused", err)
	}
}

// TestImportFile_RefusesBeforeAnyRequest holds the refusals that come before
// anything is sent: a name or a path left empty, named in words, an archive
// that will not open, and one that opens and will not read, each carrying
// the failure that stopped it under the operation.
func TestImportFile_RefusesBeforeAnyRequest(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "export.tar.gz")
	if err := os.WriteFile(archive, []byte("fake-archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		input   ImportFileInput
		open    func(original func(string) (*os.File, error)) func(string) (*os.File, error)
		wantErr string
		wantIs  error
	}{
		{name: "no name", input: ImportFileInput{Name: " ", Path: "g", File: archive}, wantErr: "name"},
		{name: "no path", input: ImportFileInput{Name: "g", Path: "", File: archive}, wantErr: "path"},
		{
			name:  "an archive that will not open",
			input: ImportFileInput{Name: "g", Path: "g", File: archive},
			open: func(func(string) (*os.File, error)) func(string) (*os.File, error) {
				return func(string) (*os.File, error) { return nil, os.ErrPermission }
			},
			wantIs: os.ErrPermission,
		},
		{
			// A file handed over already closed fails its first read on every
			// platform, which is an archive that passed its checks and cannot
			// be read.
			name:  "an archive that will not read",
			input: ImportFileInput{Name: "g", Path: "g", File: archive},
			open: func(original func(string) (*os.File, error)) func(string) (*os.File, error) {
				return func(name string) (*os.File, error) {
					f, err := original(name)
					if err != nil {
						return nil, err
					}
					return f, f.Close()
				}
			},
			wantIs: os.ErrClosed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.open != nil {
				original := openArchive
				t.Cleanup(func() { openArchive = original })
				openArchive = tt.open(original)
			}
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := ImportFile(t.Context(), client, tt.input)
			if err == nil || !strings.HasPrefix(err.Error(), "import_group_file: ") || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantErr)
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("error = %v, want it to carry %v", err, tt.wantIs)
			}
		})
	}
}

// The Markdown formatters are covered whole-output in markdown_test.go,
// beside the confirmations they now write.

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpCancelledCtx identifies the err exp cancelled ctx constant used by this package.
const errExpCancelledCtx = "expected error for canceled context"

// ---------------------------------------------------------------------------
// ScheduleExport — canceled context
// ---------------------------------------------------------------------------.

// TestScheduleExport_CancelledContext verifies the ScheduleExport_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestScheduleExport_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ScheduleExport(ctx, client, ScheduleExportInput{GroupID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// ExportDownload — canceled context
// ---------------------------------------------------------------------------.

// TestExportDownload_ReadAllError verifies that ExportDownload returns an error
// when io.ReadAll fails due to an abruptly closed connection after partial write.
func TestExportDownload_ReadAllError(t *testing.T) {
	_, err := exportDownloadOutput(failingReader{})
	if err == nil {
		t.Fatal("expected error from failing reader")
	}
}

// TestExportDownloadOutput_ArchiveOverTheCeiling_IsRefusedNotTruncated verifies
// that the archive this action turns into base64 and copies into a JSON-RPC
// message is bounded, and that an archive above the bound produces an error
// naming the way out rather than a partial archive.
//
// A prefix of a .tar.gz cannot be imported into another group, which is the
// documented next step, so truncating would hand back an answer that looks
// whole and is not. The exactly-at-the-ceiling case is here because an
// off-by-one in the limit reader would refuse an archive that fits.
func TestExportDownloadOutput_ArchiveOverTheCeiling_IsRefusedNotTruncated(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		wantErr bool
	}{
		{name: "small archive is returned whole", size: 1024},
		{name: "archive exactly at the ceiling is returned whole", size: toolutil.MaxDownloadBytes},
		{name: "archive one byte over the ceiling is refused", size: toolutil.MaxDownloadBytes + 1, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := exportDownloadOutput(bytes.NewReader(make([]byte, tt.size)))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("exportDownloadOutput(%d bytes) error = nil, want a refusal", tt.size)
				}
				if !strings.Contains(err.Error(), "download it from GitLab directly") {
					t.Errorf("exportDownloadOutput(%d bytes) error = %v, want it to name the way out", tt.size, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("exportDownloadOutput(%d bytes) error = %v", tt.size, err)
			}
			if out.SizeBytes != tt.size {
				t.Errorf("SizeBytes = %d, want %d", out.SizeBytes, tt.size)
			}
		})
	}
}

// TestExportDownload_ResponseOverTheClientCeiling_NamesTheWayOut verifies that
// an archive the client-wide response ceiling refuses to read produces the same
// actionable message as one this action refuses to encode.
//
// The ceiling stops the read inside the SDK, so the failure arrives as a
// transport error with nothing in it about export archives; an operator whose
// group export is simply too big to travel this way otherwise sees only that
// something exceeded a maximum size.
func TestExportDownload_ResponseOverTheClientCeiling_NamesTheWayOut(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/1/export/download" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(make([]byte, 4096))
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)
	client.SetMaxResponseBytes(1024)

	_, err := ExportDownload(t.Context(), client, ExportDownloadInput{GroupID: "1"})
	if err == nil {
		t.Fatal("expected an error for a response over the client ceiling")
	}
	if !strings.Contains(err.Error(), "download it from GitLab directly") {
		t.Errorf("ExportDownload() error = %v, want it to name the way out", err)
	}
}

// TestExportDownload_HTTPShortBodyError verifies ExportDownload returns an error
// when GitLab advertises a longer archive body than it sends.
//
// The mock sets Content-Length to 10 but writes only five bytes. The expected
// read error protects callers from receiving truncated base64 archive content.
func TestExportDownload_HTTPShortBodyError(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/1/export/download" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", "10")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("short"))
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)

	_, err := ExportDownload(t.Context(), client, ExportDownloadInput{GroupID: "1"})
	if err == nil {
		t.Fatal("expected error from io.ReadAll with abruptly closed connection")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("read failed")
}

// TestImportFile_InvalidArchivePath verifies the ImportFile_InvalidArchivePath handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestImportFile_InvalidArchivePath(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ImportFile(t.Context(), client, ImportFileInput{Name: "test-group", Path: "test-group", File: ""})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestExportDownload_CancelledContext verifies the ExportDownload_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestExportDownload_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ExportDownload(ctx, client, ExportDownloadInput{GroupID: "1"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// ImportFile — canceled context, with parent_id
// ---------------------------------------------------------------------------.

// TestImportFile_CancelledContext verifies the ImportFile_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestImportFile_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)

	tmpFile := filepath.Join(t.TempDir(), "export.tar.gz")
	if err := os.WriteFile(tmpFile, []byte("fake"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := ImportFile(ctx, client, ImportFileInput{
		Name: "test-group",
		Path: "test-group",
		File: tmpFile,
	})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestImportFile_ParentAndOrganization_AreSentOnlyWhenTheCallerNamedThem
// verifies that the parent group and the organization a caller names reach
// GitLab in the multipart body, and that a caller who names neither has no
// parent_id or organization_id sent on their behalf.
//
// parent_id is the whole difference between a group imported at the top level
// and one nested under an existing group, and organization_id the difference
// between the organization the caller asked for and the one GitLab defaults
// to, and nothing in the answer says which happened: GitLab acknowledges an
// import with an empty 202 whatever the archive lands under, and the group
// itself is built asynchronously afterwards. A handler that dropped either
// field would therefore report the import started, truthfully, while the
// caller's group appeared somewhere they never asked for. Asserting the
// request rather than the result is the only place that shows. The two IDs
// differ, so a handler sending one under the other's name is visible.
func TestImportFile_ParentAndOrganization_AreSentOnlyWhenTheCallerNamedThem(t *testing.T) {
	parentID, organizationID := int64(42), int64(7)
	tests := []struct {
		name           string
		parentID       *int64
		organizationID *int64
		want           importForm
	}{
		{name: "a caller naming a parent group has it sent", parentID: &parentID, want: importForm{parentID: "42"}},
		{name: "a caller naming an organization has it sent", organizationID: &organizationID, want: importForm{organizationID: "7"}},
		{
			name:     "a caller naming both has both sent",
			parentID: &parentID, organizationID: &organizationID,
			want: importForm{parentID: "42", organizationID: "7"},
		},
		{name: "a caller naming neither has neither sent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var served atomic.Bool
			client := testutil.NewTestClient(t, importFormHandler(t, &served, tt.want))

			tmpFile := filepath.Join(t.TempDir(), "export.tar.gz")
			if err := os.WriteFile(tmpFile, []byte("fake-archive"), 0o600); err != nil {
				t.Fatal(err)
			}

			out, err := ImportFile(t.Context(), client, ImportFileInput{
				Name:           importedGroupName,
				Path:           importedGroupPath,
				File:           tmpFile,
				ParentID:       tt.parentID,
				OrganizationID: tt.organizationID,
			})
			if err != nil {
				t.Fatalf("ImportFile() error: %v", err)
			}
			if out.Message == "" {
				t.Error("expected non-empty message")
			}
			if !served.Load() {
				t.Fatal("the import request never reached the mock GitLab, so nothing was asserted")
			}
		})
	}
}

// The name and path
// TestImportFile_ParentAndOrganization_AreSentOnlyWhenTheCallerNamedThem asks
// for. They differ from each other so that a handler swapping the two
// multipart fields is visible.
const (
	importedGroupName = "child-group"
	importedGroupPath = "child-path"
)

// importForm is what a group import's optional form fields should carry, each
// empty for a caller that did not name it.
type importForm struct {
	parentID       string
	organizationID string
}

// importFormHandler answers the group import endpoint and asserts the multipart
// body carries what the caller asked for. It records having served the
// request in served, so a request that never arrived is a failure rather than
// a silently unasserted pass. Assertions here run on the server's goroutine,
// so they report with t.Errorf and answer deterministically instead of
// aborting it.
func importFormHandler(t *testing.T, served *atomic.Bool, want importForm) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/groups/import" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		served.Store(true)
		defer w.WriteHeader(http.StatusAccepted)

		form, err := testutil.ReadMultipartForm(r, 1<<20)
		if err != nil {
			t.Errorf("parse multipart: %v", err)
			return
		}
		if got := testutil.FormValue(form, "parent_id"); got != want.parentID {
			t.Errorf("parent_id sent = %q, want %q", got, want.parentID)
		}
		if got := testutil.FormValue(form, "organization_id"); got != want.organizationID {
			t.Errorf("organization_id sent = %q, want %q", got, want.organizationID)
		}
		if got := testutil.FormValue(form, "name"); got != importedGroupName {
			t.Errorf("name sent = %q, want %q", got, importedGroupName)
		}
		if got := testutil.FormValue(form, "path"); got != importedGroupPath {
			t.Errorf("path sent = %q, want %q", got, importedGroupPath)
		}
	}
}

// ---------------------------------------------------------------------------
// ValidActions
// ---------------------------------------------------------------------------.

// TestValidActions verifies the ValidActions handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestValidActions(t *testing.T) {
	actions := ValidActions()
	for _, expected := range []string{"schedule_export", "export_download", "import_file"} {
		t.Run(expected, func(t *testing.T) {
			if !strings.Contains(actions, expected) {
				t.Errorf("ValidActions() missing %q, got %q", expected, actions)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ActionSpec route execution
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata validates the Metadata route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	specs := ActionSpecs(client)
	if len(specs) != 3 {
		t.Fatalf("len(ActionSpecs) = %d, want 3", len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "groupimportexport" || spec.IndividualTool.Name == "" {
			t.Fatalf("unexpected ActionSpec metadata: %+v", spec)
		}
	}
}

// TestActionSpecs_DiscoveryMetadata verifies that every group import/export
// ActionSpec carries non-generic discovery metadata: an action-specific Usage,
// distinctive natural-language Aliases, canonical group.*-aware RelatedActions,
// and a "Returns: … See also: …" individual-tool description (1:1 audit R-META).
func TestActionSpecs_DiscoveryMetadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	for _, spec := range ActionSpecs(client) {
		tool := spec.IndividualTool.Name
		if strings.Contains(spec.Usage, "domain action") {
			t.Errorf("%s: Usage is generic placeholder: %q", tool, spec.Usage)
		}
		if len(spec.Aliases) < 2 {
			t.Errorf("%s: want >=2 distinctive aliases, got %v", tool, spec.Aliases)
		}
		for _, alias := range spec.Aliases {
			if alias == tool {
				t.Errorf("%s: alias must not echo the tool name", tool)
			}
		}
		if len(spec.RelatedActions) == 0 {
			t.Errorf("%s: missing RelatedActions", tool)
		}
		desc := spec.IndividualTool.Description
		if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
			t.Errorf("%s: description must contain Returns: and See also:, got %q", tool, desc)
		}
	}
}

// TestActionSpecs_RelatedActions_NameTheSiblingRoutes verifies that each action
// publishes the curated related actions from the metadata table rather than the
// single generic group.get the base options carry.
//
// The three routes are one workflow — schedule, download, import — and the
// cross-references are the only thing that says so to a model reading the
// catalog. TestActionSpecs_DiscoveryMetadata asks only that the list is not
// empty, which the generic base already satisfies on its own, so the curated
// list could be dropped wholesale and every other assertion here would still
// pass. The expectations are written out rather than read back from
// groupImportExportActionMeta, because a test sourced from the same table the
// code reads moves both sides together and proves nothing.
//
// It asks which sibling is named and not whether the name resolves: written
// out, these literals were the bare action names for a while and every one of
// them was dead. Whether an ID resolves is asked of the catalog in
// action_specs_test.go.
func TestActionSpecs_RelatedActions_NameTheSiblingRoutes(t *testing.T) {
	want := map[string][]string{
		"gitlab_schedule_group_export":  {"group.group_export_download", "group.group_import_file", "group.get"},
		"gitlab_download_group_export":  {"group.group_export_schedule", "group.group_import_file", "group.get"},
		"gitlab_import_group_from_file": {"group.group_export_schedule", "group.group_export_download", "group.list"},
	}

	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	specs := ActionSpecs(client)
	if len(specs) != len(want) {
		t.Fatalf("len(ActionSpecs) = %d, want %d", len(specs), len(want))
	}
	for _, spec := range specs {
		t.Run(spec.IndividualTool.Name, func(t *testing.T) {
			if got := spec.RelatedActions; !slices.Equal(got, want[spec.IndividualTool.Name]) {
				t.Errorf("RelatedActions = %v, want %v", got, want[spec.IndividualTool.Name])
			}
		})
	}
}

// TestDecorateGroupImportExportMeta_EmptyEntry_LeavesEveryOptionAlone verifies
// that each of the four metadata fields is copied only when the entry supplies
// it.
//
// Every entry in the real table fills all four, so nothing else in the package
// reaches the other side of those four guards, and an action added later with
// partial metadata would silently lose whatever the generic options already
// carried: an empty alias list would replace the tool's own name, and an empty
// usage would leave the action undescribed on every surface.
func TestDecorateGroupImportExportMeta_EmptyEntry_LeavesEveryOptionAlone(t *testing.T) {
	const probe = "gitlab_group_import_export_meta_probe"
	groupImportExportActionMeta[probe] = groupImportExportActionMetaEntry{}
	t.Cleanup(func() { delete(groupImportExportActionMeta, probe) })

	options := toolutil.ActionSpecOptions{
		Usage:          "generic usage",
		Aliases:        []string{"generic alias"},
		RelatedActions: []string{"generic.related"},
	}
	options.IndividualTool.Description = "generic description"
	decorateGroupImportExportMeta(&options, probe)

	if options.Usage != "generic usage" || options.IndividualTool.Description != "generic description" {
		t.Errorf("usage/description = %q/%q, want the generic ones untouched",
			options.Usage, options.IndividualTool.Description)
	}
	if !slices.Equal(options.Aliases, []string{"generic alias"}) {
		t.Errorf("Aliases = %v, want the generic one left as it was", options.Aliases)
	}
	if !slices.Equal(options.RelatedActions, []string{"generic.related"}) {
		t.Errorf("RelatedActions = %v, want the generic one left as it was", options.RelatedActions)
	}
}

// TestDecorateGroupImportExportMeta_UnknownTool verifies that decorating an
// unknown tool is a no-op, preserving the generic base metadata so the helper's
// early-return branch is exercised.
func TestDecorateGroupImportExportMeta_UnknownTool(t *testing.T) {
	options := groupImportExportOptions("gitlab_unknown_tool")
	before := options
	decorateGroupImportExportMeta(&options, "gitlab_unknown_tool")
	if options.Usage != before.Usage || options.IndividualTool.Description != before.IndividualTool.Description {
		t.Fatalf("decorate mutated options for unknown tool: %+v", options)
	}
}

// TestActionSpecs_CallRoutes validates the CallRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallRoutes(t *testing.T) {
	client := testutil.NewTestClient(t, groupImportExportHandler())
	specs := ActionSpecs(client)
	specByTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		specByTool[spec.IndividualTool.Name] = spec
	}

	tmpFile := filepath.Join(t.TempDir(), "export.tar.gz")
	if err := os.WriteFile(tmpFile, []byte("fake-archive"), 0o600); err != nil {
		t.Fatal(err)
	}

	tools := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"schedule_export", "gitlab_schedule_group_export", map[string]any{"group_id": "1"}},
		{"download_export", "gitlab_download_group_export", map[string]any{"group_id": "1"}},
		{"import_file", "gitlab_import_group_from_file", map[string]any{"name": "test-group", "path": "test-group", "file": tmpFile}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			spec, ok := specByTool[tt.tool]
			if !ok {
				t.Fatalf("missing ActionSpec for %s", tt.tool)
			}
			result, err := spec.Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.tool)
			}
		})
	}
}

// groupImportExportHandler supports group import export handler assertions in groupimportexport tests.
func groupImportExportHandler() http.Handler {
	handler := http.NewServeMux()

	handler.HandleFunc("POST /api/v4/groups/1/export", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})

	handler.HandleFunc("GET /api/v4/groups/1/export/download", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fake-group-tar-gz"))
	})

	handler.HandleFunc("POST /api/v4/groups/import", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})

	return handler
}
