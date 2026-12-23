// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// BasicUserOutput is lib/api/entities/user_basic.rb as GitLab embeds it in
// another object: a merge request's assignees and reviewers, a pipeline's
// user, an approval rule's users. client-go decodes it into gl.BasicUser,
// which carries neither public_email nor locked, so [FillEmbeddedUsers] reads
// those two off the captured response. gl.BasicUser's created_at is not
// published, because UserBasic does not send it. The merge request's author
// is [MergeRequestAuthorOutput], which adds the one key its entity adds.
type BasicUserOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	PublicEmail string `json:"public_email,omitempty"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Locked      bool   `json:"locked,omitempty"`
	AvatarURL   string `json:"avatar_url"`
	WebURL      string `json:"web_url"`
}

// NewBasicUserOutput converts a *gl.BasicUser into the canonical-key basic
// user object, returning nil when the SDK value is nil.
func NewBasicUserOutput(u *gl.BasicUser) *BasicUserOutput {
	if u == nil {
		return nil
	}
	return &BasicUserOutput{
		ID: u.ID, Username: u.Username, Name: u.Name, State: u.State,
		AvatarURL: u.AvatarURL, WebURL: u.WebURL,
	}
}

// MergeRequestAuthorOutput is lib/api/entities/merge_request_author.rb, the
// entity GitLab renders a merge request's author with: UserBasic and whether
// the author is a bot. The keys gl.BasicUser does not model are read off the
// captured response by [FillEmbeddedUsers].
type MergeRequestAuthorOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	PublicEmail string `json:"public_email,omitempty"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Locked      bool   `json:"locked,omitempty"`
	AvatarURL   string `json:"avatar_url"`
	WebURL      string `json:"web_url"`
	Bot         bool   `json:"bot,omitempty"`
}

// NewMergeRequestAuthorOutput converts a merge request's author, returning nil
// when the SDK value is nil.
func NewMergeRequestAuthorOutput(u *gl.BasicUser) *MergeRequestAuthorOutput {
	if u == nil {
		return nil
	}
	return &MergeRequestAuthorOutput{
		ID: u.ID, Username: u.Username, Name: u.Name, State: u.State,
		AvatarURL: u.AvatarURL, WebURL: u.WebURL,
	}
}

// NewBasicUserOutputs converts a []*gl.BasicUser slice, skipping nil
// elements and returning nil for an empty input.
func NewBasicUserOutputs(users []*gl.BasicUser) []*BasicUserOutput {
	if len(users) == 0 {
		return nil
	}
	out := make([]*BasicUserOutput, 0, len(users))
	for _, u := range users {
		if converted := NewBasicUserOutput(u); converted != nil {
			out = append(out, converted)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// PipelineDetailedStatusIllustrationOutput mirrors
// gl.DetailedStatus.Illustration (the icon image sub-object).
type PipelineDetailedStatusIllustrationOutput struct {
	Image string `json:"image"`
}

// NewPipelineDetailedStatusIllustrationOutput is reserved for SDK
// versions that surface Illustration as a pointer; currently the SDK
// exposes it as a value type, so NewPipelineDetailedStatusOutput
// handles the conversion inline. Kept for forward compatibility.
func NewPipelineDetailedStatusIllustrationOutput(image string) *PipelineDetailedStatusIllustrationOutput {
	if image == "" {
		return nil
	}
	return &PipelineDetailedStatusIllustrationOutput{Image: image}
}

// PipelineDetailedStatusOutput mirrors gl.DetailedStatus (the
// icon / text / label / group / tooltip / details_path / illustration /
// favicon object that GitLab returns inside gl.Pipeline.DetailedStatus).
type PipelineDetailedStatusOutput struct {
	Icon         string                                    `json:"icon"`
	Text         string                                    `json:"text"`
	Label        string                                    `json:"label"`
	Group        string                                    `json:"group"`
	Tooltip      string                                    `json:"tooltip"`
	HasDetails   bool                                      `json:"has_details"`
	DetailsPath  string                                    `json:"details_path"`
	Illustration *PipelineDetailedStatusIllustrationOutput `json:"illustration,omitempty"`
	Favicon      string                                    `json:"favicon"`
}

// NewPipelineDetailedStatusOutput converts a *gl.DetailedStatus into the
// canonical-key detailed-status object, returning nil when the SDK value
// is nil. The SDK's Illustration field is a non-pointer
// gl.DetailedStatusIllustration value; we surface the nested image only
// when populated, keeping the canonical nil-on-empty contract.
func NewPipelineDetailedStatusOutput(s *gl.DetailedStatus) *PipelineDetailedStatusOutput {
	if s == nil {
		return nil
	}
	out := &PipelineDetailedStatusOutput{
		Icon:        s.Icon,
		Text:        s.Text,
		Label:       s.Label,
		Group:       s.Group,
		Tooltip:     s.Tooltip,
		HasDetails:  s.HasDetails,
		DetailsPath: s.DetailsPath,
		Favicon:     s.Favicon,
	}
	if s.Illustration.Image != "" {
		out.Illustration = &PipelineDetailedStatusIllustrationOutput{Image: s.Illustration.Image}
	}
	return out
}

// PipelineOutput mirrors gl.Pipeline (the per-pipeline summary object
// returned by head_pipeline, merge_train.pipeline, deployment.merge_request
// .head_pipeline, etc.). It surfaces every field of the SDK struct that
// the documented GitLab API returns (1:1 audit policy) plus the nested
// user and detailed_status sub-objects on their canonical keys. A
// pipeline's name is not one of them: only
// API::Entities::Ci::PipelineWithMetadata renders it, and none of the keys
// this type is published under is rendered with that entity.
type PipelineOutput struct {
	ID             int64                         `json:"id"`
	IID            int64                         `json:"iid"`
	ProjectID      int64                         `json:"project_id"`
	Status         string                        `json:"status"`
	Source         string                        `json:"source"`
	Ref            string                        `json:"ref"`
	SHA            string                        `json:"sha"`
	BeforeSHA      string                        `json:"before_sha"`
	Tag            bool                          `json:"tag"`
	Archived       bool                          `json:"archived"`
	YamlErrors     string                        `json:"yaml_errors"`
	User           *BasicUserOutput              `json:"user,omitempty"`
	UpdatedAt      string                        `json:"updated_at,omitempty"`
	CreatedAt      string                        `json:"created_at,omitempty"`
	StartedAt      string                        `json:"started_at,omitempty"`
	FinishedAt     string                        `json:"finished_at,omitempty"`
	CommittedAt    string                        `json:"committed_at,omitempty"`
	Duration       *int64                        `json:"duration,omitempty"`
	QueuedDuration *int64                        `json:"queued_duration,omitempty"`
	Coverage       string                        `json:"coverage"`
	WebURL         string                        `json:"web_url"`
	DetailedStatus *PipelineDetailedStatusOutput `json:"detailed_status,omitempty"`
}

// NewPipelineOutput converts a *gl.Pipeline into the canonical-key
// pipeline object, returning nil when the SDK value is nil. Timestamps
// are surfaced as RFC 3339 strings via toolutil.FormatTimePtr.
//
// The durations come from measures, what the captured answer carried for
// this pipeline, because client-go decodes them as int64 and reads the null
// of a pipeline that has not run as 0. A nil measures, a pipeline the capture
// held no object for, leaves both out rather than publishing the SDK's
// zeros.
func NewPipelineOutput(p *gl.Pipeline, measures *PipelineMeasures) *PipelineOutput {
	if p == nil {
		return nil
	}
	if measures == nil {
		measures = &PipelineMeasures{}
	}
	return &PipelineOutput{
		ID:             p.ID,
		IID:            p.IID,
		ProjectID:      p.ProjectID,
		Status:         p.Status,
		Source:         string(p.Source),
		Ref:            p.Ref,
		SHA:            p.SHA,
		BeforeSHA:      p.BeforeSHA,
		Tag:            p.Tag,
		Archived:       p.Archived,
		YamlErrors:     p.YamlErrors,
		User:           NewBasicUserOutput(p.User),
		UpdatedAt:      FormatTimePtr(p.UpdatedAt),
		CreatedAt:      FormatTimePtr(p.CreatedAt),
		StartedAt:      FormatTimePtr(p.StartedAt),
		FinishedAt:     FormatTimePtr(p.FinishedAt),
		CommittedAt:    FormatTimePtr(p.CommittedAt),
		Duration:       measures.Duration,
		QueuedDuration: measures.QueuedDuration,
		Coverage:       p.Coverage,
		WebURL:         p.WebURL,
		DetailedStatus: NewPipelineDetailedStatusOutput(p.DetailedStatus),
	}
}

// LastPipelineOutput mirrors gl.PipelineInfo, the pipeline summary embedded in
// a commit payload as last_pipeline (commits, branch head commits).
type LastPipelineOutput struct {
	ID        int64  `json:"id"`
	IID       int64  `json:"iid,omitempty"`
	ProjectID int64  `json:"project_id,omitempty"`
	Status    string `json:"status,omitempty"`
	Source    string `json:"source,omitempty"`
	Ref       string `json:"ref,omitempty"`
	SHA       string `json:"sha,omitempty"`
	Name      string `json:"name,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// NewLastPipelineOutput maps gl.PipelineInfo to *LastPipelineOutput, or nil
// when the commit has no associated pipeline.
func NewLastPipelineOutput(p *gl.PipelineInfo) *LastPipelineOutput {
	if p == nil {
		return nil
	}
	out := &LastPipelineOutput{
		ID:        p.ID,
		IID:       p.IID,
		ProjectID: p.ProjectID,
		Status:    p.Status,
		Source:    p.Source,
		Ref:       p.Ref,
		SHA:       p.SHA,
		Name:      p.Name,
		WebURL:    p.WebURL,
	}
	if p.CreatedAt != nil {
		out.CreatedAt = p.CreatedAt.String()
	}
	if p.UpdatedAt != nil {
		out.UpdatedAt = p.UpdatedAt.String()
	}
	return out
}
