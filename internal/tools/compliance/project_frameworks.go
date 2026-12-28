// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// queryCarriedFrameworks reads which frameworks the named projects carry. A
// project carries at most 20, so they come whole.
const queryCarriedFrameworks = `
query($ids: [ID!], $first: Int) {
  projects(ids: $ids, first: $first) {
    nodes {
      id
      complianceFrameworks { nodes { id name } }
    }
  }
}`

// mutationSetProjectFrameworks replaces the frameworks of a project.
const mutationSetProjectFrameworks = `
mutation($input: ProjectUpdateComplianceFrameworksInput!) {
  payload: projectUpdateComplianceFrameworks(input: $input) {
    object: project {
      id name fullPath webUrl
      complianceFrameworks { nodes { id name } }
    }
    errors
  }
}`

// opProjectFrameworkSet is the label the write reports its errors under.
const opProjectFrameworkSet = "set_project_compliance_frameworks"

// maxFrameworksPerCall is how many frameworks GitLab takes in one call
// (Mutations::Projects::UpdateComplianceFrameworks::MAX_FRAMEWORKS). A project
// carries up to 20, so a longer set is built with add_project_ids.
const maxFrameworksPerCall = 10

// hintSetFrameworks is what a caller can check when GitLab refuses the set.
// GitLab writes it with no transaction (ComplianceManagement::Frameworks::
// UpdateProjectService), so a refusal can leave part of it on the project. The
// role is the one in the project's own group, not in the top-level group the
// other writes ask for, since GitLab checks the project here.
const hintSetFrameworks = "verify project_id with project.get and the framework IDs with compliance.framework_list. GitLab takes at most 10 frameworks in one call and 20 in a project. " +
	"It adds the new ones one by one, then removes the ones left out, and stops at the first it cannot change, so part of the set may be written: read what the project carries with compliance.framework_list_project before trying again. " +
	"Setting the frameworks of a project needs the Owner or Security Manager role in the group the project is in, inherited roles included, or a custom role with the admin_compliance_framework permission, and a license that includes them"

// hintCarriers is what a caller can check when GitLab does not answer the
// projects a write is compared with.
const hintCarriers = "verify the project IDs with project.get, which answers only for a project the token can see"

// SetProjectFrameworksInput is the frameworks a project is to carry.
type SetProjectFrameworksInput struct {
	ProjectID       int64   `json:"project_id"                 jsonschema:"Numeric ID of the project,required"`
	FrameworkIDs    []int64 `json:"framework_ids,omitempty"    jsonschema:"Numeric IDs of every framework the project is to carry, at most 10. The ones it carries and this list leaves out are removed, so include the ones to keep"`
	ClearFrameworks bool    `json:"clear_frameworks,omitempty" jsonschema:"Remove every framework from the project. Cannot be combined with framework_ids"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms taking frameworks off the project, which deletes the compliance status GitLab holds for them. Pass true only after the user approves that. Only required when the project carries a framework the call leaves out. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// FrameworkRef names a framework.
type FrameworkRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// SetProjectFrameworksOutput is the project with the frameworks it carries
// after the write.
type SetProjectFrameworksOutput struct {
	toolutil.HintableOutput
	Project    ProjectRef     `json:"project"`
	Frameworks []FrameworkRef `json:"frameworks"         jsonschema:"Frameworks the project carries after the write, as GitLab answers them"`
	Warnings   []string       `json:"warnings,omitempty" jsonschema:"What the call asked for that GitLab did not do. GitLab reports none of it as an error, so read them before taking the call as done"`
}

// gqlFrameworkRef is a framework read for its name.
type gqlFrameworkRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// output converts a framework's name.
func (f gqlFrameworkRef) output() FrameworkRef {
	return FrameworkRef{ID: gidNumber(f.ID), Name: f.Name}
}

// gqlCarrier is a project with the frameworks it carries, null when GitLab
// does not show them to the caller.
type gqlCarrier struct {
	ID         string                  `json:"id"`
	Frameworks *nodes[gqlFrameworkRef] `json:"complianceFrameworks"`
}

// carriersData is the data of [queryCarriedFrameworks].
type carriersData struct {
	Projects *nodes[gqlCarrier] `json:"projects"`
}

// gqlProjectWithFrameworks is the project the mutation returns.
type gqlProjectWithFrameworks struct {
	gqlProjectRef
	Frameworks *nodes[gqlFrameworkRef] `json:"complianceFrameworks"`
}

// frameworkRefs converts the frameworks of a project. It reports false when
// GitLab answered the list or any entry of it null, since a set with a hole in
// it cannot be compared with another.
func frameworkRefs(carried *nodes[gqlFrameworkRef]) ([]FrameworkRef, bool) {
	if carried == nil {
		return []FrameworkRef{}, false
	}
	refs, _ := toolutil.NodesAnswered(carried.Nodes, gqlFrameworkRef.output)
	return refs, carried.hidden() == 0
}

// carriedFrameworks reads the frameworks of the named projects, keyed by the
// project's ID. A project GitLab does not answer, or whose frameworks it does
// not show whole, has no entry. An answer with an error beside it is an error
// here: what such an answer leaves out cannot be told, and both callers do the
// safe thing with a read that failed.
func carriedFrameworks(ctx context.Context, client *gitlabclient.Client, op string, projects []int64) (map[int64][]FrameworkRef, error) {
	carried := map[int64][]FrameworkRef{}
	for ids := range slices.Chunk(projects, toolutil.GraphQLMaxFirst) {
		data, said, err := read[carriersData](ctx, client, op, queryCarriedFrameworks,
			map[string]any{"ids": gids(gidProject, ids), "first": toolutil.GraphQLMaxFirst})
		if err != nil {
			return nil, err
		}
		if data.Projects == nil || data.Projects.Nodes == nil || len(said) > 0 {
			return nil, withheld(op, "the projects", hintCarriers, said)
		}
		for _, project := range data.Projects.Nodes {
			if project == nil {
				continue
			}
			if refs, whole := frameworkRefs(project.Frameworks); whole {
				carried[gidNumber(project.ID)] = refs
			}
		}
	}
	return carried, nil
}

// projectWarnings reads back the projects a framework write was asked to add
// or remove, and names each one GitLab left as it was.
func projectWarnings(ctx context.Context, client *gitlabclient.Client, op string, framework int64, added, removed []int64) []string {
	projects := slices.Concat(added, removed)
	if len(projects) == 0 {
		return nil
	}
	carried, err := carriedFrameworks(ctx, client, op, projects)
	if err != nil {
		return []string{"GitLab does not report a project it could not add or remove, and reading the projects back failed (" + err.Error() + "): check them with compliance.framework_get"}
	}
	var warnings []string
	for i, id := range projects {
		refs, known := carried[id]
		has := slices.ContainsFunc(refs, func(ref FrameworkRef) bool { return ref.ID == framework })
		wanted := i < len(added)
		if !known {
			warnings = append(warnings, fmt.Sprintf("GitLab does not show the frameworks of project %d, so whether the call changed them is unknown", id))
			continue
		}
		if wanted && !has {
			warnings = append(warnings, fmt.Sprintf("project %d does not carry the framework: GitLab did not add it and gave no reason. It must exist, belong to the framework's top-level group and carry fewer than 20 frameworks", id))
		}
		if !wanted && has {
			warnings = append(warnings, fmt.Sprintf("project %d still carries the framework: GitLab did not remove it and gave no reason", id))
		}
	}
	return warnings
}

// SetProjectFrameworks replaces the frameworks a project carries. A call that
// removes one is confirmed first, since GitLab deletes the project's
// compliance status with it.
func SetProjectFrameworks(ctx context.Context, client *gitlabclient.Client, input SetProjectFrameworksInput) (SetProjectFrameworksOutput, error) {
	if err := input.validate(); err != nil {
		return SetProjectFrameworksOutput{}, fmt.Errorf("%s: %w", opProjectFrameworkSet, err)
	}
	if err := confirmFrameworksDropped(ctx, client, input); err != nil {
		return SetProjectFrameworksOutput{}, err
	}
	project, said, err := write[gqlProjectWithFrameworks](ctx, client, opProjectFrameworkSet, "project", hintSetFrameworks, mutationSetProjectFrameworks,
		map[string]any{
			"projectId":              toolutil.FormatGID(gidProject, input.ProjectID),
			"complianceFrameworkIds": gids(gidFramework, input.FrameworkIDs),
		})
	if err != nil {
		return SetProjectFrameworksOutput{}, stoppedPartWay(err, project)
	}
	refs, whole := frameworkRefs(project.Frameworks)
	out := SetProjectFrameworksOutput{Project: project.output(), Frameworks: refs}
	if refused := toolutil.GraphQLTopLevelError(opProjectFrameworkSet, said); refused != nil {
		out.Warnings = append(out.Warnings, "GitLab ran the write and said this beside it: "+refused.Error())
	}
	if !whole {
		out.Warnings = append(out.Warnings, "GitLab does not show this credential every framework of the project, so the set after the write is unknown: a framework GitLab skipped would be missing here with no error")
		return out, nil
	}
	out.Warnings = append(out.Warnings, setWarnings(refs, input.FrameworkIDs)...)
	return out, nil
}

// stoppedPartWay adds to the refusal of a set the frameworks the project
// carries after it, when GitLab answered the project whole beside its errors.
// The ones it added before the refusal are among them.
func stoppedPartWay(refused error, project *gqlProjectWithFrameworks) error {
	if project == nil {
		return refused
	}
	refs, whole := frameworkRefs(project.Frameworks)
	if !whole {
		return refused
	}
	if len(refs) == 0 {
		return fmt.Errorf("%w. The project carries no framework after this call", refused)
	}
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, strconv.FormatInt(ref.ID, 10))
	}
	return fmt.Errorf("%w. The project carries these frameworks after this call: %s", refused, strings.Join(ids, ", "))
}

// validate refuses a call that names no set, two of them, or one GitLab
// refuses whole.
func (i SetProjectFrameworksInput) validate() error {
	if i.ProjectID <= 0 {
		return toolutil.ErrFieldRequired("project_id")
	}
	if i.ClearFrameworks {
		if len(i.FrameworkIDs) > 0 {
			return errors.New("clear_frameworks removes every framework and framework_ids names the ones to carry: give one of them")
		}
		return nil
	}
	if len(i.FrameworkIDs) == 0 {
		return errors.New("framework_ids is required: name every framework the project is to carry, or send clear_frameworks=true to remove them all")
	}
	if len(i.FrameworkIDs) > maxFrameworksPerCall {
		return fmt.Errorf("framework_ids holds %d frameworks and GitLab takes at most %d in one call: add the project to the rest with add_project_ids of compliance.framework_update, which removes none", len(i.FrameworkIDs), maxFrameworksPerCall)
	}
	return requireIDs("framework_ids", i.FrameworkIDs)
}

// setWarnings compares the frameworks a project carries with the ones asked
// for. GitLab skips a framework of another top-level group without a word.
func setWarnings(carried []FrameworkRef, wanted []int64) []string {
	var warnings []string
	for _, id := range wanted {
		if !slices.ContainsFunc(carried, func(ref FrameworkRef) bool { return ref.ID == id }) {
			warnings = append(warnings, fmt.Sprintf("the project does not carry framework %d: GitLab skips a framework that belongs to another top-level group and reports no error", id))
		}
	}
	for _, ref := range dropped(carried, wanted) {
		warnings = append(warnings, fmt.Sprintf("the project still carries framework %d, which the call left out", ref.ID))
	}
	return warnings
}

// dropped returns the frameworks of carried that wanted leaves out.
func dropped(carried []FrameworkRef, wanted []int64) []FrameworkRef {
	var out []FrameworkRef
	for _, ref := range carried {
		if !slices.Contains(wanted, ref.ID) {
			out = append(out, ref)
		}
	}
	return out
}

// confirmFrameworksDropped asks before the set takes a framework from the
// project. The project's frameworks are read first, so a call that only adds
// asks nothing; a read that fails, or that GitLab answers in part, asks
// rather than assumes nothing is lost.
func confirmFrameworksDropped(ctx context.Context, client *gitlabclient.Client, input SetProjectFrameworksInput) error {
	if toolutil.GuardedCallAnswered(ctx) {
		return nil
	}
	target := toolutil.ConfirmTargetProject(strconv.FormatInt(input.ProjectID, 10))
	question := i18n.New(i18n.ConfirmComplianceFrameworksUnknown, i18n.M("target", target))
	carried, err := carriedFrameworks(ctx, client, opProjectFrameworkSet, []int64{input.ProjectID})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if refs, known := carried[input.ProjectID]; err == nil && known {
		lost := dropped(refs, input.FrameworkIDs)
		if len(lost) == 0 {
			return nil
		}
		names := make([]string, 0, len(lost))
		for _, ref := range lost {
			names = append(names, toolutil.EscapeConsentValue(ref.Name))
		}
		question = i18n.New(i18n.ConfirmComplianceFrameworksDropped,
			i18n.M("target", target), i18n.S("frameworks", strings.Join(names, ", ")))
	}
	return toolutil.ConfirmGuardedCall(ctx, opProjectFrameworkSet, toolutil.ComplianceFrameworksConfirmID, question,
		"the user declined removing compliance frameworks from the project; include the ones it carries in framework_ids to keep them")
}
