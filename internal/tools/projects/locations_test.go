// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// locations_test.go covers the share and transfer location listings, the
// member import and the repository size recalculation: the route each sends,
// the refusals before any request, the hints a refusal carries and the
// context each request carries.
package projects

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// pageTwo is the second page of five.
func pageTwo() toolutil.PaginationInput {
	return toolutil.PaginationInput{Page: 2, PerPage: 5}
}

// assertOneLocation holds a listing to the one group locationsJSON holds.
func assertOneLocation(t *testing.T, out any) {
	t.Helper()
	got, _ := out.(LocationListOutput)
	want := LocationOutput{ID: 3, Name: "sec", FullName: "Security", FullPath: "org/sec", WebURL: "https://gitlab.example.com/org/sec"}
	if len(got.Locations) != 1 || got.Locations[0] != want {
		t.Errorf("locations = %+v, want %+v", got.Locations, want)
	}
}

// TestMemberImportAPI_ReadsEitherMessageShape covers the message GitLab
// sends as a sentence, as an object by username, absent, and in a shape
// neither reads.
func TestMemberImportAPI_ReadsEitherMessageShape(t *testing.T) {
	tests := []struct {
		name    string
		message string
		want    MemberImportOutput
	}{
		{name: "absent", want: MemberImportOutput{Status: "error"}},
		{name: "sentence", message: `"Import failed"`, want: MemberImportOutput{Status: "error", Message: "Import failed"}},
		{name: "by member", message: `{"bob":"refused"}`, want: MemberImportOutput{Status: "error", MemberErrors: map[string]string{"bob": "refused"}}},
		{name: "other", message: `[1]`, want: MemberImportOutput{Status: "error", Message: "[1]"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := memberImportAPI{Status: "error", Message: []byte(tt.message)}.output()
			if got.Status != tt.want.Status || got.Message != tt.want.Message || len(got.MemberErrors) != len(tt.want.MemberErrors) ||
				got.MemberErrors["bob"] != tt.want.MemberErrors["bob"] {
				t.Errorf("output() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestListShareLocations_EmptyPage_ExplainsWhyGitLabListedNone holds an
// empty share location page to the explanation GitLab does not give: it
// answers 200 with no group, never a refusal, for a caller without the
// Maintainer role or a project whose group sharing is locked. A transfer
// listing's empty page carries none.
func TestListShareLocations_EmptyPage_ExplainsWhyGitLabListedNone(t *testing.T) {
	client, _ := newSettingsMock(t, http.StatusOK, `[]`)
	shared, err := ListShareLocations(t.Context(), client, ShareLocationListInput{ProjectID: "5"})
	if err != nil {
		t.Fatalf("ListShareLocations() error: %v", err)
	}
	if md := FormatLocationListMarkdown(shared); !strings.Contains(md, "Maintainer role") || !strings.Contains(md, "group-sharing lock") {
		t.Errorf("markdown = %s, want the reasons GitLab lists none", md)
	}
	transfer, err := ListTransferLocations(t.Context(), client, TransferLocationListInput{ProjectID: "5"})
	if err != nil {
		t.Fatalf("ListTransferLocations() error: %v", err)
	}
	if md := FormatLocationListMarkdown(transfer); strings.Contains(md, "group-sharing lock") {
		t.Errorf("markdown = %s, want no share explanation on a transfer listing", md)
	}
	// A refusal other than the 404 of a project GitLab does not find is not
	// one the hint explains, since GitLab never refuses this route for a role.
	forbidden, _ := newSettingsMock(t, http.StatusForbidden, `{"message":"refused"}`)
	if _, err = ListShareLocations(t.Context(), forbidden, ShareLocationListInput{ProjectID: "5"}); err == nil || strings.Contains(err.Error(), hintShareLocations) {
		t.Errorf("error = %v, want the refusal without the project_id hint", err)
	}
}

// TestLocations_Refusals covers the hints a refusal carries, an error that
// is not one, and the inputs refused before any request.
func TestLocations_Refusals(t *testing.T) {
	hinted := []struct {
		name   string
		status int
		hint   string
		call   func(context.Context, *gitlab.Client) error
	}{
		{name: "share not found", status: http.StatusNotFound, hint: "numeric ID", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListShareLocations(ctx, c, ShareLocationListInput{ProjectID: "5"})
			return err
		}},
		{name: "transfer forbidden", status: http.StatusForbidden, hint: "Owner role", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListTransferLocations(ctx, c, TransferLocationListInput{ProjectID: "5"})
			return err
		}},
		{name: "transfer not found", status: http.StatusNotFound, hint: hintTransferLocations, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListTransferLocations(ctx, c, TransferLocationListInput{ProjectID: "5"})
			return err
		}},
		{name: "transfer server error", status: http.StatusInternalServerError, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListTransferLocations(ctx, c, TransferLocationListInput{ProjectID: "5"})
			return err
		}},
		{name: "import unprocessable", status: http.StatusUnprocessableEntity, hint: "source_project_id", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportMembers(ctx, c, MemberImportInput{ProjectID: "5", SourceProjectID: 7})
			return err
		}},
		{name: "import not found", status: http.StatusNotFound, hint: hintMemberImport, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportMembers(ctx, c, MemberImportInput{ProjectID: "5", SourceProjectID: 7})
			return err
		}},
		{name: "import forbidden", status: http.StatusForbidden, hint: hintMemberImport, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportMembers(ctx, c, MemberImportInput{ProjectID: "5", SourceProjectID: 7})
			return err
		}},
		{name: "import server error", status: http.StatusInternalServerError, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportMembers(ctx, c, MemberImportInput{ProjectID: "5", SourceProjectID: 7})
			return err
		}},
		{name: "size forbidden", status: http.StatusForbidden, hint: "Maintainer role", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RecalculateRepositorySize(ctx, c, RepositorySizeInput{ProjectID: "5"})
			return err
		}},
		{name: "size not found", status: http.StatusNotFound, hint: hintRepositorySize, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RecalculateRepositorySize(ctx, c, RepositorySizeInput{ProjectID: "5"})
			return err
		}},
		{name: "size server error", status: http.StatusInternalServerError, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RecalculateRepositorySize(ctx, c, RepositorySizeInput{ProjectID: "5"})
			return err
		}},
	}
	for _, tt := range hinted {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := newSettingsMock(t, tt.status, `{"message":"refused"}`)
			err := tt.call(t.Context(), client)
			if err == nil {
				t.Fatal("error = nil, want the refusal")
			}
			if tt.hint != "" && !strings.Contains(err.Error(), tt.hint) {
				t.Errorf("error = %v, want the hint naming %q", err, tt.hint)
			}
			if tt.hint == "" && strings.Contains(err.Error(), " role ") {
				t.Errorf("error = %v, want no role hint", err)
			}
		})
	}
	refused := map[string]func(context.Context, *gitlab.Client) error{
		"share by path": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListShareLocations(ctx, c, ShareLocationListInput{ProjectID: "g/p"})
			return err
		},
		"share by zero": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListShareLocations(ctx, c, ShareLocationListInput{ProjectID: "0"})
			return err
		},
		"transfer without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListTransferLocations(ctx, c, TransferLocationListInput{})
			return err
		},
		"import without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportMembers(ctx, c, MemberImportInput{SourceProjectID: 7})
			return err
		},
		"import without source": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportMembers(ctx, c, MemberImportInput{ProjectID: "5"})
			return err
		},
		"size without project": func(ctx context.Context, c *gitlab.Client) error {
			_, err := RecalculateRepositorySize(ctx, c, RepositorySizeInput{})
			return err
		},
	}
	for name, call := range refused {
		t.Run(name, func(t *testing.T) {
			client, mock := newSettingsMock(t, http.StatusOK, `{}`)
			if err := call(t.Context(), client); err == nil {
				t.Fatal("error = nil, want a refusal")
			}
			if _, hits := mock.request(); hits != 0 {
				t.Errorf("%d requests sent, want none", hits)
			}
		})
	}
}

// TestLocations_CarryTheCallersContext holds each request to the handler's
// context, and a cancelled one to no request at all.
func TestLocations_CarryTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlab.Client) error{
		"share": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListShareLocations(ctx, c, ShareLocationListInput{ProjectID: "5"})
			return err
		},
		"transfer": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListTransferLocations(ctx, c, TransferLocationListInput{ProjectID: "5"})
			return err
		},
		"import": func(ctx context.Context, c *gitlab.Client) error {
			_, err := ImportMembers(ctx, c, MemberImportInput{ProjectID: "5", SourceProjectID: 7})
			return err
		},
		"size": func(ctx context.Context, c *gitlab.Client) error {
			_, err := RecalculateRepositorySize(ctx, c, RepositorySizeInput{ProjectID: "5"})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
		t.Run(name+" cancelled", func(t *testing.T) {
			client, mock := newSettingsMock(t, http.StatusOK, `{}`)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
			if _, hits := mock.request(); hits != 0 {
				t.Errorf("%d requests sent, want none", hits)
			}
		})
	}
}

// locationsJSON is one PublicGroupDetails group.
const locationsJSON = `[{"id":3,"name":"sec","full_name":"Security","full_path":"org/sec","web_url":"https://gitlab.example.com/org/sec"}]`

// TestLocations_SendTheirRoute holds each action to its verb, route and
// query, and to what it answers.
func TestLocations_SendTheirRoute(t *testing.T) {
	tests := []struct {
		name              string
		status            int
		answer            string
		call              func(context.Context, *gitlab.Client) (any, error)
		method, path, qry string
		check             func(*testing.T, any)
	}{
		{
			name: "share locations", status: http.StatusOK, answer: locationsJSON,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return ListShareLocations(ctx, c, ShareLocationListInput{ProjectID: "42", Search: "sec"})
			},
			method: http.MethodGet, path: "/api/v4/projects/42/share_locations", qry: "search=sec",
			check: assertOneLocation,
		},
		{
			name: "share locations, second page", status: http.StatusOK, answer: locationsJSON,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return ListShareLocations(ctx, c, ShareLocationListInput{ProjectID: "42", PaginationInput: pageTwo()})
			},
			method: http.MethodGet, path: "/api/v4/projects/42/share_locations", qry: "page=2&per_page=5",
			check: assertOneLocation,
		},
		{
			name: "transfer locations", status: http.StatusOK, answer: locationsJSON,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return ListTransferLocations(ctx, c, TransferLocationListInput{ProjectID: "g/p", Search: "sec", PaginationInput: pageTwo()})
			},
			method: http.MethodGet, path: "/api/v4/projects/g%2Fp/transfer_locations", qry: "page=2&per_page=5&search=sec",
			check: assertOneLocation,
		},
		{
			name: "empty transfer locations", status: http.StatusOK, answer: `null`,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return ListTransferLocations(ctx, c, TransferLocationListInput{ProjectID: "5"})
			},
			method: http.MethodGet, path: "/api/v4/projects/5/transfer_locations",
			check: func(t *testing.T, out any) {
				t.Helper()
				if got, _ := out.(LocationListOutput); got.Locations == nil || len(got.Locations) != 0 {
					t.Errorf("locations = %#v, want an empty list", got.Locations)
				}
			},
		},
		{
			name: "member import success", status: http.StatusCreated, answer: `{"status":"success"}`,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return ImportMembers(ctx, c, MemberImportInput{ProjectID: "5", SourceProjectID: 7})
			},
			method: http.MethodPost, path: "/api/v4/projects/5/import_project_members/7",
			check: func(t *testing.T, out any) {
				t.Helper()
				if got, _ := out.(MemberImportOutput); got.Status != "success" || got.Message != "" || got.MemberErrors != nil {
					t.Errorf("import = %+v, want the bare success", got)
				}
			},
		},
		{
			name: "repository size", status: http.StatusCreated, answer: `{}`,
			call: func(ctx context.Context, c *gitlab.Client) (any, error) {
				return RecalculateRepositorySize(ctx, c, RepositorySizeInput{ProjectID: "5"})
			},
			method: http.MethodPost, path: "/api/v4/projects/5/repository_size",
			check: func(t *testing.T, out any) {
				t.Helper()
				if got, _ := out.(toolutil.VoidOutput); !strings.Contains(got.Message, "recalculation started") {
					t.Errorf("output = %+v, want the recalculation started", out)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, mock := newSettingsMock(t, tt.status, tt.answer)
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			got, _ := mock.request()
			if got.method != tt.method || got.path != tt.path || got.query != tt.qry {
				t.Errorf("request = %s %s?%s, want %s %s?%s", got.method, got.path, got.query, tt.method, tt.path, tt.qry)
			}
			tt.check(t, out)
		})
	}
}

// TestImportMembers_TargetPath_IsReadIntoItsID holds the member import to
// reading a target named by its path into the project's ID before the POST:
// GitLab's import service finds the target by numeric ID alone, so the path
// spelling of the route would be answered 422.
func TestImportMembers_TargetPath_IsReadIntoItsID(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []string
	)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.EscapedPath())
		mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/projects/g%2Fp":
			testutil.RespondJSON(w, http.StatusOK, `{"id":5,"path_with_namespace":"g/p"}`)
		case r.Method == http.MethodPost && r.URL.EscapedPath() == "/api/v4/projects/5/import_project_members/7":
			testutil.RespondJSON(w, http.StatusCreated, `{"status":"success"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	out, err := ImportMembers(t.Context(), client, MemberImportInput{ProjectID: "g/p", SourceProjectID: 7})
	if err != nil || out.Status != "success" {
		t.Fatalf("ImportMembers() = %+v, %v, want the success", out, err)
	}
	want := []string{"GET /api/v4/projects/g%2Fp", "POST /api/v4/projects/5/import_project_members/7"}
	mu.Lock()
	got := strings.Join(requests, ", ")
	mu.Unlock()
	if got != strings.Join(want, ", ") {
		t.Errorf("requests = %v, want %v", got, want)
	}
}

// TestImportMembers_TargetPathNotFound_NamesTheNumericID holds a target path
// no project answers to a refusal before the import is sent.
func TestImportMembers_TargetPathNotFound_NamesTheNumericID(t *testing.T) {
	client, mock := newSettingsMock(t, http.StatusNotFound, `{"message":"404 Project Not Found"}`)
	_, err := ImportMembers(t.Context(), client, MemberImportInput{ProjectID: "g/p", SourceProjectID: 7})
	if err == nil || !strings.Contains(err.Error(), "numeric ID") {
		t.Fatalf("error = %v, want the hint naming the numeric ID", err)
	}
	if got, _ := mock.request(); got.method != http.MethodGet {
		t.Errorf("last request = %s %s, want only the project read", got.method, got.path)
	}
}

// TestImportMembers_TargetNoIDCanBe_IsReadFirst holds a number no project has
// as its ID to the read a path takes: nothing is imported into it, and the
// refusal names what to pass instead.
func TestImportMembers_TargetNoIDCanBe_IsReadFirst(t *testing.T) {
	client, mock := newSettingsMock(t, http.StatusNotFound, `{"message":"404 Project Not Found"}`)
	_, err := ImportMembers(t.Context(), client, MemberImportInput{ProjectID: "0", SourceProjectID: 7})
	if err == nil || !strings.Contains(err.Error(), "numeric ID") {
		t.Fatalf("error = %v, want the hint naming the numeric ID", err)
	}
	if got, _ := mock.request(); got.method != http.MethodGet {
		t.Errorf("last request = %s %s, want only the project read", got.method, got.path)
	}
}

// TestImportMembers_NoStatus_IsNotAFailure holds an accepted import whose
// answer names no status to the answer as GitLab gave it: only a status other
// than success says the import failed.
func TestImportMembers_NoStatus_IsNotAFailure(t *testing.T) {
	client, _ := newSettingsMock(t, http.StatusCreated, `{"message":"Queued","total_members_count":2}`)
	out, err := ImportMembers(t.Context(), client, MemberImportInput{ProjectID: "5", SourceProjectID: 7})
	if err != nil || out.Status != "" || out.Message != "Queued" || out.TotalMembersCount != 2 {
		t.Errorf("ImportMembers() = %+v, %v; want the answer and no error", out, err)
	}
}

// TestImportMembers_ErrorStatus_IsAnErrorCarryingTheReasons holds an import
// GitLab answered 201 with status "error" to an error, so the tool result is
// marked as one, that names each member's reason and the whole message.
func TestImportMembers_ErrorStatus_IsAnErrorCarryingTheReasons(t *testing.T) {
	for name, answer := range map[string]string{
		"by member": `{"status":"error","message":{"bob":"refused","amy":"blocked"},"total_members_count":2}`,
		"whole":     `{"status":"error","message":"Import failed","total_members_count":0}`,
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := newSettingsMock(t, http.StatusCreated, answer)
			out, err := ImportMembers(t.Context(), client, MemberImportInput{ProjectID: "5", SourceProjectID: 7})
			if err == nil {
				t.Fatalf("ImportMembers() = %+v, want an error for the error status", out)
			}
			for _, want := range map[string][]string{
				"by member": {`status "error"`, "amy: blocked; bob: refused", "2 member(s)"},
				"whole":     {`status "error"`, "Import failed"},
			}[name] {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to hold %q", err, want)
				}
			}
		})
	}
}
