// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// filters_test.go holds the listing's newer filters to what each sends, to the
// oldest document that carries it and to what is refused before a request, and
// the get to reading one version by its name.
package cicatalog

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// emptyCatalogPage answers a listing that found nothing.
const emptyCatalogPage = `{"ciCatalogResources": {"nodes": [], "pageInfo": {"hasNextPage": false, "hasPreviousPage": false}}}`

// recordedDocument is one GraphQL request as the mock received it.
type recordedDocument struct {
	query string
	vars  map[string]any
}

// recordDocuments answers every request naming root with data and keeps what
// was sent.
func recordDocuments(t *testing.T, root, data string, sent *[]recordedDocument) http.Handler {
	t.Helper()
	return graphqlMux(map[string]http.HandlerFunc{
		root: func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Query     string         `json:"query"`
				Variables map[string]any `json:"variables"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode the request: %v", err)
				testutil.RespondGraphQL(w, http.StatusOK, `{}`)
				return
			}
			*sent = append(*sent, recordedDocument{query: body.Query, vars: body.Variables})
			testutil.RespondGraphQL(w, http.StatusOK, data)
		},
	})
}

// TestList_Filters_SendTheirVariablesOnTheOldestDocument verifies that each
// filter reaches GitLab under the variable the schema declares, and that the
// document naming it is the one for the oldest GitLab that has it: a document
// naming an argument an instance does not have is refused whole, so a caller
// filtering by topic must not be sent one that names a 19.7 argument.
func TestList_Filters_SendTheirVariablesOnTheOldestDocument(t *testing.T) {
	tests := []struct {
		name     string
		input    ListInput
		document string
		vars     map[string]any
	}{
		{"nothing set", ListInput{}, queryListResources, map[string]any{}},
		{"topics", ListInput{Topics: []string{"ruby", "go"}}, queryListResources, map[string]any{"topics": []any{"ruby", "go"}}},
		{"verification level", ListInput{VerificationLevel: "GITLAB_MAINTAINED"}, queryListResources, map[string]any{"verificationLevel": "GITLAB_MAINTAINED"}},
		{
			"access level",
			ListInput{Scope: "NAMESPACES", MinAccessLevel: "MAINTAINER", Topics: []string{"go"}},
			queryListResourcesByAccess,
			map[string]any{"scope": "NAMESPACES", "minAccessLevel": "MAINTAINER", "topics": []any{"go"}},
		},
		{
			"groups",
			ListInput{GroupIDs: []int64{24, 7}},
			queryListResourcesByGroup,
			map[string]any{"groupIds": []any{"gid://gitlab/Group/24", "gid://gitlab/Group/7"}},
		},
		{
			"groups and access level",
			ListInput{GroupIDs: []int64{24}, Scope: "NAMESPACES", MinAccessLevel: "OWNER"},
			queryListResourcesByGroup,
			map[string]any{"groupIds": []any{"gid://gitlab/Group/24"}, "scope": "NAMESPACES", "minAccessLevel": "OWNER"},
		},
		{
			"excluded verification level",
			ListInput{ExcludeVerificationLevel: "UNVERIFIED", GroupIDs: []int64{24}},
			queryListResourcesExcluding,
			map[string]any{"excludeVerificationLevel": "UNVERIFIED", "groupIds": []any{"gid://gitlab/Group/24"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent []recordedDocument
			client := testutil.NewTestClient(t, recordDocuments(t, "ciCatalogResources", emptyCatalogPage, &sent))
			if _, err := List(t.Context(), client, tt.input); err != nil {
				t.Fatalf("List() error = %v", err)
			}
			if len(sent) != 1 {
				t.Fatalf("sent %d requests, want 1", len(sent))
			}
			if sent[0].query != tt.document {
				t.Errorf("sent the document\n%s\nwant\n%s", sent[0].query, tt.document)
			}
			delete(sent[0].vars, "first")
			if !reflect.DeepEqual(sent[0].vars, tt.vars) {
				t.Errorf("variables = %v, want %v", sent[0].vars, tt.vars)
			}
		})
	}
}

// TestList_Filters_RefusedBeforeAnyRequest verifies that a filter GitLab would
// read past, or could not read at all, is refused with what to send instead:
// GitLab applies minAccessLevel in the NAMESPACES scope alone and lists the
// whole catalog without a word in the other.
func TestList_Filters_RefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name  string
		input ListInput
		want  string
	}{
		{"access level without a scope", ListInput{MinAccessLevel: "OWNER"}, "set scope to NAMESPACES"},
		{"access level in the whole catalog", ListInput{MinAccessLevel: "OWNER", Scope: "ALL"}, "set scope to NAMESPACES"},
		{"a group ID that names no group", ListInput{GroupIDs: []int64{24, 0}}, "group_ids"},
		{"a level both asked for and excluded", ListInput{VerificationLevel: "UNVERIFIED", ExcludeVerificationLevel: "UNVERIFIED"}, "exclude_verification_level"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent []recordedDocument
			client := testutil.NewTestClient(t, recordDocuments(t, "ciCatalogResources", emptyCatalogPage, &sent))
			_, err := List(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("List() error = %v, want it to say %q", err, tt.want)
			}
			if len(sent) != 0 {
				t.Errorf("sent %d requests, want none", len(sent))
			}
		})
	}
}

// TestQueryListResources_EveryDocument_SelectsTheSame verifies that the four
// listing documents differ in the filters they name and in nothing else, so a
// caller who adds a filter reads the same fields.
func TestQueryListResources_EveryDocument_SelectsTheSame(t *testing.T) {
	want := documentFields(t, queryListResources)
	for name, document := range map[string]string{
		"by access": queryListResourcesByAccess,
		"by group":  queryListResourcesByGroup,
		"excluding": queryListResourcesExcluding,
	} {
		t.Run(name, func(t *testing.T) {
			if got := documentFields(t, document); !slices.Equal(got, want) {
				t.Errorf("selects %+v, want %+v", got, want)
			}
		})
	}
}

// TestGet_Version_ReadsThatVersion verifies that a version is sent to both
// version connections, that its components and README are the ones published,
// and that the resource then names no latest version: the one read is the one
// asked for, whatever has been released since.
func TestGet_Version_ReadsThatVersion(t *testing.T) {
	var sent []recordedDocument
	client := testutil.NewTestClient(t, recordDocuments(t, "ciCatalogResource", `{"ciCatalogResource": `+sampleResourceNode+`}`, &sent))
	out, err := Get(t.Context(), client, GetInput{FullPath: "my-group/go-pipeline", Version: "2.1.0"})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(sent) != 1 || !reflect.DeepEqual(sent[0].vars, map[string]any{"fullPath": "my-group/go-pipeline", "version": "2.1.0"}) {
		t.Fatalf("sent %+v, want one request naming the resource and the version", sent)
	}
	if out.Resource.LatestVersionName != "" {
		t.Errorf("LatestVersionName = %q, want none for a version asked for by name", out.Resource.LatestVersionName)
	}
	if len(out.Resource.Components) != 2 || out.Resource.Readme == "" {
		t.Errorf("components = %d and readme = %q, want the version's own", len(out.Resource.Components), out.Resource.Readme)
	}
}

// TestFormatGetMarkdown_NamedVersion_IsNotCalledTheLatest verifies that the
// card of a version asked for by name says which version its components and
// README are of.
func TestFormatGetMarkdown_NamedVersion_IsNotCalledTheLatest(t *testing.T) {
	got := FormatGetMarkdown(GetOutput{Resource: ResourceDetail{
		ResourceItem: ResourceItem{Name: "go-pipeline", FullPath: "my-group/go-pipeline"},
		Versions:     []VersionItem{{Name: "1.0.0"}},
		Components:   []ComponentItem{{Name: "build", IncludePath: "gitlab.example.com/my-group/go-pipeline/build@1.0.0"}},
		Readme:       "# One",
	}})
	for _, want := range []string{"### Components (Version 1.0.0)", "### README (Version 1.0.0)"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card = %s\nwant it to hold %q", got, want)
			}
		})
	}
	if strings.Contains(got, "Latest Version") {
		t.Errorf("card = %s\nwant no version called the latest", got)
	}
}

// TestGet_VersionNotPublished_SaysWhatToSend verifies that a version the
// resource never published is an error rather than a resource with no
// versions, which reads as a resource that has none.
func TestGet_VersionNotPublished_SaysWhatToSend(t *testing.T) {
	var sent []recordedDocument
	client := testutil.NewTestClient(t, recordDocuments(t, "ciCatalogResource", `{"ciCatalogResource": {
		"id": "gid://gitlab/Ci::CatalogResource/1", "name": "go-pipeline", "fullPath": "my-group/go-pipeline", "webPath": "/explore/catalog/my-group/go-pipeline",
		"starCount": 0, "starrersPath": "", "last30DayUsageCount": 0, "archived": false, "topics": [],
		"versions": {"nodes": []}, "latestVersion": {"nodes": []}
	}}`, &sent))
	_, err := Get(t.Context(), client, GetInput{FullPath: "my-group/go-pipeline", Version: "9.9.9"})
	if err == nil {
		t.Fatal("Get() error = nil, want one naming the version")
	}
	// A name in versions is the release's tag, a leading v included, less its
	// build metadata, which GitLab does not keep.
	for _, want := range []string{`"9.9.9"`, "omit version", "1.0.0+build"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Get() error = %v, want it to say %q", err, want)
			}
		})
	}
}

// TestGet_VersionsAskedForAllNull_AreSaidToBeWithheld verifies that a version
// asked for by name or by number that GitLab answered null is reported as one
// the credential may not read, rather than as one the resource does not have.
func TestGet_VersionsAskedForAllNull_AreSaidToBeWithheld(t *testing.T) {
	for name, input := range map[string]GetInput{
		"by name":   {FullPath: "g/r", Version: "1.0.0"},
		"by number": {FullPath: "g/r", VersionSearch: "1."},
	} {
		t.Run(name, func(t *testing.T) {
			var sent []recordedDocument
			client := testutil.NewTestClient(t, recordDocuments(t, "ciCatalogResource", `{"ciCatalogResource": {
				"id": "gid://gitlab/Ci::CatalogResource/1", "name": "r", "fullPath": "g/r",
				"versions": {"nodes": [null]}, "latestVersion": {"nodes": [null]}
			}}`, &sent))
			_, err := Get(t.Context(), client, input)
			if err == nil || !strings.Contains(err.Error(), "answered 1 of the resource's versions and components null") ||
				strings.Contains(err.Error(), "has no version") {
				t.Errorf("Get() error = %v, want it to say the version was withheld", err)
			}
		})
	}
}

// TestGet_NullVersionWithGitLabErrors_NamesGitLabsReason verifies that a
// version GitLab answered null with a top-level error beside it is accounted
// for by that error: it is the answer to a call that asked for the version,
// and the card of one that did not names it, and neither says that GitLab
// gave no error or that the credential may not read the version.
func TestGet_NullVersionWithGitLabErrors_NamesGitLabsReason(t *testing.T) {
	const reason = "Internal server | error"
	const older = `{"id": "gid://gitlab/Ci::Catalog::Resources::Version/2", "name": "v1.0.0"}`
	for _, tt := range []struct {
		name     string
		input    GetInput
		versions string
		// refused is whether the reason is the call's error rather than a
		// next step of the card.
		refused bool
	}{
		{name: "asked for by name", input: GetInput{FullPath: "g/r", Version: "v1.0.0"}, versions: `{"nodes": [null]}`, refused: true},
		{name: "asked for by number", input: GetInput{FullPath: "g/r", VersionSearch: "1."}, versions: `null`, refused: true},
		{name: "one of those found by number", input: GetInput{FullPath: "g/r", VersionSearch: "1."}, versions: `{"nodes": [null, ` + older + `]}`},
		{name: "not asked for", input: GetInput{FullPath: "g/r"}, versions: `{"nodes": [null]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{
				"ciCatalogResource": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, http.StatusOK, `{"data": {"ciCatalogResource": {
						"id": "gid://gitlab/Ci::CatalogResource/1", "name": "r", "fullPath": "g/r",
						"versions": `+tt.versions+`, "latestVersion": {"nodes": [null]}
					}}, "errors": [{"message": "`+reason+`", "path": ["ciCatalogResource", "versions", "nodes", 0]}]}`)
				},
			}))
			out, err := Get(t.Context(), client, tt.input)
			if (err != nil) != tt.refused {
				t.Fatalf("Get() = %+v, error %v, want an error: %t", out, err, tt.refused)
			}
			said, want := FormatGetMarkdown(out), "GitLab answered this resource in part (get_catalog_resource GraphQL errors: Internal server &#124; error)"
			if tt.refused {
				said, want = err.Error(), "get_catalog_resource GraphQL errors: "+reason
			}
			if !strings.Contains(said, want) {
				t.Errorf("answer = %s\nwant it to say %q", said, want)
			}
			for _, wrong := range []string{"with no error", "the credential may not read", "has no version"} {
				if strings.Contains(said, wrong) {
					t.Errorf("answer = %s\nwant it not to say %q, which GitLab's error contradicts", said, wrong)
				}
			}
		})
	}
}

// TestGet_VersionSearch_ReadsTheVersionsFound verifies that a search goes to
// both version connections, on the document that names it, and that the
// resource then names no latest version.
func TestGet_VersionSearch_ReadsTheVersionsFound(t *testing.T) {
	var sent []recordedDocument
	client := testutil.NewTestClient(t, recordDocuments(t, "ciCatalogResource", `{"ciCatalogResource": `+sampleResourceNode+`}`, &sent))
	out, err := Get(t.Context(), client, GetInput{ID: "gid://gitlab/Ci::CatalogResource/1", VersionSearch: "2."})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(sent) != 1 || sent[0].query != queryGetResourceSearching ||
		!reflect.DeepEqual(sent[0].vars, map[string]any{"id": "gid://gitlab/Ci::CatalogResource/1", "versionSearch": "2."}) {
		t.Fatalf("sent %+v, want one searching document naming the resource and the text", sent)
	}
	if out.Resource.LatestVersionName != "" || len(out.Resource.Versions) == 0 {
		t.Errorf("latest = %q and %d versions, want none called the latest and the ones found", out.Resource.LatestVersionName, len(out.Resource.Versions))
	}
	if card := FormatGetMarkdown(out); strings.Contains(card, "Latest Version") {
		t.Errorf("card = %s\nwant no version called the latest", card)
	}
}

// TestGet_VersionSearchFindsNone_SaysWhatToSend verifies that a search no
// version answers is an error saying what the search reads.
func TestGet_VersionSearchFindsNone_SaysWhatToSend(t *testing.T) {
	var sent []recordedDocument
	client := testutil.NewTestClient(t, recordDocuments(t, "ciCatalogResource", `{"ciCatalogResource": {
		"id": "gid://gitlab/Ci::CatalogResource/1", "name": "go-pipeline", "fullPath": "my-group/go-pipeline",
		"versions": {"nodes": []}, "latestVersion": {"nodes": []}
	}}`, &sent))
	_, err := Get(t.Context(), client, GetInput{FullPath: "my-group/go-pipeline", VersionSearch: "v2"})
	if err == nil {
		t.Fatal("Get() error = nil, want one naming the search")
	}
	for _, want := range []string{`"v2"`, "without a leading v", "omit version_search"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Get() error = %v, want it to say %q", err, want)
			}
		})
	}
}

// TestGet_VersionAndSearch_AreRefusedBeforeAnyRequest verifies that a name
// and a search together are refused: GitLab reads the name and drops the
// search without a word.
func TestGet_VersionAndSearch_AreRefusedBeforeAnyRequest(t *testing.T) {
	var sent []recordedDocument
	client := testutil.NewTestClient(t, recordDocuments(t, "ciCatalogResource", `{"ciCatalogResource": null}`, &sent))
	_, err := Get(t.Context(), client, GetInput{FullPath: "my-group/go-pipeline", Version: "1.0.0", VersionSearch: "1."})
	if err == nil || !strings.Contains(err.Error(), "version_search") {
		t.Errorf("Get() error = %v, want it to name version_search", err)
	}
	if len(sent) != 0 {
		t.Errorf("sent %d requests, want none", len(sent))
	}
}

// TestQueryGetResource_BothDocuments_SelectTheSame verifies that the two get
// documents differ in how they narrow the versions and in nothing they read.
func TestQueryGetResource_BothDocuments_SelectTheSame(t *testing.T) {
	want := documentFields(t, queryGetResource)
	if got := documentFields(t, queryGetResourceSearching); !slices.Equal(got, want) {
		t.Errorf("the searching document selects %+v, want %+v", got, want)
	}
}

// TestActionSpecs_ListFilters_PublishTheirEnums verifies that the filters
// GitLab closes the list of publish its members.
func TestActionSpecs_ListFilters_PublishTheirEnums(t *testing.T) {
	overrides := catalogActionMeta["gitlab_list_catalog_resources"].overrides
	for name, want := range map[string]toolutil.InputSchemaOverride{
		"verification_level":         toolutil.SchemaEnumOverride("verification_level", "GITLAB_MAINTAINED", "GITLAB_PARTNER_MAINTAINED", "VERIFIED_CREATOR_MAINTAINED", "VERIFIED_CREATOR_SELF_MANAGED", "UNVERIFIED"),
		"exclude_verification_level": toolutil.SchemaEnumOverride("exclude_verification_level", "GITLAB_MAINTAINED", "GITLAB_PARTNER_MAINTAINED", "VERIFIED_CREATOR_MAINTAINED", "VERIFIED_CREATOR_SELF_MANAGED", "UNVERIFIED"),
		"min_access_level":           toolutil.SchemaEnumOverride("min_access_level", "GUEST", "PLANNER", "REPORTER", "SECURITY_MANAGER", "DEVELOPER", "MAINTAINER", "OWNER"),
	} {
		t.Run(name, func(t *testing.T) {
			if !slices.ContainsFunc(overrides, func(got toolutil.InputSchemaOverride) bool { return reflect.DeepEqual(got, want) }) {
				t.Errorf("overrides = %+v, want one equal to %+v", overrides, want)
			}
		})
	}
}
