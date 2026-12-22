// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// keys_test.go contains unit tests for the SSH key MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package keys

import (
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestGetKeyWithUser_Success pins the whole Output a by-ID lookup builds, from
// an answer in which no two values agree, so a field taken from its neighbor
// is visible. Two pairs here have nothing to tell them apart otherwise: the
// title and the public key are both strings off the key, and the owning user's
// ID sits beside the key's own. Checking the ID and the username alone left
// both pairs free to trade places, and crossing either kept the suite green.
func TestGetKeyWithUser_Success(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/keys/42" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		testutil.RespondJSON(w, http.StatusOK,
			`{"id":42,"title":"My Key","key":"ssh-rsa AAAA...","created_at":"2026-01-01T00:00:00Z","user":{"id":7,"username":"admin","name":"Root Admin"}}`)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := GetKeyWithUser(t.Context(), client, GetByIDInput{KeyID: 42})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := Output{
		ID:        42,
		Title:     "My Key",
		Key:       "ssh-rsa AAAA...",
		CreatedAt: "2026-01-01T00:00:00Z",
		User:      UserOutput{ID: 7, Username: "admin", Name: "Root Admin"},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("GetKeyWithUser() = %+v, want %+v", out, want)
	}
}

// TestGetKeyWithUser_PublishesExpiryLastUseAndUsageType verifies a key
// carries the expiry, last use and usage type lib/api/entities/ssh_key.rb
// sends on every key, which client-go's Key decodes as of v3.19.0.
func TestGetKeyWithUser_PublishesExpiryLastUseAndUsageType(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":42,"title":"My Key","key":"ssh-rsa AAAA...","created_at":"2026-01-01T00:00:00Z",`+
			`"expires_at":"2026-05-05T00:00:00.000Z","last_used_at":"2026-04-07T00:00:00.000Z","usage_type":"auth_and_signing",`+
			`"user":{"id":1,"username":"admin","name":"Admin"}}`)
	}))

	out, err := GetKeyWithUser(t.Context(), client, GetByIDInput{KeyID: 42})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.ExpiresAt != "2026-05-05T00:00:00Z" || out.LastUsedAt != "2026-04-07T00:00:00Z" || out.UsageType != "auth_and_signing" {
		t.Errorf("GetKeyWithUser() = %+v, want the expiry, last use and usage type GitLab sent", out)
	}
}

// TestHandlers_AnUnreadableKey_IsRefused verifies that both handlers refuse a
// key whose usage_type is not a string rather than publishing a half-filled
// one, attributed to the call that really ran. client-go models usage_type on
// its own Key as of v3.19.0, so its decoder is the one that refuses it.
//
// The shared assertion is a single substring test over both handlers, so it
// holds that each reported a decode failure and nothing about which handler
// the failure is blamed on. That left the two operation labels on this branch
// free to trade places: both errors would still name a decode failure, both
// cases would still pass, and a caller who asked for a key by ID would be
// told the fingerprint lookup was the call that could not read GitLab's
// answer. Each error is therefore kept and held to its own label afterwards.
func TestHandlers_AnUnreadableKey_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":42,"title":"My Key","key":"ssh-rsa AAAA...","usage_type":7,"user":{"id":1}}`)
	}))
	reported := make(map[string]error, 2)
	testutil.AssertUnreadableBodyRefused(t, []testutil.CapturedCase{
		{Name: "by id", Call: func() error {
			_, err := GetKeyWithUser(t.Context(), client, GetByIDInput{KeyID: 42})
			reported["key_get"] = err
			return err
		}},
		{Name: "by fingerprint", Call: func() error {
			_, err := GetKeyByFingerprint(t.Context(), client, GetByFingerprintInput{Fingerprint: "SHA256:abc123"})
			reported["key_get_by_fingerprint"] = err
			return err
		}},
	})
	for _, operation := range []string{"key_get", "key_get_by_fingerprint"} {
		t.Run(operation, func(t *testing.T) {
			err := reported[operation]
			if err == nil || !strings.HasPrefix(err.Error(), operation+": ") {
				t.Errorf("decode failure %v is not attributed to %s", err, operation)
			}
		})
	}
}

// TestGetKeyWithUser_MissingID asserts the handler refuses a key_id it was not
// given, names the field itself, attributes the refusal to its own operation,
// and never reaches GitLab.
//
// All four halves matter. The mock was a bare 200 with an empty body, so
// deleting the guard entirely left this green: GET /keys/0 came back
// undecodable and an error arrived either way. It proved an error existed, not
// that this handler produced it, and a model would have been answered about a
// malformed response instead of about the field it omitted.
//
// The operation label is asserted at its own position because it is a bare
// string the two handlers can exchange and still compile: a substring test
// cannot tell the label apart from the field name, and a caller who asked for
// a key by ID would be told "key_get_by_fingerprint" about a call it never
// made.
func TestGetKeyWithUser_MissingID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetKeyWithUser(t.Context(), client, GetByIDInput{})
	if err == nil {
		t.Fatal("expected error for missing key_id")
	}
	if !strings.HasPrefix(err.Error(), "key_get: ") {
		t.Errorf("error %q is not attributed to key_get", err)
	}
	if !strings.HasSuffix(err.Error(), "key_id is required") {
		t.Errorf("error %q does not name the missing field", err)
	}
}

// TestGetKeyByFingerprint_Success pins the whole Output of the fingerprint
// lookup, and the fingerprint it sent, against an answer whose values are all
// distinct. Both handlers share one converter, so the same crossings are
// reachable here; asserting only the ID left every other field of this route
// unread, and GitLab answers a fingerprint lookup with no creation time, which
// is what makes this the case that pins the empty-timestamp side.
func TestGetKeyByFingerprint_Success(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("fingerprint") != "SHA256:abc123" {
			t.Errorf("unexpected fingerprint param: %s", r.URL.Query().Get("fingerprint"))
		}
		testutil.RespondJSON(w, http.StatusOK,
			`{"id":10,"title":"Deploy Key","key":"ssh-rsa BBBB...","user":{"id":2,"username":"deploy-bot","name":"Deploy Service"}}`)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := GetKeyByFingerprint(t.Context(), client, GetByFingerprintInput{Fingerprint: "SHA256:abc123"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := Output{
		ID:    10,
		Title: "Deploy Key",
		Key:   "ssh-rsa BBBB...",
		User:  UserOutput{ID: 2, Username: "deploy-bot", Name: "Deploy Service"},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("GetKeyByFingerprint() = %+v, want %+v", out, want)
	}
}

// TestGetKeyByFingerprint_MissingFingerprint asserts the same of the other
// handler: it names the field, attributes the refusal to itself, and sends
// nothing. Its guard was equally free, and an empty fingerprint is worse than
// a missing key ID, since GET /keys with no fingerprint is a request GitLab
// may well answer.
//
// The field claim is pinned at the end of the message rather than anywhere in
// it because "key_get_by_fingerprint" contains "fingerprint" itself: a
// substring test was satisfied by the operation label alone, so a guard that
// had dropped the field name entirely, or named the other handler's field,
// still read as naming this one.
func TestGetKeyByFingerprint_MissingFingerprint(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetKeyByFingerprint(t.Context(), client, GetByFingerprintInput{})
	if err == nil {
		t.Fatal("expected error for missing fingerprint")
	}
	if !strings.HasPrefix(err.Error(), "key_get_by_fingerprint: ") {
		t.Errorf("error %q is not attributed to key_get_by_fingerprint", err)
	}
	if !strings.HasSuffix(err.Error(), "fingerprint is required") {
		t.Errorf("error %q does not name the missing field", err)
	}
}

// TestGetKeyWithUser_APIError asserts that a refusal GitLab produced is
// attributed to this action, by the operation label the error carries.
//
// The label is a bare string in each error branch, so the two handlers can
// exchange theirs and keep compiling; asserting only that an error came back
// let them. A model told "key_get_by_fingerprint failed" after asking for a
// key by ID is being told about a call it never made.
func TestGetKeyWithUser_APIError(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	client := testutil.NewTestClient(t, handler)

	_, err := GetKeyWithUser(t.Context(), client, GetByIDInput{KeyID: 99})
	if err == nil {
		t.Fatal("expected error for API error response")
	}
	if !strings.HasPrefix(err.Error(), "key_get:") {
		t.Errorf("error %q is not attributed to key_get", err)
	}
}

// TestGetKeyWithUser_NotFound_HintsAtTheKeyID asserts the corrective hint a
// 404 carries is the one that belongs to a lookup by ID.
//
// The hint is the only part of the answer a model can act on, and it is the
// other half of what the two handlers could exchange: crossing the two error
// branches handed a caller who searched by fingerprint advice about verifying
// a key_id it never supplied, and every test still passed. Only the 404 branch
// carries a hint at all, which is why it needs a case of its own beside the
// 403 above.
func TestGetKeyWithUser_NotFound_HintsAtTheKeyID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))

	_, err := GetKeyWithUser(t.Context(), client, GetByIDInput{KeyID: 99})
	if err == nil {
		t.Fatal("expected error for a key GitLab does not hold")
	}
	if !strings.Contains(err.Error(), "verify key_id") {
		t.Errorf("error %q does not hint at the key ID", err)
	}
}

// keyCardHints is the guidance section every SSH-key card ends with, naming
// the sibling lookup by its canonical catalog ID rather than by a tool name
// the serving surface may not register.
//
// The ID is taken from the constant the formatter itself reads rather than
// spelled out here. Spelled out, this line pinned "keys.key_get_by_fingerprint"
// across seven golden cards, and since the formatter said the same thing the
// tests were green on an ID no surface has ever registered. Whether that
// constant is itself a real action is a question this package cannot answer;
// keys_catalog_test.go puts it to the catalog.
const keyCardHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Use action '" + actionKeyGetByFingerprint + "' to look a key up by its fingerprint instead of its ID\n"

// TestFormatMarkdownString pins the whole card of a key with only the fields
// GitLab always sends, the owning user as a nested object.
func TestFormatMarkdownString(t *testing.T) {
	got := FormatMarkdownString(Output{
		ID:    1,
		Title: "Test Key",
		Key:   "ssh-rsa AAAA...",
		User:  UserOutput{ID: 1, Username: "user", Name: "User"},
	})

	want := "## SSH Key #1\n\n" +
		"- **ID**: 1\n" +
		"- **Title**: Test Key\n" +
		"- **Key**: `ssh-rsa AAAA...`\n" +
		"- **User**:\n" +
		"  - **ID**: 1\n" +
		"  - **Name**: User\n" +
		"  - **Username**: @user\n" +
		keyCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdownString_SentFields pins the three fields GitLab sends on
// every SSH key that the card never showed: when it expires, when it was last
// used, and what it may be used for. A key whose expiry the card omits is one
// an audit cannot act on.
func TestFormatMarkdownString_SentFields(t *testing.T) {
	got := FormatMarkdownString(Output{
		ID:         8,
		Title:      "audit-key",
		Key:        "ssh-ed25519 AAAA",
		CreatedAt:  "2026-01-01T00:00:00Z",
		ExpiresAt:  "2027-02-03T04:05:00Z",
		LastUsedAt: "2026-06-07T08:09:00Z",
		UsageType:  "auth_and_signing",
		User:       UserOutput{ID: 3, Username: "dana", Name: "Dana"},
	})

	want := "## SSH Key #8\n\n" +
		"- **ID**: 8\n" +
		"- **Title**: audit-key\n" +
		"- **Key**: `ssh-ed25519 AAAA`\n" +
		"- **Usage Type**: auth_and_signing\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Expires**: 3 Feb 2027 04:05 UTC\n" +
		"- **Last Used**: 7 Jun 2026 08:09 UTC\n" +
		"- **User**:\n" +
		"  - **ID**: 3\n" +
		"  - **Name**: Dana\n" +
		"  - **Username**: @dana\n" +
		keyCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdownString_NoUser pins the card of a key GitLab answered with
// no owner: the nested object is absent rather than rendered as an ID of 0 and
// a bare "@".
func TestFormatMarkdownString_NoUser(t *testing.T) {
	got := FormatMarkdownString(Output{ID: 9, Title: "orphan", Key: "ssh-rsa AAAA"})

	want := "## SSH Key #9\n\n" +
		"- **ID**: 9\n" +
		"- **Title**: orphan\n" +
		"- **Key**: `ssh-rsa AAAA`\n" +
		keyCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdownString_UserCard_ShowsOnlyTheUsersName pins the card of a
// key whose user GitLab rendered whole, identities included: the User
// section names the user by ID, name and username as before, and the rest of
// the user is left to structuredContent. A user whose ID is 0, which is no
// user, renders no section even when other keys are set.
func TestFormatMarkdownString_UserCard_ShowsOnlyTheUsersName(t *testing.T) {
	followers := int64(4)
	whole := UserOutput{
		ID: 3, Username: "dana", Name: "Dana", State: "active", Email: "dana@x", Bot: true,
		Identities:     []IdentityOutput{{Provider: "saml", ExternUID: "s-1"}},
		SCIMIdentities: []SCIMIdentityOutput{{ExternUID: "scim-1", Active: true}},
		Followers:      &followers,
	}
	got := FormatMarkdownString(Output{ID: 8, Title: "t", Key: "ssh-ed25519 AAAA", User: whole})
	want := "## SSH Key #8\n\n" +
		"- **ID**: 8\n" +
		"- **Title**: t\n" +
		"- **Key**: `ssh-ed25519 AAAA`\n" +
		"- **User**:\n" +
		"  - **ID**: 3\n" +
		"  - **Name**: Dana\n" +
		"  - **Username**: @dana\n" +
		keyCardHints
	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}

	whole.ID = 0
	if got = FormatMarkdownString(Output{ID: 8, Title: "t", Key: "ssh-ed25519 AAAA", User: whole}); strings.Contains(got, "**User**") {
		t.Errorf("a user with ID 0 rendered a User section:\n%s", got)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// GetKeyByFingerprint — API error
// ---------------------------------------------------------------------------.

// TestGetKeyByFingerprint_APIError asserts the other handler attributes a
// GitLab refusal to its own operation, which is the half of the crossing the
// by-ID test cannot see on its own.
func TestGetKeyByFingerprint_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	_, err := GetKeyByFingerprint(t.Context(), client, GetByFingerprintInput{Fingerprint: "SHA256:abc123"})
	if err == nil {
		t.Fatal("expected error for API error response")
	}
	if !strings.HasPrefix(err.Error(), "key_get_by_fingerprint:") {
		t.Errorf("error %q is not attributed to key_get_by_fingerprint", err)
	}
	if strings.Contains(err.Error(), fingerprintHint) {
		t.Errorf("error %q carries the fingerprint hint, which is about a 400 or a 404 and not a 403", err)
	}
}

// TestGetKeyByFingerprint_RefusedOrUnmatched_HintsAtTheFingerprintForms
// asserts the two answers a fingerprint itself brings carry the hint naming
// the forms GitLab reads: 400, which GitLab answers to a fingerprint in any
// other form ("Failed to return the key"), and 404, a fingerprint in either
// form that names no key, which is more often mistyped than absent. The 404
// was the only one hinted, with forms GitLab refuses: an MD5: label it does
// not read and 32 hex pairs where it reads 16.
func TestGetKeyByFingerprint_RefusedOrUnmatched_HintsAtTheFingerprintForms(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))

			_, err := GetKeyByFingerprint(t.Context(), client, GetByFingerprintInput{Fingerprint: "SHA256:abc123"})
			if err == nil {
				t.Fatalf("expected an error for a %d answer", status)
			}
			if !strings.HasPrefix(err.Error(), "key_get_by_fingerprint:") || !strings.Contains(err.Error(), fingerprintHint) {
				t.Errorf("error %q does not carry the fingerprint hint under its own operation", err)
			}
		})
	}
}

// TestGetKeyByFingerprint_EachForm_ReachesGitLabAsItFindsAKeyBy asserts that
// every form of a fingerprint the schema takes reaches GitLab in the form
// GitLab finds a key by: an MD5 fingerprint copied as ssh-keygen -l -E md5
// prints it, after its MD5: label, as the hex pairs alone, and in lower case
// when it was written in upper case, since GitLab compares the pairs as
// written and stores them in lower case, so an upper-case one answered 404
// for a key that exists; and a SHA256 fingerprint as written, either
// spelling of its label and its padding included, since GitLab decodes the
// base64 before it compares the digest, and the case of the base64 is part
// of it.
func TestGetKeyByFingerprint_EachForm_ReachesGitLabAsItFindsAKeyBy(t *testing.T) {
	const (
		pairs  = "ba:81:59:68:d7:6c:cd:02:02:bf:6a:9b:55:4e:af:d1"
		upper  = "BA:81:59:68:D7:6C:CD:02:02:BF:6A:9B:55:4E:AF:D1"
		digest = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	)
	cases := []struct {
		name string
		sent string
		want string
	}{
		{name: "an MD5 fingerprint after its label", sent: "MD5:" + pairs, want: pairs},
		{name: "an MD5 fingerprint without one", sent: pairs, want: pairs},
		{name: "an upper-case MD5 fingerprint after its label", sent: "MD5:" + upper, want: pairs},
		{name: "an upper-case MD5 fingerprint without one", sent: upper, want: pairs},
		{name: "a SHA256 fingerprint", sent: "SHA256:" + digest, want: "SHA256:" + digest},
		{name: "a SHA256 fingerprint with its padding", sent: "SHA256:" + digest + "=", want: "SHA256:" + digest + "="},
		{name: "a sha256 fingerprint with its padding", sent: "sha256:" + digest + "=", want: "sha256:" + digest + "="},
		{name: "a sha256 fingerprint", sent: "sha256:" + digest, want: "sha256:" + digest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got.Store(r.URL.Query().Get("fingerprint"))
				testutil.RespondJSON(w, http.StatusOK, `{"id":10,"title":"Deploy Key","key":"ssh-rsa BBBB...","user":{"id":2}}`)
			}))

			if _, err := GetKeyByFingerprint(t.Context(), client, GetByFingerprintInput{Fingerprint: tc.sent}); err != nil {
				t.Fatalf("GetKeyByFingerprint(%q) error = %v", tc.sent, err)
			}
			if got.Load() != tc.want {
				t.Errorf("GetKeyByFingerprint(%q) sent fingerprint %v, want %q", tc.sent, got.Load(), tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// toOutput — CreatedAt populated and nil
// ---------------------------------------------------------------------------.

// TestToOutput_WithCreatedAt pins every field the converter writes at once,
// from a key whose fields share no value. It is the direct guard on the
// crossings the handler tests reach only through a round trip: every field
// feeds one struct literal, so the expiry and the last use are
// interchangeable there as surely as the title and the public key are, and a
// converter that assigns a neighbor has no branch for either gate to flip.
func TestToOutput_WithCreatedAt(t *testing.T) {
	now := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	expires := time.Date(2027, 8, 9, 10, 11, 0, 0, time.UTC)
	lastUsed := time.Date(2026, 4, 5, 6, 7, 0, 0, time.UTC)
	key := &gl.Key{
		ID:         1,
		Title:      "Test",
		Key:        "ssh-rsa AAAA...",
		CreatedAt:  &now,
		ExpiresAt:  &expires,
		LastUsedAt: &lastUsed,
		UsageType:  "signing",
		User: gl.User{
			ID:       10,
			Username: "tester",
			Name:     "Test User",
		},
	}

	out := toOutput(key, keyExtra{})

	want := Output{
		ID:         1,
		Title:      "Test",
		Key:        "ssh-rsa AAAA...",
		CreatedAt:  "2026-03-15T00:00:00Z",
		ExpiresAt:  "2027-08-09T10:11:00Z",
		LastUsedAt: "2026-04-05T06:07:00Z",
		UsageType:  "signing",
		User:       UserOutput{ID: 10, Username: "tester", Name: "Test User"},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("toOutput() = %+v, want %+v", out, want)
	}
}

// TestToOutput_NilCreatedAt verifies ToOutput when nil created at.
func TestToOutput_NilCreatedAt(t *testing.T) {
	key := &gl.Key{
		ID:    2,
		Title: "No Date",
		Key:   "ssh-ed25519 AAAA",
		User: gl.User{
			ID:       20,
			Username: "nodate",
			Name:     "No Date User",
		},
	}

	out := toOutput(key, keyExtra{})

	if out.CreatedAt != "" {
		t.Errorf("expected empty CreatedAt, got %q", out.CreatedAt)
	}
	if out.ID != 2 {
		t.Errorf("ID = %d, want 2", out.ID)
	}
}

// TestToOutput_PublishesTheWholeUser verifies the user behind a key is
// published whole: every key of API::Entities::UserPublic client-go's User
// models is read from it, each set to a value no other key shares so a key
// read from its neighbor is visible, and the keys the capture read are taken
// from the extra, identity by identity in order.
func TestToOutput_PublishesTheWholeUser(t *testing.T) {
	created := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	lastSignIn := time.Date(2021, 2, 3, 4, 5, 6, 0, time.UTC)
	currentSignIn := time.Date(2022, 3, 4, 5, 6, 7, 0, time.UTC)
	confirmed := time.Date(2023, 4, 5, 6, 7, 8, 0, time.UTC)
	lastActivity := gl.ISOTime(time.Date(2024, 5, 6, 0, 0, 0, 0, time.UTC))
	followers, following, followed := int64(11), int64(12), true
	limit, extraLimit := int64(0), int64(400)
	samlFirst, group := int64(21), int64(31)
	key := &gl.Key{ID: 1, User: gl.User{
		ID: 7, Username: "ada", Name: "Ada", State: "active", Locked: true, Bot: true,
		AvatarURL: "https://a", WebURL: "https://w", Email: "ada@x", PublicEmail: "pub@x", CommitEmail: "commit@x",
		CreatedAt: &created, Bio: "bio", Location: "loc", Linkedin: "li", Twitter: "tw", Discord: "dc",
		WebsiteURL: "https://site", Github: "gh", JobTitle: "jt", Pronouns: "they", Organization: "org",
		WorkInformation: "wi", LocalTime: "10:00 AM", PreferredLanguage: "es",
		LastSignInAt: &lastSignIn, CurrentSignInAt: &currentSignIn, ConfirmedAt: &confirmed, LastActivityOn: &lastActivity,
		ThemeID: 3, ColorSchemeID: 4, ProjectsLimit: 5,
		CanCreateGroup: true, CanCreateProject: true, TwoFactorEnabled: true, External: true, PrivateProfile: true,
		Identities:     []*gl.UserIdentity{{Provider: "saml", ExternUID: "s-1"}, nil, {Provider: "ldap", ExternUID: "l-1"}},
		SCIMIdentities: []*gl.SCIMIdentity{{ExternUID: "scim-1", GroupID: 0, Active: true}, {ExternUID: "scim-2", GroupID: 31}},
		// Read from the capture rather than here: GitLab's null reads as 0.
		SharedRunnersMinutesLimit: 99, ExtraSharedRunnersMinutesLimit: 98,
	}}
	extra := keyExtra{User: keyUserExtra{
		UserExtra: toolutil.UserExtra{
			UserCounts: toolutil.UserCounts{Followers: &followers, Following: &following, IsFollowed: &followed},
			Identities: []toolutil.IdentityExtra{{SAMLProviderID: &samlFirst}, {}, {}},
		},
		SharedRunnersMinutesLimit:      &limit,
		ExtraSharedRunnersMinutesLimit: &extraLimit,
		SCIMIdentities:                 []scimIdentityExtra{{}, {GroupID: &group}},
	}}

	got := toOutput(key, extra).User

	want := UserOutput{
		ID: 7, Username: "ada", Name: "Ada", State: "active", Locked: true, Bot: true,
		AvatarURL: "https://a", WebURL: "https://w", Email: "ada@x", PublicEmail: "pub@x", CommitEmail: "commit@x",
		CreatedAt: "2020-01-02T03:04:05Z", Bio: "bio", Location: "loc", Linkedin: "li", Twitter: "tw", Discord: "dc",
		WebsiteURL: "https://site", GitHub: "gh", JobTitle: "jt", Pronouns: "they", Organization: "org",
		WorkInformation: "wi", LocalTime: "10:00 AM", PreferredLanguage: "es",
		LastSignInAt: "2021-02-03T04:05:06Z", CurrentSignInAt: "2022-03-04T05:06:07Z", ConfirmedAt: "2023-04-05T06:07:08Z",
		LastActivityOn: "2024-05-06",
		ThemeID:        3, ColorSchemeID: 4, ProjectsLimit: 5,
		CanCreateGroup: true, CanCreateProject: true, TwoFactorEnabled: true, External: true, PrivateProfile: true,
		Identities: []IdentityOutput{
			{Provider: "saml", ExternUID: "s-1", SAMLProviderID: &samlFirst},
			{Provider: "ldap", ExternUID: "l-1"},
		},
		SCIMIdentities: []SCIMIdentityOutput{
			{ExternUID: "scim-1", Active: true},
			{ExternUID: "scim-2", GroupID: &group},
		},
		SharedRunnersMinutesLimit:      &limit,
		ExtraSharedRunnersMinutesLimit: &extraLimit,
		Followers:                      &followers,
		Following:                      &following,
		IsFollowed:                     &followed,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("toOutput().User =\n%+v\nwant\n%+v", got, want)
	}
}

// TestToOutput_IdentitiesTheCaptureDidNotRead_KeepTheirSDKKeys verifies an
// identity the capture holds no entry for keeps what client-go decoded, with
// no SAML provider or group, and that a user with none publishes none.
func TestToOutput_IdentitiesTheCaptureDidNotRead_KeepTheirSDKKeys(t *testing.T) {
	key := &gl.Key{User: gl.User{
		ID:             7,
		Identities:     []*gl.UserIdentity{{Provider: "saml", ExternUID: "s-1"}},
		SCIMIdentities: []*gl.SCIMIdentity{{ExternUID: "scim-1", GroupID: 5}},
	}}
	got := toOutput(key, keyExtra{}).User
	if len(got.Identities) != 1 || got.Identities[0].SAMLProviderID != nil || got.Identities[0].ExternUID != "s-1" {
		t.Errorf("Identities = %+v, want s-1 with no SAML provider", got.Identities)
	}
	if len(got.SCIMIdentities) != 1 || got.SCIMIdentities[0].GroupID != nil || got.SCIMIdentities[0].ExternUID != "scim-1" {
		t.Errorf("SCIMIdentities = %+v, want scim-1 with no group", got.SCIMIdentities)
	}
	none := toOutput(&gl.Key{User: gl.User{ID: 8, Identities: []*gl.UserIdentity{nil}, SCIMIdentities: []*gl.SCIMIdentity{nil}}}, keyExtra{}).User
	if none.Identities != nil || none.SCIMIdentities != nil {
		t.Errorf("identities = %+v, %+v, want none for a user with only null ones", none.Identities, none.SCIMIdentities)
	}
}

// keyHandlers are the two lookups, each run against client with the same
// answer, so a case holds both to it.
func keyHandlers(t *testing.T, client *gitlabclient.Client) map[string]func() (Output, error) {
	t.Helper()
	return map[string]func() (Output, error){
		"by id": func() (Output, error) { return GetKeyWithUser(t.Context(), client, GetByIDInput{KeyID: 42}) },
		"by fingerprint": func() (Output, error) {
			return GetKeyByFingerprint(t.Context(), client, GetByFingerprintInput{Fingerprint: "SHA256:abc123"})
		},
	}
}

// TestHandlers_CapturedUserKeys_AreWhatGitLabSent verifies both lookups read
// off the captured answer what client-go's User does not model or reads as
// 0: the three counts, the two compute minute limits, each identity's SAML
// provider and each SCIM identity's group. A key GitLab sent is published as
// sent, a limit of 0 as 0, and a key absent or null is left out rather than
// published as zero.
func TestHandlers_CapturedUserKeys_AreWhatGitLabSent(t *testing.T) {
	tests := []struct {
		name  string
		user  string
		check func(t *testing.T, u UserOutput)
	}{
		{
			name: "present",
			user: `{"id":7,"followers":0,"following":3,"is_followed":false,` +
				`"shared_runners_minutes_limit":0,"extra_shared_runners_minutes_limit":500,` +
				`"identities":[{"provider":"saml","extern_uid":"s-1","saml_provider_id":21},{"provider":"saml","extern_uid":"s-2","saml_provider_id":22}],` +
				`"scim_identities":[{"extern_uid":"scim-1","group_id":31,"active":true},{"extern_uid":"scim-2","group_id":null,"active":false}]}`,
			check: assertSentCapturedUserKeys,
		},
		{
			name: "null",
			user: `{"id":7,"followers":null,"following":null,"is_followed":null,` +
				`"shared_runners_minutes_limit":null,"extra_shared_runners_minutes_limit":null,` +
				`"identities":[{"provider":"ldap","extern_uid":"l-1","saml_provider_id":null}],` +
				`"scim_identities":[{"extern_uid":"scim-1","group_id":null,"active":true}]}`,
			check: assertNullCapturedUserKeys,
		},
		{
			name:  "absent",
			user:  `{"id":7,"identities":[{"provider":"ldap","extern_uid":"l-1"}]}`,
			check: assertAbsentCapturedUserKeys,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"id":42,"title":"k","key":"ssh-rsa AAAA","user":`+tc.user+`}`)
			}))
			for name, call := range keyHandlers(t, client) {
				t.Run(name, func(t *testing.T) {
					out, err := call()
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
					tc.check(t, out.User)
				})
			}
		})
	}
}

// assertSentCapturedUserKeys holds the user of the "present" case to the
// keys it was sent: the counts, a limit of 0 kept as 0, each of two
// identities with its own SAML provider, and a SCIM identity's null group
// left out beside one that names its group.
func assertSentCapturedUserKeys(t *testing.T, u UserOutput) {
	t.Helper()
	if u.Followers == nil || *u.Followers != 0 || u.Following == nil || *u.Following != 3 || u.IsFollowed == nil || *u.IsFollowed {
		t.Errorf("counts = %v, %v, %v, want 0, 3, false", u.Followers, u.Following, u.IsFollowed)
	}
	if u.SharedRunnersMinutesLimit == nil || *u.SharedRunnersMinutesLimit != 0 ||
		u.ExtraSharedRunnersMinutesLimit == nil || *u.ExtraSharedRunnersMinutesLimit != 500 {
		t.Errorf("limits = %v, %v, want 0 and 500", u.SharedRunnersMinutesLimit, u.ExtraSharedRunnersMinutesLimit)
	}
	if len(u.Identities) != 2 || u.Identities[0].SAMLProviderID == nil || *u.Identities[0].SAMLProviderID != 21 ||
		u.Identities[1].SAMLProviderID == nil || *u.Identities[1].SAMLProviderID != 22 {
		t.Errorf("identities = %+v, want each with its own SAML provider", u.Identities)
	}
	if len(u.SCIMIdentities) != 2 || u.SCIMIdentities[0].GroupID == nil || *u.SCIMIdentities[0].GroupID != 31 ||
		u.SCIMIdentities[1].GroupID != nil {
		t.Errorf("scim identities = %+v, want group 31 and no group", u.SCIMIdentities)
	}
}

// assertNullCapturedUserKeys holds the user of the "null" case to publishing
// none of the keys GitLab sent as null, an identity's SAML provider and a
// SCIM identity's group included, rather than 0.
func assertNullCapturedUserKeys(t *testing.T, u UserOutput) {
	t.Helper()
	assertNoCapturedUserKeys(t, u)
	if len(u.Identities) != 1 || u.Identities[0].SAMLProviderID != nil {
		t.Errorf("identities = %+v, want one with no SAML provider", u.Identities)
	}
	if len(u.SCIMIdentities) != 1 || u.SCIMIdentities[0].GroupID != nil {
		t.Errorf("scim identities = %+v, want one with no group, not group 0", u.SCIMIdentities)
	}
}

// assertAbsentCapturedUserKeys holds the user of the "absent" case to
// publishing none of the keys GitLab left out, and no SCIM identities.
func assertAbsentCapturedUserKeys(t *testing.T, u UserOutput) {
	t.Helper()
	assertNoCapturedUserKeys(t, u)
	if len(u.Identities) != 1 || u.Identities[0].SAMLProviderID != nil || u.SCIMIdentities != nil {
		t.Errorf("identities = %+v, %+v, want one ldap identity and no SCIM ones", u.Identities, u.SCIMIdentities)
	}
}

// assertNoCapturedUserKeys holds a user to having none of the keys read off
// the capture that GitLab can leave out or send as null.
func assertNoCapturedUserKeys(t *testing.T, u UserOutput) {
	t.Helper()
	if u.Followers != nil || u.Following != nil || u.IsFollowed != nil {
		t.Errorf("counts = %v, %v, %v, want none", u.Followers, u.Following, u.IsFollowed)
	}
	if u.SharedRunnersMinutesLimit != nil || u.ExtraSharedRunnersMinutesLimit != nil {
		t.Errorf("limits = %v, %v, want none rather than 0", u.SharedRunnersMinutesLimit, u.ExtraSharedRunnersMinutesLimit)
	}
}

// TestHandlers_CapturedUserKeysTheReaderCannotHold_AreRefused verifies both
// lookups refuse an answer whose user carries a key the capture reads that
// is not of its kind, each attributing the failure to its own operation. The
// SDK does not model the counts or saml_provider_id, so its decode accepts
// the answer and the capture is the one that refuses it.
func TestHandlers_CapturedUserKeysTheReaderCannotHold_AreRefused(t *testing.T) {
	for name, user := range map[string]string{
		"count":            `{"id":7,"followers":"many"}`,
		"saml provider id": `{"id":7,"identities":[{"provider":"saml","extern_uid":"s-1","saml_provider_id":"x"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"id":42,"title":"k","key":"ssh-rsa AAAA","user":`+user+`}`)
			}))
			for handler, call := range keyHandlers(t, client) {
				t.Run(handler, func(t *testing.T) {
					operation := map[string]string{"by id": "key_get", "by fingerprint": "key_get_by_fingerprint"}[handler]
					if _, err := call(); err == nil || !strings.HasPrefix(err.Error(), operation+": ") {
						t.Errorf("error = %v, want the refused capture attributed to %s", err, operation)
					}
				})
			}
		})
	}
}

// ---------------------------------------------------------------------------
// FormatMarkdownString — branch coverage
// ---------------------------------------------------------------------------.

// TestFormatMarkdownString_WithCreatedAt pins the whole card of a key GitLab
// sent a creation time for, that time rendered through FormatTime.
func TestFormatMarkdownString_WithCreatedAt(t *testing.T) {
	got := FormatMarkdownString(Output{
		ID:        1,
		Title:     "My Key",
		Key:       "ssh-rsa short",
		CreatedAt: "2026-01-01T00:00:00Z",
		User:      UserOutput{ID: 1, Username: "admin", Name: "Admin"},
	})

	want := "## SSH Key #1\n\n" +
		"- **ID**: 1\n" +
		"- **Title**: My Key\n" +
		"- **Key**: `ssh-rsa short`\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **User**:\n" +
		"  - **ID**: 1\n" +
		"  - **Name**: Admin\n" +
		"  - **Username**: @admin\n" +
		keyCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdownString_EmptyTitle pins that a key with no title renders no
// title row, rather than a label with nothing after it.
func TestFormatMarkdownString_EmptyTitle(t *testing.T) {
	got := FormatMarkdownString(Output{
		ID:   3,
		Key:  "ssh-rsa short",
		User: UserOutput{ID: 1, Username: "u", Name: "U"},
	})

	want := "## SSH Key #3\n\n" +
		"- **ID**: 3\n" +
		"- **Key**: `ssh-rsa short`\n" +
		"- **User**:\n" +
		"  - **ID**: 1\n" +
		"  - **Name**: U\n" +
		"  - **Username**: @u\n" +
		keyCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdownString_LongKey pins the whole card of a key longer than
// the card shows: 57 characters and an ellipsis, inside a code span.
func TestFormatMarkdownString_LongKey(t *testing.T) {
	got := FormatMarkdownString(Output{
		ID:    4,
		Title: "Long",
		Key:   strings.Repeat("A", 100),
		User:  UserOutput{ID: 1, Username: "u", Name: "U"},
	})

	want := "## SSH Key #4\n\n" +
		"- **ID**: 4\n" +
		"- **Title**: Long\n" +
		"- **Key**: `" + strings.Repeat("A", 57) + "...`\n" +
		"- **User**:\n" +
		"  - **ID**: 1\n" +
		"  - **Name**: U\n" +
		"  - **Username**: @u\n" +
		keyCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdownString_ShortKey pins the other side of the truncation: a
// key that fits is shown whole, with no ellipsis.
func TestFormatMarkdownString_ShortKey(t *testing.T) {
	got := FormatMarkdownString(Output{
		ID:    5,
		Title: "Short",
		Key:   "ssh-rsa AAAA",
		User:  UserOutput{ID: 1, Username: "u", Name: "U"},
	})

	want := "## SSH Key #5\n\n" +
		"- **ID**: 5\n" +
		"- **Title**: Short\n" +
		"- **Key**: `ssh-rsa AAAA`\n" +
		"- **User**:\n" +
		"  - **ID**: 1\n" +
		"  - **Name**: U\n" +
		"  - **Username**: @u\n" +
		keyCardHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatMarkdown — returns non-nil CallToolResult
// ---------------------------------------------------------------------------.

// TestFormatMarkdown_ReturnsResult verifies FormatMarkdown returns result.
func TestFormatMarkdown_ReturnsResult(t *testing.T) {
	out := Output{
		ID:    1,
		Title: "Test",
		Key:   "ssh-rsa AAAA",
		User:  UserOutput{ID: 1, Username: "u", Name: "U"},
	}

	result := FormatMarkdown(out)

	if result == nil {
		t.Fatal("expected non-nil CallToolResult")
	}
	if len(result.Content) == 0 {
		t.Fatal("expected non-empty content")
	}
}

// ---------------------------------------------------------------------------
// truncateKey — direct tests
// ---------------------------------------------------------------------------.

// TestTruncateKey_LongKey verifies TruncateKey when long key.
func TestTruncateKey_LongKey(t *testing.T) {
	long := strings.Repeat("X", 80)
	got := truncateKey(long)

	if len(got) != 60 {
		t.Errorf("truncated length = %d, want 60", len(got))
	}
	if !strings.HasSuffix(got, "...") {
		t.Error("expected ellipsis suffix")
	}
	if got[:57] != long[:57] {
		t.Error("expected first 57 chars to match")
	}
}

// TestTruncateKey_ExactBoundary verifies TruncateKey when exact boundary.
func TestTruncateKey_ExactBoundary(t *testing.T) {
	exactly60 := strings.Repeat("Y", 60)
	got := truncateKey(exactly60)

	if got != exactly60 {
		t.Errorf("key of exactly 60 chars should not be truncated")
	}
}

// TestTruncateKey_ShortKey verifies TruncateKey when short key.
func TestTruncateKey_ShortKey(t *testing.T) {
	short := "ssh-rsa AAAA"
	got := truncateKey(short)

	if got != short {
		t.Errorf("short key should not be truncated, got %q", got)
	}
}

// TestTruncateKey_Empty verifies TruncateKey when empty.
func TestTruncateKey_Empty(t *testing.T) {
	got := truncateKey("")
	if got != "" {
		t.Errorf("empty key should stay empty, got %q", got)
	}
}

// TestActionSpecs_Metadata verifies key action spec metadata.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)
	if len(specs) != 2 {
		t.Fatalf("len(ActionSpecs) = %d, want 2", len(specs))
	}
	genericUsage := "Use to execute keys domain action."
	for _, spec := range specs {
		if spec.OwnerPackage != "keys" || spec.IndividualTool.Name == "" {
			t.Fatalf("unexpected ActionSpec metadata: %+v", spec)
		}
		tool := spec.IndividualTool.Name
		if spec.Usage == genericUsage || spec.Usage == "" {
			t.Errorf("%s: Usage should be action-specific, got %q", tool, spec.Usage)
		}
		// Aliases must be distinctive natural-language phrases, not just the tool name.
		if len(spec.Aliases) < 2 {
			t.Errorf("%s: expected multiple natural-language aliases, got %v", tool, spec.Aliases)
		}
		for _, a := range spec.Aliases {
			if a == tool {
				t.Errorf("%s: alias should not equal the tool name", tool)
			}
		}
		if len(spec.RelatedActions) == 0 {
			t.Errorf("%s: expected canonical RelatedActions", tool)
		}
		for _, r := range spec.RelatedActions {
			if !strings.HasPrefix(r, "user.") {
				t.Errorf("%s: RelatedActions should target the user.* surface, got %q", tool, r)
			}
		}
		desc := spec.IndividualTool.Description
		if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
			t.Errorf("%s: description must use 'Returns: … See also: …' form, got %q", tool, desc)
		}
	}
}

// TestActionSpecs_Metadata_DescribesItsOwnLookup asserts that the discovery
// metadata each tool serves describes the lookup that tool performs, using the
// one word that tells the two apart: the fingerprint tool says "fingerprint"
// in its usage, its description and every alias, and the by-ID tool says it
// nowhere.
//
// TestActionSpecs_Metadata above checks that the metadata has the right shape
// and never that it landed on the right tool, so exchanging the two entries of
// keyActionMeta wholesale kept every test green. What that ships is a
// discovery surface telling a model the by-ID tool searches by fingerprint,
// which is worse than the generic placeholder it replaced: a model reading
// "Use when you have only a key fingerprint" calls it with the one parameter
// it cannot take.
func TestActionSpecs_Metadata_DescribesItsOwnLookup(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	specByTool := make(map[string]toolutil.ActionSpec)
	for _, spec := range ActionSpecs(client) {
		specByTool[spec.IndividualTool.Name] = spec
	}

	tests := []struct {
		name string
		tool string
		// byFingerprint says whether every served string of this tool must
		// mention the fingerprint, or none of them may.
		byFingerprint bool
	}{
		{name: "by id", tool: "gitlab_get_key_with_user", byFingerprint: false},
		{name: "by fingerprint", tool: "gitlab_get_key_by_fingerprint", byFingerprint: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec, ok := specByTool[tc.tool]
			if !ok {
				t.Fatalf("missing ActionSpec for %s", tc.tool)
			}
			served := append([]string{spec.Usage, spec.IndividualTool.Description}, spec.Aliases...)
			for _, text := range served {
				if got := strings.Contains(text, "fingerprint"); got != tc.byFingerprint {
					t.Errorf("%s serves %q: mentions fingerprint = %v, want %v",
						tc.tool, text, got, tc.byFingerprint)
				}
			}
		})
	}
}

// TestDecorateKeyMeta_UnknownTool verifies the no-op branch leaves generic metadata.
func TestDecorateKeyMeta_UnknownTool(t *testing.T) {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{"gitlab_unknown_key_tool"},
		Usage:   "Use to execute keys domain action.",
	}
	decorateKeyMeta(&options, "gitlab_unknown_key_tool")
	if options.Usage != "Use to execute keys domain action." {
		t.Errorf("expected generic usage unchanged for unknown tool, got %q", options.Usage)
	}
	if len(options.RelatedActions) != 0 {
		t.Errorf("expected no RelatedActions for unknown tool, got %v", options.RelatedActions)
	}
}

// TestDecorateKeyMeta_EntryFillsNothing_LeavesEveryGenericOptionAlone verifies
// each of the four metadata fields is copied only when the entry supplies it.
// Both entries in the real table fill all four, so nothing else reaches the
// other side of those four guards, and a key lookup added with partial
// metadata would silently lose whatever the generic options already carried:
// an entry naming no aliases would replace the individual tool name with
// nothing, leaving the action reachable by its canonical ID alone, and one
// naming no related actions would take the per-user SSH-key surface off the
// only two tools that resolve a bare key to its owner.
func TestDecorateKeyMeta_EntryFillsNothing_LeavesEveryGenericOptionAlone(t *testing.T) {
	const probe = "gitlab_key_meta_probe"
	keyActionMeta[probe] = keyActionMetaEntry{}
	t.Cleanup(func() { delete(keyActionMeta, probe) })

	options := toolutil.ActionSpecOptions{
		Usage:          "Use to execute keys domain action.",
		Aliases:        []string{probe},
		RelatedActions: []string{"user.ssh_keys"},
	}
	options.IndividualTool.Description = "generic description"

	decorateKeyMeta(&options, probe)

	if options.Usage != "Use to execute keys domain action." {
		t.Errorf("Usage = %q, want the generic one untouched", options.Usage)
	}
	if options.IndividualTool.Description != "generic description" {
		t.Errorf("Description = %q, want the generic one untouched", options.IndividualTool.Description)
	}
	if len(options.Aliases) != 1 || options.Aliases[0] != probe {
		t.Errorf("Aliases = %v, want the generic one left as it was", options.Aliases)
	}
	if len(options.RelatedActions) != 1 || options.RelatedActions[0] != "user.ssh_keys" {
		t.Errorf("RelatedActions = %v, want the generic one left as it was", options.RelatedActions)
	}
}

// ---------------------------------------------------------------------------
// ActionSpec route execution
// ---------------------------------------------------------------------------.

// TestActionSpecs_CallRoutes drives each canonical route and holds three
// things about it that only agree by construction: the canonical action name
// the catalog registers, the individual tool name it is published under, and
// which of the two endpoints the route really reaches, read off the returned
// output by the key ID only that endpoint's answer carries.
//
// The name is asserted because nothing else in the package reads it. Crossing
// the two names over their routes (registering user.key_get_by_fingerprint
// for the by-ID handler and the reverse) compiles, leaves both IDs resolvable
// in the catalog, and kept the whole suite green. keys_catalog_test.go cannot
// see it either: it asks whether a published ID resolves, and after the
// crossing both still do. An ID that resolves to the wrong handler is worse
// than one that resolves to nothing, because the model is answered rather
// than corrected, and the card's own hint names one of these two IDs.
func TestActionSpecs_CallRoutes(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v4/keys/"):
			testutil.RespondJSON(w, http.StatusOK,
				`{"id":42,"title":"MCP Key","key":"ssh-rsa AAAA...","created_at":"2026-06-01T12:00:00Z","user":{"id":1,"username":"admin","name":"Admin"}}`)
		case r.URL.Path == "/api/v4/keys" && r.URL.Query().Get("fingerprint") != "":
			testutil.RespondJSON(w, http.StatusOK,
				`{"id":99,"title":"FP Key","key":"ssh-ed25519 BBBB...","user":{"id":2,"username":"deploy","name":"Deploy"}}`)
		default:
			http.NotFound(w, r)
		}
	})
	client := testutil.NewTestClient(t, handler)
	specs := ActionSpecs(client)
	specByTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		specByTool[spec.IndividualTool.Name] = spec
	}

	tests := []struct {
		name string
		tool string
		// action is the canonical name the catalog registers this route
		// under, which becomes user.<action> once the specs are aggregated
		// into the gitlab_user group.
		action string
		args   map[string]any
		// wantsKeyID is the key only this route's endpoint answers with, so
		// the output says which handler ran rather than only that one did.
		wantsKeyID int64
	}{
		{
			name:       "get_key_with_user",
			tool:       "gitlab_get_key_with_user",
			action:     "key_get_with_user",
			args:       map[string]any{"key_id": 42},
			wantsKeyID: 42,
		},
		{
			name:       "get_key_by_fingerprint",
			tool:       "gitlab_get_key_by_fingerprint",
			action:     "key_get_by_fingerprint",
			args:       map[string]any{"fingerprint": "SHA256:abc123"},
			wantsKeyID: 99,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec, ok := specByTool[tc.tool]
			if !ok {
				t.Fatalf("missing ActionSpec for %s", tc.tool)
			}
			if spec.Name != tc.action {
				t.Errorf("%s registers action %q, want %q", tc.tool, spec.Name, tc.action)
			}
			result, err := spec.Route.Handler(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tc.tool, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tc.tool)
			}
			out, ok := result.(Output)
			if !ok {
				t.Fatalf("Route.Handler(%s) returned %T, want keys.Output", tc.tool, result)
			}
			if out.ID != tc.wantsKeyID {
				t.Errorf("Route.Handler(%s) fetched key %d, want %d: the route reached the other endpoint",
					tc.tool, out.ID, tc.wantsKeyID)
			}
		})
	}
}
