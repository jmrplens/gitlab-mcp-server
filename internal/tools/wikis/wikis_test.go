// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// wikis_test.go contains unit tests for GitLab wiki page operations.
// Tests use httptest to mock the GitLab Wikis API.
package wikis

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// pathProjectWikis identifies the path project wikis constant used by this package.
	pathProjectWikis = "/api/v4/projects/42/wikis"
	// pathProjectWikiSlug identifies the path project wiki slug constant used by this package.
	pathProjectWikiSlug = "/api/v4/projects/42/wikis/my-page"
)

// TestWikiSlug_EncodedSubpage_ReachesGitLabEscapedOnce verifies that get,
// update and delete send a subpage slug escaped exactly once, whether the
// caller wrote it plainly ("dir/page") or URL-encoded it ("dir%2Fpage", which
// the schema used to ask for). client-go escapes the segment itself, so an
// encoded slug passed through reached GitLab as "dir%252Fpage" and named no
// page.
func TestWikiSlug_EncodedSubpage_ReachesGitLabEscapedOnce(t *testing.T) {
	const want = "/api/v4/projects/42/wikis/dir%2Fpage"
	actions := []struct {
		name string
		call func(context.Context, *gitlabclient.Client, string) error
	}{
		{"get", func(ctx context.Context, c *gitlabclient.Client, slug string) error {
			_, err := Get(ctx, c, GetInput{ProjectID: "42", Slug: slug})
			return err
		}},
		{"update", func(ctx context.Context, c *gitlabclient.Client, slug string) error {
			_, err := Update(ctx, c, UpdateInput{ProjectID: "42", Slug: slug, Title: "t"})
			return err
		}},
		{"delete", func(ctx context.Context, c *gitlabclient.Client, slug string) error {
			return Delete(ctx, c, DeleteInput{ProjectID: "42", Slug: slug})
		}},
	}
	for _, a := range actions {
		for _, slug := range []string{"dir/page", "dir%2Fpage", "dir%2fpage"} {
			t.Run(a.name+"/"+slug, func(t *testing.T) {
				var got string
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					got = r.URL.EscapedPath()
					if r.Method == http.MethodDelete {
						w.WriteHeader(http.StatusNoContent)
						return
					}
					testutil.RespondJSON(w, http.StatusOK, `{"title":"page","slug":"dir/page","format":"markdown"}`)
				}))
				if err := a.call(t.Context(), client, slug); err != nil {
					t.Fatalf("%s(%q) error: %v", a.name, slug, err)
				}
				if got != want {
					t.Errorf("request path = %q, want %q", got, want)
				}
			})
		}
	}
}

// TestWikiInputs_SlugDescription_AsksForAPlainSlug verifies that no slug
// input tells the caller to URL-encode it: client-go escapes the segment, so
// a model that followed the old wording sent a slug escaped twice.
func TestWikiInputs_SlugDescription_AsksForAPlainSlug(t *testing.T) {
	for _, v := range []any{GetInput{}, UpdateInput{}, DeleteInput{}} {
		typ := reflect.TypeOf(v)
		t.Run(typ.Name(), func(t *testing.T) {
			field, ok := typ.FieldByName("Slug")
			if !ok {
				t.Fatalf("%s has no Slug field", typ.Name())
			}
			if tag := field.Tag.Get("jsonschema"); strings.Contains(tag, "URL-encoded") {
				t.Errorf("%s.Slug description = %q, want a plain slug", typ.Name(), tag)
			}
		})
	}
}

// TestWikiList_Success verifies WikiList when success.
func TestWikiList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectWikis {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"title":"Home","slug":"home","format":"markdown"},
				{"title":"Getting Started","slug":"getting-started","format":"markdown"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42",
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.WikiPages) != 2 {
		t.Fatalf("len(WikiPages) = %d, want 2", len(out.WikiPages))
	}
	if out.WikiPages[0].Title != "Home" {
		t.Errorf("WikiPages[0].Title = %q, want %q", out.WikiPages[0].Title, "Home")
	}
	if out.WikiPages[1].Slug != "getting-started" {
		t.Errorf("WikiPages[1].Slug = %q, want %q", out.WikiPages[1].Slug, "getting-started")
	}
}

// TestWikiList_WithContent verifies WikiList when with content.
func TestWikiList_WithContent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectWikis {
			q := r.URL.Query()
			if q.Get("with_content") != "true" {
				t.Errorf("expected with_content=true, got %q", q.Get("with_content"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[
				{"title":"Home","slug":"home","format":"markdown","content":"# Welcome","encoding":"UTF-8"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID:   "42",
		WithContent: true,
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.WikiPages) != 1 {
		t.Fatalf("len(WikiPages) = %d, want 1", len(out.WikiPages))
	}
	if out.WikiPages[0].Content != "# Welcome" {
		t.Errorf("WikiPages[0].Content = %q, want %q", out.WikiPages[0].Content, "# Welcome")
	}
}

// TestWikiList_EmptyProjectID verifies WikiList when empty project ID.
func TestWikiList_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestWikiListServer_Error verifies WikiListServer when error.
func TestWikiListServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Internal Server Error"}`)
	}))

	_, err := List(context.Background(), client, ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("List() expected error, got nil")
	}
}

// TestWikiList_CancelledContext verifies WikiList when cancelled context.
func TestWikiList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("List() expected error for canceled context, got nil")
	}
}

// TestFormatWikiNotFound verifies not-found result formatting for wiki pages.
func TestFormatWikiNotFound(t *testing.T) {
	result := formatWikiNotFound(wikiNotFoundOutput{Identifier: "home in project 42"})
	if result == nil || !result.IsError {
		t.Fatalf("formatWikiNotFound() = %+v, want error result", result)
	}
}

// Get.

// TestWikiGet_Success verifies WikiGet when success.
func TestWikiGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectWikiSlug {
			testutil.RespondJSON(w, http.StatusOK, `{
				"title":"My Page",
				"slug":"my-page",
				"format":"markdown",
				"content":"# Hello World",
				"encoding":"UTF-8"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID: "42",
		Slug:      "my-page",
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Title != "My Page" {
		t.Errorf("Title = %q, want %q", out.Title, "My Page")
	}
	if out.Content != "# Hello World" {
		t.Errorf("Content = %q, want %q", out.Content, "# Hello World")
	}
}

// TestWikiGet_WithRenderHTML verifies WikiGet when with render HTML.
func TestWikiGet_WithRenderHTML(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProjectWikiSlug {
			q := r.URL.Query()
			if q.Get("render_html") != "true" {
				t.Errorf("expected render_html=true, got %q", q.Get("render_html"))
			}
			testutil.RespondJSON(w, http.StatusOK, `{
				"title":"My Page",
				"slug":"my-page",
				"format":"markdown",
				"content":"<h1>Hello World</h1>"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID:  "42",
		Slug:       "my-page",
		RenderHTML: true,
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Content != "<h1>Hello World</h1>" {
		t.Errorf("Content = %q, want rendered HTML", out.Content)
	}
}

// TestWikiGet_EmptyProjectID verifies WikiGet when empty project ID.
func TestWikiGet_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Get(context.Background(), client, GetInput{Slug: "my-page"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestWikiGet_EmptySlug verifies WikiGet when empty slug.
func TestWikiGet_EmptySlug(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Get(context.Background(), client, GetInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("Get() expected error for empty slug, got nil")
	}
}

// TestWikiGet_NotFound verifies WikiGet when not found.
func TestWikiGet_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Wiki Page Not Found"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{
		ProjectID: "42",
		Slug:      "nonexistent",
	})
	if err == nil {
		t.Fatal("Get() expected error for not found page, got nil")
	}
}

// TestWikiGet_CancelledContext verifies WikiGet when cancelled context.
func TestWikiGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := Get(ctx, client, GetInput{ProjectID: "42", Slug: "my-page"})
	if err == nil {
		t.Fatal("Get() expected error for canceled context, got nil")
	}
}

// Create.

// TestWikiCreate_Success verifies WikiCreate when success.
func TestWikiCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProjectWikis {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"title":"New Page",
				"slug":"new-page",
				"format":"markdown",
				"content":"Hello world"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		Title:     "New Page",
		Content:   "Hello world",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.Title != "New Page" {
		t.Errorf("Title = %q, want %q", out.Title, "New Page")
	}
	if out.Slug != "new-page" {
		t.Errorf("Slug = %q, want %q", out.Slug, "new-page")
	}
}

// TestWikiCreate_WithFormat verifies WikiCreate when with format.
func TestWikiCreate_WithFormat(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProjectWikis {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"title":"AsciiDoc Page",
				"slug":"asciidoc-page",
				"format":"asciidoc",
				"content":"= Title"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		Title:     "AsciiDoc Page",
		Content:   "= Title",
		Format:    "asciidoc",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.Format != "asciidoc" {
		t.Errorf("Format = %q, want %q", out.Format, "asciidoc")
	}
}

// TestWikiCreate_EmptyProjectID verifies WikiCreate when empty project ID.
func TestWikiCreate_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		Title:   "New Page",
		Content: "Hello world",
	})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestWikiCreate_EmptyTitle verifies WikiCreate when empty title.
func TestWikiCreate_EmptyTitle(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		Content:   "Hello world",
	})
	if err == nil {
		t.Fatal("Create() expected error for empty title, got nil")
	}
}

// TestWikiCreate_EmptyContent verifies WikiCreate when empty content.
func TestWikiCreate_EmptyContent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		Title:     "New Page",
	})
	if err == nil {
		t.Fatal("Create() expected error for empty content, got nil")
	}
}

// TestWikiCreate_CancelledContext verifies WikiCreate when cancelled context.
func TestWikiCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := Create(ctx, client, CreateInput{
		ProjectID: "42",
		Title:     "New Page",
		Content:   "Hello world",
	})
	if err == nil {
		t.Fatal("Create() expected error for canceled context, got nil")
	}
}

// Update.

// TestWikiUpdate_Success verifies WikiUpdate when success.
func TestWikiUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathProjectWikiSlug {
			testutil.RespondJSON(w, http.StatusOK, `{
				"title":"Updated Page",
				"slug":"my-page",
				"format":"markdown",
				"content":"Updated content"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42",
		Slug:      "my-page",
		Title:     "Updated Page",
		Content:   new("Updated content"),
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.Title != "Updated Page" {
		t.Errorf("Title = %q, want %q", out.Title, "Updated Page")
	}
}

// TestWikiUpdate_EmptyProjectID verifies WikiUpdate when empty project ID.
func TestWikiUpdate_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Update(context.Background(), client, UpdateInput{
		Slug:    "my-page",
		Content: new("Updated content"),
	})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestWikiUpdate_EmptySlug verifies WikiUpdate when empty slug.
func TestWikiUpdate_EmptySlug(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: "42",
		Content:   new("Updated content"),
	})
	if err == nil {
		t.Fatal("Update() expected error for empty slug, got nil")
	}
}

// TestWikiUpdate_CancelledContext verifies WikiUpdate when cancelled context.
func TestWikiUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := Update(ctx, client, UpdateInput{
		ProjectID: "42",
		Slug:      "my-page",
		Content:   new("Updated content"),
	})
	if err == nil {
		t.Fatal("Update() expected error for canceled context, got nil")
	}
}

// Delete.

// TestWikiDelete_Success verifies WikiDelete when success.
func TestWikiDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathProjectWikiSlug {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		ProjectID: "42",
		Slug:      "my-page",
	})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestWikiDelete_EmptyProjectID verifies WikiDelete when empty project ID.
func TestWikiDelete_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{Slug: "my-page"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestWikiDelete_EmptySlug verifies WikiDelete when empty slug.
func TestWikiDelete_EmptySlug(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("Delete() expected error for empty slug, got nil")
	}
}

// TestWikiDelete_NotFound verifies WikiDelete when not found.
func TestWikiDelete_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Wiki Page Not Found"}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		ProjectID: "42",
		Slug:      "nonexistent",
	})
	if err == nil {
		t.Fatal("Delete() expected error for not found page, got nil")
	}
}

// TestWikiDelete_CancelledContext verifies WikiDelete when cancelled context.
func TestWikiDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	ctx := testutil.CancelledCtx(t)

	err := Delete(ctx, client, DeleteInput{ProjectID: "42", Slug: "my-page"})
	if err == nil {
		t.Fatal("Delete() expected error for canceled context, got nil")
	}
}

// Upload Attachment Tests.

// pathProjectWikiAttachments identifies the path project wiki attachments constant used by this package.
const pathProjectWikiAttachments = "/api/v4/projects/42/wikis/attachments"

// TestUploadAttachment_Base64Success verifies UploadAttachment when base 64 success.
func TestUploadAttachment_Base64Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProjectWikiAttachments {
			testutil.RespondJSON(w, http.StatusOK, `{
				"file_name":"diagram.png",
				"file_path":"uploads/abc123/diagram.png",
				"branch":"main",
				"link":{"url":"/uploads/abc123/diagram.png","markdown":"![diagram](uploads/abc123/diagram.png)"}
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := UploadAttachment(context.Background(), client, UploadAttachmentInput{
		ProjectID:     "42",
		Filename:      "diagram.png",
		ContentBase64: "aGVsbG8=", // "hello"
		Branch:        "main",
	})
	if err != nil {
		t.Fatalf("UploadAttachment() unexpected error: %v", err)
	}
	if out.FileName != "diagram.png" {
		t.Errorf("FileName = %q, want %q", out.FileName, "diagram.png")
	}
	if out.FilePath != "uploads/abc123/diagram.png" {
		t.Errorf("FilePath = %q, want %q", out.FilePath, "uploads/abc123/diagram.png")
	}
	if out.Branch != "main" {
		t.Errorf("Branch = %q, want %q", out.Branch, "main")
	}
	if out.URL != "/uploads/abc123/diagram.png" {
		t.Errorf("URL = %q, want %q", out.URL, "/uploads/abc123/diagram.png")
	}
	if out.Markdown != "![diagram](uploads/abc123/diagram.png)" {
		t.Errorf("Markdown = %q, want %q", out.Markdown, "![diagram](uploads/abc123/diagram.png)")
	}
}

// TestUploadAttachment_MissingProjectID verifies UploadAttachment when missing project ID.
func TestUploadAttachment_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := UploadAttachment(context.Background(), client, UploadAttachmentInput{
		Filename:      "file.png",
		ContentBase64: "aGVsbG8=",
	})
	if err == nil {
		t.Fatal("UploadAttachment() expected error for missing project_id, got nil")
	}
}

// TestUploadAttachment_MissingFilename verifies UploadAttachment when missing filename.
func TestUploadAttachment_MissingFilename(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := UploadAttachment(context.Background(), client, UploadAttachmentInput{
		ProjectID:     "42",
		ContentBase64: "aGVsbG8=",
	})
	if err == nil {
		t.Fatal("UploadAttachment() expected error for missing filename, got nil")
	}
}

// TestUploadAttachment_BothContentAndFilePath verifies UploadAttachment when both content and file path.
func TestUploadAttachment_BothContentAndFilePath(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := UploadAttachment(context.Background(), client, UploadAttachmentInput{
		ProjectID:     "42",
		Filename:      "file.png",
		ContentBase64: "aGVsbG8=",
		FilePath:      "/tmp/file.png",
	})
	if err == nil {
		t.Fatal("UploadAttachment() expected error when both content and file_path provided, got nil")
	}
}

// TestUploadAttachment_NeitherContentNorFilePath verifies UploadAttachment when neither content nor file path.
func TestUploadAttachment_NeitherContentNorFilePath(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := UploadAttachment(context.Background(), client, UploadAttachmentInput{
		ProjectID: "42",
		Filename:  "file.png",
	})
	if err == nil {
		t.Fatal("UploadAttachment() expected error when neither content nor file_path provided, got nil")
	}
}

// TestUploadAttachment_InvalidBase64 verifies UploadAttachment when invalid base 64.
func TestUploadAttachment_InvalidBase64(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := UploadAttachment(context.Background(), client, UploadAttachmentInput{
		ProjectID:     "42",
		Filename:      "file.png",
		ContentBase64: "!!!invalid-base64!!!",
	})
	if err == nil {
		t.Fatal("UploadAttachment() expected error for invalid base64, got nil")
	}
}

// TestUploadAttachment_APIError verifies UploadAttachment when API error.
func TestUploadAttachment_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	_, err := UploadAttachment(context.Background(), client, UploadAttachmentInput{
		ProjectID:     "42",
		Filename:      "file.png",
		ContentBase64: "aGVsbG8=",
	})
	if err == nil {
		t.Fatal("UploadAttachment() expected error for API error, got nil")
	}
}

// The guidance sections the three wiki formatters close with.
const (
	wikiCardHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'wiki.update' to edit this wiki page\n" +
		"- Use action 'wiki.delete' to remove this wiki page\n"

	wikiListHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'wiki.get' to read one wiki page\n" +
		"- Use action 'wiki.create' to add a new wiki page\n"

	wikiAttachmentHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'wiki.get' to view the wiki page where this attachment is used\n" +
		"- Use action 'wiki.list' to see all wiki pages\n"
)

// TestFormatAttachmentMarkdownString pins the whole card of an uploaded
// attachment, the snippet GitLab built for it included: it is meant to be
// copied into a page verbatim, so it is a code span rather than a live image.
//
// The URL GitLab returns for a wiki attachment is a path relative to the
// wiki, with no host, and it is written as a code span rather than as a
// link on purpose: only an http or https address is linked, and a link to a
// bare path pointed a client nowhere in the first place.
func TestFormatAttachmentMarkdownString(t *testing.T) {
	got := FormatAttachmentMarkdownString(AttachmentOutput{
		FileName: "diagram.png",
		FilePath: "uploads/abc/diagram.png",
		Branch:   "main",
		URL:      "/uploads/abc/diagram.png",
		Markdown: "![diagram](uploads/abc/diagram.png)",
	})

	want := "## Wiki Attachment Uploaded\n\n" +
		"- **File Name**: diagram.png\n" +
		"- **File Path**: uploads/abc/diagram.png\n" +
		"- **Branch**: main\n" +
		"- **URL**: `/uploads/abc/diagram.png`\n" +
		"- **Markdown**: `![diagram](uploads/abc/diagram.png)`\n" +
		wikiAttachmentHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

const (
	// errExpected identifies the err expected constant used by this package.
	errExpected = "expected error"
	// fmtUnexpectedErr identifies the fmt unexpected err constant used by this package.
	fmtUnexpectedErr = "unexpected error: %v"
	// testFileName identifies the test file name constant used by this package.
	testFileName = "test.txt"
	// errExpectedNonNil identifies the err expected non nil constant used by this package.
	errExpectedNonNil = "expected non-nil"
)

// ---------------------------------------------------------------------------
// Get with Version parameter
// ---------------------------------------------------------------------------.

// TestGet_WithVersion verifies Get when with version.
func TestGet_WithVersion(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("version") != "abc123" {
			t.Errorf("expected version=abc123, got %q", r.URL.Query().Get("version"))
		}
		testutil.RespondJSON(w, http.StatusOK, `{"title":"Old","slug":"old","format":"markdown","content":"v1"}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", Slug: "old", Version: "abc123"})
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
	if out.Content != "v1" {
		t.Errorf("Content = %q, want %q", out.Content, "v1")
	}
}

// ---------------------------------------------------------------------------
// Update with Format parameter
// ---------------------------------------------------------------------------.

// TestUpdate_WithFormat verifies Update when with format.
func TestUpdate_WithFormat(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"title":"P","slug":"p","format":"rdoc","content":"x"}`)
	}))

	out, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", Slug: "p", Format: "rdoc"})
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
	if out.Format != "rdoc" {
		t.Errorf("Format = %q, want rdoc", out.Format)
	}
}

// TestUpdate_ServerError verifies Update when server error.
func TestUpdate_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", Slug: "p", Title: "t"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestCreate_ServerError verifies Create when server error.
func TestCreate_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Title: "t", Content: "c"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestGet_ServerError verifies Get when server error.
func TestGet_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", Slug: "s"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// ---------------------------------------------------------------------------
// UploadAttachment with file path
// ---------------------------------------------------------------------------.

// TestUploadAttachment_FilePath verifies UploadAttachment when file path.
func TestUploadAttachment_FilePath(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, testFileName)
	if err := os.WriteFile(tmpFile, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"file_name":"test.txt","file_path":"uploads/x/test.txt","branch":"main","link":{"url":"/uploads/x/test.txt","markdown":"![test](uploads/x/test.txt)"}}`)
	}))

	out, err := UploadAttachment(context.Background(), client, UploadAttachmentInput{
		ProjectID: "42",
		Filename:  testFileName,
		FilePath:  tmpFile,
	})
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
	if out.FileName != testFileName {
		t.Errorf("FileName = %q", out.FileName)
	}
}

// TestUploadAttachment_NoBranch verifies UploadAttachment when no branch.
func TestUploadAttachment_NoBranch(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"file_name":"f.png","file_path":"uploads/x/f.png","branch":"","link":{"url":"/u","markdown":"![f](u)"}}`)
	}))

	_, err := UploadAttachment(context.Background(), client, UploadAttachmentInput{
		ProjectID:     "42",
		Filename:      "f.png",
		ContentBase64: "aGVsbG8=",
	})
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
}

// ---------------------------------------------------------------------------
// Formatter tests
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdownString_WithEncodingAndContent pins the whole card of
// a Markdown page: the body is quoted under its label, so a heading a page
// author typed stays text instead of becoming a heading of the response.
func TestFormatOutputMarkdownString_WithEncodingAndContent(t *testing.T) {
	got := FormatOutputMarkdownString(Output{
		Title: "Test", Slug: "test", Format: "markdown",
		Content: "# Hello\n\nSecond paragraph.", Encoding: "UTF-8",
	})

	want := "## Wiki: Test\n\n" +
		"- **Slug**: test\n" +
		"- **Format**: markdown\n" +
		"- **Encoding**: UTF-8\n" +
		"- **Content**:\n" +
		"  > # Hello\n" +
		"  >\n" +
		"  > Second paragraph.\n" +
		wikiCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatOutputMarkdownString_NonMarkdownFormat pins that a page in a
// format other than Markdown is fenced with that format rather than quoted,
// since quoting it would render it as the Markdown it is not.
func TestFormatOutputMarkdownString_NonMarkdownFormat(t *testing.T) {
	got := FormatOutputMarkdownString(Output{
		Title: "Setup", Slug: "setup", Format: "rdoc", Content: "= Setup",
	})

	want := "## Wiki: Setup\n\n" +
		"- **Slug**: setup\n" +
		"- **Format**: rdoc\n" +
		"\n### Content\n\n" +
		"```rdoc\n= Setup\n```\n" +
		wikiCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatOutputMarkdownString_Minimal pins the card of a page read without
// its content: neither the encoding nor the body is written as a label with
// nothing after it.
func TestFormatOutputMarkdownString_Minimal(t *testing.T) {
	got := FormatOutputMarkdownString(Output{Title: "T", Slug: "t", Format: "markdown"})

	want := "## Wiki: T\n\n" +
		"- **Slug**: t\n" +
		"- **Format**: markdown\n" +
		wikiCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatOutputMarkdownString_BlankTitle pins the heading of a page GitLab
// sent no title for: the card is headed with the bare word, never with
// "Wiki: " and nothing after the colon. Nothing drove that branch before, so
// the heading a titleless page gets was decided and never read back.
func TestFormatOutputMarkdownString_BlankTitle(t *testing.T) {
	got := FormatOutputMarkdownString(Output{Title: "   ", Slug: "orphan", Format: "markdown"})

	want := "## Wiki\n\n" +
		"- **Slug**: orphan\n" +
		"- **Format**: markdown\n" +
		wikiCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatOutputMarkdownString_EmptyFormatIsQuotedAsMarkdown pins that a
// page carrying content but no format is quoted like a Markdown page rather
// than fenced with an empty info string, which is what a fence built from an
// unset format would open with.
func TestFormatOutputMarkdownString_EmptyFormatIsQuotedAsMarkdown(t *testing.T) {
	got := FormatOutputMarkdownString(Output{Title: "T", Slug: "t", Content: "# Body\n\nSecond paragraph."})

	want := "## Wiki: T\n\n" +
		"- **Slug**: t\n" +
		"- **Content**:\n" +
		"  > # Body\n" +
		"  >\n" +
		"  > Second paragraph.\n" +
		wikiCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatOutputMarkdown_NonNil verifies FormatOutputMarkdown when non nil.
func TestFormatOutputMarkdown_NonNil(t *testing.T) {
	r := FormatOutputMarkdown(Output{Title: "T"})
	if r == nil {
		t.Error(errExpectedNonNil)
	}
}

// TestFormatListMarkdownString_WithPages pins the whole wiki listing, heading
// included: the list used to open straight into a table header with no
// heading above it at all.
func TestFormatListMarkdownString_WithPages(t *testing.T) {
	got := FormatListMarkdownString(ListOutput{WikiPages: []Output{
		{Title: "Home", Slug: "home", Format: "markdown"},
		{Title: "FAQ", Slug: "faq", Format: "rdoc"},
	}})

	want := "## Wiki Pages (2)\n\n" +
		"| Title | Slug | Format |\n" +
		"| --- | --- | --- |\n" +
		"| Home | home | markdown |\n" +
		"| FAQ | faq | rdoc |\n" +
		wikiListHints

	if got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdownString_Empty pins the whole response of a project with
// no wiki pages.
func TestFormatListMarkdownString_Empty(t *testing.T) {
	got := FormatListMarkdownString(ListOutput{})

	want := "No wiki pages found.\n"

	if got != want {
		t.Errorf("empty list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_NonNil verifies FormatListMarkdown when non nil.
func TestFormatListMarkdown_NonNil(t *testing.T) {
	r := FormatListMarkdown(ListOutput{})
	if r == nil {
		t.Error(errExpectedNonNil)
	}
}

// TestFormatAttachmentMarkdownString_NoBranch pins that an upload GitLab
// answered with no branch writes no branch row at all.
func TestFormatAttachmentMarkdownString_NoBranch(t *testing.T) {
	got := FormatAttachmentMarkdownString(AttachmentOutput{FileName: "f", FilePath: "p", URL: "/uploads/u", Markdown: "m"})

	want := "## Wiki Attachment Uploaded\n\n" +
		"- **File Name**: f\n" +
		"- **File Path**: p\n" +
		"- **URL**: `/uploads/u`\n" +
		"- **Markdown**: `m`\n" +
		wikiAttachmentHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatAttachmentMarkdown_NonNil verifies FormatAttachmentMarkdown when non nil.
func TestFormatAttachmentMarkdown_NonNil(t *testing.T) {
	r := FormatAttachmentMarkdown(AttachmentOutput{FileName: "f"})
	if r == nil {
		t.Error(errExpectedNonNil)
	}
}

// ---------------------------------------------------------------------------
// ActionSpecs route coverage
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata verifies canonical metadata for wiki actions.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)
	byTool := wikiSpecsByTool(t, specs)

	if len(specs) != 11 {
		t.Fatalf("len(ActionSpecs) = %d, want 11", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "wikis" {
			t.Fatalf("OwnerPackage for %s = %q, want wikis", spec.Name, spec.OwnerPackage)
		}
	}
}

// TestActionSpecs_CallAllRoutes validates wiki routes across multiple scenarios.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/wiki_pages/7/notes"):
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"body":"n"}]`)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/wiki_pages/"):
			w.WriteHeader(http.StatusNoContent)
		case strings.Contains(r.URL.Path, "/wiki_pages/"):
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"body":"n"}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/wikis"):
			testutil.RespondJSON(w, http.StatusOK, `[{"title":"Home","slug":"home","format":"markdown"}]`)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/wikis/"):
			testutil.RespondJSON(w, http.StatusOK, `{"title":"Home","slug":"home","format":"markdown","content":"x"}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/attachments"):
			testutil.RespondJSON(w, http.StatusOK, `{"file_name":"f","file_path":"p","branch":"main","link":{"url":"u","markdown":"m"}}`)
		case r.Method == http.MethodPost:
			testutil.RespondJSON(w, http.StatusCreated, `{"title":"New","slug":"new","format":"markdown","content":"c"}`)
		case r.Method == http.MethodPut:
			testutil.RespondJSON(w, http.StatusOK, `{"title":"Up","slug":"up","format":"markdown","content":"u"}`)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	byTool := wikiSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_wiki_list", map[string]any{"project_id": "42"}},
		{"gitlab_wiki_get", map[string]any{"project_id": "42", "slug": "home"}},
		{"gitlab_wiki_create", map[string]any{"project_id": "42", "title": "New", "content": "c"}},
		{"gitlab_wiki_update", map[string]any{"project_id": "42", "slug": "home", "title": "Up"}},
		{"gitlab_wiki_delete", map[string]any{"project_id": "42", "slug": "home"}},
		{"gitlab_wiki_upload_attachment", map[string]any{"project_id": "42", "filename": "f.png", "content_base64": "aGVsbG8="}},
		{"gitlab_wiki_note_list", map[string]any{"project_id": "42", "wiki_page_meta_id": 7}},
		{"gitlab_wiki_note_get", map[string]any{"project_id": "42", "wiki_page_meta_id": 7, "note_id": 1}},
		{"gitlab_wiki_note_create", map[string]any{"project_id": "42", "wiki_page_meta_id": 7, "body": "n"}},
		{"gitlab_wiki_note_update", map[string]any{"project_id": "42", "wiki_page_meta_id": 7, "note_id": 1, "body": "n"}},
		{"gitlab_wiki_note_delete", map[string]any{"project_id": "42", "wiki_page_meta_id": 7, "note_id": 1}},
	}

	for _, tc := range tools {
		t.Run(tc.name, func(t *testing.T) {
			result, err := byTool[tc.name].Route.Handler(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tc.name, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tc.name)
			}
		})
	}
}

// TestActionSpecs_WikiGetRoute verifies the canonical wiki get route output.
func TestActionSpecs_WikiGetRoute(t *testing.T) {
	const respJSON = `{"title":"Home","slug":"Home","format":"markdown","content":"hello","encoding":"UTF-8"}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v4/projects/42/wikis/Home") {
			testutil.RespondJSON(w, http.StatusOK, respJSON)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := wikiSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_wiki_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "slug": "Home"})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(Output)
	if !ok {
		t.Fatalf("result type = %T, want Output", result)
	}
	if out.Slug != "Home" || out.Title != "Home" {
		t.Fatalf("wiki output = %#v, want title and slug Home", out)
	}
}

// TestWikis_UnreadableCapturedMetaID verifies that every project wiki handler
// returns an error rather than a half-filled page when GitLab sends
// wiki_page_meta_id as something that is not a number. The SDK ignores the key
// its own Wiki does not model, so the read of the captured response is the only
// thing that can notice.
func TestWikis_UnreadableCapturedMetaID(t *testing.T) {
	// A list answers with an array and the rest with an object, so each case
	// drives a client of its own rather than one shared handler.
	poisoned := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			client := poisoned(`[{"slug":"home","title":"Home","wiki_page_meta_id":"not-a-number"}]`)
			_, err := List(context.Background(), client, ListInput{ProjectID: "42"})
			return err
		}},
		{Name: "get", Call: func() error {
			client := poisoned(`{"slug":"home","title":"Home","wiki_page_meta_id":"not-a-number"}`)
			_, err := Get(context.Background(), client, GetInput{ProjectID: "42", Slug: "home"})
			return err
		}},
		{Name: "create", Call: func() error {
			client := poisoned(`{"slug":"home","title":"Home","wiki_page_meta_id":"not-a-number"}`)
			_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", Title: "Home", Content: "hello"})
			return err
		}},
		{Name: "update", Call: func() error {
			client := poisoned(`{"slug":"home","title":"Home","wiki_page_meta_id":"not-a-number"}`)
			_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", Slug: "home", Content: new("hello again")})
			return err
		}},
	})
}

// ---------------------------------------------------------------------------
// What the request carries
// ---------------------------------------------------------------------------.

// assertWikiBody holds the JSON body a create or update request carried to the
// keys the caller was expected to send: a want of nil means the key must be
// absent, since GitLab applies a wiki write key by key and an empty string is
// a value rather than "leave this alone". It runs on the httptest server's
// goroutine, so it reports with t.Errorf and never aborts.
func assertWikiBody(t *testing.T, r *http.Request, want map[string]any) {
	t.Helper()
	var got map[string]any
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Errorf("decode request body: %v", err)
		return
	}
	for key, wantValue := range want {
		gotValue, present := got[key]
		if wantValue == nil {
			if present {
				t.Errorf("request carried %s = %#v, want no %s key at all", key, gotValue, key)
			}
			continue
		}
		if gotValue != wantValue {
			t.Errorf("request %s = %#v, want %#v", key, gotValue, wantValue)
		}
	}
}

// TestWikiCreate_Format_SentOnlyWhenTheCallerChoseOne asserts what the create
// request carries rather than what the fixture answers: the format a caller
// named reaches GitLab, and a caller who named none sends no format key, so
// GitLab applies its own default instead of being told the empty string.
// Reading the format back off the response proves neither, because the mock is
// what wrote it.
func TestWikiCreate_Format_SentOnlyWhenTheCallerChoseOne(t *testing.T) {
	cases := []struct {
		name   string
		format string
		want   map[string]any
	}{
		{
			name:   "caller chose asciidoc",
			format: "asciidoc",
			want:   map[string]any{"title": "New Page", "content": "Hello world", "format": "asciidoc"},
		},
		{
			name:   "caller chose no format",
			format: "",
			want:   map[string]any{"title": "New Page", "content": "Hello world", "format": nil},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != pathProjectWikis {
					http.NotFound(w, r)
					return
				}
				assertWikiBody(t, r, tc.want)
				testutil.RespondJSON(w, http.StatusCreated,
					`{"title":"New Page","slug":"new-page","format":"markdown"}`)
			}))

			if _, err := Create(context.Background(), client, CreateInput{
				ProjectID: "42", Title: "New Page", Content: "Hello world", Format: tc.format,
			}); err != nil {
				t.Fatalf("Create() unexpected error: %v", err)
			}
		})
	}
}

// TestWikiWrites_FrontMatter_IsSentAsTheObjectGiven verifies the front matter
// a create or an update names reaches GitLab whole, an empty one included,
// which is what removes it from the page, and that a call naming none sends no
// key for it.
func TestWikiWrites_FrontMatter_IsSentAsTheObjectGiven(t *testing.T) {
	type write func(*testing.T, *gitlabclient.Client, map[string]any) error
	create := func(t *testing.T, client *gitlabclient.Client, fm map[string]any) error {
		t.Helper()
		_, err := Create(t.Context(), client, CreateInput{ProjectID: "42", Title: "Home", Content: "Hi", FrontMatter: fm})
		return err
	}
	update := func(t *testing.T, client *gitlabclient.Client, fm map[string]any) error {
		t.Helper()
		_, err := Update(t.Context(), client, UpdateInput{ProjectID: "42", Slug: "home", FrontMatter: fm})
		return err
	}
	for _, tc := range []struct {
		name        string
		call        write
		frontMatter map[string]any
		want        string
		sent        bool
	}{
		{"create", create, map[string]any{"title": "Shown"}, `{"title":"Shown"}`, true},
		{"create without", create, nil, "", false},
		{"update", update, map[string]any{"title": "Shown", "tags": []string{"ops"}}, `{"tags":["ops"],"title":"Shown"}`, true},
		{"update removing it", update, map[string]any{}, `{}`, true},
		{"update without", update, nil, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordWrites(t, `{}`, `{"title":"Home","slug":"home","format":"markdown"}`)
			if err := tc.call(t, client, tc.frontMatter); err != nil {
				t.Fatalf("write error: %v", err)
			}
			if got, sent := recorder.Member("front_matter"); got != tc.want || sent != tc.sent {
				t.Errorf("front_matter = %s (sent %v), want %s (sent %v)", got, sent, tc.want, tc.sent)
			}
		})
	}
}

// TestWikiUpdate_OptionalFields_SentOnlyWhenTheCallerChangedThem asserts that
// each of the three optional update fields reaches GitLab when the caller set
// it and stays out of the request when the caller did not. A PUT is applied
// key by key, so a title sent as the empty string renames the page to nothing;
// each case therefore names one field and pins the other two absent, and the
// last case gives all three distinct values so no two can be confused.
func TestWikiUpdate_OptionalFields_SentOnlyWhenTheCallerChangedThem(t *testing.T) {
	cases := []struct {
		name  string
		input UpdateInput
		want  map[string]any
	}{
		{
			name:  "title only",
			input: UpdateInput{ProjectID: "42", Slug: "my-page", Title: "Renamed"},
			want:  map[string]any{"title": "Renamed", "content": nil, "format": nil},
		},
		{
			name:  "content only",
			input: UpdateInput{ProjectID: "42", Slug: "my-page", Content: new("Fresh body")},
			want:  map[string]any{"title": nil, "content": "Fresh body", "format": nil},
		},
		{
			// An empty content is the caller emptying the page, which GitLab
			// stores (measured on 19.5.0-ee, issue 1306).
			name:  "content emptied",
			input: UpdateInput{ProjectID: "42", Slug: "my-page", Content: new("")},
			want:  map[string]any{"title": nil, "content": "", "format": nil},
		},
		{
			name:  "format only",
			input: UpdateInput{ProjectID: "42", Slug: "my-page", Format: "org"},
			want:  map[string]any{"title": nil, "content": nil, "format": "org"},
		},
		{
			name:  "all three, each a distinct value",
			input: UpdateInput{ProjectID: "42", Slug: "my-page", Title: "Renamed", Content: new("Fresh body"), Format: "rdoc"},
			want:  map[string]any{"title": "Renamed", "content": "Fresh body", "format": "rdoc"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut || r.URL.Path != pathProjectWikiSlug {
					http.NotFound(w, r)
					return
				}
				assertWikiBody(t, r, tc.want)
				testutil.RespondJSON(w, http.StatusOK,
					`{"title":"Renamed","slug":"my-page","format":"markdown"}`)
			}))

			if _, err := Update(context.Background(), client, tc.input); err != nil {
				t.Fatalf("Update() unexpected error: %v", err)
			}
		})
	}
}

// TestUploadAttachment_Branch_SentOnlyWhenTheCallerNamedOne asserts that the
// branch reaches GitLab as a multipart field when the caller named one and
// that no branch field is sent otherwise, so GitLab commits the attachment to
// the wiki's default branch rather than to one called the empty string.
func TestUploadAttachment_Branch_SentOnlyWhenTheCallerNamedOne(t *testing.T) {
	cases := []struct {
		name       string
		branch     string
		wantBranch []string
	}{
		{name: "caller named a branch", branch: "release-1", wantBranch: []string{"release-1"}},
		{name: "caller named no branch", branch: "", wantBranch: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != pathProjectWikiAttachments {
					http.NotFound(w, r)
					return
				}
				form, err := testutil.ReadMultipartForm(r, 1<<20)
				if err != nil {
					t.Errorf("read multipart form: %v", err)
					http.Error(w, "bad form", http.StatusBadRequest)
					return
				}
				if got := form.Value["branch"]; !slices.Equal(got, tc.wantBranch) {
					t.Errorf("multipart branch = %#v, want %#v", got, tc.wantBranch)
				}
				testutil.RespondJSON(w, http.StatusOK,
					`{"file_name":"diagram.png","file_path":"uploads/abc/diagram.png","branch":"release-1","link":{"url":"/u","markdown":"m"}}`)
			}))

			if _, err := UploadAttachment(context.Background(), client, UploadAttachmentInput{
				ProjectID: "42", Filename: "diagram.png", ContentBase64: "aGVsbG8=", Branch: tc.branch,
			}); err != nil {
				t.Fatalf("UploadAttachment() unexpected error: %v", err)
			}
		})
	}
}

// TestWikis_CapturedFieldsReachTheOutput asserts that the two fields client-go
// does not model, the page's metadata id and its front matter, are read off
// the captured response and published, for every handler that returns a page
// (ADR-0021). Nothing else held them: the poisoned-body test asserts a decode
// failure, so assigning a zero and a nil in their place left the suite green.
// The list case gives each page its own pair so the per-index pairing is
// pinned too, which a converter reading the wrong neighbor would break.
func TestWikis_CapturedFieldsReachTheOutput(t *testing.T) {
	const homePage = `{"title":"Home","slug":"home","format":"markdown","wiki_page_meta_id":77,"front_matter":{"tags":"ops"}}`
	const faqPage = `{"title":"FAQ","slug":"faq","format":"markdown","wiki_page_meta_id":78,"front_matter":{"tags":"docs"}}`

	answering := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	assertExtras := func(t *testing.T, out Output, wantID int64, wantTag string) {
		t.Helper()
		if out.WikiPageMetaID != wantID {
			t.Errorf("WikiPageMetaID = %d, want %d", out.WikiPageMetaID, wantID)
		}
		if got := out.FrontMatter["tags"]; got != wantTag {
			t.Errorf("FrontMatter[tags] = %#v, want %q", got, wantTag)
		}
	}

	t.Run("get", func(t *testing.T) {
		out, err := Get(context.Background(), answering(homePage), GetInput{ProjectID: "42", Slug: "home"})
		if err != nil {
			t.Fatalf(fmtUnexpectedErr, err)
		}
		assertExtras(t, out, 77, "ops")
	})

	t.Run("create", func(t *testing.T) {
		out, err := Create(context.Background(), answering(homePage), CreateInput{
			ProjectID: "42", Title: "Home", Content: "hello",
		})
		if err != nil {
			t.Fatalf(fmtUnexpectedErr, err)
		}
		assertExtras(t, out, 77, "ops")
	})

	t.Run("update", func(t *testing.T) {
		out, err := Update(context.Background(), answering(homePage), UpdateInput{
			ProjectID: "42", Slug: "home", Content: new("hello again"),
		})
		if err != nil {
			t.Fatalf(fmtUnexpectedErr, err)
		}
		assertExtras(t, out, 77, "ops")
	})

	t.Run("list", func(t *testing.T) {
		out, err := List(context.Background(), answering(`[`+homePage+`,`+faqPage+`]`), ListInput{ProjectID: "42"})
		if err != nil {
			t.Fatalf(fmtUnexpectedErr, err)
		}
		if len(out.WikiPages) != 2 {
			t.Fatalf("len(WikiPages) = %d, want 2", len(out.WikiPages))
		}
		assertExtras(t, out.WikiPages[0], 77, "ops")
		assertExtras(t, out.WikiPages[1], 78, "docs")
	})
}

// wikiSpecsByTool supports wiki specs by tool assertions in wikis tests.
func wikiSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}
