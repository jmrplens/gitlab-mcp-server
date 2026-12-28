// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// security_scan_profiles_test.go contains unit tests for GitLab security scan
// profile operations.
//
// The tests mock GitLab GraphQL mutations and queries with
// [testutil.GraphQLHandler], then call handlers directly to verify request
// payloads, validation, error wrapping, output conversion, markdown rendering,
// and ActionSpec metadata.
package securityscanprofiles

import (
	"context"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/graphqlschema"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// scanProfileInput parses the GraphQL input variables from r and records a test
// failure if the request does not contain the expected input object. It runs
// inside the httptest server goroutine, so it uses t.Errorf (not t.Fatal, which
// must only be called from the test goroutine) and returns nil on failure.
func scanProfileInput(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	vars, err := testutil.ParseGraphQLVariables(r)
	if err != nil {
		t.Errorf("ParseGraphQLVariables error: %v", err)
		return nil
	}
	input, ok := vars["input"].(map[string]any)
	if !ok {
		t.Errorf("GraphQL input = %#v, want map", vars["input"])
		return nil
	}
	return input
}

// TestAttach_Success verifies that Attach resolves a scan-type identifier into
// a scan profile global ID and sends the project and group targets as GIDs.
// The echoed confirmation is compared field by field, projects against groups:
// the two lists are the only record of what the call touched, and a swap
// between them is invisible to a length check.
func TestAttach_Success(t *testing.T) {
	handler := testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"securityScanProfileAttach": func(w http.ResponseWriter, r *http.Request) {
			input := scanProfileInput(t, r)
			if got := input["securityScanProfileId"]; got != "gid://gitlab/Security::ScanProfile/dependency_scanning" {
				t.Errorf("securityScanProfileId = %v, want built-in scan-type GID", got)
			}
			if got := input["projectIds"]; !equalStrings(got, []string{"gid://gitlab/Project/7"}) {
				t.Errorf("projectIds = %v, want [gid://gitlab/Project/7]", got)
			}
			if got := input["groupIds"]; !equalStrings(got, []string{"gid://gitlab/Group/3"}) {
				t.Errorf("groupIds = %v, want [gid://gitlab/Group/3]", got)
			}
			testutil.RespondGraphQL(w, http.StatusOK, `{"securityScanProfileAttach":{"errors":[]}}`)
		},
	})
	client := testutil.NewTestClient(t, handler)

	out, err := Attach(context.Background(), client, AttachInput{
		SecurityScanProfileID: "dependency_scanning",
		ProjectIDs:            []int64{7},
		GroupIDs:              []int64{3},
	})
	if err != nil {
		t.Fatalf("Attach() unexpected error: %v", err)
	}
	if out.Status != "success" || out.Message != "Successfully attached security scan profile." {
		t.Errorf("Attach() status/message = %q/%q, want success and the attach confirmation", out.Status, out.Message)
	}
	if out.SecurityScanProfileID != "dependency_scanning" {
		t.Errorf("Attach() echoed profile = %q, want the caller's own identifier", out.SecurityScanProfileID)
	}
	if !slices.Equal(out.ProjectIDs, []int64{7}) || !slices.Equal(out.GroupIDs, []int64{3}) {
		t.Errorf("Attach() echoed projects %v and groups %v, want [7] and [3]", out.ProjectIDs, out.GroupIDs)
	}
}

// TestAttach_FullGIDPassthrough verifies that a caller-supplied global ID is
// sent verbatim rather than being wrapped a second time.
func TestAttach_FullGIDPassthrough(t *testing.T) {
	handler := testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"securityScanProfileAttach": func(w http.ResponseWriter, r *http.Request) {
			input := scanProfileInput(t, r)
			if got := input["securityScanProfileId"]; got != "gid://gitlab/Security::ScanProfile/42" {
				t.Errorf("securityScanProfileId = %v, want verbatim GID", got)
			}
			testutil.RespondGraphQL(w, http.StatusOK, `{"securityScanProfileAttach":{"errors":[]}}`)
		},
	})
	client := testutil.NewTestClient(t, handler)

	_, err := Attach(context.Background(), client, AttachInput{
		SecurityScanProfileID: "gid://gitlab/Security::ScanProfile/42",
		ProjectIDs:            []int64{1},
	})
	if err != nil {
		t.Fatalf("Attach() unexpected error: %v", err)
	}
}

// TestAttach_Validation verifies the required-field and target guards: each
// refuses before any request, in words that name what is missing. The target
// guard is the one place the rule is held on every surface, since the
// individual tool no longer serves the root anyOf that used to state it,
// which the Anthropic Messages API refuses for a whole tool list.
func TestAttach_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("handler should not be called on validation failure")
		w.WriteHeader(http.StatusOK)
	}))
	tests := []struct {
		name  string
		input AttachInput
		want  string
	}{
		{"missing profile id", AttachInput{ProjectIDs: []int64{1}}, "security_scan_profile_id is required"},
		{"no targets", AttachInput{SecurityScanProfileID: "x"}, "provide at least one of project_ids or group_ids"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Attach(context.Background(), client, tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Attach() error = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestAttach_MutationError verifies that GraphQL payload errors are surfaced
// with an actionable hint.
func TestAttach_MutationError(t *testing.T) {
	for _, mode := range []string{"", "APPEND"} {
		t.Run("mode "+mode, func(t *testing.T) { attachRefusedByThePayload(t, mode) })
	}
}

// TestAttach_Mode_IsSentBesideTheTargets verifies that a mode reaches GitLab
// in the mutation's input with the same profile and targets, and that the
// call confirms as one without a mode does.
func TestAttach_Mode_IsSentBesideTheTargets(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"securityScanProfileAttach": func(w http.ResponseWriter, r *http.Request) {
			want := map[string]any{
				"securityScanProfileId": "gid://gitlab/Security::ScanProfile/sast",
				"projectIds":            []any{"gid://gitlab/Project/7"},
				"groupIds":              []any{"gid://gitlab/Group/3"},
				"mode":                  "APPEND",
			}
			if got := scanProfileInput(t, r); !reflect.DeepEqual(got, want) {
				t.Errorf("input = %v, want %v", got, want)
			}
			testutil.RespondGraphQL(w, http.StatusOK, `{"securityScanProfileAttach":{"errors":[]}}`)
		},
	}))
	out, err := Attach(t.Context(), client, AttachInput{SecurityScanProfileID: "sast", ProjectIDs: []int64{7}, GroupIDs: []int64{3}, Mode: "APPEND"})
	if err != nil {
		t.Fatalf("Attach() unexpected error: %v", err)
	}
	if out.Status != "success" || out.SecurityScanProfileID != "sast" || !slices.Equal(out.ProjectIDs, []int64{7}) || !slices.Equal(out.GroupIDs, []int64{3}) {
		t.Errorf("Attach() = %+v, want the confirmation naming the profile and both targets", out)
	}
}

// TestMutations_FailedRequest_BlamesNoRoleNorLicense verifies that a mutation
// GitLab failed over HTTP is reported with its status alone. GitLab refuses a
// caller without the role or the license with HTTP 200, so a failed request
// says nothing about either, nor about the profile, the targets or the mode.
func TestMutations_FailedRequest_BlamesNoRoleNorLicense(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	tests := []struct {
		name string
		call func() (MutationOutput, error)
	}{
		{"attach", func() (MutationOutput, error) {
			return Attach(t.Context(), client, AttachInput{SecurityScanProfileID: "sast", ProjectIDs: []int64{7}})
		}},
		{"attach with a mode", func() (MutationOutput, error) {
			return Attach(t.Context(), client, AttachInput{SecurityScanProfileID: "sast", ProjectIDs: []int64{7}, Mode: "APPEND"})
		}},
		{"detach", func() (MutationOutput, error) {
			return Detach(t.Context(), client, DetachInput{SecurityScanProfileID: "31", ProjectIDs: []int64{7}})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.call()
			if !toolutil.IsHTTPStatus(err, http.StatusNotFound) {
				t.Fatalf("error = %v, want GitLab's 404", err)
			}
			for _, unwanted := range []string{"Maintainer", "Ultimate", "GitLab 19.6", "group namespace"} {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("error = %q, want no %q in it", err, unwanted)
				}
			}
		})
	}
}

// TestRequestFailed_OnlyAnAnswerIsARefusal verifies that no response at all and
// a response of any status but 200 are both a request that failed.
func TestRequestFailed_OnlyAnAnswerIsARefusal(t *testing.T) {
	tests := []struct {
		name string
		resp *gl.Response
		want bool
	}{
		{"no response", nil, true},
		{"failed status", &gl.Response{Response: &http.Response{StatusCode: http.StatusBadGateway}}, true},
		{"answered", &gl.Response{Response: &http.Response{StatusCode: http.StatusOK}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := requestFailed(tt.resp); got != tt.want {
				t.Errorf("requestFailed() = %t, want %t", got, tt.want)
			}
		})
	}
}

// TestAttach_ModeRefused_SaysWhichReleaseTakesIt verifies the two ways a
// mutation carrying a mode is refused before its payload says why: by the
// document (how a release before 19.6 answers a mode), and by an answer with
// no payload.
func TestAttach_ModeRefused_SaysWhichReleaseTakesIt(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"document", `{"errors":[{"message":"mode (Field is not defined on SecurityScanProfileAttachInput)"}]}`, "Field is not defined"},
		{"no payload", `{"data":{"securityScanProfileAttach":null}}`, "without the result"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.body)
			}))
			_, err := Attach(t.Context(), client, AttachInput{SecurityScanProfileID: "sast", ProjectIDs: []int64{7}, Mode: "APPEND"})
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "mode needs GitLab 19.6") {
				t.Errorf("Attach() error = %v, want it to carry %q and the release mode needs", err, tt.want)
			}
		})
	}
}

// TestMutations_ReleaseWithoutThem_NamesTheReleaseAndNothingElse verifies that
// a GitLab older than the mutations is what the error explains, in either word
// GitLab has for it: the mutation it does not know, which it reports beside
// the input type, and the input type alone. None of what the usual hint sends
// the caller to check has been looked at.
func TestMutations_ReleaseWithoutThem_NamesTheReleaseAndNothingElse(t *testing.T) {
	const (
		undefinedType  = `{"message":"SecurityScanProfile%[1]sInput isn't a defined input type (on $input)","extensions":{"code":"variableRequiresValidType"}}`
		undefinedField = `{"message":"Field 'securityScanProfile%[1]s' doesn't exist on type 'Mutation'","extensions":{"code":"undefinedField"}}`
	)
	attach := func(client *gitlabclient.Client, mode string) (MutationOutput, error) {
		return Attach(t.Context(), client, AttachInput{SecurityScanProfileID: "sast", ProjectIDs: []int64{7}, Mode: mode})
	}
	calls := []struct {
		name, mutation string
		call           func(*gitlabclient.Client) (MutationOutput, error)
	}{
		{"attach", "Attach", func(client *gitlabclient.Client) (MutationOutput, error) { return attach(client, "") }},
		{"attach with a mode", "Attach", func(client *gitlabclient.Client) (MutationOutput, error) { return attach(client, "APPEND") }},
		{"detach", "Detach", func(client *gitlabclient.Client) (MutationOutput, error) {
			return Detach(t.Context(), client, DetachInput{SecurityScanProfileID: "31", ProjectIDs: []int64{7}})
		}},
	}
	bodies := []struct{ name, errors string }{
		{"mutation and type", undefinedType + "," + undefinedField},
		{"mutation", undefinedField},
		{"type", undefinedType},
	}
	for _, tt := range calls {
		for _, body := range bodies {
			t.Run(tt.name+" "+body.name, func(t *testing.T) {
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, http.StatusOK, `{"errors":[`+strings.ReplaceAll(body.errors, "%[1]s", tt.mutation)+`]}`)
				}))
				_, err := tt.call(client)
				if err == nil {
					t.Fatal("error = nil, want the refusal")
				}
				if want := "GitLab 18.9 or later"; !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to carry %q", err, want)
				}
				for _, unwanted := range []string{"Maintainer", "Ultimate", "group namespace", "numeric ID", "omit it"} {
					if strings.Contains(err.Error(), unwanted) {
						t.Errorf("error = %q, want no %q in it", err, unwanted)
					}
				}
			})
		}
	}
}

// TestActionSpecs_Usages_SayWhichGitLabEachActionNeeds verifies that each
// action says the release its document needs, which for the two mutations is
// not the one the profiles themselves arrived in.
func TestActionSpecs_Usages_SayWhichGitLabEachActionNeeds(t *testing.T) {
	want := map[string]string{
		"attach":                "Needs GitLab 18.9 or later.",
		"detach":                "Needs GitLab 18.9 or later.",
		"list_project_statuses": "Needs GitLab 19.0 or later.",
	}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())) {
		t.Run(spec.Name, func(t *testing.T) {
			if !strings.Contains(spec.Usage, want[spec.Name]) || want[spec.Name] == "" {
				t.Errorf("usage = %q, want %q in it", spec.Usage, want[spec.Name])
			}
		})
	}
}

// TestActionSpecs_AttachModes_AreTheSchemaEnum verifies the values the attach
// offers are the ones GitLab's schema closes the list with.
func TestActionSpecs_AttachModes_AreTheSchemaEnum(t *testing.T) {
	got, want := slices.Sorted(slices.Values(attachModes)), slices.Sorted(slices.Values(pinnedEnum(t, "SecurityScanProfileAttachMode")))
	if !slices.Equal(got, want) {
		t.Errorf("attachModes = %v, want the pinned SecurityScanProfileAttachMode %v", got, want)
	}
}

// attachRefusedByThePayload holds an attach to reporting the errors of a
// payload GitLab answered with success.
func attachRefusedByThePayload(t *testing.T, mode string) {
	t.Helper()
	handler := testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"securityScanProfileAttach": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"securityScanProfileAttach":{"errors":["not allowed"]}}`)
		},
	})
	client := testutil.NewTestClient(t, handler)

	_, err := Attach(context.Background(), client, AttachInput{SecurityScanProfileID: "x", ProjectIDs: []int64{1}, Mode: mode})
	if err == nil {
		t.Fatal("Attach() expected mutation error, got nil")
	}
	if !strings.Contains(err.Error(), "attach security scan profile") || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("Attach() error = %v, want the operation and GitLab's reason", err)
	}
}

// TestAttach_ScanTypeWithoutDefaultProfile_HintOffersTheDefaultProfiles
// verifies what a caller learns when it names a scan type GitLab defines no
// default profile for. GitLab's FindOrCreateService finds nothing for
// container_scanning and the mutation answers with the generic
// resource-not-available error, which names neither the value at fault nor
// the ones that would have worked. The name still reaches GitLab untouched,
// since whether a scan type has a default profile is GitLab's to say and can
// change in a release; what the handler adds is the list of names that do,
// the release each needs, and the three that are refused by name.
func TestAttach_ScanTypeWithoutDefaultProfile_HintOffersTheDefaultProfiles(t *testing.T) {
	var sent string
	handler := testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"securityScanProfileAttach": func(w http.ResponseWriter, r *http.Request) {
			if input := scanProfileInput(t, r); input != nil {
				sent, _ = input["securityScanProfileId"].(string)
			}
			testutil.RespondJSON(w, http.StatusOK, `{"errors":[{"message":"The resource that you are attempting to access does not exist or you don't have permission to perform this action"}],"data":{"securityScanProfileAttach":null}}`)
		},
	})
	client := testutil.NewTestClient(t, handler)

	_, err := Attach(context.Background(), client, AttachInput{SecurityScanProfileID: "container_scanning", ProjectIDs: []int64{1}})
	if err == nil {
		t.Fatal("Attach() error = nil, want GitLab's refusal of a scan type with no default profile")
	}
	if sent != "gid://gitlab/Security::ScanProfile/container_scanning" {
		t.Errorf("securityScanProfileId = %q, want the scan type wrapped as a global ID and left to GitLab to judge", sent)
	}
	for _, want := range []string{DefaultProfileNames, DefaultProfileFloors, RefusedByName} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Attach() error = %q, want it to carry %q", err.Error(), want)
			}
		})
	}
}

// TestAttach_ContextCancelled verifies the context guard short-circuits before
// any request is dispatched.
func TestAttach_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("handler should not be called with cancelled context")
		w.WriteHeader(http.StatusOK)
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Attach(ctx, client, AttachInput{SecurityScanProfileID: "x", ProjectIDs: []int64{1}}); err == nil {
		t.Fatal("Attach() expected context error, got nil")
	}
}

// TestDetach_Success verifies that Detach sends the resolved profile and
// targets when a group is the only target named. Its confirmation is held to
// the detach wording and to each target list in its own field: attach and
// detach return the same type, so a confirmation naming the wrong operation
// reads as a successful attach, and a group echoed under project_ids tells a
// reader the call touched something it never touched.
func TestDetach_Success(t *testing.T) {
	handler := testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"securityScanProfileDetach": func(w http.ResponseWriter, r *http.Request) {
			input := scanProfileInput(t, r)
			if got := input["projectIds"]; !equalStrings(got, []string{}) {
				t.Errorf("projectIds = %v, want an empty list", got)
			}
			if got := input["groupIds"]; !equalStrings(got, []string{"gid://gitlab/Group/9"}) {
				t.Errorf("groupIds = %v, want [gid://gitlab/Group/9]", got)
			}
			testutil.RespondGraphQL(w, http.StatusOK, `{"securityScanProfileDetach":{"errors":[]}}`)
		},
	})
	client := testutil.NewTestClient(t, handler)

	out, err := Detach(context.Background(), client, DetachInput{
		SecurityScanProfileID: "gid://gitlab/Security::ScanProfile/5",
		GroupIDs:              []int64{9},
	})
	if err != nil {
		t.Fatalf("Detach() unexpected error: %v", err)
	}
	if out.Status != "success" || out.Message != "Successfully detached security scan profile." {
		t.Errorf("Detach() status/message = %q/%q, want success and the detach confirmation", out.Status, out.Message)
	}
	if out.SecurityScanProfileID != "gid://gitlab/Security::ScanProfile/5" {
		t.Errorf("Detach() echoed profile = %q, want the caller's own identifier", out.SecurityScanProfileID)
	}
	if len(out.ProjectIDs) != 0 || !slices.Equal(out.GroupIDs, []int64{9}) {
		t.Errorf("Detach() echoed projects %v and groups %v, want none and [9]", out.ProjectIDs, out.GroupIDs)
	}
}

// TestDetach_Validation verifies the required-field and target guards.
func TestDetach_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("handler should not be called on validation failure")
		w.WriteHeader(http.StatusOK)
	}))
	if _, err := Detach(context.Background(), client, DetachInput{SecurityScanProfileID: "x"}); err == nil || !strings.Contains(err.Error(), "provide at least one of project_ids or group_ids") {
		t.Fatalf("Detach() error = %v, want project_ids and group_ids named", err)
	}
	if _, err := Detach(context.Background(), client, DetachInput{ProjectIDs: []int64{1}}); err == nil {
		t.Fatal("Detach() expected validation error, got nil")
	}
}

// TestDetach_RejectsScanTypeName verifies that detach fails fast with an
// actionable error when given a scan-type name (or any non-numeric identifier)
// instead of the persisted profile's numeric ID, without dispatching a request.
func TestDetach_RejectsScanTypeName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("handler should not be called for a non-numeric detach identifier")
		w.WriteHeader(http.StatusOK)
	}))
	for _, id := range []string{"dependency_scanning", "gid://gitlab/Security::ScanProfile/dependency_scanning", "gid://"} {
		t.Run(id, func(t *testing.T) {
			_, err := Detach(context.Background(), client, DetachInput{SecurityScanProfileID: id, ProjectIDs: []int64{1}})
			if err == nil {
				t.Fatalf("Detach(%q) expected validation error, got nil", id)
			}
			if !strings.Contains(err.Error(), "numeric ID") {
				t.Errorf("Detach(%q) error = %v, want persisted-numeric-ID hint", id, err)
			}
		})
	}
}

// TestDetach_IdentifierForms_DecideWhatReachesGitLab drives each shape of the
// detach identifier through the handler and asserts what GitLab is sent, or
// that nothing is sent at all. The digits at both ends of the range and the
// padded value are here because the guard scans runes and the resolver trims:
// a boundary off by one would refuse a profile whose ID contains a 0 or a 9,
// and a lost trim would send GitLab an identifier with spaces inside it.
func TestDetach_IdentifierForms_DecideWhatReachesGitLab(t *testing.T) {
	tests := []struct {
		name string
		id   string
		// sent is the securityScanProfileId GitLab receives; empty means the
		// guard must refuse the identifier before a request exists.
		sent string
	}{
		{"digits at both ends of the range", "90", "gid://gitlab/Security::ScanProfile/90"},
		{"surrounding whitespace trimmed off", "  42  ", "gid://gitlab/Security::ScanProfile/42"},
		{"global ID with a numeric tail", "gid://gitlab/Security::ScanProfile/109", "gid://gitlab/Security::ScanProfile/109"},
		{"a global ID with no authority and no type", "gid:///5", ""},
		{"a global ID whose authority is not gitlab", "gid://elsewhere/Security::ScanProfile/5", ""},
		{"a global ID carrying an id but no type", "gid://gitlab/5", ""},
		{"a global ID whose type is the empty string", "gid://gitlab//5", ""},
		{"a character below the digits", "4-2", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Errorf("Detach(%q) dispatched a request the guard should have refused", tc.id)
				w.WriteHeader(http.StatusOK)
			})
			if tc.sent != "" {
				handler = testutil.GraphQLHandler(map[string]http.HandlerFunc{
					"securityScanProfileDetach": func(w http.ResponseWriter, r *http.Request) {
						input := scanProfileInput(t, r)
						if got := input["securityScanProfileId"]; got != tc.sent {
							t.Errorf("securityScanProfileId = %v, want %q", got, tc.sent)
						}
						testutil.RespondGraphQL(w, http.StatusOK, `{"securityScanProfileDetach":{"errors":[]}}`)
					},
				})
			}
			client := testutil.NewTestClient(t, handler)

			_, err := Detach(context.Background(), client, DetachInput{SecurityScanProfileID: tc.id, ProjectIDs: []int64{1}})
			if tc.sent == "" {
				if err == nil {
					t.Fatalf("Detach(%q) expected validation error, got nil", tc.id)
				}
				return
			}
			if err != nil {
				t.Fatalf("Detach(%q) unexpected error: %v", tc.id, err)
			}
		})
	}
}

// TestDetach_MutationError verifies that GraphQL payload errors surface with an
// actionable hint on the detach path.
func TestDetach_MutationError(t *testing.T) {
	handler := testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"securityScanProfileDetach": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"securityScanProfileDetach":{"errors":["not allowed"]}}`)
		},
	})
	client := testutil.NewTestClient(t, handler)

	_, err := Detach(context.Background(), client, DetachInput{SecurityScanProfileID: "1", ProjectIDs: []int64{1}})
	if err == nil {
		t.Fatal("Detach() expected mutation error, got nil")
	}
	if !strings.Contains(err.Error(), "detach security scan profile") {
		t.Errorf("Detach() error = %v, want wrapped op prefix", err)
	}
}

// TestDetach_ContextCancelled verifies the context guard short-circuits before
// any request is dispatched.
func TestDetach_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("handler should not be called with cancelled context")
		w.WriteHeader(http.StatusOK)
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Detach(ctx, client, DetachInput{SecurityScanProfileID: "x", ProjectIDs: []int64{1}}); err == nil {
		t.Fatal("Detach() expected context error, got nil")
	}
}

// TestListProjectStatuses_ContextCancelled verifies the context guard
// short-circuits before any request is dispatched.
func TestListProjectStatuses_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("handler should not be called with cancelled context")
		w.WriteHeader(http.StatusOK)
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ListProjectStatuses(ctx, client, ListProjectStatusesInput{ProjectFullPath: "group/project"}); err == nil {
		t.Fatal("ListProjectStatuses() expected context error, got nil")
	}
}

// TestListProjectStatuses_Success verifies that statuses are mapped from the
// GraphQL response into the output structs. Every value in the fixture differs
// from every other, and the whole slice is compared rather than one field:
// the ID is what detach takes and the name is prose, so a converter reading
// one where it meant the other hands a model an identifier that does not
// exist. The path is asserted on both sides because it is sent trimmed and
// echoed back as the heading of the render.
func TestListProjectStatuses_Success(t *testing.T) {
	handler := testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"scanProfileStatuses": func(w http.ResponseWriter, r *http.Request) {
			vars, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Errorf("ParseGraphQLVariables error: %v", err)
				return
			}
			if got := vars["fullPath"]; got != "group/project" {
				t.Errorf("fullPath = %v, want group/project", got)
			}
			testutil.RespondGraphQL(w, http.StatusOK, `{"project":{"scanProfileStatuses":[
				{"status":"ACTIVE","scanProfile":{"id":"gid://gitlab/Security::ScanProfile/31","name":"Nightly deep scan","scanType":"dependency_scanning"}},
				{"status":"NOT_CONFIGURED","scanProfile":{"id":"gid://gitlab/Security::ScanProfile/48","name":"Baseline secrets","scanType":"secret_detection"}}
			]}}`)
		},
	})
	client := testutil.NewTestClient(t, handler)

	out, err := ListProjectStatuses(context.Background(), client, ListProjectStatusesInput{ProjectFullPath: "  group/project  "})
	if err != nil {
		t.Fatalf("ListProjectStatuses() unexpected error: %v", err)
	}
	if out.ProjectFullPath != "group/project" {
		t.Errorf("ListProjectStatuses() path = %q, want the trimmed group/project", out.ProjectFullPath)
	}
	want := []ScanProfileStatus{
		{Status: "ACTIVE", ScanProfile: ScanProfile{
			ID: "gid://gitlab/Security::ScanProfile/31", Name: "Nightly deep scan", ScanType: "dependency_scanning",
		}},
		{Status: "NOT_CONFIGURED", ScanProfile: ScanProfile{
			ID: "gid://gitlab/Security::ScanProfile/48", Name: "Baseline secrets", ScanType: "secret_detection",
		}},
	}
	for i := range want {
		want[i].ScanProfile.ProjectCount = new(0)
	}
	if !reflect.DeepEqual(out.Statuses, want) {
		t.Errorf("ListProjectStatuses() statuses =\n%+v\nwant:\n%+v", out.Statuses, want)
	}
}

// TestListProjectStatuses_Validation verifies the required-path guard.
func TestListProjectStatuses_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("handler should not be called on validation failure")
		w.WriteHeader(http.StatusOK)
	}))
	if _, err := ListProjectStatuses(context.Background(), client, ListProjectStatusesInput{ProjectFullPath: "  "}); err == nil {
		t.Fatal("ListProjectStatuses() expected validation error, got nil")
	}
}

// TestListProjectStatuses_NotFound verifies a null project surfaces a wrapped
// not-found error.
func TestListProjectStatuses_NotFound(t *testing.T) {
	handler := testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"scanProfileStatuses": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"project":null}`)
		},
	})
	client := testutil.NewTestClient(t, handler)

	if _, err := ListProjectStatuses(context.Background(), client, ListProjectStatusesInput{ProjectFullPath: "group/missing"}); err == nil {
		t.Fatal("ListProjectStatuses() expected not-found error, got nil")
	}
}

// mutationHints is the guidance section every mutation render closes with.
const mutationHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'security_scan_profile.list_project_statuses' to see which scan profiles a project carries now\n" +
	"- Use action 'vulnerability.list' to read the vulnerabilities a scan found\n"

// TestFormatMutationMarkdown covers the attach/detach confirmation renderer.
// The whole render is compared rather than a set of substrings: a substring
// assertion passes on a row that landed outside the block it was meant for.
func TestFormatMutationMarkdown(t *testing.T) {
	md := FormatMutationMarkdown(MutationOutput{
		Status: "success", Message: "Successfully attached security scan profile.",
		SecurityScanProfileID: "dependency_scanning",
		ProjectIDs:            []int64{7, 8}, GroupIDs: []int64{3},
	})

	want := "## Security Scan Profile\n\n" +
		"- **Result**: Successfully attached security scan profile.\n" +
		"- **Status**: success\n" +
		"- **Profile**: `dependency_scanning`\n" +
		"- **Projects**: 7, 8\n" +
		"- **Groups**: 3\n" +
		mutationHints

	if md != want {
		t.Errorf("FormatMutationMarkdown() =\n%s\nwant:\n%s", md, want)
	}
}

// TestFormatMutationMarkdown_NoTargets verifies that a confirmation naming no
// projects and no groups writes neither row: an absent value is never a label
// with nothing after it.
func TestFormatMutationMarkdown_NoTargets(t *testing.T) {
	md := FormatMutationMarkdown(MutationOutput{
		Status: "success", Message: "Successfully detached security scan profile.",
		SecurityScanProfileID: "42",
	})

	want := "## Security Scan Profile\n\n" +
		"- **Result**: Successfully detached security scan profile.\n" +
		"- **Status**: success\n" +
		"- **Profile**: `42`\n" +
		mutationHints

	if md != want {
		t.Errorf("FormatMutationMarkdown() =\n%s\nwant:\n%s", md, want)
	}
}

// TestFormatMutationMarkdown_HostileProfileID verifies that the identifier the
// caller supplied cannot open a heading, a list item or a raw tag: it is shown
// inside a code span, where nothing is Markdown.
func TestFormatMutationMarkdown_HostileProfileID(t *testing.T) {
	md := FormatMutationMarkdown(MutationOutput{
		Status:                "success",
		Message:               "Successfully attached security scan profile.",
		SecurityScanProfileID: "x\n## injected\n<a href=\"http://attacker.invalid\">x</a>",
	})

	want := "## Security Scan Profile\n\n" +
		"- **Result**: Successfully attached security scan profile.\n" +
		"- **Status**: success\n" +
		"- **Profile**: `x ## injected <a href=\"http://attacker.invalid\">x</a>`\n" +
		mutationHints

	if md != want {
		t.Errorf("FormatMutationMarkdown() =\n%s\nwant:\n%s", md, want)
	}
}

// TestFormatListProjectStatusesMarkdown covers the populated and empty
// renders. The profile ID is a column because it is what the detach action
// takes, and nothing else in the surface hands it to a reader.
func TestFormatListProjectStatusesMarkdown(t *testing.T) {
	empty := FormatListProjectStatusesMarkdown(ListProjectStatusesOutput{ProjectFullPath: "g/p"})
	if want := "No scan profile statuses found.\n"; empty != want {
		t.Errorf("empty markdown = %q, want %q", empty, want)
	}

	md := FormatListProjectStatusesMarkdown(ListProjectStatusesOutput{
		ProjectFullPath: "g/p",
		Statuses: []ScanProfileStatus{{
			Status: "ACTIVE", ScanProfile: ScanProfile{ID: "51", Name: "Default", ScanType: "sast"},
		}, {
			Status: "FAILED", ConsecutiveFailureCount: 3, LastScanAt: "2026-05-06T07:08:09Z", BuildID: 90,
			ScanProfile: ScanProfile{ID: "52", Name: "Ours", ScanType: "sast", Triggers: []string{"GIT_PUSH_EVENT", "MERGE_REQUEST_PIPELINE"}},
		}},
	})

	want := "## Scan Profile Statuses: g/p (2)\n\n" +
		"| ID | Scan Type | Profile | Status | Last Scan | Job | Failed in a Row | Triggers |\n" +
		"| --- | --- | --- | --- | --- | --- | --- | --- |\n" +
		"| `51` | sast | Default | ACTIVE |  |  | 0 |  |\n" +
		"| `52` | sast | Ours | FAILED | 6 May 2026 07:08 UTC | 90 | 3 | GIT_PUSH_EVENT, MERGE_REQUEST_PIPELINE |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'security_scan_profile.attach' to attach a scan profile to more projects or groups\n" +
		"- Use action 'security_scan_profile.detach' to detach one, naming the profile ID above\n"

	if md != want {
		t.Errorf("FormatListProjectStatusesMarkdown() =\n%s\nwant:\n%s", md, want)
	}
	if strings.Contains(md, toolutil.HintPreserveLinks) {
		t.Error("the list tells the model to keep links a table without links cannot have")
	}
}

// TestFormatListProjectStatusesMarkdown_TriggerSettings verifies that what a
// profile's triggers are configured to do reaches a reader of the card: one
// row a trigger that sets something, the settings in name order, each kind of
// value as text, and nothing GitLab wrote able to open a cell. A trigger that
// sets nothing adds no row, and profiles that set nothing add no table.
func TestFormatListProjectStatusesMarkdown_TriggerSettings(t *testing.T) {
	status := func(settings ...TriggerSetting) ListProjectStatusesOutput {
		return ListProjectStatusesOutput{ProjectFullPath: "g/p", Statuses: []ScanProfileStatus{{
			Status: "ACTIVE", ScanProfile: ScanProfile{ID: "52", Name: "Ours | theirs", ScanType: "sast", TriggerSettings: settings},
		}}}
	}

	md := FormatListProjectStatusesMarkdown(status(
		TriggerSetting{TriggerType: "GIT_PUSH_EVENT", Configuration: map[string]any{
			"severityLevel":      "HIGH",
			"excludedPaths":      []any{"spec", "a|b"},
			"maxDepth":           float64(12000000),
			"includeDevelopment": false,
		}},
		TriggerSetting{TriggerType: "MERGE_REQUEST_PIPELINE"},
	))
	want := "\n### Trigger Settings\n\n" +
		"| ID | Profile | Trigger | Settings |\n" +
		"| --- | --- | --- | --- |\n" +
		"| `52` | " + toolutil.EscapeMdTableCell("Ours | theirs") + " | GIT_PUSH_EVENT | " +
		toolutil.EscapeMdTableCell("excludedPaths: spec, a|b") + " / includeDevelopment: false / maxDepth: 12000000 / severityLevel: HIGH |\n" +
		"\n---\n"
	if !strings.Contains(md, want) {
		t.Errorf("FormatListProjectStatusesMarkdown() =\n%s\nwant it to carry:\n%s", md, want)
	}

	if unset := FormatListProjectStatusesMarkdown(status(TriggerSetting{TriggerType: "GIT_PUSH_EVENT"})); strings.Contains(unset, "Trigger Settings") {
		t.Errorf("a profile that sets nothing renders a settings table:\n%s", unset)
	}
}

// TestActionSpecs_Metadata verifies the canonical action set, editions, and
// destructive/read-only classification.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)
	if len(specs) != 3 {
		t.Fatalf("ActionSpecs() = %d specs, want 3", len(specs))
	}
	byName := make(map[string]toolutil.ActionSpec, len(specs))
	for _, s := range specs {
		byName[s.Name] = s
		if s.Edition != "ultimate" {
			t.Errorf("action %q edition = %q, want ultimate", s.Name, s.Edition)
		}
		if s.OwnerPackage != "securityscanprofiles" {
			t.Errorf("action %q owner = %q", s.Name, s.OwnerPackage)
		}
	}
	if !byName["detach"].Destructive {
		t.Error("detach should be destructive")
	}
	if !byName["list_project_statuses"].ReadOnly {
		t.Error("list_project_statuses should be read-only")
	}
	if byName["attach"].Destructive {
		t.Error("attach should not be destructive")
	}
}

// TestActionSpecs_ActionIDs_NameActionsThatExist holds the domain.action
// constants the markdown hints and the related lists are built from against
// the spec names they claim to address. Nothing in the repository validates a
// related_actions entry or a hint target, so a misspelling passes every gate
// and answers a model "unknown action" the moment it follows the hint.
func TestActionSpecs_ActionIDs_NameActionsThatExist(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)
	own := make(map[string]bool, len(specs))
	for _, s := range specs {
		own["security_scan_profile."+s.Name] = true
	}
	for _, id := range []string{actionAttach, actionDetach, actionListProjectStatuses} {
		t.Run(id, func(t *testing.T) {
			if !own[id] {
				t.Errorf("constant %q names no action this package registers (registered: %v)", id, own)
			}
		})
	}
	// The two foreign IDs are the only actions outside this package the specs
	// and hints are allowed to send a model to; both are checked against the
	// catalog by hand, since nothing here can see it.
	neighbors := map[string]bool{actionProjectGet: true, actionVulnList: true}
	for _, s := range specs {
		for _, rel := range s.RelatedActions {
			if !own[rel] && !neighbors[rel] {
				t.Errorf("action %q relates to %q, which is neither ours nor a declared neighbor", s.Name, rel)
			}
		}
	}
}

// scanTypesRefusedByName are the SecurityScanProfileType values GitLab defines
// no default profile for, each with the evidence, read from GitLab's source at
// 19.5.0-pre (5041f73d695) and at every stable branch from 18-7 to 19-4.
// Attach refuses them by name, so [DefaultProfileNames] leaves them out
// and the description names them instead. A value added here that the enum no
// longer holds fails the test below, so the table cannot outlive its reason.
var scanTypesRefusedByName = map[string]string{
	"container_scanning": "Security::DefaultScanProfilesHelper builds no container scanning profile at any release from 18.7 to 19.5, nor on master on 2026-10-29",
}

// presetsOfScanType are the scan types whose default profiles are named by
// preset key rather than by scan type: GitLab 19.4 builds one Triage and
// Remediation profile per entry of
// Security::ScanProfiles::Configuration::Defaults::TriageAndRemediation::PRESETS
// and keys each as triage_and_remediation_<preset>, so the bare scan type
// matches none of them.
var presetsOfScanType = map[string][]string{
	"triage_and_remediation": {"conservative", "standard", "proactive"},
}

// presetsBesideTheScanType are the scan types that have a default profile
// under their own name and further ones under a preset key: GitLab 19.6 builds
// a second business logic profile, Security Review, keyed
// business_logic_security_review (SECURITY_REVIEW_PRESET_KEY of
// Security::DefaultScanProfilesHelper), which posts its findings as review
// threads.
var presetsBesideTheScanType = map[string][]string{
	"business_logic": {"security_review"},
}

// scanTypesRenamedInTheEnum maps an enum value GitLab renamed without renaming
// the scan type behind it to the scan type attach takes: 19.8 serves the
// skillguard scan type as SKILL_ANALYZER (value 'SKILL_ANALYZER', value:
// 'skillguard' in ee/app/graphql/types/security/scan_profile_type_enum.rb),
// and the default profile's key is still the scan type.
var scanTypesRenamedInTheEnum = map[string]string{"skill_analyzer": "skillguard"}

// listedValues splits a sentence fragment listing values, "a, b, or c", into
// the values it names, sorted.
func listedValues(fragment string) []string {
	fragment = strings.ReplaceAll(fragment, ", or ", ", ")
	values := strings.Split(fragment, ", ")
	slices.Sort(values)
	return values
}

// pinnedEnum returns the values the pinned GitLab schema declares for the enum
// named typeName, sorted.
func pinnedEnum(t *testing.T, typeName string) []string {
	t.Helper()
	schema, err := graphqlschema.Schema()
	if err != nil {
		t.Fatalf("graphqlschema.Schema() error: %v", err)
	}
	definition, ok := schema.Types[typeName]
	if !ok || len(definition.EnumValues) == 0 {
		t.Fatalf("the pinned schema declares no enum %s", typeName)
	}
	values := make([]string, 0, len(definition.EnumValues))
	for _, value := range definition.EnumValues {
		values = append(values, value.Name)
	}
	slices.Sort(values)
	return values
}

// TestDefaultProfileNames_AreTheSchemaScanTypesThatHaveADefaultProfile holds
// the names attach is described as taking to the SecurityScanProfileType enum
// of the pinned schema. The two differ on purpose, by the scan types GitLab
// builds no default profile for and by the presets one scan type is offered
// through, and both differences are declared in the tables above. What the
// test catches is everything else: a scan type GitLab adds at a re-pin, which
// fails here until someone decides whether attach takes it by name, and a
// name the list offers that the enum never had. The list used to offer
// container_scanning, which no GitLab release builds a default profile for,
// and it left out the three names GitLab 19.2 and 19.4 added.
func TestDefaultProfileNames_AreTheSchemaScanTypesThatHaveADefaultProfile(t *testing.T) {
	enum := pinnedEnum(t, "SecurityScanProfileType")
	var want []string
	for _, value := range enum {
		scanType := strings.ToLower(value)
		if renamed, ok := scanTypesRenamedInTheEnum[scanType]; ok {
			scanType = renamed
		}
		if _, refused := scanTypesRefusedByName[scanType]; refused {
			continue
		}
		presets, byPreset := presetsOfScanType[scanType]
		if !byPreset {
			want = append(want, scanType)
			presets = presetsBesideTheScanType[scanType]
		}
		for _, preset := range presets {
			want = append(want, scanType+"_"+preset)
		}
	}
	slices.Sort(want)
	if got := listedValues(DefaultProfileNames); !slices.Equal(got, want) {
		t.Errorf("DefaultProfileNames lists %v, want the pinned SecurityScanProfileType %v less the declared refusals, with the declared presets: %v", got, enum, want)
	}

	declared := slices.Concat(slices.Collect(maps.Keys(scanTypesRefusedByName)), slices.Collect(maps.Keys(presetsOfScanType)),
		slices.Collect(maps.Keys(presetsBesideTheScanType)), slices.Collect(maps.Keys(scanTypesRenamedInTheEnum)))
	for _, scanType := range declared {
		t.Run(scanType, func(t *testing.T) {
			if !slices.Contains(enum, strings.ToUpper(scanType)) {
				t.Errorf("%q is declared, but the pinned SecurityScanProfileType %v no longer has it", scanType, enum)
			}
		})
	}
}

// TestAttach_ServedText_OffersTheDefaultProfilesAndNamesTheRefusals verifies
// that the two texts a model reads before an attach, the input's description
// as the built schema serves it and the usage line, offer the list the test
// above holds to the schema, the release each name needs, and the scan types
// attach refuses by name; the hint a refused attach carries is held by
// TestAttach_ScanTypeWithoutDefaultProfile_HintOffersTheDefaultProfiles, and
// the meta group description by a test in internal/tools. The description is
// a struct tag and cannot be built from the constants, so it is the text that
// could drift on its own.
func TestAttach_ServedText_OffersTheDefaultProfilesAndNamesTheRefusals(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	var attach toolutil.ActionSpec
	for _, spec := range ActionSpecs(client) {
		if spec.Name == "attach" {
			attach = spec
		}
	}
	properties, _ := attach.Route.InputSchema["properties"].(map[string]any)
	property, _ := properties["security_scan_profile_id"].(map[string]any)
	description, _ := property["description"].(string)

	texts := map[string]string{"description": description, "usage": attach.Usage}
	for name, text := range texts {
		t.Run(name, func(t *testing.T) {
			for _, want := range []string{DefaultProfileNames, DefaultProfileFloors, RefusedByName} {
				if !strings.Contains(text, want) {
					t.Errorf("%s = %q, want it to carry %q", name, text, want)
				}
			}
		})
	}
}

// TestDefaultProfileSentences_HeldToTheScanTypeTables holds the two sentences
// every text offering the default profile names adds to the tables the test
// of the names reads: every scan type refused, and the bare type of every
// preset family, is named in the refusal, and every name offered past
// secret_detection, which is as old as scan profiles, is given its release,
// so a name added to the list without a floor fails here.
func TestDefaultProfileSentences_HeldToTheScanTypeTables(t *testing.T) {
	for scanType := range scanTypesRefusedByName {
		t.Run("refused "+scanType, func(t *testing.T) {
			if !strings.Contains(RefusedByName, scanType+" ") {
				t.Errorf("RefusedByName = %q, want it to name %s", RefusedByName, scanType)
			}
		})
	}
	for scanType := range presetsOfScanType {
		t.Run("bare "+scanType, func(t *testing.T) {
			if !strings.Contains(RefusedByName, "bare "+scanType+" ") {
				t.Errorf("RefusedByName = %q, want it to name the bare %s", RefusedByName, scanType)
			}
			if !strings.Contains(DefaultProfileFloors, scanType+" presets need ") {
				t.Errorf("DefaultProfileFloors = %q, want it to give the %s presets their release", DefaultProfileFloors, scanType)
			}
		})
	}
	for _, name := range listedValues(DefaultProfileNames) {
		if name == "secret_detection" || presetFamily(name) != "" {
			continue
		}
		t.Run("floor "+name, func(t *testing.T) {
			if !strings.Contains(DefaultProfileFloors, name+" needs ") {
				t.Errorf("DefaultProfileFloors = %q, want it to say which release %s needs", DefaultProfileFloors, name)
			}
		})
	}
}

// presetFamily returns the scan type a default profile name is a preset of,
// or "" for a name that is a scan type itself.
func presetFamily(name string) string {
	for scanType, presets := range presetsOfScanType {
		for _, preset := range presets {
			if name == scanType+"_"+preset {
				return scanType
			}
		}
	}
	return ""
}

// TestDescriptionList_StatusesAreTheSchemaEnum holds the statuses the list
// tool's description names to the ScanProfileStatus enum client-go's statuses
// query decodes, so a status GitLab adds is a failure here rather than a
// value the description never mentions.
func TestDescriptionList_StatusesAreTheSchemaEnum(t *testing.T) {
	_, rest, found := strings.Cut(descriptionList, "profile status (")
	listed, _, closed := strings.Cut(rest, ")")
	if !found || !closed {
		t.Fatalf("descriptionList = %q, want it to list the statuses in parentheses after %q", descriptionList, "profile status")
	}
	if got, want := listedValues(listed), pinnedEnum(t, "ScanProfileStatus"); !slices.Equal(got, want) {
		t.Errorf("descriptionList names the statuses %v, want the pinned ScanProfileStatus %v", got, want)
	}
}

// equalStrings reports whether an any value decoded from JSON equals the
// expected slice of strings.
func equalStrings(got any, want []string) bool {
	list, ok := got.([]any)
	if !ok || len(list) != len(want) {
		return false
	}
	strs := make([]string, len(list))
	for i, v := range list {
		s, isStr := v.(string)
		if !isStr {
			return false
		}
		strs[i] = s
	}
	return slices.Equal(strs, want)
}
