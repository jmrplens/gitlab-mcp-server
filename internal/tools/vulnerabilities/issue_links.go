// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two routes of a vulnerability's issue links, with the vulnerability's
// numeric ID in their first segment and the link's ID in the second's last.
// GitLab's Enterprise Edition mounts them (ee/lib/api/vulnerability_issue_links.rb)
// and client-go models none of them, so every request is built here.
const (
	issueLinksPathFormat = "vulnerabilities/%d/issue_links"
	issueLinkPathFormat  = "vulnerabilities/%d/issue_links/%d"
)

// paramVulnerabilityID is the input every REST vulnerability action names
// its vulnerability with.
const paramVulnerabilityID = "vulnerability_id"

// The hints a refused issue link request carries. GitLab answers 404 for a
// vulnerability the caller may not read as for one that does not exist, and
// 403 when the caller may read it and may not link issues to it.
const (
	issueLinksNotFoundHint = "verify vulnerability_id with vulnerability.list; GitLab answers 404 for a vulnerability the caller cannot read, which needs the Developer role on its project and an Ultimate license"
	issueLinkCreateHint    = "linking an issue needs the Developer role on the vulnerability's project; verify target_issue_iid with issue.get in target_project_id (the vulnerability's own project when omitted), and GitLab answers 422 for an issue already linked with that link_type"
	issueLinkDeleteHint    = "verify issue_link_id with vulnerability.issue_link_list (the vulnerability_link_id of each issue); removing a link needs the Developer role on the vulnerability's project"
)

// vulnerabilityRESTID reads the vulnerability a REST action names, which
// GitLab's REST routes take as its numeric ID. The GraphQL actions of this
// package answer the global ID (gid://gitlab/Vulnerability/42), so that
// spelling is accepted too and its number sent. Nothing is sent for a value
// that is neither.
func vulnerabilityRESTID(op string, raw toolutil.StringOrInt) (int64, error) {
	value := strings.TrimSpace(string(raw))
	if value == "" {
		return 0, toolutil.ErrRequiredString(op, paramVulnerabilityID)
	}
	if strings.HasPrefix(value, "gid://") {
		typeName, id, err := toolutil.ParseGID(value)
		if err != nil || typeName != "Vulnerability" || id <= 0 {
			return 0, fmt.Errorf("%s: vulnerability_id %q is not a vulnerability's global ID (gid://gitlab/Vulnerability/<id>) nor a numeric ID", op, value)
		}
		return id, nil
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%s: vulnerability_id %q is not a positive numeric ID nor a vulnerability's global ID (gid://gitlab/Vulnerability/<id>)", op, value)
	}
	return id, nil
}

// IssueLinkListInput names the vulnerability whose related issues are listed.
type IssueLinkListInput struct {
	VulnerabilityID toolutil.StringOrInt `json:"vulnerability_id" jsonschema:"Numeric ID of the vulnerability, or its global ID (gid://gitlab/Vulnerability/42) as vulnerability.list and vulnerability.get answer it,required"`
}

// IssueLinkCreateInput names the vulnerability and the issue to relate to it.
type IssueLinkCreateInput struct {
	VulnerabilityID toolutil.StringOrInt `json:"vulnerability_id"            jsonschema:"Numeric ID of the vulnerability, or its global ID (gid://gitlab/Vulnerability/42) as vulnerability.list and vulnerability.get answer it,required"`
	TargetIssueIID  int64                `json:"target_issue_iid"            jsonschema:"Internal ID (IID) of the issue to relate to the vulnerability,required"`
	TargetProjectID toolutil.StringOrInt `json:"target_project_id,omitempty" jsonschema:"ID or URL-encoded path of the project the issue belongs to. GitLab uses the vulnerability's own project when omitted"`
	LinkType        string               `json:"link_type,omitempty"         jsonschema:"Kind of link: related (GitLab's default) or created, which says the issue was created for the vulnerability"`
}

// IssueLinkDeleteInput names the link to remove.
type IssueLinkDeleteInput struct {
	VulnerabilityID toolutil.StringOrInt `json:"vulnerability_id" jsonschema:"Numeric ID of the vulnerability, or its global ID (gid://gitlab/Vulnerability/42) as vulnerability.list and vulnerability.get answer it,required"`
	IssueLinkID     int64                `json:"issue_link_id"    jsonschema:"ID of the vulnerability-issue link, the vulnerability_link_id vulnerability.issue_link_list answers for each issue,required"`
}

// RelatedIssueOutput is one issue related to a vulnerability, as GitLab's
// API::Entities::VulnerabilityRelatedIssue exposes it: the issue, and the ID
// and kind of the link that relates it.
type RelatedIssueOutput struct {
	ID                    int64    `json:"id"`
	IID                   int64    `json:"iid"`
	ProjectID             int64    `json:"project_id"`
	Title                 string   `json:"title"`
	Description           string   `json:"description,omitempty"`
	State                 string   `json:"state"`
	IssueType             string   `json:"issue_type,omitempty"`
	Confidential          bool     `json:"confidential"`
	Labels                []string `json:"labels,omitempty"`
	Author                string   `json:"author,omitempty"`
	Assignees             []string `json:"assignees,omitempty"`
	Milestone             string   `json:"milestone,omitempty"`
	Weight                *int64   `json:"weight,omitempty"`
	DueDate               string   `json:"due_date,omitempty"`
	CreatedAt             string   `json:"created_at,omitempty"`
	UpdatedAt             string   `json:"updated_at,omitempty"`
	ClosedAt              string   `json:"closed_at,omitempty"`
	WebURL                string   `json:"web_url,omitempty"`
	VulnerabilityLinkID   int64    `json:"vulnerability_link_id"`
	VulnerabilityLinkType string   `json:"vulnerability_link_type"`
}

// IssueLinkListOutput is every issue related to one vulnerability that the
// caller can read. GitLab answers them in one array and pages none of them,
// so the output carries no pagination.
type IssueLinkListOutput struct {
	toolutil.HintableOutput
	VulnerabilityID int64                `json:"vulnerability_id"`
	Issues          []RelatedIssueOutput `json:"issues"`
}

// LinkedVulnerabilityOutput is the vulnerability end of a link, as GitLab's
// API::Entities::Vulnerability exposes it, the fields a link's reader needs.
type LinkedVulnerabilityOutput struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	State      string `json:"state"`
	Severity   string `json:"severity"`
	ReportType string `json:"report_type,omitempty"`
}

// LinkedIssueOutput is the issue end of a link, as GitLab's
// API::Entities::IssueBasic exposes it, the fields a link's reader needs.
type LinkedIssueOutput struct {
	ID        int64  `json:"id"`
	IID       int64  `json:"iid"`
	ProjectID int64  `json:"project_id"`
	Title     string `json:"title"`
	State     string `json:"state"`
	WebURL    string `json:"web_url,omitempty"`
}

// IssueLinkOutput is one vulnerability-issue link, as GitLab's
// API::Entities::VulnerabilityIssueLink exposes it: the link created or
// removed, with both of its ends.
type IssueLinkOutput struct {
	toolutil.HintableOutput
	ID            int64                      `json:"id"`
	LinkType      string                     `json:"link_type"`
	Vulnerability *LinkedVulnerabilityOutput `json:"vulnerability,omitempty"`
	Issue         *LinkedIssueOutput         `json:"issue,omitempty"`
}

// relatedIssueAPI decodes the VulnerabilityRelatedIssue entity.
type relatedIssueAPI struct {
	ID                    int64           `json:"id"`
	IID                   int64           `json:"iid"`
	ProjectID             int64           `json:"project_id"`
	Title                 string          `json:"title"`
	Description           string          `json:"description"`
	State                 string          `json:"state"`
	IssueType             string          `json:"issue_type"`
	Confidential          bool            `json:"confidential"`
	Labels                []string        `json:"labels"`
	Author                *gl.BasicUser   `json:"author"`
	Assignees             []*gl.BasicUser `json:"assignees"`
	Milestone             *gl.Milestone   `json:"milestone"`
	Weight                *int64          `json:"weight"`
	DueDate               string          `json:"due_date"`
	CreatedAt             *time.Time      `json:"created_at"`
	UpdatedAt             *time.Time      `json:"updated_at"`
	ClosedAt              *time.Time      `json:"closed_at"`
	WebURL                string          `json:"web_url"`
	VulnerabilityLinkID   int64           `json:"vulnerability_link_id"`
	VulnerabilityLinkType string          `json:"vulnerability_link_type"`
}

// issueLinkAPI decodes the VulnerabilityIssueLink entity.
type issueLinkAPI struct {
	ID            int64 `json:"id"`
	Vulnerability *struct {
		ID         int64  `json:"id"`
		Title      string `json:"title"`
		State      string `json:"state"`
		Severity   string `json:"severity"`
		ReportType string `json:"report_type"`
	} `json:"vulnerability"`
	Issue *struct {
		ID        int64  `json:"id"`
		IID       int64  `json:"iid"`
		ProjectID int64  `json:"project_id"`
		Title     string `json:"title"`
		State     string `json:"state"`
		WebURL    string `json:"web_url"`
	} `json:"issue"`
	LinkType string `json:"link_type"`
}

// issueLinkCreateBody is the POST body of a link: the issue and, each only
// when the caller set it, its project and the link's kind.
type issueLinkCreateBody struct {
	TargetIssueIID  int64  `json:"target_issue_iid"`
	TargetProjectID string `json:"target_project_id,omitempty"`
	LinkType        string `json:"link_type,omitempty"`
}

// formatRESTTime renders a timestamp GitLab sent, and nothing for one it did
// not.
func formatRESTTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// usernames lists the usernames of the users GitLab sent, skipping a null.
func usernames(users []*gl.BasicUser) []string {
	out := make([]string, 0, len(users))
	for _, u := range users {
		if u != nil && u.Username != "" {
			out = append(out, u.Username)
		}
	}
	return out
}

// relatedIssueOutput maps the decoded entity onto the output.
func relatedIssueOutput(issue relatedIssueAPI) RelatedIssueOutput {
	out := RelatedIssueOutput{
		ID:                    issue.ID,
		IID:                   issue.IID,
		ProjectID:             issue.ProjectID,
		Title:                 issue.Title,
		Description:           issue.Description,
		State:                 issue.State,
		IssueType:             issue.IssueType,
		Confidential:          issue.Confidential,
		Labels:                issue.Labels,
		Assignees:             usernames(issue.Assignees),
		Weight:                issue.Weight,
		DueDate:               issue.DueDate,
		CreatedAt:             formatRESTTime(issue.CreatedAt),
		UpdatedAt:             formatRESTTime(issue.UpdatedAt),
		ClosedAt:              formatRESTTime(issue.ClosedAt),
		WebURL:                issue.WebURL,
		VulnerabilityLinkID:   issue.VulnerabilityLinkID,
		VulnerabilityLinkType: issue.VulnerabilityLinkType,
	}
	if issue.Author != nil {
		out.Author = issue.Author.Username
	}
	if issue.Milestone != nil {
		out.Milestone = issue.Milestone.Title
	}
	if len(out.Assignees) == 0 {
		out.Assignees = nil
	}
	return out
}

// issueLinkOutput maps the decoded entity onto the output.
func issueLinkOutput(link *issueLinkAPI) IssueLinkOutput {
	out := IssueLinkOutput{ID: link.ID, LinkType: link.LinkType}
	if v := link.Vulnerability; v != nil {
		out.Vulnerability = &LinkedVulnerabilityOutput{ID: v.ID, Title: v.Title, State: v.State, Severity: v.Severity, ReportType: v.ReportType}
	}
	if i := link.Issue; i != nil {
		out.Issue = &LinkedIssueOutput{ID: i.ID, IID: i.IID, ProjectID: i.ProjectID, Title: i.Title, State: i.State, WebURL: i.WebURL}
	}
	return out
}

// ListIssueLinks lists the issues related to a vulnerability, through GET
// /vulnerabilities/:id/issue_links. GitLab leaves out an issue the caller
// cannot read.
func ListIssueLinks(ctx context.Context, client *gitlabclient.Client, input IssueLinkListInput) (IssueLinkListOutput, error) {
	const op = "vulnerability_issue_link_list"
	if err := ctx.Err(); err != nil {
		return IssueLinkListOutput{}, err
	}
	id, err := vulnerabilityRESTID(op, input.VulnerabilityID)
	if err != nil {
		return IssueLinkListOutput{}, err
	}
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(issueLinksPathFormat, id), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return IssueLinkListOutput{}, toolutil.WrapErr(op, err)
	}
	var issues []relatedIssueAPI
	if _, err = client.GL().Do(req, &issues); err != nil {
		return IssueLinkListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, issueLinksNotFoundHint)
	}
	out := IssueLinkListOutput{VulnerabilityID: id, Issues: make([]RelatedIssueOutput, 0, len(issues))}
	for _, issue := range issues {
		out.Issues = append(out.Issues, relatedIssueOutput(issue))
	}
	return out, nil
}

// CreateIssueLink relates an issue to a vulnerability, through POST
// /vulnerabilities/:id/issue_links.
func CreateIssueLink(ctx context.Context, client *gitlabclient.Client, input IssueLinkCreateInput) (IssueLinkOutput, error) {
	const op = "vulnerability_issue_link_create"
	if err := ctx.Err(); err != nil {
		return IssueLinkOutput{}, err
	}
	id, err := vulnerabilityRESTID(op, input.VulnerabilityID)
	if err != nil {
		return IssueLinkOutput{}, err
	}
	if input.TargetIssueIID <= 0 {
		return IssueLinkOutput{}, toolutil.ErrRequiredInt64(op, "target_issue_iid")
	}
	body := &issueLinkCreateBody{TargetIssueIID: input.TargetIssueIID, TargetProjectID: string(input.TargetProjectID), LinkType: input.LinkType}
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(issueLinksPathFormat, id), body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return IssueLinkOutput{}, toolutil.WrapErr(op, err)
	}
	link := new(issueLinkAPI)
	if _, err = client.GL().Do(req, link); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return IssueLinkOutput{}, toolutil.WrapErrWithHint(op, err, issueLinkCreateHint)
		}
		return IssueLinkOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	return issueLinkOutput(link), nil
}

// DeleteIssueLink removes a link between an issue and a vulnerability,
// through DELETE /vulnerabilities/:id/issue_links/:issue_link_id. GitLab
// answers the link it removed, and the issue stays as it was.
func DeleteIssueLink(ctx context.Context, client *gitlabclient.Client, input IssueLinkDeleteInput) (IssueLinkOutput, error) {
	const op = "vulnerability_issue_link_delete"
	if err := ctx.Err(); err != nil {
		return IssueLinkOutput{}, err
	}
	id, err := vulnerabilityRESTID(op, input.VulnerabilityID)
	if err != nil {
		return IssueLinkOutput{}, err
	}
	if input.IssueLinkID <= 0 {
		return IssueLinkOutput{}, toolutil.ErrRequiredInt64(op, "issue_link_id")
	}
	req, err := client.GL().NewRequest(http.MethodDelete, fmt.Sprintf(issueLinkPathFormat, id, input.IssueLinkID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return IssueLinkOutput{}, toolutil.WrapErr(op, err)
	}
	link := new(issueLinkAPI)
	if _, err = client.GL().Do(req, link); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return IssueLinkOutput{}, toolutil.WrapErrWithHint(op, err, issueLinkDeleteHint)
		}
		return IssueLinkOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	return issueLinkOutput(link), nil
}
