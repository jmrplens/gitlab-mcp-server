// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package integrations

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// IntegrationItem is a JSON-serializable view of [gl.Integration] (the base
// struct embedded by every project service/integration). It mirrors every
// field of the client-go struct: identity (id, title, slug), lifecycle
// (active, created_at, updated_at, inherited), and the full set of event
// trigger flags returned by the GitLab API. All event flags are plain bool in
// client-go and are surfaced unconditionally (no omitempty) so a false value
// is explicit in the output. Filter is the one field the struct lacks: the
// rules that decide which events a chat integration posts about, keyed by the
// kind of object, which GitLab sends from 19.7 and for chat integrations
// alone.
type IntegrationItem struct {
	ID                       int64  `json:"id"`
	Title                    string `json:"title"`
	Slug                     string `json:"slug"`
	Active                   bool   `json:"active"`
	CreatedAt                string `json:"created_at,omitempty"`
	UpdatedAt                string `json:"updated_at,omitempty"`
	AlertEvents              bool   `json:"alert_events"`
	CommitEvents             bool   `json:"commit_events"`
	ConfidentialIssuesEvents bool   `json:"confidential_issues_events"`
	ConfidentialNoteEvents   bool   `json:"confidential_note_events"`
	DeploymentEvents         bool   `json:"deployment_events"`
	IncidentEvents           bool   `json:"incident_events"`
	IssuesEvents             bool   `json:"issues_events"`
	JobEvents                bool   `json:"job_events"`
	MergeRequestsEvents      bool   `json:"merge_requests_events"`
	NoteEvents               bool   `json:"note_events"`
	PipelineEvents           bool   `json:"pipeline_events"`
	PushEvents               bool   `json:"push_events"`
	TagPushEvents            bool   `json:"tag_push_events"`
	VulnerabilityEvents      bool   `json:"vulnerability_events"`
	WikiPageEvents           bool   `json:"wiki_page_events"`
	CommentOnEventEnabled    bool   `json:"comment_on_event_enabled"`
	Inherited                bool   `json:"inherited"`

	Filter map[string]any `json:"filter,omitempty"`
}

// integrationAnswer decodes one integration off a request the handler builds
// itself: the fields client-go models beside the ones it does not.
type integrationAnswer struct {
	gl.Integration
	toolutil.IntegrationExtra
}

type integrationGetter func(context.Context, gl.ServicesServiceInterface, string) (*gl.Integration, error)

var integrationGetters = map[string]integrationGetter{
	"jira": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetJiraService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"slack": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetSlackService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"discord": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetDiscordService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"mattermost": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetMattermostService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"microsoft-teams": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetMicrosoftTeamsService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"telegram": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetTelegramService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"datadog": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetDataDogService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"jenkins": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetJenkinsCIService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"emails-on-push": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetEmailsOnPushService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"pipelines-email": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetPipelinesEmailService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"external-wiki": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetExternalWikiService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"custom-issue-tracker": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetCustomIssueTrackerService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"drone-ci": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetDroneCIService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"github": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetGithubService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"harbor": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetHarborService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"matrix": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetMatrixService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"packagist": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetPackagistService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"redmine": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetRedmineService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"youtrack": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetYouTrackService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"slack-slash-commands": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetSlackSlashCommandsService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
	"mattermost-slash-commands": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) (*gl.Integration, error) {
		service, _, err := services.GetMattermostSlashCommandsService(projectID, gl.WithContext(ctx))
		return integrationFromService(service, err)
	},
}

type integrationDeleter func(context.Context, gl.ServicesServiceInterface, string) error

var integrationDeleters = map[string]integrationDeleter{
	"jira": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteJiraService(projectID, gl.WithContext(ctx))
		return err
	},
	"slack": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteSlackService(projectID, gl.WithContext(ctx))
		return err
	},
	"discord": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteDiscordService(projectID, gl.WithContext(ctx))
		return err
	},
	"mattermost": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteMattermostService(projectID, gl.WithContext(ctx))
		return err
	},
	"microsoft-teams": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteMicrosoftTeamsService(projectID, gl.WithContext(ctx))
		return err
	},
	"telegram": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteTelegramService(projectID, gl.WithContext(ctx))
		return err
	},
	"datadog": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteDataDogService(projectID, gl.WithContext(ctx))
		return err
	},
	"jenkins": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteJenkinsCIService(projectID, gl.WithContext(ctx))
		return err
	},
	"emails-on-push": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteEmailsOnPushService(projectID, gl.WithContext(ctx))
		return err
	},
	"pipelines-email": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeletePipelinesEmailService(projectID, gl.WithContext(ctx))
		return err
	},
	"external-wiki": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteExternalWikiService(projectID, gl.WithContext(ctx))
		return err
	},
	"custom-issue-tracker": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteCustomIssueTrackerService(projectID, gl.WithContext(ctx))
		return err
	},
	"drone-ci": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteDroneCIService(projectID, gl.WithContext(ctx))
		return err
	},
	"github": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteGithubService(projectID, gl.WithContext(ctx))
		return err
	},
	"harbor": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteHarborService(projectID, gl.WithContext(ctx))
		return err
	},
	"matrix": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteMatrixService(projectID, gl.WithContext(ctx))
		return err
	},
	"packagist": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeletePackagistService(projectID, gl.WithContext(ctx))
		return err
	},
	"redmine": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteRedmineService(projectID, gl.WithContext(ctx))
		return err
	},
	"youtrack": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteYouTrackService(projectID, gl.WithContext(ctx))
		return err
	},
	"slack-slash-commands": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteSlackSlashCommandsService(projectID, gl.WithContext(ctx))
		return err
	},
	"mattermost-slash-commands": func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DeleteMattermostSlashCommandsService(projectID, gl.WithContext(ctx))
		return err
	},
	slugSlackApplication: func(ctx context.Context, services gl.ServicesServiceInterface, projectID string) error {
		_, err := services.DisableSlackApplication(projectID, gl.WithContext(ctx))
		return err
	},
}

func integrationFromService(service any, err error) (*gl.Integration, error) {
	if service == nil {
		return nil, err
	}
	value := reflect.ValueOf(service)
	if value.Kind() == reflect.Pointer && value.IsNil() {
		return nil, err
	}
	if value.Kind() == reflect.Pointer {
		value = value.Elem()
	}
	field := value.FieldByName("Service")
	if !field.IsValid() || !field.CanAddr() {
		return nil, err
	}
	integration, ok := reflect.TypeAssert[*gl.Integration](field.Addr())
	if !ok {
		return nil, err
	}
	return integration, err
}

// integrationToItem maps integration to item between API and evaluator models,
// with the fields client-go does not model read beside it.
func integrationToItem(s *gl.Integration, extra toolutil.IntegrationExtra) IntegrationItem {
	item := IntegrationItem{
		ID:                       s.ID,
		Title:                    s.Title,
		Slug:                     s.Slug,
		Active:                   s.Active,
		AlertEvents:              s.AlertEvents,
		CommitEvents:             s.CommitEvents,
		ConfidentialIssuesEvents: s.ConfidentialIssuesEvents,
		ConfidentialNoteEvents:   s.ConfidentialNoteEvents,
		DeploymentEvents:         s.DeploymentEvents,
		IncidentEvents:           s.IncidentEvents,
		IssuesEvents:             s.IssuesEvents,
		JobEvents:                s.JobEvents,
		MergeRequestsEvents:      s.MergeRequestsEvents,
		NoteEvents:               s.NoteEvents,
		PipelineEvents:           s.PipelineEvents,
		PushEvents:               s.PushEvents,
		TagPushEvents:            s.TagPushEvents,
		VulnerabilityEvents:      s.VulnerabilityEvents,
		WikiPageEvents:           s.WikiPageEvents,
		CommentOnEventEnabled:    s.CommentOnEventEnabled,
		Inherited:                s.Inherited,
		Filter:                   extra.Filter,
	}
	// RFC 3339, the one wire form every other package publishes and the only
	// one toolutil.FormatTime can read back: time.Time.String() writes Go's
	// own "2006-01-02 15:04:05 -0700 MST" layout, which the display helper
	// cannot parse, so the card fell back to printing the raw instant.
	item.CreatedAt = toolutil.RFC3339Ptr(s.CreatedAt)
	item.UpdatedAt = toolutil.RFC3339Ptr(s.UpdatedAt)
	return item
}

// List.

// ListInput is the input for listing project integrations.
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// ListOutput is the output for listing integrations.
type ListOutput struct {
	toolutil.HintableOutput
	Integrations []IntegrationItem `json:"integrations"`
}

// projectIntegrationsPath is the project's integration listing. client-go
// models only the GET /projects/:id/services spelling (Services.ListServices),
// which GitLab keeps as a deprecated alias, and the group listing, so the
// handler sends the route GitLab documents itself.
const projectIntegrationsPath = "projects/%s/integrations"

// List returns the active integrations of a project, through GET
// /projects/:id/integrations.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return ListOutput{}, toolutil.ErrRequiredString("list_integrations", "project_id")
	}
	var services []integrationAnswer
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(projectIntegrationsPath, gl.PathEscape(string(input.ProjectID))), nil,
		[]gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err == nil {
		_, err = client.GL().Do(req, &services)
	}
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("list_integrations", err, http.StatusForbidden,
			"requires Maintainer role on the project; verify project_id with project.list; lists active integrations only")
	}
	items := make([]IntegrationItem, 0, len(services))
	for i := range services {
		items = append(items, integrationToItem(&services[i].Integration, services[i].IntegrationExtra))
	}
	return ListOutput{Integrations: items}, nil
}

// Get (by slug).

// GetInput is the input for getting an integration by slug.
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Slug      string               `json:"slug" jsonschema:"Integration slug. slack-slash-commands is taken before GitLab 19.0 alone. The google-cloud-platform ones are on GitLab.com alone, and github needs Premium or, on a self-managed Enterprise Edition without a license, Service Ping with the paid features it opens turned on,required"`
}

// GetOutput is the output for a single integration.
type GetOutput struct {
	toolutil.HintableOutput
	Integration IntegrationItem `json:"integration"`
}

// Get retrieves a specific integration by slug, through the typed client-go
// method when there is one and a request of its own for the published slugs
// client-go has none for.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (GetOutput, error) {
	getter, typed := integrationGetters[input.Slug]
	if !typed && !slices.Contains(projectIntegrationSlugs, input.Slug) {
		return GetOutput{}, toolutil.WrapErrWithMessage("get_integration", fmt.Errorf("unsupported integration slug: %s", input.Slug))
	}
	ctx, capture := gitlabclient.WithResponseCapture(ctx)
	var result *gl.Integration
	var err error
	if typed {
		result, err = getter(ctx, client.GL().Services, string(input.ProjectID))
	} else {
		result, err = getIntegrationAt(ctx, client, integrationPath(projectsPathPrefix, input.ProjectID, input.Slug))
	}
	if err != nil {
		return GetOutput{}, toolutil.WrapErrWithStatusHint("get_integration", err, http.StatusNotFound,
			"verify slug is a valid integration name (e.g. slack, jira, microsoft-teams, jenkins); integration must be active on the project; use project.integration_list to enumerate enabled integrations")
	}
	if result == nil {
		return GetOutput{}, toolutil.WrapErrWithMessage("get_integration", fmt.Errorf("integration %s returned nil", input.Slug))
	}
	extra, err := toolutil.CapturedIntegration(capture)
	if err != nil {
		return GetOutput{}, toolutil.WrapErr("get_integration", err)
	}
	return GetOutput{Integration: integrationToItem(result, extra)}, nil
}

// Delete (by slug).

// DeleteInput is the input for deleting/disabling an integration.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Slug      string               `json:"slug" jsonschema:"Integration slug. The API cannot disable jira-cloud-app. slack-application is an earlier name of gitlab-slack-application. slack-slash-commands is taken before GitLab 19.0 alone. The google-cloud-platform ones are on GitLab.com alone, and github needs Premium or, on a self-managed Enterprise Edition without a license, Service Ping with the paid features it opens turned on,required"`
}

// Delete removes/disables a specific integration from a project, reaching it
// the way [Get] does.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	deleter, typed := integrationDeleters[input.Slug]
	if !typed && !slices.Contains(projectIntegrationDeleteSlugs, input.Slug) {
		return toolutil.WrapErrWithMessage("delete_integration", fmt.Errorf("unsupported integration slug: %s", input.Slug))
	}
	var err error
	if typed {
		err = deleter(ctx, client.GL().Services, string(input.ProjectID))
	} else {
		err = deleteIntegrationAt(ctx, client, integrationPath(projectsPathPrefix, input.ProjectID, input.Slug))
	}
	if err != nil {
		return toolutil.WrapErrWithStatusHint("delete_integration", err, http.StatusForbidden,
			"requires Maintainer role; deactivates the integration on the project; verify slug with project.integration_list; deletion is irreversible (configuration is removed)")
	}
	return nil
}

// Markdown Formatters.
