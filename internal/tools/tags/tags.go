// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tags

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// CreateInput defines parameters for creating a Git tag.
type CreateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TagName   string               `json:"tag_name"   jsonschema:"Name of the tag,required"`
	Ref       string               `json:"ref"        jsonschema:"Commit SHA, branch name, or another tag to create the tag from,required"`
	Message   string               `json:"message,omitempty" jsonschema:"Creates an annotated tag with this message"`
}

// Output represents a Git tag. It mirrors the full gl.Tag payload (C-IMPORTS),
// surfacing the associated commit object and release note as nested objects.
type Output struct {
	toolutil.HintableOutput
	Name      string             `json:"name"`
	Target    string             `json:"target"`
	Message   string             `json:"message"`
	Protected bool               `json:"protected"`
	Commit    *CommitOutput      `json:"commit,omitempty"`
	Release   *ReleaseNoteOutput `json:"release,omitempty"`
	CreatedAt string             `json:"created_at,omitempty"`
}

// CommitOutput is the commit the GitLab tags API embeds in a tag as its
// `commit` object, which lib/api/entities/tag.rb renders with
// ::API::Entities::Commit: every key that entity sends, as the branch's commit
// publishes them. gl.Commit's status, project_id, stats and last_pipeline are
// not keys of that entity and are left out.
type CommitOutput struct {
	ID               string              `json:"id"`
	ShortID          string              `json:"short_id,omitempty"`
	Title            string              `json:"title,omitempty"`
	Message          string              `json:"message,omitempty"`
	AuthorName       string              `json:"author_name,omitempty"`
	AuthorEmail      string              `json:"author_email,omitempty"`
	AuthoredDate     string              `json:"authored_date,omitempty"`
	CommitterName    string              `json:"committer_name,omitempty"`
	CommitterEmail   string              `json:"committer_email,omitempty"`
	CommittedDate    string              `json:"committed_date,omitempty"`
	CreatedAt        string              `json:"created_at,omitempty"`
	ParentIDs        []string            `json:"parent_ids,omitempty"`
	WebURL           string              `json:"web_url,omitempty"`
	Trailers         map[string]string   `json:"trailers,omitempty"`
	ExtendedTrailers map[string][]string `json:"extended_trailers,omitempty"`
}

// ReleaseNoteOutput mirrors gl.ReleaseNote, the release summary embedded in a
// tag payload as its release object (C-IMPORTS).
type ReleaseNoteOutput struct {
	TagName     string `json:"tag_name"`
	Description string `json:"description"`
}

// commitToOutput maps a gl.Commit into the nested CommitOutput, or nil when the
// tag carries no commit object.
func commitToOutput(c *gl.Commit) *CommitOutput {
	if c == nil {
		return nil
	}
	out := &CommitOutput{
		ID:               c.ID,
		ShortID:          c.ShortID,
		Title:            c.Title,
		Message:          c.Message,
		AuthorName:       c.AuthorName,
		AuthorEmail:      c.AuthorEmail,
		CommitterName:    c.CommitterName,
		CommitterEmail:   c.CommitterEmail,
		ParentIDs:        c.ParentIDs,
		WebURL:           c.WebURL,
		Trailers:         c.Trailers,
		ExtendedTrailers: c.ExtendedTrailers,
	}
	if c.AuthoredDate != nil {
		out.AuthoredDate = c.AuthoredDate.Format(time.RFC3339)
	}
	if c.CommittedDate != nil {
		out.CommittedDate = c.CommittedDate.Format(time.RFC3339)
	}
	if c.CreatedAt != nil {
		out.CreatedAt = c.CreatedAt.Format(time.RFC3339)
	}
	return out
}

// releaseNoteToOutput maps a gl.ReleaseNote into the nested ReleaseNoteOutput,
// or nil when the tag has no associated release.
func releaseNoteToOutput(r *gl.ReleaseNote) *ReleaseNoteOutput {
	if r == nil {
		return nil
	}
	return &ReleaseNoteOutput{
		TagName:     r.TagName,
		Description: r.Description,
	}
}

// DeleteInput defines parameters for deleting a tag.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TagName   string               `json:"tag_name"   jsonschema:"Name of the tag to delete,required"`
}

// ListInput defines parameters for listing tags. It mirrors gl.ListTagsOptions
// (C-IMPORTS) and supports offset and keyset pagination via page_token.
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Search    string               `json:"search,omitempty" jsonschema:"Search query to filter tags by name"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Order tags by name, updated (default), or version, which sorts by semantic version number"`
	Sort      string               `json:"sort,omitempty"     jsonschema:"Sort direction (asc, desc)"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// ListOutput holds a list of tags.
type ListOutput struct {
	toolutil.HintableOutput
	Tags       []Output                  `json:"tags"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// toOutput converts a GitLab API [gl.Tag] to the MCP tool output format.
func toOutput(t *gl.Tag) Output {
	out := Output{
		Name:      t.Name,
		Target:    t.Target,
		Message:   t.Message,
		Protected: t.Protected,
		Commit:    commitToOutput(t.Commit),
		Release:   releaseNoteToOutput(t.Release),
	}
	if t.CreatedAt != nil {
		out.CreatedAt = t.CreatedAt.Format(time.RFC3339)
	}
	return out
}

// Create creates a new Git tag in the specified GitLab project.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("tagCreate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	opts := &gl.CreateTagOptions{
		TagName: new(input.TagName),
		Ref:     new(input.Ref),
	}
	if input.Message != "" {
		opts.Message = new(toolutil.NormalizeText(input.Message))
	}
	tag, _, err := client.GL().Tags.CreateTag(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		switch {
		case toolutil.ContainsAny(err, "already exists"):
			return Output{}, toolutil.WrapErrWithHint("tagCreate", err, "a tag with this name already exists. Use tag.get to view it")
		case toolutil.ContainsAny(err, "Target", "is invalid"):
			return Output{}, toolutil.WrapErrWithHint("tagCreate", err, "the ref does not exist. Use branch.list or tag.list to verify")
		default:
			return Output{}, toolutil.WrapErrWithMessage("tagCreate", err)
		}
	}
	return toOutput(tag), nil
}

// Delete removes a tag from the specified GitLab project.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("tagDelete: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	_, err := client.GL().Tags.DeleteTag(string(input.ProjectID), input.TagName, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("tagDelete", err, http.StatusForbidden,
			"deleting tags requires Maintainer or Owner role; protected tags cannot be deleted without unprotecting first")
	}
	return nil
}

// List retrieves a paginated list of tags for the specified GitLab project.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("tagList: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	opts := &gl.ListTagsOptions{}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.OrderBy != "" {
		opts.OrderBy = new(input.OrderBy)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, input.KeysetPaginationInput)
	tags, resp, err := client.GL().Tags.ListTags(string(input.ProjectID), opts, gl.WithContext(ctx), toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("tagList", err, http.StatusNotFound,
			"verify project_id with project.get")
	}
	out := make([]Output, len(tags))
	for i, t := range tags {
		out[i] = toOutput(t)
	}
	return ListOutput{Tags: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetInput defines parameters for retrieving a single tag.
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TagName   string               `json:"tag_name"   jsonschema:"Tag name to retrieve,required"`
}

// Get retrieves a single tag by name from a GitLab project.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("tagGet: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	t, _, err := client.GL().Tags.GetTag(string(input.ProjectID), input.TagName, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("tagGet", err, http.StatusNotFound,
			"verify tag_name with tag.list; tag names are case-sensitive")
	}
	return toOutput(t), nil
}

// ---------------------------------------------------------------------------
// GetTagSignature
// ---------------------------------------------------------------------------.

// SignatureInput defines parameters for retrieving the X.509 signature of a tag.
type SignatureInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TagName   string               `json:"tag_name"   jsonschema:"Tag name to retrieve signature for,required"`
}

// X509IssuerOutput represents an X.509 certificate issuer.
type X509IssuerOutput struct {
	ID                   int64  `json:"id"`
	Subject              string `json:"subject"`
	SubjectKeyIdentifier string `json:"subject_key_identifier"`
	CrlURL               string `json:"crl_url,omitempty"`
}

// X509CertificateOutput represents an X.509 certificate.
type X509CertificateOutput struct {
	ID                   int64            `json:"id"`
	Subject              string           `json:"subject"`
	SubjectKeyIdentifier string           `json:"subject_key_identifier"`
	Email                string           `json:"email"`
	SerialNumber         string           `json:"serial_number"`
	CertificateStatus    string           `json:"certificate_status"`
	X509Issuer           X509IssuerOutput `json:"x509_issuer"`
}

// SignatureOutput represents the X.509 signature of a tag.
type SignatureOutput struct {
	toolutil.HintableOutput
	SignatureType      string                `json:"signature_type"`
	VerificationStatus string                `json:"verification_status"`
	X509Certificate    X509CertificateOutput `json:"x509_certificate"`
}

// GetSignature retrieves the X.509 signature of a tag.
func GetSignature(ctx context.Context, client *gitlabclient.Client, input SignatureInput) (SignatureOutput, error) {
	if err := ctx.Err(); err != nil {
		return SignatureOutput{}, err
	}
	if input.ProjectID == "" {
		return SignatureOutput{}, errors.New("tagGetSignature: project_id is required")
	}
	if input.TagName == "" {
		return SignatureOutput{}, errors.New("tagGetSignature: tag_name is required")
	}
	sig, _, err := client.GL().Tags.GetTagSignature(string(input.ProjectID), input.TagName, gl.WithContext(ctx))
	if err != nil {
		return SignatureOutput{}, toolutil.WrapErrWithStatusHint("tagGetSignature", err, http.StatusNotFound,
			"the tag may not be signed, or verify tag_name with tag.list")
	}
	out := SignatureOutput{
		SignatureType:      sig.SignatureType,
		VerificationStatus: sig.VerificationStatus,
	}
	out.X509Certificate = X509CertificateOutput{
		ID:                   sig.X509Certificate.ID,
		Subject:              sig.X509Certificate.Subject,
		SubjectKeyIdentifier: sig.X509Certificate.SubjectKeyIdentifier,
		Email:                sig.X509Certificate.Email,
		CertificateStatus:    sig.X509Certificate.CertificateStatus,
	}
	if sig.X509Certificate.SerialNumber != nil {
		out.X509Certificate.SerialNumber = sig.X509Certificate.SerialNumber.String()
	}
	out.X509Certificate.X509Issuer = X509IssuerOutput{
		ID:                   sig.X509Certificate.X509Issuer.ID,
		Subject:              sig.X509Certificate.X509Issuer.Subject,
		SubjectKeyIdentifier: sig.X509Certificate.X509Issuer.SubjectKeyIdentifier,
		CrlURL:               sig.X509Certificate.X509Issuer.CrlURL,
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Protected Tags
// ---------------------------------------------------------------------------.

// TagAccessLevelOutput represents access level description for a protected tag.
type TagAccessLevelOutput struct {
	ID                     int64  `json:"id"`
	AccessLevel            int    `json:"access_level"`
	AccessLevelDescription string `json:"access_level_description"`
	UserID                 int64  `json:"user_id,omitempty" build:"ee"`
	GroupID                int64  `json:"group_id,omitempty" build:"ee"`
	DeployKeyID            int64  `json:"deploy_key_id,omitempty"`
}

// ProtectedTagOutput represents a protected tag. report is what a write found
// comparing the rule with what it was asked for, which the Markdown writes and
// marks the answer with. A read has none.
type ProtectedTagOutput struct {
	toolutil.HintableOutput
	Name               string                 `json:"name"`
	CreateAccessLevels []TagAccessLevelOutput `json:"create_access_levels"`

	report *toolutil.ProtectedRefReport
}

// ListProtectedTagsInput defines parameters for listing protected tags. It
// mirrors gl.ListProtectedTagsOptions (C-IMPORTS), which embeds gl.ListOptions;
// GitLab pages the protected tag list by offset alone.
type ListProtectedTagsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	toolutil.PaginationInput
}

// ListProtectedTagsOutput holds a list of protected tags.
type ListProtectedTagsOutput struct {
	toolutil.HintableOutput
	Tags       []ProtectedTagOutput      `json:"tags"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// GetProtectedTagInput defines parameters for retrieving a single protected tag.
type GetProtectedTagInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TagName   string               `json:"tag_name"   jsonschema:"Name of the protected tag,required"`
}

// ProtectTagInput defines parameters for protecting a tag.
type ProtectTagInput struct {
	ProjectID         toolutil.StringOrInt `json:"project_id"          jsonschema:"Project ID or URL-encoded path,required"`
	TagName           string               `json:"tag_name"             jsonschema:"Tag name or wildcard pattern (e.g. 'v*'),required"`
	CreateAccessLevel *int                 `json:"create_access_level,omitempty" jsonschema:"Role allowed to create the tag (0=No access, 30=Developer, 40=Maintainer, 60=Admin, not on GitLab.com). Left out: Maintainer, or only the allowed_to_create entries when any is given. Beside an entry the most permissive of the two wins"`
	AllowedToCreate   []TagPermission      `json:"allowed_to_create,omitempty"  jsonschema:"Who may create the tag, one per entry. Community Edition takes deploy keys alone, from GitLab 18.11. Enterprise Edition also takes what else the entry offers. The most permissive entry wins, so access level 0 closes nothing beside another entry"`
}

// TagPermission represents a granular permission option for protected tags.
//
// Community Edition declares deploy_key_id alone, from 18.11, and drops the
// rest (lib/api/helpers/protected_tags_helpers.rb). An Enterprise Edition instance
// takes a role without a license, and refuses a user or a group without
// Premium (doc/api/protected_tags.md).
type TagPermission struct {
	UserID      int64 `json:"user_id,omitempty"      jsonschema:"User ID allowed to create" tier:"premium"`
	GroupID     int64 `json:"group_id,omitempty"      jsonschema:"Group ID allowed to create" tier:"premium"`
	DeployKeyID int64 `json:"deploy_key_id,omitempty" jsonschema:"Deploy key ID allowed to create. The person who created the key may then create the tag as well"`
	AccessLevel *int  `json:"access_level,omitempty"  jsonschema:"Role allowed to create (0=No access, 30=Developer, 40=Maintainer, 60=Admin, not on GitLab.com)" build:"ee"`
}

// UnprotectTagInput defines parameters for unprotecting a tag.
type UnprotectTagInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TagName   string               `json:"tag_name"   jsonschema:"Name of the protected tag to unprotect,required"`
}

// protectedTagOutputFromGL converts a GitLab [gl.ProtectedTag] to our output type.
func protectedTagOutputFromGL(pt *gl.ProtectedTag) ProtectedTagOutput {
	out := ProtectedTagOutput{Name: pt.Name}
	for _, al := range pt.CreateAccessLevels {
		out.CreateAccessLevels = append(out.CreateAccessLevels, TagAccessLevelOutput{
			ID:                     al.ID,
			AccessLevel:            int(al.AccessLevel),
			AccessLevelDescription: al.AccessLevelDescription,
			UserID:                 al.UserID,
			GroupID:                al.GroupID,
			DeployKeyID:            al.DeployKeyID,
		})
	}
	return out
}

// ListProtectedTags retrieves a paginated list of protected tags for a project.
func ListProtectedTags(ctx context.Context, client *gitlabclient.Client, input ListProtectedTagsInput) (ListProtectedTagsOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListProtectedTagsOutput{}, err
	}
	if input.ProjectID == "" {
		return ListProtectedTagsOutput{}, errors.New("tagListProtected: project_id is required")
	}
	opts := &gl.ListProtectedTagsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	tags, resp, err := client.GL().ProtectedTags.ListProtectedTags(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListProtectedTagsOutput{}, toolutil.WrapErrWithStatusHint("tagListProtected", err, http.StatusNotFound,
			"verify project_id with project.get; protected tags require Maintainer or Owner role to view")
	}
	out := make([]ProtectedTagOutput, len(tags))
	for i, pt := range tags {
		out[i] = protectedTagOutputFromGL(pt)
	}
	return ListProtectedTagsOutput{Tags: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetProtectedTag retrieves a single protected tag by name.
func GetProtectedTag(ctx context.Context, client *gitlabclient.Client, input GetProtectedTagInput) (ProtectedTagOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProtectedTagOutput{}, err
	}
	if input.ProjectID == "" {
		return ProtectedTagOutput{}, errors.New("tagGetProtected: project_id is required")
	}
	if input.TagName == "" {
		return ProtectedTagOutput{}, errors.New("tagGetProtected: tag_name is required")
	}
	pt, _, err := client.GL().ProtectedTags.GetProtectedTag(string(input.ProjectID), input.TagName, gl.WithContext(ctx))
	if err != nil {
		return ProtectedTagOutput{}, toolutil.WrapErrWithStatusHint("tagGetProtected", err, http.StatusNotFound,
			"the tag may not be protected. Use tag.list_protected to verify")
	}
	return protectedTagOutputFromGL(pt), nil
}

// buildTagPermissions converts permission inputs into GitLab API permission options.
func buildTagPermissions(allowed []TagPermission) *[]*gl.TagsPermissionOptions {
	perms := make([]*gl.TagsPermissionOptions, len(allowed))
	for i, p := range allowed {
		perm := &gl.TagsPermissionOptions{}
		if p.UserID > 0 {
			perm.UserID = new(p.UserID)
		}
		if p.GroupID > 0 {
			perm.GroupID = new(p.GroupID)
		}
		if p.DeployKeyID > 0 {
			perm.DeployKeyID = new(p.DeployKeyID)
		}
		if p.AccessLevel != nil {
			perm.AccessLevel = new(gl.AccessLevelValue(*p.AccessLevel))
		}
		perms[i] = perm
	}
	return &perms
}

// ProtectTag protects a repository tag or wildcard pattern.
//
// GitLab answers 201 to a call it dropped a part of, so the rule it answers is
// compared with what was asked ([ProtectTagInput.compare]). A rule that was
// already there is compared the same way.
func ProtectTag(ctx context.Context, client *gitlabclient.Client, input ProtectTagInput) (ProtectedTagOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProtectedTagOutput{}, err
	}
	if input.ProjectID == "" {
		return ProtectedTagOutput{}, errors.New("tagProtect: project_id is required")
	}
	if input.TagName == "" {
		return ProtectedTagOutput{}, errors.New("tagProtect: tag_name is required")
	}
	if err := toolutil.CheckCommunityReadsEntries(ctx, client, "tagProtect", input.createAccess(ProtectedTagOutput{})); err != nil {
		return ProtectedTagOutput{}, err
	}
	opts := &gl.ProtectRepositoryTagsOptions{
		Name: new(input.TagName),
	}
	if input.CreateAccessLevel != nil {
		opts.CreateAccessLevel = new(gl.AccessLevelValue(*input.CreateAccessLevel))
	}
	if len(input.AllowedToCreate) > 0 {
		opts.AllowedToCreate = buildTagPermissions(input.AllowedToCreate)
	}
	pt, _, err := client.GL().ProtectedTags.ProtectRepositoryTags(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if isTagAlreadyProtected(err) {
			return protectedTagAlreadyExists(ctx, client, input, err)
		}
		return ProtectedTagOutput{}, toolutil.WrapErrWithStatusHint("tagProtect", err, http.StatusForbidden,
			"protecting tags requires Maintainer or Owner role; create_access_level must be one of "+toolutil.ProtectedRefAccessLevels.Choices())
	}
	return input.compare(client, toolutil.ProtectedRefCreated, protectedTagOutputFromGL(pt)), nil
}

// UnprotectTag removes protection from a repository tag.
func UnprotectTag(ctx context.Context, client *gitlabclient.Client, input UnprotectTagInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("tagUnprotect: project_id is required")
	}
	if input.TagName == "" {
		return errors.New("tagUnprotect: tag_name is required")
	}
	_, err := client.GL().ProtectedTags.UnprotectRepositoryTags(string(input.ProjectID), input.TagName, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("tagUnprotect", err, http.StatusForbidden,
			"unprotecting tags requires Maintainer or Owner role; the tag may not be protected. Use tag.list_protected to verify")
	}
	return nil
}

// formatIDCell renders an integer ID as a readable string for markdown tables.
// Zero values are shown as "-" to avoid misleading numeric output.
func formatIDCell(id int64) string {
	if id == 0 {
		return "-"
	}
	return strconv.FormatInt(id, 10)
}

// formatAccessLevelSummary renders a single access level entry as a human-readable
// string. It appends user/group/deploy-key context when the IDs are non-zero.
//
// Separate ifs rather than a tagless switch: a case expression carries no
// statement counter, so the mutation gate reports every mutant of one as not
// covered whatever the tests assert.
func formatAccessLevelSummary(al TagAccessLevelOutput) string {
	desc := al.AccessLevelDescription
	if al.UserID != 0 {
		return fmt.Sprintf("%s (User #%d)", desc, al.UserID)
	}
	if al.GroupID != 0 {
		return fmt.Sprintf("%s (Group #%d)", desc, al.GroupID)
	}
	if al.DeployKeyID != 0 {
		return fmt.Sprintf("%s (Deploy Key #%d)", desc, al.DeployKeyID)
	}
	return desc
}
