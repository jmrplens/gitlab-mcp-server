// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// compliance_test.go covers the compliance frameworks of a group: their whole
// life, the projects that carry them, and the templates GitLab ships. Every
// write is proved by a read of GitLab's own, since the mutations report no
// error for a project they could not change.

package ee

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/compliance"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// frameworkColor is the label color the scenarios create frameworks with.
const frameworkColor = "#1aaa55"

// newFramework creates a framework in a group and returns it.
func newFramework(e *harness.Env, s *harness.Session, group fixture.Group, prefix string, extra map[string]any) compliance.FrameworkWriteOutput {
	e.T.Helper()
	name := e.Name(prefix)
	created := harness.Do[compliance.FrameworkWriteOutput](s, actionComplianceFrameworkCreate, withParams(map[string]any{
		"namespace_path": group.Path, "name": name, "description": "Made by the end-to-end suite", "color": frameworkColor,
	}, extra))
	if created.ID <= 0 || created.Name != name || created.Color != frameworkColor || created.NamespaceID != group.ID || len(created.Warnings) != 0 {
		e.T.Errorf("created = %+v, want the framework %s of group %d with no warning", created, name, group.ID)
	}
	return created
}

// carried reads the frameworks of a project and returns their IDs in order.
func carried(s *harness.Session, project fixture.Project) []int64 {
	listed := harness.Do[compliance.ListFrameworksOutput](s, actionComplianceFrameworkListProject, map[string]any{"project_path": project.Path})
	ids := make([]int64, 0, len(listed.Frameworks))
	for _, framework := range listed.Frameworks {
		ids = append(ids, framework.ID)
	}
	slices.Sort(ids)
	return ids
}

// TestCompliance_Frameworks_LiveInAGroupAndOnItsProjects walks a framework's
// life on every surface: it is created on a project, found by its name, read,
// renamed and taken off the project, kept while it is the group's default, and
// deleted once it is not. A call that takes a framework off a project is
// refused until it is confirmed, and a call that only adds one is not.
func TestCompliance_Frameworks_LiveInAGroupAndOnItsProjects(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("compliance"))
		project := fixture.NewProject(e, fixture.WithNamePrefix("compliance"), fixture.InGroup(group))

		first := newFramework(e, s, group, "first", map[string]any{"project_ids": []int64{project.ID}})
		second := newFramework(e, s, group, "second", nil)
		if got := carried(s, project); !slices.Equal(got, []int64{first.ID}) {
			e.T.Errorf("the project carries %v after the create, want %d alone", got, first.ID)
		}

		found := harness.Do[compliance.ListFrameworksOutput](s, actionComplianceFrameworkList,
			map[string]any{"namespace_path": group.Path, "search": first.Name, "first": 5})
		if found.TotalCount != 1 || len(found.Frameworks) != 1 || found.Frameworks[0].ID != first.ID {
			e.T.Errorf("the search answered %+v, want framework %d alone", found, first.ID)
		}

		identity := map[string]any{"framework_id": first.ID}
		reading := withParams(identity, map[string]any{"namespace_path": group.Path})
		got := harness.Do[compliance.GetFrameworkOutput](s, actionComplianceFrameworkGet, reading)
		if got.Name != first.Name || got.ProjectsCount != 1 || len(got.Projects) != 1 || got.Projects[0].ID != project.ID {
			e.T.Errorf("read = %+v, want %s on project %d", got, first.Name, project.ID)
		}

		assertProjectSetReplaces(e, s, project, first.ID, second.ID)

		removal := withParams(identity, map[string]any{"name": first.Name + " renamed", "remove_project_ids": []int64{project.ID}})
		harness.ExpectToolError(s, actionComplianceFrameworkUpdate, removal, "confirm=true")
		if after := carried(s, project); !slices.Contains(after, first.ID) {
			e.T.Errorf("the refused update took framework %d off the project: it carries %v", first.ID, after)
		}
		updated := harness.Do[compliance.FrameworkWriteOutput](s, actionComplianceFrameworkUpdate, withParams(removal, map[string]any{"confirm": true, "default": true}))
		if updated.Name != first.Name+" renamed" || !updated.Default || len(updated.Warnings) != 0 {
			e.T.Errorf("updated = %+v, want the new name, the default flag and no warning", updated)
		}
		if after := carried(s, project); slices.Contains(after, first.ID) {
			e.T.Errorf("the project still carries framework %d after the update: %v", first.ID, after)
		}

		refused := harness.ExpectToolError(s, actionComplianceFrameworkDelete, identity, "default")
		assertMentions(e, "the delete of the default framework", refused, "compliance.framework_update")
		harness.DoVoid(s, actionComplianceFrameworkUpdate, withParams(identity, map[string]any{"default": false}))
		harness.DoVoid(s, actionComplianceFrameworkDelete, identity)
		harness.Refused(s, actionComplianceFrameworkGet, reading, harness.FailureNotFound)
	})
}

// assertProjectSetReplaces holds compliance.project_framework_set to replacing
// what a project carries: adding asks nothing, leaving one out is refused until
// it is confirmed, and clearing takes every one.
func assertProjectSetReplaces(e *harness.Env, s *harness.Session, project fixture.Project, first, second int64) {
	e.T.Helper()
	target := map[string]any{"project_id": project.ID}
	both := []int64{first, second}
	slices.Sort(both)

	harness.DoVoid(s, actionComplianceProjectFrameworkSet, withParams(target, map[string]any{"framework_ids": both}))
	if got := carried(s, project); !slices.Equal(got, both) {
		e.T.Errorf("the project carries %v after both were set, want %v", got, both)
	}

	clearing := withParams(target, map[string]any{"clear_frameworks": true})
	harness.ExpectToolError(s, actionComplianceProjectFrameworkSet, clearing, "confirm=true")
	if got := carried(s, project); !slices.Equal(got, both) {
		e.T.Errorf("the refused clear left %v, want %v", got, both)
	}
	cleared := harness.Do[compliance.SetProjectFrameworksOutput](s, actionComplianceProjectFrameworkSet, withParams(clearing, map[string]any{"confirm": true}))
	if len(cleared.Frameworks) != 0 || len(cleared.Warnings) != 0 {
		e.T.Errorf("cleared = %+v, want no framework and no warning", cleared)
	}
	if got := carried(s, project); len(got) != 0 {
		e.T.Errorf("the project carries %v after the clear, want none", got)
	}

	harness.DoVoid(s, actionComplianceProjectFrameworkSet, withParams(target, map[string]any{"framework_ids": []int64{first}}))
	if got := carried(s, project); !slices.Equal(got, []int64{first}) {
		e.T.Errorf("the project carries %v after one was set, want %d", got, first)
	}
}

// TestCompliance_Templates_AreReadAndMakeAFramework lists the templates, reads
// the first with what it creates, makes a framework of it under a name of the
// test's own and reads that framework back with the same requirements. A
// GitLab older than 19.1 has no templates, and the scenario logs it and stops.
func TestCompliance_Templates_AreReadAndMakeAFramework(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))
	if !e.GitLabAtLeast(19, 1) {
		e.T.Log("this GitLab predates the framework templates of 19.1")
		return
	}

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("compliance"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)

		listed := harness.Do[compliance.ListTemplatesOutput](s, actionComplianceTemplateList, nil)
		if len(listed.Templates) == 0 {
			e.T.Fatal("GitLab lists no framework template")
		}
		selected := map[string]any{"template_id": listed.Templates[0].ID}
		read := harness.Do[compliance.ListTemplatesOutput](s, actionComplianceTemplateList, selected)
		if len(read.Templates) != 1 || len(read.Templates[0].Requirements) == 0 {
			e.T.Fatalf("read = %+v, want template %s with its requirements", read, listed.Templates[0].ID)
		}
		template := read.Templates[0]

		name := e.Name("template")
		created := harness.Do[compliance.CreateFromTemplateOutput](s, actionComplianceFrameworkFromTemplate,
			withParams(selected, map[string]any{"namespace_path": group.Path, "name": name}))
		if created.Name != name || created.Color != template.Color || len(created.Warnings) != 0 {
			e.T.Errorf("created = %+v, want %s in the template's color with no warning", created, name)
		}
		got := harness.Do[compliance.GetFrameworkOutput](s, actionComplianceFrameworkGet,
			map[string]any{"namespace_path": group.Path, "framework_id": created.ID})
		if len(got.Requirements) != len(template.Requirements) {
			e.T.Errorf("the framework has %d requirements and its template %d", len(got.Requirements), len(template.Requirements))
		}
		harness.DoVoid(s, actionComplianceFrameworkDelete, map[string]any{"framework_id": created.ID})
	})
}
