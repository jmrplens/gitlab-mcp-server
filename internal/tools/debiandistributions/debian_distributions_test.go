// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// debian_distributions_test.go covers the twelve Debian distribution
// handlers: the route, method, query and body each sends for a project and
// for a group, the entity they publish, the refusals before any request and
// the hints GitLab's refusals carry, and the context each request carries.
package debiandistributions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// distributionBody is one API::Entities::Packages::Debian::Distribution.
const distributionBody = `{"id":5,"codename":"sid","suite":"unstable","origin":"Grep","label":"grep.be","version":"12",` +
	`"description":"My description","valid_time_duration_seconds":604800,"components":["main"],"architectures":["all","amd64"]}`

// publicKey is an armored key as the key route answers it.
const publicKey = "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nmQINBGX\n-----END PGP PUBLIC KEY BLOCK-----\n"

// everyField sets every attribute a create and the list's filters share.
var everyField = Fields{
	Suite: "unstable", Origin: "Grep", Label: "grep.be", Version: "12", Description: "mine",
	ValidTimeDurationSeconds: 604800, Components: []string{"main", "contrib"}, Architectures: []string{"amd64", "arm64"},
}

// everyFilterQuery is the query of a list given the codename, everyField and
// a page, as the encoder sorts it.
const everyFilterQuery = "architectures=amd64%2Carm64&codename=sid&components=main%2Ccontrib&description=mine&label=grep.be" +
	"&origin=Grep&page=2&per_page=5&suite=unstable&valid_time_duration_seconds=604800&version=12"

// everyFieldBody is the JSON body everyField writes, beside a create's
// codename.
var everyFieldBody = map[string]any{
	"suite": "unstable", "origin": "Grep", "label": "grep.be", "version": "12", "description": "mine",
	"valid_time_duration_seconds": float64(604800), "components": []any{"main", "contrib"}, "architectures": []any{"amd64", "arm64"},
}

// everyUpdateField sets every attribute an update changes, to the values of
// everyField.
var everyUpdateField = UpdateFields{
	Suite: new("unstable"), Origin: new("Grep"), Label: new("grep.be"), Version: new("12"), Description: new("mine"),
	ValidTimeDurationSeconds: new(int64(604800)), Components: &[]string{"main", "contrib"}, Architectures: &[]string{"amd64", "arm64"},
}

// withCodename is a copy of body that names the codename sid, as a create's
// body does.
func withCodename(body map[string]any) map[string]any {
	named := map[string]any{"codename": "sid"}
	maps.Copy(named, body)
	return named
}

// recorded is what one request carried.
type recorded struct {
	method, path, query, body string
}

// recordingClient answers every request with status and body and stores
// what the request carried.
func recordingClient(t *testing.T, status int, body string, got *atomic.Value) *gitlab.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		got.Store(recorded{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(sent)})
		if status == http.StatusAccepted {
			w.WriteHeader(status)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/key.asc") {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestDistribution_Reads_SendTheRouteAndPublishTheEntity holds each read of
// a project and of a group to its route and to the entity it answers.
func TestDistribution_Reads_SendTheRouteAndPublishTheEntity(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) (Output, error)
		want recorded
	}{
		{name: "project get", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			return GetProject(ctx, c, ProjectGetInput{ProjectID: "group/project", Codename: "sid"})
		}, want: recorded{method: http.MethodGet, path: "/api/v4/projects/group%2Fproject/debian_distributions/sid"}},
		{name: "group get", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			return GetGroup(ctx, c, GroupGetInput{GroupID: "7", Codename: "bookworm"})
		}, want: recorded{method: http.MethodGet, path: "/api/v4/groups/7/-/debian_distributions/bookworm"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			out, err := tt.call(t.Context(), recordingClient(t, http.StatusOK, distributionBody, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(recorded); sent.method != tt.want.method || sent.path != tt.want.path {
				t.Errorf("request = %+v, want %+v", sent, tt.want)
			}
			if out.ID != 5 || out.Codename != "sid" || out.Suite != "unstable" || out.ValidTimeDurationSeconds != 604800 ||
				len(out.Components) != 1 || len(out.Architectures) != 2 {
				t.Errorf("output = %+v, want every key of the entity", out)
			}
		})
	}
}

// TestDistribution_Lists_SendTheFiltersAndThePage holds each list to its
// route, to the filters and the page it was given, and to the page it
// publishes.
func TestDistribution_Lists_SendTheFiltersAndThePage(t *testing.T) {
	filters := Fields{Suite: "unstable", Components: []string{"main", "contrib"}}
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) (ListOutput, error)
		want recorded
	}{
		{name: "project", call: func(ctx context.Context, c *gitlab.Client) (ListOutput, error) {
			return ListProject(ctx, c, ProjectListInput{ProjectID: "42", Codename: "sid", Fields: filters, PerPage: 5})
		}, want: recorded{path: "/api/v4/projects/42/debian_distributions", query: "codename=sid&components=main%2Ccontrib&per_page=5&suite=unstable"}},
		{name: "group", call: func(ctx context.Context, c *gitlab.Client) (ListOutput, error) {
			return ListGroup(ctx, c, GroupListInput{GroupID: "my/group", Page: 2})
		}, want: recorded{path: "/api/v4/groups/my%2Fgroup/-/debian_distributions", query: "page=2"}},
		{name: "project every filter", call: func(ctx context.Context, c *gitlab.Client) (ListOutput, error) {
			return ListProject(ctx, c, ProjectListInput{ProjectID: "42", Codename: "sid", Fields: everyField, Page: 2, PerPage: 5})
		}, want: recorded{path: "/api/v4/projects/42/debian_distributions", query: everyFilterQuery}},
		{name: "group every filter", call: func(ctx context.Context, c *gitlab.Client) (ListOutput, error) {
			return ListGroup(ctx, c, GroupListInput{GroupID: "7", Codename: "sid", Fields: everyField, Page: 2, PerPage: 5})
		}, want: recorded{path: "/api/v4/groups/7/-/debian_distributions", query: everyFilterQuery}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			out, err := tt.call(t.Context(), recordingClient(t, http.StatusOK, "["+distributionBody+"]", &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(recorded); sent.method != http.MethodGet || sent.path != tt.want.path || sent.query != tt.want.query {
				t.Errorf("request = %+v, want GET %s?%s", sent, tt.want.path, tt.want.query)
			}
			if len(out.Distributions) != 1 || out.Distributions[0].Codename != "sid" {
				t.Errorf("output = %+v, want the one distribution", out)
			}
		})
	}
}

// TestDistribution_Writes_SendTheBody holds each create and update to its
// route, its method and the body it sends: a create names the codename, an
// update leaves it to the path, and a field left empty is not sent.
func TestDistribution_Writes_SendTheBody(t *testing.T) {
	fields := Fields{Suite: "unstable", ValidTimeDurationSeconds: 86400, Architectures: []string{"amd64"}}
	tests := []struct {
		name     string
		call     func(context.Context, *gitlab.Client) (Output, error)
		want     recorded
		wantBody map[string]any
	}{
		{
			name: "project create", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
				return CreateProject(ctx, c, ProjectCreateInput{ProjectID: "42", Codename: "sid", Fields: fields})
			}, want: recorded{method: http.MethodPost, path: "/api/v4/projects/42/debian_distributions"},
			wantBody: map[string]any{"codename": "sid", "suite": "unstable", "valid_time_duration_seconds": float64(86400), "architectures": []any{"amd64"}},
		},
		{
			name: "group create", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
				return CreateGroup(ctx, c, GroupCreateInput{GroupID: "7", Codename: "sid"})
			}, want: recorded{method: http.MethodPost, path: "/api/v4/groups/7/-/debian_distributions"},
			wantBody: map[string]any{"codename": "sid"},
		},
		{
			name: "project update", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
				return UpdateProject(ctx, c, ProjectUpdateInput{ProjectID: "42", Codename: "sid", Label: new("grep.be")})
			}, want: recorded{method: http.MethodPut, path: "/api/v4/projects/42/debian_distributions/sid"},
			wantBody: map[string]any{"label": "grep.be"},
		},
		{
			name: "group update clearing fields", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
				return UpdateGroup(ctx, c, GroupUpdateInput{GroupID: "7", Codename: "sid", Description: new(""), Components: &[]string{}})
			}, want: recorded{method: http.MethodPut, path: "/api/v4/groups/7/-/debian_distributions/sid"},
			wantBody: map[string]any{"description": "", "components": []any{}},
		},
		{
			name: "project create every field", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
				return CreateProject(ctx, c, ProjectCreateInput{ProjectID: "42", Codename: "sid", Fields: everyField})
			}, want: recorded{method: http.MethodPost, path: "/api/v4/projects/42/debian_distributions"},
			wantBody: withCodename(everyFieldBody),
		},
		{
			name: "group create every field", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
				return CreateGroup(ctx, c, GroupCreateInput{GroupID: "7", Codename: "sid", Fields: everyField})
			}, want: recorded{method: http.MethodPost, path: "/api/v4/groups/7/-/debian_distributions"},
			wantBody: withCodename(everyFieldBody),
		},
		{
			name: "project update every field", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
				return UpdateProject(ctx, c, ProjectUpdateInput{ProjectID: "42", Codename: "sid", UpdateFields: everyUpdateField})
			}, want: recorded{method: http.MethodPut, path: "/api/v4/projects/42/debian_distributions/sid"},
			wantBody: everyFieldBody,
		},
		{
			name: "group update every field", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
				return UpdateGroup(ctx, c, GroupUpdateInput{GroupID: "7", Codename: "sid", UpdateFields: everyUpdateField})
			}, want: recorded{method: http.MethodPut, path: "/api/v4/groups/7/-/debian_distributions/sid"},
			wantBody: everyFieldBody,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			if _, err := tt.call(t.Context(), recordingClient(t, http.StatusOK, distributionBody, &got)); err != nil {
				t.Fatalf("error: %v", err)
			}
			sent := got.Load().(recorded)
			if sent.method != tt.want.method || sent.path != tt.want.path {
				t.Errorf("request = %s %s, want %s %s", sent.method, sent.path, tt.want.method, tt.want.path)
			}
			var body map[string]any
			if err := json.Unmarshal([]byte(sent.body), &body); err != nil {
				t.Fatalf("body %q does not decode: %v", sent.body, err)
			}
			wantJSON, err := json.Marshal(tt.wantBody)
			if err != nil {
				t.Fatalf("encoding the wanted body: %v", err)
			}
			gotJSON, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("encoding the sent body: %v", err)
			}
			if string(gotJSON) != string(wantJSON) {
				t.Errorf("body = %s, want %s", gotJSON, wantJSON)
			}
		})
	}
}

// TestDistribution_KeyAndDelete covers the key reads, answered as plain text,
// and the deletes, answered 202, of a project and of a group.
func TestDistribution_KeyAndDelete(t *testing.T) {
	t.Run("project key", func(t *testing.T) {
		var got atomic.Value
		out, err := KeyProject(t.Context(), recordingClient(t, http.StatusOK, publicKey, &got), ProjectGetInput{ProjectID: "42", Codename: "sid"})
		if err != nil || out.PublicKey != publicKey || out.Codename != "sid" {
			t.Fatalf("KeyProject() = %+v, %v, want the armored key", out, err)
		}
		if sent := got.Load().(recorded); sent.path != "/api/v4/projects/42/debian_distributions/sid/key.asc" {
			t.Errorf("path = %s", sent.path)
		}
	})
	t.Run("group key", func(t *testing.T) {
		var got atomic.Value
		out, err := KeyGroup(t.Context(), recordingClient(t, http.StatusOK, publicKey, &got), GroupGetInput{GroupID: "7", Codename: "sid"})
		if err != nil || out.PublicKey != publicKey {
			t.Fatalf("KeyGroup() = %+v, %v, want the armored key", out, err)
		}
		if sent := got.Load().(recorded); sent.path != "/api/v4/groups/7/-/debian_distributions/sid/key.asc" {
			t.Errorf("path = %s", sent.path)
		}
	})
	t.Run("project delete", func(t *testing.T) {
		var got atomic.Value
		if err := DeleteProject(t.Context(), recordingClient(t, http.StatusAccepted, "", &got), ProjectGetInput{ProjectID: "42", Codename: "sid"}); err != nil {
			t.Fatalf("DeleteProject() error: %v", err)
		}
		if sent := got.Load().(recorded); sent.method != http.MethodDelete || sent.path != "/api/v4/projects/42/debian_distributions/sid" {
			t.Errorf("request = %+v", sent)
		}
	})
	t.Run("group delete", func(t *testing.T) {
		var got atomic.Value
		if err := DeleteGroup(t.Context(), recordingClient(t, http.StatusAccepted, "", &got), GroupGetInput{GroupID: "7", Codename: "sid"}); err != nil {
			t.Fatalf("DeleteGroup() error: %v", err)
		}
		if sent := got.Load().(recorded); sent.method != http.MethodDelete || sent.path != "/api/v4/groups/7/-/debian_distributions/sid" {
			t.Errorf("request = %+v", sent)
		}
	})
}

// TestDistribution_Errors covers a list that names no container, refused
// before any request, and the hint each status GitLab refuses with carries.
func TestDistribution_Errors(t *testing.T) {
	tests := []struct {
		name     string
		call     func(context.Context, *gitlab.Client) error
		status   int
		wantText string
	}{
		{name: "list without project", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListProject(ctx, c, ProjectListInput{})
			return err
		}, wantText: "project_id"},
		{name: "group list without group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListGroup(ctx, c, GroupListInput{})
			return err
		}, wantText: "group_id"},
		{name: "not found names the flag", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetProject(ctx, c, ProjectGetInput{ProjectID: "42", Codename: "sid"})
			return err
		}, status: http.StatusNotFound, wantText: "debian_packages"},
		{name: "bad request names the rules", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := CreateGroup(ctx, c, GroupCreateInput{GroupID: "7", Codename: "sid"})
			return err
		}, status: http.StatusBadRequest, wantText: "86400"},
		{name: "list refused", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListGroup(ctx, c, GroupListInput{GroupID: "7"})
			return err
		}, status: http.StatusNotFound, wantText: "debian_group_packages"},
		{name: "key refused", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := KeyProject(ctx, c, ProjectGetInput{ProjectID: "42", Codename: "sid"})
			return err
		}, status: http.StatusNotFound, wantText: opKey},
		{name: "key not found names the background job", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := KeyGroup(ctx, c, GroupGetInput{GroupID: "7", Codename: "sid"})
			return err
		}, status: http.StatusNotFound, wantText: "background job"},
		{name: "key not found still names the flag", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := KeyProject(ctx, c, ProjectGetInput{ProjectID: "42", Codename: "sid"})
			return err
		}, status: http.StatusNotFound, wantText: "debian_packages"},
		{name: "key bad request names the rules", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := KeyProject(ctx, c, ProjectGetInput{ProjectID: "42", Codename: "sid"})
			return err
		}, status: http.StatusBadRequest, wantText: "86400"},
		{name: "delete refused", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteProject(ctx, c, ProjectGetInput{ProjectID: "42", Codename: "sid"})
		}, status: http.StatusInternalServerError, wantText: opDelete},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// namedCalls are the ten actions that name a distribution, each called with
// the container and the codename given, with the parameter that names the
// container.
var namedCalls = []struct {
	name      string
	container string
	call      func(ctx context.Context, c *gitlab.Client, id toolutil.StringOrInt, codename string) error
}{
	{name: "project get", container: "project_id", call: func(ctx context.Context, c *gitlab.Client, id toolutil.StringOrInt, codename string) error {
		_, err := GetProject(ctx, c, ProjectGetInput{ProjectID: id, Codename: codename})
		return err
	}},
	{name: "group get", container: "group_id", call: func(ctx context.Context, c *gitlab.Client, id toolutil.StringOrInt, codename string) error {
		_, err := GetGroup(ctx, c, GroupGetInput{GroupID: id, Codename: codename})
		return err
	}},
	{name: "project key", container: "project_id", call: func(ctx context.Context, c *gitlab.Client, id toolutil.StringOrInt, codename string) error {
		_, err := KeyProject(ctx, c, ProjectGetInput{ProjectID: id, Codename: codename})
		return err
	}},
	{name: "group key", container: "group_id", call: func(ctx context.Context, c *gitlab.Client, id toolutil.StringOrInt, codename string) error {
		_, err := KeyGroup(ctx, c, GroupGetInput{GroupID: id, Codename: codename})
		return err
	}},
	{name: "project create", container: "project_id", call: func(ctx context.Context, c *gitlab.Client, id toolutil.StringOrInt, codename string) error {
		_, err := CreateProject(ctx, c, ProjectCreateInput{ProjectID: id, Codename: codename})
		return err
	}},
	{name: "group create", container: "group_id", call: func(ctx context.Context, c *gitlab.Client, id toolutil.StringOrInt, codename string) error {
		_, err := CreateGroup(ctx, c, GroupCreateInput{GroupID: id, Codename: codename})
		return err
	}},
	{name: "project update", container: "project_id", call: func(ctx context.Context, c *gitlab.Client, id toolutil.StringOrInt, codename string) error {
		_, err := UpdateProject(ctx, c, ProjectUpdateInput{ProjectID: id, Codename: codename, Label: new("x")})
		return err
	}},
	{name: "group update", container: "group_id", call: func(ctx context.Context, c *gitlab.Client, id toolutil.StringOrInt, codename string) error {
		_, err := UpdateGroup(ctx, c, GroupUpdateInput{GroupID: id, Codename: codename, Label: new("x")})
		return err
	}},
	{name: "project delete", container: "project_id", call: func(ctx context.Context, c *gitlab.Client, id toolutil.StringOrInt, codename string) error {
		return DeleteProject(ctx, c, ProjectGetInput{ProjectID: id, Codename: codename})
	}},
	{name: "group delete", container: "group_id", call: func(ctx context.Context, c *gitlab.Client, id toolutil.StringOrInt, codename string) error {
		return DeleteGroup(ctx, c, GroupGetInput{GroupID: id, Codename: codename})
	}},
}

// TestDistribution_NamedActions_RefuseBeforeAnyRequest holds every action
// that names a distribution to refusing a missing container, a blank codename
// and a context that already ended without sending anything.
func TestDistribution_NamedActions_RefuseBeforeAnyRequest(t *testing.T) {
	for _, tt := range namedCalls {
		t.Run(tt.name+" without a container", func(t *testing.T) {
			err := tt.call(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), "", "sid")
			if err == nil || !strings.Contains(err.Error(), tt.container) {
				t.Fatalf("error = %v, want one naming %q", err, tt.container)
			}
		})
		t.Run(tt.name+" with a blank codename", func(t *testing.T) {
			err := tt.call(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), "42", " ")
			if err == nil || !strings.Contains(err.Error(), paramCodename) {
				t.Fatalf("error = %v, want one naming %q", err, paramCodename)
			}
		})
		t.Run(tt.name+" after the context ended", func(t *testing.T) {
			err := tt.call(testutil.CancelledCtx(t), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), "42", "sid")
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestDistribution_RequestThatCannotBeBuilt_ReturnsTheError holds each kind
// of request, the list, a JSON answer, the key and the delete, to the failure
// that refuses it before it is sent.
func TestDistribution_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	const sidPath = "/api/v4/projects/42/debian_distributions/sid"
	tests := []struct {
		name         string
		method, path string
		call         func(context.Context, *gitlab.Client) error
	}{
		{name: "list", method: http.MethodGet, path: "/api/v4/projects/42/debian_distributions", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListProject(ctx, c, ProjectListInput{ProjectID: "42"})
			return err
		}},
		{name: "update", method: http.MethodPut, path: sidPath, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateProject(ctx, c, ProjectUpdateInput{ProjectID: "42", Codename: "sid", Label: new("x")})
			return err
		}},
		{name: "key", method: http.MethodGet, path: sidPath + "/key.asc", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := KeyProject(ctx, c, ProjectGetInput{ProjectID: "42", Codename: "sid"})
			return err
		}},
		{name: "delete", method: http.MethodDelete, path: sidPath, call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteProject(ctx, c, ProjectGetInput{ProjectID: "42", Codename: "sid"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			refused.AssertOnly(t, tt.call(t.Context(), client), tt.method, tt.path)
		})
	}
}

// TestDistribution_Unauthorized_NamesTheTokenKindOnlyInABearerSession holds a
// 401 to the hint that the routes take no OAuth access token only in a session
// that sends one: a personal access token refused with 401 is a token GitLab
// does not accept, whatever its kind, and a 404 to an OAuth session is about
// the feature flag as it is to any other.
func TestDistribution_Unauthorized_NamesTheTokenKindOnlyInABearerSession(t *testing.T) {
	answering := func(status int) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, status, `{"message":"refused"}`)
		})
	}
	tests := []struct {
		name     string
		client   *gitlab.Client
		wantHint bool
	}{
		{name: "OAuth session, 401", client: testutil.NewOAuthTestClient(t, answering(http.StatusUnauthorized)), wantHint: true},
		{name: "OAuth session, 404", client: testutil.NewOAuthTestClient(t, answering(http.StatusNotFound))},
		{name: "personal access token, 401", client: testutil.NewTestClient(t, answering(http.StatusUnauthorized))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := GetProject(t.Context(), tt.client, ProjectGetInput{ProjectID: "42", Codename: "sid"})
			if err == nil {
				t.Fatal("error = nil, want the refusal reported")
			}
			if got := strings.Contains(err.Error(), hintUnauthorized); got != tt.wantHint {
				t.Errorf("error = %v, names the token kind = %t, want %t", err, got, tt.wantHint)
			}
		})
	}
}

// TestActionSpecs_EveryAction_DeclaresItsMetadata holds the twelve specs to
// their names, to an individual tool and an owner of their own, and to a
// usage, aliases, related actions and a description each.
func TestActionSpecs_EveryAction_DeclaresItsMetadata(t *testing.T) {
	wantTools := map[string]string{
		nameList: toolList, nameGet: toolGet, nameKeyGet: toolKeyGet, nameCreate: toolCreate, nameUpdate: toolUpdate, nameDelete: toolDelete,
		nameGroupList: toolGroupList, nameGroupGet: toolGroupGet, nameGroupKeyGet: toolGroupKeyGet,
		nameGroupCreate: toolGroupCreate, nameGroupUpdate: toolGroupUpdate, nameGroupDelete: toolGroupDelete,
	}
	specs := ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))
	if len(specs) != len(wantTools) {
		t.Fatalf("len(ActionSpecs()) = %d, want %d", len(specs), len(wantTools))
	}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			if want := wantTools[spec.Name]; want == "" || spec.IndividualTool.Name != want {
				t.Errorf("individual tool = %q, want %q", spec.IndividualTool.Name, want)
			}
			if spec.OwnerPackage != ownerPackage {
				t.Errorf("owner = %q, want %q", spec.OwnerPackage, ownerPackage)
			}
			if !strings.HasSuffix(spec.Usage, flagNote) || spec.IndividualTool.Description == "" {
				t.Errorf("usage = %q, description = %q, want both, the usage naming the feature flag", spec.Usage, spec.IndividualTool.Description)
			}
			if len(spec.Aliases) < 2 || spec.Aliases[0] != spec.IndividualTool.Name || len(spec.RelatedActions) == 0 {
				t.Errorf("aliases = %q, related = %q, want the tool's name first and at least one of each", spec.Aliases, spec.RelatedActions)
			}
		})
	}
}

// TestDistribution_CarriesTheCallersContext holds each kind of request, the
// list, a JSON answer, the key and the delete, to the handler's context.
func TestDistribution_CarriesTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListProject(ctx, c, ProjectListInput{ProjectID: "42"})
			return err
		}},
		{name: "update", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateGroup(ctx, c, GroupUpdateInput{GroupID: "7", Codename: "sid"})
			return err
		}},
		{name: "key", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := KeyGroup(ctx, c, GroupGetInput{GroupID: "7", Codename: "sid"})
			return err
		}},
		{name: "delete", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteProject(ctx, c, ProjectGetInput{ProjectID: "42", Codename: "sid"})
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
