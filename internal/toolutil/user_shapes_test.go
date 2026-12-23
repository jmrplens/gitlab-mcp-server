// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestNewCustomAttributeOutputs pins the custom-attribute conversion:
// nil/empty and all-nil inputs return nil, nil elements are skipped, and
// populated entries mirror key and value.
func TestNewCustomAttributeOutputs(t *testing.T) {
	if got := NewCustomAttributeOutputs(nil); got != nil {
		t.Fatalf("NewCustomAttributeOutputs(nil) = %+v, want nil", got)
	}
	if got := NewCustomAttributeOutputs([]*gl.CustomAttribute{nil, nil}); got != nil {
		t.Fatalf("NewCustomAttributeOutputs(all nil) = %+v, want nil", got)
	}

	got := NewCustomAttributeOutputs([]*gl.CustomAttribute{
		{Key: "department", Value: "platform"},
		nil,
		{Key: "location", Value: "remote"},
	})
	if len(got) != 2 || got[0].Key != "department" || got[1].Value != "remote" {
		t.Errorf("NewCustomAttributeOutputs = %+v, want 2 mirrored entries", got)
	}
}

// TestNewUserRefOutput pins the user-resource reference conversion: nil-on-nil
// and every UserBasic field, with gl.BasicUser's created_at, which UserBasic
// never sends, left off the JSON.
func TestNewUserRefOutput(t *testing.T) {
	if got := NewUserRefOutput(nil); got != nil {
		t.Fatalf("NewUserRefOutput(nil) = %+v, want nil", got)
	}

	created := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	got := NewUserRefOutput(&gl.BasicUser{
		ID: 8, Username: "jdoe", Name: "John Doe", State: "active",
		AvatarURL: "https://example.com/a.png", WebURL: "https://example.com/jdoe",
		CreatedAt: &created,
	})
	want := UserRefOutput{
		ID: 8, Username: "jdoe", Name: "John Doe", State: "active",
		AvatarURL: "https://example.com/a.png", WebURL: "https://example.com/jdoe",
	}
	if got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("NewUserRefOutput = %+v, want %+v", got, want)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), "created_at") {
		t.Errorf("NewUserRefOutput JSON = %s, want no created_at", raw)
	}
}

// TestNewUserCoreOutputs pins the GraphQL UserCore conversion: nil-on-nil,
// nil elements skipped, every field including the RFC3339 created_at the
// UserCoreBasic fragment selects, and nil when no user remains.
func TestNewUserCoreOutputs(t *testing.T) {
	if got := NewUserCoreOutput(nil); got != nil {
		t.Fatalf("NewUserCoreOutput(nil) = %+v, want nil", got)
	}
	created := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	got := NewUserCoreOutputs([]*gl.BasicUser{nil, {
		ID: 8, Username: "jdoe", Name: "John Doe", State: "active",
		AvatarURL: "https://example.com/a.png", WebURL: "https://example.com/jdoe",
		CreatedAt: &created,
	}})
	want := UserCoreOutput{
		ID: 8, Username: "jdoe", Name: "John Doe", State: "active",
		AvatarURL: "https://example.com/a.png", WebURL: "https://example.com/jdoe",
		CreatedAt: "2026-03-04T05:06:07Z",
	}
	if len(got) != 1 || *got[0] != want {
		t.Fatalf("NewUserCoreOutputs = %+v, want [%+v]", got, want)
	}
	if none := NewUserCoreOutputs([]*gl.BasicUser{nil}); none != nil {
		t.Errorf("NewUserCoreOutputs(nil elements) = %+v, want nil", none)
	}
}

// TestResolveProjectWebURLs pins the URL resolution helper: zero IDs are
// skipped, duplicate IDs are fetched once, lookup failures yield an empty
// URL, and successful lookups map to the project's web_url.
func TestResolveProjectWebURLs(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if strings.Contains(r.URL.Path, "/projects/10") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":10,"web_url":"https://gitlab.example.com/group/project"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client, err := gl.NewClient("test-token", gl.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatalf("gl.NewClient: %v", err)
	}

	urls := ResolveProjectWebURLs(context.Background(), client.Projects, []int64{0, 10, 10, 404})
	if got := urls[10]; got != "https://gitlab.example.com/group/project" {
		t.Errorf("urls[10] = %q, want the project web_url", got)
	}
	if got, ok := urls[404]; !ok || got != "" {
		t.Errorf("urls[404] = %q (present=%v), want empty entry for failed lookup", got, ok)
	}
	if _, ok := urls[0]; ok {
		t.Error("urls[0] present, want zero IDs skipped")
	}
	if calls != 2 {
		t.Errorf("API calls = %d, want 2 (duplicate ID fetched once)", calls)
	}
}

// TestResolveProjectWebURLs_ABodyThatDecodesToNoProjectIsNotDereferenced
// verifies the second half of the lookup guard: a call that returned no error
// and no project.
//
// client-go decodes a 200 straight into the pointer it hands back, so a body of
// JSON null leaves that pointer nil while the error stays nil. The failure case
// beside it (a 404, which returns an error) never produces that pair, so only
// this shape says the project is not read before it is known to exist. The
// entry is still recorded with an empty URL, which is what keeps the caller
// from asking again for a project that answered nothing.
func TestResolveProjectWebURLs_ABodyThatDecodesToNoProjectIsNotDereferenced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`null`))
	}))
	defer srv.Close()

	client, err := gl.NewClient("test-token", gl.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatalf("gl.NewClient: %v", err)
	}

	urls := ResolveProjectWebURLs(context.Background(), client.Projects, []int64{11})
	if got, ok := urls[11]; !ok || got != "" {
		t.Errorf("urls[11] = %q (present=%v), want an empty entry for a project that decoded to nothing", got, ok)
	}
}

// TestNewPersonalTokenOutput pins the personal-access-token conversion:
// identity fields mirror the SDK struct, created/last-used format as RFC3339,
// expiry as an ISO date, and absent timestamps stay empty.
func TestNewPersonalTokenOutput(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	expires := gl.ISOTime(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	got := NewPersonalTokenOutput(&gl.PersonalAccessToken{
		ID: 7, Name: "ci-token", Active: true, Token: "glpat-x",
		Scopes: []string{"api"}, Revoked: false, Description: "ci", UserID: 42,
		CreatedAt: &created, ExpiresAt: &expires, LastUsedIPs: []string{"192.0.2.10"},
		GranularScopes: []*gl.GranularScope{{Access: gl.GranularScopeAccessPersonalProjects, Permissions: []string{"read_job"}, ProjectID: new(int64(3))}},
	}, TokenExtra{Granular: true})
	if got.ID != 7 || got.Name != "ci-token" || !got.Active || got.Token != "glpat-x" ||
		len(got.Scopes) != 1 || got.UserID != 42 {
		t.Errorf("NewPersonalTokenOutput identity fields = %+v, want mirror", got)
	}
	if len(got.GranularScopes) != 1 || got.GranularScopes[0].ProjectID != 3 || got.GranularScopes[0].Access != "personal_projects" {
		t.Errorf("NewPersonalTokenOutput granular scopes = %+v, want the SDK's one scope", got.GranularScopes)
	}
	if len(got.LastUsedIPs) != 1 || got.LastUsedIPs[0] != "192.0.2.10" {
		t.Errorf("NewPersonalTokenOutput last used IPs = %v, want the SDK's one address", got.LastUsedIPs)
	}
	if !got.Granular {
		t.Error("NewPersonalTokenOutput granular = false, want the flag the capture read")
	}
	if got.CreatedAt != created.Format(time.RFC3339) {
		t.Errorf("CreatedAt = %q, want RFC3339", got.CreatedAt)
	}
	if got.ExpiresAt != "2026-12-01" {
		t.Errorf("ExpiresAt = %q, want 2026-12-01", got.ExpiresAt)
	}
	if got.LastUsedAt != "" {
		t.Errorf("LastUsedAt = %q, want empty for nil source", got.LastUsedAt)
	}
	used := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	if withUse := NewPersonalTokenOutput(&gl.PersonalAccessToken{LastUsedAt: &used}, TokenExtra{}); withUse.LastUsedAt != used.Format(time.RFC3339) {
		t.Errorf("LastUsedAt = %q, want RFC3339 for a token that has been used", withUse.LastUsedAt)
	}
}

// TestNewTokenGranularScopes_ConvertsTheSDKScopes verifies the conversion of
// the granular scopes client-go decodes: none is nil, a nil entry is skipped,
// and each id is read when present and zero when absent.
func TestNewTokenGranularScopes_ConvertsTheSDKScopes(t *testing.T) {
	if got := NewTokenGranularScopes(nil); got != nil {
		t.Errorf("NewTokenGranularScopes(nil) = %+v, want nil", got)
	}
	got := NewTokenGranularScopes([]*gl.GranularScope{
		nil,
		{Access: gl.GranularScopeAccessSelectedMemberships, Permissions: []string{"read_project"}, GroupID: new(int64(5))},
		{Access: gl.GranularScopeAccessUser, Permissions: []string{"read_user"}},
	})
	want := []TokenGranularScopeOutput{
		{Access: "selected_memberships", Permissions: []string{"read_project"}, GroupID: 5},
		{Access: "user", Permissions: []string{"read_user"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("NewTokenGranularScopes() = %+v, want %+v", got, want)
	}
}
