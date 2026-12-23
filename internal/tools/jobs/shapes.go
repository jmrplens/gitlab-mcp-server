// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package jobs

import (
	"fmt"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical output shapes mirrored from client-go sub-objects on the canonical
// json keys (commit, pipeline, project, runner, user, artifacts,
// artifacts_file, downstream_pipeline). Per the 1:1 OUTPUT-reconciliation audit
// the nested reference objects (commit, pipeline, runner, user, project,
// downstream_pipeline) are trimmed to the field set the GitLab Jobs API
// documents for each sub-object (see doc/api/jobs.md), and are replicated here
// as local types rather than imported from sibling packages to preserve the
// zero-import-cycle constraint (C-IMPORTS).

// CommitObject is the `commit` embedded on a job or a bridge, published whole:
// lib/api/entities/ci/job_basic.rb renders it with ::API::Entities::Commit,
// and the shape carries every key that entity sends, all of which gl.Commit
// models.
type CommitObject struct {
	ID               string              `json:"id"`
	ShortID          string              `json:"short_id"`
	CreatedAt        string              `json:"created_at,omitempty"`
	ParentIDs        []string            `json:"parent_ids,omitempty"`
	Title            string              `json:"title"`
	Message          string              `json:"message,omitempty"`
	AuthorName       string              `json:"author_name"`
	AuthorEmail      string              `json:"author_email,omitempty"`
	AuthoredDate     string              `json:"authored_date,omitempty"`
	CommitterName    string              `json:"committer_name,omitempty"`
	CommitterEmail   string              `json:"committer_email,omitempty"`
	CommittedDate    string              `json:"committed_date,omitempty"`
	Trailers         map[string]string   `json:"trailers,omitempty"`
	ExtendedTrailers map[string][]string `json:"extended_trailers,omitempty"`
	WebURL           string              `json:"web_url,omitempty"`
}

// commitObject converts a gl.Commit to its output shape, returning nil when the
// SDK value is nil.
func commitObject(c *gl.Commit) *CommitObject {
	if c == nil {
		return nil
	}
	return &CommitObject{
		ID:               c.ID,
		ShortID:          c.ShortID,
		CreatedAt:        toolutil.FormatTimePtr(c.CreatedAt),
		ParentIDs:        c.ParentIDs,
		Title:            c.Title,
		Message:          c.Message,
		AuthorName:       c.AuthorName,
		AuthorEmail:      c.AuthorEmail,
		AuthoredDate:     toolutil.FormatTimePtr(c.AuthoredDate),
		CommitterName:    c.CommitterName,
		CommitterEmail:   c.CommitterEmail,
		CommittedDate:    toolutil.FormatTimePtr(c.CommittedDate),
		Trailers:         c.Trailers,
		ExtendedTrailers: c.ExtendedTrailers,
		WebURL:           c.WebURL,
	}
}

// PipelineObject is the `pipeline` embedded on a job, published whole:
// lib/api/entities/ci/job_basic.rb renders it with
// ::API::Entities::Ci::PipelineBasic. gl.JobPipeline decodes the id,
// project_id, ref, sha and status, and the rest of the entity is read from
// the captured answer (ADR-0021, toolutil.JobPipelineExtra).
type PipelineObject struct {
	ID        int64  `json:"id"`
	IID       int64  `json:"iid,omitempty"`
	ProjectID int64  `json:"project_id"`
	SHA       string `json:"sha"`
	Ref       string `json:"ref"`
	Status    string `json:"status"`
	Source    string `json:"source,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
}

// pipelineObject converts a gl.JobPipeline value, with the keys its captured
// answer carried beside it, to its output shape, returning nil when the
// pipeline is empty (zero-valued). A nil extra is a job whose answer carried
// none of them.
func pipelineObject(p gl.JobPipeline, extra *toolutil.JobPipelineExtra) *PipelineObject {
	if p == (gl.JobPipeline{}) {
		return nil
	}
	out := &PipelineObject{
		ID: p.ID, ProjectID: p.ProjectID, Ref: p.Ref, SHA: p.Sha, Status: p.Status,
	}
	if extra != nil {
		out.IID = extra.IID
		out.Source = extra.Source
		out.CreatedAt = toolutil.FormatTimePtr(extra.CreatedAt)
		out.UpdatedAt = toolutil.FormatTimePtr(extra.UpdatedAt)
		out.WebURL = extra.WebURL
	}
	return out
}

// PipelineInfoObject is the compact pipeline embedded on a bridge's `pipeline`
// and `downstream_pipeline` keys, which GitLab renders with
// lib/api/entities/ci/pipeline_basic.rb: every key of it (id, iid,
// project_id, sha, ref, status, source, created_at, updated_at, web_url).
// pipeline.get returns the whole pipeline.
type PipelineInfoObject struct {
	ID        int64  `json:"id"`
	IID       int64  `json:"iid,omitempty"`
	ProjectID int64  `json:"project_id,omitempty"`
	Status    string `json:"status"`
	Source    string `json:"source,omitempty"`
	Ref       string `json:"ref"`
	SHA       string `json:"sha"`
	WebURL    string `json:"web_url"`
	UpdatedAt string `json:"updated_at,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// pipelineInfoObject converts a *gl.PipelineInfo to its output shape, returning
// nil when the SDK value is nil.
func pipelineInfoObject(p *gl.PipelineInfo) *PipelineInfoObject {
	if p == nil {
		return nil
	}
	return &PipelineInfoObject{
		ID: p.ID, IID: p.IID, ProjectID: p.ProjectID, Status: p.Status, Source: p.Source,
		Ref: p.Ref, SHA: p.SHA, WebURL: p.WebURL,
		UpdatedAt: toolutil.FormatTimePtr(p.UpdatedAt), CreatedAt: toolutil.FormatTimePtr(p.CreatedAt),
	}
}

// pipelineInfoValueObject converts a gl.PipelineInfo value (the bridge
// `pipeline` key, which is non-pointer in the SDK) to its output shape,
// returning nil when zero-valued.
func pipelineInfoValueObject(p gl.PipelineInfo) *PipelineInfoObject {
	if p == (gl.PipelineInfo{}) {
		return nil
	}
	return pipelineInfoObject(&p)
}

// RunnerObject is the `runner` embedded on a job, which GitLab renders with
// lib/api/entities/ci/runner.rb: every key of it. created_by is sent only to
// a caller who may read the runner's creator, so it is absent otherwise.
// gl.JobRunner carries only id, description, active, is_shared and name, so
// the GET-single-job and list-jobs handlers decode the rest from a raw REST
// call into a superset struct (see [runnerAPI]); the SDK-backed paths
// (Bridge, mutating actions) surface only the fields gl.JobRunner carries.
type RunnerObject struct {
	ID                 int64                     `json:"id"`
	Description        string                    `json:"description"`
	IPAddress          string                    `json:"ip_address,omitempty"`
	Active             bool                      `json:"active"`
	Paused             bool                      `json:"paused"`
	IsShared           bool                      `json:"is_shared"`
	RunnerType         string                    `json:"runner_type,omitempty"`
	Name               string                    `json:"name"`
	Online             bool                      `json:"online"`
	CreatedBy          *toolutil.BasicUserOutput `json:"created_by,omitempty"`
	CreatedAt          string                    `json:"created_at,omitempty"`
	Status             string                    `json:"status,omitempty"`
	JobExecutionStatus string                    `json:"job_execution_status,omitempty"`
}

// runnerObject converts a gl.JobRunner value to its output shape, returning nil
// when the runner is empty (zero-valued). Only the fields gl.JobRunner carries
// are populated; raw-fetch paths use [runnerAPIObject] to surface the full set.
func runnerObject(r gl.JobRunner) *RunnerObject {
	if r == (gl.JobRunner{}) {
		return nil
	}
	return &RunnerObject{
		ID: r.ID, Description: r.Description, Active: r.Active,
		IsShared: r.IsShared, Name: r.Name,
	}
}

// RunnerManagerObject is the `runner_manager` embedded on a job, which GitLab
// renders with lib/api/entities/ci/runner_manager.rb: every key of it.
// gl.Job does not carry this object, so it is surfaced only on the raw-fetch
// (GET-single-job and list-jobs) paths.
type RunnerManagerObject struct {
	ID                 int64  `json:"id"`
	SystemID           string `json:"system_id,omitempty"`
	Version            string `json:"version,omitempty"`
	Revision           string `json:"revision,omitempty"`
	Platform           string `json:"platform,omitempty"`
	Architecture       string `json:"architecture,omitempty"`
	CreatedAt          string `json:"created_at,omitempty"`
	ContactedAt        string `json:"contacted_at,omitempty"`
	IPAddress          string `json:"ip_address,omitempty"`
	Status             string `json:"status,omitempty"`
	JobExecutionStatus string `json:"job_execution_status,omitempty"`
}

// ArtifactObject mirrors gl.JobArtifact (one entry of a job's `artifacts`
// array).
type ArtifactObject struct {
	FileType   string `json:"file_type"`
	Filename   string `json:"filename"`
	Size       int64  `json:"size"`
	FileFormat string `json:"file_format"`
}

// artifactObjects converts a slice of gl.JobArtifact to its output shape,
// returning nil for an empty slice.
func artifactObjects(arts []gl.JobArtifact) []ArtifactObject {
	if len(arts) == 0 {
		return nil
	}
	out := make([]ArtifactObject, len(arts))
	for i, a := range arts {
		out[i] = ArtifactObject{
			FileType: a.FileType, Filename: a.Filename, Size: a.Size, FileFormat: a.FileFormat,
		}
	}
	return out
}

// ArtifactsFileObject mirrors gl.JobArtifactsFile (the job's `artifacts_file`
// key).
type ArtifactsFileObject struct {
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
}

// artifactsFileObject converts a gl.JobArtifactsFile value to its output shape,
// returning nil when empty (zero-valued).
func artifactsFileObject(f gl.JobArtifactsFile) *ArtifactsFileObject {
	if f == (gl.JobArtifactsFile{}) {
		return nil
	}
	return &ArtifactsFileObject{Filename: f.Filename, Size: f.Size}
}

// UserObject is the `user` object embedded on a job or a bridge, published
// whole: lib/api/entities/ci/job.rb and ci/bridge.rb render it with
// API::Entities::User, and the shape carries every key that entity sends.
// client-go's User decodes all of them but the three counts, which are read
// from the captured response (ADR-0021) and are sent only to a caller who may
// read the profile, so each is a pointer: absent is not zero (see
// toolutil.UserCounts). avatar_path and custom_attributes, which the entity
// sends only under presenter options no job route passes, are not published.
type UserObject struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Username        string `json:"username"`
	State           string `json:"state"`
	Locked          bool   `json:"locked"`
	AvatarURL       string `json:"avatar_url"`
	WebURL          string `json:"web_url"`
	CreatedAt       string `json:"created_at,omitempty"`
	Bio             string `json:"bio,omitempty"`
	Bot             bool   `json:"bot"`
	Location        string `json:"location,omitempty"`
	PublicEmail     string `json:"public_email,omitempty"`
	Linkedin        string `json:"linkedin,omitempty"`
	Twitter         string `json:"twitter,omitempty"`
	Discord         string `json:"discord,omitempty"`
	WebsiteURL      string `json:"website_url,omitempty"`
	GitHub          string `json:"github,omitempty"`
	JobTitle        string `json:"job_title,omitempty"`
	Pronouns        string `json:"pronouns,omitempty"`
	Organization    string `json:"organization,omitempty"`
	WorkInformation string `json:"work_information,omitempty"`
	LocalTime       string `json:"local_time,omitempty"`
	Followers       *int64 `json:"followers,omitempty"`
	Following       *int64 `json:"following,omitempty"`
	IsFollowed      *bool  `json:"is_followed,omitempty"`
}

// userObject converts a *gl.User to its output shape, with the counts extra
// read off the captured answer, returning nil when the SDK value is nil. A
// nil extra is a job whose answer carried no counts for its user.
func userObject(u *gl.User, extra *toolutil.UserCounts) *UserObject {
	if u == nil {
		return nil
	}
	out := &UserObject{
		ID: u.ID, Name: u.Name, Username: u.Username, State: u.State,
		Locked:          u.Locked,
		AvatarURL:       u.AvatarURL,
		WebURL:          u.WebURL,
		CreatedAt:       toolutil.FormatTimePtr(u.CreatedAt),
		Bio:             u.Bio,
		Bot:             u.Bot,
		Location:        u.Location,
		PublicEmail:     u.PublicEmail,
		Linkedin:        u.Linkedin,
		Twitter:         u.Twitter,
		Discord:         u.Discord,
		WebsiteURL:      u.WebsiteURL,
		GitHub:          u.Github,
		JobTitle:        u.JobTitle,
		Pronouns:        u.Pronouns,
		Organization:    u.Organization,
		WorkInformation: u.WorkInformation,
		LocalTime:       u.LocalTime,
	}
	if extra != nil {
		out.Followers = extra.Followers
		out.Following = extra.Following
		out.IsFollowed = extra.IsFollowed
	}
	return out
}

// ProjectObject is the `project` embedded on a job. Every job route but one
// renders the one-key block of lib/api/entities/ci/job_basic.rb, whether the
// job token may reach outside the project; GET /runners/:id/jobs presents
// lib/api/entities/ci/job_basic_with_project.rb, which renders the project
// with ::API::Entities::ProjectIdentity instead. The shape carries the keys
// of both, all of which gl.Project models, and the identity keys are absent
// on the routes that send only the block.
type ProjectObject struct {
	ID                     int64  `json:"id,omitempty"`
	Description            string `json:"description,omitempty"`
	Name                   string `json:"name,omitempty"`
	NameWithNamespace      string `json:"name_with_namespace,omitempty"`
	Path                   string `json:"path,omitempty"`
	PathWithNamespace      string `json:"path_with_namespace,omitempty"`
	CreatedAt              string `json:"created_at,omitempty"`
	CIJobTokenScopeEnabled bool   `json:"ci_job_token_scope_enabled"`
}

// bridgeProjectObject converts what the capture read under a bridge's project
// key into the same shape a job's project takes, returning nil when GitLab
// sent none.
func bridgeProjectObject(p *toolutil.BridgeProjectOutput) *ProjectObject {
	if p == nil {
		return nil
	}
	return &ProjectObject{CIJobTokenScopeEnabled: p.CIJobTokenScopeEnabled}
}

// projectObject converts a *gl.Project to its output shape, returning nil when
// the SDK value is nil.
func projectObject(p *gl.Project) *ProjectObject {
	if p == nil {
		return nil
	}
	return &ProjectObject{
		ID:                     p.ID,
		Description:            p.Description,
		Name:                   p.Name,
		NameWithNamespace:      p.NameWithNamespace,
		Path:                   p.Path,
		PathWithNamespace:      p.PathWithNamespace,
		CreatedAt:              toolutil.FormatTimePtr(p.CreatedAt),
		CIJobTokenScopeEnabled: p.CIJobTokenScopeEnabled,
	}
}

// ---------------------------------------------------------------------------
// Raw-fetch superset types
//
// client-go's gl.Job does not expose the top-level `archived` field, the
// `runner_manager` object, or the `runner` extras (ip_address, paused,
// runner_type, online, status), all of which lib/api/entities/ci/job.rb
// exposes. To keep MCP output 1:1 with the Jobs API, the GET-single-job and
// list-jobs handlers issue a raw REST request that unmarshals into [jobAPI] —
// gl.Job embedded for the shared field set, with the entity's missing fields
// added (and `runner` shadowed by the richer [runnerAPI]).
//
// A top-level `source` used to be read here too, on the strength of the
// response examples in doc/api/jobs.md. No entity in the job chain exposes
// one: those examples print several keys Grape cannot have produced, so they
// are a raw model dump rather than a response.
// ---------------------------------------------------------------------------.

// jobAPI is the raw-fetch superset of a single job. It embeds gl.Job for the
// fields the SDK already models and adds the exposed fields gl.Job omits:
// top-level archived, the runner_manager object, and the full runner object
// (which shadows the embedded gl.Job.Runner during JSON decoding).
//
// The three measures shadow gl.Job's float64 fields of the same keys, which
// read null as 0, so the decode keeps what GitLab sent. The user shadows
// gl.Job's User the way the runner does, to read the three counts gl.User
// does not model beside the user it does.
type jobAPI struct {
	gl.Job
	Archived       bool              `json:"archived"`
	Runner         *runnerAPI        `json:"runner"`
	RunnerManager  *runnerManagerAPI `json:"runner_manager"`
	User           *jobUserAPI       `json:"user"`
	Duration       *float64          `json:"duration"`
	QueuedDuration *float64          `json:"queued_duration"`
	Coverage       *float64          `json:"coverage"`
	Pipeline       *jobPipelineAPI   `json:"pipeline"`
}

// jobUserAPI is the user of a raw-fetch job: gl.User for every key it
// models, and the counts toolutil.UserCounts reads beside it.
type jobUserAPI struct {
	gl.User
	toolutil.UserCounts
}

// jobPipelineAPI is the pipeline of a raw-fetch job, which shadows gl.Job's
// the way the user does: gl.JobPipeline for every key it models, and the rest
// of the PipelineBasic toolutil.JobPipelineExtra reads beside it.
type jobPipelineAPI struct {
	gl.JobPipeline
	toolutil.JobPipelineExtra
}

// runnerAPI mirrors the `runner` object including the fields gl.JobRunner
// does not carry.
type runnerAPI struct {
	ID                 int64                     `json:"id"`
	Description        string                    `json:"description"`
	IPAddress          string                    `json:"ip_address"`
	Active             bool                      `json:"active"`
	Paused             bool                      `json:"paused"`
	IsShared           bool                      `json:"is_shared"`
	RunnerType         string                    `json:"runner_type"`
	Name               string                    `json:"name"`
	Online             bool                      `json:"online"`
	CreatedBy          *toolutil.BasicUserOutput `json:"created_by"`
	CreatedAt          string                    `json:"created_at"`
	Status             string                    `json:"status"`
	JobExecutionStatus string                    `json:"job_execution_status"`
}

// runnerManagerAPI mirrors the `runner_manager` object.
type runnerManagerAPI struct {
	ID                 int64  `json:"id"`
	SystemID           string `json:"system_id"`
	Version            string `json:"version"`
	Revision           string `json:"revision"`
	Platform           string `json:"platform"`
	Architecture       string `json:"architecture"`
	CreatedAt          string `json:"created_at"`
	ContactedAt        string `json:"contacted_at"`
	IPAddress          string `json:"ip_address"`
	Status             string `json:"status"`
	JobExecutionStatus string `json:"job_execution_status"`
}

// runnerAPIObject converts a raw-fetch runner into the output shape, returning
// nil when the runner was absent (null) in the response.
func runnerAPIObject(r *runnerAPI) *RunnerObject {
	if r == nil {
		return nil
	}
	return &RunnerObject{
		ID:                 r.ID,
		Description:        r.Description,
		IPAddress:          r.IPAddress,
		Active:             r.Active,
		Paused:             r.Paused,
		IsShared:           r.IsShared,
		RunnerType:         r.RunnerType,
		Name:               r.Name,
		Online:             r.Online,
		CreatedBy:          r.CreatedBy,
		CreatedAt:          r.CreatedAt,
		Status:             r.Status,
		JobExecutionStatus: r.JobExecutionStatus,
	}
}

// runnerManagerObject converts a raw-fetch runner_manager into the output
// shape, returning nil when it was absent (null) in the response.
func runnerManagerObject(r *runnerManagerAPI) *RunnerManagerObject {
	if r == nil {
		return nil
	}
	return &RunnerManagerObject{
		ID:                 r.ID,
		SystemID:           r.SystemID,
		Version:            r.Version,
		Revision:           r.Revision,
		Platform:           r.Platform,
		Architecture:       r.Architecture,
		CreatedAt:          r.CreatedAt,
		ContactedAt:        r.ContactedAt,
		IPAddress:          r.IPAddress,
		Status:             r.Status,
		JobExecutionStatus: r.JobExecutionStatus,
	}
}

// toOutputAPI maps a raw-fetch [jobAPI] into the package [Output]. It reuses
// [ToOutput] for the SDK-modeled fields, then overlays the fields only the raw
// response carries (archived, runner_manager, the runner extras, and the
// user with its counts and the pipeline with its PipelineBasic keys, which
// shadow gl.Job's in the decode).
func toOutputAPI(j *jobAPI) Output {
	extra := toolutil.JobExtra{Duration: j.Duration, QueuedDuration: j.QueuedDuration, Coverage: j.Coverage}
	if j.Pipeline != nil {
		j.Job.Pipeline = j.Pipeline.JobPipeline
		extra.Pipeline = &j.Pipeline.JobPipelineExtra
	}
	out := ToOutput(&j.Job, extra)
	out.Archived = j.Archived
	out.Runner = runnerAPIObject(j.Runner)
	out.RunnerManager = runnerManagerObject(j.RunnerManager)
	if j.User != nil {
		out.User = userObject(&j.User.User, &j.User.UserCounts)
	}
	return out
}

// capturedJob converts a job client-go decoded with the measures its captured
// answer carried, or reports the answer the reader cannot hold.
func capturedJob(j *gl.Job, captured *gitlabclient.ResponseCapture) (Output, error) {
	measures, err := toolutil.CapturedJob(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("jobMeasures", err)
	}
	return ToOutput(j, measures), nil
}

// FormatDuration renders a job's duration as GitLab measured it, to a tenth of
// a second, and a dash for a job that never started, which GitLab measures as
// nothing rather than as zero seconds.
func FormatDuration(seconds *float64) string {
	if seconds == nil {
		return "-"
	}
	return fmt.Sprintf("%.1fs", *seconds)
}
