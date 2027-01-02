// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// attachment_test.go covers the upload of an attachment to a group wiki:
// the multipart form it sends, the attachment it publishes, the refusals
// before any request, the hint GitLab's refusal carries, the context the
// request carries, and the card.
package groupwikis

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// attachmentBody is one API::Entities::WikiAttachment.
const attachmentBody = `{"file_name":"diagram.png","file_path":"uploads/abc/diagram.png","branch":"main",` +
	`"link":{"url":"uploads/abc/diagram.png","markdown":"![diagram](uploads/abc/diagram.png)"}}`

// TestUploadAttachment_Form_CarriesTheFileAndBranch holds the upload to its
// route, a multipart form with the file and the branch, and the attachment
// GitLab answered.
func TestUploadAttachment_Form_CarriesTheFileAndBranch(t *testing.T) {
	var path, contentType, form atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		path.Store(r.URL.EscapedPath())
		contentType.Store(r.Header.Get("Content-Type"))
		form.Store(string(sent))
		testutil.RespondJSON(w, http.StatusCreated, attachmentBody)
	}))
	out, err := UploadAttachment(t.Context(), client, UploadAttachmentInput{GroupID: "acme", Filename: "diagram.png", ContentBase64: "aGVsbG8=", Branch: "main"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if path.Load() != "/api/v4/groups/acme/wikis/attachments" || !strings.HasPrefix(contentType.Load().(string), "multipart/form-data") {
		t.Errorf("request = %v %v", path.Load(), contentType.Load())
	}
	for _, want := range []string{`name="file"; filename="diagram.png"`, "hello", `name="branch"`} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(form.Load().(string), want) {
				t.Errorf("form lacks %q", want)
			}
		})
	}
	if out.FileName != "diagram.png" || out.Branch != "main" || !strings.Contains(out.Markdown, "![diagram]") {
		t.Errorf("output = %+v", out)
	}
}

// TestUploadAttachment_InvalidInput_IsRefusedBeforeAnyRequest holds every
// refusal the handler makes itself to sending nothing.
func TestUploadAttachment_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name  string
		input UploadAttachmentInput
		want  string
	}{
		{name: "no group", input: UploadAttachmentInput{Filename: "a.png", ContentBase64: "aGVsbG8="}, want: "group_id"},
		{name: "no file name", input: UploadAttachmentInput{GroupID: "acme", ContentBase64: "aGVsbG8="}, want: "filename"},
		{name: "no content", input: UploadAttachmentInput{GroupID: "acme", Filename: "a.png"}, want: "content_base64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusCreated, attachmentBody)
			}))
			if _, err := UploadAttachment(t.Context(), client, tt.input); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
			if requests.Load() != 0 {
				t.Errorf("sent %d requests", requests.Load())
			}
		})
	}
}

// TestUploadAttachment_Refusal_CarriesTheHint holds a 400 to the hint naming
// the file, a 403 to the one naming the role and the tier, and a 401 GitLab
// said was about the token to neither.
func TestUploadAttachment_Refusal_CarriesTheHint(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		want    string
		notWant string
	}{
		{name: "invalid file", status: http.StatusBadRequest, body: `{"message":"file is invalid"}`, want: hintAttachmentInvalid, notWant: "Developer role"},
		{name: "forbidden", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: "group wikis need Premium or Ultimate, or a self-managed Enterprise Edition on Free with registration features turned on", notWant: hintAttachmentInvalid},
		{name: "rejected token", status: http.StatusUnauthorized, body: `{"error":"invalid_token","error_description":"Token is expired."}`, want: opUploadAttachment, notWant: "Developer role"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := UploadAttachment(t.Context(), client, UploadAttachmentInput{GroupID: "acme", Filename: "a.png", ContentBase64: "aGVsbG8="})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
			if strings.Contains(err.Error(), tt.notWant) {
				t.Errorf("error = %v, want none naming %q", err, tt.notWant)
			}
		})
	}
}

// TestUploadAttachment_CarriesTheCallersContext holds the upload to the
// handler's context.
func TestUploadAttachment_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, attachmentBody)
	})
	if _, err := UploadAttachment(ctx, client, UploadAttachmentInput{GroupID: "acme", Filename: "a.png", ContentBase64: "aGVsbG8="}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestUploadAttachment_OnAnEndedContext_AnswersItsErrorAlone verifies an
// upload called after its context ended answers the context's error with
// nothing around it, and sends nothing.
func TestUploadAttachment_OnAnEndedContext_AnswersItsErrorAlone(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := UploadAttachment(testutil.CancelledCtx(t), client, UploadAttachmentInput{GroupID: "acme", Filename: "a.png", ContentBase64: "aGVsbG8="}); err == nil || err.Error() != context.Canceled.Error() {
		t.Errorf("error = %v, want %q alone", err, context.Canceled)
	}
}

// TestUploadAttachment_RequestNotBuilt_EndsTheUpload verifies a request the
// client refuses to build ends the upload with that error under its
// operation, the upload's one request being the refused one.
func TestUploadAttachment_RequestNotBuilt_EndsTheUpload(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := UploadAttachment(t.Context(), client, UploadAttachmentInput{GroupID: "acme", Filename: "a.png", ContentBase64: "aGVsbG8="})
	refused.AssertOnly(t, err, http.MethodPost, "/api/v4/groups/acme/wikis/attachments")
	if err == nil || !strings.HasPrefix(err.Error(), opUploadAttachment+":") {
		t.Errorf("error = %v, want it under %q", err, opUploadAttachment)
	}
}

// TestFormatAttachmentMarkdown covers the card and its next steps.
func TestFormatAttachmentMarkdown(t *testing.T) {
	got := FormatAttachmentMarkdown(AttachmentOutput{FileName: "diagram.png", FilePath: "uploads/abc/diagram.png", Branch: "main", Markdown: "![diagram](uploads/abc/diagram.png)"})
	for _, want := range []string{"Group Wiki Attachment Uploaded", "diagram.png", "`![diagram](uploads/abc/diagram.png)`", actionGroupWikiEdit} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
}
