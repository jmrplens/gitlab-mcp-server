// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// search_test.go covers the search group through the server: every scope
// GitLab serves without advanced search is asked for an object the fixture
// built and named uniquely, and the answer is held to that object rather
// than to a count. The scopes that read a repository through Gitaly answer
// as soon as the write is visible, and the ones that read the database
// answer at once; both are asked through a wait, since a loaded Docker
// instance lags on either. The search_type parameter's validation and the
// schema that publishes its values are covered here too.

package common

import (
	"crypto/sha1" //nolint:gosec // G505: git names a blob by its SHA-1, and the path match assertion computes that name.
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/resources"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/search"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The search waits: the budget the old suite gave every search read.
const (
	searchInterval = 3 * time.Second
	searchWait     = 120 * time.Second
)

// The search_type values there are, spelled as the schema enumerates them and in
// that order.
var searchTypes = []string{"basic", "advanced", "zoekt"}

// servedSearchTypes is what the schema a session is served enumerates of them:
// Community Edition has the first alone, Enterprise Edition without a license
// may have the second by GitLab's registration features, and a license pays for
// the last.
func servedSearchTypes(e *harness.Env, s *harness.Session) []string {
	switch {
	case s.Tier() != edition.Free:
		return searchTypes
	case e.Runtime().Build == edition.BuildEnterprise:
		return searchTypes[:2]
	default:
		return searchTypes[:1]
	}
}

// searchTermLength is how much of a fixture's name the scopes whose backend
// matches a substring are asked for.
//
// GitLab refuses a search term it judges abusively long and answers an empty
// list rather than an error, which reads exactly like a scope that found
// nothing. A run measured the boundary by accident: every query of 97
// characters or fewer answered its object, and the one of 100, the
// milestone's own title, answered without it on all three surfaces and
// through two minutes of waiting. The tail is what carries the run's
// identifier and the counter that makes a name unique, so a shorter query is
// still a query for this one object.
const searchTermLength = 40

// searchTail is the last searchTermLength characters of a fixture name.
func searchTail(name string) string {
	if len(name) <= searchTermLength {
		return name
	}
	return name[len(name)-searchTermLength:]
}

// searchCodeTool is the individual tool search.code is declared as, which
// the manifest's individual entries are keyed by and nothing else names:
// an individual entry is a tool and carries no action. It is the name the
// old suite pinned.
const searchCodeTool = "gitlab_search_code"

// searchFixture is a project whose objects each carry a name or a body
// nothing else on the instance does, so a search for it answers that
// object.
type searchFixture struct {
	project   fixture.Project
	issue     fixture.Issue
	mr        fixture.MergeRequest
	milestone fixture.Milestone
	snippet   fixture.Snippet
	// token is the word the committed file, the wiki page, the note and
	// the commit message carry.
	token string
	// commit is the one that wrote the file on the default branch.
	commit fixture.Commit
	// note is the body of the note on the issue.
	note string
	// wikiTitle is the page the wiki repository holds, and wikiSlug the slug
	// GitLab gave it, which names the page's file in the wiki repository.
	wikiTitle, wikiSlug string
}

// buildSearchFixture creates the project and every object the scopes are
// asked for: the file with the token, the issue, the merge request, the
// milestone, the personal snippet, the note on the issue and the wiki page.
func buildSearchFixture(e *harness.Env) searchFixture {
	e.T.Helper()

	project := fixture.NewProject(e, fixture.WithNamePrefix("search"))
	token := e.Name("token")
	commit := fixture.CommitFile(e, project, project.DefaultBranch, "search/"+token+".md", "The token is "+token+".\n", "docs: add the "+token+" file")

	issue := fixture.NewIssue(e, project, e.Name("issue"))
	branch := fixture.NewBranch(e, project, e.Name("mr"))
	fixture.CommitFile(e, project, branch.Name, "search/branch.md", "A change for the merge request.\n", "docs: add the branch file")
	mr := fixture.NewMergeRequest(e, project, branch.Name, project.DefaultBranch, e.Name("mr"))
	milestone := fixture.NewMilestone(e, project, "milestone")
	snippet := fixture.NewSnippet(e)

	note := "A note mentioning " + token + "."
	if _, _, err := e.Client().GL().Notes.CreateIssueNote(project.ID, issue.IID, &gl.CreateIssueNoteOptions{Body: new(note)}, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("writing the note on issue #%d: %v", issue.IID, err)
	}
	wikiTitle := e.Name("wiki")
	page, _, err := e.Client().GL().Wikis.CreateWikiPage(project.ID, &gl.CreateWikiPageOptions{
		Title: new(wikiTitle), Content: new("A wiki page mentioning " + token + ".\n"),
	}, gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("writing the wiki page %q: %v", wikiTitle, err)
	}

	return searchFixture{
		project: project, issue: issue, mr: mr, milestone: milestone, snippet: snippet,
		token: token, commit: commit, note: note, wikiTitle: wikiTitle, wikiSlug: page.Slug,
	}
}

// TestSearch_EveryScope_FindsTheFixtureObject asks each scope, on every
// surface, for the one object the fixture named for it and finds it.
//
// Replaces: TestIndividual_Search, TestMeta_Search, TestMeta_SearchExtended
func TestSearch_EveryScope_FindsTheFixtureObject(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildSearchFixture, func(e *harness.Env, surface harness.Surface, f searchFixture) {
		s := e.On(surface)
		inProject := map[string]any{"project_id": f.project.IDParam()}

		code := harness.Eventually(s, actionSearchCode, withParams(inProject, map[string]any{"query": f.token}), searchInterval, searchWait,
			func(out search.CodeOutput) bool { return blobFound(out, f.commit.FilePath) })
		e.T.Logf("code search for %q found %d blob(s)", f.token, len(code.Blobs))
		// The text answer shows what each result matched, the file's line in
		// a fence of its own, and not only its path, which carries the token
		// too and so cannot tell the two apart.
		_, said := harness.DoAnswer[search.CodeOutput](s, actionSearchCode, withParams(inProject, map[string]any{"query": f.token}))
		if line := "The token is " + f.token + "."; !strings.Contains(said, "```\n"+line+"\n```\n") {
			e.T.Errorf("the code search text does not fence the matched line %q:\n%s", line, said)
		}
		assertCodePathMatch(e, s, inProject, f)

		projects := harness.Eventually(s, actionSearchProjects, map[string]any{"query": f.project.Name}, searchInterval, searchWait,
			func(out search.ProjectsOutput) bool { return projectFound(out, f.project.ID) })
		e.T.Logf("project search for %q found %d project(s)", f.project.Name, len(projects.Projects))

		issues := harness.Eventually(s, actionSearchIssues, withParams(inProject, map[string]any{"query": f.issue.Title}), searchInterval, searchWait,
			func(out search.IssuesOutput) bool { return issueFound(out, f.issue.IID) })
		e.T.Logf("issue search for %q found %d issue(s)", f.issue.Title, len(issues.Issues))

		mrs := harness.Eventually(s, actionSearchMergeRequests, withParams(inProject, map[string]any{"query": f.mr.Title}), searchInterval, searchWait,
			func(out search.MergeRequestsOutput) bool { return mergeRequestFound(out, f.mr.IID) })
		e.T.Logf("merge request search for %q found %d request(s)", f.mr.Title, len(mrs.MergeRequests))

		commits := harness.Eventually(s, actionSearchCommits, withParams(inProject, map[string]any{"query": f.token}), searchInterval, searchWait,
			func(out search.CommitsOutput) bool { return commitFound(out, f.commit.SHA) })
		e.T.Logf("commit search for %q found %d commit(s)", f.token, len(commits.Commits))

		// The first answer is logged when it does not hold the milestone, so
		// that a run which times out here says what the scope did answer
		// rather than only that it waited.
		milestoneQuery, firstAnswer := searchTail(f.milestone.Title), true
		milestones := harness.Eventually(s, actionSearchMilestones, withParams(inProject, map[string]any{"query": milestoneQuery}), searchInterval, searchWait,
			func(out search.MilestonesOutput) bool {
				if found := milestoneFound(out, f.milestone.ID); found {
					return true
				}
				if firstAnswer {
					firstAnswer = false
					e.T.Logf("the milestone search for %q first answered %d milestone(s), none of them %d: %+v",
						milestoneQuery, len(out.Milestones), f.milestone.ID, out.Milestones)
				}
				return false
			})
		e.T.Logf("milestone search for %q found %d milestone(s)", milestoneQuery, len(milestones.Milestones))

		notes := harness.Eventually(s, actionSearchNotes, withParams(inProject, map[string]any{"query": f.token}), searchInterval, searchWait,
			func(out search.NotesOutput) bool { return noteFound(out, f.note) })
		e.T.Logf("note search for %q found %d note(s)", f.token, len(notes.Notes))

		snippetQuery := searchTail(f.snippet.Title)
		snippets := harness.Eventually(s, actionSearchSnippets, map[string]any{"query": snippetQuery}, searchInterval, searchWait,
			func(out search.SnippetsOutput) bool { return snippetFound(out, f.snippet.ID) })
		e.T.Logf("snippet search for %q found %d snippet(s)", snippetQuery, len(snippets.Snippets))

		username := e.Runtime().Username
		users := harness.Eventually(s, actionSearchUsers, map[string]any{"query": username}, searchInterval, searchWait,
			func(out search.UsersOutput) bool { return userFound(out, username) })
		e.T.Logf("user search for %q found %d user(s)", username, len(users.Users))

		// GitLab answers the wiki scope with the blob entity code search
		// answers with: the page's file in the wiki repository, which a page
		// written in Markdown names by its slug with ".md", and the lines
		// that matched. The token is in the page's content and not in its
		// slug, so the row is a content match, which no backend gives a blob
		// id.
		wiki := harness.Eventually(s, actionSearchWiki, withParams(inProject, map[string]any{"query": f.token}), searchInterval, searchWait,
			func(out search.WikiOutput) bool { return wikiPageFound(out, f.wikiSlug) != nil })
		page := wikiPageFound(wiki, f.wikiSlug)
		if page.ProjectID != f.project.ID || page.ID != "" || page.Ref == "" || !strings.Contains(page.Data, f.token) {
			e.T.Errorf("wiki search for %q returned %+v, want the content match of page %q (%s) in project %d, holding the token", f.token, *page, f.wikiTitle, f.wikiSlug, f.project.ID)
		}
	})
}

// wikiPageFound returns the result of a wiki search that is the file of the
// Markdown page with the slug, or nil.
func wikiPageFound(out search.WikiOutput, slug string) *search.WikiBlobOutput {
	for i := range out.WikiBlobs {
		if out.WikiBlobs[i].Path == slug+".md" {
			return &out.WikiBlobs[i]
		}
	}
	return nil
}

// assertCodePathMatch asks basic search for the fixture's token, which the
// file's path carries as well as its content, and holds the result that
// matched by the path to what GitLab marks such a result with: the blob id of
// the file, which is the git blob of the content the fixture wrote and so is
// computed here rather than read back, with the start of the file as its
// snippet. The text answer says that snippet is the start of the file rather
// than presenting it as the context of a match.
func assertCodePathMatch(e *harness.Env, s *harness.Session, inProject map[string]any, f searchFixture) {
	e.T.Helper()
	content := "The token is " + f.token + ".\n"
	basic := withParams(inProject, map[string]any{"query": f.token, "search_type": "basic"})
	out := harness.Eventually(s, actionSearchCode, basic, searchInterval, searchWait,
		func(out search.CodeOutput) bool { return pathMatch(out, f.commit.FilePath) != nil })
	match := pathMatch(out, f.commit.FilePath)
	if want := gitBlobID(content); match.ID != want {
		e.T.Errorf("the path match of %s carries blob id %q, want %q, the blob of the content the fixture wrote", f.commit.FilePath, match.ID, want)
	}
	if match.Startline != 1 || match.Data != content {
		e.T.Errorf("the path match of %s starts at line %d with %q, want the whole file from line 1, %q", f.commit.FilePath, match.Startline, match.Data, content)
	}
	_, said := harness.DoAnswer[search.CodeOutput](s, actionSearchCode, basic)
	if !strings.Contains(said, f.commit.FilePath+" (project ") || !strings.Contains(said, ", path match)") ||
		!strings.Contains(said, "matched the query by its path, so the snippet is the start of the file") {
		e.T.Errorf("the basic code search text does not mark the path match of %s as the start of the file:\n%s", f.commit.FilePath, said)
	}
}

// pathMatch returns the result of a code search that matched the file at path
// by its path, which is the result GitLab gives a blob id, or nil.
func pathMatch(out search.CodeOutput, path string) *search.BlobOutput {
	for i := range out.Blobs {
		if out.Blobs[i].Path == path && out.Blobs[i].ID != "" {
			return &out.Blobs[i]
		}
	}
	return nil
}

// gitBlobID is the object id git gives a blob holding content, in the SHA-1
// object format a GitLab repository uses by default.
func gitBlobID(content string) string {
	sum := sha1.Sum([]byte("blob " + strconv.Itoa(len(content)) + "\x00" + content)) //nolint:gosec // G401: git names a blob by the SHA-1 of its header and content, and the test computes that name to compare it, which is no security claim.
	return hex.EncodeToString(sum[:])
}

// blobFound reports whether a code search holds the file at the path.
func blobFound(out search.CodeOutput, path string) bool {
	for _, blob := range out.Blobs {
		if blob.Path == path || blob.Filename == path {
			return true
		}
	}
	return false
}

// projectFound reports whether a project search holds the project.
func projectFound(out search.ProjectsOutput, id int64) bool {
	for _, project := range out.Projects {
		if project.ID == id {
			return true
		}
	}
	return false
}

// issueFound reports whether an issue search holds the issue.
func issueFound(out search.IssuesOutput, iid int64) bool {
	for _, issue := range out.Issues {
		if issue.IID == iid {
			return true
		}
	}
	return false
}

// mergeRequestFound reports whether a merge request search holds the
// request.
func mergeRequestFound(out search.MergeRequestsOutput, iid int64) bool {
	for _, mr := range out.MergeRequests {
		if mr.IID == iid {
			return true
		}
	}
	return false
}

// commitFound reports whether a commit search holds the commit.
func commitFound(out search.CommitsOutput, sha string) bool {
	for _, commit := range out.Commits {
		if commit.ID == sha {
			return true
		}
	}
	return false
}

// milestoneFound reports whether a milestone search holds the milestone.
func milestoneFound(out search.MilestonesOutput, id int64) bool {
	for _, milestone := range out.Milestones {
		if milestone.ID == id {
			return true
		}
	}
	return false
}

// noteFound reports whether a note search holds a note with the body.
func noteFound(out search.NotesOutput, body string) bool {
	for _, note := range out.Notes {
		if note.Body == body {
			return true
		}
	}
	return false
}

// snippetFound reports whether a snippet search holds the snippet.
func snippetFound(out search.SnippetsOutput, id int64) bool {
	for _, snippet := range out.Snippets {
		if snippet.ID == id {
			return true
		}
	}
	return false
}

// userFound reports whether a user search holds the user.
func userFound(out search.UsersOutput, username string) bool {
	for _, user := range out.Users {
		if user.Username == username {
			return true
		}
	}
	return false
}

// TestSearchProjects_PageTwoOfThree_ReportsNoTotal makes three projects
// sharing one name stem, asks the project scope for the stem one project at a
// time, and reads the second page on every surface: it reports neither a total
// nor a page count, says more pages follow, and its Markdown says the rows
// shown are not all of them. GitLab's search API sends no X-Total or
// X-Total-Pages, and the second page used to publish its own row count as
// total_items and its next page as total_pages (issue 1288).
func TestSearchProjects_PageTwoOfThree_ReportsNoTotal(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) string {
		var stem string
		for range 3 {
			project := fixture.NewProject(e, fixture.WithNamePrefix("searchpage"), fixture.WithoutReadme())
			stem = project.Name[:strings.LastIndex(project.Name, "-")]
		}
		return searchTail(stem)
	}, func(e *harness.Env, surface harness.Surface, stem string) {
		s := e.On(surface)

		first := harness.Eventually(s, actionSearchProjects, map[string]any{"query": stem, "per_page": 1}, searchInterval, searchWait,
			func(out search.ProjectsOutput) bool { return out.Pagination.NextPage == 2 })
		if first.Pagination.TotalItems != 0 || first.Pagination.TotalPages != 0 {
			e.T.Errorf("page 1 of the search for %q reports %d items in %d pages, a total GitLab never sent", stem, first.Pagination.TotalItems, first.Pagination.TotalPages)
		}
		out, said := harness.DoAnswer[search.ProjectsOutput](s, actionSearchProjects, map[string]any{"query": stem, "per_page": 1, "page": 2})
		if out.Pagination.TotalItems != 0 || out.Pagination.TotalPages != 0 {
			e.T.Errorf("page 2 of the search for %q reports %d items in %d pages, a total GitLab never sent", stem, out.Pagination.TotalItems, out.Pagination.TotalPages)
		}
		if out.Pagination.Page != 2 || !out.Pagination.HasMore {
			e.T.Errorf("page 2 of three reads page %d with has_more %v, want page 2 with more to come", out.Pagination.Page, out.Pagination.HasMore)
		}
		if !strings.Contains(said, "shown, more available") {
			e.T.Errorf("page 2 of the search does not say more results exist:\n%s", said)
		}
	})
}

// orderedIssues is a project whose two issues share a word in their titles,
// the older one titled to sort last.
type orderedIssues struct {
	project      fixture.Project
	query        string
	older, newer fixture.Issue
}

// TestSearchIssues_Order_IsTheOneAsked opens two issues sharing a word, the
// older one titled to sort after the newer, and asks the issue scope for the
// word in each of the four orders on every surface: by creation and by title
// the two answer in opposite orders, so an order GitLab ignored, which would
// answer the newest first every time, fails two of the four. An order given
// by one of its two parameters alone is refused, since GitLab drops it
// without a word.
func TestSearchIssues_Order_IsTheOneAsked(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) orderedIssues {
		project := fixture.NewProject(e, fixture.WithNamePrefix("searchorder"), fixture.WithoutReadme())
		word := searchTail(e.Name("order"))
		return orderedIssues{
			project: project, query: word,
			older: fixture.NewIssue(e, project, "zulu "+word),
			newer: fixture.NewIssue(e, project, "alpha "+word),
		}
	}, func(e *harness.Env, surface harness.Surface, f orderedIssues) {
		s := e.On(surface)
		params := map[string]any{"project_id": f.project.IDParam(), "query": f.query, "search_type": "basic"}
		found := harness.Eventually(s, actionSearchIssues, params, searchInterval, searchWait,
			func(out search.IssuesOutput) bool { return len(out.Issues) == 2 })
		if found.Issues[0].IID != f.newer.IID {
			e.T.Errorf("the search for %q without an order answered issue #%d first, want the newest, #%d", f.query, found.Issues[0].IID, f.newer.IID)
		}

		for _, order := range []struct {
			orderBy, sort string
			first, second int64
		}{
			{"created_at", "asc", f.older.IID, f.newer.IID},
			{"created_at", "desc", f.newer.IID, f.older.IID},
			{"title", "asc", f.newer.IID, f.older.IID},
			{"title", "desc", f.older.IID, f.newer.IID},
		} {
			e.Run(order.orderBy+" "+order.sort, func(e *harness.Env) {
				out := harness.Do[search.IssuesOutput](s.In(e), actionSearchIssues, withParams(params, map[string]any{"order_by": order.orderBy, "sort": order.sort}))
				if len(out.Issues) != 2 || out.Issues[0].IID != order.first || out.Issues[1].IID != order.second {
					e.T.Errorf("the search for %q by %s %s answered %+v, want issue #%d and then #%d", f.query, order.orderBy, order.sort, out.Issues, order.first, order.second)
				}
			})
		}
		harness.ExpectToolError(s, actionSearchIssues, withParams(params, map[string]any{"order_by": "title"}), "order_by and sort go together")
	})
}

// TestSearchType_Basic_IsAcceptedAndAnswers asks the code scope for the
// fixture file with search_type set to basic on every surface, which every
// instance serves, and finds the file.
//
// Replaces: TestSearchType_BasicSearchWorks
func TestSearchType_Basic_IsAcceptedAndAnswers(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) searchFixture {
		project := fixture.NewProject(e, fixture.WithNamePrefix("searchtype"))
		token := e.Name("token")
		commit := fixture.CommitFile(e, project, project.DefaultBranch, "search/"+token+".md", "The token is "+token+".\n", "docs: add the "+token+" file")
		return searchFixture{project: project, token: token, commit: commit}
	}, func(e *harness.Env, surface harness.Surface, f searchFixture) {
		s := e.On(surface)

		code := harness.Eventually(s, actionSearchCode, map[string]any{
			"project_id": f.project.IDParam(), "query": f.token, "search_type": "basic",
		}, searchInterval, searchWait, func(out search.CodeOutput) bool { return blobFound(out, f.commit.FilePath) })
		e.T.Logf("basic code search for %q found %d blob(s)", f.token, len(code.Blobs))
	})
}

// TestSearchType_InvalidValue_IsRefusedNamingTheChoices sends a
// search_type no backend is called on every surface and reads a refusal
// that names the parameter and the values it takes. Who refuses depends on
// the surface: the individual tool's schema enumerates the values the
// instance has, so the SDK refuses the argument before the handler runs and
// names those, while the dispatchers validate only the required parameters
// and the handler refuses the value itself, naming all three.
//
// Replaces: TestSearchType_InvalidValueFails
func TestSearchType_InvalidValue_IsRefusedNamingTheChoices(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		params := map[string]any{"query": "anything", "search_type": "semantic"}

		var refusal string
		named := searchTypes
		if surface == harness.SurfaceIndividual {
			refusal, named = harness.Refused(s, actionSearchCode, params, harness.FailureInvalidParams), servedSearchTypes(e, s)
		} else {
			refusal = harness.ExpectToolError(s, actionSearchCode, params, "search_type")
		}
		assertMentions(e, "the refusal of search_type=semantic", refusal, append([]string{"search_type"}, named...)...)
	})
}

// TestSearchType_PublishedSchema_EnumeratesTheValues reads the code
// scope's entry of the tools manifest on every surface and checks the
// input schema it publishes constrains search_type to the values the
// instance has, in order: the schema is what a client validates against
// before calling, a value dropped from it would only be refused on the wire,
// and one the instance has no license for is not offered.
//
// Replaces: TestSearchType_SchemasExposeEnum
func TestSearchType_PublishedSchema_EnumeratesTheValues(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		detail := readToolManifestEntry(e, s, string(actionSearchCode), searchCodeTool)
		schema := schemaObject(e, detail.InputSchema)
		properties, ok := schema["properties"].(map[string]any)
		if !ok {
			e.T.Fatalf("the schema of %s publishes no properties: %v", detail.ID, schema)
		}
		property, ok := properties["search_type"].(map[string]any)
		if !ok {
			e.T.Fatalf("the schema of %s publishes no search_type: %v", detail.ID, properties)
		}
		got := enumValues(property["enum"])
		if want := servedSearchTypes(e, s); !slices.Equal(got, want) {
			e.T.Errorf("the schema of %s enumerates search_type as %v, want %v", detail.ID, got, want)
		}
	})
}

// contextFixture is a project holding one file whose path does not carry the
// token, so a search for the token matches the file's content alone, with the
// token on a line far enough from both ends that any context GitLab could add
// stays inside the file.
type contextFixture struct {
	project fixture.Project
	token   string
	path    string
}

// contextFixtureLines is the length of the context fixture's file, and
// contextFixtureMatch the line its token is on.
const (
	contextFixtureLines = 31
	contextFixtureMatch = 16
)

// buildContextFixture creates the project and commits the file.
func buildContextFixture(e *harness.Env) contextFixture {
	e.T.Helper()

	project := fixture.NewProject(e, fixture.WithNamePrefix("searchctx"))
	token := e.Name("ctx")
	var content strings.Builder
	for line := 1; line <= contextFixtureLines; line++ {
		if line == contextFixtureMatch {
			content.WriteString("The token is " + token + ".\n")
			continue
		}
		content.WriteString("Line " + strconv.Itoa(line) + " of the context fixture.\n")
	}
	path := "search/context.txt"
	fixture.CommitFile(e, project, project.DefaultBranch, path, content.String(), "docs: add the context fixture")
	return contextFixture{project: project, token: token, path: path}
}

// contextLinesNotServed is how Community Edition, which has no advanced search,
// refuses num_context_lines at any value: naming what the param needs.
const contextLinesNotServed = `param "num_context_lines" needs GitLab Premium or Ultimate, or a self-managed Enterprise Edition with registration features turned on`

// TestSearchCode_ContextLinesAndRegexOnBasicSearch_FollowTheTier sends
// num_context_lines and regex to basic search, the one backend a Docker
// instance runs, on every surface. A licensed instance refuses either there,
// regex=false included, and the refusal reaches the caller naming the backend
// each needs. Without a license there is no exact search, so the session does
// not offer regex and refuses it before any request, and Community Edition,
// which has no advanced search either, the same for num_context_lines. The
// same search without them still fences the line the file matched on. Advanced and
// exact search, the backends that honor them, need Elasticsearch or Zoekt,
// which no instance of this suite runs, so the snippets they cut are held by
// the unit tests to the shapes GitLab's source builds.
func TestSearchCode_ContextLinesAndRegexOnBasicSearch_FollowTheTier(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildContextFixture, func(e *harness.Env, surface harness.Surface, f contextFixture) {
		s := e.On(surface)
		basic := map[string]any{"project_id": f.project.IDParam(), "query": f.token, "search_type": "basic"}
		withContext := withParams(basic, map[string]any{"num_context_lines": 5})
		literal := withParams(basic, map[string]any{"regex": false})

		contextRefusal := "num_context_lines needs advanced or exact code search"
		if e.Runtime().Build == edition.BuildCommunity {
			contextRefusal = contextLinesNotServed
		}
		harness.ExpectToolError(s, actionSearchCode, withContext, contextRefusal)
		if e.Runtime().Tier.IsEnterprise() {
			harness.ExpectToolError(s, actionSearchCode, literal, "regex needs exact code search")
			return
		}
		harness.ExpectToolError(s, actionSearchCode, literal, `param "regex" needs GitLab Premium or Ultimate`)
		assertContentMatchShown(e, s, basic, f)
	})
}

// assertContentMatchShown waits until a code search finds the context
// fixture's file and checks that its text answer fences the line the file
// matched on.
func assertContentMatchShown(e *harness.Env, s *harness.Session, params map[string]any, f contextFixture) {
	e.T.Helper()
	found := harness.Eventually(s, actionSearchCode, params, searchInterval, searchWait,
		func(out search.CodeOutput) bool { return blobFound(out, f.path) })
	e.T.Logf("code search for %v found %d blob(s)", params, len(found.Blobs))
	_, said := harness.DoAnswer[search.CodeOutput](s, actionSearchCode, params)
	if line := "The token is " + f.token + ".\n"; !strings.Contains(said, line) {
		e.T.Errorf("the code search text for %v does not show the matched line %q:\n%s", params, line, said)
	}
}

// TestSearchCode_ContextLinesOutOfRange_IsRefusedNamingTheBound sends a
// num_context_lines past the 20 GitLab accepts on every surface and reads a
// refusal naming the parameter and the bound. The individual tool's schema
// publishes the bound, so the SDK refuses the argument there, while the
// dispatchers leave it to the handler, which refuses it before any request.
// Community Edition is not offered the param at any value, and the refusal
// names what it needs instead.
func TestSearchCode_ContextLinesOutOfRange_IsRefusedNamingTheBound(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		params := map[string]any{"query": "anything", "num_context_lines": 21}

		if e.Runtime().Build == edition.BuildCommunity {
			harness.ExpectToolError(s, actionSearchCode, params, contextLinesNotServed)
			return
		}
		var refusal string
		if surface == harness.SurfaceIndividual {
			refusal = harness.Refused(s, actionSearchCode, params, harness.FailureInvalidParams)
		} else {
			refusal = harness.ExpectToolError(s, actionSearchCode, params, "num_context_lines")
		}
		assertMentions(e, "the refusal of num_context_lines=21", refusal, "num_context_lines", "20")
	})
}

// TestSearchCode_PublishedSchema_BoundsTheContextLines reads the code scope's
// entry of the tools manifest on every surface and checks that the input
// schema it publishes bounds num_context_lines to the 0 to 20 GitLab
// Enterprise accepts: the schema is what a client validates against before
// calling, and on the individual surface what refuses a value past the bound,
// so a projection that dropped the bound would leave such a value to be
// refused only by the handler. The param is advanced search's, which Community
// Edition does not have, so it publishes none at all.
func TestSearchCode_PublishedSchema_BoundsTheContextLines(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		detail := readToolManifestEntry(e, s, string(actionSearchCode), searchCodeTool)
		properties, ok := schemaObject(e, detail.InputSchema)["properties"].(map[string]any)
		if !ok {
			e.T.Fatalf("the schema of %s publishes no properties", detail.ID)
		}
		contextLines, ok := properties["num_context_lines"].(map[string]any)
		if e.Runtime().Build == edition.BuildCommunity {
			if ok {
				e.T.Errorf("the schema of %s publishes num_context_lines on Community Edition: %v", detail.ID, contextLines)
			}
			return
		}
		if !ok {
			e.T.Fatalf("the schema of %s publishes no num_context_lines: %v", detail.ID, properties)
		}
		if contextLines["minimum"] != float64(0) || contextLines["maximum"] != float64(20) {
			e.T.Errorf("the schema of %s publishes num_context_lines as %v, want minimum 0 and maximum 20", detail.ID, contextLines)
		}
	})
}

// readToolManifestEntry reads the detail resource of the manifest entry
// that runs an action on this session's surface, and then its own detail
// URI. The dispatcher surfaces' entries name the action they run; the
// individual surface's name only the tool, so the tool the action is
// declared as is given too.
func readToolManifestEntry(e *harness.Env, s *harness.Session, action, individualTool string) resources.ToolSurfaceDetail {
	e.T.Helper()

	manifest := readToolsManifest(e, s)
	entry, found := manifestEntryForAction(manifest, action, individualTool)
	if !found {
		e.T.Fatalf("the %s manifest has no entry running %s among %d entries", s.Surface(), action, len(manifest.Entries))
	}
	uri := entry.DetailURI
	if uri == "" {
		uri = toolsManifestURI + "/" + entry.ID
	}
	result := s.ReadResource(uri)
	if len(result.Contents) == 0 {
		e.T.Fatalf("%s answered with no contents", uri)
	}
	var detail resources.ToolSurfaceDetail
	if err := json.Unmarshal([]byte(result.Contents[0].Text), &detail); err != nil {
		e.T.Fatalf("decoding %s: %v", uri, err)
	}
	return detail
}

// The entry kinds the manifest uses, spelled as the resource spells them.
// The two dispatcher kinds are named in mcp_tiers_test.go.
const manifestKindIndividualTool = "individual_tool"

// manifestEntryForAction finds the manifest entry that runs the canonical
// action: on the dynamic surface an entry's action is the canonical ID, on
// the meta surface its domain and action name make the ID up, and on the
// individual surface an entry is a tool and names no action, so it is the
// one whose ID is the tool the action is declared as.
func manifestEntryForAction(manifest resources.ToolSurfaceManifest, action, individualTool string) (resources.ToolSurfaceEntry, bool) {
	domain, name, _ := strings.Cut(action, ".")
	for _, entry := range manifest.Entries {
		switch entry.Kind {
		case manifestKindDynamicAction:
			if entry.Action == action {
				return entry, true
			}
		case manifestKindMetaAction:
			if entry.Domain == domain && entry.Action == name {
				return entry, true
			}
		case manifestKindIndividualTool:
			if entry.ID == individualTool {
				return entry, true
			}
		}
	}
	return resources.ToolSurfaceEntry{}, false
}

// schemaObject reads a published schema as the map a JSON document is.
func schemaObject(e *harness.Env, raw any) map[string]any {
	e.T.Helper()
	encoded, err := json.Marshal(raw)
	if err != nil {
		e.T.Fatalf("re-encoding the schema: %v", err)
	}
	var schema map[string]any
	if err = json.Unmarshal(encoded, &schema); err != nil {
		e.T.Fatalf("decoding the schema: %v", err)
	}
	return schema
}

// enumValues reads the string values of a schema enum.
func enumValues(raw any) []string {
	values, isList := raw.([]any)
	if !isList {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if text, isText := value.(string); isText {
			out = append(out, text)
		}
	}
	return out
}
