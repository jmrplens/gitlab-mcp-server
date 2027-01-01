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

// TestUpload_NamedFile_IsSentUnderItsName holds the upload to the file name
// the caller gave, and an answer GitLab leaves empty to an acknowledgement
// without a message.
func TestUpload_NamedFile_IsSentUnderItsName(t *testing.T) {
	var form atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		form.Store(string(sent))
		testutil.RespondJSON(w, http.StatusCreated, `null`)
	}))
	out, err := Upload(t.Context(), client, UploadInput{GroupID: "acme", Filename: "mapped.csv", ContentBase64: "YSxi"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if sent := form.Load().(string); !strings.Contains(sent, `name="file"; filename="mapped.csv"`) {
		t.Errorf("form = %q, want the file under its own name", sent)
	}
	if out.GroupID != "acme" || out.Message != "" {
		t.Errorf("output = %+v, want the group and no message", out)
	}
}

// TestDownload_Ceiling_IsTheLargestFileReturned holds the download to the
// shared ceiling from both sides: a file of exactly that many bytes is
// returned whole, and one byte more is refused with the way out named.
func TestDownload_Ceiling_IsTheLargestFileReturned(t *testing.T) {
	serve := func(t *testing.T, size int) (DownloadOutput, error) {
		t.Helper()
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, strings.Repeat("x", size))
		}))
		return Download(t.Context(), client, GroupInput{GroupID: "acme"})
	}
	t.Run("at the ceiling", func(t *testing.T) {
		out, err := serve(t, toolutil.MaxDownloadBytes)
		if err != nil || out.SizeBytes != toolutil.MaxDownloadBytes || len(out.CSV) != toolutil.MaxDownloadBytes {
			t.Fatalf("got %d bytes, %v, want the %d of the whole file", out.SizeBytes, err, toolutil.MaxDownloadBytes)
		}
	})
	t.Run("one byte over", func(t *testing.T) {
		if _, err := serve(t, toolutil.MaxDownloadBytes+1); err == nil || !strings.Contains(err.Error(), hintDownloadLarge) {
			t.Fatalf("error = %v, want the ceiling's hint", err)
		}
	})
}

// TestActionSpecs_EveryAction_DeclaresItsMetadata holds the two specs to
// their names, to an individual tool and the owner of their own, and to a
// usage naming the Owner role, aliases, related actions and a description
// each, with the upload, which cannot be undone, alone destructive.
func TestActionSpecs_EveryAction_DeclaresItsMetadata(t *testing.T) {
	wantTools := map[string]string{nameDownload: toolDownload, nameUpload: toolUpload}
	specs := ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))
	if len(specs) != len(wantTools) {
		t.Fatalf("len(ActionSpecs()) = %d, want %d", len(specs), len(wantTools))
	}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			if want := wantTools[spec.Name]; want == "" || spec.IndividualTool.Name != want {
				t.Errorf("individual tool = %q, want %q", spec.IndividualTool.Name, want)
			}
			if isUpload := spec.Name == nameUpload; spec.Destructive != isUpload || spec.Route.Destructive != isUpload || spec.OwnerPackage != ownerPackage {
				t.Errorf("destructive = %t, route %t, owner = %q, want the upload alone destructive and %q", spec.Destructive, spec.Route.Destructive, spec.OwnerPackage, ownerPackage)
			}
			if !strings.HasSuffix(spec.Usage, "Requires the Owner role.") || spec.IndividualTool.Description == "" {
				t.Errorf("usage = %q, description = %q, want both, the usage naming the Owner role", spec.Usage, spec.IndividualTool.Description)
			}
			if len(spec.Aliases) < 2 || spec.Aliases[0] != spec.IndividualTool.Name || len(spec.RelatedActions) == 0 {
				t.Errorf("aliases = %q, related = %q, want the tool's name first and at least one of each", spec.Aliases, spec.RelatedActions)
			}
		})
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
// hints naming the group the routes need.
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
}

// TestPlaceholders_Refusals_NameTheOwnerRoleOnlyForAPermissionRefusal holds
// the Owner role to an answer that leaves a missing permission open: a 403
// carries it, while an invalid file, a group with nothing to reassign and a
// 401 GitLab said was about the token do not. Only the invalid file and the
// group say what the action works on, and the rate limit gets no hint at all.
func TestPlaceholders_Refusals_NameTheOwnerRoleOnlyForAPermissionRefusal(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantOwner bool
		wantGroup bool
	}{
		{name: "forbidden", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, wantOwner: true},
		{name: "invalid file", status: http.StatusUnprocessableEntity, body: `{"message":"invalid file"}`, wantGroup: true},
		{name: "nothing to reassign", status: http.StatusNotFound, body: `{"message":"404 Not found"}`, wantGroup: true},
		{name: "the rate limit", status: http.StatusTooManyRequests, body: `{"message":"Retry later"}`},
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
				if named := strings.Contains(err.Error(), "direct transfer import"); named != tt.wantGroup {
					t.Errorf("error = %v, says what the action works on: %v, want %v", err, named, tt.wantGroup)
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
		t.Run(tt.name+" after the context ended", func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := tt.call(testutil.CancelledCtx(t), client); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %q alone", err, context.Canceled)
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
