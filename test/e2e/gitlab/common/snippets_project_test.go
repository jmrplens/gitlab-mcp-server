// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// snippets_project_test.go covers a project snippet's lifecycle through
// the server: create one with a file, find it in the project's listing,
// read it, its content and its one file, retitle it, delete it and check
// the read is refused, once per surface on one shared project; and the
// user agent detail an administrator reads for spam review.

package common

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/snippets"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestProjectSnippet_Lifecycle_CreateListGetContentUpdateDelete creates a
// private snippet in the fixture project on every surface, finds it in the
// listing, reads it and its content back, whole and as its one file at the
// repository's ref, retitles it, deletes it and checks the read is then
// refused.
//
// Replaces: TestMeta_SnippetsProject
func TestProjectSnippet_Lifecycle_CreateListGetContentUpdateDelete(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("projsnippet"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		params := map[string]any{"project_id": project.IDParam()}
		title := e.Name("snippet")
		content := "# " + title + "\n"

		created := harness.Do[snippets.Output](s, actionSnippetProjectCreate, withParams(params, map[string]any{
			"title": title, "visibility": "private",
			"files": []map[string]any{{"file_path": snippetFileName, "content": content}},
		}))
		if created.ID == 0 || created.Title != title {
			e.T.Fatalf("project_create answered %+v, want the snippet %q with an ID", created, title)
		}
		snippetParams := withParams(params, map[string]any{"snippet_id": created.ID})

		listed := harness.Do[snippets.ListOutput](s, actionSnippetProjectList, params)
		if !containsID(snippetIDs(listed.Snippets), created.ID) {
			e.T.Errorf("the project's snippets do not hold %d: %v", created.ID, snippetIDs(listed.Snippets))
		}

		got := harness.Do[snippets.Output](s, actionSnippetProjectGet, snippetParams)
		if got.ID != created.ID || got.Title != title {
			e.T.Errorf("project_get answered %+v, want snippet %d titled %q", got, created.ID, title)
		}
		whole := harness.Do[snippets.ContentOutput](s, actionSnippetProjectContent, snippetParams)
		if whole.SnippetID != created.ID || whole.Content != content {
			e.T.Errorf("project_content answered %+v, want the content of snippet %d", whole, created.ID)
		}
		file := harness.Do[snippets.ProjectFileContentOutput](s, actionSnippetProjectFileContent, withParams(snippetParams, map[string]any{
			"ref": snippetRef, "file_path": snippetFileName,
		}))
		if file.SnippetID != created.ID || file.FilePath != snippetFileName || file.Content != content {
			e.T.Errorf("project_file_content answered %+v, want %s of snippet %d at %s", file, snippetFileName, created.ID, snippetRef)
		}

		retitled := harness.Do[snippets.Output](s, actionSnippetProjectUpdate, withParams(snippetParams, map[string]any{"title": "Updated " + title}))
		if retitled.ID != created.ID || retitled.Title != "Updated "+title {
			e.T.Errorf("project_update answered %+v, want snippet %d retitled", retitled, created.ID)
		}

		harness.DoVoid(s, actionSnippetProjectDelete, snippetParams)
		refused := harness.Refused(s, actionSnippetProjectGet, snippetParams, harness.FailureNotFound)
		e.T.Logf("the read of the deleted snippet was refused: %s", firstLine(refused))
	})
}

// TestProjectSnippet_UserAgentDetail_AnAdministratorReadsIt reads, on every
// surface, the user agent detail GitLab recorded when the fixture's project
// snippet was created, which only an administrator may.
func TestProjectSnippet_UserAgentDetail_AnAdministratorReadsIt(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, func(e *harness.Env) projectSnippetFixture {
		return newProjectSnippetFixture(e, "snippetuad")
	}, func(e *harness.Env, surface harness.Surface, f projectSnippetFixture) {
		detail, err := harness.Try[snippets.UserAgentDetailOutput](e.On(surface), actionSnippetProjectUserAgentDetail, f.params())
		assertSnippetUserAgentDetail(e, "project_user_agent_detail", f.snippet.ID, detail, err)
	})
}

// assertSnippetUserAgentDetail holds a user agent detail read to the snippet
// it named and to an entity that says where the snippet came from. GitLab
// records the detail only when it ran a spam check on the snippet's creation
// and answers 404 for one it holds none for, which the action's refusal names
// by the words its hint carries; that answer is accepted and logged rather
// than failed, since whether the instance recorded one is GitLab's decision,
// and any other refusal fails the test.
func assertSnippetUserAgentDetail(e *harness.Env, what string, snippetID int64, detail snippets.UserAgentDetailOutput, err error) {
	e.T.Helper()
	if err != nil {
		if !strings.Contains(err.Error(), "recorded no user agent detail") {
			e.T.Fatalf("%s for snippet %d was refused: %v", what, snippetID, err)
		}
		e.T.Logf("%s: GitLab recorded no user agent detail for snippet %d: %s", what, snippetID, firstLine(err.Error()))
		return
	}
	if detail.SnippetID != snippetID || (detail.UserAgent == "" && detail.IPAddress == "") {
		e.T.Errorf("%s answered %+v, want the user agent or the address snippet %d was created from", what, detail, snippetID)
	}
}
