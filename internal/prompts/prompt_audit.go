// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package prompts

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// settingValueTableHeader is the common Markdown table header for
// "Setting | Value" tables in the audit prompts.
const settingValueTableHeader = "| Setting | Value |\n|---------|-------|\n"

// isDefaultBranchProtected reports whether defaultBranch appears in the
// given list of protected branches by name.
func isDefaultBranchProtected(branches []*gl.ProtectedBranch, defaultBranch string) bool {
	for _, pb := range branches {
		if pb.Name == defaultBranch {
			return true
		}
	}
	return false
}

// registerAuditPrompts registers the two project-audit prompt families
// exposed by this file:
//
//   - audit_project_workflow: audits labels, milestones, and issue/MR
//     templates for completeness and consistency.
//   - audit_project_full: a comprehensive audit covering settings, branch
//     protection, access, labels, milestones, templates, webhooks, and
//     push rules where the license has them.
func registerAuditPrompts(server promptAdder, client *gitlabclient.Client) {
	registerAuditProjectWorkflowPrompt(server, client)
	registerAuditProjectFullPrompt(server, client)
}

// formatBranchAccessLevel formats a BranchAccessDescription for display: the
// role a plain grant stands for, or the user, group, custom member role or
// deploy key a granular grant names, as the protected branch tools' Markdown
// names them. A custom role is named by memberRoleName, GitLab's name for it,
// escaped as the GitLab-authored value it is, when the answer carried one,
// and by its id alone otherwise.
func formatBranchAccessLevel(al *gl.BranchAccessDescription, memberRoleName string) string {
	name := toolutil.AccessLevelDescription(al.AccessLevel)
	if al.UserID != 0 {
		return fmt.Sprintf("User #%d (%s)", al.UserID, name)
	}
	if al.GroupID != 0 {
		return fmt.Sprintf("Group #%d (%s)", al.GroupID, name)
	}
	if al.MemberRoleID != 0 && memberRoleName != "" {
		return fmt.Sprintf("Custom role %s #%d (%s)", mdInline(memberRoleName), al.MemberRoleID, name)
	}
	if al.MemberRoleID != 0 {
		return fmt.Sprintf("Custom role #%d (%s)", al.MemberRoleID, name)
	}
	if al.DeployKeyID != 0 {
		return fmt.Sprintf("Deploy key #%d (%s)", al.DeployKeyID, name)
	}
	return name
}

// audit_project_workflow.

// registerAuditProjectWorkflowPrompt registers the audit_project_workflow prompt.
func registerAuditProjectWorkflowPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:  "audit_project_workflow",
		Title: toolutil.TitleFromName("audit_project_workflow"),
		Description: "Audit workflow configuration for a GitLab project: labels (names, colors, descriptions, open issue/MR counts), " +
			"milestones (open/closed, due dates), and issue/MR templates, up to 100 per list. " +
			"Identifies gaps like labels without descriptions, milestones without due dates, or missing templates.",
		Icons: toolutil.IconSecurity,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleAuditProjectWorkflow(ctx, client.For(ctx), req)
	})
}

// handleAuditProjectWorkflow handles handle audit project workflow and returns [*mcp.GetPromptResult].
func handleAuditProjectWorkflow(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	projectID := req.Params.Arguments[argProjectID]
	if projectID == "" {
		return nil, toolutil.InvalidParams(fmt.Errorf("audit_project_workflow: %s is required", argProjectID))
	}

	project, _, err := client.GL().Projects.GetProject(projectID, &gl.GetProjectOptions{}, gl.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("audit_project_workflow: failed to get project: %w", err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Workflow Audit: %s\n\n", mdHeading(project.PathWithNamespace))

	// WithCounts, because the label table's Open Issues and Open MRs columns
	// are figures GitLab sends only to a listing that asks for them: without
	// it both columns read 0 for every label (issue 1174). The full audit's
	// listing below asks for none, since its labels section renders no count.
	labels, _, labelsErr := client.GL().Labels.ListLabels(projectID, &gl.ListLabelsOptions{
		PerPage:    maxListItems,
		WithCounts: new(true),
	}, gl.WithContext(ctx))
	if labelsErr != nil {
		slog.WarnContext(ctx, "failed to fetch labels", "error", labelsErr)
	}
	writeLabelsAudit(&b, labels)

	activeMilestones, _, activeErr := client.GL().Milestones.ListMilestones(projectID, &gl.ListMilestonesOptions{
		State:   new("active"),
		PerPage: maxListItems,
	}, gl.WithContext(ctx))
	warnFetch(ctx, "active milestones", activeErr)
	closedMilestones, _, closedErr := client.GL().Milestones.ListMilestones(projectID, &gl.ListMilestonesOptions{
		State:   new("closed"),
		PerPage: maxListItems,
	}, gl.WithContext(ctx))
	warnFetch(ctx, "closed milestones", closedErr)
	writeMilestonesAudit(&b, activeMilestones, closedMilestones)

	issueTemplates, _, issueTPLErr := client.GL().ProjectTemplates.ListTemplates(projectID, "issues", &gl.ListProjectTemplatesOptions{
		PerPage: maxListItems,
	}, gl.WithContext(ctx))
	if issueTPLErr != nil {
		slog.DebugContext(ctx, "issue templates not available", "error", issueTPLErr)
	}
	mrTemplates, _, mrTPLErr := client.GL().ProjectTemplates.ListTemplates(projectID, "merge_requests", &gl.ListProjectTemplatesOptions{
		PerPage: maxListItems,
	}, gl.WithContext(ctx))
	if mrTPLErr != nil {
		slog.DebugContext(ctx, "MR templates not available", "error", mrTPLErr)
	}
	writeTemplatesAudit(&b, issueTemplates, mrTemplates)

	writeClosingRule(&b, "Please analyze the workflow configuration, identify gaps (labels without descriptions, "+
		"milestones without due dates, missing templates, missing priority/severity labels), "+
		"and suggest improvements for better project organization and contributor experience.")

	return promptResult(b.String()), nil
}

// writeLabelsAudit writes the labels audit section.
func writeLabelsAudit(b *strings.Builder, labels []*gl.Label) {
	b.WriteString("## Labels\n\n")
	if len(labels) == 0 {
		b.WriteString(toolutil.EmojiWarning + " **No labels configured.** Labels help categorize issues and MRs.\n\n")
		return
	}
	labelsNoDesc := 0
	for _, l := range labels {
		if l.Description == "" {
			labelsNoDesc++
		}
	}
	fmt.Fprintf(b, "**Total:** %d | **Without description:** %d\n\n", len(labels), labelsNoDesc)
	b.WriteString("| Label | Color | Description | Open Issues | Open MRs |\n")
	b.WriteString("|-------|-------|-------------|-------------|----------|\n")
	for _, l := range labels {
		desc := l.Description
		if desc == "" {
			desc = toolutil.EmojiWarning + " _missing_"
		}
		fmt.Fprintf(b, "| %s | %s | %s | %d | %d |\n",
			mdInline(l.Name), mdInline(l.Color), mdInline(desc), l.OpenIssuesCount, l.OpenMergeRequestsCount)
	}
	b.WriteString("\n")
}

// writeMilestonesAudit writes the milestones audit section.
func writeMilestonesAudit(b *strings.Builder, active, closed []*gl.Milestone) {
	b.WriteString("## Milestones\n\n")
	total := len(active) + len(closed)
	if total == 0 {
		b.WriteString(toolutil.EmojiWarning + " **No milestones configured.** Milestones help track release progress.\n\n")
		return
	}
	fmt.Fprintf(b, "**Active:** %d | **Closed:** %d | **Total:** %d\n\n", len(active), len(closed), total)
	if len(active) > 0 {
		b.WriteString("### Active Milestones\n\n")
		b.WriteString("| Milestone | Due Date | Expired |\n|-----------|----------|--------|\n")
		for _, m := range active {
			due := toolutil.EmojiWarning + " _not set_"
			expired := "-"
			if m.DueDate != nil {
				due = m.DueDate.String()
				if m.Expired != nil && *m.Expired {
					expired = toolutil.EmojiWarning + " Yes"
				} else {
					expired = "No"
				}
			}
			fmt.Fprintf(b, "| %s | %s | %s |\n", mdInline(m.Title), due, expired)
		}
		b.WriteString("\n")
	}
}

// writeTemplatesAudit writes the templates audit section.
func writeTemplatesAudit(b *strings.Builder, issueTPL, mrTPL []*gl.ProjectTemplate) {
	b.WriteString("## Templates\n\n")
	b.WriteString("| Type | Count |\n|------|-------|\n")
	fmt.Fprintf(b, "| Issue templates | %d |\n", len(issueTPL))
	fmt.Fprintf(b, "| MR templates | %d |\n", len(mrTPL))
	b.WriteString("\n")

	if len(issueTPL) == 0 && len(mrTPL) == 0 {
		b.WriteString(toolutil.EmojiWarning + " **No templates found.** Templates ensure consistent issue/MR creation.\n\n")
		return
	}
	if len(issueTPL) > 0 {
		b.WriteString("### Issue Templates\n\n")
		for _, t := range issueTPL {
			fmt.Fprintf(b, "- %s\n", mdInline(t.Name))
		}
		b.WriteString("\n")
	}
	if len(mrTPL) > 0 {
		b.WriteString("### MR Templates\n\n")
		for _, t := range mrTPL {
			fmt.Fprintf(b, "- %s\n", mdInline(t.Name))
		}
		b.WriteString("\n")
	}
}

// audit_project_full.

// registerAuditProjectFullPrompt registers the audit_project_full prompt.
func registerAuditProjectFullPrompt(server promptAdder, client *gitlabclient.Client) {
	addPrompt(server, &mcp.Prompt{
		Name:  "audit_project_full",
		Title: toolutil.TitleFromName("audit_project_full"),
		Description: "Audit a GitLab project in one report: a quick scorecard, then settings, branch protection, " +
			"access management, labels, active milestones, templates, webhooks, and what the instance's license adds to them, up to 100 per list. " +
			"Use this for a complete project health assessment with actionable recommendations.",
		Icons: toolutil.IconSecurity,
		Arguments: []*mcp.PromptArgument{
			projectIDArg(),
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return handleAuditProjectFull(ctx, client.For(ctx), req)
	})
}

// handleAuditProjectFull handles handle audit project full and returns [*mcp.GetPromptResult].
func handleAuditProjectFull(ctx context.Context, client *gitlabclient.Client, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	projectID := req.Params.Arguments[argProjectID]
	if projectID == "" {
		return nil, toolutil.InvalidParams(fmt.Errorf("audit_project_full: %s is required", argProjectID))
	}

	// Fetch all data in sequence (could be parallelized but keeping simple)
	project, _, err := client.GL().Projects.GetProject(projectID, &gl.GetProjectOptions{
		Statistics: new(true),
	}, gl.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("audit_project_full: failed to get project: %w", err)
	}

	s := scorecardData{project: project, licensed: client.Build().TierOn(client.Tier()).IsEnterprise()}

	// The custom role names of the access levels are read off the captured
	// answer, as the protected branch tools read them, since client-go does
	// not model member_role_name. An answer whose
	// names do not decode leaves the section unread, as a failed call does.
	branchCtx, branchCapture := gitlabclient.WithResponseCapture(ctx)
	s.branches, _, s.branchesErr = client.GL().ProtectedBranches.ListProtectedBranches(projectID, &gl.ListProtectedBranchesOptions{
		PerPage: maxListItems,
	}, gl.WithContext(branchCtx))
	if s.branchesErr == nil {
		s.branchExtras, s.branchesErr = toolutil.CapturedProtectedBranches(branchCapture, len(s.branches))
	}

	s.members, _, s.membersErr = client.GL().ProjectMembers.ListAllProjectMembers(projectID, &gl.ListProjectMembersOptions{
		PerPage: maxListItems,
	}, gl.WithContext(ctx))

	s.labels, _, s.labelsErr = client.GL().Labels.ListLabels(projectID, &gl.ListLabelsOptions{
		PerPage: maxListItems,
	}, gl.WithContext(ctx))

	s.milestones, _, s.milestonesErr = client.GL().Milestones.ListMilestones(projectID, &gl.ListMilestonesOptions{
		State:   new("active"),
		PerPage: maxListItems,
	}, gl.WithContext(ctx))

	s.issueTPL, _, s.issueTPLErr = client.GL().ProjectTemplates.ListTemplates(projectID, "issues", &gl.ListProjectTemplatesOptions{
		PerPage: maxListItems,
	}, gl.WithContext(ctx))

	s.mrTPL, _, s.mrTPLErr = client.GL().ProjectTemplates.ListTemplates(projectID, "merge_requests", &gl.ListProjectTemplatesOptions{
		PerPage: maxListItems,
	}, gl.WithContext(ctx))

	if s.licensed {
		s.pushRule, _, s.pushRuleErr = client.GL().Projects.GetProjectPushRules(projectID, gl.WithContext(ctx))
		// GitLab answers 404 here for a project whose own plan has no push
		// rules (check_project_feature_available!), and a project with none
		// configured with a null. On GitLab.com that plan is the one of the
		// project's top-level group, while the session is served at the
		// highest the caller has. A plan without push rules has no code owner
		// approval either.
		s.licensed = !toolutil.IsHTTPStatus(s.pushRuleErr, http.StatusNotFound)
	}

	s.webhooks, _, s.webhooksErr = client.GL().Projects.ListProjectHooks(projectID, &gl.ListProjectHooksOptions{
		PerPage: maxListItems,
	}, gl.WithContext(ctx))

	logUnreadAuditSections(ctx, s)

	var b strings.Builder
	fmt.Fprintf(&b, "# Full Project Audit: %s\n\n", mdHeading(project.PathWithNamespace))

	writeFullScorecard(&b, s)
	writeFullSettingsSection(&b, project)
	writeFullBranchSection(&b, s)
	writeFullAccessSection(&b, s.members, project.SharedWithGroups, s.membersErr)
	writeFullLabelsSection(&b, s.labels, s.labelsErr)
	writeFullMilestonesSection(&b, s.milestones, s.milestonesErr)
	writeFullTemplatesSection(&b, s.issueTPL, s.mrTPL, s.issueTPLErr, s.mrTPLErr)
	writeFullWebhooksSection(&b, s.webhooks, s.webhooksErr)
	if s.licensed {
		writeFullPushRulesSection(&b, s.pushRule, s.pushRuleErr)
	}

	writeClosingRule(&b, "Please provide a comprehensive assessment of this project's configuration health. "+
		"For each section, identify issues ranked by severity (critical/important/suggestion) and provide "+
		"specific, actionable recommendations. Focus on security, compliance, and developer experience. "+
		"A section marked \"could not be read\" was not audited: say so rather than scoring it.")

	return promptResult(b.String()), nil
}

// scorecardData holds every section's data for the full audit, and the error,
// if any, that stopped it being read.
//
// The errors are carried because this report answers every question it asks of
// GitLab whatever comes back. Each list used to be taken with its error
// discarded, so a call that failed produced an empty slice and the empty slice
// produced a verdict: a project whose protected branches could not be read
// scored "default branch not protected", and one whose labels could not be
// read reported no label missing a description. Every one of those is a
// finding about the project, taken from an answer nobody got.
type scorecardData struct {
	project *gl.Project

	// licensed is whether the instance is served at Premium or Ultimate and
	// the project's own plan has what that adds. Push rules and the code owner
	// approval of a protected branch are features of those licenses
	// (ee/app/models/gitlab_subscriptions/features.rb) and registration
	// features open neither, so the report asks no other instance for push
	// rules, and names neither of them where the license or the plan lacks
	// them.
	licensed bool

	branches     []*gl.ProtectedBranch
	branchExtras []toolutil.ProtectedBranchExtra
	branchesErr  error

	members    []*gl.ProjectMember
	membersErr error

	pushRule    *gl.ProjectPushRules
	pushRuleErr error

	labels    []*gl.Label
	labelsErr error

	milestones    []*gl.Milestone
	milestonesErr error

	issueTPL    []*gl.ProjectTemplate
	issueTPLErr error

	mrTPL    []*gl.ProjectTemplate
	mrTPLErr error

	webhooks    []*gl.ProjectHook
	webhooksErr error
}

// unreadSection is what a scorecard row and a section heading say instead of a
// verdict when the call behind them failed.
//
// It is one literal, U+2753 being [toolutil.EmojiQuestion], rather than that
// constant joined to the words: a constant expression has no statement a test
// can cover, and a mutation tool reports its operator as not covered.
// TestUnreadSection_OpensWithTheQuestionEmoji holds the two to each other.
const unreadSection = "❓ could not be read"

// logUnreadAuditSections records, once per failed call, why a section of the
// full audit carries no verdict. The message says so; the cause belongs in the
// log rather than in a prompt a model reads as instructions.
func logUnreadAuditSections(ctx context.Context, s scorecardData) {
	for section, err := range map[string]error{
		"protected branches":      s.branchesErr,
		"members":                 s.membersErr,
		"push rules":              s.pushRuleErr,
		"labels":                  s.labelsErr,
		"milestones":              s.milestonesErr,
		"issue templates":         s.issueTPLErr,
		"merge request templates": s.mrTPLErr,
		"webhooks":                s.webhooksErr,
	} {
		if err != nil {
			slog.DebugContext(ctx, "full audit section not available", "section", section, "error", err)
		}
	}
}

// auditVerdict renders a scorecard verdict, or [unreadSection] when the call
// that would have answered it failed. An empty answer to a question nobody got
// to ask is not a "no".
func auditVerdict(ok bool, err error) string {
	if err != nil {
		return unreadSection
	}
	return toolutil.BoolEmoji(ok)
}

// writeFullScorecard writes the quick scorecard section of the full audit.
func writeFullScorecard(b *strings.Builder, s scorecardData) {
	b.WriteString("## Quick Scorecard\n\n")
	b.WriteString("| Area | Status |\n|------|--------|\n")
	fmt.Fprintf(b, "| Default branch protected | %s |\n", auditVerdict(isDefaultBranchProtected(s.branches, s.project.DefaultBranch), s.branchesErr))
	fmt.Fprintf(b, "| Pipeline required for merge | %s |\n", toolutil.BoolEmoji(s.project.OnlyAllowMergeIfPipelineSucceeds))
	fmt.Fprintf(b, "| Discussions must be resolved | %s |\n", toolutil.BoolEmoji(s.project.OnlyAllowMergeIfAllDiscussionsAreResolved))
	if s.licensed {
		hasPushRules := s.pushRule != nil && (s.pushRule.CommitMessageRegex != "" || s.pushRule.PreventSecrets || s.pushRule.MemberCheck)
		fmt.Fprintf(b, "| Push rules configured | %s |\n", auditVerdict(hasPushRules, s.pushRuleErr))
	}
	fmt.Fprintf(b, "| Labels configured | %s |\n", auditVerdict(len(s.labels) > 0, s.labelsErr))
	fmt.Fprintf(b, "| Active milestones | %s |\n", auditVerdict(len(s.milestones) > 0, s.milestonesErr))
	fmt.Fprintf(b, "| Issue templates | %s |\n", auditVerdict(len(s.issueTPL) > 0, s.issueTPLErr))
	fmt.Fprintf(b, "| MR templates | %s |\n", auditVerdict(len(s.mrTPL) > 0, s.mrTPLErr))
	fmt.Fprintf(b, "| Webhooks configured | %s |\n", auditVerdict(len(s.webhooks) > 0, s.webhooksErr))
	b.WriteString("\n")
}

// writeFullSettingsSection writes the project settings section of the full audit.
func writeFullSettingsSection(b *strings.Builder, project *gl.Project) {
	b.WriteString("## 1. Project Settings\n\n")
	b.WriteString(settingValueTableHeader)
	fmt.Fprintf(b, "| Visibility | %s |\n", mdInline(string(project.Visibility)))
	fmt.Fprintf(b, "| Default branch | %s |\n", mdInline(emptyDash(project.DefaultBranch)))
	fmt.Fprintf(b, "| Merge method | %s |\n", mdInline(emptyDash(string(project.MergeMethod))))
	fmt.Fprintf(b, "| Squash option | %s |\n", mdInline(emptyDash(string(project.SquashOption))))
	fmt.Fprintf(b, "| Pipeline required | %s |\n", toolutil.BoolEmoji(project.OnlyAllowMergeIfPipelineSucceeds))
	fmt.Fprintf(b, "| All discussions resolved | %s |\n", toolutil.BoolEmoji(project.OnlyAllowMergeIfAllDiscussionsAreResolved))
	fmt.Fprintf(b, "| Remove source branch | %s |\n", toolutil.BoolEmoji(project.RemoveSourceBranchAfterMerge))
	fmt.Fprintf(b, "| CI config path | %s |\n", mdInline(emptyDash(project.CIConfigPath)))
	b.WriteString("\n")
}

// writeFullBranchSection writes the branch protection section of the full
// audit, each branch's access levels with the custom role names its extras
// hold for it at the same index. The Code Owners column is there where the
// license has the approval, and where GitLab answered that a branch takes it,
// which it does only under such a license.
func writeFullBranchSection(b *strings.Builder, s scorecardData) {
	b.WriteString("## 2. Branch Protection\n\n")
	if s.branchesErr != nil {
		b.WriteString(unreadSection + ".\n\n")
		return
	}
	fmt.Fprintf(b, "**Protected branches:** %d\n\n", len(s.branches))
	if len(s.branches) == 0 {
		return
	}
	codeOwners := s.licensed || slices.ContainsFunc(s.branches, func(pb *gl.ProtectedBranch) bool { return pb.CodeOwnerApprovalRequired })
	header, rule := "| Branch | Push Access | Merge Access | Force Push |", "|--------|-----------|-------------|-----------|"
	if codeOwners {
		header += " Code Owners |"
		rule += "------------|"
	}
	b.WriteString(header + "\n" + rule + "\n")
	for i, pb := range s.branches {
		extra := protectedBranchExtraAt(s.branchExtras, i)
		push := formatAccessLevels(pb.PushAccessLevels, extra.PushAccessLevels)
		merge := formatAccessLevels(pb.MergeAccessLevels, extra.MergeAccessLevels)
		fmt.Fprintf(b, "| %s | %s | %s | %s |", mdInline(pb.Name), push, merge, toolutil.BoolEmoji(pb.AllowForcePush))
		if codeOwners {
			fmt.Fprintf(b, " %s |", toolutil.BoolEmoji(pb.CodeOwnerApprovalRequired))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

// writeFullAccessSection writes the access & members section of the full audit.
func writeFullAccessSection(b *strings.Builder, members []*gl.ProjectMember, groups []gl.ProjectSharedWithGroup, fetchErr error) {
	b.WriteString("## 3. Access & Members\n\n")
	if fetchErr != nil {
		b.WriteString("**Members:** " + unreadSection + ".\n\n")
	} else {
		fmt.Fprintf(b, "**Total members:** %d\n\n", len(members))
	}
	if fetchErr == nil && len(members) > 0 {
		accessCounts := make(map[string]int)
		for _, m := range members {
			accessCounts[toolutil.AccessLevelDescription(m.AccessLevel)]++
		}
		b.WriteString("| Access Level | Count |\n|-------------|-------|\n")
		for _, level := range []string{"Owner", "Maintainer", "Developer", "Reporter", "Guest"} {
			if c, ok := accessCounts[level]; ok {
				fmt.Fprintf(b, "| %s | %d |\n", level, c)
			}
		}
		b.WriteString("\n")
	}
	if len(groups) > 0 {
		fmt.Fprintf(b, "**Shared with %d group(s):** ", len(groups))
		groupNames := make([]string, 0, len(groups))
		for _, sg := range groups {
			groupNames = append(groupNames, fmt.Sprintf("%s (%s)", mdInline(sg.GroupName), toolutil.AccessLevelDescription(gl.AccessLevelValue(sg.GroupAccessLevel))))
		}
		b.WriteString(strings.Join(groupNames, ", ") + "\n\n")
	}
}

// writeFullLabelsSection writes the labels section of the full audit.
func writeFullLabelsSection(b *strings.Builder, labels []*gl.Label, fetchErr error) {
	b.WriteString("## 4. Labels\n\n")
	if fetchErr != nil {
		b.WriteString(unreadSection + ".\n\n")
		return
	}
	fmt.Fprintf(b, "**Total:** %d\n", len(labels))
	// No `len(labels) > 0` around this: an empty list counts nothing and the
	// `noDesc > 0` below already withholds the line, so the outer guard decided
	// nothing a reader or a test could observe.
	noDesc := 0
	for _, l := range labels {
		if l.Description == "" {
			noDesc++
		}
	}
	if noDesc > 0 {
		fmt.Fprintf(b, toolutil.EmojiWarning+" **%d label(s) without description**\n", noDesc)
	}
	b.WriteString("\n")
}

// writeFullMilestonesSection writes the milestones section of the full audit.
func writeFullMilestonesSection(b *strings.Builder, active []*gl.Milestone, fetchErr error) {
	b.WriteString("## 5. Milestones\n\n")
	if fetchErr != nil {
		b.WriteString(unreadSection + ".\n\n")
		return
	}
	fmt.Fprintf(b, "**Active:** %d\n", len(active))
	for _, m := range active {
		due := "no due date"
		if m.DueDate != nil {
			due = "due " + m.DueDate.String()
		}
		fmt.Fprintf(b, "- %s (%s)\n", mdInline(m.Title), due)
	}
	b.WriteString("\n")
}

// writeFullTemplatesSection writes the templates section of the full audit.
// The two template kinds are separate calls, so one can be readable while the
// other is not and the section says which.
func writeFullTemplatesSection(b *strings.Builder, issueTPL, mrTPL []*gl.ProjectTemplate, issueErr, mrErr error) {
	b.WriteString("## 6. Templates\n\n")
	fmt.Fprintf(b, "**Issue templates:** %s | **MR templates:** %s\n\n",
		templateCount(issueTPL, issueErr), templateCount(mrTPL, mrErr))
}

// templateCount renders how many templates of one kind there are, or that the
// call asking never answered.
func templateCount(templates []*gl.ProjectTemplate, fetchErr error) string {
	if fetchErr != nil {
		return unreadSection
	}
	return strconv.Itoa(len(templates))
}

// writeFullWebhooksSection writes the webhooks section of the full audit.
func writeFullWebhooksSection(b *strings.Builder, webhooks []*gl.ProjectHook, fetchErr error) {
	b.WriteString("## 7. Webhooks\n\n")
	if fetchErr != nil {
		b.WriteString(unreadSection + ".\n\n")
		return
	}
	fmt.Fprintf(b, "**Configured:** %d\n", len(webhooks))
	if len(webhooks) > 0 {
		b.WriteString("\n| URL | Push | MR | Issues | SSL |\n|-----|------|-----|--------|-----|\n")
		for _, h := range webhooks {
			// Escaped outside the redaction, so no entity is cut in half.
			fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n",
				mdInline(toolutil.RedactURLToOrigin(h.URL)), toolutil.BoolEmoji(h.PushEvents), toolutil.BoolEmoji(h.MergeRequestsEvents),
				toolutil.BoolEmoji(h.IssuesEvents), toolutil.BoolEmoji(h.EnableSSLVerification))
		}
	}
	b.WriteString("\n")
}

// writeFullPushRulesSection writes the push rules section of the full audit,
// for a project whose license has them alone.
//
// A refused call and a project with no push rules are different answers and
// read differently here: the first says the section was not audited, the second
// that there is nothing to audit.
func writeFullPushRulesSection(b *strings.Builder, pushRule *gl.ProjectPushRules, fetchErr error) {
	b.WriteString("## 8. Push Rules\n\n")
	if fetchErr != nil {
		b.WriteString(unreadSection + ".\n\n")
		return
	}
	if pushRule == nil {
		b.WriteString("Push rules not configured.\n\n")
		return
	}
	b.WriteString("| Rule | Value |\n|------|-------|\n")
	fmt.Fprintf(b, "| Prevent secrets | %s |\n", toolutil.BoolEmoji(pushRule.PreventSecrets))
	fmt.Fprintf(b, "| Member check | %s |\n", toolutil.BoolEmoji(pushRule.MemberCheck))
	fmt.Fprintf(b, "| Commit message regex | %s |\n", mdInline(emptyDash(pushRule.CommitMessageRegex)))
	fmt.Fprintf(b, "| Branch name regex | %s |\n", mdInline(emptyDash(pushRule.BranchNameRegex)))
	fmt.Fprintf(b, "| Author email regex | %s |\n", mdInline(emptyDash(pushRule.AuthorEmailRegex)))
	b.WriteString("\n")
}

// formatAccessLevels formats a slice of BranchAccessDescription for compact
// display: a role grant by its role's name, and a grant to one user, group or
// custom member role by that principal beside the level, as
// [formatBranchAccessLevel] writes it, since the level alone would read as a
// grant to everyone who holds that role. extras holds the custom role names
// captured for the levels, at the same index.
func formatAccessLevels(levels []*gl.BranchAccessDescription, extras []toolutil.ProtectedRefAccessExtra) string {
	if len(levels) == 0 {
		return "-"
	}
	var parts []string
	for i, al := range levels {
		parts = append(parts, formatBranchAccessLevel(al, toolutil.MemberRoleNameAt(extras, i)))
	}
	return strings.Join(parts, ", ")
}

// protectedBranchExtraAt returns the captured extra of the branch at index i,
// and the zero extra, which names no custom role, for an index extras does not
// hold.
func protectedBranchExtraAt(extras []toolutil.ProtectedBranchExtra, i int) toolutil.ProtectedBranchExtra {
	if i < 0 || i >= len(extras) {
		return toolutil.ProtectedBranchExtra{}
	}
	return extras[i]
}

// emptyDash returns "-" for empty strings.
func emptyDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
