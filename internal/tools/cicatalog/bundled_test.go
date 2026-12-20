// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// bundled_test.go covers the reads of the bundled catalog components: the
// query each sends, the answer it decodes, the keyset page it follows, the
// refusals before and after sending, the context, the specs and the Markdown.
package cicatalog

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// bundledListRoute is where the bundled component list is sent.
const bundledListRoute = "/api/v4/ci/catalog/bundled_components"

// sastRow is one bundled component as GitLab renders it, without its closing
// brace, so that the read of one can add the spec and the content.
const sastRow = `{"server_fqdn":"gitlab.com","full_path":"components/sast","semver":"1.2.0","name":"sast","file_sha256":"ed7002"`

// bundledVersion names the version every case reads.
var bundledVersion = BundledVersionGetInput{ServerFQDN: "gitlab.com", FullPath: "components/sast", Semver: "1.2.0"}

// TestBundledComponentList_KeysetPage_FollowsTheNextPageToken reads the list
// to its end through the next_page_token it publishes.
func TestBundledComponentList_KeysetPage_FollowsTheNextPageToken(t *testing.T) {
	listing := &testutil.KeysetListing{
		Path: bundledListRoute, Param: "cursor", Value: "eyJpZCI6IjEifQ",
		First:  `[` + sastRow + `}]`,
		Second: `[` + sastRow + `}]`,
	}
	client := testutil.NewTestClient(t, listing)
	testutil.FollowKeyset(t, listing, func(token string) (testutil.KeysetPage, error) {
		out, err := BundledComponentList(t.Context(), client, BundledComponentListInput{PerPage: 1, PageToken: token})
		return testutil.KeysetPage{Token: out.Pagination.NextPageToken, HasMore: out.Pagination.HasMore, Rows: len(out.Components)}, err
	})
	if got := listing.Queries()[0].Get("per_page"); got != "1" {
		t.Errorf("per_page = %q, want 1", got)
	}
}

// TestBundledReads_SendTheirQueryAndDecodeTheAnswer holds each read to its
// route, the query GitLab requires and every field it answers.
func TestBundledReads_SendTheirQueryAndDecodeTheAnswer(t *testing.T) {
	sast := BundledComponent{ServerFQDN: "gitlab.com", FullPath: "components/sast", Semver: "1.2.0", Name: "sast", FileSHA256: "ed7002"}
	version := url.Values{"server_fqdn": {"gitlab.com"}, "full_path": {"components/sast"}, "semver": {"1.2.0"}}
	component := url.Values{"server_fqdn": {"gitlab.com"}, "full_path": {"components/sast"}, "semver": {"1.2.0"}, "name": {"sast"}}
	tests := []struct {
		name, path, answer string
		query              url.Values
		call               func(*gitlabclient.Client) (any, error)
		want               any
	}{
		{
			name: "a bare cursor", path: bundledListRoute, answer: `null`,
			query: url.Values{"pagination": {"keyset"}, "cursor": {"abc"}, "order_by": {"id"}, "sort": {"asc"}},
			call: func(c *gitlabclient.Client) (any, error) {
				out, err := BundledComponentList(t.Context(), c, BundledComponentListInput{OrderBy: "id", Sort: "asc", PageToken: "abc"})
				return out.Components, err
			},
			want: []BundledComponent{},
		},
		{
			name: "a component", path: bundledListRoute + "/component", query: component,
			answer: sastRow + `,"spec":{"inputs":{"stage":{"default":"test"}}},"content":"{\"format_version\":1}"}`,
			call: func(c *gitlabclient.Client) (any, error) {
				return BundledComponentGet(t.Context(), c, BundledComponentGetInput{BundledVersionGetInput: bundledVersion, Name: "sast"})
			},
			want: BundledComponentOutput{
				BundledComponent: sast,
				Spec:             map[string]any{"inputs": map[string]any{"stage": map[string]any{"default": "test"}}},
				Content:          `{"format_version":1}`,
			},
		},
		{
			name: "a version", path: bundledListRoute + "/version", query: version,
			answer: `{"server_fqdn":"gitlab.com","full_path":"components/sast","name":"SAST","description":"Static analysis","semver":"1.2.0","released_at":"2026-11-18T12:00:00Z","readme":"# SAST"}`,
			call:   func(c *gitlabclient.Client) (any, error) { return BundledVersionGet(t.Context(), c, bundledVersion) },
			want: BundledVersionOutput{
				ServerFQDN: "gitlab.com", FullPath: "components/sast", Name: "SAST", Description: "Static analysis",
				Semver: "1.2.0", ReleasedAt: "2026-11-18T12:00:00Z", Readme: "# SAST",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var path string
			var query url.Values
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path, query = r.URL.Path, r.URL.Query()
				testutil.RespondJSON(w, http.StatusOK, tt.answer)
			}))
			got, err := tt.call(client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if path != tt.path || !reflect.DeepEqual(query, tt.query) {
				t.Errorf("sent %s?%v, want %s?%v", path, query, tt.path, tt.query)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("answer = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestBundledReads_MissingInput_SendsNothing verifies each read by name
// refuses a missing value before any request, naming it.
func TestBundledReads_MissingInput_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	tests := []struct {
		missing string
		input   BundledVersionGetInput
	}{
		{"server_fqdn", BundledVersionGetInput{FullPath: "components/sast", Semver: "1.2.0"}},
		{"full_path", BundledVersionGetInput{ServerFQDN: "gitlab.com", Semver: "1.2.0"}},
		{"semver", BundledVersionGetInput{ServerFQDN: "gitlab.com", FullPath: "components/sast"}},
		{"name", bundledVersion},
	}
	for _, tt := range tests {
		t.Run(tt.missing, func(t *testing.T) {
			_, err := BundledComponentGet(t.Context(), client, BundledComponentGetInput{BundledVersionGetInput: tt.input})
			if err == nil || !strings.Contains(err.Error(), tt.missing) {
				t.Errorf("component error = %v, want it to name %s", err, tt.missing)
			}
			if tt.missing == "name" {
				return
			}
			_, err = BundledVersionGet(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.missing) {
				t.Errorf("version error = %v, want it to name %s", err, tt.missing)
			}
		})
	}
}

// bundledCalls runs each read of the bundled components.
var bundledCalls = map[string]func(context.Context, *gitlabclient.Client) error{
	"list": func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := BundledComponentList(ctx, c, BundledComponentListInput{})
		return err
	},
	"component": func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := BundledComponentGet(ctx, c, BundledComponentGetInput{BundledVersionGetInput: bundledVersion, Name: "sast"})
		return err
	},
	"version": func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := BundledVersionGet(ctx, c, bundledVersion)
		return err
	},
}

// TestBundledReads_Refusals_SayWhatToDo holds what each read says about a 404
// and a 429, and that a request GitLab never took is an error.
func TestBundledReads_Refusals_SayWhatToDo(t *testing.T) {
	notFound := map[string]string{"list": "since 19.7", "component": actionBundledComponentList, "version": actionBundledComponentList}
	for name, call := range bundledCalls {
		for status, want := range map[int]string{http.StatusNotFound: notFound[name], http.StatusTooManyRequests: "Wait before asking again"} {
			t.Run(name+" "+http.StatusText(status), func(t *testing.T) {
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, status, `{"message":"refused"}`)
				}))
				if err := call(t.Context(), client); err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to say %q", err, want)
				}
			})
		}
	}
	t.Run("a page token that carries a credential", func(t *testing.T) {
		client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
		_, err := BundledComponentList(t.Context(), client, BundledComponentListInput{PageToken: "https://gitlab.example.com" + bundledListRoute + "?sudo=root"})
		if err == nil || !strings.Contains(err.Error(), "sudo") {
			t.Errorf("error = %v, want the page_token refused", err)
		}
	})
}

// TestBundledReads_CarryTheHandlersContext proves each request carries the
// caller's context.
func TestBundledReads_CarryTheHandlersContext(t *testing.T) {
	for name, call := range bundledCalls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `null`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestActionSpecs_BundledReads_AreReadOnlyREST holds the three specs to reads
// that carry no graphql tag, and runs each through its route.
func TestActionSpecs_BundledReads_AreReadOnlyREST(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == bundledListRoute {
			testutil.RespondJSON(w, http.StatusOK, `[`+sastRow+`}]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, sastRow+`}`)
	}))
	specs := map[string]toolutil.ActionSpec{}
	for _, spec := range ActionSpecs(client) {
		specs[spec.IndividualTool.Name] = spec
	}
	args := map[string]any{"server_fqdn": "gitlab.com", "full_path": "components/sast", "semver": "1.2.0", "name": "sast"}
	tests := map[string]map[string]any{
		toolBundledComponentList: {"per_page": 5},
		toolBundledComponentGet:  args,
		toolBundledVersionGet:    {"server_fqdn": "gitlab.com", "full_path": "components/sast", "semver": "1.2.0"},
	}
	for tool, params := range tests {
		t.Run(tool, func(t *testing.T) {
			spec := specs[tool]
			assertNonGenericMeta(t, tool, spec)
			if !spec.ReadOnly || strings.Contains(strings.Join(spec.Tags, ","), "graphql") {
				t.Errorf("spec = %+v, want a read-only REST action", spec)
			}
			if result, err := spec.Route.Handler(t.Context(), params); err != nil || result == nil {
				t.Errorf("Route.Handler = %v, %v, want an answer", result, err)
			}
		})
	}
}

// TestFormatBundled_RendersEachAnswer verifies the table, the two cards and
// the empty list, with GitLab's text escaped.
func TestFormatBundled_RendersEachAnswer(t *testing.T) {
	row := BundledComponent{ServerFQDN: "gitlab.com", FullPath: "components/sast", Semver: "1.2.0", Name: "sast|x", FileSHA256: "ed7002"}
	tests := []struct {
		name string
		out  any
		want []string
	}{
		{"empty", BundledComponentListOutput{}, []string{"No bundled catalog components"}},
		{"list", BundledComponentListOutput{Components: []BundledComponent{row}}, []string{"| sast&#124;x | components/sast | 1.2.0 | gitlab.com | `ed7002` |", actionBundledComponentGet}},
		{"component", BundledComponentOutput{BundledComponent: row, Content: "a ``` b"}, []string{"sast|x", "`ed7002`", "````\na ``` b\n````", actionBundledVersionGet}},
		{"version", BundledVersionOutput{Name: "SAST", Semver: "1.2.0", FullPath: "components/sast", Description: "Static analysis", Readme: "# SAST"}, []string{"SAST 1.2.0", "Static analysis", "# SAST", actionBundledComponentList}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := toolutil.MarkdownForResult(tt.out)
			if result == nil || len(result.Content) != 1 {
				t.Fatalf("MarkdownForResult = %+v, want one block", result)
			}
			block, ok := result.Content[0].(*mcp.TextContent)
			if !ok {
				t.Fatalf("content = %T, want text", result.Content[0])
			}
			md := block.Text
			for _, want := range tt.want {
				if !strings.Contains(md, want) {
					t.Errorf("markdown lacks %q:\n%s", want, md)
				}
			}
		})
	}
}
