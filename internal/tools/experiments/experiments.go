// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package experiments

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the experiments API, with the escaped experiment name in
// its segment.
const (
	experimentsPath = "experiments"
	assignmentsPath = "experiments/%s/assignments"
	cachePath       = "experiments/%s/cache"
)

// The operations the actions wrap their errors with.
const (
	opList             = "gitlab_admin_experiment_list"
	opAssignmentGet    = "gitlab_admin_experiment_assignment_get"    //#nosec G101 -- operation name, not a credential
	opAssignmentCreate = "gitlab_admin_experiment_assignment_create" //#nosec G101 -- operation name, not a credential
	opAssignmentDelete = "gitlab_admin_experiment_assignment_delete" //#nosec G101 -- operation name, not a credential
	opCacheDelete      = "gitlab_admin_experiment_cache_delete"
)

// The parameters that name an experiment.
const (
	paramExperimentName = "experiment_name"
	paramName           = "name"
)

// The hints of a refused request. GitLab answers 403 to anyone who is not a
// GitLab team member, and 400 with its reason for an experiment it does not
// define, a context it cannot resolve, or experimentation that is not
// running.
const (
	hintTeamMember = "the experiments API answers GitLab team members only, members of the gitlab-com group on GitLab.com"
	hintBadRequest = "GitLab refused the experiment or its context, and the message says why. admin.experiment_list names each experiment and the context keys it declares"
)

// Context names the subjects an experiment's assignment is for. Pass every
// key the experiment declares. GitLab resolves user and actor from the
// user's username, and namespace and project from their full paths.
type Context struct {
	User      string `json:"user,omitempty"      url:"user,omitempty"      jsonschema:"Username of the user the assignment is for. Defaults to the caller when no context is given"`
	Namespace string `json:"namespace,omitempty" url:"namespace,omitempty" jsonschema:"Full path of the namespace the assignment is for"`
	Project   string `json:"project,omitempty"   url:"project,omitempty"   jsonschema:"Full path of the project the assignment is for"`
}

// ListInput takes no parameter: GitLab lists every experiment it defines.
type ListInput struct{}

// AssignmentInput names an experiment and the context of the assignment.
type AssignmentInput struct {
	ExperimentName string   `json:"experiment_name"   jsonschema:"Name of the experiment, as admin.experiment_list shows it in key,required"`
	Context        *Context `json:"context,omitempty" jsonschema:"The context of the assignment. Leave it out for the caller's own"`
}

// AssignmentCreateInput forces a variant on one context of an experiment.
type AssignmentCreateInput struct {
	ExperimentName string   `json:"experiment_name"   jsonschema:"Name of the experiment, as admin.experiment_list shows it in key,required"`
	Variant        string   `json:"variant"           jsonschema:"Variant to assign, such as control or candidate,required"`
	Context        *Context `json:"context,omitempty" jsonschema:"The context of the assignment. Leave it out for the caller's own"`
}

// CacheDeleteInput names the experiment whose cached assignments are dropped.
type CacheDeleteInput struct {
	Name string `json:"name" jsonschema:"Cache key of the experiment, its name. GitLab clears any matching cache entry, even one of an experiment no longer defined,required"`
}

// assignmentQuery is the query of an assignment's read and clear.
type assignmentQuery struct {
	Context *Context `url:"context,omitempty"`
}

// assignmentBody is the body of a forced assignment.
type assignmentBody struct {
	Variant string   `json:"variant"`
	Context *Context `json:"context,omitempty"`
}

// Gate is one gate of an experiment's feature flag that GitLab reports set.
type Gate struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

// CurrentStatus is the rollout state of an experiment's feature flag.
type CurrentStatus struct {
	State string `json:"state"`
	Gates []Gate `json:"gates,omitempty"`
}

// Definition is the definition of an experiment's feature flag.
type Definition struct {
	Name            string `json:"name"`
	IntroducedByURL string `json:"introduced_by_url,omitempty"`
	RolloutIssueURL string `json:"rollout_issue_url,omitempty"`
	Milestone       string `json:"milestone,omitempty"`
	Type            string `json:"type,omitempty"`
	Group           string `json:"group,omitempty"`
	DefaultEnabled  bool   `json:"default_enabled"`
}

// Experiment is one experiment as API::Entities::Experiment renders it.
type Experiment struct {
	Key           string         `json:"key"`
	Context       []string       `json:"context,omitempty"`
	Definition    *Definition    `json:"definition,omitempty"`
	CurrentStatus *CurrentStatus `json:"current_status,omitempty"`
}

// ListOutput is every experiment the instance defines.
type ListOutput struct {
	toolutil.HintableOutput
	Experiments []Experiment `json:"experiments"`
}

// AssignmentOutput is the variant one context of an experiment is assigned.
type AssignmentOutput struct {
	toolutil.HintableOutput
	Experiment string `json:"experiment"`
	Variant    string `json:"variant"`
	ContextKey string `json:"context_key"`
	Cached     bool   `json:"cached"`
}

// List reads every experiment the instance defines, through GET
// /experiments.
func List(ctx context.Context, client *gitlabclient.Client, _ ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	var experiments []Experiment
	if err := send(ctx, client, opList, http.MethodGet, experimentsPath, nil, &experiments); err != nil {
		return ListOutput{}, err
	}
	if experiments == nil {
		experiments = []Experiment{}
	}
	return ListOutput{Experiments: experiments}, nil
}

// AssignmentGet reads the variant a context of an experiment is assigned,
// through GET /experiments/:experiment_name/assignments.
func AssignmentGet(ctx context.Context, client *gitlabclient.Client, input AssignmentInput) (AssignmentOutput, error) {
	if err := requireName(ctx, opAssignmentGet, paramExperimentName, input.ExperimentName); err != nil {
		return AssignmentOutput{}, err
	}
	var out AssignmentOutput
	err := send(ctx, client, opAssignmentGet, http.MethodGet, fmt.Sprintf(assignmentsPath, toolutil.EscapePathSegment(input.ExperimentName)),
		assignmentQuery{Context: input.Context}, &out)
	return out, err
}

// AssignmentCreate forces a variant on a context of an experiment, through
// POST /experiments/:experiment_name/assignments. The assignment persists
// until it is overwritten or cleared.
func AssignmentCreate(ctx context.Context, client *gitlabclient.Client, input AssignmentCreateInput) (AssignmentOutput, error) {
	if err := requireName(ctx, opAssignmentCreate, paramExperimentName, input.ExperimentName); err != nil {
		return AssignmentOutput{}, err
	}
	if strings.TrimSpace(input.Variant) == "" {
		return AssignmentOutput{}, toolutil.ErrRequiredString(opAssignmentCreate, "variant")
	}
	var out AssignmentOutput
	err := send(ctx, client, opAssignmentCreate, http.MethodPost, fmt.Sprintf(assignmentsPath, toolutil.EscapePathSegment(input.ExperimentName)),
		assignmentBody{Variant: input.Variant, Context: input.Context}, &out)
	return out, err
}

// AssignmentDelete clears the variant a context of an experiment is
// assigned, returning it to the experiment's rollout, through DELETE
// /experiments/:experiment_name/assignments.
func AssignmentDelete(ctx context.Context, client *gitlabclient.Client, input AssignmentInput) error {
	if err := requireName(ctx, opAssignmentDelete, paramExperimentName, input.ExperimentName); err != nil {
		return err
	}
	return send(ctx, client, opAssignmentDelete, http.MethodDelete, fmt.Sprintf(assignmentsPath, toolutil.EscapePathSegment(input.ExperimentName)),
		assignmentQuery{Context: input.Context}, nil)
}

// CacheDelete drops every cached assignment of an experiment, through DELETE
// /experiments/:name/cache.
func CacheDelete(ctx context.Context, client *gitlabclient.Client, input CacheDeleteInput) error {
	if err := requireName(ctx, opCacheDelete, paramName, input.Name); err != nil {
		return err
	}
	return send(ctx, client, opCacheDelete, http.MethodDelete, fmt.Sprintf(cachePath, toolutil.EscapePathSegment(input.Name)), nil, nil)
}

// requireName refuses, before any request, a call that has ended, names no
// experiment, or names one that would leave its path segment.
func requireName(ctx context.Context, op, param, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		return toolutil.ErrRequiredString(op, param)
	}
	return toolutil.RejectTraversalArg(op, param, name)
}

// send sends one experiments request and decodes its answer into out, which
// is nil for an answer with no body.
func send(ctx context.Context, client *gitlabclient.Client, op, method, path string, opt, out any) error {
	req, err := client.GL().NewRequest(method, path, opt, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, out); err != nil {
		return refusal(op, err)
	}
	return nil
}

// refusal wraps what GitLab refused an experiments request with, adding the
// way out its status names. The team member hint follows a permission
// refusal rather than a 403, since GitLab refuses a missing permission with
// 401 at a family of REST routes.
func refusal(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(op, err, hintBadRequest)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintTeamMember)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}
