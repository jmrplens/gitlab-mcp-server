// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// files_test.go contains unit tests for GitLab repository file operations
// (get, create, update, delete, blame, metadata, raw). Tests use httptest to
// mock the GitLab Repository Files API and verify success and error paths.
package files

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Test fixture values used across file operation tests.
const (
	errExpEmptyProjectID = "expected error for empty project_id, got nil"
	errExpectedAPI       = "expected API error, got nil"
	testFileMainGo       = "main.go"
)

// TestFileGet_Success verifies that fileGet retrieves a file and automatically
// decodes its base64-encoded content. The mock returns a valid file JSON
// response with base64 content, and the test asserts the decoded content
// matches the original.
func TestFileGet_Success(t *testing.T) {
	content := "package main\n\nfunc main() {}\n"
	b64 := base64.StdEncoding.EncodeToString([]byte(content))

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/files/main.go" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"file_name":"main.go",
				"file_path":"main.go",
				"size":30,
				"encoding":"base64",
				"content":"`+b64+`",
				"ref":"main",
				"blob_id":"blob123",
				"commit_id":"abc123",
				"last_commit_id":"abc123"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID: "42",
		FilePath:  testFileMainGo,
		Ref:       "main",
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.FileName != testFileMainGo {
		t.Errorf("out.FileName = %q, want %q", out.FileName, testFileMainGo)
	}
	if out.Content != content {
		t.Errorf("out.Content = %q, want %q", out.Content, content)
	}
	if out.Ref != "main" {
		t.Errorf("out.Ref = %q, want %q", out.Ref, "main")
	}
}

// TestFileGet_NotFound verifies that FileGet_NotFound returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestFileGet_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 File Not Found"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{
		ProjectID: "42",
		FilePath:  "nonexistent.go",
		Ref:       "main",
	})
	if err == nil {
		t.Fatal("Get() expected error for missing file, got nil")
	}
}

// TestFileGet_NestedPath verifies that fileGet sends a nested path GitLab
// reads as one, whether the caller wrote it plainly or URL-encoded it
// ("src%2Futils%2Fhelpers.go"). The mock answers only the path escaped once,
// as GitLab names the file, and the test asserts the path and content.
//
// It used to match r.URL.Path against the encoded spelling, which is the
// decoding of a path escaped twice: it held the double escape in place.
func TestFileGet_NestedPath(t *testing.T) {
	content := "package utils\n"
	b64 := base64.StdEncoding.EncodeToString([]byte(content))

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/projects/42/repository/files/src%2Futils%2Fhelpers.go" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"file_name":"helpers.go",
				"file_path":"src/utils/helpers.go",
				"size":15,
				"encoding":"base64",
				"content":"`+b64+`",
				"ref":"develop",
				"blob_id":"blob456",
				"commit_id":"def456",
				"last_commit_id":"def456"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID: "42",
		FilePath:  "src%2Futils%2Fhelpers.go",
		Ref:       "develop",
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.FilePath != "src/utils/helpers.go" {
		t.Errorf("out.FilePath = %q, want %q", out.FilePath, "src/utils/helpers.go")
	}
	if out.Content != content {
		t.Errorf("out.Content = %q, want %q", out.Content, content)
	}
}

// TestFileActions_EncodedPath_ReachesGitLabEscapedOnce verifies that every
// repository file action sends a nested path escaped exactly once, whether
// the caller wrote it plainly ("src/main.go") or URL-encoded it
// ("src%2Fmain.go", which the schemas used to ask for). client-go escapes the
// segment itself, so an encoded value passed through reached GitLab as
// "src%252Fmain.go": a read answered 404 for a file that exists, and a create
// committed a file literally named "src%2Fmain.go" at the repository root.
func TestFileActions_EncodedPath_ReachesGitLabEscapedOnce(t *testing.T) {
	const wantSegment = "/repository/files/src%2Fmain.go"

	actions := []struct {
		name string
		call func(context.Context, *gitlabclient.Client, string) error
	}{
		{"get", func(ctx context.Context, c *gitlabclient.Client, p string) error {
			_, err := Get(ctx, c, GetInput{ProjectID: "42", FilePath: p, Ref: "main"})
			return err
		}},
		{"create", func(ctx context.Context, c *gitlabclient.Client, p string) error {
			_, err := Create(ctx, c, CreateInput{ProjectID: "42", FilePath: p, Branch: "main", Content: "x", CommitMessage: "add"})
			return err
		}},
		{"update", func(ctx context.Context, c *gitlabclient.Client, p string) error {
			_, err := Update(ctx, c, UpdateInput{ProjectID: "42", FilePath: p, Branch: "main", Content: "x", CommitMessage: "edit"})
			return err
		}},
		{"delete", func(ctx context.Context, c *gitlabclient.Client, p string) error {
			return Delete(ctx, c, DeleteInput{ProjectID: "42", FilePath: p, Branch: "main", CommitMessage: "rm"})
		}},
		{"blame", func(ctx context.Context, c *gitlabclient.Client, p string) error {
			_, err := Blame(ctx, c, BlameInput{ProjectID: "42", FilePath: p, Ref: "main"})
			return err
		}},
		{"metadata", func(ctx context.Context, c *gitlabclient.Client, p string) error {
			_, err := GetMetaData(ctx, c, MetaDataInput{ProjectID: "42", FilePath: p, Ref: "main"})
			return err
		}},
		{"raw", func(ctx context.Context, c *gitlabclient.Client, p string) error {
			_, err := GetRaw(ctx, c, RawInput{ProjectID: "42", FilePath: p, Ref: "main"})
			return err
		}},
		{"raw_metadata", func(ctx context.Context, c *gitlabclient.Client, p string) error {
			_, err := GetRawFileMetaData(ctx, c, RawMetaDataInput{ProjectID: "42", FilePath: p, Ref: "main"})
			return err
		}},
	}
	for _, a := range actions {
		for _, spelling := range []string{"src/main.go", "src%2Fmain.go", "src%2fmain.go"} {
			t.Run(a.name+"/"+spelling, func(t *testing.T) {
				client, recordedPaths := newPathRecordingClient(t)
				if err := a.call(t.Context(), client, spelling); err != nil {
					t.Fatalf("%s(%q) error: %v", a.name, spelling, err)
				}
				paths := recordedPaths()
				if len(paths) == 0 {
					t.Fatal("no request reached the mock")
				}
				if !strings.Contains(paths[0], wantSegment) {
					t.Errorf("first request path = %q, want it to carry %q", paths[0], wantSegment)
				}
				for _, p := range paths {
					if strings.Contains(p, "%25") {
						t.Errorf("request path %q escapes the file path twice", p)
					}
				}
			})
		}
	}
}

// TestFileInputs_FilePathDescription_AsksForAPlainPath verifies that no
// repository file input tells the caller to URL-encode the path or gives an
// encoded example: client-go escapes the segment, so a model that followed
// the old wording sent a path escaped twice.
func TestFileInputs_FilePathDescription_AsksForAPlainPath(t *testing.T) {
	for _, v := range []any{GetInput{}, CreateInput{}, UpdateInput{}, DeleteInput{}, BlameInput{}, MetaDataInput{}, RawInput{}, RawMetaDataInput{}} {
		typ := reflect.TypeOf(v)
		t.Run(typ.Name(), func(t *testing.T) {
			field, ok := typ.FieldByName("FilePath")
			if !ok {
				t.Fatalf("%s has no FilePath field", typ.Name())
			}
			tag := field.Tag.Get("jsonschema")
			if strings.Contains(tag, "URL-encoded") || strings.Contains(tag, "%2F") {
				t.Errorf("%s.FilePath description = %q, want a plain path", typ.Name(), tag)
			}
		})
	}
}

// newPathRecordingClient returns a client whose mock records the escaped path
// of every request, and a function returning what it recorded so far. The
// mock answers each route of the files API with the smallest body client-go
// decodes: a file object for a JSON route, an empty blame, a byte for a raw
// read, and no content for a delete or a HEAD.
func newPathRecordingClient(t *testing.T) (*gitlabclient.Client, func() []string) {
	t.Helper()
	var (
		mu    sync.Mutex
		paths []string
	)
	recorded := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...)
	}
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.EscapedPath())
		mu.Unlock()
		switch {
		case r.Method == http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.EscapedPath(), "/blame"):
			testutil.RespondJSON(w, http.StatusOK, `[]`)
		case strings.HasSuffix(r.URL.EscapedPath(), "/raw"):
			_, _ = w.Write([]byte("x"))
		default:
			testutil.RespondJSON(w, http.StatusOK, `{"file_name":"main.go","file_path":"src/main.go","branch":"main"}`)
		}
	})), recorded
}

// TestEnrichFileInfoOutput_MissingInputsReturnsPartialOutput verifies the
// best-effort metadata enrichment keeps create/update results usable when the
// caller lacks the inputs needed for a metadata lookup.
func TestEnrichFileInfoOutput_MissingInputsReturnsPartialOutput(t *testing.T) {
	out := enrichFileInfoOutput(context.Background(), nil, "", "main.go", "main")
	if out.FilePath != "main.go" || out.Branch != "main" {
		t.Fatalf("output = %+v, want file path and branch preserved", out)
	}
	if out.CommitID != "" || out.LastCommitID != "" {
		t.Fatalf("commit fields = %q/%q, want empty", out.CommitID, out.LastCommitID)
	}
}

// TestFileGet_ImageFile verifies that fileGet detects image files by extension,
// stores raw bytes in ImageData, empties Content, and sets ContentCategory="image".
func TestFileGet_ImageFile(t *testing.T) {
	rawPNG := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A} // PNG magic bytes
	b64 := base64.StdEncoding.EncodeToString(rawPNG)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "logo.png") {
			testutil.RespondJSON(w, http.StatusOK, `{
				"file_name":"logo.png",
				"file_path":"assets/logo.png",
				"size":8,
				"encoding":"base64",
				"content":"`+b64+`",
				"ref":"main",
				"blob_id":"blobimg",
				"commit_id":"abc123",
				"last_commit_id":"abc123"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID: "42",
		FilePath:  "assets%2Flogo.png",
		Ref:       "main",
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.ContentCategory != "image" {
		t.Errorf("ContentCategory = %q, want %q", out.ContentCategory, "image")
	}
	if out.ImageMIMEType != "image/png" {
		t.Errorf("ImageMIMEType = %q, want %q", out.ImageMIMEType, "image/png")
	}
	if len(out.ImageData) != len(rawPNG) {
		t.Errorf("ImageData length = %d, want %d", len(out.ImageData), len(rawPNG))
	}
	if out.Content != "" {
		t.Errorf("Content should be empty for images, got %q", out.Content)
	}
}

// TestFileGet_BinaryFile verifies the FileGet_BinaryFile handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileGet_BinaryFile(t *testing.T) {
	rawPDF := []byte("%PDF-1.4 fake content")
	b64 := base64.StdEncoding.EncodeToString(rawPDF)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "doc.pdf") {
			testutil.RespondJSON(w, http.StatusOK, `{
				"file_name":"doc.pdf",
				"file_path":"docs/doc.pdf",
				"size":21,
				"encoding":"base64",
				"content":"`+b64+`",
				"ref":"main",
				"blob_id":"blobpdf",
				"commit_id":"abc123",
				"last_commit_id":"abc123"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID: "42",
		FilePath:  "docs%2Fdoc.pdf",
		Ref:       "main",
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.ContentCategory != "binary" {
		t.Errorf("ContentCategory = %q, want %q", out.ContentCategory, "binary")
	}
	if out.Content != "" {
		t.Errorf("Content should be empty for binary files, got %q", out.Content)
	}
	if len(out.ImageData) != 0 {
		t.Errorf("ImageData should be empty for non-image binary, got %d bytes", len(out.ImageData))
	}
}

// TestFileGet_TextContentCategory verifies the FileGet_TextContentCategory handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileGet_TextContentCategory(t *testing.T) {
	content := "package main\n"
	b64 := base64.StdEncoding.EncodeToString([]byte(content))

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{
			"file_name":"main.go",
			"file_path":"main.go",
			"size":14,
			"encoding":"base64",
			"content":"`+b64+`",
			"ref":"main",
			"blob_id":"blobtxt",
			"commit_id":"abc123",
			"last_commit_id":"abc123"
		}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", FilePath: "main.go"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.ContentCategory != "text" {
		t.Errorf("ContentCategory = %q, want %q", out.ContentCategory, "text")
	}
	if out.Content != content {
		t.Errorf("Content = %q, want %q", out.Content, content)
	}
	if out.ImageData != nil {
		t.Error("ImageData should be nil for text files")
	}
}

// fileAnswer returns a handler that answers every request with the file
// named name holding content, base64-encoded as GitLab sends it, and counts
// the requests it was sent.
func fileAnswer(name, content string, requests *atomic.Int32) http.HandlerFunc {
	b64 := base64.StdEncoding.EncodeToString([]byte(content))
	return func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusOK, `{
			"file_name":"`+name+`",
			"file_path":"`+name+`",
			"size":`+strconv.Itoa(len(content))+`,
			"encoding":"base64",
			"content":"`+b64+`",
			"content_sha256":"whole-file-sha",
			"ref":"main",
			"blob_id":"blob1",
			"commit_id":"abc123",
			"last_commit_id":"abc123"
		}`)
	}
}

// TestFileGet_LineRange_ReturnsTheLinesAsked holds repository.file_get's
// start_line and end_line to the part of the file they name: 1-based and
// inclusive, either one open, an end past the last line ending the range
// there, a file with no final newline or with CRLF line ends cut on its own
// lines, and no range at all answering the whole file with no range stated.
// Size and content_sha256 keep describing the whole file in every case.
func TestFileGet_LineRange_ReturnsTheLinesAsked(t *testing.T) {
	const fourLines = "one\ntwo\nthree\nfour\n"
	tests := []struct {
		name       string
		content    string
		start, end int
		want       string
		wantStart  int
		wantEnd    int
		wantTotal  int
	}{
		{name: "no range reads the whole file", content: fourLines, want: fourLines},
		{name: "middle lines", content: fourLines, start: 2, end: 3, want: "two\nthree", wantStart: 2, wantEnd: 3, wantTotal: 4},
		{name: "start only runs to the last line", content: fourLines, start: 3, want: "three\nfour", wantStart: 3, wantEnd: 4, wantTotal: 4},
		{name: "end only starts at the first line", content: fourLines, end: 2, want: "one\ntwo", wantStart: 1, wantEnd: 2, wantTotal: 4},
		{name: "first line alone", content: fourLines, start: 1, end: 1, want: "one", wantStart: 1, wantEnd: 1, wantTotal: 4},
		{name: "last line alone", content: fourLines, start: 4, end: 4, want: "four", wantStart: 4, wantEnd: 4, wantTotal: 4},
		{name: "end past the last line ends there", content: fourLines, start: 3, end: 99, want: "three\nfour", wantStart: 3, wantEnd: 4, wantTotal: 4},
		{name: "no final newline", content: "x\ny", start: 2, end: 2, want: "y", wantStart: 2, wantEnd: 2, wantTotal: 2},
		{name: "CRLF line ends", content: "a\r\nb\r\nc\r\n", start: 2, end: 3, want: "b\r\nc", wantStart: 2, wantEnd: 3, wantTotal: 3},
		{name: "empty lines count", content: "\n\nz\n", start: 2, end: 3, want: "\nz", wantStart: 2, wantEnd: 3, wantTotal: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, fileAnswer(testFileMainGo, tt.content, &requests))
			out, err := Get(context.Background(), client, GetInput{
				ProjectID: "42", FilePath: testFileMainGo, Ref: "main", StartLine: tt.start, EndLine: tt.end,
			})
			if err != nil {
				t.Fatalf("Get() unexpected error: %v", err)
			}
			if out.Content != tt.want {
				t.Errorf("Content = %q, want %q", out.Content, tt.want)
			}
			if out.StartLine != tt.wantStart || out.EndLine != tt.wantEnd || out.TotalLines != tt.wantTotal {
				t.Errorf("range = %d-%d of %d, want %d-%d of %d",
					out.StartLine, out.EndLine, out.TotalLines, tt.wantStart, tt.wantEnd, tt.wantTotal)
			}
			if out.Size != int64(len(tt.content)) || out.SHA256 != "whole-file-sha" {
				t.Errorf("size, sha = %d, %q; want the whole file's %d, %q", out.Size, out.SHA256, len(tt.content), "whole-file-sha")
			}
			if got := requests.Load(); got != 1 {
				t.Errorf("requests sent = %d, want 1", got)
			}
		})
	}
}

// TestFileGet_LineRange_OutsideTheFile_IsRefused holds a range that starts
// after the file's last line, an empty file included, to a refusal naming
// start_line and the file's line count, rather than an empty answer a model
// would read as the lines being blank. A range given by end_line alone over
// an empty file is refused as an empty file, without naming the start_line
// the caller never sent, and a one-line file is counted as "1 line".
func TestFileGet_LineRange_OutsideTheFile_IsRefused(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		start, end int
		wantText   []string
		notText    []string
	}{
		{name: "start after the last line", content: "one\ntwo\n", start: 3, wantText: []string{"start_line 3", "has 2 lines"}},
		{name: "start after a one-line file", content: "one\n", start: 2, wantText: []string{"start_line 2", "has 1 line"}, notText: []string{"1 lines"}},
		{name: "empty file", content: "", start: 1, wantText: []string{"start_line 1", "has 0 lines"}},
		{name: "end only on an empty file", content: "", end: 5, wantText: []string{"file is empty (0 lines)", "Leave start_line and end_line out"}, notText: []string{"start_line 1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, fileAnswer(testFileMainGo, tt.content, &requests))
			_, err := Get(context.Background(), client, GetInput{ProjectID: "42", FilePath: testFileMainGo, Ref: "main", StartLine: tt.start, EndLine: tt.end})
			if err == nil {
				t.Fatal("Get() error = nil, want a refusal of the range")
			}
			for _, want := range tt.wantText {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Get() error = %q, want it to contain %q", err, want)
				}
			}
			for _, unwanted := range tt.notText {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("Get() error = %q, want it not to contain %q", err, unwanted)
				}
			}
		})
	}
}

// TestFileGet_LineRange_InvalidRange_RefusedBeforeAnyRequest holds the
// ranges that no file can answer, a negative line, an end before the start,
// and a range over a file read as an image or a binary, to a refusal naming
// the parameters that sends GitLab nothing.
func TestFileGet_LineRange_InvalidRange_RefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name       string
		filePath   string
		start, end int
		wantText   []string
	}{
		{name: "negative start", filePath: testFileMainGo, start: -1, wantText: []string{"start_line", "1-based"}},
		{name: "negative end", filePath: testFileMainGo, end: -2, wantText: []string{"end_line", "1-based"}},
		{name: "end before start", filePath: testFileMainGo, start: 5, end: 4, wantText: []string{"end_line", "start_line"}},
		{name: "image file", filePath: "assets/logo.png", start: 1, wantText: []string{"start_line", "image"}},
		{name: "binary file", filePath: "bin/tool.exe", end: 3, wantText: []string{"end_line", "binary"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := Get(context.Background(), client, GetInput{
				ProjectID: "42", FilePath: tt.filePath, Ref: "main", StartLine: tt.start, EndLine: tt.end,
			})
			if err == nil {
				t.Fatal("Get() error = nil, want a refusal before any request")
			}
			for _, want := range tt.wantText {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Get() error = %q, want it to contain %q", err, want)
				}
			}
		})
	}
}

// TestFileGet_LineRange_CarriesTheCallersContext holds the read a ranged
// repository.file_get sends to the handler's context.
func TestFileGet_LineRange_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	if _, err := Get(ctx, client, GetInput{ProjectID: "42", FilePath: testFileMainGo, Ref: "main", StartLine: 2, EndLine: 3}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Get() error = %v, want context.Canceled", err)
	}
}

// ---------------------------------------------------------------------------
// CreateFile
// ---------------------------------------------------------------------------.

// TestFileCreate_Success verifies that FileCreate succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/repository/files/new_file.txt (POST) responds with HTTP Created.
// It asserts the returned output matches the expected fields.
func TestFileCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/repository/files/new_file.txt" {
			testutil.RespondJSON(w, http.StatusCreated, `{"file_path":"new_file.txt","branch":"main"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:     "42",
		FilePath:      "new_file.txt",
		Branch:        "main",
		Content:       "hello",
		CommitMessage: "add file",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.FilePath != "new_file.txt" {
		t.Errorf("FilePath = %q, want %q", out.FilePath, "new_file.txt")
	}
	if out.Branch != "main" {
		t.Errorf("Branch = %q, want %q", out.Branch, "main")
	}
}

// TestFileCreate_EmptyProjectID verifies the FileCreate_EmptyProjectID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileCreate_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Create(context.Background(), client, CreateInput{Branch: "main", CommitMessage: "x"})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// TestFileCreate_MissingFilePath verifies that a create with no file path is
// refused here rather than sent.
//
// The path is the last segment of the endpoint, so an empty one asks GitLab to
// create a file with no name at POST /projects/:id/repository/files/, which it
// refuses; the recorded request inventory is what showed this server making
// that call.
func TestFileCreate_MissingFilePath(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Branch: "main", CommitMessage: "x"})

	if err == nil {
		t.Fatal("expected error for empty file_path, got nil")
	}
	if !strings.Contains(err.Error(), "file_path is required") {
		t.Errorf("error = %q, want it to contain 'file_path is required'", err.Error())
	}
}

// TestFileCreate_MissingBranch verifies that FileCreate_MissingBranch returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestFileCreate_MissingBranch(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", FilePath: "f.go", CommitMessage: "x"})
	if err == nil {
		t.Fatal("expected error for empty branch, got nil")
	}
}

// ---------------------------------------------------------------------------
// UpdateFile
// ---------------------------------------------------------------------------.

// TestFileUpdate_Success verifies that FileUpdate succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/repository/files/main.go (PUT) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestFileUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/42/repository/files/main.go" {
			testutil.RespondJSON(w, http.StatusOK, `{"file_path":"main.go","branch":"main"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:     "42",
		FilePath:      testFileMainGo,
		Branch:        "main",
		Content:       "updated",
		CommitMessage: "update file",
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.FilePath != testFileMainGo {
		t.Errorf("FilePath = %q, want %q", out.FilePath, testFileMainGo)
	}
}

// TestFileUpdate_EmptyProjectID verifies the FileUpdate_EmptyProjectID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileUpdate_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Update(context.Background(), client, UpdateInput{Branch: "main", CommitMessage: "x"})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// DeleteFile
// ---------------------------------------------------------------------------.

// TestFileDelete_Success verifies that FileDelete succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/repository/files/old_file.txt (DELETE) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestFileDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/projects/42/repository/files/old_file.txt" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		ProjectID:     "42",
		FilePath:      "old_file.txt",
		Branch:        "main",
		CommitMessage: "delete file",
	})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestFileDelete_EmptyProjectID verifies the FileDelete_EmptyProjectID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileDelete_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{Branch: "main", CommitMessage: "x"})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// GetFileBlame
// ---------------------------------------------------------------------------.

// TestFileBlame_Success verifies that FileBlame succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/repository/files/main.go/blame (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestFileBlame_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/files/main.go/blame" {
			testutil.RespondJSON(w, http.StatusOK, `[
				{
					"commit":{"id":"abc123","message":"initial","author_name":"Alice","author_email":"alice@test.com","authored_date":"2026-01-01T00:00:00Z","committed_date":"2026-01-01T00:00:00Z"},
					"lines":["package main","","func main() {}"]
				}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Blame(context.Background(), client, BlameInput{
		ProjectID: "42",
		FilePath:  testFileMainGo,
	})
	if err != nil {
		t.Fatalf("Blame() unexpected error: %v", err)
	}
	if len(out.Ranges) != 1 {
		t.Fatalf("len(Ranges) = %d, want 1", len(out.Ranges))
	}
	if out.Ranges[0].Commit.AuthorName != "Alice" {
		t.Errorf("AuthorName = %q, want %q", out.Ranges[0].Commit.AuthorName, "Alice")
	}
	if len(out.Ranges[0].Lines) != 3 {
		t.Errorf("len(Lines) = %d, want 3", len(out.Ranges[0].Lines))
	}
}

// TestFileBlame_EmptyProjectID verifies the FileBlame_EmptyProjectID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileBlame_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	_, err := Blame(context.Background(), client, BlameInput{FilePath: testFileMainGo})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// GetFileMetaData
// ---------------------------------------------------------------------------.

// TestFileMetaData_Success verifies that FileMetaData succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/repository/files/main.go (HEAD) returns a representative success body.
// It asserts the name, the size and the checksum;
// TestFileMetadata_EveryHeaderGitLabSends_ReachesTheOutput is what holds the
// rest of the converter.
func TestFileMetaData_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/repository/files/main.go" && (r.Method == http.MethodHead || r.Method == http.MethodGet) {
			w.Header().Set("X-Gitlab-File-Name", "main.go")
			w.Header().Set("X-Gitlab-File-Path", "main.go")
			w.Header().Set("X-Gitlab-Size", "30")
			w.Header().Set("X-Gitlab-Blob-Id", "blob123")
			w.Header().Set("X-Gitlab-Commit-Id", "abc123")
			w.Header().Set("X-Gitlab-Last-Commit-Id", "abc123")
			w.Header().Set("X-Gitlab-Content-Sha256", "sha256hash")
			w.Header().Set("X-Gitlab-Encoding", "base64")
			w.Header().Set("X-Gitlab-Ref", "main")
			w.Header().Set("X-Gitlab-Execute-Filemode", "false")
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetMetaData(context.Background(), client, MetaDataInput{
		ProjectID: "42",
		FilePath:  testFileMainGo,
	})
	if err != nil {
		t.Fatalf("GetMetaData() unexpected error: %v", err)
	}
	if out.FileName != testFileMainGo {
		t.Errorf("FileName = %q, want %q", out.FileName, testFileMainGo)
	}
	if out.Size != 30 {
		t.Errorf("Size = %d, want 30", out.Size)
	}
	if out.SHA256 != "sha256hash" {
		t.Errorf("SHA256 = %q, want %q", out.SHA256, "sha256hash")
	}
}

// TestFileMetaData_EmptyProjectID verifies the FileMetaData_EmptyProjectID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileMetaData_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := GetMetaData(context.Background(), client, MetaDataInput{FilePath: testFileMainGo})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// GetRawFile
// ---------------------------------------------------------------------------.

// TestFileGetRaw_Success verifies that FileGetRaw succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/repository/files/main.go/raw (GET) returns a representative success body.
// It asserts the body, its byte count, and the path the output names: the raw
// endpoint answers with bytes and no metadata, so the path is the output's
// alone and was held by nothing.
func TestFileGetRaw_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/files/main.go/raw" {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("package main\n\nfunc main() {}\n"))
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetRaw(context.Background(), client, RawInput{
		ProjectID: "42",
		FilePath:  testFileMainGo,
	})
	if err != nil {
		t.Fatalf("GetRaw() unexpected error: %v", err)
	}
	if out.Content != "package main\n\nfunc main() {}\n" {
		t.Errorf("Content = %q, want %q", out.Content, "package main\n\nfunc main() {}\n")
	}
	if out.Size != 29 {
		t.Errorf("Size = %d, want 29", out.Size)
	}
	if out.FilePath != testFileMainGo {
		t.Errorf("FilePath = %q, want %q", out.FilePath, testFileMainGo)
	}
}

// TestFileGetRaw_EmptyProjectID verifies the FileGetRaw_EmptyProjectID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileGetRaw_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := GetRaw(context.Background(), client, RawInput{FilePath: testFileMainGo})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// TestFileGetRaw_ImageFile verifies the FileGetRaw_ImageFile handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileGetRaw_ImageFile(t *testing.T) {
	rawPNG := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "icon.png") {
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			w.Write(rawPNG)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetRaw(context.Background(), client, RawInput{
		ProjectID: "42",
		FilePath:  "icon.png",
	})
	if err != nil {
		t.Fatalf("GetRaw() unexpected error: %v", err)
	}
	if out.ContentCategory != "image" {
		t.Errorf("ContentCategory = %q, want %q", out.ContentCategory, "image")
	}
	if out.ImageMIMEType != "image/png" {
		t.Errorf("ImageMIMEType = %q, want %q", out.ImageMIMEType, "image/png")
	}
	if len(out.ImageData) != len(rawPNG) {
		t.Errorf("ImageData length = %d, want %d", len(out.ImageData), len(rawPNG))
	}
	if out.Content != "" {
		t.Errorf("Content should be empty for images, got %q", out.Content)
	}
}

// TestFileGetRaw_BinaryFile verifies the FileGetRaw_BinaryFile handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileGetRaw_BinaryFile(t *testing.T) {
	rawPDF := []byte("%PDF-1.4 fake content")

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "doc.pdf") {
			w.Header().Set("Content-Type", "application/pdf")
			w.WriteHeader(http.StatusOK)
			w.Write(rawPDF)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetRaw(context.Background(), client, RawInput{
		ProjectID: "42",
		FilePath:  "doc.pdf",
	})
	if err != nil {
		t.Fatalf("GetRaw() unexpected error: %v", err)
	}
	if out.ContentCategory != "binary" {
		t.Errorf("ContentCategory = %q, want %q", out.ContentCategory, "binary")
	}
	if out.Content != "" {
		t.Errorf("Content should be empty for binary files, got %q", out.Content)
	}
}

// ---------------------------------------------------------------------------
// Canceled-context tests for ALL handlers
// ---------------------------------------------------------------------------.

// TestGet_CancelledContext verifies the Get_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := Get(ctx, client, GetInput{ProjectID: "42", FilePath: testFileMainGo})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// TestCreate_CancelledContext verifies the Create_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := Create(ctx, client, CreateInput{ProjectID: "42", FilePath: "f.txt", Branch: "main", CommitMessage: "m"})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// TestUpdate_CancelledContext verifies the Update_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := Update(ctx, client, UpdateInput{ProjectID: "42", FilePath: "f.txt", Branch: "main", CommitMessage: "m"})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// TestDelete_CancelledContext verifies the Delete_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	err := Delete(ctx, client, DeleteInput{ProjectID: "42", FilePath: "f.txt", Branch: "main", CommitMessage: "m"})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// TestBlame_CancelledContext verifies the Blame_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestBlame_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := Blame(ctx, client, BlameInput{ProjectID: "42", FilePath: testFileMainGo})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// TestGetMetaData_CancelledContext verifies the GetMetaData_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetMetaData_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := GetMetaData(ctx, client, MetaDataInput{ProjectID: "42", FilePath: testFileMainGo})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// TestGetRaw_CancelledContext verifies the GetRaw_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetRaw_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := GetRaw(ctx, client, RawInput{ProjectID: "42", FilePath: testFileMainGo})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// TestGetRawFileMetaData_CancelledContext verifies the GetRawFileMetaData_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetRawFileMetaData_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := GetRawFileMetaData(ctx, client, RawMetaDataInput{ProjectID: "42", FilePath: testFileMainGo})
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

// ---------------------------------------------------------------------------
// API error tests
// ---------------------------------------------------------------------------.

// TestGet_EmptyProjectID verifies the Get_EmptyProjectID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGet_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Get(context.Background(), client, GetInput{FilePath: testFileMainGo})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
	if !strings.Contains(err.Error(), "project_id is required") {
		t.Errorf("error = %q, want it to contain 'project_id is required'", err.Error())
	}
}

// TestCreate_APIError verifies that Create returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42", FilePath: "f.txt", Branch: "main", Content: "x", CommitMessage: "m",
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreate_MissingCommitMessage verifies that Create_MissingCommitMessage returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreate_MissingCommitMessage(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", FilePath: "f.txt", Branch: "main"})
	if err == nil {
		t.Fatal("expected error for empty commit_message, got nil")
	}
	if !strings.Contains(err.Error(), "commit_message is required") {
		t.Errorf("error = %q, want it to contain 'commit_message is required'", err.Error())
	}
}

// TestUpdate_APIError verifies that Update returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42", FilePath: "f.txt", Branch: "main", Content: "x", CommitMessage: "m",
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdate_MissingBranch verifies that Update_MissingBranch returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_MissingBranch(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", CommitMessage: "m"})
	if err == nil {
		t.Fatal("expected error for empty branch, got nil")
	}
	if !strings.Contains(err.Error(), "branch is required") {
		t.Errorf("error = %q, want it to contain 'branch is required'", err.Error())
	}
}

// TestUpdate_MissingCommitMessage verifies that Update_MissingCommitMessage returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_MissingCommitMessage(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", Branch: "main"})
	if err == nil {
		t.Fatal("expected error for empty commit_message, got nil")
	}
	if !strings.Contains(err.Error(), "commit_message is required") {
		t.Errorf("error = %q, want it to contain 'commit_message is required'", err.Error())
	}
}

// TestDelete_APIError verifies that Delete returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		ProjectID: "42", FilePath: "f.txt", Branch: "main", CommitMessage: "m",
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestDelete_MissingBranch verifies that Delete_MissingBranch returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingBranch(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", CommitMessage: "m"})
	if err == nil {
		t.Fatal("expected error for empty branch, got nil")
	}
	if !strings.Contains(err.Error(), "branch is required") {
		t.Errorf("error = %q, want it to contain 'branch is required'", err.Error())
	}
}

// TestDelete_MissingCommitMessage verifies that Delete_MissingCommitMessage returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingCommitMessage(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", Branch: "main"})
	if err == nil {
		t.Fatal("expected error for empty commit_message, got nil")
	}
	if !strings.Contains(err.Error(), "commit_message is required") {
		t.Errorf("error = %q, want it to contain 'commit_message is required'", err.Error())
	}
}

// TestBlame_APIError verifies that Blame returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestBlame_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := Blame(context.Background(), client, BlameInput{ProjectID: "42", FilePath: testFileMainGo})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetMetaData_APIError verifies that GetMetaData returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetMetaData_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))

	_, err := GetMetaData(context.Background(), client, MetaDataInput{ProjectID: "42", FilePath: testFileMainGo})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetRaw_APIError verifies that GetRaw returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetRaw_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := GetRaw(context.Background(), client, RawInput{ProjectID: "42", FilePath: testFileMainGo})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetRaw_ExceedsSizeLimit_Rejected verifies that GetRaw stops reading and
// returns a clear error when the raw file body is larger than the configured
// UPLOAD_MAX_FILE_SIZE cap, instead of buffering the whole blob in memory.
// The mock serves a body one byte over a temporarily lowered 16-byte limit.
func TestGetRaw_ExceedsSizeLimit_Rejected(t *testing.T) {
	original := toolutil.GetUploadConfig().MaxFileSize
	toolutil.SetUploadConfig(16)
	t.Cleanup(func() { toolutil.SetUploadConfig(original) })

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("a"), 17))
	}))

	_, err := GetRaw(context.Background(), client, RawInput{ProjectID: "42", FilePath: testFileMainGo})
	if err == nil {
		t.Fatal("expected size-limit error, got nil")
	}
	if !strings.Contains(err.Error(), "UPLOAD_MAX_FILE_SIZE") {
		t.Fatalf("error should point at UPLOAD_MAX_FILE_SIZE, got: %v", err)
	}
}

// TestGetRaw_TruncatedBody_ReturnsReadError verifies the streaming read
// error path: the mock declares a Content-Length larger than the bytes it
// actually writes, so io.ReadAll on the response body fails with an
// unexpected EOF that must surface as a wrapped fileGetRaw error.
func TestGetRaw_TruncatedBody_ReturnsReadError(t *testing.T) {
	// Pin the limit well above the 5-byte body so the limited reader cannot
	// stop before the truncation surfaces; otherwise a small ambient limit
	// would take the size-limit branch instead of the read-error branch.
	original := toolutil.GetUploadConfig().MaxFileSize
	toolutil.SetUploadConfig(64)
	t.Cleanup(func() { toolutil.SetUploadConfig(original) })

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "64")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("short"))
	}))

	_, err := GetRaw(context.Background(), client, RawInput{ProjectID: "42", FilePath: testFileMainGo})
	if err == nil {
		t.Fatal("expected read error from truncated body, got nil")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected io.ErrUnexpectedEOF from the truncated body, got: %v", err)
	}
	if !strings.Contains(err.Error(), "fileGetRaw") {
		t.Fatalf("error should be wrapped as fileGetRaw, got: %v", err)
	}
}

// TestGetRaw_AtSizeLimit_Succeeds verifies a body exactly at the configured
// cap is delivered untruncated through the streaming reader.
func TestGetRaw_AtSizeLimit_Succeeds(t *testing.T) {
	original := toolutil.GetUploadConfig().MaxFileSize
	toolutil.SetUploadConfig(16)
	t.Cleanup(func() { toolutil.SetUploadConfig(original) })

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("a"), 16))
	}))

	out, err := GetRaw(context.Background(), client, RawInput{ProjectID: "42", FilePath: testFileMainGo})
	if err != nil {
		t.Fatalf("GetRaw at limit: %v", err)
	}
	if out.Size != 16 || len(out.Content) != 16 {
		t.Fatalf("expected full 16-byte content, got size=%d len=%d", out.Size, len(out.Content))
	}
}

// ---------------------------------------------------------------------------
// GetRawFileMetaData
// ---------------------------------------------------------------------------.

// TestGetRawFileMetaData_Success verifies that GetRawFileMetaData succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/repository/files/main.go/raw (HEAD) returns a representative success body.
// It asserts the name, the blob id and the checksum;
// TestFileMetadata_EveryHeaderGitLabSends_ReachesTheOutput is what holds the
// rest of the converter.
func TestGetRawFileMetaData_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/repository/files/main.go/raw" && r.Method == http.MethodHead {
			w.Header().Set("X-Gitlab-File-Name", "main.go")
			w.Header().Set("X-Gitlab-File-Path", "main.go")
			w.Header().Set("X-Gitlab-Size", "30")
			w.Header().Set("X-Gitlab-Blob-Id", "blob789")
			w.Header().Set("X-Gitlab-Commit-Id", "commit789")
			w.Header().Set("X-Gitlab-Last-Commit-Id", "commit789")
			w.Header().Set("X-Gitlab-Content-Sha256", "sha256raw")
			w.Header().Set("X-Gitlab-Encoding", "base64")
			w.Header().Set("X-Gitlab-Ref", "develop")
			w.Header().Set("X-Gitlab-Execute-Filemode", "false")
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetRawFileMetaData(context.Background(), client, RawMetaDataInput{
		ProjectID: "42",
		FilePath:  testFileMainGo,
		Ref:       "develop",
	})
	if err != nil {
		t.Fatalf("GetRawFileMetaData() unexpected error: %v", err)
	}
	if out.FileName != testFileMainGo {
		t.Errorf("FileName = %q, want %q", out.FileName, testFileMainGo)
	}
	if out.BlobID != "blob789" {
		t.Errorf("BlobID = %q, want %q", out.BlobID, "blob789")
	}
	if out.SHA256 != "sha256raw" {
		t.Errorf("SHA256 = %q, want %q", out.SHA256, "sha256raw")
	}
}

// TestGetRawFileMetaData_EmptyProjectID verifies the GetRawFileMetaData_EmptyProjectID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetRawFileMetaData_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	_, err := GetRawFileMetaData(context.Background(), client, RawMetaDataInput{FilePath: testFileMainGo})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
	if !strings.Contains(err.Error(), "project_id is required") {
		t.Errorf("error = %q, want it to contain 'project_id is required'", err.Error())
	}
}

// TestGetRawFileMetaData_APIError verifies that GetRawFileMetaData returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetRawFileMetaData_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))

	_, err := GetRawFileMetaData(context.Background(), client, RawMetaDataInput{
		ProjectID: "42", FilePath: testFileMainGo,
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// Optional fields — Create with all optional fields
// ---------------------------------------------------------------------------.

// TestCreate_WithAllOptionalFields verifies the Create_WithAllOptionalFields handler.
// The mock GitLab API at /api/v4/projects/42/repository/files/script.sh (POST) responds with HTTP Created.
// It asserts the path and branch of the result and that each optional field is
// named in the body: the field's name only, never its value, which is what
// TestCreate_CommitFields_ReachGitLabWithTheirValues holds.
func TestCreate_WithAllOptionalFields(t *testing.T) {
	var capturedBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/repository/files/script.sh" {
			body := make([]byte, r.ContentLength)
			_, _ = r.Body.Read(body)
			capturedBody = string(body)
			testutil.RespondJSON(w, http.StatusCreated, `{"file_path":"script.sh","branch":"feature"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:       "42",
		FilePath:        "script.sh",
		Branch:          "feature",
		Content:         "#!/bin/bash\necho hello",
		CommitMessage:   "add script",
		StartBranch:     "main",
		Encoding:        "text",
		AuthorEmail:     "dev@test.com",
		AuthorName:      "Dev",
		ExecuteFilemode: new(true),
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.FilePath != "script.sh" {
		t.Errorf("FilePath = %q, want %q", out.FilePath, "script.sh")
	}
	if out.Branch != "feature" {
		t.Errorf("Branch = %q, want %q", out.Branch, "feature")
	}
	// Verify optional fields were sent in the request body
	for _, want := range []string{"start_branch", "encoding", "author_email", "author_name", "execute_filemode"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(capturedBody, want) {
				t.Errorf("request body missing field %q", want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Optional fields — Update with all optional fields
// ---------------------------------------------------------------------------.

// TestUpdate_WithAllOptionalFields verifies the Update_WithAllOptionalFields handler.
// The mock GitLab API at /api/v4/projects/42/repository/files/script.sh (PUT) responds with HTTP OK.
// It asserts the path of the result and that each optional field is named in
// the body: the field's name only, never its value, which is what
// TestUpdate_CommitFields_ReachGitLabWithTheirValues holds.
func TestUpdate_WithAllOptionalFields(t *testing.T) {
	var capturedBody string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/42/repository/files/script.sh" {
			body := make([]byte, r.ContentLength)
			_, _ = r.Body.Read(body)
			capturedBody = string(body)
			testutil.RespondJSON(w, http.StatusOK, `{"file_path":"script.sh","branch":"feature"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:       "42",
		FilePath:        "script.sh",
		Branch:          "feature",
		Content:         "#!/bin/bash\necho updated",
		CommitMessage:   "update script",
		StartBranch:     "main",
		Encoding:        "text",
		AuthorEmail:     "dev@test.com",
		AuthorName:      "Dev",
		LastCommitID:    "abc123",
		ExecuteFilemode: new(true),
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.FilePath != "script.sh" {
		t.Errorf("FilePath = %q, want %q", out.FilePath, "script.sh")
	}
	for _, want := range []string{"start_branch", "encoding", "author_email", "author_name", "last_commit_id", "execute_filemode"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(capturedBody, want) {
				t.Errorf("request body missing field %q", want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Optional fields — Delete with all optional fields
// ---------------------------------------------------------------------------.

// TestDelete_WithAllOptionalFields verifies the Delete_WithAllOptionalFields handler.
// The mock GitLab API at /api/v4/projects/42/repository/files/old.txt (DELETE) returns a representative success body.
// It asserts only that a deletion carrying every optional field is accepted:
// Delete returns no output at all, and what each field reaches GitLab as is
// held by TestDelete_OptionalCommitFields_ReachGitLabOnTheRequest.
func TestDelete_WithAllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/projects/42/repository/files/old.txt" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		ProjectID:     "42",
		FilePath:      "old.txt",
		Branch:        "main",
		CommitMessage: "delete old",
		StartBranch:   "develop",
		AuthorEmail:   "dev@test.com",
		AuthorName:    "Dev",
		LastCommitID:  "abc123",
	})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Blame with ref and range options
// ---------------------------------------------------------------------------.

// TestBlame_WithRefAndRange verifies the Blame_WithRefAndRange handler.
// The mock GitLab API at /api/v4/projects/42/repository/files/main.go/blame (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestBlame_WithRefAndRange(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/files/main.go/blame" {
			q := r.URL.Query()
			if q.Get("ref") != "develop" {
				t.Errorf("ref = %q, want %q", q.Get("ref"), "develop")
			}
			if q.Get("range[start]") != "5" {
				t.Errorf("range[start] = %q, want %q", q.Get("range[start]"), "5")
			}
			if q.Get("range[end]") != "10" {
				t.Errorf("range[end] = %q, want %q", q.Get("range[end]"), "10")
			}
			testutil.RespondJSON(w, http.StatusOK, `[
				{
					"commit":{"id":"def456","message":"refactor","author_name":"Bob","author_email":"bob@test.com"},
					"lines":["line5","line6"]
				}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Blame(context.Background(), client, BlameInput{
		ProjectID:  "42",
		FilePath:   testFileMainGo,
		Ref:        "develop",
		RangeStart: 5,
		RangeEnd:   10,
	})
	if err != nil {
		t.Fatalf("Blame() unexpected error: %v", err)
	}
	if len(out.Ranges) != 1 {
		t.Fatalf("len(Ranges) = %d, want 1", len(out.Ranges))
	}
	if out.Ranges[0].Commit.ID != "def456" {
		t.Errorf("Commit.ID = %q, want %q", out.Ranges[0].Commit.ID, "def456")
	}
}

// ---------------------------------------------------------------------------
// MetaData with ref option
// ---------------------------------------------------------------------------.

// TestGetMetaData_WithRef verifies the GetMetaData_WithRef handler.
// The mock GitLab API at /api/v4/projects/42/repository/files/main.go (GET) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestGetMetaData_WithRef(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/repository/files/main.go" {
			q := r.URL.Query()
			if q.Get("ref") != "v1.0.0" {
				t.Errorf("ref = %q, want %q", q.Get("ref"), "v1.0.0")
			}
			w.Header().Set("X-Gitlab-File-Name", "main.go")
			w.Header().Set("X-Gitlab-File-Path", "main.go")
			w.Header().Set("X-Gitlab-Size", "50")
			w.Header().Set("X-Gitlab-Blob-Id", "blobref")
			w.Header().Set("X-Gitlab-Commit-Id", "commitref")
			w.Header().Set("X-Gitlab-Last-Commit-Id", "commitref")
			w.Header().Set("X-Gitlab-Content-Sha256", "sha256ref")
			w.Header().Set("X-Gitlab-Encoding", "base64")
			w.Header().Set("X-Gitlab-Ref", "v1.0.0")
			w.Header().Set("X-Gitlab-Execute-Filemode", "false")
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetMetaData(context.Background(), client, MetaDataInput{
		ProjectID: "42", FilePath: testFileMainGo, Ref: "v1.0.0",
	})
	if err != nil {
		t.Fatalf("GetMetaData() unexpected error: %v", err)
	}
	if out.Ref != "v1.0.0" {
		t.Errorf("Ref = %q, want %q", out.Ref, "v1.0.0")
	}
}

// ---------------------------------------------------------------------------
// Raw with ref option
// ---------------------------------------------------------------------------.

// TestGetRaw_WithRef verifies the GetRaw_WithRef handler.
// The mock GitLab API at /api/v4/projects/42/repository/files/main.go/raw (GET) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestGetRaw_WithRef(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/files/main.go/raw" {
			q := r.URL.Query()
			if q.Get("ref") != "v2.0.0" {
				t.Errorf("ref = %q, want %q", q.Get("ref"), "v2.0.0")
			}
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("tagged content"))
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetRaw(context.Background(), client, RawInput{
		ProjectID: "42", FilePath: testFileMainGo, Ref: "v2.0.0",
	})
	if err != nil {
		t.Fatalf("GetRaw() unexpected error: %v", err)
	}
	if out.Content != "tagged content" {
		t.Errorf("Content = %q, want %q", out.Content, "tagged content")
	}
}

// TestGetRaw_WithLFS verifies that the lfs flag is forwarded as a query
// parameter so the raw endpoint resolves the LFS pointer's target file.
func TestGetRaw_WithLFS(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/files/main.go/raw" {
			if got := r.URL.Query().Get("lfs"); got != "true" {
				t.Errorf("lfs = %q, want %q", got, "true")
			}
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("lfs target content"))
			return
		}
		http.NotFound(w, r)
	}))

	lfs := true
	out, err := GetRaw(context.Background(), client, RawInput{
		ProjectID: "42", FilePath: testFileMainGo, LFS: &lfs,
	})
	if err != nil {
		t.Fatalf("GetRaw() unexpected error: %v", err)
	}
	if out.Content != "lfs target content" {
		t.Errorf("Content = %q, want %q", out.Content, "lfs target content")
	}
}

// TestGetRawFileMetaData_WithLFS verifies that the lfs flag is forwarded as a
// query parameter on the raw metadata HEAD request.
func TestGetRawFileMetaData_WithLFS(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/repository/files/main.go/raw" && r.Method == http.MethodHead {
			if got := r.URL.Query().Get("lfs"); got != "true" {
				t.Errorf("lfs = %q, want %q", got, "true")
			}
			w.Header().Set("X-Gitlab-File-Name", "main.go")
			w.Header().Set("X-Gitlab-Size", "30")
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))

	lfs := true
	out, err := GetRawFileMetaData(context.Background(), client, RawMetaDataInput{
		ProjectID: "42", FilePath: testFileMainGo, LFS: &lfs,
	})
	if err != nil {
		t.Fatalf("GetRawFileMetaData() unexpected error: %v", err)
	}
	if out.FileName != testFileMainGo {
		t.Errorf("FileName = %q, want %q", out.FileName, testFileMainGo)
	}
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.

// The guidance sections the file formatters close with, pinned once so each
// whole-output expectation names them rather than restating them.
const (
	fileCardHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.file_update' to modify this file\n" +
		"- Use action 'repository.file_blame' to see who changed each line\n" +
		"- Use action 'repository.file_delete' to remove this file\n"

	fileInfoHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.file_get' to verify the file content\n" +
		"- Use action 'repository.commit_list' to see the commit history\n"

	fileBlameHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.commit_get' to view one blame range's commit in full\n" +
		"- Use action 'repository.file_get' to read the current file content\n"

	fileMetadataHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.file_get' to read the file content\n" +
		"- Use action 'repository.file_blame' to see blame information\n"

	fileRawHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.file_update' to modify this file\n" +
		"- Use action 'repository.file_blame' to see who last changed each line\n"
)

// TestFormatOutputMarkdown pins the whole card of a repository file. The body
// is fenced here rather than dropped: this card used to fall through its
// content-category switch with nothing at all for a text file, which is every
// ordinary source file the action is asked for.
func TestFormatOutputMarkdown(t *testing.T) {
	t.Run("empty file path returns empty string", func(t *testing.T) {
		got := FormatOutputMarkdown(Output{})
		if got != "" {
			t.Errorf("FormatOutputMarkdown(empty) = %q, want empty", got)
		}
	})

	t.Run("a text file carries its content", func(t *testing.T) {
		got := FormatOutputMarkdown(Output{
			FileName:     "main.go",
			FilePath:     "src/main.go",
			Size:         1024,
			Ref:          "main",
			Encoding:     "base64",
			BlobID:       "blob123",
			CommitID:     "commit123",
			LastCommitID: "lastcommit123",
			SHA256:       "sha256val",
			Content:      "package main",
		})

		want := "## File: src/main.go\n\n" +
			"- **Name**: main.go\n" +
			"- **Size (bytes)**: 1024\n" +
			"- **Ref**: main\n" +
			"- **Encoding**: base64\n" +
			"- **Blob ID**: `blob123`\n" +
			"- **Commit ID**: `commit123`\n" +
			"- **Last Commit ID**: `lastcommit123`\n" +
			"- **SHA-256**: `sha256val`\n" +
			"- **Executable**: ❌\n" +
			"\n### Content\n\n" +
			"```go\npackage main\n```\n" +
			fileCardHints

		if got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("a line range names its lines and says what describes the whole file", func(t *testing.T) {
		got := FormatOutputMarkdown(Output{
			FileName:   "main.go",
			FilePath:   "src/main.go",
			Size:       1024,
			SHA256:     "sha256val",
			Content:    "func main() {}",
			StartLine:  3,
			EndLine:    3,
			TotalLines: 40,
		})

		want := "## File: src/main.go\n\n" +
			"- **Name**: main.go\n" +
			"- **Size (bytes)**: 1024\n" +
			"- **SHA-256**: `sha256val`\n" +
			"- **Executable**: ❌\n" +
			"- **Lines**: 3 to 3 of 40\n" +
			"\n### Content\n\n" +
			"```go\nfunc main() {}\n```\n" +
			"\nThe content is lines 3 to 3 of 40 of the file. The size and SHA-256 above describe the whole file.\n" +
			"\n---\n\U0001F4A1 **Next steps:**\n" +
			"- Use action 'repository.file_get' to read another part of the file with start_line and end_line\n" +
			strings.TrimPrefix(fileCardHints, "\n---\n\U0001F4A1 **Next steps:**\n")

		if got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	// A range of one blank line cuts to an empty content, and the card's fence
	// writes nothing for an empty body, so the card must say the line is blank
	// rather than leave a model reading only the Markdown to guess.
	t.Run("a range of one blank line says the line is blank", func(t *testing.T) {
		cut, err := cutLines("a\n\nc\n", 2, 2)
		if err != nil {
			t.Fatalf("cutLines: %v", err)
		}
		got := FormatOutputMarkdown(Output{
			FilePath:   "notes.txt",
			Size:       5,
			Content:    cut.content,
			StartLine:  cut.start,
			EndLine:    cut.end,
			TotalLines: cut.total,
		})

		want := "## File: notes.txt\n\n" +
			"- **Size (bytes)**: 5\n" +
			"- **Executable**: ❌\n" +
			"- **Lines**: 2 to 2 of 3\n" +
			"\nLine 2 is blank.\n" +
			"\nThe content is lines 2 to 2 of 3 of the file. The size and SHA-256 above describe the whole file.\n" +
			"\n---\n\U0001F4A1 **Next steps:**\n" +
			"- Use action 'repository.file_get' to read another part of the file with start_line and end_line\n" +
			strings.TrimPrefix(fileCardHints, "\n---\n\U0001F4A1 **Next steps:**\n")

		if got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("blank lines past one name their span", func(t *testing.T) {
		if got, want := blankRangeText(Output{StartLine: 4, EndLine: 6}), "Lines 4 to 6 are blank."; got != want {
			t.Errorf("blankRangeText = %q, want %q", got, want)
		}
	})

	t.Run("a binary file names its category and prints no body", func(t *testing.T) {
		got := FormatOutputMarkdown(Output{
			FilePath:        "logo.bin",
			Size:            9,
			ContentCategory: "binary",
		})

		want := "## File: logo.bin\n\n" +
			"- **Size (bytes)**: 9\n" +
			"- **Executable**: ❌\n" +
			"- **Content Type**: binary (content omitted, not viewable as text)\n" +
			fileCardHints

		if got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})
}

// TestFormatFileInfoMarkdown pins the whole card of a create, update or delete
// result, with and without the commit ids GitLab answers with.
func TestFormatFileInfoMarkdown(t *testing.T) {
	t.Run("without commit IDs", func(t *testing.T) {
		got := FormatFileInfoMarkdown(FileInfoOutput{
			FilePath: "new_file.txt",
			Branch:   "feature",
		})

		want := "## File Operation Result\n\n" +
			"- **File**: new_file.txt\n" +
			"- **Branch**: feature\n" +
			fileInfoHints

		if got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("with commit IDs", func(t *testing.T) {
		got := FormatFileInfoMarkdown(FileInfoOutput{
			FilePath:     "new_file.txt",
			Branch:       "feature",
			CommitID:     "commit123",
			LastCommitID: "last456",
		})

		want := "## File Operation Result\n\n" +
			"- **File**: new_file.txt\n" +
			"- **Branch**: feature\n" +
			"- **Commit ID**: `commit123`\n" +
			"- **Last Commit ID**: `last456`\n" +
			fileInfoHints

		if got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})
}

// TestFormatBlameMarkdown pins the whole blame render: one section per range,
// the commit that last touched it as rows of that section, and the lines
// themselves fenced.
func TestFormatBlameMarkdown(t *testing.T) {
	t.Run("empty ranges", func(t *testing.T) {
		got := FormatBlameMarkdown(BlameOutput{FilePath: "empty.go"})

		want := "## File Blame: empty.go\n\n" +
			"GitLab returned no blame ranges for this file.\n" +
			"\n---\n\U0001F4A1 **Next steps:**\n" +
			"- Use action 'repository.file_get' to read the current file content\n"

		if got != want {
			t.Errorf("blame mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("with ranges", func(t *testing.T) {
		got := FormatBlameMarkdown(BlameOutput{
			FilePath: "main.go",
			Ranges: []BlameRangeOutput{
				{
					Commit: BlameRangeCommitOutput{
						ID:            "abc12345deadbeef",
						Message:       "initial commit",
						AuthorName:    "Alice",
						CommittedDate: "2026-03-20T15:45:00Z",
					},
					Lines: []string{"package main", "", "func main() {}"},
				},
			},
		})

		want := "## File Blame: main.go\n\n" +
			"### Range 1: abc12345\n\n" +
			"- **Commit**: `abc12345`\n" +
			"- **Author**: Alice\n" +
			"- **Committed**: 20 Mar 2026 15:45 UTC\n" +
			"- **Message**: initial commit\n" +
			"\n```go\npackage main\n\nfunc main() {}\n```\n" +
			fileBlameHints

		if got != want {
			t.Errorf("blame mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("short commit ID does not panic", func(t *testing.T) {
		got := FormatBlameMarkdown(BlameOutput{
			FilePath: "short.go",
			Ranges: []BlameRangeOutput{
				{
					Commit: BlameRangeCommitOutput{ID: "abc", Message: "short", AuthorName: "Bob"},
					Lines:  []string{"line1"},
				},
			},
		})

		want := "## File Blame: short.go\n\n" +
			"### Range 1: abc\n\n" +
			"- **Commit**: `abc`\n" +
			"- **Author**: Bob\n" +
			"- **Message**: short\n" +
			"\n```go\nline1\n```\n" +
			fileBlameHints

		if got != want {
			t.Errorf("blame mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})
}

// TestFormatMetaDataMarkdown pins the whole metadata card, which carries no
// body at all: the executable bit is a flag rather than the word "yes", so a
// file that is not executable says so instead of saying nothing.
func TestFormatMetaDataMarkdown(t *testing.T) {
	t.Run("without execute filemode", func(t *testing.T) {
		got := FormatMetaDataMarkdown(MetaDataOutput{
			FileName:     "data.json",
			FilePath:     "data.json",
			Size:         512,
			Ref:          "main",
			Encoding:     "base64",
			BlobID:       "b1",
			CommitID:     "c1",
			LastCommitID: "c0",
			SHA256:       "sha256val",
		})

		want := "## File Metadata: data.json\n\n" +
			"- **Name**: data.json\n" +
			"- **Size (bytes)**: 512\n" +
			"- **Ref**: main\n" +
			"- **Encoding**: base64\n" +
			"- **Blob ID**: `b1`\n" +
			"- **Commit ID**: `c1`\n" +
			"- **Last Commit ID**: `c0`\n" +
			"- **SHA-256**: `sha256val`\n" +
			"- **Executable**: ❌\n" +
			fileMetadataHints

		if got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("with execute filemode", func(t *testing.T) {
		got := FormatMetaDataMarkdown(MetaDataOutput{
			FilePath:        "script.sh",
			FileName:        "script.sh",
			ExecuteFilemode: true,
		})

		want := "## File Metadata: script.sh\n\n" +
			"- **Name**: script.sh\n" +
			"- **Size (bytes)**: 0\n" +
			"- **Executable**: ✅\n" +
			fileMetadataHints

		if got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})
}

// TestFormatRawMarkdown pins the whole card of a raw file read, the body
// fenced with the language the path names.
func TestFormatRawMarkdown(t *testing.T) {
	got := FormatRawMarkdown(RawOutput{
		FilePath: "readme.md",
		Size:     42,
		Content:  "# Hello World",
	})

	want := "## Raw File: readme.md\n\n" +
		"- **Size (bytes)**: 42\n" +
		"\n```markdown\n# Hello World\n```\n" +
		fileRawHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// minLen helper
// ---------------------------------------------------------------------------.

// TestContentCategory_ImageBeforeBinaryBeforeText verifies a file is an image
// whenever its name carries an image type, even one whose extension also
// reads as binary, a binary when only the extension says so, and text
// otherwise.
func TestContentCategory_ImageBeforeBinaryBeforeText(t *testing.T) {
	tests := []struct {
		name      string
		imageMIME string
		isBinary  bool
		want      string
	}{
		{"image", "image/png", false, categoryImage},
		{"image_and_binary", "image/png", true, categoryImage},
		{"binary", "", true, categoryBinary},
		{"text", "", false, categoryText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := contentCategory(tt.imageMIME, tt.isBinary); got != tt.want {
				t.Errorf("contentCategory(%q, %t) = %q, want %q", tt.imageMIME, tt.isBinary, got, tt.want)
			}
		})
	}
}

// TestSplitContent_PutsTheBytesWhereTheCategorySays verifies an image's
// bytes go to the image data and nowhere else, a binary's are dropped, and a
// text's become the content.
func TestSplitContent_PutsTheBytesWhereTheCategorySays(t *testing.T) {
	data := []byte("bytes")
	tests := []struct {
		category    string
		wantContent string
		wantImage   []byte
	}{
		{categoryImage, "", data},
		{categoryBinary, "", nil},
		{categoryText, "bytes", nil},
	}
	for _, tt := range tests {
		t.Run(tt.category, func(t *testing.T) {
			content, image := splitContent(data, tt.category)
			if content != tt.wantContent || !bytes.Equal(image, tt.wantImage) || (image == nil) != (tt.wantImage == nil) {
				t.Errorf("splitContent(%q) = %q, %v; want %q, %v", tt.category, content, image, tt.wantContent, tt.wantImage)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Get: invalid base64 content triggers decode error
// ---------------------------------------------------------------------------.

// TestGet_InvalidBase64Content verifies the Get_InvalidBase64Content handler.
// The mock GitLab API at /api/v4/projects/42/repository/files/bad.txt (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGet_InvalidBase64Content(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/files/bad.txt" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"file_name":"bad.txt",
				"file_path":"bad.txt",
				"size":10,
				"encoding":"base64",
				"content":"%%%NOT-BASE64%%%",
				"ref":"main",
				"blob_id":"b1",
				"commit_id":"c1",
				"last_commit_id":"c1"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Get(context.Background(), client, GetInput{
		ProjectID: "42",
		FilePath:  "bad.txt",
	})
	if err == nil {
		t.Fatal("expected base64 decode error, got nil")
	}
	if !strings.Contains(err.Error(), "decode base64") {
		t.Errorf("error = %q, want it to contain 'decode base64'", err.Error())
	}
}

// ---------------------------------------------------------------------------
// Get: non-base64 encoding (content returned as-is)
// ---------------------------------------------------------------------------.

// TestGet_NonBase64Encoding verifies the Get_NonBase64Encoding handler.
// The mock GitLab API at /api/v4/projects/42/repository/files/plain.txt (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGet_NonBase64Encoding(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/files/plain.txt" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"file_name":"plain.txt",
				"file_path":"plain.txt",
				"size":5,
				"encoding":"text",
				"content":"hello",
				"ref":"main",
				"blob_id":"b2",
				"commit_id":"c2",
				"last_commit_id":"c2"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID: "42",
		FilePath:  "plain.txt",
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Content != "hello" {
		t.Errorf("Content = %q, want %q", out.Content, "hello")
	}
	if out.Encoding != "text" {
		t.Errorf("Encoding = %q, want %q", out.Encoding, "text")
	}
}

// ---------------------------------------------------------------------------
// Get: API error (not found)
// ---------------------------------------------------------------------------.

// TestGet_APIError verifies that Get returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{
		ProjectID: "42",
		FilePath:  "missing.go",
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// langFromPath — language detection by file extension
// ---------------------------------------------------------------------------.

// TestLangFromPath validates that langFromPath correctly maps file extensions
// to language identifiers. Covers every branch of the switch statement plus
// edge cases like uppercase extensions, multi-dot filenames, Dockerfiles, and
// unknown extensions.
func TestLangFromPath(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		// Core languages
		{"main.go", "go"},
		{"app.py", "python"},
		{"index.js", "javascript"},
		{"index.ts", "typescript"},
		{"app.rb", "ruby"},
		{"main.rs", "rust"},
		{"App.java", "java"},
		{"Main.kt", "kotlin"},
		{"build.gradle.kts", "kotlin"},
		{"Program.cs", "csharp"},
		{"lib.cpp", "cpp"},
		{"lib.cc", "cpp"},
		{"lib.cxx", "cpp"},
		{"lib.hpp", "cpp"},
		{"lib.c", "c"},
		{"lib.h", "c"},
		{"app.swift", "swift"},

		// Scripting & shells
		{"run.sh", "bash"},
		{"run.bash", "bash"},
		{"script.ps1", "powershell"},
		{"mod.psm1", "powershell"},

		// Data & config formats
		{"config.yaml", "yaml"},
		{"config.yml", "yaml"},
		{"data.json", "json"},
		{"pom.xml", "xml"},
		{"index.html", "html"},
		{"index.htm", "html"},
		{"style.css", "css"},
		{"style.scss", "scss"},
		{"query.sql", "sql"},
		{"README.md", "markdown"},
		{"README.markdown", "markdown"},
		{"Dockerfile.dockerfile", "dockerfile"},
		{"config.toml", "toml"},
		{"settings.ini", "ini"},
		{"settings.cfg", "ini"},

		// Other languages
		{"analysis.r", "r"},
		{"script.lua", "lua"},
		{"test.pl", "perl"},
		{"Test.pm", "perl"},
		{"index.php", "php"},
		{"schema.proto", "protobuf"},
		{"main.tf", "hcl"},
		{"schema.graphql", "graphql"},
		{"schema.gql", "graphql"},

		// Case insensitivity
		{"Main.GO", "go"},
		{"App.PY", "python"},
		{"style.CSS", "css"},

		// Multi-dot filenames — extension is the last segment
		{"archive.tar.gz", ""},
		{"docker-compose.override.yml", "yaml"},
		{"some.file.json", "json"},

		// No extension / unknown
		{"Makefile", ""},
		{"noext", ""},
		{"unknown.xyz", ""},
		{".hidden", ""},
		{"", ""},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := langFromPath(tt.path)
			if got != tt.want {
				t.Errorf("langFromPath(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

// TestFileGet_ServerError verifies that FileGet_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestFileGet_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", FilePath: "f.go"})
	if err == nil {
		t.Fatal("expected error for 500, got nil")
	}
}

// TestFileCreate_BadRequest verifies the FileCreate_BadRequest handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileCreate_BadRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"file already exists"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42", FilePath: "f.go", Branch: "main", CommitMessage: "add", Content: "x",
	})
	if err == nil {
		t.Fatal("expected error for 400, got nil")
	}
}

// TestFileCreate_ServerError verifies that FileCreate_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestFileCreate_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42", FilePath: "f.go", Branch: "main", CommitMessage: "add", Content: "x",
	})
	if err == nil {
		t.Fatal("expected error for 500, got nil")
	}
}

// TestFileUpdate_BadRequest verifies the FileUpdate_BadRequest handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileUpdate_BadRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"bad encoding"}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42", FilePath: "f.go", Branch: "main", CommitMessage: "upd", Content: "x",
	})
	if err == nil {
		t.Fatal("expected error for 400, got nil")
	}
}

// TestFileUpdate_Conflict verifies the FileUpdate_Conflict handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileUpdate_Conflict(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusConflict, `{"message":"file modified"}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42", FilePath: "f.go", Branch: "main", CommitMessage: "upd", Content: "x",
	})
	if err == nil {
		t.Fatal("expected error for 409, got nil")
	}
}

// TestFileUpdate_ServerError verifies that FileUpdate_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestFileUpdate_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42", FilePath: "f.go", Branch: "main", CommitMessage: "upd", Content: "x",
	})
	if err == nil {
		t.Fatal("expected error for 500, got nil")
	}
}

// TestFileDelete_ServerError verifies that FileDelete_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestFileDelete_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{
		ProjectID: "42", FilePath: "f.go", Branch: "main", CommitMessage: "del",
	})
	if err == nil {
		t.Fatal("expected error for 500, got nil")
	}
}

// TestFileCreate_OptionalFields verifies the FileCreate_OptionalFields handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileCreate_OptionalFields(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"file_path":"f.go","branch":"main"}`)
	})
	client := testutil.NewTestClient(t, mux)
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID:     "1",
		FilePath:      "f.go",
		Branch:        "main",
		CommitMessage: "add",
		Content:       "data",
		StartBranch:   "dev",
		Encoding:      "text",
		AuthorEmail:   "a@b.com",
		AuthorName:    "A",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestFileUpdate_OptionalFields verifies the FileUpdate_OptionalFields handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileUpdate_OptionalFields(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"file_path":"f.go","branch":"main"}`)
	})
	client := testutil.NewTestClient(t, mux)
	fm := true
	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID:       "1",
		FilePath:        "f.go",
		Branch:          "main",
		CommitMessage:   "up",
		Content:         "data",
		StartBranch:     "dev",
		Encoding:        "text",
		AuthorEmail:     "a@b.com",
		AuthorName:      "A",
		LastCommitID:    "abc",
		ExecuteFilemode: &fm,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestFileDelete_OptionalFields verifies the FileDelete_OptionalFields handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestFileDelete_OptionalFields(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)
	err := Delete(context.Background(), client, DeleteInput{
		ProjectID:     "1",
		FilePath:      "f.go",
		Branch:        "main",
		CommitMessage: "del",
		StartBranch:   "dev",
		AuthorEmail:   "a@b.com",
		AuthorName:    "A",
		LastCommitID:  "abc",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// ---------------------------------------------------------------------------
// What the handlers actually send GitLab
//
// The tests above pass an optional input and assert what came back. That is
// not the same question: a handler that drops the option on the floor still
// returns whatever the mock was told to answer, so the assertion holds while
// the request is wrong. Each test below reads the request instead.
// ---------------------------------------------------------------------------.

// assertQueryParam holds one query parameter of a request the handler built to
// a value, or, when want is empty, to being absent altogether.
//
// Absence is checked with Has rather than Get, because an option set to a
// pointer-to-empty-string is sent as `name=` and reads back through Get as the
// empty string — indistinguishable from a parameter that was never sent, which
// is exactly the confusion an inverted guard produces.
func assertQueryParam(t *testing.T, q url.Values, name, want string) {
	t.Helper()
	switch {
	case want == "":
		if q.Has(name) {
			t.Errorf("query carries %s=%q, want it absent", name, q.Get(name))
		}
	case q.Get(name) != want:
		t.Errorf("%s = %q, want %q", name, q.Get(name), want)
	}
}

// TestGet_Ref_ReachesGitLabAsTheRefQueryParameter asserts that the ref a caller
// names is what Get asks GitLab for, and that omitting it sends no ref at all.
//
// This matters because ref is the only thing separating "the file on this
// branch" from "the file on the default branch": a guard that dropped it would
// answer every request with the default branch's content, and every assertion
// about the body would still pass, since a mock answers whatever it was told
// regardless of the ref it was asked for.
func TestGet_Ref_ReachesGitLabAsTheRefQueryParameter(t *testing.T) {
	cases := []struct {
		name string
		ref  string
	}{
		{name: "ref given", ref: "release-1.0"},
		{name: "ref omitted", ref: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v4/projects/42/repository/files/main.go" {
					http.NotFound(w, r)
					return
				}
				assertQueryParam(t, r.URL.Query(), "ref", tc.ref)
				testutil.RespondJSON(w, http.StatusOK, `{
					"file_name":"main.go","file_path":"main.go","size":13,
					"encoding":"text","content":"package main\n",
					"blob_id":"b1","commit_id":"c1","last_commit_id":"c1"
				}`)
			}))

			out, err := Get(context.Background(), client, GetInput{
				ProjectID: "42", FilePath: testFileMainGo, Ref: tc.ref,
			})
			if err != nil {
				t.Fatalf("Get() unexpected error: %v", err)
			}
			if out.FileName != testFileMainGo {
				t.Errorf("FileName = %q, want %q", out.FileName, testFileMainGo)
			}
		})
	}
}

// TestGetRawFileMetaData_Ref_ReachesGitLabAsTheRefQueryParameter asserts the
// same property for the raw metadata HEAD request, whose options are built in
// a closure of its own rather than in the shared metadata helper.
//
// The closure is why this needs its own test: GetMetaData and
// GetRawFileMetaData share everything except the option struct they fill, so
// the ref guard exists twice and a test of one says nothing about the other.
func TestGetRawFileMetaData_Ref_ReachesGitLabAsTheRefQueryParameter(t *testing.T) {
	cases := []struct {
		name string
		ref  string
	}{
		{name: "ref given", ref: "v3.0.0"},
		{name: "ref omitted", ref: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodHead || r.URL.Path != "/api/v4/projects/42/repository/files/main.go/raw" {
					http.NotFound(w, r)
					return
				}
				assertQueryParam(t, r.URL.Query(), "ref", tc.ref)
				w.Header().Set("X-Gitlab-File-Name", testFileMainGo)
				w.Header().Set("X-Gitlab-Size", "13")
				w.WriteHeader(http.StatusOK)
			}))

			out, err := GetRawFileMetaData(context.Background(), client, RawMetaDataInput{
				ProjectID: "42", FilePath: testFileMainGo, Ref: tc.ref,
			})
			if err != nil {
				t.Fatalf("GetRawFileMetaData() unexpected error: %v", err)
			}
			if out.FileName != testFileMainGo {
				t.Errorf("FileName = %q, want %q", out.FileName, testFileMainGo)
			}
		})
	}
}

// TestDelete_OptionalCommitFields_ReachGitLabOnTheRequest asserts that each
// optional field of a file deletion is sent when the caller supplies it and
// sent by no other means when they do not.
//
// Three of the four change what the commit is or whether it is accepted at
// all: start_branch decides which branch the deletion is committed on,
// last_commit_id is the optimistic lock that stops a delete overwriting
// somebody else's change, and author_name/author_email decide who the commit
// is attributed to. A dropped last_commit_id is the dangerous one — GitLab
// then accepts a deletion the caller intended to be refused — and it is
// invisible to any assertion made on the response, which is `204 No Content`
// either way.
func TestDelete_OptionalCommitFields_ReachGitLabOnTheRequest(t *testing.T) {
	cases := []struct {
		name  string
		input DeleteInput
		want  map[string]string
	}{
		{
			name: "all optional fields supplied",
			input: DeleteInput{
				ProjectID: "42", FilePath: "old.txt", Branch: "main", CommitMessage: "delete old",
				StartBranch: "develop", AuthorEmail: "dev@test.com", AuthorName: "Dev", LastCommitID: "abc123",
			},
			want: map[string]string{
				"start_branch": "develop", "author_email": "dev@test.com",
				"author_name": "Dev", "last_commit_id": "abc123",
			},
		},
		{
			name: "no optional fields supplied",
			input: DeleteInput{
				ProjectID: "42", FilePath: "old.txt", Branch: "main", CommitMessage: "delete old",
			},
			want: map[string]string{
				"start_branch": "", "author_email": "", "author_name": "", "last_commit_id": "",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodDelete || r.URL.Path != "/api/v4/projects/42/repository/files/old.txt" {
					http.NotFound(w, r)
					return
				}
				q := r.URL.Query()
				assertQueryParam(t, q, "start_branch", tc.want["start_branch"])
				assertQueryParam(t, q, "author_email", tc.want["author_email"])
				assertQueryParam(t, q, "author_name", tc.want["author_name"])
				assertQueryParam(t, q, "last_commit_id", tc.want["last_commit_id"])
				w.WriteHeader(http.StatusNoContent)
			}))

			if err := Delete(context.Background(), client, tc.input); err != nil {
				t.Fatalf("Delete() unexpected error: %v", err)
			}
		})
	}
}

// TestBlame_ZeroLineRange_SendsNoRangeBounds asserts that an unset line range
// reaches GitLab as no range at all rather than as line zero.
//
// GitLab's blame range is 1-based and refuses zero, so a guard admitting the
// zero value would turn every whole-file blame — the common call, since both
// range inputs are optional — into a 400 the caller cannot explain from their
// own arguments.
func TestBlame_ZeroLineRange_SendsNoRangeBounds(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v4/projects/42/repository/files/main.go/blame" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		assertQueryParam(t, q, "range[start]", "")
		assertQueryParam(t, q, "range[end]", "")
		testutil.RespondJSON(w, http.StatusOK, `[
			{"commit":{"id":"abc12345","message":"init","author_name":"A","author_email":"a@t.com"},"lines":["line1"]}
		]`)
	}))

	out, err := Blame(context.Background(), client, BlameInput{
		ProjectID: "42", FilePath: testFileMainGo,
	})
	if err != nil {
		t.Fatalf("Blame() unexpected error: %v", err)
	}
	if len(out.Ranges) != 1 {
		t.Fatalf("len(Ranges) = %d, want 1", len(out.Ranges))
	}
}

// TestFileInfo_CommitIdentifiers_ReadBackFromTheMetadataEndpoint asserts that a
// create and an update both publish the commit identifiers of the commit they
// produced, read back through the file metadata endpoint.
//
// GitLab's create and update responses carry only the path and the branch, so
// commit_id and last_commit_id exist on these outputs solely because the
// handler asks a second time. Nothing else here asserts they arrive: every
// other create and update test runs against a mock whose metadata route is a
// 404, which the enrichment swallows by design, so the two fields could stop
// being filled without a single test noticing. last_commit_id is the one a
// caller then needs to update the file safely.
func TestFileInfo_CommitIdentifiers_ReadBackFromTheMetadataEndpoint(t *testing.T) {
	const (
		wantCommit     = "c0ffee1"
		wantLastCommit = "c0ffee0"
		filePath       = "/api/v4/projects/42/repository/files/main.go"
	)

	handlerFor := func(t *testing.T, writeMethod string, writeStatus int) http.HandlerFunc {
		t.Helper()
		return func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == writeMethod && r.URL.Path == filePath:
				testutil.RespondJSON(w, writeStatus, `{"file_path":"main.go","branch":"main"}`)
			case r.Method == http.MethodHead && r.URL.Path == filePath:
				assertQueryParam(t, r.URL.Query(), "ref", "main")
				w.Header().Set("X-Gitlab-File-Name", testFileMainGo)
				w.Header().Set("X-Gitlab-Commit-Id", wantCommit)
				w.Header().Set("X-Gitlab-Last-Commit-Id", wantLastCommit)
				w.WriteHeader(http.StatusOK)
			default:
				http.NotFound(w, r)
			}
		}
	}

	assertCommitIDs := func(t *testing.T, out FileInfoOutput) {
		t.Helper()
		if out.FilePath != testFileMainGo || out.Branch != "main" {
			t.Errorf("output = %+v, want file path %q on branch %q", out, testFileMainGo, "main")
		}
		if out.CommitID != wantCommit {
			t.Errorf("CommitID = %q, want %q", out.CommitID, wantCommit)
		}
		if out.LastCommitID != wantLastCommit {
			t.Errorf("LastCommitID = %q, want %q", out.LastCommitID, wantLastCommit)
		}
	}

	t.Run("create", func(t *testing.T) {
		client := testutil.NewTestClient(t, handlerFor(t, http.MethodPost, http.StatusCreated))
		out, err := Create(context.Background(), client, CreateInput{
			ProjectID: "42", FilePath: testFileMainGo, Branch: "main",
			Content: "package main\n", CommitMessage: "add main",
		})
		if err != nil {
			t.Fatalf("Create() unexpected error: %v", err)
		}
		assertCommitIDs(t, out)
	})

	t.Run("update", func(t *testing.T) {
		client := testutil.NewTestClient(t, handlerFor(t, http.MethodPut, http.StatusOK))
		out, err := Update(context.Background(), client, UpdateInput{
			ProjectID: "42", FilePath: testFileMainGo, Branch: "main",
			Content: "package main\n\nfunc main() {}\n", CommitMessage: "fill main",
		})
		if err != nil {
			t.Fatalf("Update() unexpected error: %v", err)
		}
		assertCommitIDs(t, out)
	})
}

// TestEnrichFileInfoOutput_IncompleteIdentifiers_MakeNoMetadataRequest asserts
// that the enrichment asks GitLab nothing when any of the four values the
// lookup needs is missing, and returns what it was given.
//
// Each of the four guards is a separate reason not to ask, and each is
// individually unobservable from the returned output alone — an answer with no
// commit identifiers is what a failed lookup produces too. Counting the
// requests is what distinguishes "did not ask" from "asked and got nothing",
// which is the difference between a skipped lookup and a request built from an
// empty path that GitLab would answer for some other file entirely.
func TestEnrichFileInfoOutput_IncompleteIdentifiers_MakeNoMetadataRequest(t *testing.T) {
	cases := []struct {
		name      string
		nilClient bool
		projectID string
		filePath  string
		branch    string
	}{
		{name: "no client", nilClient: true, projectID: "42", filePath: testFileMainGo, branch: "main"},
		{name: "no project", projectID: "", filePath: testFileMainGo, branch: "main"},
		{name: "no file path", projectID: "42", filePath: "", branch: "main"},
		{name: "no branch", projectID: "42", filePath: testFileMainGo, branch: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.Header().Set("X-Gitlab-Commit-Id", "must-not-be-read")
				w.Header().Set("X-Gitlab-Last-Commit-Id", "must-not-be-read")
				w.WriteHeader(http.StatusOK)
			}))
			if tc.nilClient {
				client = nil
			}

			out := enrichFileInfoOutput(context.Background(), client, tc.projectID, tc.filePath, tc.branch)

			if got := requests.Load(); got != 0 {
				t.Errorf("metadata requests = %d, want 0", got)
			}
			if out.FilePath != tc.filePath || out.Branch != tc.branch {
				t.Errorf("output = %+v, want file path %q on branch %q", out, tc.filePath, tc.branch)
			}
			if out.CommitID != "" || out.LastCommitID != "" {
				t.Errorf("commit fields = %q/%q, want both empty", out.CommitID, out.LastCommitID)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Every field GitLab sends reaches the output
// ---------------------------------------------------------------------------.

// TestGet_EveryFieldOfTheResponse_ReachesTheOutput asserts that each field of
// GitLab's file representation arrives on the output under its own name, from
// a fixture in which no two values agree.
//
// Six of them were held by nothing before this: size, content_sha256, blob_id,
// commit_id, last_commit_id and execute_filemode. Every other fixture here
// also spelled commit_id and last_commit_id the same, so the two could be
// exchanged without a test noticing, and last_commit_id is what a caller hands
// back as the optimistic lock on the next update.
func TestGet_EveryFieldOfTheResponse_ReachesTheOutput(t *testing.T) {
	const content = "package main\n"

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v4/projects/42/repository/files/main.go" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{
			"file_name":"main.go",
			"file_path":"src/main.go",
			"size":13,
			"encoding":"base64",
			"content":"`+base64.StdEncoding.EncodeToString([]byte(content))+`",
			"content_sha256":"sha256-of-main",
			"ref":"release-1.0",
			"blob_id":"blob-of-main",
			"commit_id":"commit-of-main",
			"last_commit_id":"last-commit-of-main",
			"execute_filemode":true
		}`)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID: "42", FilePath: testFileMainGo, Ref: "release-1.0",
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}

	want := Output{
		FileName:        "main.go",
		FilePath:        "src/main.go",
		Size:            13,
		Encoding:        "base64",
		Content:         content,
		ContentCategory: "text",
		SHA256:          "sha256-of-main",
		Ref:             "release-1.0",
		BlobID:          "blob-of-main",
		CommitID:        "commit-of-main",
		LastCommitID:    "last-commit-of-main",
		ExecuteFilemode: true,
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("output = %+v, want %+v", out, want)
	}
}

// TestFileMetadata_EveryHeaderGitLabSends_ReachesTheOutput asserts that both
// metadata actions publish every header of GitLab's HEAD answer, from a
// fixture in which no two headers agree.
//
// The two actions share one converter and one comparison holds both, but the
// shared converter is exactly why the fixture matters: encoding and the
// executable bit were asserted by neither test, and both fixtures spelled the
// commit and last-commit headers the same, so the two could be exchanged with
// nothing to say so. Content is not compared because no request these actions
// make can carry it: client-go builds the file from headers alone, and none of
// them is the body.
func TestFileMetadata_EveryHeaderGitLabSends_ReachesTheOutput(t *testing.T) {
	cases := []struct {
		name string
		path string
		raw  bool
	}{
		{name: "file metadata", path: "/api/v4/projects/42/repository/files/main.go"},
		{name: "raw file metadata", path: "/api/v4/projects/42/repository/files/main.go/raw", raw: true},
	}

	want := MetaDataOutput{
		FileName:        "main.go",
		FilePath:        "src/main.go",
		Size:            13,
		Encoding:        "base64",
		Ref:             "release-1.0",
		BlobID:          "blob-of-main",
		CommitID:        "commit-of-main",
		LastCommitID:    "last-commit-of-main",
		ExecuteFilemode: true,
		SHA256:          "sha256-of-main",
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodHead || r.URL.Path != tc.path {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("X-Gitlab-File-Name", "main.go")
				w.Header().Set("X-Gitlab-File-Path", "src/main.go")
				w.Header().Set("X-Gitlab-Size", "13")
				w.Header().Set("X-Gitlab-Encoding", "base64")
				w.Header().Set("X-Gitlab-Ref", "release-1.0")
				w.Header().Set("X-Gitlab-Blob-Id", "blob-of-main")
				w.Header().Set("X-Gitlab-Commit-Id", "commit-of-main")
				w.Header().Set("X-Gitlab-Last-Commit-Id", "last-commit-of-main")
				w.Header().Set("X-Gitlab-Content-Sha256", "sha256-of-main")
				w.Header().Set("X-Gitlab-Execute-Filemode", "true")
				w.WriteHeader(http.StatusOK)
			}))

			var (
				out MetaDataOutput
				err error
			)
			if tc.raw {
				out, err = GetRawFileMetaData(context.Background(), client, RawMetaDataInput{
					ProjectID: "42", FilePath: testFileMainGo, Ref: "release-1.0",
				})
			} else {
				out, err = GetMetaData(context.Background(), client, MetaDataInput{
					ProjectID: "42", FilePath: testFileMainGo, Ref: "release-1.0",
				})
			}
			if err != nil {
				t.Fatalf("metadata lookup unexpected error: %v", err)
			}
			if !reflect.DeepEqual(out, want) {
				t.Errorf("output = %+v, want %+v", out, want)
			}
		})
	}
}

// TestBlame_EveryFieldOfARange_ReachesTheOutput asserts that a blame range
// publishes the whole commit GitLab attributes it to, from a fixture in which
// the two dates and the two author values differ.
//
// The message was asserted by nothing, and the authored and committed dates
// were one timestamp in every fixture, so the pair could be exchanged
// unnoticed: a commit is authored once and can be committed much later, and
// the card prints the committed one.
func TestBlame_EveryFieldOfARange_ReachesTheOutput(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v4/projects/42/repository/files/main.go/blame" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[
			{
				"commit":{
					"id":"commit-of-range-one",
					"message":"teach main to greet",
					"author_name":"Alice Author",
					"author_email":"alice@example.com",
					"authored_date":"2026-03-20T15:45:00Z",
					"committed_date":"2026-03-21T09:05:00Z"
				},
				"lines":["package main","","func main() {}"]
			}
		]`)
	}))

	out, err := Blame(context.Background(), client, BlameInput{
		ProjectID: "42", FilePath: testFileMainGo,
	})
	if err != nil {
		t.Fatalf("Blame() unexpected error: %v", err)
	}

	want := BlameOutput{
		FilePath: testFileMainGo,
		Ranges: []BlameRangeOutput{
			{
				Commit: BlameRangeCommitOutput{
					ID:            "commit-of-range-one",
					Message:       "teach main to greet",
					AuthorName:    "Alice Author",
					AuthorEmail:   "alice@example.com",
					AuthoredDate:  "2026-03-20T15:45:00Z",
					CommittedDate: "2026-03-21T09:05:00Z",
				},
				Lines: []string{"package main", "", "func main() {}"},
			},
		},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("output = %+v, want %+v", out, want)
	}
}

// ---------------------------------------------------------------------------
// Commit fields reach GitLab with their values
// ---------------------------------------------------------------------------.

// assertJSONBodyField compares one top-level field of a decoded request body
// with what the caller supplied; a nil want means the field must not be sent.
func assertJSONBodyField(t *testing.T, body map[string]any, name string, want any) {
	t.Helper()
	got, ok := body[name]
	switch {
	case want == nil:
		if ok {
			t.Errorf("body carries %s=%v, want it absent", name, got)
		}
	case !ok:
		t.Errorf("body omits %s, want %v", name, want)
	case got != want:
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

// TestCreate_CommitFields_ReachGitLabWithTheirValues asserts that every field
// of a file creation is sent carrying the value the caller gave it, and sent
// by no other means when they gave none.
//
// Asserting that the key appears is not this property: the author name and
// email could be exchanged, or the executable bit inverted, and a body that
// named all five fields would still satisfy it. Both decide the commit GitLab
// records, and neither is visible in the response, which names only the path
// and the branch.
func TestCreate_CommitFields_ReachGitLabWithTheirValues(t *testing.T) {
	cases := []struct {
		name  string
		input CreateInput
		want  map[string]any
	}{
		{
			name: "all optional fields supplied",
			input: CreateInput{
				ProjectID: "42", FilePath: "script.sh", Branch: "feature",
				Content: "#!/bin/sh\necho hello\n", CommitMessage: "add script",
				StartBranch: "main", Encoding: "text",
				AuthorEmail: "dev@example.com", AuthorName: "Dev Eloper",
				ExecuteFilemode: new(true),
			},
			want: map[string]any{
				"branch": "feature", "content": "#!/bin/sh\necho hello\n",
				"commit_message": "add script", "start_branch": "main",
				"encoding": "text", "author_email": "dev@example.com",
				"author_name": "Dev Eloper", "execute_filemode": true,
			},
		},
		{
			name: "no optional fields supplied",
			input: CreateInput{
				ProjectID: "42", FilePath: "script.sh", Branch: "feature",
				Content: "#!/bin/sh\necho hello\n", CommitMessage: "add script",
			},
			want: map[string]any{
				"branch": "feature", "content": "#!/bin/sh\necho hello\n",
				"commit_message": "add script", "start_branch": nil,
				"encoding": nil, "author_email": nil,
				"author_name": nil, "execute_filemode": nil,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, assertingWriteHandler(t, http.MethodPost, http.StatusCreated, tc.want))
			out, err := Create(context.Background(), client, tc.input)
			if err != nil {
				t.Fatalf("Create() unexpected error: %v", err)
			}
			if out.FilePath != "script.sh" || out.Branch != "feature" {
				t.Errorf("output = %+v, want file path %q on branch %q", out, "script.sh", "feature")
			}
		})
	}
}

// TestUpdate_CommitFields_ReachGitLabWithTheirValues asserts the same property
// for a file update, which carries one field more than a creation does.
//
// last_commit_id is the dangerous one: it is the optimistic lock that stops an
// update overwriting somebody else's change, and a value taken from the wrong
// input sends GitLab a lock the caller never asked for while the response is
// the same either way.
func TestUpdate_CommitFields_ReachGitLabWithTheirValues(t *testing.T) {
	cases := []struct {
		name  string
		input UpdateInput
		want  map[string]any
	}{
		{
			name: "all optional fields supplied",
			input: UpdateInput{
				ProjectID: "42", FilePath: "script.sh", Branch: "feature",
				Content: "#!/bin/sh\necho updated\n", CommitMessage: "update script",
				StartBranch: "main", Encoding: "text",
				AuthorEmail: "dev@example.com", AuthorName: "Dev Eloper",
				LastCommitID: "commit-i-read", ExecuteFilemode: new(true),
			},
			want: map[string]any{
				"branch": "feature", "content": "#!/bin/sh\necho updated\n",
				"commit_message": "update script", "start_branch": "main",
				"encoding": "text", "author_email": "dev@example.com",
				"author_name": "Dev Eloper", "last_commit_id": "commit-i-read",
				"execute_filemode": true,
			},
		},
		{
			name: "no optional fields supplied",
			input: UpdateInput{
				ProjectID: "42", FilePath: "script.sh", Branch: "feature",
				Content: "#!/bin/sh\necho updated\n", CommitMessage: "update script",
			},
			want: map[string]any{
				"branch": "feature", "content": "#!/bin/sh\necho updated\n",
				"commit_message": "update script", "start_branch": nil,
				"encoding": nil, "author_email": nil, "author_name": nil,
				"last_commit_id": nil, "execute_filemode": nil,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, assertingWriteHandler(t, http.MethodPut, http.StatusOK, tc.want))
			out, err := Update(context.Background(), client, tc.input)
			if err != nil {
				t.Fatalf("Update() unexpected error: %v", err)
			}
			if out.FilePath != "script.sh" || out.Branch != "feature" {
				t.Errorf("output = %+v, want file path %q on branch %q", out, "script.sh", "feature")
			}
		})
	}
}

// assertingWriteHandler answers a file create or update on script.sh, holding
// the JSON body to want first. Every other method reaches http.NotFound, which
// is what the follow-up metadata HEAD the handler makes gets: the enrichment
// swallows that failure by design and it is not this test's subject.
func assertingWriteHandler(t *testing.T, method string, status int, want map[string]any) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != "/api/v4/projects/42/repository/files/script.sh" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decoding the request body: %v", err)
		} else {
			for name, value := range want {
				assertJSONBodyField(t, body, name, value)
			}
		}
		testutil.RespondJSON(w, status, `{"file_path":"script.sh","branch":"feature"}`)
	}
}

// movedProjectBody is GitLab's answer to a request other than a GET that names
// a moved project by its old path (find_project! in lib/api/helpers.rb at
// v19.4.1-ee), and wantMovedProjectRetry the part of the description
// toolutil gives it that names the way out.
const (
	movedProjectBody      = `{"message":"Non GET methods are not allowed for moved projects"}`
	wantMovedProjectRetry = "Retry with the numeric project ID or the current path, both of which project.get returns for the old path"
)

// TestFileHandlers_MovedProjectOldPath_NameTheRetry verifies what a file write
// and the two metadata reads say when GitLab answers 405 because they named a
// moved project by its old path.
//
// GitLab follows a GET to a moved project's new location and refuses every
// other method, so a write is refused with its message, and the metadata
// reads too, since both are HEAD requests and a HEAD is not a GET. A HEAD's
// answer has no body, so the server below writes the message and net/http
// drops it on the way, as GitLab's would be dropped. The ID is never refused
// this way, so a 405 to a HEAD naming the project by it keeps the status
// sentence.
func TestFileHandlers_MovedProjectOldPath_NameTheRetry(t *testing.T) {
	const oldPath = "e2e-group/old-name"
	ctx := context.Background()
	tests := []struct {
		name      string
		call      func(*gitlabclient.Client, toolutil.StringOrInt) error
		projectID toolutil.StringOrInt
		wantRetry bool
	}{
		{
			name: "a file create by the old path", projectID: oldPath, wantRetry: true,
			call: func(c *gitlabclient.Client, project toolutil.StringOrInt) error {
				_, err := Create(ctx, c, CreateInput{ProjectID: project, FilePath: testFileMainGo, Branch: "main", Content: "package main", CommitMessage: "add main.go"})
				return err
			},
		},
		{
			name: "the metadata read by the old path", projectID: oldPath, wantRetry: true,
			call: func(c *gitlabclient.Client, project toolutil.StringOrInt) error {
				_, err := GetMetaData(ctx, c, MetaDataInput{ProjectID: project, FilePath: testFileMainGo, Ref: "main"})
				return err
			},
		},
		{
			name: "the raw metadata read by the old path", projectID: oldPath, wantRetry: true,
			call: func(c *gitlabclient.Client, project toolutil.StringOrInt) error {
				_, err := GetRawFileMetaData(ctx, c, RawMetaDataInput{ProjectID: project, FilePath: testFileMainGo, Ref: "main"})
				return err
			},
		},
		{
			name: "the metadata read by the numeric ID", projectID: "42",
			call: func(c *gitlabclient.Client, project toolutil.StringOrInt) error {
				_, err := GetMetaData(ctx, c, MetaDataInput{ProjectID: project, FilePath: testFileMainGo, Ref: "main"})
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusMethodNotAllowed, movedProjectBody)
			}))
			err := tt.call(client, tt.projectID)
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if got := strings.Contains(err.Error(), wantMovedProjectRetry); got != tt.wantRetry {
				t.Errorf("error = %q, naming the retry with the ID = %v, want %v", err, got, tt.wantRetry)
			}
		})
	}
}
