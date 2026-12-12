// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package prompts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/pipelines"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const fmtFilesChanged = "- **Files changed**: %s\n"

// The actions the review prompt tells a model to call, by canonical catalog
// ID. The ID is the one spelling every surface resolves: dynamic execute takes
// it as it is, and the meta and individual surfaces map it to their own tool.
// A tool name here was right for one surface of three, which is what the
// prompt said until issue 910, naming the meta tool gitlab_mr_review on every
// surface.
//
// No gate reads this package: cmd/audit_action_ids loads internal/tools and
// internal/toolutil, where the served prose it judges is written, and a
// prompt is assembled here. TestReviewMR_NamesActionsByCanonicalID holds
// these to the catalog instead, and
// TestMRDiffPrompts_MoreFilesThanOnePage_SayWhatTheyRead holds
// actionChangesGet, which every prompt reading a merge request's changed files
// names when the merge request changes more than the page it read.
const (
	actionDraftNoteCreate     = "mr_review.draft_note_create"
	actionDraftNotePublishAll = "mr_review.draft_note_publish_all"
	actionDiscussionCreate    = "mr_review.discussion_create"
	actionDiscussionReply     = "mr_review.discussion_reply"
	actionNoteCreate          = "mr_review.note_create"
	actionChangesGet          = "mr_review.changes_get"
)

// descriptionExcerptBytes is how much of a merge request description the two
// list prompts show before they cut it. It is a byte budget, applied on a rune
// boundary by [truncateRunes], because what it bounds is the size of the
// message rather than a count of characters anybody would notice.
const descriptionExcerptBytes = 200

// Reusable prompt argument names and descriptions.
const (
	argProjectID  = "project_id"
	argMRIID      = "merge_request_iid"
	descProjectID = "Project ID (numeric) or full path as written (e.g. 'group/project'), not URL-encoded"
	descMRIID     = "Merge request IID (project-scoped numeric ID, visible as !N in GitLab)"

	fmtTwoArgsRequired  = "%s and %s are required"
	fmtOneArgRequired   = "%s is required"
	fmtGetMRFailed      = "failed to get merge request: %w"
	fmtGetMRDiffsFailed = "failed to get MR diffs: %w"
	fmtListItem         = "- %s (%s)\n"

	tableCategoryHeader    = "| Category | Count |\n"
	tableCategorySeparator = "|----------|-------|\n"
	fmtTableCountRow       = "| %s | %d |\n"
)

// projectIDArg returns a required prompt argument for the GitLab project ID.
func projectIDArg() *mcp.PromptArgument {
	return &mcp.PromptArgument{Name: argProjectID, Title: toolutil.TitleFromName(argProjectID), Description: descProjectID, Required: true}
}

// mrIIDArg returns a required prompt argument for the merge request IID.
func mrIIDArg() *mcp.PromptArgument {
	return &mcp.PromptArgument{Name: argMRIID, Title: toolutil.TitleFromName(argMRIID), Description: descMRIID, Required: true}
}

// Register adds every MCP prompt template exposed by this package to the
// given server, grouped by domain:
//
//   - Project prompts: summarize_mr_changes, review_mr,
//     summarize_pipeline_status, suggest_mr_reviewers, generate_release_notes,
//     summarize_open_mrs, project_health_check, compare_branches,
//     daily_standup, mr_risk_assessment, team_member_workload, user_stats.
//   - Cross-project prompts: my_open_mrs, my_pending_reviews, my_issues,
//     my_activity_summary.
//   - Team prompts: user_activity_report, team_overview, group_mr_dashboard,
//     reviewer_workload.
//   - Project reports: branch_mr_summary, project_activity_report,
//     mr_discussion_health, unassigned_items, stale_items_report.
//   - Analytics: merge_velocity, release_readiness, release_cadence,
//     weekly_team_recap.
//   - Milestone/label: milestone_progress, label_distribution,
//     group_milestone_progress, project_contributors.
//   - Git workflow: audit_commit_hygiene, mr_description_quality.
//   - Project audit: audit_project_workflow, audit_project_full.
//
// All prompt handlers in this package share the helpers in prompt_helpers.go
// to keep GitLab API access, pagination, and Markdown assembly consistent.
//
// The optional [RegisterOptions] narrow the surface: a prompt whose data an
// excluded action served is not registered, so an operator's --exclude-tools
// reaches this request path as well as tools/call and resources/read. Passing
// none registers all 37, which is what a deployment that excludes nothing
// wants and what every existing caller gets unchanged.
func Register(server *mcp.Server, client *gitlabclient.Client, opts ...RegisterOptions) []string {
	// The names are taken at the innermost wrapper, which is the only point
	// every registration that survived the exclusions passes through and no
	// registration that did not. A list assembled anywhere else would be the
	// prompts this package knows about rather than the ones this server
	// serves, and the caller uses it to refuse a reference to a prompt the
	// server does not serve.
	registered := &recordingRegistrar{inner: server}
	registerAll(attributed(registrarFor(registered, opts), client), client)
	return registered.names
}

// registerAll performs every prompt registration against the given registrar.
//
// Split from [Register] so the filtering wrapper is applied once, and so a
// test can collect what would be registered without standing up a server.
//
// # Why every handler resolves its client from the request context
//
// One MCP server is shared by every credential whose configuration hashes to
// the same shape, so these registrations run once per shape rather than once
// per caller, and the client they capture is the credential-less unbound one
// that refuses every request. Each handler therefore passes the caller's own
// client through [gitlabclient.Client.For], which the HTTP layer installs on
// the request context after resolving that request's pool entry. Resolving at
// call time is what makes a prompt reach the caller's instance, and capturing
// at registration time is what would make it reach nobody's: the unbound
// fallback fails closed instead of borrowing whichever credential happened to
// build the shape. On stdio, and in every test that registers a real client,
// nothing is ever bound and For returns the captured client unchanged, so the
// call is invisible there.
func registerAll(server promptAdder, client *gitlabclient.Client) {
	registerSummarizeMRChangesPrompt(server, client)
	registerReviewMRPrompt(server, client)
	registerSummarizePipelineStatusPrompt(server, client)
	registerSuggestMRReviewersPrompt(server, client)
	registerGenerateReleaseNotesPrompt(server, client)
	registerSummarizeOpenMRsPrompt(server, client)
	registerProjectHealthCheckPrompt(server, client)
	registerCompareBranchesPrompt(server, client)
	registerDailyStandupPrompt(server, client)
	registerMRRiskAssessmentPrompt(server, client)
	registerTeamMemberWorkloadPrompt(server, client)
	registerUserStatsPrompt(server, client)

	// Cross-project prompts (personal dashboards)
	registerCrossProjectPrompts(server, client)

	// Team management prompts (group-level)
	registerTeamPrompts(server, client)

	// Project report prompts (project-level analysis)
	registerProjectReportPrompts(server, client)

	// Analytics prompts (velocity, releases, recaps)
	registerAnalyticsPrompts(server, client)

	// Milestone, label, and contributor prompts
	registerMilestoneLabelPrompts(server, client)

	// Git workflow prompts (commit and MR authoring quality)
	registerGitWorkflowPrompts(server, client)

	// Project audit prompts (workflow and comprehensive governance)
	registerAuditPrompts(server, client)
}

// registerSummarizeMRChangesPrompt registers the summarize_mr_changes prompt.
func registerSummarizeMRChangesPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "summarize_mr_changes",
		Title:       toolutil.TitleFromName("summarize_mr_changes"),
		Description: "Summarize the changed files and key modifications in a merge request, reading up to 100 changed files. Lists each file with its change type (new/modified/deleted/renamed). Use this to quickly understand the scope of a merge request.",
		Icons:       toolutil.IconMR,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
			mrIIDArg(),
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleSummarizeMRChanges(ctx, client.For(ctx), req)
	})
}

// handleSummarizeMRChanges lists changed files with their change types for a MR.
func handleSummarizeMRChanges(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	args := req.Params.Arguments
	projectID := args[argProjectID]
	mrIID := args[argMRIID]
	if projectID == "" || mrIID == "" {
		return nil, toolutil.InvalidParams(fmt.Errorf(fmtTwoArgsRequired, argProjectID, argMRIID))
	}

	iid, err := parseIID(mrIID)
	if err != nil {
		return nil, err
	}
	files, err := readChangedFiles(ctx, client, projectID, iid)
	if err != nil {
		return nil, err
	}

	var summary []string
	for _, c := range files.diffs {
		line := fmt.Sprintf("- %s -> %s (%s)", mdInline(c.OldPath), mdInline(c.NewPath), changeType(c))
		summary = append(summary, line)
	}
	var b strings.Builder
	if files.partial() {
		fmt.Fprintf(&b, "Changed files (%s):\n", files.count())
	} else {
		b.WriteString("Changed files:\n")
	}
	b.WriteString(strings.Join(summary, "\n"))
	if files.partial() {
		b.WriteString("\n")
		files.writeUnread(&b)
	}

	return promptResult(b.String()), nil
}

// registerReviewMRPrompt registers the review_mr prompt.
func registerReviewMRPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "review_mr",
		Title:       toolutil.TitleFromName("review_mr"),
		Description: "Generate a structured code review for a merge request, reading up to 100 changed files. Files are categorized by risk (high-risk, business logic, tests, documentation) with per-file metrics, branch context, and a review plan. The diff of each file read is included without truncation, except for files GitLab marks generated, which are listed with their line counts, or as having none when GitLab sent no patch for them.",
		Icons:       toolutil.IconMR,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
			mrIIDArg(),
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleReviewMR(ctx, client.For(ctx), req)
	})
}

// fetchMRWithDiffs validates the project_id/mr_iid prompt arguments and
// fetches the merge request plus the first page of its changed files, the
// shared prologue of the MR-centric prompt handlers.
func fetchMRWithDiffs(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (string, *gl.MergeRequest, changedFiles, error) {
	projectID := req.Params.Arguments[argProjectID]
	mrIID := req.Params.Arguments[argMRIID]
	if projectID == "" || mrIID == "" {
		return "", nil, changedFiles{}, toolutil.InvalidParams(fmt.Errorf(fmtTwoArgsRequired, argProjectID, argMRIID))
	}

	iid, err := parseIID(mrIID)
	if err != nil {
		return "", nil, changedFiles{}, err
	}
	mr, _, err := client.GL().MergeRequests.GetMergeRequest(projectID, iid, &gl.GetMergeRequestsOptions{}, gl.WithContext(ctx))
	if err != nil {
		return "", nil, changedFiles{}, fmt.Errorf(fmtGetMRFailed, err)
	}

	files, err := readChangedFiles(ctx, client, projectID, iid)
	if err != nil {
		return "", nil, changedFiles{}, fmt.Errorf(fmtGetMRDiffsFailed, err)
	}
	return projectID, mr, files, nil
}

// diffPage asks for one page of a merge request's changed files at the size
// every prompt list reads. Without it GitLab answered its default of 20, so a
// review of a merge request touching more files left the rest out while its
// description promised every diff (issue 1169).
func diffPage() *gl.ListMergeRequestDiffsOptions {
	return &gl.ListMergeRequestDiffsOptions{PerPage: maxListItems}
}

// changedFiles is the one page of a merge request's changed files a prompt
// reads, with what GitLab's answer said about the files past it.
//
// A prompt reads one page of each list, and its description says so, but the
// message it renders is what a model reasons from. Each of the five prompts
// that read this list used to count the page as the whole diff, so a review
// or a risk assessment of a merge request changing 250 files read "Files
// changed: 100" and the line totals of those 100, with nothing saying that
// the other 150 were never read. mr_review.changes_get published no next page
// either, until pull request 1517 made its Files line read "N of total" or "N
// shown, more available"; [changedFiles.count] says the same, and
// [changedFiles.writeUnread] says where the rest is read.
type changedFiles struct {
	diffs []*gl.MergeRequestDiff
	// page is what the answer's headers said: TotalItems is 0 when GitLab
	// sent no X-Total, and HasMore reports a page after the one read.
	page toolutil.PaginationOutput
}

// readChangedFiles reads the first page of a merge request's changed files.
func readChangedFiles(ctx context.Context, client *gitlabclient.Client, projectID string, iid int64) (changedFiles, error) {
	diffs, resp, err := client.GL().MergeRequests.ListMergeRequestDiffs(projectID, iid, diffPage(), gl.WithContext(ctx))
	if err != nil {
		return changedFiles{}, err
	}
	return changedFiles{diffs: diffs, page: toolutil.PaginationFromResponse(resp)}, nil
}

// partial reports a merge request that changes files past the page read.
func (f changedFiles) partial() bool {
	return f.page.HasMore || f.page.TotalItems > int64(len(f.diffs))
}

// count is the number of changed files read, said as mr_review.changes_get
// says it: "N" for the whole diff, "N of total" when GitLab counted more, and
// "N shown, more available" when it only announced a next page.
//
// It is a chain of early returns rather than a tagless switch for the reason
// [writeMermaidRune] gives.
func (f changedFiles) count() string {
	if f.page.TotalItems > int64(len(f.diffs)) {
		return fmt.Sprintf("%d of %d", len(f.diffs), f.page.TotalItems)
	}
	if f.page.HasMore {
		return fmt.Sprintf("%d shown, more available", len(f.diffs))
	}
	return strconv.Itoa(len(f.diffs))
}

// writeUnread tells the model, when the merge request changes files past the
// page read, that every count and list of the message covers that page alone,
// and how to read the rest. The page size has to be named: page 2 at GitLab's
// default of 20 files would start at the 21st file, which this prompt read.
func (f changedFiles) writeUnread(b *strings.Builder) {
	if !f.partial() {
		return
	}
	fmt.Fprintf(b, "\nOnly the first page of changed files was read (%d files), so every count and list here covers those files alone. "+
		"`%s` reads the rest from page 2 with per_page %d.\n", len(f.diffs), actionChangesGet, maxListItems)
}

// warnFetch records a listing that failed and is about to be rendered as
// empty. A report prompt renders what it could fetch rather than failing
// whole on one refused call, so a listing GitLab refused, rate-limited or
// never answered shows up in the report as a zero. The log line is where the
// operator learns that the zero means unknown. A nil err is the common case
// and records nothing, so every listing can hand its error here unguarded.
func warnFetch(ctx context.Context, what string, err error) {
	if err != nil {
		slog.WarnContext(ctx, "failed to fetch "+what+"; the report renders them as none", "error", err)
	}
}

// fetchContributionEvents returns the user's contribution events from since's
// UTC day onward, using the current-user endpoint when possible. since is a
// UTC midnight ([sinceDate]), so the day boundary GitLab filters on is the
// period's own. Failures are logged and yield an empty slice so the prompt can
// still render.
func fetchContributionEvents(ctx context.Context, client *gitlabclient.Client, userID int64, isCurrentUser bool, since time.Time) []*gl.ContributionEvent {
	eventOpts := &gl.ListContributionEventsOptions{
		After:   eventsAfter(since),
		PerPage: maxListItems,
	}
	var events []*gl.ContributionEvent
	var err error
	if isCurrentUser {
		events, _, err = client.GL().Events.ListCurrentUserContributionEvents(eventOpts, gl.WithContext(ctx))
	} else {
		events, _, err = client.GL().Users.ListUserContributionEvents(userID, eventOpts, gl.WithContext(ctx))
	}
	if err != nil {
		slog.WarnContext(ctx, "failed to fetch contribution events", "error", err)
	}
	return events
}

// handleReviewMR generates a structured code review of up to 100 changed files,
// categorized by risk level, with the diff of each file read included without
// truncation. A file GitLab marks generated is listed apart with its line
// counts and no diff (issue 1713): a lock file a dependency bump rewrites can
// hold thousands of lines that say nothing about the change, and a prompt has
// no structured content beside its text, so what it leaves out no client sees.
func handleReviewMR(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	_, mr, files, err := fetchMRWithDiffs(ctx, client, req)
	if err != nil {
		return nil, err
	}

	// Categorize files by risk/type, the generated ones apart.
	reviewed, generated := splitGenerated(files.diffs)
	highRisk, logic, tests, docs := categorizeDiffs(reviewed)
	m := computeDiffMetrics(files.diffs)

	var b strings.Builder
	fmt.Fprintf(&b, "# Code Review: %s (MR !%d)\n\n", mdHeading(mr.Title), mr.IID)
	fmt.Fprintf(&b, "**Branch**: %s -> %s\n", mdInline(mr.SourceBranch), mdInline(mr.TargetBranch))
	if mr.Description != "" {
		b.WriteString("\n**Description** (author's own words):\n\n")
		writeQuotedBlock(&b, mr.Description)
	}

	// Overall metrics
	fmt.Fprintf(&b, "\n## Metrics\n")
	fmt.Fprintf(&b, fmtFilesChanged, files.count())
	fmt.Fprintf(&b, "- **Lines added**: %d\n", m.additions)
	fmt.Fprintf(&b, "- **Lines removed**: %d\n", m.deletions)
	fmt.Fprintf(&b, "- **Has conflicts**: %s\n", toolutil.BoolEmoji(mr.HasConflicts))
	files.writeUnread(&b)

	// Review plan
	fmt.Fprintf(&b, "\n## Review Plan\n")
	fmt.Fprintf(&b, "1. **High-risk files** (%d): security, config, migrations, CI\n", len(highRisk))
	fmt.Fprintf(&b, "2. **Business logic** (%d): core application code\n", len(logic))
	fmt.Fprintf(&b, "3. **Tests** (%d): test files and specs\n", len(tests))
	fmt.Fprintf(&b, "4. **Documentation** (%d): docs, README, comments\n", len(docs))
	if len(generated) > 0 {
		fmt.Fprintf(&b, "5. **Generated files** (%d): marked generated by GitLab, listed without their diffs\n", len(generated))
	}
	b.WriteString("\nReview each group in order, then provide a global assessment.\n")

	// Write each group with full diffs
	writeDiffGroup(&b, "High-Risk Files", highRisk)
	writeDiffGroup(&b, "Business Logic", logic)
	writeDiffGroup(&b, "Tests", tests)
	writeDiffGroup(&b, "Documentation", docs)
	writeGeneratedGroup(&b, generated)

	b.WriteString("\n## Review Checklist\n")
	b.WriteString("1. Correctness and logic errors\n")
	b.WriteString("2. Security vulnerabilities\n")
	b.WriteString("3. Performance concerns\n")
	b.WriteString("4. Code style and best practices\n")
	b.WriteString("5. Missing tests or edge cases\n")

	b.WriteString("\n## How to Submit Review Comments\n")
	b.WriteString("Use the batch review workflow to avoid sending one notification per comment:\n")
	b.WriteString("1. For each finding, call `" + actionDraftNoteCreate + "` and include the `position` object for inline comments on specific diff lines.\n")
	b.WriteString("   Position fields: base_sha, start_sha, head_sha, old_path and new_path, and the line by its kind:\n")
	b.WriteString("   - Modified/added line -> set `new_line` only (line number in the new file).\n")
	b.WriteString("   - Removed line -> set `old_line` only (line number in the old file).\n")
	b.WriteString("   - Unchanged context line -> set both `old_line` and `new_line`.\n")
	writeDiffRefs(&b, mr.DiffRefs)
	b.WriteString("2. For general comments not tied to a specific line, call `" + actionDraftNoteCreate + "` without the position field.\n")
	b.WriteString("3. To reply to existing open discussions, call `" + actionDraftNoteCreate + "` with `in_reply_to_discussion_id` set to the discussion ID. You can also set `resolve_discussion: true` to resolve it when published.\n")
	b.WriteString("4. After ALL comments and replies are created as draft notes, call `" + actionDraftNotePublishAll + "` ONCE to publish them all at once (single notification to the MR author).\n")
	b.WriteString("5. Do NOT use `" + actionDiscussionCreate + "`, `" + actionDiscussionReply + "`, or `" + actionNoteCreate + "` for review comments. Those publish immediately and generate one notification each.\n")

	return promptResult(b.String()), nil
}

// writeDiffRefs writes the three SHAs a draft note's position needs, and says
// so instead when the merge request does not carry them.
//
// GitLab omits diff_refs on a merge request whose diff it cannot resolve — a
// closed MR whose source branch is gone, one still being prepared — and the
// line used to be written from that absence: three empty code spans reading
// "use base_sha=“", which is an instruction to send a position GitLab refuses.
// Saying the refs are not there is the one thing that lets a model do the other
// half of this prompt's advice, which is to draft the note without a position.
func writeDiffRefs(b *strings.Builder, refs gl.MergeRequestDiffRefs) {
	if refs.BaseSha == "" || refs.StartSha == "" || refs.HeadSha == "" {
		b.WriteString("   This MR carries no diff refs, so an inline position cannot be built from it: " +
			"read base_sha, start_sha and head_sha from the merge request before drafting a positioned note, " +
			"or leave the position out.\n")
		return
	}
	fmt.Fprintf(b, "   Use base_sha=`%s`, start_sha=`%s`, head_sha=`%s` from this MR.\n", refs.BaseSha, refs.StartSha, refs.HeadSha)
}

// registerSummarizePipelineStatusPrompt registers the summarize_pipeline_status prompt.
func registerSummarizePipelineStatusPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "summarize_pipeline_status",
		Title:       toolutil.TitleFromName("summarize_pipeline_status"),
		Description: "Summarize the latest CI/CD pipeline of a project's default branch, or the newest pipeline on the branch when the commit at its head has none, saying so. Groups up to 100 of its jobs by outcome (failed/passed/other) and includes failure reasons for debugging.",
		Icons:       toolutil.IconPipeline,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleSummarizePipelineStatus(ctx, client.For(ctx), req)
	})
}

// handleSummarizePipelineStatus fetches the latest pipeline and its jobs to
// produce a pipeline status summary.
//
// The latest pipeline is asked for with no ref, and GitLab answers that with
// the latest pipeline of the default branch, which is what the description
// names: the project's most recent pipeline is another one whenever a branch
// other than the default ran last. It is read through pipeline.latest's own
// resolution, see [latestPipeline].
func handleSummarizePipelineStatus(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	projectID := req.Params.Arguments[argProjectID]
	if projectID == "" {
		return nil, toolutil.InvalidParams(fmt.Errorf(fmtOneArgRequired, argProjectID))
	}

	pipeline, err := latestPipeline(ctx, client, projectID)
	if err != nil {
		return nil, fmt.Errorf("failed to get latest pipeline: %w", err)
	}

	jobs, _, err := client.GL().Jobs.ListPipelineJobs(projectID, pipeline.ID, &gl.ListJobsOptions{PerPage: maxListItems}, gl.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to list pipeline jobs: %w", err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Pipeline #%d Status: %s\n\n", pipeline.ID, mdHeading(strings.ToUpper(pipeline.Status)))
	fmt.Fprintf(&b, "**Ref**: %s | **SHA**: %s\n", mdInline(pipeline.Ref), mdInline(shortSHA(pipeline.SHA)))
	writeLatestPipelineLines(&b, pipeline, "")

	var failed, passed, other []string
	for _, j := range jobs {
		line := fmt.Sprintf("- **%s** (%s): %s", mdInline(j.Name), mdInline(j.Stage), mdInline(j.Status))
		if j.FailureReason != "" {
			line += ", reason: " + mdInline(j.FailureReason)
		}
		switch j.Status {
		case "failed":
			failed = append(failed, line)
		case "success":
			passed = append(passed, line)
		default:
			other = append(other, line)
		}
	}

	if len(failed) > 0 {
		fmt.Fprintf(&b, "## Failed Jobs (%d)\n%s\n\n", len(failed), strings.Join(failed, "\n"))
	}
	if len(passed) > 0 {
		fmt.Fprintf(&b, "## Passed Jobs (%d)\n%s\n\n", len(passed), strings.Join(passed, "\n"))
	}
	if len(other) > 0 {
		fmt.Fprintf(&b, "## Other Jobs (%d)\n%s\n\n", len(other), strings.Join(other, "\n"))
	}
	switch pipeline.Status {
	case "success", "failed", "canceled", "skipped", "manual", "scheduled":
		// Settled: nothing this watch could usefully wait on. "manual" and
		// "scheduled" sit here for the same reason the subscription cadence
		// treats them as settled — both wait on something outside CI.
	default:
		// Still moving. Pointing at the subscription beats teaching the
		// model to re-invoke this prompt on a timer, which is the pattern
		// resource subscriptions exist to replace. The URI is expanded the
		// way the template is, because a project given as a path carries a
		// slash, and written into the URI raw it names no resource at all.
		// The expansion fails only for a blank project, which GitLab has
		// just answered for above.
		uri, _ := toolutil.ExpandResourceURI("gitlab://project/{project_id}/pipelines/latest",
			map[string]any{argProjectID: projectID})
		fmt.Fprintf(&b, "This pipeline is still in progress. If your client supports MCP resource "+
			"subscriptions, subscribe to %s to be notified when it "+
			"changes instead of re-invoking this prompt.\n", uri)
	}

	return promptResult(b.String()), nil
}

// registerSuggestMRReviewersPrompt registers the suggest_mr_reviewers prompt.
func registerSuggestMRReviewersPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "suggest_mr_reviewers",
		Title:       toolutil.TitleFromName("suggest_mr_reviewers"),
		Description: "Suggest suitable merge request reviewers based on up to 100 changed files and the active ones among up to 100 project members, inherited members included. Excludes the MR author and asks the model to consider ownership, approval-rule fit, and workload balance.",
		Icons:       toolutil.IconMR,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
			mrIIDArg(),
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleSuggestMRReviewers(ctx, client.For(ctx), req)
	})
}

// handleSuggestMRReviewers identifies potential reviewers based on blame data
// for files changed in a merge request.
func handleSuggestMRReviewers(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	projectID, mr, files, err := fetchMRWithDiffs(ctx, client, req)
	if err != nil {
		return nil, err
	}

	members, _, err := client.GL().ProjectMembers.ListAllProjectMembers(projectID, &gl.ListProjectMembersOptions{PerPage: maxListItems}, gl.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to list project members: %w", err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Reviewer Suggestions for MR !%d: %s\n\n", mr.IID, mdHeading(mr.Title))

	fmt.Fprintf(&b, "## Changed Files (%s)\n", files.count())
	for _, d := range files.diffs {
		fmt.Fprintf(&b, fmtListItem, mdInline(d.NewPath), changeType(d))
	}
	files.writeUnread(&b)

	authorName := ""
	if mr.Author != nil {
		authorName = mr.Author.Username
	}

	fmt.Fprintf(&b, "\n## Project Members (excluding author: %s)\n", mdHeading(authorName))
	for _, m := range members {
		if m.Username == authorName || m.State != "active" {
			continue
		}
		fmt.Fprintf(&b, "- **%s** (%s), access level: %d\n", mdInline(m.Name), mdInline(m.Username), m.AccessLevel)
	}

	b.WriteString("\nBased on the changed files and project members, suggest the most suitable reviewers and explain why.")

	return promptResult(b.String()), nil
}

// registerGenerateReleaseNotesPrompt registers the generate_release_notes prompt.
func registerGenerateReleaseNotesPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "generate_release_notes",
		Title:       toolutil.TitleFromName("generate_release_notes"),
		Description: "Generate release notes from the commits, file changes, and merge requests between two Git refs (tags, branches, or SHAs). Produces a structured document with the commits, up to 100 MRs merged around the commits' dates with their labels, contributors, and statistics for organizing into user-friendly release notes.",
		Icons:       toolutil.IconRelease,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
			{Name: "from", Title: toolutil.TitleFromName("from"), Description: "Starting ref: tag name (e.g. 'v1.0.0'), branch name, or commit SHA", Required: true},
			{Name: "to", Title: toolutil.TitleFromName("to"), Description: "Ending ref: tag name, branch name, or commit SHA (defaults to HEAD if omitted)", Required: false},
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleGenerateReleaseNotes(ctx, client.For(ctx), req)
	})
}

// handleGenerateReleaseNotes compares two refs and generates release note
// content from commits, merged MRs, and changed files between them.
func handleGenerateReleaseNotes(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	projectID := req.Params.Arguments[argProjectID]
	from := req.Params.Arguments["from"]
	if projectID == "" || from == "" {
		return nil, toolutil.InvalidParams(fmt.Errorf("%s and from are required", argProjectID))
	}
	to := req.Params.Arguments["to"]
	if to == "" {
		to = "HEAD"
	}

	comparison, _, err := client.GL().Repositories.Compare(projectID, &gl.CompareOptions{
		From: new(from),
		To:   new(to),
	}, gl.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to compare refs: %w", err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Release Notes: %s -> %s\n\n", mdHeading(from), mdHeading(to))

	// Fetch merged MRs in the commit date range.
	mergedMRs := fetchMergedMRsForRange(ctx, client, projectID, comparison.Commits)
	writeReleaseNotesMRs(&b, mergedMRs)

	fmt.Fprintf(&b, "## Commits (%d)\n\n", len(comparison.Commits))
	for _, c := range comparison.Commits {
		title, _, _ := strings.Cut(c.Title, "\n")
		fmt.Fprintf(&b, "- %s: %s (%s)\n", mdInline(shortSHA(c.ID)), mdInline(title), mdInline(c.AuthorName))
	}

	fmt.Fprintf(&b, "\n## Files Changed (%d)\n\n", len(comparison.Diffs))
	for _, d := range comparison.Diffs {
		fmt.Fprintf(&b, "- %s\n", mdInline(d.NewPath))
	}

	writeReleaseNotesStats(&b, comparison)

	b.WriteString("\n---\n\n")
	b.WriteString("Please organize the information above into a polished release notes document. ")
	b.WriteString("Use the merge request titles, labels, and descriptions as the primary source for categorization. ")
	b.WriteString("Group items into sections such as: **Features**, **Bug Fixes**, **Improvements**, **Breaking Changes**, **Documentation**, and **Other**. ")
	b.WriteString("Use labels (e.g. 'bug', 'feature', 'enhancement', 'breaking') to assign categories when available. ")
	b.WriteString("For each entry, include the MR reference (!IID) or commit SHA, a concise description, and the author. ")
	b.WriteString("Omit merge commits and internal-only changes that are not relevant to end users.")

	return promptResult(b.String()), nil
}

// fetchMergedMRsForRange fetches MRs merged within the time range of the given commits.
func fetchMergedMRsForRange(ctx context.Context, client *gitlabclient.Client, projectID string, commits []*gl.Commit) []*gl.BasicMergeRequest {
	if len(commits) == 0 {
		return nil
	}

	// Determine the date range from commits.
	var earliest, latest time.Time
	for _, c := range commits {
		if c.CommittedDate == nil {
			continue
		}
		if earliest.IsZero() || c.CommittedDate.Before(earliest) {
			earliest = *c.CommittedDate
		}
		if latest.IsZero() || c.CommittedDate.After(latest) {
			latest = *c.CommittedDate
		}
	}
	if earliest.IsZero() {
		return nil
	}

	// Add buffer to ensure we capture MRs merged near the boundaries.
	earliest = earliest.Add(-24 * time.Hour)

	mrs, _, err := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:        new("merged"),
		UpdatedAfter: new(earliest),
		OrderBy:      new("updated_at"),
		Sort:         new("desc"),
		PerPage:      maxListItems,
	}, gl.WithContext(ctx))
	if err != nil {
		slog.WarnContext(ctx, "failed to fetch merged MRs for release notes", "error", err)
		return nil
	}

	// Filter to only MRs actually merged within the range.
	var filtered []*gl.BasicMergeRequest
	for _, mr := range mrs {
		if mr.MergedAt != nil && !mr.MergedAt.After(latest.Add(24*time.Hour)) {
			filtered = append(filtered, mr)
		}
	}

	return filtered
}

// writeReleaseNotesMRs writes the merged MRs section for release notes.
func writeReleaseNotesMRs(b *strings.Builder, mrs []*gl.BasicMergeRequest) {
	if len(mrs) == 0 {
		return
	}

	fmt.Fprintf(b, "## Merge Requests (%d)\n\n", len(mrs))
	for _, mr := range mrs {
		author := "unknown"
		if mr.Author != nil {
			author = mr.Author.Username
		}
		labels := ""
		if len(mr.Labels) > 0 {
			// The brackets are the server's own and only the names inside them
			// are GitLab's, so the names are escaped and the brackets are not:
			// the cell escaper entity-encodes an opening bracket, and passing
			// the composed text through it turned the server's punctuation into
			// "&#91;".
			labels = " [" + mdInline(strings.Join(mr.Labels, ", ")) + "]"
		}
		fmt.Fprintf(b, "- !%d: %s (@%s)%s\n", mr.IID, mdInline(mr.Title), mdInline(author), labels)
		if mr.Description != "" {
			desc, _, _ := strings.Cut(mr.Description, "\n")
			if len(desc) > descriptionExcerptBytes {
				desc = truncateRunes(desc, descriptionExcerptBytes) + "..."
			}
			fmt.Fprintf(b, "  > %s\n", mdInline(desc))
		}
	}
	b.WriteString("\n")
}

// writeReleaseNotesStats writes summary statistics for release notes.
func writeReleaseNotesStats(b *strings.Builder, comparison *gl.Compare) {
	contributors := make(map[string]struct{})
	for _, c := range comparison.Commits {
		if c.AuthorEmail != "" {
			contributors[c.AuthorEmail] = struct{}{}
		}
	}

	b.WriteString("\n## Statistics\n\n")
	fmt.Fprintf(b, "- **Commits**: %d\n", len(comparison.Commits))
	fmt.Fprintf(b, fmtFilesChanged, strconv.Itoa(len(comparison.Diffs)))
	fmt.Fprintf(b, "- **Contributors**: %d\n", len(contributors))
}

// registerSummarizeOpenMRsPrompt registers the summarize_open_mrs prompt.
func registerSummarizeOpenMRsPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "summarize_open_mrs",
		Title:       toolutil.TitleFromName("summarize_open_mrs"),
		Description: "Summarize up to 100 open merge requests in a project, the most recently created first, including title, author, branches, age in days, and merge status. Highlights stale MRs (>7 days) and blockers. For one target branch, use branch_mr_summary.",
		Icons:       toolutil.IconMR,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleSummarizeOpenMRs(ctx, client.For(ctx), req)
	})
}

// handleSummarizeOpenMRs lists one page of a project's open merge requests
// with author, age, and merge status details.
func handleSummarizeOpenMRs(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	projectID := req.Params.Arguments[argProjectID]
	if projectID == "" {
		return nil, toolutil.InvalidParams(fmt.Errorf(fmtOneArgRequired, argProjectID))
	}

	mrs, _, err := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:   new("opened"),
		PerPage: maxListItems,
	}, gl.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to list open MRs: %w", err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Open Merge Requests (%d)\n\n", len(mrs))

	for _, mr := range mrs {
		author := "unknown"
		if mr.Author != nil {
			author = mr.Author.Username
		}
		age := time.Since(*mr.CreatedAt).Hours() / 24
		fmt.Fprintf(&b, "## !%d: %s\n", mr.IID, mdHeading(mr.Title))
		fmt.Fprintf(&b, "- **Author**: %s | **Branch**: %s -> %s\n", mdInline(author), mdInline(mr.SourceBranch), mdInline(mr.TargetBranch))
		fmt.Fprintf(&b, "- **Age**: %.0f days | **Status**: %s\n", age, mdInline(mr.DetailedMergeStatus))
		if mr.Description != "" {
			desc := mr.Description
			if len(desc) > descriptionExcerptBytes {
				desc = truncateRunes(desc, descriptionExcerptBytes) + "..."
			}
			fmt.Fprintf(&b, "- **Description**: %s\n", mdInline(desc))
		}
		b.WriteString("\n")
	}

	b.WriteString("Please provide an overview of these MRs, highlighting any that are stale (>7 days) or need attention.")

	return promptResult(b.String()), nil
}

// registerProjectHealthCheckPrompt registers the project_health_check prompt.
func registerProjectHealthCheckPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "project_health_check",
		Title:       toolutil.TitleFromName("project_health_check"),
		Description: "Project health assessment combining the latest pipeline of the default branch (the newest on the branch when the commit at its head has none, saying so), up to 100 open merge requests, and branch hygiene (merged/stale counts among up to 100 branches). Provides actionable recommendations for project maintenance.",
		Icons:       toolutil.IconHealth,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleProjectHealthCheck(ctx, client.For(ctx), req)
	})
}

// handleProjectHealthCheck aggregates pipeline status, open MRs, and branch
// statistics into a project health report.
func handleProjectHealthCheck(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	projectID := req.Params.Arguments[argProjectID]
	if projectID == "" {
		return nil, toolutil.InvalidParams(fmt.Errorf(fmtOneArgRequired, argProjectID))
	}

	project, _, err := client.GL().Projects.GetProject(projectID, &gl.GetProjectOptions{}, gl.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to get project: %w", err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Project Health Check: %s\n\n", mdHeading(project.PathWithNamespace))

	writePipelineSection(ctx, &b, client, projectID)
	writeOpenMRsSection(ctx, &b, client, projectID)
	writeBranchesSection(ctx, &b, client, projectID)

	b.WriteString("Based on this data, provide a health assessment with recommendations for improving project hygiene.")

	return promptResult(b.String()), nil
}

// writePipelineSection appends the latest pipeline status to the builder, read
// as [latestPipeline] reads it, and N/A when there is none to show.
func writePipelineSection(ctx context.Context, b *strings.Builder, client *gitlabclient.Client, projectID string) {
	pipeline, err := latestPipeline(ctx, client, projectID)
	if err != nil {
		b.WriteString("## Latest Pipeline: N/A\n\n")
		return
	}
	fmt.Fprintf(b, "## Latest Pipeline: %s\n", mdHeading(strings.ToUpper(pipeline.Status)))
	fmt.Fprintf(b, "- **Ref**: %s | **SHA**: %s\n", mdInline(pipeline.Ref), mdInline(shortSHA(pipeline.SHA)))
	writeLatestPipelineLines(b, pipeline, "- ")
}

// latestPipeline reads the latest pipeline of the project's default branch
// the way pipeline.latest reads it for a call that names no ref
// ([pipelines.GetLatest]).
//
// GitLab answers the latest-pipeline route 403 both when the commit at the
// head of the branch has no pipeline and when the caller may not read
// pipelines, and only the reads the action makes after it tell the two apart
// (issue 1242). Asking the route alone handed the summary GitLab's bare
// "403 Forbidden", which reads as a permission problem, for a project whose
// newest push ran no pipeline, and left the health check at N/A for it.
func latestPipeline(ctx context.Context, client *gitlabclient.Client, projectID string) (pipelines.LatestOutput, error) {
	return pipelines.GetLatest(ctx, client, pipelines.GetLatestInput{ProjectID: toolutil.StringOrInt(projectID)})
}

// writeLatestPipelineLines writes the rest of a latest pipeline's block, each
// line opened with prefix: the head commit when the pipeline ran for an
// earlier one, the URL, and the note pipeline.latest gives when the pipeline
// is not GitLab's own answer; then the blank line that closes the block.
func writeLatestPipelineLines(b *strings.Builder, pipeline pipelines.LatestOutput, prefix string) {
	if pipeline.HeadSHA != "" {
		fmt.Fprintf(b, "%s**Head SHA**: %s\n", prefix, mdInline(shortSHA(pipeline.HeadSHA)))
	}
	// The pipeline's page is a link the prompt writes, as a card's URL row is:
	// the inline escaper keeps an address in text from becoming one.
	fmt.Fprintf(b, "%s**URL**: %s\n", prefix, toolutil.MdAutolink(pipeline.WebURL))
	if pipeline.FallbackNote != "" {
		// The note is one of the two internal/tools/pipelines writes: the
		// server's own prose, which names no value, so it is written as it is.
		fmt.Fprintf(b, "%s**Note**: %s\n", prefix, pipeline.FallbackNote)
	}
	b.WriteString("\n")
}

// writeOpenMRsSection appends a list of open merge requests to the builder.
func writeOpenMRsSection(ctx context.Context, b *strings.Builder, client *gitlabclient.Client, projectID string) {
	mrs, _, err := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:   new("opened"),
		PerPage: maxListItems,
	}, gl.WithContext(ctx))
	if err != nil {
		return
	}
	fmt.Fprintf(b, "## Open Merge Requests: %d\n", len(mrs))
	for _, mr := range mrs {
		author := "unknown"
		if mr.Author != nil {
			author = mr.Author.Username
		}
		age := time.Since(*mr.CreatedAt).Hours() / 24
		fmt.Fprintf(b, "- !%d: %s (by %s, %.0fd old)\n", mr.IID, mdInline(mr.Title), mdInline(author), age)
	}
	b.WriteString("\n")
}

// writeBranchesSection appends branch statistics (total, merged, stale) to the builder.
func writeBranchesSection(ctx context.Context, b *strings.Builder, client *gitlabclient.Client, projectID string) {
	branches, _, err := client.GL().Branches.ListBranches(projectID, &gl.ListBranchesOptions{PerPage: maxListItems}, gl.WithContext(ctx))
	if err != nil {
		return
	}
	merged, stale := countBranchStats(branches)
	fmt.Fprintf(b, "## Branches: %d total, %d merged, %d stale (>30 days)\n\n", len(branches), merged, stale)
}

// countBranchStats returns the number of merged and stale (>30 days) branches.
//
// A branch is stale when its last commit is older than thirty days, which is
// read as a commit date before a cutoff rather than as an age compared with
// 30. The age was a fraction of a day measured against the running clock, so
// no fixture could land on exactly thirty and its `> 30` could not be told
// from `>= 30`; Before draws the same line with no boundary left to guess.
func countBranchStats(branches []*gl.Branch) (merged, stale int) {
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	for _, br := range branches {
		if br.Merged {
			merged++
		}
		if br.Commit != nil && br.Commit.CommittedDate != nil && br.Commit.CommittedDate.Before(cutoff) {
			stale++
		}
	}
	return merged, stale
}

// registerCompareBranchesPrompt registers the compare_branches prompt.
func registerCompareBranchesPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "compare_branches",
		Title:       toolutil.TitleFromName("compare_branches"),
		Description: "Compare commit and file differences between two Git refs. Use for release branch preparation, feature branch divergence analysis, or deciding whether a merge/backport needs deeper review.",
		Icons:       toolutil.IconBranch,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
			{Name: "from", Title: toolutil.TitleFromName("from"), Description: "Source branch name, tag, or commit SHA to compare from", Required: true},
			{Name: "to", Title: toolutil.TitleFromName("to"), Description: "Target branch name, tag, or commit SHA to compare to", Required: true},
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleCompareBranches(ctx, client.For(ctx), req)
	})
}

// handleCompareBranches compares two refs and produces a summary of commits
// and changed files between them.
func handleCompareBranches(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	projectID := req.Params.Arguments[argProjectID]
	from := req.Params.Arguments["from"]
	to := req.Params.Arguments["to"]
	if projectID == "" || from == "" || to == "" {
		return nil, toolutil.InvalidParams(fmt.Errorf("%s, from, and to are required", argProjectID))
	}

	comparison, _, err := client.GL().Repositories.Compare(projectID, &gl.CompareOptions{
		From: new(from),
		To:   new(to),
	}, gl.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to compare branches: %w", err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Branch Comparison: %s -> %s\n\n", mdHeading(from), mdHeading(to))

	if comparison.CompareSameRef {
		b.WriteString("Both refs point to the same commit. No differences.\n")
		return promptResult(b.String()), nil
	}

	fmt.Fprintf(&b, "## Commits (%d)\n\n", len(comparison.Commits))
	for _, c := range comparison.Commits {
		title, _, _ := strings.Cut(c.Title, "\n")
		fmt.Fprintf(&b, "- %s: %s (%s)\n", mdInline(shortSHA(c.ID)), mdInline(title), mdInline(c.AuthorName))
	}

	fmt.Fprintf(&b, "\n## File Changes (%d)\n\n", len(comparison.Diffs))
	for _, d := range comparison.Diffs {
		ct := "modified"
		switch {
		case d.NewFile:
			ct = "new"
		case d.DeletedFile:
			ct = "deleted"
		case d.RenamedFile:
			ct = "renamed"
		}
		fmt.Fprintf(&b, fmtListItem, mdInline(d.NewPath), ct)
	}

	b.WriteString("\nPlease summarize the key differences between these branches.")

	return promptResult(b.String()), nil
}

// registerDailyStandupPrompt registers the daily_standup prompt.
func registerDailyStandupPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "daily_standup",
		Title:       toolutil.TitleFromName("daily_standup"),
		Description: "Generate a daily standup summary for a user: contribution events of the last 24 hours, and the project's open MRs they authored, are assigned or review and open issues assigned to or created by them, up to 100 per list. Produces a report with done/planned/blockers sections.",
		Icons:       toolutil.IconUser,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
			{Name: "username", Title: toolutil.TitleFromName("username"), Description: "GitLab username to generate the standup for (defaults to the authenticated user if omitted)", Required: false},
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleDailyStandup(ctx, client.For(ctx), req)
	})
}

// handleDailyStandup gathers recent MRs and issues for a user to generate
// daily standup report content.
func handleDailyStandup(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	projectID := req.Params.Arguments[argProjectID]
	if projectID == "" {
		return nil, toolutil.InvalidParams(fmt.Errorf(fmtOneArgRequired, argProjectID))
	}

	username, userID, isCurrentUser, err := resolveUser(ctx, client, req.Params.Arguments["username"])
	if err != nil {
		return nil, err
	}

	// Recent contribution events (last 24h). GitLab answers in whole days, so
	// the listing reaches back to the start of the window's first day and the
	// events before the window itself are dropped here.
	windowStart := timeNow().Add(-24 * time.Hour)
	eventOpts := &gl.ListContributionEventsOptions{
		After:   eventsAfter(windowStart),
		PerPage: maxListItems,
	}
	var events []*gl.ContributionEvent
	if isCurrentUser {
		events, _, err = client.GL().Events.ListCurrentUserContributionEvents(eventOpts, gl.WithContext(ctx))
	} else {
		events, _, err = client.GL().Users.ListUserContributionEvents(userID, eventOpts, gl.WithContext(ctx))
	}
	if err != nil {
		return nil, fmt.Errorf("failed to list events: %w", err)
	}
	events = eventsFrom(events, windowStart)

	// Open MRs authored by user
	authoredMRs, _, mrAuthorErr := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:          new("opened"),
		AuthorUsername: new(username),
		PerPage:        maxListItems,
	}, gl.WithContext(ctx))

	// MRs assigned to user
	assignedMRs, _, mrAssignedErr := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:      new("opened"),
		AssigneeID: gl.AssigneeID(userID),
		PerPage:    maxListItems,
	}, gl.WithContext(ctx))

	// MRs where user is reviewer
	reviewMRs, _, mrReviewErr := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:            new("opened"),
		ReviewerUsername: new(username),
		PerPage:          maxListItems,
	}, gl.WithContext(ctx))

	// Issues assigned to user
	assignedIssues, _, issueAssignedErr := client.GL().Issues.ListProjectIssues(projectID, &gl.ListProjectIssuesOptions{
		State:            new("opened"),
		AssigneeUsername: new(username),
		PerPage:          maxListItems,
	}, gl.WithContext(ctx))

	// Issues created by user
	createdIssues, _, issueCreatedErr := client.GL().Issues.ListProjectIssues(projectID, &gl.ListProjectIssuesOptions{
		State:          new("opened"),
		AuthorUsername: new(username),
		PerPage:        maxListItems,
	}, gl.WithContext(ctx))

	var b strings.Builder
	fmt.Fprintf(&b, "# Daily Standup for @%s\n\n", mdHeading(username))

	// Events section
	fmt.Fprintf(&b, "## Recent Activity (last 24h)\n")
	if len(events) == 0 {
		b.WriteString("No events found in the last 24 hours.\n")
	}
	for _, e := range events {
		fmt.Fprintf(&b, "- %s %s: %s\n", mdInline(e.ActionName), mdInline(e.TargetType), mdInline(e.TargetTitle))
	}

	// Authored MRs section
	writeMRSection(&b, "Open MRs by", username, authoredMRs, mrAuthorErr)

	// Assigned MRs section
	writeMRSection(&b, "MRs Assigned to", username, assignedMRs, mrAssignedErr)

	// Reviewer MRs section
	writeMRSection(&b, "MRs Under Review by", username, reviewMRs, mrReviewErr)

	// Assigned issues section
	writeIssueSection(&b, "Issues Assigned to", username, assignedIssues, issueAssignedErr)

	// Created issues section
	writeIssueSection(&b, "Issues Created by", username, createdIssues, issueCreatedErr)

	b.WriteString("\nPlease generate a concise standup report with: What was done yesterday, What is planned for today, and Any blockers.")

	return promptResult(b.String()), nil
}

// resolveUser resolves a username to its ID. If username is empty, the current
// authenticated user is used. Returns the username, user ID, whether the user
// is the current authenticated user, and any error.
func resolveUser(ctx context.Context, client *gitlabclient.Client, username string) (resolvedName string, userID int64, isSelf bool, err error) {
	if username == "" {
		u, _, curErr := client.GL().Users.CurrentUser(gl.WithContext(ctx))
		if curErr != nil {
			return "", 0, false, fmt.Errorf("failed to get current user: %w", curErr)
		}
		return u.Username, u.ID, true, nil
	}

	users, _, err := client.GL().Users.ListUsers(&gl.ListUsersOptions{
		Username: new(username),
	}, gl.WithContext(ctx))
	if err != nil {
		return "", 0, false, fmt.Errorf("failed to look up user %q: %w", username, err)
	}
	if len(users) == 0 {
		return "", 0, false, toolutil.InvalidParams(fmt.Errorf("user %q not found", username))
	}
	return users[0].Username, users[0].ID, false, nil
}

// writeMRSection appends a merge request section to the builder. If fetchErr
// is non-nil the section is silently skipped (non-fatal).
func writeMRSection(b *strings.Builder, heading, username string, mrs []*gl.BasicMergeRequest, fetchErr error) {
	if fetchErr != nil {
		slog.Warn("skipping MR section due to API error", "heading", heading, "error", fetchErr)
		return
	}
	if len(mrs) == 0 {
		return
	}
	fmt.Fprintf(b, "\n## %s @%s (%d)\n", heading, mdHeading(username), len(mrs))
	for _, mr := range mrs {
		fmt.Fprintf(b, "- !%d: %s (%s -> %s), %s\n", mr.IID, mdInline(mr.Title), mdInline(mr.SourceBranch), mdInline(mr.TargetBranch), mdInline(mr.DetailedMergeStatus))
	}
}

// writeIssueSection appends an issue section to the builder. If fetchErr
// is non-nil the section is silently skipped (non-fatal).
func writeIssueSection(b *strings.Builder, heading, username string, issues []*gl.Issue, fetchErr error) {
	if fetchErr != nil {
		slog.Warn("skipping issue section due to API error", "heading", heading, "error", fetchErr)
		return
	}
	if len(issues) == 0 {
		return
	}
	fmt.Fprintf(b, "\n## %s @%s (%d)\n", heading, mdHeading(username), len(issues))
	for _, issue := range issues {
		age := time.Since(*issue.CreatedAt) / (24 * time.Hour)
		fmt.Fprintf(b, "- #%d: %s (opened %d days ago)\n", issue.IID, mdInline(issue.Title), age)
	}
}

// registerTeamMemberWorkloadPrompt registers the team_member_workload prompt.
func registerTeamMemberWorkloadPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "team_member_workload",
		Title:       toolutil.TitleFromName("team_member_workload"),
		Description: "Generate a workload summary for a team member over a configurable period: contribution events, the project's open MRs they authored, are assigned or review, MRs they authored that were created in the period and merged, and open authored and assigned issues, up to 100 per list. Use this for team management and capacity planning.",
		Icons:       toolutil.IconUser,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
			{Name: argUsername, Title: toolutil.TitleFromName(argUsername), Description: "GitLab username of the team member to analyze", Required: true},
			daysArg(7),
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleTeamMemberWorkload(ctx, client.For(ctx), req)
	})
}

// handleTeamMemberWorkload aggregates MR and issue counts for a user to assess
// their current workload.
func handleTeamMemberWorkload(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	projectID := req.Params.Arguments[argProjectID]
	if projectID == "" {
		return nil, toolutil.InvalidParams(fmt.Errorf(fmtOneArgRequired, argProjectID))
	}

	usernameArg := req.Params.Arguments[argUsername]
	if usernameArg == "" {
		return nil, toolutil.InvalidParams(errors.New("argument 'username' is required"))
	}

	days, err := parseDaysArg(req.Params.Arguments, argDays, 7)
	if err != nil {
		return nil, err
	}

	username, userID, isCurrentUser, err := resolveUser(ctx, client, usernameArg)
	if err != nil {
		return nil, err
	}

	since := sinceDate(days)

	// Contribution events over the period
	events := fetchContributionEvents(ctx, client, userID, isCurrentUser, since)

	// Authored MRs (open)
	openAuthoredMRs, _, errOpenAuthored := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:          new("opened"),
		AuthorUsername: new(username),
		PerPage:        maxListItems,
	}, gl.WithContext(ctx))

	// Authored MRs (merged recently)
	mergedAuthoredMRs, _, errMergedAuthored := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:          new("merged"),
		AuthorUsername: new(username),
		CreatedAfter:   new(since),
		PerPage:        maxListItems,
	}, gl.WithContext(ctx))

	// Assigned MRs (open)
	assignedMRs, _, errAssigned := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:      new("opened"),
		AssigneeID: gl.AssigneeID(userID),
		PerPage:    maxListItems,
	}, gl.WithContext(ctx))

	// MRs under review
	reviewMRs, _, errReview := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:            new("opened"),
		ReviewerUsername: new(username),
		PerPage:          maxListItems,
	}, gl.WithContext(ctx))

	// Authored issues (open)
	authoredIssues, _, errAuthoredIssues := client.GL().Issues.ListProjectIssues(projectID, &gl.ListProjectIssuesOptions{
		State:          new("opened"),
		AuthorUsername: new(username),
		PerPage:        maxListItems,
	}, gl.WithContext(ctx))

	// Assigned issues (open)
	assignedIssues, _, errAssignedIssues := client.GL().Issues.ListProjectIssues(projectID, &gl.ListProjectIssuesOptions{
		State:            new("opened"),
		AssigneeUsername: new(username),
		PerPage:          maxListItems,
	}, gl.WithContext(ctx))

	var b strings.Builder
	fmt.Fprintf(&b, "# Workload Summary for @%s (last %d days)\n\n", mdHeading(username), days)

	// Activity summary
	b.WriteString("## Contribution Events\n")
	if len(events) == 0 {
		b.WriteString("No contribution events found in this period.\n")
	} else {
		eventTypes := countEventTypes(events)
		fmt.Fprintf(&b, "Total events: %d\n", len(events))
		for evType, count := range eventTypes {
			fmt.Fprintf(&b, "- %s: %d\n", evType, count)
		}
	}

	// MR sections
	writeMRSection(&b, "Open MRs Authored by", username, openAuthoredMRs, errOpenAuthored)
	writeMRSection(&b, "Recently Merged MRs by", username, mergedAuthoredMRs, errMergedAuthored)
	writeMRSection(&b, "Open MRs Assigned to", username, assignedMRs, errAssigned)
	writeMRSection(&b, "MRs Under Review by", username, reviewMRs, errReview)

	// Issue sections
	writeIssueSection(&b, "Open Issues Created by", username, authoredIssues, errAuthoredIssues)
	writeIssueSection(&b, "Open Issues Assigned to", username, assignedIssues, errAssignedIssues)

	// Summary counts for quick scanning
	b.WriteString("\n## Quick Summary\n")
	b.WriteString(tableCategoryHeader)
	b.WriteString(tableCategorySeparator)
	writeCountRow(&b, "Contribution events", len(events), nil)
	writeCountRow(&b, "Open MRs authored", len(openAuthoredMRs), errOpenAuthored)
	writeCountRow(&b, "Recently merged MRs", len(mergedAuthoredMRs), errMergedAuthored)
	writeCountRow(&b, "MRs assigned", len(assignedMRs), errAssigned)
	writeCountRow(&b, "MRs under review", len(reviewMRs), errReview)
	writeCountRow(&b, "Issues authored", len(authoredIssues), errAuthoredIssues)
	writeCountRow(&b, "Issues assigned", len(assignedIssues), errAssignedIssues)

	b.WriteString("\nBased on the above workload data, provide an assessment of the team member's current capacity, highlight any overload risks, and suggest priorities.")

	return promptResult(b.String()), nil
}

// countEventTypes groups contribution events by action name.
func countEventTypes(events []*gl.ContributionEvent) map[string]int {
	counts := make(map[string]int)
	for _, e := range events {
		counts[e.ActionName]++
	}
	return counts
}

// writeCountRow appends a table row; if fetchErr is non-nil, shows "N/A".
func writeCountRow(b *strings.Builder, label string, count int, fetchErr error) {
	if fetchErr != nil {
		fmt.Fprintf(b, "| %s | N/A |\n", label)
		return
	}
	fmt.Fprintf(b, fmtTableCountRow, label, count)
}

// registerUserStatsPrompt registers the user_stats prompt.
func registerUserStatsPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "user_stats",
		Title:       toolutil.TitleFromName("user_stats"),
		Description: "Generate statistics for a user: contribution events across all projects with their breakdown, daily activity trends and a Mermaid activity chart, and the project's merge request stats (authored/assigned/reviewed by state) and issue stats (authored/assigned by state), up to 100 per list. Use this for performance reviews, productivity tracking, or personal dashboards.",
		Icons:       toolutil.IconUser,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
			{Name: argUsername, Title: toolutil.TitleFromName(argUsername), Description: "GitLab username to generate stats for (defaults to the authenticated user if omitted)", Required: false},
			daysArg(30),
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleUserStats(ctx, client.For(ctx), req)
	})
}

// handleUserStats generates comprehensive user statistics including contribution
// events, MR/issue breakdowns, and daily activity trends.
func handleUserStats(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	projectID := req.Params.Arguments[argProjectID]
	if projectID == "" {
		return nil, toolutil.InvalidParams(fmt.Errorf(fmtOneArgRequired, argProjectID))
	}

	days, err := parseDaysArg(req.Params.Arguments, argDays, 30)
	if err != nil {
		return nil, err
	}

	username, userID, isCurrentUser, err := resolveUser(ctx, client, req.Params.Arguments[argUsername])
	if err != nil {
		return nil, err
	}

	since := sinceDate(days)

	// Contribution events
	events := fetchContributionEvents(ctx, client, userID, isCurrentUser, since)

	// MR stats: open, merged, closed
	openMRs, _, errOpenMRs := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:          new("opened"),
		AuthorUsername: new(username),
		PerPage:        maxListItems,
	}, gl.WithContext(ctx))

	mergedMRs, _, errMergedMRs := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:          new("merged"),
		AuthorUsername: new(username),
		CreatedAfter:   new(since),
		PerPage:        maxListItems,
	}, gl.WithContext(ctx))

	closedMRs, _, errClosedMRs := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:          new("closed"),
		AuthorUsername: new(username),
		CreatedAfter:   new(since),
		PerPage:        maxListItems,
	}, gl.WithContext(ctx))

	// MRs assigned & under review
	assignedMRs, _, errAssignedMRs := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:      new("opened"),
		AssigneeID: gl.AssigneeID(userID),
		PerPage:    maxListItems,
	}, gl.WithContext(ctx))

	reviewMRs, _, errReviewMRs := client.GL().MergeRequests.ListProjectMergeRequests(projectID, &gl.ListProjectMergeRequestsOptions{
		State:            new("opened"),
		ReviewerUsername: new(username),
		PerPage:          maxListItems,
	}, gl.WithContext(ctx))

	// Issue stats: open authored, open assigned, closed authored
	openAuthoredIssues, _, errOpenAuthored := client.GL().Issues.ListProjectIssues(projectID, &gl.ListProjectIssuesOptions{
		State:          new("opened"),
		AuthorUsername: new(username),
		PerPage:        maxListItems,
	}, gl.WithContext(ctx))

	openAssignedIssues, _, errOpenAssigned := client.GL().Issues.ListProjectIssues(projectID, &gl.ListProjectIssuesOptions{
		State:            new("opened"),
		AssigneeUsername: new(username),
		PerPage:          maxListItems,
	}, gl.WithContext(ctx))

	closedAuthoredIssues, _, errClosedAuthored := client.GL().Issues.ListProjectIssues(projectID, &gl.ListProjectIssuesOptions{
		State:          new("closed"),
		AuthorUsername: new(username),
		CreatedAfter:   new(since),
		PerPage:        maxListItems,
	}, gl.WithContext(ctx))

	var b strings.Builder
	fmt.Fprintf(&b, "# User Statistics for @%s (last %d days)\n\n", mdHeading(username), days)

	// Activity summary
	b.WriteString("## Activity Summary\n")
	writeEventSummary(&b, events)

	// MR stats table
	b.WriteString("\n## Merge Request Stats\n\n")
	b.WriteString(tableCategoryHeader)
	b.WriteString(tableCategorySeparator)
	writeCountRow(&b, "Open (authored)", len(openMRs), errOpenMRs)
	writeCountRow(&b, "Merged (authored)", len(mergedMRs), errMergedMRs)
	writeCountRow(&b, "Closed (authored)", len(closedMRs), errClosedMRs)
	writeCountRow(&b, "Assigned (open)", len(assignedMRs), errAssignedMRs)
	writeCountRow(&b, "Under review", len(reviewMRs), errReviewMRs)

	// Issue stats table
	b.WriteString("\n## Issue Stats\n\n")
	b.WriteString(tableCategoryHeader)
	b.WriteString(tableCategorySeparator)
	writeCountRow(&b, "Open (authored)", len(openAuthoredIssues), errOpenAuthored)
	writeCountRow(&b, "Open (assigned)", len(openAssignedIssues), errOpenAssigned)
	writeCountRow(&b, "Closed (authored)", len(closedAuthoredIssues), errClosedAuthored)

	// Daily activity chart data
	if len(events) > 0 {
		dailyActivity := groupEventsByDay(events)
		writeDailyActivity(&b, username, dailyActivity)
	}

	// Overall summary table
	b.WriteString("\n## Overall Summary\n\n")
	b.WriteString("| Metric | Value |\n")
	b.WriteString("|--------|-------|\n")
	fmt.Fprintf(&b, "| Period | %d days |\n", days)
	fmt.Fprintf(&b, "| Total events | %d |\n", len(events))
	totalMRs := safeLen(len(openMRs), errOpenMRs) + safeLen(len(mergedMRs), errMergedMRs) + safeLen(len(closedMRs), errClosedMRs)
	fmt.Fprintf(&b, "| Total MRs (authored) | %d |\n", totalMRs)
	totalIssues := safeLen(len(openAuthoredIssues), errOpenAuthored) + safeLen(len(closedAuthoredIssues), errClosedAuthored)
	fmt.Fprintf(&b, "| Total issues (authored) | %d |\n", totalIssues)

	b.WriteString("\nBased on the above statistics, provide a comprehensive analysis of the user's productivity, highlight strengths and areas for improvement, and identify any trends in activity.")

	return promptResult(b.String()), nil
}

// writeEventSummary writes the contribution event breakdown table into the builder.
func writeEventSummary(b *strings.Builder, events []*gl.ContributionEvent) {
	if len(events) == 0 {
		b.WriteString("No contribution events found in this period.\n")
		return
	}
	eventTypes := countEventTypes(events)
	fmt.Fprintf(b, "Total events: %d\n\n", len(events))
	b.WriteString("| Action | Count |\n")
	b.WriteString("|--------|-------|\n")
	for evType, count := range eventTypes {
		fmt.Fprintf(b, fmtTableCountRow, evType, count)
	}
}

// writeDailyActivity writes the daily activity table and Mermaid bar chart
// into the provided builder.
func writeDailyActivity(b *strings.Builder, username string, dailyActivity []dayActivity) {
	b.WriteString("\n## Daily Activity\n\n")
	b.WriteString("| Date | Events |\n")
	b.WriteString("|------|--------|\n")
	for _, da := range dailyActivity {
		//gitlab:allow-unescaped da.date: a day this package formats itself, as CreatedAt.Format("2006-01-02") in groupEventsByDay.
		fmt.Fprintf(b, fmtTableCountRow, da.date, da.count)
	}

	b.WriteString("\n## Activity Chart\n\n")
	writeMermaidChart(b, func(chart *strings.Builder) {
		chart.WriteString("xychart-beta\n")
		fmt.Fprintf(chart, "    title %s\n", mermaidQuoted("Daily Activity for @"+username))
		chart.WriteString("    x-axis [")
		for i, da := range dailyActivity {
			if i > 0 {
				chart.WriteString(", ")
			}
			fmt.Fprintf(chart, "\"%s\"", da.date)
		}
		chart.WriteString("]\n")
		chart.WriteString("    y-axis \"Events\"\n")
		chart.WriteString("    bar [")
		for i, da := range dailyActivity {
			if i > 0 {
				chart.WriteString(", ")
			}
			fmt.Fprintf(chart, "%d", da.count)
		}
		chart.WriteString("]\n")
	})
}

// dayActivity holds the event count for a single calendar day.
type dayActivity struct {
	date  string
	count int
}

// groupEventsByDay aggregates events by date (YYYY-MM-DD), sorted chronologically.
func groupEventsByDay(events []*gl.ContributionEvent) []dayActivity {
	counts := make(map[string]int)
	for _, e := range events {
		if e.CreatedAt == nil {
			continue
		}
		day := e.CreatedAt.Format("2006-01-02")
		counts[day]++
	}

	days := make([]string, 0, len(counts))
	for d := range counts {
		days = append(days, d)
	}
	slices.Sort(days)

	result := make([]dayActivity, len(days))
	for i, d := range days {
		result[i] = dayActivity{date: d, count: counts[d]}
	}
	return result
}

// safeLen returns the count if there was no error, otherwise 0.
func safeLen(count int, err error) int {
	if err != nil {
		return 0
	}
	return count
}

// registerMRRiskAssessmentPrompt registers the mr_risk_assessment prompt.
func registerMRRiskAssessmentPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:        "mr_risk_assessment",
		Title:       toolutil.TitleFromName("mr_risk_assessment"),
		Description: "Assess the risk level (LOW/MEDIUM/HIGH/CRITICAL) of a merge request from up to 100 changed files: size (lines added/removed), number of changed files, new/deleted files, sensitive file patterns (env, auth, migration, CI, security), and conflict status.",
		Icons:       toolutil.IconMR,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
			mrIIDArg(),
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleMRRiskAssessment(ctx, client.For(ctx), req)
	})
}

// handleMRRiskAssessment computes diff metrics and identifies sensitive files
// to produce a merge request risk assessment.
func handleMRRiskAssessment(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	_, mr, files, err := fetchMRWithDiffs(ctx, client, req)
	if err != nil {
		return nil, err
	}

	m := computeDiffMetrics(files.diffs)

	var b strings.Builder
	fmt.Fprintf(&b, "# MR Risk Assessment: !%d - %s\n\n", mr.IID, mdHeading(mr.Title))
	fmt.Fprintf(&b, "## Metrics\n")
	fmt.Fprintf(&b, fmtFilesChanged, files.count())
	fmt.Fprintf(&b, "- **Lines added**: %d\n", m.additions)
	fmt.Fprintf(&b, "- **Lines removed**: %d\n", m.deletions)
	fmt.Fprintf(&b, "- **New files**: %d\n", m.newFiles)
	fmt.Fprintf(&b, "- **Deleted files**: %d\n", m.deletedFiles)
	fmt.Fprintf(&b, "- **Sensitive files touched**: %d\n", m.sensitiveFiles)
	fmt.Fprintf(&b, "- **Has conflicts**: %s\n", toolutil.BoolEmoji(mr.HasConflicts))
	files.writeUnread(&b)

	fmt.Fprintf(&b, "\n## Changed Files\n")
	for _, d := range files.diffs {
		fmt.Fprintf(&b, fmtListItem, mdInline(d.NewPath), changeType(d))
	}

	b.WriteString("\nBased on the above metrics, provide a risk assessment (LOW / MEDIUM / HIGH / CRITICAL) with justification and recommendations.")

	return promptResult(b.String()), nil
}

// diffMetrics holds aggregated statistics computed from merge request diffs.
type diffMetrics struct {
	additions      int
	deletions      int
	newFiles       int
	deletedFiles   int
	sensitiveFiles int
}

// computeDiffMetrics aggregates line additions, deletions, new/deleted files,
// and sensitive file counts from a set of merge request diffs.
func computeDiffMetrics(diffs []*gl.MergeRequestDiff) diffMetrics {
	var m diffMetrics
	for _, d := range diffs {
		add, del := countDiffLines(d.Diff)
		m.additions += add
		m.deletions += del
		if d.NewFile {
			m.newFiles++
		}
		if d.DeletedFile {
			m.deletedFiles++
		}
		if isSensitivePath(d.NewPath) {
			m.sensitiveFiles++
		}
	}
	return m
}

// countDiffLines counts addition and deletion lines in a unified diff string
// with [toolutil.DiffLineCounts], the counter the merge request tools use, so
// a file shows the same figures in a prompt and in a tool's answer.
func countDiffLines(diff string) (additions, deletions int) {
	return toolutil.DiffLineCounts(diff)
}

// isSensitivePath reports whether a file path matches known sensitive patterns
// such as env, secrets, migrations, auth, or CI configuration.
func isSensitivePath(path string) bool {
	sensitivePatterns := []string{
		".env", "secret", "password", "token", "key",
		"migration", "schema", "docker", "ci", "deploy",
		"security", "auth", "config",
	}
	lower := strings.ToLower(path)
	for _, pattern := range sensitivePatterns {
		if strings.Contains(lower, pattern) {
			return true
		}
	}
	return false
}

// isTestPath reports whether a file path indicates a test file.
func isTestPath(path string) bool {
	lower := strings.ToLower(path)
	return strings.HasSuffix(lower, "_test.go") ||
		strings.Contains(lower, "test/") ||
		strings.Contains(lower, "tests/") ||
		strings.Contains(lower, "spec/") ||
		strings.Contains(lower, "__tests__/")
}

// isDocPath reports whether a file path indicates a documentation file.
func isDocPath(path string) bool {
	lower := strings.ToLower(path)
	return strings.HasSuffix(lower, ".md") ||
		strings.Contains(lower, "readme") ||
		strings.Contains(lower, "docs/") ||
		strings.Contains(lower, "doc/") ||
		strings.HasSuffix(lower, ".txt") ||
		strings.HasSuffix(lower, ".rst")
}

// categorizeDiffs groups diffs into four review categories by priority.
func categorizeDiffs(diffs []*gl.MergeRequestDiff) (highRisk, logic, tests, docs []*gl.MergeRequestDiff) {
	for _, d := range diffs {
		switch {
		case isSensitivePath(d.NewPath):
			highRisk = append(highRisk, d)
		case isTestPath(d.NewPath):
			tests = append(tests, d)
		case isDocPath(d.NewPath):
			docs = append(docs, d)
		default:
			logic = append(logic, d)
		}
	}
	return highRisk, logic, tests, docs
}

// splitGenerated separates the files GitLab marks generated from the rest,
// each in the order GitLab sent them. GitLab is the only judge (issue 1713):
// the flag comes from the gitlab-generated and linguist-generated attributes of
// the project's .gitattributes and, for every other path, from Gitaly's own
// detection.
func splitGenerated(diffs []*gl.MergeRequestDiff) (reviewed, generated []*gl.MergeRequestDiff) {
	for _, d := range diffs {
		if d.GeneratedFile {
			generated = append(generated, d)
		} else {
			reviewed = append(reviewed, d)
		}
	}
	return reviewed, generated
}

// writeGeneratedGroup lists the generated files with their change type and
// line counts, and no diff, saying where the diff is read when it matters.
// A file GitLab collapsed or found too large arrives with no patch, so it
// has no counts to show, and it says so rather than read as +0 / -0.
func writeGeneratedGroup(b *strings.Builder, diffs []*gl.MergeRequestDiff) {
	if len(diffs) == 0 {
		return
	}
	fmt.Fprintf(b, "\n## Generated Files (%d)\n\n", len(diffs))
	b.WriteString("GitLab marks these files generated, so their diffs are not included. " +
		"Read one with `" + actionChangesGet + "` and `include_generated: true` when its content is part of the review.\n\n")
	for _, d := range diffs {
		if d.Diff == "" && (d.Collapsed || d.TooLarge) {
			fmt.Fprintf(b, "- %s (%s): no line counts, GitLab sent no patch for it\n", mdInline(d.NewPath), mdInline(changeType(d)))
			continue
		}
		add, del := countDiffLines(d.Diff)
		fmt.Fprintf(b, "- %s (%s): +%d / -%d lines\n", mdInline(d.NewPath), mdInline(changeType(d)), add, del)
	}
}

// writeDiffGroup writes a section with per-file metrics and full diffs.
func writeDiffGroup(b *strings.Builder, heading string, diffs []*gl.MergeRequestDiff) {
	if len(diffs) == 0 {
		return
	}
	fmt.Fprintf(b, "\n## %s (%d)\n\n", heading, len(diffs))
	for _, d := range diffs {
		add, del := countDiffLines(d.Diff)
		fmt.Fprintf(b, "### %s (%s): +%d / -%d lines\n", mdHeading(d.NewPath), mdHeading(changeType(d)), add, del)
		writeDiffBlock(b, d.Diff)
	}
}

// Prompt helpers.

// parseIID parses a prompt's merge_request_iid argument. Anything but a
// positive integer is refused as an invalid parameter, with a message that
// names the argument: the alternative was reading a malformed value as 0 and
// asking GitLab for merge request 0, then rendering whatever came back.
func parseIID(s string) (int64, error) {
	iid, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || iid <= 0 {
		return 0, toolutil.InvalidParams(fmt.Errorf("%s must be a positive integer, got %q", argMRIID, s))
	}
	return iid, nil
}

// changeType returns a human-readable label for a diff entry's change type.
func changeType(c *gl.MergeRequestDiff) string {
	switch {
	case c.NewFile:
		return "new file"
	case c.RenamedFile:
		return "renamed"
	case c.DeletedFile:
		return "deleted"
	default:
		return "modified"
	}
}

// shortSHA truncates a commit SHA to 8 characters for compact display. It cuts
// on a rune boundary like every other truncation here, so a value that is not
// the hexadecimal GitLab sends still comes back as text.
func shortSHA(sha string) string {
	return truncateRunes(sha, 8)
}

// promptResult builds a standard GetPromptResult with a single assistant message.
// promptResult wraps an assembled prompt body as the single message a prompt
// returns, with the untrusted-data boundary appended.
//
// The boundary goes here rather than at each of the fifty-odd call sites for
// the same reason [toolutil.WriteHints] defuses at one point: this is where
// every prompt message is built, so a prompt added later carries it without
// anyone remembering. Control characters are stripped for the same reason they
// are stripped from tool results — a prompt message is rendered by the client
// too.
func promptResult(text string) *mcp.GetPromptResult {
	var b strings.Builder
	b.WriteString(toolutil.StripControlBytes(text))
	if !strings.HasSuffix(text, "\n") {
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString(untrustedDataBoundary)
	b.WriteString("\n")
	return &mcp.GetPromptResult{
		Messages: []*mcp.PromptMessage{{
			Content: &mcp.TextContent{Text: b.String()},
			Role:    "assistant",
		}},
	}
}
