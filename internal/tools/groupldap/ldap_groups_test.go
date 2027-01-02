// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// ldap_groups_test.go covers the delete of a group LDAP link by its common
// name and the two listings of the directory's LDAP groups: the route each
// sends, what it publishes, the refusals before any request, the hints
// GitLab's refusals carry and the context each request carries.
package groupldap

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// sentRequest is what one request carried.
type sentRequest struct {
	method, path, query string
}

// ldapClient answers every request with status and body and stores what
// the request carried.
func ldapClient(t *testing.T, status int, body string, got *atomic.Value) *gitlab.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(sentRequest{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery})
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestDeleteByCN_SendsTheCommonNameInThePath holds the delete to its route,
// the common name escaped as one segment.
func TestDeleteByCN_SendsTheCommonNameInThePath(t *testing.T) {
	var got atomic.Value
	if err := DeleteByCN(t.Context(), ldapClient(t, http.StatusNoContent, "", &got), DeleteByCNInput{GroupID: "7", CN: "dev ops"}); err != nil {
		t.Fatalf("error: %v", err)
	}
	if sent := got.Load().(sentRequest); sent.method != http.MethodDelete || sent.path != "/api/v4/groups/7/ldap_group_links/dev%20ops" {
		t.Errorf("request = %+v", sent)
	}
}

// TestListLDAPGroups_Routes_SendTheSearchAndPublishTheGroups holds both
// listings to their route and query and to the groups GitLab answered.
func TestListLDAPGroups_Routes_SendTheSearchAndPublishTheGroups(t *testing.T) {
	tests := []struct {
		name         string
		call         func(context.Context, *gitlab.Client) (LDAPGroupsOutput, error)
		path         string
		wantProvider string
	}{
		{name: "every provider", call: func(ctx context.Context, c *gitlab.Client) (LDAPGroupsOutput, error) {
			return ListLDAPGroups(ctx, c, LDAPGroupsInput{Search: "dev"})
		}, path: "/api/v4/ldap/groups"},
		{name: "one provider", call: func(ctx context.Context, c *gitlab.Client) (LDAPGroupsOutput, error) {
			return ListLDAPGroupsForProvider(ctx, c, LDAPGroupsForProviderInput{Provider: "ldap main", Search: "dev"})
		}, path: "/api/v4/ldap/ldap%20main/groups", wantProvider: "ldap main"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			out, err := tt.call(t.Context(), ldapClient(t, http.StatusOK, `[{"cn":"developers"},{"cn":"devops"}]`, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(sentRequest); sent.path != tt.path || sent.query != "search=dev" {
				t.Errorf("request = %+v, want %s?search=dev", sent, tt.path)
			}
			if len(out.Groups) != 2 || out.Groups[1].CN != "devops" || out.Provider != tt.wantProvider {
				t.Errorf("output = %+v", out)
			}
		})
	}
}

// TestListLDAPGroups_EmptyAnswer_PublishesAnEmptyList holds an answer
// without groups to an empty list rather than a null one.
func TestListLDAPGroups_EmptyAnswer_PublishesAnEmptyList(t *testing.T) {
	var got atomic.Value
	out, err := ListLDAPGroups(t.Context(), ldapClient(t, http.StatusOK, `null`, &got), LDAPGroupsInput{})
	if err != nil || out.Groups == nil || len(out.Groups) != 0 {
		t.Errorf("output = %+v, %v; want an empty list", out, err)
	}
}

// TestLDAPGroups_InvalidInput_IsRefusedBeforeAnyRequest holds every refusal
// the handlers make themselves to sending nothing.
func TestLDAPGroups_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
		want string
	}{
		{name: "delete without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteByCN(ctx, c, DeleteByCNInput{CN: "dev"})
		}, want: paramLDAPGroupID},
		{name: "delete without a cn", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteByCN(ctx, c, DeleteByCNInput{GroupID: "7", CN: " "})
		}, want: paramLDAPCN},
		{name: "provider listing without a provider", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListLDAPGroupsForProvider(ctx, c, LDAPGroupsForProviderInput{})
			return err
		}, want: paramLDAPProvider},
		{name: "provider listing with a dot segment", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListLDAPGroupsForProvider(ctx, c, LDAPGroupsForProviderInput{Provider: ".."})
			return err
		}, want: paramLDAPProvider + ` has the segment ".."`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
			if requests.Load() != 0 {
				t.Errorf("sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestLDAPGroups_Refusals_CarryTheHint holds GitLab's refusals to the hint
// that names what each route needs.
func TestLDAPGroups_Refusals_CarryTheHint(t *testing.T) {
	tests := []struct {
		name   string
		status int
		call   func(context.Context, *gitlab.Client) error
		want   []string
	}{
		{name: "no LDAP server", status: http.StatusInternalServerError, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListLDAPGroups(ctx, c, LDAPGroupsInput{})
			return err
		}, want: []string{"fails with 500 when the instance configures no LDAP server", "administrator access", "allow_group_owners_to_manage_ldap"}},
		{name: "an unknown provider", status: http.StatusInternalServerError, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListLDAPGroupsForProvider(ctx, c, LDAPGroupsForProviderInput{Provider: "nope"})
			return err
		}, want: []string{"no provider of that name"}},
		{name: "an instance that does not mount the routes", status: http.StatusNotFound, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListLDAPGroups(ctx, c, LDAPGroupsInput{})
			return err
		}, want: []string{"does not serve the LDAP API", "administrator access"}},
		{name: "not an administrator", status: http.StatusForbidden, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListLDAPGroupsForProvider(ctx, c, LDAPGroupsForProviderInput{Provider: "ldapmain"})
			return err
		}, want: []string{"administrator access"}},
		{name: "an unknown link", status: http.StatusNotFound, call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteByCN(ctx, c, DeleteByCNInput{GroupID: "7", CN: "dev"})
		}, want: []string{"group.ldap_link_list", "group.ldap_link_delete"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), ldapClient(t, tt.status, `{"message":"refused"}`, &got))
			for _, want := range tt.want {
				t.Run(want, func(t *testing.T) {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("error = %v, want one carrying %q", err, want)
					}
				})
			}
		})
	}
}

// TestLDAPGroups_RateLimited_CarriesNoHint verifies that an answer that says
// nothing of the LDAP configuration or of the caller's role says neither.
func TestLDAPGroups_RateLimited_CarriesNoHint(t *testing.T) {
	var got atomic.Value
	_, err := ListLDAPGroups(t.Context(), ldapClient(t, http.StatusTooManyRequests, `{"message":"Retry later"}`, &got), LDAPGroupsInput{})
	if err == nil || !strings.Contains(err.Error(), "Retry later") || strings.Contains(err.Error(), "Suggestion") {
		t.Errorf("error = %v, want GitLab's message and no hint", err)
	}
}

// TestLDAPGroups_CarryTheCallersContext holds each request to the
// handler's context.
func TestLDAPGroups_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "delete by cn", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteByCN(ctx, c, DeleteByCNInput{GroupID: "7", CN: "dev"})
		}},
		{name: "list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListLDAPGroups(ctx, c, LDAPGroupsInput{})
			return err
		}},
		{name: "list for provider", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListLDAPGroupsForProvider(ctx, c, LDAPGroupsForProviderInput{Provider: "ldapmain"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `[]`)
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

// TestListLDAPGroups_RequestNotBuilt_EndsTheListing verifies a request
// client-go does not build ends either listing with that error under the
// listing's name, and is the only one asked for.
func TestListLDAPGroups_RequestNotBuilt_EndsTheListing(t *testing.T) {
	tests := []struct {
		op, path string
		call     func(context.Context, *gitlab.Client) error
	}{
		{op: opListLDAPGroups, path: "/api/v4/ldap/groups", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListLDAPGroups(ctx, c, LDAPGroupsInput{})
			return err
		}},
		{op: opListLDAPGroupsByProv, path: "/api/v4/ldap/ldapmain/groups", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListLDAPGroupsForProvider(ctx, c, LDAPGroupsForProviderInput{Provider: "ldapmain"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, http.MethodGet, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want it under %q", err, tt.op)
			}
		})
	}
}

// TestFormatLDAPGroupsMarkdown covers the table of common names, its
// escaping, the provider in the heading and the empty listing.
func TestFormatLDAPGroupsMarkdown(t *testing.T) {
	if got := FormatLDAPGroupsMarkdown(LDAPGroupsOutput{}); !strings.Contains(got, "No LDAP groups") {
		t.Errorf("empty listing = %q", got)
	}
	got := FormatLDAPGroupsMarkdown(LDAPGroupsOutput{Provider: "ldapmain", Groups: []LDAPGroupOutput{{CN: "dev|ops"}}})
	for _, want := range []string{"LDAP Groups of ldapmain", "dev&#124;ops", actionGroupLDAPLinkAdd} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("table lacks %q:\n%s", want, got)
			}
		})
	}
	unnamed := FormatLDAPGroupsMarkdown(LDAPGroupsOutput{Groups: []LDAPGroupOutput{{CN: "dev"}}})
	if !strings.Contains(unnamed, "## LDAP Groups (") {
		t.Errorf("heading of a listing that named no provider is not the bare title:\n%s", unnamed)
	}
	escaped := FormatLDAPGroupsMarkdown(LDAPGroupsOutput{Provider: "<ldap>[main]", Groups: []LDAPGroupOutput{{CN: "dev"}}})
	if !strings.Contains(escaped, "## LDAP Groups of &lt;ldap>&#91;main] (") {
		t.Errorf("heading does not carry the provider escaped once:\n%s", escaped)
	}
}
