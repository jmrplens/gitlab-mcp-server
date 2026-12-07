// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// placeholder_reassignments_test.go covers the download and the upload of a
// group's placeholder reassignments: the route and form each sends, what it
// publishes, the refusals before any request, the hints GitLab's refusals
// carry, the ceiling a body above the shared download limit meets, the
// context each request carries, and the renderings.
package placeholderreassignments

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// pendingCSV is a CSV file as GitLab answers the download.
const pendingCSV = "Source host,Import type,Source user identifier,Source user name,Source username,GitLab username,GitLab public email\n" +
	"https://old.example,gitlab_migration,7,Jane,jane,,\n"

// TestDownload_Route_PublishesTheCSV holds the download to its route and to
// the CSV text GitLab answered.
func TestDownload_Route_PublishesTheCSV(t *testing.T) {
	var path atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.EscapedPath())
		w.Header().Set("Content-Type", "text/csv")
		_, _ = io.WriteString(w, pendingCSV)
	}))
	out, err := Download(t.Context(), client, GroupInput{GroupID: "acme"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if path.Load() != "/api/v4/groups/acme/placeholder_reassignments" || out.CSV != pendingCSV || out.SizeBytes != len(pendingCSV) {
		t.Errorf("request %v answered %+v", path.Load(), out)
	}
}

// TestUpload_Form_CarriesTheFile holds the upload to a multipart form with
// the CSV under the file field, the default name when none is given, and to
// GitLab's acknowledgement.
func TestUpload_Form_CarriesTheFile(t *testing.T) {
	var path, form atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		path.Store(r.URL.EscapedPath())
		form.Store(string(sent))
		testutil.RespondJSON(w, http.StatusCreated, `{"message":"The file is being processed and you will receive an email when completed."}`)
	}))
	out, err := Upload(t.Context(), client, UploadInput{GroupID: "acme", ContentBase64: "YSxi"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if path.Load() != "/api/v4/groups/acme/placeholder_reassignments" || !strings.Contains(out.Message, "being processed") {
		t.Errorf("request %v answered %+v", path.Load(), out)
	}
	if sent := form.Load().(string); !strings.Contains(sent, `name="file"; filename="`+defaultCSVName+`"`) || !strings.Contains(sent, "a,b") {
		t.Errorf("form = %q, want the CSV under the file field", sent)
	}
}

// TestPlaceholders_InvalidInput_IsRefusedBeforeAnyRequest holds every
// refusal the handlers make themselves to sending nothing.
func TestPlaceholders_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context) error
		want string
	}{
		{name: "download without a group", call: func(ctx context.Context) error {
			_, err := Download(ctx, nil, GroupInput{})
			return err
		}, want: "group_id"},
		{name: "upload without a group", call: func(ctx context.Context) error {
			_, err := Upload(ctx, nil, UploadInput{ContentBase64: "YSxi"})
			return err
		}, want: "group_id"},
		{name: "upload without content", call: func(ctx context.Context) error {
			_, err := Upload(ctx, nil, UploadInput{GroupID: "acme"})
			return err
		}, want: "content_base64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestPlaceholders_Refusals_CarryTheHint holds GitLab's refusals to the
// hints naming the group the routes need, and a body above the ceiling to
// the size.
func TestPlaceholders_Refusals_CarryTheHint(t *testing.T) {
	refusing := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":"invalid file"}`)
	}))
	if _, err := Upload(t.Context(), refusing, UploadInput{GroupID: "acme", ContentBase64: "YSxi"}); err == nil || !strings.Contains(err.Error(), "GitLab username") {
		t.Errorf("upload error = %v, want the hint", err)
	}
	if _, err := Download(t.Context(), refusing, GroupInput{GroupID: "acme"}); err == nil || !strings.Contains(err.Error(), "direct transfer import") {
		t.Errorf("download error = %v, want the hint", err)
	}
	big := strings.Repeat("x", toolutil.MaxDownloadBytes+1)
	oversized := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, big)
	}))
	if _, err := Download(t.Context(), oversized, GroupInput{GroupID: "acme"}); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("download error = %v, want the size named", err)
	}
}

// TestPlaceholders_Refusals_NameTheOwnerRoleOnlyForAPermissionRefusal holds
// the Owner role to an answer that leaves a missing permission open: a 403
// carries it, while an invalid file, a group with nothing to reassign and a
// 401 GitLab said was about the token do not.
func TestPlaceholders_Refusals_NameTheOwnerRoleOnlyForAPermissionRefusal(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantOwner bool
	}{
		{name: "forbidden", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, wantOwner: true},
		{name: "invalid file", status: http.StatusUnprocessableEntity, body: `{"message":"invalid file"}`},
		{name: "nothing to reassign", status: http.StatusNotFound, body: `{"message":"404 Not found"}`},
		{name: "rejected token", status: http.StatusUnauthorized, body: `{"error":"invalid_token","error_description":"Token is expired."}`},
	}
	calls := map[string]func(context.Context, *gitlab.Client) error{
		"upload": func(ctx context.Context, c *gitlab.Client) error {
			_, err := Upload(ctx, c, UploadInput{GroupID: "acme", ContentBase64: "YSxi"})
			return err
		},
		"download": func(ctx context.Context, c *gitlab.Client) error {
			_, err := Download(ctx, c, GroupInput{GroupID: "acme"})
			return err
		},
	}
	for _, tt := range tests {
		for action, call := range calls {
			t.Run(tt.name+"/"+action, func(t *testing.T) {
				err := call(t.Context(), testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, tt.status, tt.body)
				})))
				if err == nil {
					t.Fatal("error = nil, want GitLab's refusal")
				}
				if named := strings.Contains(err.Error(), hintOwnerRole); named != tt.wantOwner {
					t.Errorf("error = %v, names the Owner role: %v, want %v", err, named, tt.wantOwner)
				}
			})
		}
	}
}

// TestPlaceholders_CarryTheCallersContext holds both requests to the
// handler's context.
func TestPlaceholders_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "download", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Download(ctx, c, GroupInput{GroupID: "acme"})
			return err
		}},
		{name: "upload", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Upload(ctx, c, UploadInput{GroupID: "acme", ContentBase64: "YSxi"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusCreated, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestFormatMarkdown covers the download card, its CSV fenced, and the
// upload card.
func TestFormatMarkdown(t *testing.T) {
	cases := map[string]struct {
		text string
		want []string
	}{
		"download": {FormatDownloadMarkdown(DownloadOutput{GroupID: "acme", SizeBytes: 10, CSV: "a,`b`\n"}), []string{"Placeholder Reassignments", "a,`b`", actionUpload}},
		"upload":   {FormatUploadMarkdown(UploadOutput{GroupID: "acme", Message: "processing"}), []string{"Uploaded", "processing", actionDownload}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			for _, want := range tc.want {
				t.Run(want, func(t *testing.T) {
					if !strings.Contains(tc.text, want) {
						t.Errorf("%s lacks %q:\n%s", name, want, tc.text)
					}
				})
			}
		})
	}
}
