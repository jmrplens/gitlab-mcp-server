// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// state_reads_test.go holds the two reads of a Terraform state to what they
// add to client-go's: who holds the lock, who and which job wrote a version,
// the page of versions, and the older document an older release is sent.
package terraformstates

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// fullStateJSON is a locked state of a release that serves every field.
const fullStateJSON = `"name":"production","createdAt":"2026-01-02T03:04:05Z","updatedAt":"2026-02-03T04:05:06Z",
	"lockedAt":"2026-03-04T05:06:07Z","lockedByUser":{"id":"gid://gitlab/User/7","username":"alice","name":"Alice","webUrl":"https://gitlab.example.com/alice"},
	"deletedAt":"2026-04-05T06:07:08Z","permanentDeletionAt":"2026-04-12T06:07:08Z","protectionRuleExists":true,
	"latestVersion":` + versionJSON

// versionJSON is a version a job wrote for a user.
const versionJSON = `{"serial":11,"downloadPath":"/dl/one","createdAt":"2026-05-06T07:08:09Z","updatedAt":"2026-06-07T08:09:10Z",
	"createdByUser":{"id":"gid://gitlab/User/8","username":"bob","name":"Bob","webUrl":"https://gitlab.example.com/bob"},
	"job":{"id":"gid://gitlab/Ci::Build/90","name":"apply","webPath":"/group/project/-/jobs/90"}}`

// fullState is [fullStateJSON] as the list answers it.
func fullState() StateItem {
	return StateItem{
		Name: "production", LatestSerial: 11, DownloadPath: "/dl/one",
		LatestVersionCreatedAt: "2026-05-06T07:08:09Z", LatestVersionUpdatedAt: "2026-06-07T08:09:10Z",
		LatestVersionCreatedBy: &UserRef{ID: 8, Username: "bob", Name: "Bob", WebURL: "https://gitlab.example.com/bob"},
		LatestVersionJob:       &JobRef{ID: 90, Name: "apply", WebPath: "/group/project/-/jobs/90"},
		CreatedAt:              "2026-01-02T03:04:05Z", UpdatedAt: "2026-02-03T04:05:06Z",
		LockedAt: "2026-03-04T05:06:07Z", LockedBy: &UserRef{ID: 7, Username: "alice", Name: "Alice", WebURL: "https://gitlab.example.com/alice"},
		DeletedAt: "2026-04-05T06:07:08Z", PermanentDeletionAt: "2026-04-12T06:07:08Z", ProtectionRuleExists: new(true),
	}
}

// TestReads_PublishTheLockTheAuthorsAndTheVersions verifies that both reads
// answer one state the same way, and that the get adds its page of versions.
func TestReads_PublishTheLockTheAuthorsAndTheVersions(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		client := testutil.NewTestClient(t, answering(`{"data":{"project":{"terraformStates":{"count":1,"nodes":[{`+fullStateJSON+`}]}}}}`))
		out, err := List(t.Context(), client, ListInput{ProjectPath: "group/project"})
		if err != nil {
			t.Fatalf(fmtUnexpErr, err)
		}
		if want := []StateItem{fullState()}; !reflect.DeepEqual(out.States, want) {
			t.Errorf("States = %+v, want %+v", out.States, want)
		}
	})
	t.Run("get", func(t *testing.T) {
		client := testutil.NewTestClient(t, answering(`{"data":{"project":{"terraformState":{`+fullStateJSON+
			`,"versions":{"nodes":[`+versionJSON+`,{"serial":10,"createdAt":"2026-05-05T07:08:09Z","updatedAt":"2026-05-05T07:08:09Z","createdByUser":null,"job":null}],"pageInfo":{"hasNextPage":true,"endCursor":"c2"}}}}}}`))
		out, err := Get(t.Context(), client, GetInput{ProjectPath: "group/project", Name: "production"})
		if err != nil {
			t.Fatalf(fmtUnexpErr, err)
		}
		want := fullState()
		want.Versions = []VersionItem{
			{Serial: 11, DownloadPath: "/dl/one", CreatedAt: "2026-05-06T07:08:09Z", UpdatedAt: "2026-06-07T08:09:10Z", CreatedBy: want.LatestVersionCreatedBy, Job: want.LatestVersionJob},
			{Serial: 10, CreatedAt: "2026-05-05T07:08:09Z", UpdatedAt: "2026-05-05T07:08:09Z"},
		}
		want.VersionsPagination = &toolutil.GraphQLForwardPaginationOutput{HasNextPage: true, EndCursor: "c2"}
		if !reflect.DeepEqual(out, want) {
			t.Errorf("Get() = %+v, want %+v", out, want)
		}
	})
}

// TestList_NullStates_AreLeftOutAndNamed verifies that a state GitLab
// answered null is left out rather than published as one of empty values, that
// the card says so, with GitLab's reason when errors[] carries one, and that a
// page of nothing but nulls is an error rather than a project with no states.
func TestList_NullStates_AreLeftOutAndNamed(t *testing.T) {
	const reason = `,"errors":[{"message":"Internal server error","path":["project","terraformStates","nodes",0]}]`
	answer := func(nodes, errs string) string {
		return `{"data":{"project":{"terraformStates":{"count":2,"nodes":[` + nodes + `]}}}` + errs + `}`
	}
	tests := []struct{ name, errs, account string }{
		{"without a reason", "", "answered 1 of the page's items null"},
		{"with GitLab's reason", reason, "Internal server error"},
	}
	for _, tt := range tests {
		t.Run("list "+tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, answering(answer(`null,{`+fullStateJSON+`}`, tt.errs)))
			out, err := List(t.Context(), client, ListInput{ProjectPath: "group/project"})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if want := []StateItem{fullState()}; !reflect.DeepEqual(out.States, want) {
				t.Errorf("States = %+v, want %+v", out.States, want)
			}
			if card := FormatListMarkdown(out); !strings.Contains(card, "answered this page in part") || !strings.Contains(card, tt.account) {
				t.Errorf("card = %q, want it to name the state left out by %q", card, tt.account)
			}
		})
		t.Run("list of nulls alone "+tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, answering(answer("null", tt.errs)))
			out, err := List(t.Context(), client, ListInput{ProjectPath: "group/project"})
			if err == nil || !strings.HasPrefix(err.Error(), "gitlab_list_terraform_states") || !strings.Contains(err.Error(), tt.account) {
				t.Errorf("List() = %+v, %v, want an error naming the null state by %q", out, err, tt.account)
			}
		})
	}
	for errs, want := range map[string]string{"": "unknown rather than none", reason: "Internal server error"} {
		t.Run("the list null, saying "+want, func(t *testing.T) {
			client := testutil.NewTestClient(t, answering(`{"data":{"project":{"terraformStates":{"count":2,"nodes":null}}}`+errs+`}`))
			out, err := List(t.Context(), client, ListInput{ProjectPath: "group/project"})
			if err == nil || !strings.HasPrefix(err.Error(), "gitlab_list_terraform_states") || !strings.Contains(err.Error(), want) {
				t.Errorf("List() = %+v, %v, want an error saying %q", out, err, want)
			}
		})
	}
}

// TestGet_NullVersions_AreLeftOutAndNamed verifies that a version GitLab
// answered null is left out of a state and named by its card, whether or not
// any other is left, as is a list of versions that is null itself, and that
// such a state is not said to have no versions.
func TestGet_NullVersions_AreLeftOutAndNamed(t *testing.T) {
	const unwritten = `"name":"production","createdAt":"2026-01-02T03:04:05Z","updatedAt":"2026-02-03T04:05:06Z","latestVersion":null`
	tests := []struct {
		name, state, nodes string
		serials            []uint64
		account            string
	}{
		{"one of two", fullStateJSON, `[null,` + versionJSON + `]`, []uint64{11}, "answered 1 of the state's versions null"},
		{"every one", fullStateJSON, `[null,null]`, nil, "answered 2 of the state's versions null"},
		{"every one, and no latest version", unwritten, `[null]`, nil, "answered 1 of the state's versions null"},
		{"their list, and no latest version", unwritten, `null`, nil, "answered 1 of the state's versions null"},
		{"none", fullStateJSON, `[` + versionJSON + `]`, []uint64{11}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, answering(`{"data":{"project":{"terraformState":{`+tt.state+
				`,"versions":{"nodes":`+tt.nodes+`}}}}}`))
			out, err := Get(t.Context(), client, GetInput{ProjectPath: "group/project", Name: "production"})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			var serials []uint64
			for _, version := range out.Versions {
				serials = append(serials, version.Serial)
			}
			if !reflect.DeepEqual(serials, tt.serials) {
				t.Errorf("serials = %v, want %v", serials, tt.serials)
			}
			card := FormatStateMarkdown(out)
			if named := strings.Contains(card, "do not read what is shown as all there is"); named != (tt.account != "") || !strings.Contains(card, tt.account) {
				t.Errorf("card = %q, want it to name the versions left out by %q", card, tt.account)
			}
			if strings.Contains(card, "recorded no versions") {
				t.Errorf("card = %q, says the state has no versions, which GitLab did not", card)
			}
		})
	}
}

// answering answers every request with body.
func answering(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, body)
	})
}

// olderRelease refuses a document naming a field GitLab added in 19.0 or
// later, the way GitLab does, answers any other with body, and keeps the
// documents it was sent.
func olderRelease(t *testing.T, sent *[]string, body string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decoding the GraphQL envelope: %v", err)
			http.Error(w, "decoding the GraphQL envelope", http.StatusInternalServerError)
			return
		}
		*sent = append(*sent, request.Query)
		if strings.Contains(request.Query, "protectionRuleExists") {
			testutil.RespondJSON(w, http.StatusOK, `{"errors":[{"message":"Field 'protectionRuleExists' doesn't exist on type 'TerraformState'","extensions":{"code":"undefinedField"}}]}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	})
}

// TestReads_OlderRelease_AreAskedAgainWithTheBaseDocument verifies that a
// release without the newest fields still answers both reads, once each, with
// what it serves, and that a state there says nothing about its protection
// rather than saying there is none.
func TestReads_OlderRelease_AreAskedAgainWithTheBaseDocument(t *testing.T) {
	const state = `{"name":"production","createdAt":"2026-01-02T03:04:05Z","updatedAt":"2026-02-03T04:05:06Z","latestVersion":null}`
	want := StateItem{Name: "production", CreatedAt: "2026-01-02T03:04:05Z", UpdatedAt: "2026-02-03T04:05:06Z"}

	t.Run("list", func(t *testing.T) {
		var sent []string
		client := testutil.NewTestClient(t, olderRelease(t, &sent, `{"data":{"project":{"terraformStates":{"count":1,"nodes":[`+state+`]}}}}`))
		out, err := List(t.Context(), client, ListInput{ProjectPath: "group/project"})
		if err != nil {
			t.Fatalf(fmtUnexpErr, err)
		}
		if !reflect.DeepEqual(out.States, []StateItem{want}) || !reflect.DeepEqual(sent, []string{listStatesQuery, listStatesBaseQuery}) {
			t.Errorf("States = %+v after %d documents, want %+v after the newest and the base one", out.States, len(sent), want)
		}
	})
	t.Run("get", func(t *testing.T) {
		var sent []string
		client := testutil.NewTestClient(t, olderRelease(t, &sent, `{"data":{"project":{"terraformState":`+state+`}}}`))
		out, err := Get(t.Context(), client, GetInput{ProjectPath: "group/project", Name: "production"})
		if err != nil {
			t.Fatalf(fmtUnexpErr, err)
		}
		if !reflect.DeepEqual(out, want) || !reflect.DeepEqual(sent, []string{getStateQuery, getStateBaseQuery}) {
			t.Errorf("Get() = %+v after %d documents, want %+v after the newest and the base one", out, len(sent), want)
		}
	})
	for name, input := range map[string]GetInput{"versions_first": {VersionsFirst: new(5)}, "versions_after": {VersionsAfter: "c1"}} {
		t.Run("get with "+name, func(t *testing.T) {
			var sent []string
			client := testutil.NewTestClient(t, olderRelease(t, &sent, `{"data":{"project":{"terraformState":`+state+`}}}`))
			input.ProjectPath, input.Name = "group/project", "production"
			_, err := Get(t.Context(), client, input)
			if err == nil || !strings.Contains(err.Error(), "GitLab 19.5") || !strings.Contains(err.Error(), name) {
				t.Errorf("Get() error = %v, want it to say the versions need GitLab 19.5 and to omit %s", err, name)
			}
			if len(sent) != 1 {
				t.Errorf("sent %d documents, want the refused one alone", len(sent))
			}
		})
	}
}

// TestGet_FieldGitLabCouldNotResolve_AnswersTheRestAndNamesIt verifies that a
// state GitLab answered beside an error is answered with what it holds, that
// its card names GitLab's reason, and that a latest version lost that way is
// not said to be missing from the state, whether or not a version of the list
// came back null as well.
func TestGet_FieldGitLabCouldNotResolve_AnswersTheRestAndNamesIt(t *testing.T) {
	for name, versions := range map[string]string{"a null version": "[null]", "no version": "[]"} {
		t.Run(name, func(t *testing.T) {
			client := testutil.NewTestClient(t, answering(`{"data":{"project":{"terraformState":{"name":"production","createdAt":"2026-01-02T03:04:05Z",
				"updatedAt":"2026-02-03T04:05:06Z","latestVersion":null,"versions":{"nodes":`+versions+`}}}},
				"errors":[{"message":"Internal server error","path":["project","terraformState","latestVersion"]}]}`))
			out, err := Get(t.Context(), client, GetInput{ProjectPath: "group/project", Name: "production"})
			if err != nil || out.Name != "production" {
				t.Fatalf("Get() = %+v, %v, want the state GitLab answered", out, err)
			}
			card := FormatStateMarkdown(out)
			if !strings.Contains(card, "GitLab answered this state in part") || !strings.Contains(card, "Internal server error") {
				t.Errorf("the card does not name what GitLab could not resolve:\n%s", card)
			}
			if strings.Contains(card, "recorded no versions") || strings.Contains(card, "with no error") {
				t.Errorf("the card says a state GitLab answered beside an error has no versions, or no error:\n%s", card)
			}
		})
	}
}

// TestGet_NoState_IsNotFoundWithTheHint verifies that a project or a state
// GitLab answers as null is not found, and that a refused document is GitLab's
// refusal rather than a missing state.
func TestGet_NoState_IsNotFoundWithTheHint(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"no project", `{"data":{"project":null}}`, wantGetNotFoundHint},
		{"no state", `{"data":{"project":{"terraformState":null}}}`, wantGetNotFoundHint},
		{"refused", `{"errors":[{"message":"Query is too complex"}]}`, "Query is too complex"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Get(t.Context(), testutil.NewTestClient(t, answering(tt.body)), GetInput{ProjectPath: "group/project", Name: "x"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Get() error = %v, want it to carry %q", err, tt.want)
			}
		})
	}
}

// TestFormatStateMarkdown_VersionsAndPeople verifies the card links who holds
// the lock and who wrote each version, names the jobs, and says how to read
// the versions that follow.
func TestFormatStateMarkdown_VersionsAndPeople(t *testing.T) {
	state := fullState()
	state.DeletedAt, state.PermanentDeletionAt = "", ""
	state.Versions = []VersionItem{
		{Serial: 11, CreatedAt: "2026-05-06T07:08:09Z", CreatedBy: state.LatestVersionCreatedBy, Job: &JobRef{ID: 90, Name: "a|b"}},
		{Serial: 10, CreatedAt: "2026-05-05T07:08:09Z"},
	}
	state.VersionsPagination = &toolutil.GraphQLForwardPaginationOutput{HasNextPage: true, EndCursor: "c2"}
	want := "## Terraform State: production\n\n" +
		"- **Latest Serial**: 11\n" +
		"- **Download Path**: `/dl/one`\n" +
		"- **Latest Version Created**: 6 May 2026 07:08 UTC\n" +
		"- **Latest Version Updated**: 7 Jun 2026 08:09 UTC\n" +
		"- **Latest Version Author**: [@bob](https://gitlab.example.com/bob)\n" +
		"- **Latest Version Job**: apply #90\n" +
		"- **Created**: 2 Jan 2026 03:04 UTC\n" +
		"- **Updated**: 3 Feb 2026 04:05 UTC\n" +
		"- **Locked**: 4 Mar 2026 05:06 UTC\n" +
		"- **Locked By**: [@alice](https://gitlab.example.com/alice)\n" +
		"- **Protection Rule**: ✅\n" +
		"\n### Versions\n\n" +
		"| Serial | Created | Author | Job |\n| --- | --- | --- | --- |\n" +
		"| 11 | 6 May 2026 07:08 UTC | [@bob](https://gitlab.example.com/bob) | a&#124;b #90 |\n" +
		"| 10 | 5 May 2026 07:08 UTC |  |  |\n" +
		"\nMore versions follow: pass `c2` as versions_after.\n" +
		stateHints
	if got := FormatStateMarkdown(state); got != want {
		t.Errorf("FormatStateMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatStateMarkdown_NoVersionsAfterThePage_SaysNothingOfMore verifies
// that a card whose page of versions is the last one, or that carries no
// pagination at all, names no cursor to follow.
func TestFormatStateMarkdown_NoVersionsAfterThePage_SaysNothingOfMore(t *testing.T) {
	for name, page := range map[string]*toolutil.GraphQLForwardPaginationOutput{
		"the last page": {EndCursor: "c9"},
		"no pagination": nil,
	} {
		t.Run(name, func(t *testing.T) {
			state := fullState()
			state.Versions = []VersionItem{{Serial: 11}}
			state.VersionsPagination = page
			got := FormatStateMarkdown(state)
			if !strings.Contains(got, "### Versions") || strings.Contains(got, "versions_after") {
				t.Errorf("FormatStateMarkdown() =\n%s\nwant the versions and no cursor", got)
			}
		})
	}
}

// stateReadsComplexity is what each document costs at a page of a hundred, by
// the estimate.
var stateReadsComplexity = map[string]int{"list": 33, "base list": 31, "get": 46, "base get": 26}

// TestStateDocuments_Complexity_AreTheRecordedFiguresUnderGitLabsLimit
// verifies each document still costs the figure recorded above, which is what
// sends whoever changes a selection to measure again, and that the figure is
// under the limit GitLab refuses a query above at the largest page a caller
// can ask for: the mock judges a document by the schema alone.
func TestStateDocuments_Complexity_AreTheRecordedFiguresUnderGitLabsLimit(t *testing.T) {
	documents := map[string]string{
		"list": listStatesQuery, "base list": listStatesBaseQuery, "get": getStateQuery, "base get": getStateBaseQuery,
	}
	for name, document := range documents {
		t.Run(name, func(t *testing.T) {
			got, err := testutil.GitLabQueryComplexity(document, map[string]any{
				"fullPath": "group/project", "name": "production", "first": toolutil.GraphQLMaxFirst,
			})
			if err != nil {
				t.Fatalf("GitLabQueryComplexity() error = %v", err)
			}
			if got != stateReadsComplexity[name] || got > testutil.GitLabAuthenticatedMaxComplexity {
				t.Errorf("costs %d, want the recorded %d, under GitLab's %d", got, stateReadsComplexity[name], testutil.GitLabAuthenticatedMaxComplexity)
			}
		})
	}
}
