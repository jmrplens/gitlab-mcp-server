// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"errors"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opLegacyChanges names the operation in every error the handler returns.
const opLegacyChanges = "mrLegacyChanges"

// LegacyChangesInput names the merge request whose changes are read, and how
// GitLab is to present their diffs. GET
// /projects/:id/merge_requests/:merge_request_iid/changes declares unidiff, and
// reads access_raw_diffs from the request without declaring it
// (lib/api/merge_requests.rb), which merge_requests.md documents and client-go's
// GetMergeRequestChangesOptions models. IncludeGenerated is sent nowhere: it
// decides only whether the Markdown fences the patches of the files GitLab
// marks generated, as it does on mr_review.changes_get (issue 1713).
type LegacyChangesInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id"                  jsonschema:"Project ID or URL-encoded path,required"`
	MRIID            int64                `json:"merge_request_iid"           jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	AccessRawDiffs   *bool                `json:"access_raw_diffs,omitempty"  jsonschema:"Read the diffs from Gitaly rather than the database, which lifts the database's size limits at a higher cost. Use it when overflow came back true"`
	Unidiff          *bool                `json:"unidiff,omitempty"           jsonschema:"Present the diffs in the unified diff format (default false)"`
	IncludeGenerated bool                 `json:"include_generated,omitempty" jsonschema:"Show the patches of files GitLab marks generated, such as package-lock.json, in the text answer too (default: false, those GitLab sent a patch for are listed with their line counts instead). The structured diff carries each file's patch as GitLab returned it either way, empty for a file it collapsed"`
}

// LegacyChangeOutput is one file of the changes, as API::Entities::Diff
// renders it. It mirrors the row mr_review.changes_get publishes, which the
// mrchanges package owns, rather than importing it (C-IMPORTS).
type LegacyChangeOutput struct {
	OldPath       string `json:"old_path"`
	NewPath       string `json:"new_path"`
	AMode         string `json:"a_mode"`
	BMode         string `json:"b_mode"`
	Diff          string `json:"diff"`
	NewFile       bool   `json:"new_file"`
	RenamedFile   bool   `json:"renamed_file"`
	DeletedFile   bool   `json:"deleted_file"`
	GeneratedFile bool   `json:"generated_file"`
	Collapsed     bool   `json:"collapsed,omitempty"`
	TooLarge      bool   `json:"too_large,omitempty"`
}

// LegacyChangesOutput is what the deprecated changes route answers:
// API::Entities::MergeRequestChanges, the merge request itself with every
// file it changes and whether GitLab cut the list short.
type LegacyChangesOutput struct {
	toolutil.HintableOutput
	MergeRequest Output               `json:"merge_request"`
	Changes      []LegacyChangeOutput `json:"changes"`
	// Overflow is true when the database's diff limits cut the changes
	// short, which access_raw_diffs lifts.
	Overflow bool `json:"overflow"`
	// IncludeGenerated carries the caller's include_generated to the Markdown,
	// which leaves the patches of generated files out without it. It is no
	// part of what GitLab answered, so the structured output does not carry it.
	IncludeGenerated bool `json:"-"`
}

// legacyChangesCapture is what the captured answer is read for: the two keys
// API::Entities::MergeRequestChanges adds to the merge request, which
// client-go's MergeRequest, the struct GetMergeRequestChanges decodes into,
// does not model (ADR-0021).
type legacyChangesCapture struct {
	Changes  []*gl.MergeRequestDiff `json:"changes"`
	Overflow bool                   `json:"overflow"`
}

// LegacyChanges reads a merge request with every file it changes through
// GET /projects/:id/merge_requests/:merge_request_iid/changes. GitLab marked
// the route for removal in API v5 in 15.7, pointing to the paged diffs list
// (mr_review.changes_get), and serves it until then.
func LegacyChanges(ctx context.Context, client *gitlabclient.Client, input LegacyChangesInput) (LegacyChangesOutput, error) {
	if err := ctx.Err(); err != nil {
		return LegacyChangesOutput{}, err
	}
	if input.ProjectID == "" {
		return LegacyChangesOutput{}, errors.New(opLegacyChanges + ": project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return LegacyChangesOutput{}, toolutil.ErrRequiredInt64(opLegacyChanges, "merge_request_iid")
	}
	opts := &gl.GetMergeRequestChangesOptions{AccessRawDiffs: input.AccessRawDiffs, Unidiff: input.Unidiff}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	//nolint:staticcheck // SA1019: the deprecated route is the action's subject, and GitLab still serves it.
	mr, _, err := client.GL().MergeRequests.GetMergeRequestChanges(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		return LegacyChangesOutput{}, toolutil.WrapErrWithStatusHint(opLegacyChanges, err, http.StatusNotFound, hintVerifyMR)
	}
	merged, err := mergeRequestOutput(opLegacyChanges, mr, captured)
	if err != nil {
		return LegacyChangesOutput{}, err
	}
	var extra legacyChangesCapture
	if err = captured.Decode(&extra); err != nil {
		return LegacyChangesOutput{}, toolutil.WrapErr(opLegacyChanges, err)
	}
	changes := make([]LegacyChangeOutput, 0, len(extra.Changes))
	for _, d := range extra.Changes {
		if d != nil {
			changes = append(changes, legacyChangeOutput(d))
		}
	}
	return LegacyChangesOutput{MergeRequest: merged, Changes: changes, Overflow: extra.Overflow, IncludeGenerated: input.IncludeGenerated}, nil
}

// legacyChangeOutput converts one file of the changes.
func legacyChangeOutput(d *gl.MergeRequestDiff) LegacyChangeOutput {
	return LegacyChangeOutput{
		OldPath:       d.OldPath,
		NewPath:       d.NewPath,
		AMode:         d.AMode,
		BMode:         d.BMode,
		Diff:          d.Diff,
		NewFile:       d.NewFile,
		RenamedFile:   d.RenamedFile,
		DeletedFile:   d.DeletedFile,
		GeneratedFile: d.GeneratedFile,
		Collapsed:     d.Collapsed,
		TooLarge:      d.TooLarge,
	}
}
