// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package commits

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Action specifies a single file operation within a commit. It mirrors
// gl.CommitActionOptions field-for-field (C-IMPORTS).
type Action struct {
	Action          string  `json:"action"    jsonschema:"Action to perform on the file (create, update, delete, move, chmod),required"`
	FilePath        string  `json:"file_path" jsonschema:"Full path of the file (e.g. src/main.go),required"`
	PreviousPath    string  `json:"previous_path,omitempty" jsonschema:"Original path when action is move"`
	Content         *string `json:"content,omitempty"    jsonschema:"File content. Required for update. An empty string empties the file, on a move too. Left out, create makes an empty file and move keeps the content"`
	Encoding        string  `json:"encoding,omitempty"   jsonschema:"Content encoding: 'text' (default) or 'base64'"`
	LastCommitID    string  `json:"last_commit_id,omitempty" jsonschema:"Last known commit ID of this file for conflict detection"`
	ExecuteFilemode *bool   `json:"execute_filemode,omitempty" jsonschema:"Required for chmod: true sets the executable flag on the file, false removes it"`
}

// CreateInput defines parameters for creating a commit with file actions.
// It mirrors gl.CreateCommitOptions (C-IMPORTS).
type CreateInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"      jsonschema:"Project ID or URL-encoded path,required"`
	Branch        string               `json:"branch"          jsonschema:"Target branch name,required"`
	CommitMessage string               `json:"commit_message"  jsonschema:"Commit message,required"`
	StartBranch   string               `json:"start_branch,omitempty" jsonschema:"Branch to start from if target branch does not exist"`
	StartSHA      string               `json:"start_sha,omitempty"    jsonschema:"SHA to start from if target branch does not exist (alternative to start_branch)"`
	StartProject  toolutil.StringOrInt `json:"start_project,omitempty" jsonschema:"Project ID or path of the source project to start the branch from (for cross-project commits)"`
	Actions       []Action             `json:"actions,omitempty" jsonschema:"List of file actions (create, update, delete, move, chmod). Required unless allow_empty is true"`
	AllowEmpty    bool                 `json:"allow_empty,omitempty" jsonschema:"When true, create a commit that changes no file, with actions left out. GitLab ignores it on a commit with actions. Needs GitLab 18.8"`
	AuthorEmail   string               `json:"author_email,omitempty" jsonschema:"Custom author email"`
	AuthorName    string               `json:"author_name,omitempty"  jsonschema:"Custom author name"`
	Stats         *bool                `json:"stats,omitempty"        jsonschema:"Include commit stats (additions, deletions, total) in the response (default true). Pass false to leave them out"`
	Force         bool                 `json:"force,omitempty"        jsonschema:"When true, reset the target branch to the starting point (start_branch or start_sha) plus this commit, dropping from the branch the commits the starting point does not have. Needs the user's approval: confirm=true once they approve, or an elicitation prompt"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms creating the commit with force, which drops from the target branch the commits its starting point does not have. Pass true only after the user approves that. Only required when force is true. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// Output represents a created commit. It mirrors the full gl.Commit payload
// (C-IMPORTS), surfacing trailers, the last associated pipeline, and stats.
//
// extended_trailers maps each trailer to the list of its values, which is how
// Gitlab::Git::Commit#parse_commit_trailers builds it and how
// lib/api/entities/commit.rb documents it.
type Output struct {
	toolutil.HintableOutput
	ID               string              `json:"id"`
	ShortID          string              `json:"short_id"`
	Title            string              `json:"title"`
	Message          string              `json:"message,omitempty"`
	AuthorName       string              `json:"author_name"`
	AuthorEmail      string              `json:"author_email"`
	AuthoredDate     string              `json:"authored_date,omitempty"`
	CommitterName    string              `json:"committer_name"`
	CommitterEmail   string              `json:"committer_email"`
	CommittedDate    string              `json:"committed_date"`
	CreatedAt        string              `json:"created_at,omitempty"`
	WebURL           string              `json:"web_url"`
	ParentIDs        []string            `json:"parent_ids,omitempty"`
	Status           string              `json:"status,omitempty"`
	ProjectID        int64               `json:"project_id,omitempty"`
	Trailers         map[string]string   `json:"trailers,omitempty"`
	ExtendedTrailers map[string][]string `json:"extended_trailers,omitempty"`
	LastPipeline     *LastPipelineOutput `json:"last_pipeline,omitempty"`
	Stats            *CommitStatsOutput  `json:"stats,omitempty"`

	// revert says the answer is a revert's, so that the card of a dry run,
	// which holds no commit, names the action that was rehearsed.
	revert bool
}

// CommitStatsOutput mirrors gl.CommitStats: line additions/deletions/total
// for a commit.
type CommitStatsOutput struct {
	Additions int64 `json:"additions"`
	Deletions int64 `json:"deletions"`
	Total     int64 `json:"total"`
}

// LastPipelineOutput mirrors gl.PipelineInfo, the pipeline summary embedded in
// a commit payload as last_pipeline. Canonical shape shared via toolutil.
type LastPipelineOutput = toolutil.LastPipelineOutput

// BasicUserOutput is the user GitLab renders on a commit comment and a commit
// status, with lib/api/entities/user_basic.rb. client-go decodes it into
// gl.Author, which carries the keys of a commit author's identity (email,
// blocked, created_at) that UserBasic does not send, and leaves out the four
// it does send beyond the name: public_email, locked, avatar_url and web_url,
// which [toolutil.FillEmbeddedUsers] reads off the captured response.
type BasicUserOutput struct {
	ID          int64  `json:"id,omitempty"`
	Username    string `json:"username,omitempty"`
	PublicEmail string `json:"public_email,omitempty"`
	Name        string `json:"name,omitempty"`
	State       string `json:"state,omitempty"`
	Locked      bool   `json:"locked,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// authorToOutput maps gl.Author to *BasicUserOutput, or nil when the author is
// empty (zero-valued). UserBasic always sends the id and the username of a
// user it renders, so an author with neither is one GitLab did not send.
func authorToOutput(a gl.Author) *BasicUserOutput {
	if a.ID == 0 && a.Username == "" && a.Name == "" {
		return nil
	}
	return &BasicUserOutput{
		ID:       a.ID,
		Username: a.Username,
		Name:     a.Name,
		State:    a.State,
	}
}

// Create creates a new commit in the specified GitLab project with one
// or more file actions. Supports optional start branch (to create a new branch
// from an existing one) and custom author metadata. Returns the created commit
// details or an error if the API call fails. A commit created with force is
// confirmed first, as [toolutil.ConfirmCommitForce] describes.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("commitCreate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if len(input.Actions) == 0 && !input.AllowEmpty {
		return Output{}, errors.New("commitCreate: give at least one file action in actions, or set allow_empty to true to create a commit that changes no file")
	}
	if err := toolutil.ConfirmCommitForce(ctx, "commitCreate", input.Force, string(input.ProjectID), input.Branch); err != nil {
		return Output{}, err
	}

	actions := make([]*gl.CommitActionOptions, len(input.Actions))
	for i, a := range input.Actions {
		action := &gl.CommitActionOptions{
			Action:          new(gl.FileActionValue(a.Action)),
			FilePath:        new(a.FilePath),
			ExecuteFilemode: a.ExecuteFilemode,
		}
		if a.PreviousPath != "" {
			action.PreviousPath = new(a.PreviousPath)
		}
		if a.Content != nil {
			action.Content = new(toolutil.NormalizeText(*a.Content))
		}
		if a.Encoding != "" {
			action.Encoding = new(a.Encoding)
		}
		if a.LastCommitID != "" {
			action.LastCommitID = new(a.LastCommitID)
		}
		actions[i] = action
	}

	opts := &gl.CreateCommitOptions{
		Branch:        new(input.Branch),
		CommitMessage: new(toolutil.NormalizeText(input.CommitMessage)),
		Actions:       actions,
		Stats:         input.Stats,
	}
	if input.StartBranch != "" {
		opts.StartBranch = new(input.StartBranch)
	}
	if input.StartSHA != "" {
		opts.StartSHA = new(input.StartSHA)
	}
	if input.StartProject != "" {
		opts.StartProject = new(string(input.StartProject))
	}
	if input.AuthorEmail != "" {
		opts.AuthorEmail = new(input.AuthorEmail)
	}
	if input.AuthorName != "" {
		opts.AuthorName = new(input.AuthorName)
	}
	if input.Force {
		opts.Force = new(true)
	}
	if input.AllowEmpty {
		opts.AllowEmpty = new(true)
	}

	commit, _, err := client.GL().Commits.CreateCommit(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint("commitCreate", err, refusedCommitHint(input))
		}
		return Output{}, toolutil.WrapErrWithMessage("commitCreate", err)
	}
	return ToOutput(commit), nil
}

// refusedCommitHint is what to check when GitLab answers 400 to a commit. One
// with no actions is refused by every release that does not read allow_empty,
// whose answer says only that actions is required.
func refusedCommitHint(input CreateInput) string {
	if len(input.Actions) == 0 {
		return "check that the branch exists. GitLab reads allow_empty from 18.8, and an older one refuses every commit with no actions, so give at least one file action there"
	}
	return "check that the branch exists, file paths are valid, and required content is provided for create/update actions"
}

// commitFields holds the gl.Commit values shared by Output and DetailOutput.
// Centralizing the mapping keeps the two typed constructors from diverging and
// avoids duplicated conversion logic.
type commitFields struct {
	id, shortID, title, message                    string
	authorName, authorEmail                        string
	committerName, committerEmail                  string
	authoredDate, committedDate, createdAt, webURL string
	status                                         string
	projectID                                      int64
	parentIDs                                      []string
	trailers                                       map[string]string
	extendedTrailers                               map[string][]string
	lastPipeline                                   *LastPipelineOutput
	stats                                          *CommitStatsOutput
}

// commitToFields maps a gl.Commit into the shared commitFields intermediate,
// stringifying timestamps and projecting nested objects.
func commitToFields(c *gl.Commit) commitFields {
	f := commitFields{
		id:               c.ID,
		shortID:          c.ShortID,
		title:            c.Title,
		message:          c.Message,
		authorName:       c.AuthorName,
		authorEmail:      c.AuthorEmail,
		committerName:    c.CommitterName,
		committerEmail:   c.CommitterEmail,
		webURL:           c.WebURL,
		parentIDs:        c.ParentIDs,
		projectID:        c.ProjectID,
		trailers:         c.Trailers,
		extendedTrailers: c.ExtendedTrailers,
		lastPipeline:     pipelineInfoToOutput(c.LastPipeline),
	}
	// The three timestamps go out in the wire form every other date this server
	// publishes takes. Go's default layout, which these used to carry, is not
	// RFC 3339, so nothing could parse them back: the Markdown time helper fell
	// through to its escape branch and printed "2026-03-20 15:45:00 +0000 UTC"
	// where every other card shows a date a reader can read.
	f.committedDate = toolutil.RFC3339Ptr(c.CommittedDate)
	f.authoredDate = toolutil.RFC3339Ptr(c.AuthoredDate)
	f.createdAt = toolutil.RFC3339Ptr(c.CreatedAt)
	if c.Status != nil {
		f.status = string(*c.Status)
	}
	if c.Stats != nil {
		f.stats = &CommitStatsOutput{
			Additions: c.Stats.Additions,
			Deletions: c.Stats.Deletions,
			Total:     c.Stats.Total,
		}
	}
	return f
}

// ToOutput converts a GitLab API [gl.Commit] to the list/summary MCP tool
// output format, mirroring the full commit payload.
func ToOutput(c *gl.Commit) Output {
	f := commitToFields(c)
	return Output{
		ID:               f.id,
		ShortID:          f.shortID,
		Title:            f.title,
		Message:          f.message,
		AuthorName:       f.authorName,
		AuthorEmail:      f.authorEmail,
		AuthoredDate:     f.authoredDate,
		CommitterName:    f.committerName,
		CommitterEmail:   f.committerEmail,
		CommittedDate:    f.committedDate,
		CreatedAt:        f.createdAt,
		WebURL:           f.webURL,
		ParentIDs:        f.parentIDs,
		Status:           f.status,
		ProjectID:        f.projectID,
		Trailers:         f.trailers,
		ExtendedTrailers: f.extendedTrailers,
		LastPipeline:     f.lastPipeline,
		Stats:            f.stats,
	}
}

// ListInput defines parameters for listing commits in a GitLab project.
// It mirrors gl.ListCommitsOptions (C-IMPORTS) and supports offset and keyset
// pagination; the route declares no order_by or sort (issue 1670).
type ListInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"            jsonschema:"Project ID or URL-encoded path,required"`
	RefName     string               `json:"ref_name,omitempty"    jsonschema:"Branch name, tag, or commit SHA to list commits from (default: default branch)"`
	Since       string               `json:"since,omitempty"       jsonschema:"Return commits after this date (ISO 8601 format, e.g. 2025-01-01T00:00:00Z)"`
	Until       string               `json:"until,omitempty"       jsonschema:"Return commits before this date (ISO 8601 format, e.g. 2025-12-31T23:59:59Z)"`
	Path        string               `json:"path,omitempty"        jsonschema:"File path to filter commits by (only commits touching this path)"`
	Follow      *bool                `json:"follow,omitempty"      jsonschema:"When path names a single file, whether to follow its renames (default true). Pass false to list only the commits made while the file had its current path. GitLab can refuse true together with pagination=keyset. Needs GitLab 18.10"`
	Order       string               `json:"order,omitempty"       jsonschema:"Order of the commits: default (newest first) or topo (every commit before its parents, as git log --topo-order lists them)"`
	Author      string               `json:"author,omitempty"      jsonschema:"Filter by commit author name or email"`
	All         bool                 `json:"all,omitempty"         jsonschema:"Retrieve every commit from the whole repository (across all branches)"`
	WithStats   bool                 `json:"with_stats,omitempty"  jsonschema:"Include commit stats (additions, deletions, total)"`
	FirstParent bool                 `json:"first_parent,omitempty" jsonschema:"Follow only the first parent commit upon seeing a merge commit"`
	Trailers    bool                 `json:"trailers,omitempty"    jsonschema:"Parse and include Git trailers for every commit"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// ListOutput holds a paginated list of commits.
type ListOutput struct {
	toolutil.HintableOutput
	Commits    []Output                  `json:"commits"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// List retrieves a paginated list of commits for a GitLab project.
// Supports filtering by branch/tag, date range, file path, and author.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("commitList: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	opts := &gl.ListCommitsOptions{Follow: input.Follow}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.LegacyPagination(input.KeysetPaginationInput))
	if input.RefName != "" {
		opts.RefName = new(input.RefName)
	}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "since", Value: input.Since, Dest: &opts.Since},
		toolutil.TimeInput{Field: "until", Value: input.Until, Dest: &opts.Until},
	); err != nil {
		return ListOutput{}, fmt.Errorf("commitList: %w", err)
	}
	if input.Path != "" {
		opts.Path = new(input.Path)
	}
	if input.Order != "" {
		opts.Order = new(gl.CommitOrderValue(input.Order))
	}
	if input.Author != "" {
		opts.Author = new(input.Author)
	}
	if input.All {
		opts.All = new(true)
	}
	if input.WithStats {
		opts.WithStats = new(true)
	}
	if input.FirstParent {
		opts.FirstParent = new(true)
	}
	if input.Trailers {
		opts.Trailers = new(true)
	}

	page, resp, err := client.GL().Commits.ListCommits(string(input.ProjectID), opts, gl.WithContext(ctx), toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("commitList", err, http.StatusNotFound,
			"verify project_id with project.get and ref_name (branch/tag/SHA) with branch.list or tag.list")
	}
	out := make([]Output, len(page))
	for i, c := range page {
		out[i] = ToOutput(c)
	}
	return ListOutput{Commits: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetInput defines parameters for retrieving a single commit. It mirrors
// gl.GetCommitOptions (C-IMPORTS).
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SHA       string               `json:"sha"        jsonschema:"Commit SHA hash to retrieve,required"`
	Stats     *bool                `json:"stats,omitempty" jsonschema:"Include commit stats (additions, deletions, total) in the response (default true). Pass false to leave them out"`
}

// DetailOutput represents a single commit with full details. It mirrors the
// full gl.Commit payload (C-IMPORTS).
type DetailOutput struct {
	toolutil.HintableOutput
	ID               string              `json:"id"`
	ShortID          string              `json:"short_id"`
	Title            string              `json:"title"`
	Message          string              `json:"message"`
	AuthorName       string              `json:"author_name"`
	AuthorEmail      string              `json:"author_email"`
	AuthoredDate     string              `json:"authored_date,omitempty"`
	CommitterName    string              `json:"committer_name"`
	CommitterEmail   string              `json:"committer_email"`
	CommittedDate    string              `json:"committed_date"`
	CreatedAt        string              `json:"created_at,omitempty"`
	WebURL           string              `json:"web_url"`
	ParentIDs        []string            `json:"parent_ids"`
	Status           string              `json:"status,omitempty"`
	ProjectID        int64               `json:"project_id,omitempty"`
	Trailers         map[string]string   `json:"trailers,omitempty"`
	ExtendedTrailers map[string][]string `json:"extended_trailers,omitempty"`
	LastPipeline     *LastPipelineOutput `json:"last_pipeline,omitempty"`
	Stats            *CommitStatsOutput  `json:"stats,omitempty"`
}

// ResourceURIParams names the canonical resource commit_get embeds by the SHA
// GitLab returned ([toolutil.ResourceURIParamsProvider]). The call's sha
// parameter takes a branch or a tag as well, and a commit embedded under
// commit/main is a snapshot filed under a URI that reads another commit once
// the branch moves. An output with no SHA names nothing, so the call's own
// parameter is used.
func (o DetailOutput) ResourceURIParams() map[string]any {
	if o.ID == "" {
		return nil
	}
	return map[string]any{"sha": o.ID}
}

// Get retrieves a single commit by SHA from a GitLab project.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (DetailOutput, error) {
	if err := ctx.Err(); err != nil {
		return DetailOutput{}, err
	}
	if input.ProjectID == "" {
		return DetailOutput{}, errors.New("commitGet: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	commit, _, err := client.GL().Commits.GetCommit(string(input.ProjectID), input.SHA, &gl.GetCommitOptions{Stats: input.Stats}, gl.WithContext(ctx))
	if err != nil {
		return DetailOutput{}, toolutil.WrapErrWithStatusHint("commitGet", err, http.StatusNotFound,
			"verify SHA exists in this project (use full or short SHA, branch name, or tag name)")
	}
	return detailToOutput(commit), nil
}

// detailToOutput converts a GitLab API [gl.Commit] to the detailed MCP
// output format, mirroring the full commit payload including trailers,
// last pipeline, and optional stats.
func detailToOutput(c *gl.Commit) DetailOutput {
	f := commitToFields(c)
	return DetailOutput{
		ID:               f.id,
		ShortID:          f.shortID,
		Title:            f.title,
		Message:          f.message,
		AuthorName:       f.authorName,
		AuthorEmail:      f.authorEmail,
		AuthoredDate:     f.authoredDate,
		CommitterName:    f.committerName,
		CommitterEmail:   f.committerEmail,
		CommittedDate:    f.committedDate,
		CreatedAt:        f.createdAt,
		WebURL:           f.webURL,
		ParentIDs:        f.parentIDs,
		Status:           f.status,
		ProjectID:        f.projectID,
		Trailers:         f.trailers,
		ExtendedTrailers: f.extendedTrailers,
		LastPipeline:     f.lastPipeline,
		Stats:            f.stats,
	}
}

// DiffInput defines parameters for retrieving diffs of a commit. It mirrors
// gl.GetCommitDiffOptions (C-IMPORTS); GitLab pages the diff by offset alone.
type DiffInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SHA       string               `json:"sha"        jsonschema:"Commit SHA hash to get diffs for,required"`
	Unidiff   bool                 `json:"unidiff,omitempty" jsonschema:"Return diffs in unified diff format"`
	toolutil.PaginationInput
}

// DiffOutput holds the list of file diffs for a commit.
type DiffOutput struct {
	toolutil.HintableOutput
	Diffs      []toolutil.DiffOutput     `json:"diffs"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// Diff retrieves the file diffs for a specific commit.
func Diff(ctx context.Context, client *gitlabclient.Client, input DiffInput) (DiffOutput, error) {
	if err := ctx.Err(); err != nil {
		return DiffOutput{}, err
	}
	if input.ProjectID == "" {
		return DiffOutput{}, errors.New("commitDiff: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	opts := &gl.GetCommitDiffOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Unidiff {
		opts.Unidiff = new(true)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	diffs, resp, err := client.GL().Commits.GetCommitDiff(string(input.ProjectID), input.SHA, opts, gl.WithContext(ctx))
	if err != nil {
		return DiffOutput{}, toolutil.WrapErrWithStatusHint("commitDiff", err, http.StatusNotFound,
			"verify SHA with repository.commit_get; large diffs may be truncated by GitLab. Use unidiff=true for git-compatible format")
	}
	extras, err := toolutil.CapturedDiffs(captured, len(diffs))
	if err != nil {
		return DiffOutput{}, toolutil.WrapErr("commitDiff", err)
	}

	out := make([]toolutil.DiffOutput, len(diffs))
	for i, d := range diffs {
		out[i] = toolutil.DiffToOutput(d, extras[i])
	}
	return DiffOutput{Diffs: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ---------------------------------------------------------------------------
// GetCommitRefs — branches/tags referencing a commit
// ---------------------------------------------------------------------------.

// RefsInput defines parameters for retrieving branches/tags referencing a
// commit. It mirrors gl.GetCommitRefsOptions (C-IMPORTS); GitLab pages the
// refs by offset alone.
type RefsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SHA       string               `json:"sha"        jsonschema:"Commit SHA to look up,required"`
	Type      string               `json:"type,omitempty" jsonschema:"Filter by ref type: branch, tag, or all (default: all)"`
	toolutil.PaginationInput
}

// RefOutput represents a branch or tag referencing a commit.
type RefOutput struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

// RefsOutput holds a paginated list of refs referencing a commit.
type RefsOutput struct {
	toolutil.HintableOutput
	Refs       []RefOutput               `json:"refs"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// GetRefs retrieves branches and tags a commit is pushed to.
func GetRefs(ctx context.Context, client *gitlabclient.Client, input RefsInput) (RefsOutput, error) {
	if err := ctx.Err(); err != nil {
		return RefsOutput{}, err
	}
	if input.ProjectID == "" {
		return RefsOutput{}, errors.New("getCommitRefs: project_id is required")
	}
	opts := &gl.GetCommitRefsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Type != "" {
		opts.Type = new(input.Type)
	}
	refs, resp, err := client.GL().Commits.GetCommitRefs(string(input.ProjectID), input.SHA, opts, gl.WithContext(ctx))
	if err != nil {
		return RefsOutput{}, toolutil.WrapErrWithStatusHint("getCommitRefs", err, http.StatusNotFound,
			"verify SHA with repository.commit_get. Refs lists branches/tags containing the commit")
	}
	out := make([]RefOutput, len(refs))
	for i, r := range refs {
		out[i] = RefOutput{Type: r.Type, Name: r.Name}
	}
	return RefsOutput{Refs: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ---------------------------------------------------------------------------
// GetCommitComments / PostCommitComment
// ---------------------------------------------------------------------------.

// CommentsInput defines parameters for listing comments on a commit. It mirrors
// gl.GetCommitCommentsOptions (C-IMPORTS); GitLab pages the comments by offset
// alone.
type CommentsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SHA       string               `json:"sha"        jsonschema:"Commit SHA,required"`
	toolutil.PaginationInput
}

// CommentOutput represents a single commit comment. It mirrors gl.CommitComment
// (C-IMPORTS), surfacing the author as a full user object.
//
// `commands_changes` and `quick_actions_status` are not fields of GitLab's
// CommitNote entity: they are set only on the answer to a comment whose body
// held only quick actions, which GitLab runs and answers with 202 and its
// NoteCommands entity rather than a comment
// ([toolutil.CapturedCommandsOnly]). That answer carries no comment, so
// `note` is left out of it rather than published empty; GitLab's CommitNote
// entity always carries the note of a comment it keeps.
type CommentOutput struct {
	toolutil.HintableOutput
	Note     string           `json:"note,omitempty"`
	Path     string           `json:"path,omitempty"`
	Line     int64            `json:"line,omitempty"`
	LineType string           `json:"line_type,omitempty"`
	Author   *BasicUserOutput `json:"author,omitempty"`
	// CreatedAt is when the comment was written.
	CreatedAt          string                             `json:"created_at,omitempty"`
	CommandsChanges    map[string]any                     `json:"commands_changes,omitempty"`
	QuickActionsStatus *toolutil.QuickActionsStatusOutput `json:"quick_actions_status,omitempty"`
}

// CommentsOutput holds a paginated list of commit comments.
type CommentsOutput struct {
	toolutil.HintableOutput
	Comments   []CommentOutput           `json:"comments"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// GetComments retrieves the comments on a commit.
func GetComments(ctx context.Context, client *gitlabclient.Client, input CommentsInput) (CommentsOutput, error) {
	if err := ctx.Err(); err != nil {
		return CommentsOutput{}, err
	}
	if input.ProjectID == "" {
		return CommentsOutput{}, errors.New("getCommitComments: project_id is required")
	}
	opts := &gl.GetCommitCommentsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	comments, resp, err := client.GL().Commits.GetCommitComments(string(input.ProjectID), input.SHA, opts, gl.WithContext(ctx))
	if err != nil {
		return CommentsOutput{}, toolutil.WrapErrWithStatusHint("getCommitComments", err, http.StatusNotFound,
			"verify SHA with repository.commit_get")
	}
	extras, err := toolutil.CapturedCommitComments(captured, len(comments))
	if err != nil {
		return CommentsOutput{}, toolutil.WrapErr("getCommitComments", err)
	}
	out := make([]CommentOutput, len(comments))
	for i, c := range comments {
		out[i] = commentToOutput(c, extras[i])
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return CommentsOutput{Comments: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// commentToOutput converts the GitLab API response to the tool output format,
// mirroring the full author user object, and takes what the capture read
// beside the decode.
func commentToOutput(c *gl.CommitComment, extra toolutil.CommitCommentExtra) CommentOutput {
	return CommentOutput{
		Note:      c.Note,
		Path:      c.Path,
		Line:      c.Line,
		LineType:  c.LineType,
		Author:    authorToOutput(c.Author),
		CreatedAt: toolutil.FormatTimePtr(extra.CreatedAt),
	}
}

// PostCommentInput defines parameters for posting a comment on a commit.
type PostCommentInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SHA       string               `json:"sha"        jsonschema:"Commit SHA,required"`
	Note      string               `json:"note"       jsonschema:"Comment text,required"`
	Path      string               `json:"path,omitempty"      jsonschema:"File path to comment on (for inline comments)"`
	Line      int64                `json:"line,omitempty"      jsonschema:"Line number to comment on"`
	LineType  string               `json:"line_type,omitempty" jsonschema:"Line type: new or old (default: new)"`
}

// PostComment creates a comment on a commit.
func PostComment(ctx context.Context, client *gitlabclient.Client, input PostCommentInput) (CommentOutput, error) {
	if err := ctx.Err(); err != nil {
		return CommentOutput{}, err
	}
	if input.ProjectID == "" {
		return CommentOutput{}, errors.New("postCommitComment: project_id is required")
	}
	opts := &gl.PostCommitCommentOptions{
		Note: new(input.Note),
	}
	if input.Path != "" {
		opts.Path = new(input.Path)
	}
	if input.Line > 0 {
		opts.Line = new(input.Line)
	}
	if input.LineType != "" {
		opts.LineType = new(input.LineType)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	c, resp, err := client.GL().Commits.PostCommitComment(string(input.ProjectID), input.SHA, opts, gl.WithContext(ctx))
	if err != nil {
		err = toolutil.CommandsOnlyDecodeError(resp, err)
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return CommentOutput{}, toolutil.WrapErrWithHint("postCommitComment", err,
				"when line is set, line_type must be 'new' or 'old' and path must point to a file changed in the commit")
		}
		return CommentOutput{}, toolutil.WrapErrWithStatusHint("postCommitComment", err, http.StatusNotFound,
			"verify SHA with repository.commit_get; commenting requires Reporter+ role")
	}
	changes, status, err := toolutil.CapturedCommandsOnly(resp, captured)
	if err != nil {
		return CommentOutput{}, toolutil.WrapErr("postCommitComment", err)
	}
	if status != nil {
		return CommentOutput{CommandsChanges: changes, QuickActionsStatus: status}, nil
	}
	extra, err := toolutil.CapturedCommitComment(captured)
	if err != nil {
		return CommentOutput{}, toolutil.WrapErr("postCommitComment", err)
	}
	out := commentToOutput(c, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ---------------------------------------------------------------------------
// GetCommitStatuses / SetCommitStatus
// ---------------------------------------------------------------------------.

// StatusesInput defines parameters for listing pipeline statuses of a commit.
// It mirrors gl.GetCommitStatusesOptions (C-IMPORTS); GitLab pages the
// statuses by offset alone.
type StatusesInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path,required"`
	SHA        string               `json:"sha"         jsonschema:"Full commit SHA, 40 hex characters or 64 in a SHA-256 repository. GitLab lists the statuses of the pipelines that ran on exactly this SHA, so a branch name or an abbreviated SHA lists none,required"`
	Ref        string               `json:"ref,omitempty"        jsonschema:"Branch or tag name filter"`
	Stage      string               `json:"stage,omitempty"      jsonschema:"Stage name filter"`
	Name       string               `json:"name,omitempty"       jsonschema:"Status name filter"`
	PipelineID int64                `json:"pipeline_id,omitempty" jsonschema:"Pipeline ID filter"`
	All        bool                 `json:"all,omitempty"        jsonschema:"Return all statuses including retries"`
	OrderBy    string               `json:"order_by,omitempty"   jsonschema:"Order by id (the default) or pipeline_id. With pipeline_id, GitLab 19.6 or later also orders the statuses of one pipeline by id in the sort direction. An older instance leaves their order unstable, so a page can repeat or skip one"`
	Sort       string               `json:"sort,omitempty"       jsonschema:"Sort order: 'asc' (the default) or 'desc'"`
	toolutil.PaginationInput
}

// StatusOutput represents a single commit pipeline status. It mirrors
// gl.CommitStatus (C-IMPORTS), surfacing the author as a full user object.
type StatusOutput struct {
	toolutil.HintableOutput
	ID           int64            `json:"id"`
	SHA          string           `json:"sha"`
	Ref          string           `json:"ref"`
	Status       string           `json:"status"`
	Name         string           `json:"name"`
	TargetURL    string           `json:"target_url,omitempty"`
	Description  string           `json:"description,omitempty"`
	Coverage     float64          `json:"coverage,omitempty"`
	PipelineID   int64            `json:"pipeline_id,omitempty"`
	AllowFailure bool             `json:"allow_failure,omitempty"`
	CreatedAt    string           `json:"created_at,omitempty"`
	StartedAt    string           `json:"started_at,omitempty"`
	FinishedAt   string           `json:"finished_at,omitempty"`
	Author       *BasicUserOutput `json:"author,omitempty"`
}

// StatusesOutput holds a paginated list of commit statuses.
type StatusesOutput struct {
	toolutil.HintableOutput
	Statuses   []StatusOutput            `json:"statuses"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// GetStatuses retrieves the pipeline statuses of a commit.
func GetStatuses(ctx context.Context, client *gitlabclient.Client, input StatusesInput) (StatusesOutput, error) {
	if err := ctx.Err(); err != nil {
		return StatusesOutput{}, err
	}
	if input.ProjectID == "" {
		return StatusesOutput{}, errors.New("getCommitStatuses: project_id is required")
	}
	opts := &gl.GetCommitStatusesOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.OrderBy != "" {
		opts.OrderBy = input.OrderBy
	}
	if input.Sort != "" {
		opts.Sort = input.Sort
	}
	if input.Ref != "" {
		opts.Ref = new(input.Ref)
	}
	if input.Stage != "" {
		opts.Stage = new(input.Stage)
	}
	if input.Name != "" {
		opts.Name = new(input.Name)
	}
	if input.PipelineID > 0 {
		opts.PipelineID = new(input.PipelineID)
	}
	if input.All {
		opts.All = new(true)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	statuses, resp, err := client.GL().Commits.GetCommitStatuses(string(input.ProjectID), input.SHA, opts, gl.WithContext(ctx))
	if err != nil {
		return StatusesOutput{}, toolutil.WrapErrWithStatusHint("getCommitStatuses", err, http.StatusNotFound,
			"verify SHA with repository.commit_get. Statuses are populated by CI jobs and external integrations")
	}
	out := make([]StatusOutput, len(statuses))
	for i, s := range statuses {
		out[i] = statusToOutput(s)
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return StatusesOutput{Statuses: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// statusToOutput converts the GitLab API response to the tool output format.
func statusToOutput(s *gl.CommitStatus) StatusOutput {
	out := StatusOutput{
		ID:           s.ID,
		SHA:          s.SHA,
		Ref:          s.Ref,
		Status:       s.Status,
		Name:         s.Name,
		TargetURL:    s.TargetURL,
		Description:  s.Description,
		Coverage:     s.Coverage,
		PipelineID:   s.PipelineID,
		AllowFailure: s.AllowFailure,
	}
	out.CreatedAt = toolutil.RFC3339Ptr(s.CreatedAt)
	out.StartedAt = toolutil.RFC3339Ptr(s.StartedAt)
	out.FinishedAt = toolutil.RFC3339Ptr(s.FinishedAt)
	out.Author = authorToOutput(s.Author)
	return out
}

// SetStatusInput defines parameters for setting a commit pipeline status.
type SetStatusInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"   jsonschema:"Project ID or URL-encoded path,required"`
	SHA         string               `json:"sha"          jsonschema:"Commit SHA,required"`
	State       string               `json:"state"        jsonschema:"Status state: pending, running, success, failed, canceled,required"`
	Ref         string               `json:"ref,omitempty"         jsonschema:"Branch or tag name"`
	Name        string               `json:"name,omitempty"        jsonschema:"Status name / context"`
	Context     string               `json:"context,omitempty"     jsonschema:"Status context label (overrides name)"`
	TargetURL   string               `json:"target_url,omitempty"  jsonschema:"URL to link from the status"`
	Description string               `json:"description,omitempty" jsonschema:"Short description of the status"`
	Coverage    *float64             `json:"coverage,omitempty"    jsonschema:"Code coverage percentage. 0 records that nothing is covered. Omit it when the status reports no coverage"`
	PipelineID  int64                `json:"pipeline_id,omitempty" jsonschema:"Pipeline ID to associate the status with"`
}

// SetStatus sets the pipeline status of a commit.
func SetStatus(ctx context.Context, client *gitlabclient.Client, input SetStatusInput) (StatusOutput, error) {
	if err := ctx.Err(); err != nil {
		return StatusOutput{}, err
	}
	if input.ProjectID == "" {
		return StatusOutput{}, errors.New("setCommitStatus: project_id is required")
	}
	opts := &gl.SetCommitStatusOptions{
		State:    gl.BuildStateValue(input.State),
		Coverage: input.Coverage,
	}
	if input.Ref != "" {
		opts.Ref = new(input.Ref)
	}
	if input.Name != "" {
		opts.Name = new(input.Name)
	}
	if input.Context != "" {
		opts.Context = new(input.Context)
	}
	if input.TargetURL != "" {
		opts.TargetURL = new(input.TargetURL)
	}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	if input.PipelineID > 0 {
		opts.PipelineID = new(input.PipelineID)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	s, _, err := client.GL().Commits.SetCommitStatus(string(input.ProjectID), input.SHA, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return StatusOutput{}, toolutil.WrapErrWithHint("setCommitStatus", err,
				"setting commit status requires Developer+ role and a CI/CD-enabled project")
		}
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return StatusOutput{}, toolutil.WrapErrWithHint("setCommitStatus", err,
				"state must be one of: pending, running, success, failed, canceled, skipped. Status names are case-sensitive")
		}
		return StatusOutput{}, toolutil.WrapErrWithStatusHint("setCommitStatus", err, http.StatusNotFound,
			"verify SHA with repository.commit_get")
	}
	out := statusToOutput(s)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ---------------------------------------------------------------------------
// ListMergeRequestsByCommit
// ---------------------------------------------------------------------------.

// MRsByCommitInput defines parameters for listing merge requests associated
// with a commit, and the page of them to list. client-go's
// ListMergeRequestsByCommit takes no options struct, so the page travels as a
// request option.
type MRsByCommitInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SHA       string               `json:"sha"        jsonschema:"Commit SHA,required"`
	State     string               `json:"state,omitempty" jsonschema:"Only the merge requests in this state: opened, closed, locked, or merged. Left out, GitLab lists those of every state. GitLab reads it from 18.1, and an older instance ignores it"`
	toolutil.PaginationInput
}

// BasicMROutput is one merge request a commit belongs to, as a compact row:
// which merge request it is and in which project, its state and branches,
// where the merge landed, who opened it, its labels, and its dates. GitLab
// answers the list with MergeRequestBasic, whose other keys (the description,
// the merge options, the reviewers and assignees, time tracking and the
// counters) are what merge_request.get returns.
type BasicMROutput struct {
	ID             int64                              `json:"id"`
	IID            int64                              `json:"iid"`
	ProjectID      int64                              `json:"project_id"`
	Title          string                             `json:"title"`
	State          string                             `json:"state"`
	Draft          bool                               `json:"draft,omitempty"`
	SourceBranch   string                             `json:"source_branch"`
	TargetBranch   string                             `json:"target_branch"`
	MergeCommitSHA string                             `json:"merge_commit_sha,omitempty"`
	Labels         []string                           `json:"labels,omitempty"`
	Author         *toolutil.MergeRequestAuthorOutput `json:"author,omitempty"`
	WebURL         string                             `json:"web_url"`
	CreatedAt      string                             `json:"created_at,omitempty"`
	UpdatedAt      string                             `json:"updated_at,omitempty"`
	MergedAt       string                             `json:"merged_at,omitempty"`
	ClosedAt       string                             `json:"closed_at,omitempty"`
}

// MRsByCommitOutput holds one page of the merge requests a commit belongs to
// and the pagination GitLab sent with it.
type MRsByCommitOutput struct {
	toolutil.HintableOutput
	MergeRequests []BasicMROutput           `json:"merge_requests"`
	Pagination    toolutil.PaginationOutput `json:"pagination"`
}

// ListMRsByCommit retrieves one page of the merge requests associated with a
// commit.
func ListMRsByCommit(ctx context.Context, client *gitlabclient.Client, input MRsByCommitInput) (MRsByCommitOutput, error) {
	if err := ctx.Err(); err != nil {
		return MRsByCommitOutput{}, err
	}
	if input.ProjectID == "" {
		return MRsByCommitOutput{}, errors.New("listMergeRequestsByCommit: project_id is required")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	mrs, resp, err := client.GL().Commits.ListMergeRequestsByCommit(string(input.ProjectID), input.SHA, gl.WithContext(ctx), toolutil.PaginationRequestOption(input.PaginationInput),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"state": input.State}))
	if err != nil {
		return MRsByCommitOutput{}, toolutil.WrapErrWithStatusHint("listMergeRequestsByCommit", err, http.StatusNotFound,
			"verify SHA with repository.commit_get. Returns MRs that include this commit")
	}
	out := make([]BasicMROutput, len(mrs))
	for i, mr := range mrs {
		out[i] = BasicMROutput{
			ID:             mr.ID,
			IID:            mr.IID,
			ProjectID:      mr.ProjectID,
			Title:          mr.Title,
			State:          mr.State,
			Draft:          mr.Draft,
			SourceBranch:   mr.SourceBranch,
			TargetBranch:   mr.TargetBranch,
			MergeCommitSHA: mr.MergeCommitSHA,
			Labels:         []string(mr.Labels),
			Author:         toolutil.NewMergeRequestAuthorOutput(mr.Author),
			WebURL:         mr.WebURL,
			CreatedAt:      toolutil.RFC3339Ptr(mr.CreatedAt),
			UpdatedAt:      toolutil.RFC3339Ptr(mr.UpdatedAt),
			MergedAt:       toolutil.RFC3339Ptr(mr.MergedAt),
			ClosedAt:       toolutil.RFC3339Ptr(mr.ClosedAt),
		}
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return MRsByCommitOutput{MergeRequests: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ---------------------------------------------------------------------------
// CherryPickCommit
// ---------------------------------------------------------------------------.

// CherryPickInput defines parameters for cherry-picking a commit.
type CherryPickInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SHA       string               `json:"sha"        jsonschema:"Commit SHA to cherry-pick,required"`
	Branch    string               `json:"branch"     jsonschema:"Target branch name,required"`
	DryRun    bool                 `json:"dry_run,omitempty"  jsonschema:"If true, does not create the commit but checks for conflicts"`
	Message   string               `json:"message,omitempty"  jsonschema:"Custom commit message (defaults to original)"`
}

// CherryPick cherry-picks a commit to a target branch.
func CherryPick(ctx context.Context, client *gitlabclient.Client, input CherryPickInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("cherryPickCommit: project_id is required")
	}
	opts := &gl.CherryPickCommitOptions{
		Branch: new(input.Branch),
	}
	if input.DryRun {
		opts.DryRun = new(true)
	}
	if input.Message != "" {
		opts.Message = new(input.Message)
	}
	commit, _, err := client.GL().Commits.CherryPickCommit(string(input.ProjectID), input.SHA, opts, gl.WithContext(ctx))
	if err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return Output{}, toolutil.WrapErrWithHint("cherryPickCommit", err, "the commit may produce an empty cherry-pick or the branch may not exist")
		case toolutil.IsHTTPStatus(err, http.StatusConflict):
			return Output{}, toolutil.WrapErrWithHint("cherryPickCommit", err, "cherry-pick has merge conflicts. Resolve manually or cherry-pick to a different branch")
		default:
			return Output{}, toolutil.WrapErrWithMessage("cherryPickCommit", err)
		}
	}
	return ToOutput(commit), nil
}

// ---------------------------------------------------------------------------
// RevertCommit
// ---------------------------------------------------------------------------.

// RevertInput defines parameters for reverting a commit.
type RevertInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SHA       string               `json:"sha"        jsonschema:"Commit SHA to revert,required"`
	Branch    string               `json:"branch"     jsonschema:"Target branch name,required"`
	DryRun    bool                 `json:"dry_run,omitempty"  jsonschema:"If true, does not create the commit but checks for conflicts"`
}

// Revert reverts a commit on a target branch.
func Revert(ctx context.Context, client *gitlabclient.Client, input RevertInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("revertCommit: project_id is required")
	}
	opts := &gl.RevertCommitOptions{
		Branch: new(input.Branch),
	}
	if input.DryRun {
		opts.DryRun = new(true)
	}
	commit, _, err := client.GL().Commits.RevertCommit(string(input.ProjectID), input.SHA, opts, gl.WithContext(ctx))
	if err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return Output{}, toolutil.WrapErrWithHint("revertCommit", err, "the branch may already have the change undone, or later changes on it may conflict with the revert")
		case toolutil.IsHTTPStatus(err, http.StatusConflict):
			return Output{}, toolutil.WrapErrWithHint("revertCommit", err, "revert has merge conflicts. Resolve manually or revert on a different branch")
		default:
			return Output{}, toolutil.WrapErrWithMessage("revertCommit", err)
		}
	}
	out := ToOutput(commit)
	out.revert = true
	return out, nil
}

// ---------------------------------------------------------------------------
// GetGPGSignature
// ---------------------------------------------------------------------------.

// GPGSignatureInput defines parameters for retrieving a commit's GPG signature.
type GPGSignatureInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SHA       string               `json:"sha"        jsonschema:"Commit SHA,required"`
}

// GPGSignatureOutput represents a commit's cryptographic signature. It mirrors
// the documented "Get the signature of a commit" response, which is a superset
// of gl.GPGSignature: the SDK struct only exposes the PGP (gpg_key_*) fields and
// verification_status, while the documented response also returns signature_type,
// commit_source, and the SSH (key) and X.509 (x509_certificate) sub-objects.
// Those documented-but-not-in-SDK fields are surfaced via a raw REST fetch
// (client.GL().NewRequest+Do, per doc/api/commits.md#get-the-signature-of-a-commit).
type GPGSignatureOutput struct {
	toolutil.HintableOutput
	SignatureType      string                 `json:"signature_type,omitempty"`
	VerificationStatus string                 `json:"verification_status"`
	CommitSource       string                 `json:"commit_source,omitempty"`
	KeyID              int64                  `json:"gpg_key_id"`
	KeyPrimaryKeyID    string                 `json:"gpg_key_primary_keyid"`
	KeyUserName        string                 `json:"gpg_key_user_name"`
	KeyUserEmail       string                 `json:"gpg_key_user_email"`
	KeySubkeyID        int64                  `json:"gpg_key_subkey_id,omitempty"`
	Key                *SSHSignatureKey       `json:"key,omitempty"`
	X509Certificate    *X509CertificateOutput `json:"x509_certificate,omitempty"`
}

// SSHSignatureKey mirrors the documented `key` object on an SSH-signed commit
// signature (doc/api/commits.md#get-the-signature-of-a-commit). The SDK
// gl.GPGSignature lacks this object, so it is decoded via the raw REST superset.
type SSHSignatureKey struct {
	ID        int64  `json:"id"`
	Title     string `json:"title,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
	Key       string `json:"key,omitempty"`
	UsageType string `json:"usage_type,omitempty"`
}

// X509CertificateOutput mirrors the documented `x509_certificate` object on an
// X.509-signed commit signature (doc/api/commits.md#get-the-signature-of-a-commit).
// The SDK gl.GPGSignature lacks this object, so it is decoded via the raw REST
// superset.
type X509CertificateOutput struct {
	ID                   int64             `json:"id"`
	Subject              string            `json:"subject,omitempty"`
	SubjectKeyIdentifier string            `json:"subject_key_identifier,omitempty"`
	Email                string            `json:"email,omitempty"`
	SerialNumber         json.Number       `json:"serial_number,omitempty"`
	CertificateStatus    string            `json:"certificate_status,omitempty"`
	X509Issuer           *X509IssuerOutput `json:"x509_issuer,omitempty"`
}

// X509IssuerOutput mirrors the documented nested `x509_issuer` object of an X.509
// certificate (doc/api/commits.md#get-the-signature-of-a-commit).
type X509IssuerOutput struct {
	ID                   int64  `json:"id"`
	Subject              string `json:"subject,omitempty"`
	SubjectKeyIdentifier string `json:"subject_key_identifier,omitempty"`
	CRLURL               string `json:"crl_url,omitempty"`
}

// gpgSignatureAPI is the raw-fetch superset decoded from the documented
// signature response. It is intentionally tolerant: GitLab versions that omit the
// newer signature_type/commit_source/key/x509_certificate fields decode them as
// zero values, which are then dropped by omitempty.
type gpgSignatureAPI struct {
	SignatureType      string                 `json:"signature_type"`
	VerificationStatus string                 `json:"verification_status"`
	CommitSource       string                 `json:"commit_source"`
	KeyID              int64                  `json:"gpg_key_id"`
	KeyPrimaryKeyID    string                 `json:"gpg_key_primary_keyid"`
	KeyUserName        string                 `json:"gpg_key_user_name"`
	KeyUserEmail       string                 `json:"gpg_key_user_email"`
	KeySubkeyID        int64                  `json:"gpg_key_subkey_id"`
	Key                *SSHSignatureKey       `json:"key"`
	X509Certificate    *X509CertificateOutput `json:"x509_certificate"`
}

// rawGetGPGSignature issues a raw REST GET against the commit signature path,
// decoding the full documented response (including the SDK-missing signature_type,
// commit_source, key, and x509_certificate fields) into a [gpgSignatureAPI]. The
// unmarshal is naturally tolerant of older instances that omit these fields.
func rawGetGPGSignature(ctx context.Context, client *gitlabclient.Client, projectID toolutil.StringOrInt, sha string) (*gpgSignatureAPI, *gl.Response, error) {
	path := fmt.Sprintf("projects/%s/repository/commits/%s/signature",
		gl.PathEscape(string(projectID)), gl.PathEscape(sha))
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, nil, err
	}
	var sig gpgSignatureAPI
	resp, err := client.GL().Do(req, &sig)
	return &sig, resp, err
}

// GetGPGSignature retrieves the cryptographic signature of a commit. It uses a
// raw REST fetch to surface the full documented signature superset (PGP, SSH, and
// X.509 variants); the SDK's gl.GPGSignature only exposes the PGP subset.
func GetGPGSignature(ctx context.Context, client *gitlabclient.Client, input GPGSignatureInput) (GPGSignatureOutput, error) {
	if err := ctx.Err(); err != nil {
		return GPGSignatureOutput{}, err
	}
	if input.ProjectID == "" {
		return GPGSignatureOutput{}, errors.New("getGPGSignature: project_id is required")
	}
	sig, _, err := rawGetGPGSignature(ctx, client, input.ProjectID, input.SHA)
	if err != nil {
		return GPGSignatureOutput{}, toolutil.WrapErrWithStatusHint("getGPGSignature", err, http.StatusNotFound,
			"verify SHA with repository.commit_get. 404 also returned for unsigned commits or unsupported signature types")
	}
	return GPGSignatureOutput{
		SignatureType:      sig.SignatureType,
		VerificationStatus: sig.VerificationStatus,
		CommitSource:       sig.CommitSource,
		KeyID:              sig.KeyID,
		KeyPrimaryKeyID:    sig.KeyPrimaryKeyID,
		KeyUserName:        sig.KeyUserName,
		KeyUserEmail:       sig.KeyUserEmail,
		KeySubkeyID:        sig.KeySubkeyID,
		Key:                sig.Key,
		X509Certificate:    sig.X509Certificate,
	}, nil
}

// pipelineInfoToOutput maps gl.PipelineInfo to *LastPipelineOutput, or nil when
// the commit has no associated pipeline.
func pipelineInfoToOutput(p *gl.PipelineInfo) *LastPipelineOutput {
	return toolutil.NewLastPipelineOutput(p)
}
