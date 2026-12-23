// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package events

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Input types.

// ListContributionEventsInput contains parameters for listing current user
// contribution events. The served schema's enum and description for Action and
// TargetType come from [FilterSchemaOverrides], which replaces these tags'
// descriptions, so the values are listed in one place.
type ListContributionEventsInput struct {
	Action     string `json:"action,omitempty" jsonschema:"Filter by event action"`
	TargetType string `json:"target_type,omitempty" jsonschema:"Filter by event target type"`
	Before     string `json:"before,omitempty" jsonschema:"Return events before this date (YYYY-MM-DD)"`
	After      string `json:"after,omitempty" jsonschema:"Return events after this date (YYYY-MM-DD)"`
	Sort       string `json:"sort,omitempty" jsonschema:"Sort order (asc or desc)"`
	Scope      string `json:"scope,omitempty" jsonschema:"Include events from all projects (all) or only user's projects"`
	toolutil.PaginationInput
}

// Output sub-objects (full mirrors of client-go event types).

// UserOutput is an event's author, which GitLab renders with
// lib/api/entities/user_basic.rb. public_email and locked are the keys
// gitlab.BasicUser does not model, read off the captured response by
// [toolutil.FillEmbeddedUsers].
type UserOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username,omitempty"`
	PublicEmail string `json:"public_email,omitempty"`
	Name        string `json:"name,omitempty"`
	State       string `json:"state,omitempty"`
	Locked      bool   `json:"locked,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// ContributionEventPushDataOutput mirrors gitlab.ContributionEventPushData,
// with the ref_count lib/api/entities/push_event_payload.rb sends that it
// leaves out, read from the captured response (ADR-0021). GitLab sends the
// count for a push of several refs at once and null for a push of one, which
// is omitted.
type ContributionEventPushDataOutput struct {
	CommitCount int64  `json:"commit_count"`
	Action      string `json:"action,omitempty"`
	RefType     string `json:"ref_type,omitempty"`
	CommitFrom  string `json:"commit_from,omitempty"`
	CommitTo    string `json:"commit_to,omitempty"`
	Ref         string `json:"ref,omitempty"`
	CommitTitle string `json:"commit_title,omitempty"`
	RefCount    *int64 `json:"ref_count,omitempty"`
}

// NoteAuthorOutput mirrors gitlab.NoteAuthor / gitlab.NoteResolvedBy.
type NoteAuthorOutput struct {
	ID        int64  `json:"id"`
	Username  string `json:"username,omitempty"`
	Email     string `json:"email,omitempty"`
	Name      string `json:"name,omitempty"`
	State     string `json:"state,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
}

// LinePositionOutput mirrors gitlab.LinePosition.
type LinePositionOutput struct {
	LineCode string `json:"line_code,omitempty"`
	Type     string `json:"type,omitempty"`
	OldLine  int64  `json:"old_line,omitempty"`
	NewLine  int64  `json:"new_line,omitempty"`
}

// LineRangeOutput mirrors gitlab.LineRange.
type LineRangeOutput struct {
	StartRange *LinePositionOutput `json:"start,omitempty"`
	EndRange   *LinePositionOutput `json:"end,omitempty"`
}

// NotePositionOutput mirrors gitlab.NotePosition.
type NotePositionOutput struct {
	BaseSHA      string           `json:"base_sha,omitempty"`
	StartSHA     string           `json:"start_sha,omitempty"`
	HeadSHA      string           `json:"head_sha,omitempty"`
	PositionType string           `json:"position_type,omitempty"`
	NewPath      string           `json:"new_path,omitempty"`
	NewLine      int64            `json:"new_line,omitempty"`
	OldPath      string           `json:"old_path,omitempty"`
	OldLine      int64            `json:"old_line,omitempty"`
	LineRange    *LineRangeOutput `json:"line_range,omitempty"`
}

// NoteOutput is the note embedded on a ContributionEvent, which
// lib/api/entities/event.rb renders with ::API::Entities::Note. That entity
// sends no attachment, title, file_name or expires_at, so gl.Note's fields for
// them are left out rather than published empty.
type NoteOutput struct {
	ID           int64               `json:"id"`
	Type         string              `json:"type,omitempty"`
	Body         string              `json:"body,omitempty"`
	Author       *NoteAuthorOutput   `json:"author,omitempty"`
	System       bool                `json:"system"`
	CreatedAt    string              `json:"created_at,omitempty"`
	UpdatedAt    string              `json:"updated_at,omitempty"`
	CommitID     string              `json:"commit_id,omitempty"`
	Position     *NotePositionOutput `json:"position,omitempty"`
	NoteableID   int64               `json:"noteable_id,omitempty"`
	NoteableType string              `json:"noteable_type,omitempty"`
	ProjectID    int64               `json:"project_id,omitempty"`
	NoteableIID  int64               `json:"noteable_iid,omitempty"`
	Resolvable   bool                `json:"resolvable"`
	Resolved     bool                `json:"resolved"`
	ResolvedAt   string              `json:"resolved_at,omitempty"`
	ResolvedBy   *NoteAuthorOutput   `json:"resolved_by,omitempty"`
	Internal     bool                `json:"internal"`
	Confidential bool                `json:"confidential"`
	// Imported, ImportedFrom, CommandsChanges and Suggestions are keys of
	// Entities::Note client-go's Note does not model, read from the captured
	// answer ([FillContributionCapturedKeys]).
	Imported        bool                        `json:"imported"`
	ImportedFrom    string                      `json:"imported_from,omitempty"`
	CommandsChanges map[string]any              `json:"commands_changes,omitempty"`
	Suggestions     []toolutil.SuggestionOutput `json:"suggestions,omitempty"`
}

// ContributionEventOutput mirrors gitlab.ContributionEvent.
type ContributionEventOutput struct {
	ID             int64                            `json:"id"`
	ProjectID      int64                            `json:"project_id"`
	ActionName     string                           `json:"action_name"`
	TargetID       int64                            `json:"target_id,omitempty"`
	TargetIID      int64                            `json:"target_iid,omitempty"`
	TargetType     string                           `json:"target_type,omitempty"`
	TargetURL      string                           `json:"target_url,omitempty"`
	AuthorID       int64                            `json:"author_id"`
	TargetTitle    string                           `json:"target_title,omitempty"`
	CreatedAt      string                           `json:"created_at,omitempty"`
	PushData       *ContributionEventPushDataOutput `json:"push_data,omitempty"`
	Note           *NoteOutput                      `json:"note,omitempty"`
	Author         *UserOutput                      `json:"author,omitempty"`
	AuthorUsername string                           `json:"author_username,omitempty"`
	WikiPage       *WikiPageOutput                  `json:"wiki_page,omitempty"`
	Imported       bool                             `json:"imported"`
	ImportedFrom   string                           `json:"imported_from,omitempty"`
}

// WikiPageOutput is the wiki page an event happened to, which GitLab sends on
// an event about a wiki.
type WikiPageOutput struct {
	Format         string `json:"format,omitempty"`
	Slug           string `json:"slug,omitempty"`
	Title          string `json:"title,omitempty"`
	WikiPageMetaID int64  `json:"wiki_page_meta_id,omitempty"`
}

// toWikiPageOutput mirrors the wiki page an event names, returning nil when
// the event is about something else.
func toWikiPageOutput(w *gl.EventWikiPage) *WikiPageOutput {
	if w == nil {
		return nil
	}
	return &WikiPageOutput{
		Format:         w.Format,
		Slug:           w.Slug,
		Title:          w.Title,
		WikiPageMetaID: w.WikiPageMetaID,
	}
}

// ListContributionEventsOutput holds a paginated list of contribution events.
type ListContributionEventsOutput struct {
	toolutil.HintableOutput
	Events     []ContributionEventOutput `json:"events"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListCurrentUserContributionEvents returns contribution events for the authenticated user.
func ListCurrentUserContributionEvents(ctx context.Context, client *gitlabclient.Client, input ListContributionEventsInput) (ListContributionEventsOutput, error) {
	if err := CheckActionFilter(input.Action); err != nil {
		return ListContributionEventsOutput{}, toolutil.WrapErrWithMessage("user_contribution_event_list", err)
	}
	opts := &gl.ListContributionEventsOptions{}
	filters, err := newEventFilters(input.Action, input.TargetType, input.Before, input.After, input.Sort)
	if err != nil {
		return ListContributionEventsOutput{}, fmt.Errorf("user_contribution_event_list: %w", err)
	}
	opts.Action = filters.Action
	opts.TargetType = filters.TargetType
	opts.Before = filters.Before
	opts.After = filters.After
	opts.Sort = filters.Sort
	if input.Scope != "" {
		opts.Scope = &input.Scope
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	captureCtx, captured := gitlabclient.WithResponseCapture(ctx)
	events, resp, err := client.GL().Events.ListCurrentUserContributionEvents(opts, gl.WithContext(captureCtx))
	if err != nil {
		return ListContributionEventsOutput{}, toolutil.WrapErrWithStatusHint("user_contribution_event_list", err, http.StatusForbidden, "verify your token has read_api scope")
	}

	out := ListContributionEventsOutput{
		Events:     make([]ContributionEventOutput, 0, len(events)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for _, e := range events {
		out.Events = append(out.Events, ToContributionEventOutput(e))
	}
	if err = FillContributionCapturedKeys(captured, out.Events); err != nil {
		return ListContributionEventsOutput{}, toolutil.WrapErr("user_contribution_event_list", err)
	}
	toolutil.FillEmbeddedUsers(captured, &out.Events)

	EnrichContributionEventURLs(ctx, client, out.Events)

	return out, nil
}

// ToContributionEventOutput converts one event of a contribution listing to
// the tool output format. It is exported because a user's contribution events
// (internal/tools/users) are the same entity on another route, and the two
// listings used to publish it through two converters, one of them missing
// eight of its keys.
func ToContributionEventOutput(e *gl.ContributionEvent) ContributionEventOutput {
	o := ContributionEventOutput{
		ID:             e.ID,
		ProjectID:      e.ProjectID,
		ActionName:     e.ActionName,
		TargetID:       e.TargetID,
		TargetIID:      e.TargetIID,
		TargetType:     e.TargetType,
		AuthorID:       e.AuthorID,
		TargetTitle:    e.TargetTitle,
		AuthorUsername: e.AuthorUsername,
		PushData:       toContributionPushDataOutput(e.PushData),
		Note:           toNoteOutput(e.Note),
		Author:         toBasicUserOutput(e.Author),
		WikiPage:       toWikiPageOutput(e.WikiPage),
		Imported:       e.Imported,
		ImportedFrom:   e.ImportedFrom,
	}
	if e.CreatedAt != nil {
		o.CreatedAt = e.CreatedAt.Format(time.RFC3339)
	}
	return o
}

// toContributionPushDataOutput mirrors a non-empty ContributionEventPushData.
func toContributionPushDataOutput(d gl.ContributionEventPushData) *ContributionEventPushDataOutput {
	if d == (gl.ContributionEventPushData{}) {
		return nil
	}
	return &ContributionEventPushDataOutput{
		CommitCount: d.CommitCount,
		Action:      d.Action,
		RefType:     d.RefType,
		CommitFrom:  d.CommitFrom,
		CommitTo:    d.CommitTo,
		Ref:         d.Ref,
		CommitTitle: d.CommitTitle,
	}
}

// toBasicUserOutput mirrors a gitlab.BasicUser, returning nil for the zero value.
func toBasicUserOutput(u gl.BasicUser) *UserOutput {
	if u.ID == 0 && u.Username == "" && u.Name == "" {
		return nil
	}
	return &UserOutput{
		ID:        u.ID,
		Username:  u.Username,
		Name:      u.Name,
		State:     u.State,
		AvatarURL: u.AvatarURL,
		WebURL:    u.WebURL,
	}
}

// toNoteOutput mirrors a gitlab.Note, returning nil when absent.
func toNoteOutput(n *gl.Note) *NoteOutput {
	if n == nil {
		return nil
	}
	out := &NoteOutput{
		ID:           n.ID,
		Type:         string(n.Type),
		Body:         n.Body,
		Author:       noteAuthorOutput(n.Author.ID, n.Author.Username, n.Author.Email, n.Author.Name, n.Author.State, n.Author.AvatarURL, n.Author.WebURL),
		System:       n.System,
		CommitID:     n.CommitID,
		Position:     toNotePositionOutput(n.Position),
		NoteableID:   n.NoteableID,
		NoteableType: n.NoteableType,
		ProjectID:    n.ProjectID,
		NoteableIID:  n.NoteableIID,
		Resolvable:   n.Resolvable,
		Resolved:     n.Resolved,
		ResolvedBy:   noteAuthorOutput(n.ResolvedBy.ID, n.ResolvedBy.Username, n.ResolvedBy.Email, n.ResolvedBy.Name, n.ResolvedBy.State, n.ResolvedBy.AvatarURL, n.ResolvedBy.WebURL),
		Internal:     n.Internal,
		Confidential: n.Confidential, //nolint:staticcheck // mirrored for 1:1 client-go field coverage
	}
	if n.CreatedAt != nil {
		out.CreatedAt = n.CreatedAt.Format(time.RFC3339)
	}
	if n.UpdatedAt != nil {
		out.UpdatedAt = n.UpdatedAt.Format(time.RFC3339)
	}
	if n.ResolvedAt != nil {
		out.ResolvedAt = n.ResolvedAt.Format(time.RFC3339)
	}
	return out
}

// noteAuthorOutput builds a *NoteAuthorOutput from the shared author fields of
// gitlab.NoteAuthor and gitlab.NoteResolvedBy, returning nil for a zero value.
func noteAuthorOutput(id int64, username, email, name, state, avatarURL, webURL string) *NoteAuthorOutput {
	if id == 0 && username == "" && email == "" && name == "" && state == "" && avatarURL == "" && webURL == "" {
		return nil
	}
	return &NoteAuthorOutput{ID: id, Username: username, Email: email, Name: name, State: state, AvatarURL: avatarURL, WebURL: webURL}
}

// toNotePositionOutput mirrors a gitlab.NotePosition, returning nil when absent.
func toNotePositionOutput(p *gl.NotePosition) *NotePositionOutput {
	if p == nil {
		return nil
	}
	return &NotePositionOutput{
		BaseSHA:      p.BaseSHA,
		StartSHA:     p.StartSHA,
		HeadSHA:      p.HeadSHA,
		PositionType: p.PositionType,
		NewPath:      p.NewPath,
		NewLine:      p.NewLine,
		OldPath:      p.OldPath,
		OldLine:      p.OldLine,
		LineRange:    toLineRangeOutput(p.LineRange),
	}
}

// toLineRangeOutput mirrors a gitlab.LineRange, returning nil when absent.
func toLineRangeOutput(r *gl.LineRange) *LineRangeOutput {
	if r == nil {
		return nil
	}
	return &LineRangeOutput{
		StartRange: toLinePositionOutput(r.StartRange),
		EndRange:   toLinePositionOutput(r.EndRange),
	}
}

// toLinePositionOutput mirrors a gitlab.LinePosition, returning nil when absent.
func toLinePositionOutput(p *gl.LinePosition) *LinePositionOutput {
	if p == nil {
		return nil
	}
	return &LinePositionOutput{LineCode: p.LineCode, Type: p.Type, OldLine: p.OldLine, NewLine: p.NewLine}
}

// ListProjectEventsInput contains parameters for listing project visible
// events. As on [ListContributionEventsInput], the served enum and description
// of Action and TargetType come from [FilterSchemaOverrides].
type ListProjectEventsInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Action     string               `json:"action,omitempty" jsonschema:"Filter by event action"`
	TargetType string               `json:"target_type,omitempty" jsonschema:"Filter by event target type"`
	Before     string               `json:"before,omitempty" jsonschema:"Return events before this date (YYYY-MM-DD)"`
	After      string               `json:"after,omitempty" jsonschema:"Return events after this date (YYYY-MM-DD)"`
	Sort       string               `json:"sort,omitempty" jsonschema:"Sort order (asc or desc, default desc)"`
	toolutil.PaginationInput
}

// Output types.

// ProjectEventNoteOutput is the note embedded on a project event, rendered
// with ::API::Entities::Note like a contribution event's, and published whole
// as [NoteOutput] is; gl.ProjectEventNote's attachment is not a key that
// entity sends, so it is left out. The keys from Type down to Suggestions are
// keys gl.ProjectEventNote does not model, read from the captured answer
// ([projectEventNoteExtra]).
type ProjectEventNoteOutput struct {
	ID              int64                       `json:"id"`
	Type            string                      `json:"type,omitempty"`
	Body            string                      `json:"body,omitempty"`
	Author          *NoteAuthorOutput           `json:"author,omitempty"`
	CreatedAt       string                      `json:"created_at,omitempty"`
	UpdatedAt       string                      `json:"updated_at,omitempty"`
	System          bool                        `json:"system"`
	NoteableID      int64                       `json:"noteable_id,omitempty"`
	NoteableType    string                      `json:"noteable_type,omitempty"`
	ProjectID       int64                       `json:"project_id,omitempty"`
	CommitID        string                      `json:"commit_id,omitempty"`
	Position        *NotePositionOutput         `json:"position,omitempty"`
	Resolvable      bool                        `json:"resolvable"`
	Resolved        bool                        `json:"resolved"`
	ResolvedAt      string                      `json:"resolved_at,omitempty"`
	ResolvedBy      *NoteAuthorOutput           `json:"resolved_by,omitempty"`
	Confidential    bool                        `json:"confidential"`
	Imported        bool                        `json:"imported"`
	ImportedFrom    string                      `json:"imported_from,omitempty"`
	CommandsChanges map[string]any              `json:"commands_changes,omitempty"`
	Suggestions     []toolutil.SuggestionOutput `json:"suggestions,omitempty"`
	Internal        bool                        `json:"internal"`
	NoteableIID     int64                       `json:"noteable_iid,omitempty"`
}

// projectEventExtra is what a project event sends that gl.ProjectEvent does
// not carry: the ref_count of its push payload and the keys of its note
// gl.ProjectEventNote leaves out.
type projectEventExtra struct {
	PushData *toolutil.EventPushDataExtra `json:"push_data"`
	Note     *projectEventNoteExtra       `json:"note"`
}

// projectEventNoteExtra is the rest of the Entities::Note a project event's
// note is rendered with: the keys a contribution event's note reads from the
// capture as well ([toolutil.EventNoteExtra]), and the ones gl.Note models
// and gl.ProjectEventNote does not. It reads none of the keys
// gl.ProjectEventNote models, so nothing is read twice.
type projectEventNoteExtra struct {
	toolutil.EventNoteExtra
	Type         string             `json:"type"`
	UpdatedAt    *time.Time         `json:"updated_at"`
	ProjectID    int64              `json:"project_id"`
	CommitID     string             `json:"commit_id"`
	Position     *gl.NotePosition   `json:"position"`
	Resolvable   bool               `json:"resolvable"`
	Resolved     bool               `json:"resolved"`
	ResolvedAt   *time.Time         `json:"resolved_at"`
	ResolvedBy   *gl.NoteResolvedBy `json:"resolved_by"`
	Confidential bool               `json:"confidential"`
}

// fillProjectEventCapturedKeys sets what client-go does not model on each
// project event from the captured answer to the listing they were converted
// from, one event per element in order: the ref_count of a push payload and
// the keys of a note gl.ProjectEventNote leaves out. A capture whose count of
// events differs from the converted one is an error.
func fillProjectEventCapturedKeys(captured *gitlabclient.ResponseCapture, events []ProjectEventOutput) error {
	var extras []projectEventExtra
	if err := captured.Decode(&extras); err != nil {
		return err
	}
	if len(extras) != len(events) {
		return fmt.Errorf("the captured answer holds %d events and the SDK decoded %d", len(extras), len(events))
	}
	for i := range events {
		if events[i].PushData != nil && extras[i].PushData != nil {
			events[i].PushData.RefCount = extras[i].PushData.RefCount
		}
		fillProjectEventNote(events[i].Note, extras[i].Note)
	}
	return nil
}

// fillProjectEventNote sets on a project event's note what the capture held
// beside client-go's decode.
func fillProjectEventNote(note *ProjectEventNoteOutput, extra *projectEventNoteExtra) {
	if note == nil || extra == nil {
		return
	}
	note.Type = extra.Type
	note.UpdatedAt = toolutil.FormatTimePtr(extra.UpdatedAt)
	note.ProjectID = extra.ProjectID
	note.CommitID = extra.CommitID
	note.Position = toNotePositionOutput(extra.Position)
	note.Resolvable = extra.Resolvable
	note.Resolved = extra.Resolved
	note.ResolvedAt = toolutil.FormatTimePtr(extra.ResolvedAt)
	if r := extra.ResolvedBy; r != nil {
		note.ResolvedBy = noteAuthorOutput(r.ID, r.Username, r.Email, r.Name, r.State, r.AvatarURL, r.WebURL)
	}
	note.Confidential = extra.Confidential
	note.Imported = extra.Imported
	note.ImportedFrom = extra.ImportedFrom
	note.CommandsChanges = extra.CommandsChanges
	note.Suggestions = extra.Suggestions
}

// ProjectEventPushDataOutput mirrors gitlab.ProjectEventPushData, with the
// ref_count it leaves out read from the captured response, as
// [ContributionEventPushDataOutput] does.
type ProjectEventPushDataOutput struct {
	CommitCount int64  `json:"commit_count"`
	Action      string `json:"action,omitempty"`
	RefType     string `json:"ref_type,omitempty"`
	CommitFrom  string `json:"commit_from,omitempty"`
	CommitTo    string `json:"commit_to,omitempty"`
	Ref         string `json:"ref,omitempty"`
	CommitTitle string `json:"commit_title,omitempty"`
	RefCount    *int64 `json:"ref_count,omitempty"`
}

// ProjectEventOutput mirrors gitlab.ProjectEvent.
type ProjectEventOutput struct {
	ID             int64                       `json:"id"`
	ProjectID      int64                       `json:"project_id"`
	ActionName     string                      `json:"action_name"`
	TargetID       int64                       `json:"target_id,omitempty"`
	TargetIID      int64                       `json:"target_iid,omitempty"`
	TargetType     string                      `json:"target_type,omitempty"`
	TargetURL      string                      `json:"target_url,omitempty"`
	AuthorID       int64                       `json:"author_id"`
	TargetTitle    string                      `json:"target_title,omitempty"`
	CreatedAt      string                      `json:"created_at,omitempty"`
	Author         *UserOutput                 `json:"author,omitempty"`
	AuthorUsername string                      `json:"author_username,omitempty"`
	Note           *ProjectEventNoteOutput     `json:"note,omitempty"`
	PushData       *ProjectEventPushDataOutput `json:"push_data,omitempty"`
	WikiPage       *WikiPageOutput             `json:"wiki_page,omitempty"`
	Imported       bool                        `json:"imported"`
	ImportedFrom   string                      `json:"imported_from,omitempty"`
}

// ListProjectEventsOutput holds a paginated list of project events.
type ListProjectEventsOutput struct {
	toolutil.HintableOutput
	Events     []ProjectEventOutput      `json:"events"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// Handlers.

// ListProjectEvents returns a paginated list of visible events for a project.
func ListProjectEvents(ctx context.Context, client *gitlabclient.Client, input ListProjectEventsInput) (ListProjectEventsOutput, error) {
	if input.ProjectID == "" {
		return ListProjectEventsOutput{}, toolutil.WrapErrWithMessage("project_event_list", toolutil.ErrFieldRequired("project_id"))
	}
	if err := CheckActionFilter(input.Action); err != nil {
		return ListProjectEventsOutput{}, toolutil.WrapErrWithMessage("project_event_list", err)
	}

	opts := &gl.ListProjectVisibleEventsOptions{}
	filters, err := newEventFilters(input.Action, input.TargetType, input.Before, input.After, input.Sort)
	if err != nil {
		return ListProjectEventsOutput{}, fmt.Errorf("project_event_list: %w", err)
	}
	opts.Action = filters.Action
	opts.TargetType = filters.TargetType
	opts.Before = filters.Before
	opts.After = filters.After
	opts.Sort = filters.Sort
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	captureCtx, captured := gitlabclient.WithResponseCapture(ctx)
	events, resp, err := client.GL().Events.ListProjectVisibleEvents(string(input.ProjectID), opts, gl.WithContext(captureCtx))
	if err != nil {
		return ListProjectEventsOutput{}, toolutil.WrapErrWithStatusHint("project_event_list", err, http.StatusNotFound, "verify project_id with project.get")
	}

	out := ListProjectEventsOutput{
		Events:     make([]ProjectEventOutput, 0, len(events)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for _, e := range events {
		out.Events = append(out.Events, toProjectEventOutput(e))
	}
	if err = fillProjectEventCapturedKeys(captured, out.Events); err != nil {
		return ListProjectEventsOutput{}, toolutil.WrapErr("project_event_list", err)
	}
	toolutil.FillEmbeddedUsers(captured, &out.Events)

	enrichProjectEventURLs(ctx, client, out.Events)

	return out, nil
}

// Converters.

// toProjectEventOutput converts the GitLab API response to the tool output
// format.
func toProjectEventOutput(e *gl.ProjectEvent) ProjectEventOutput {
	return ProjectEventOutput{
		ID:             e.ID,
		ProjectID:      e.ProjectID,
		ActionName:     e.ActionName,
		TargetID:       e.TargetID,
		TargetIID:      e.TargetIID,
		TargetType:     e.TargetType,
		AuthorID:       e.AuthorID,
		TargetTitle:    e.TargetTitle,
		CreatedAt:      e.CreatedAt,
		Author:         toBasicUserOutput(e.Author),
		AuthorUsername: e.AuthorUsername,
		Note:           toProjectEventNoteOutput(e.Note),
		PushData:       toProjectPushDataOutput(e.PushData),
		WikiPage:       toWikiPageOutput(e.WikiPage),
		Imported:       e.Imported,
		ImportedFrom:   e.ImportedFrom,
	}
}

// toProjectEventNoteOutput mirrors a non-empty ProjectEventNote.
func toProjectEventNoteOutput(n gl.ProjectEventNote) *ProjectEventNoteOutput {
	if n.ID == 0 && n.Body == "" && n.Author == (gl.ProjectEventNoteAuthor{}) &&
		n.CreatedAt == nil && !n.System && n.NoteableID == 0 && n.NoteableType == "" && !n.Internal && n.NoteableIID == 0 {
		return nil
	}
	out := &ProjectEventNoteOutput{
		ID:           n.ID,
		Body:         n.Body,
		Author:       toProjectEventNoteAuthorOutput(n.Author),
		System:       n.System,
		NoteableID:   n.NoteableID,
		NoteableType: n.NoteableType,
		Internal:     n.Internal,
		NoteableIID:  n.NoteableIID,
	}
	if n.CreatedAt != nil {
		out.CreatedAt = n.CreatedAt.Format(time.RFC3339)
	}
	return out
}

// toProjectEventNoteAuthorOutput mirrors a gitlab.ProjectEventNoteAuthor.
func toProjectEventNoteAuthorOutput(a gl.ProjectEventNoteAuthor) *NoteAuthorOutput {
	return noteAuthorOutput(a.ID, a.Username, a.Email, a.Name, a.State, a.AvatarURL, a.WebURL)
}

// toProjectPushDataOutput mirrors a non-empty ProjectEventPushData.
func toProjectPushDataOutput(d gl.ProjectEventPushData) *ProjectEventPushDataOutput {
	if d == (gl.ProjectEventPushData{}) {
		return nil
	}
	return &ProjectEventPushDataOutput{
		CommitCount: d.CommitCount,
		Action:      d.Action,
		RefType:     d.RefType,
		CommitFrom:  d.CommitFrom,
		CommitTo:    d.CommitTo,
		Ref:         d.Ref,
		CommitTitle: d.CommitTitle,
	}
}

type eventFilters struct {
	Action     *gl.EventTypeValue
	TargetType *gl.EventTargetTypeValue
	Before     *gl.ISOTime
	After      *gl.ISOTime
	Sort       *string
}

// newEventFilters maps the shared event filters onto client-go's values,
// refusing a before or after date it cannot read. Both used to be dropped,
// which answered with the events the range was meant to leave out (issue
// 1308).
func newEventFilters(action, targetType, before, after, sort string) (eventFilters, error) {
	var filters eventFilters
	if err := toolutil.ParseDateInputs(
		toolutil.DateInput{Field: "before", Value: before, Dest: &filters.Before},
		toolutil.DateInput{Field: "after", Value: after, Dest: &filters.After},
	); err != nil {
		return eventFilters{}, err
	}
	if action != "" {
		value := gl.EventTypeValue(action)
		filters.Action = &value
	}
	if targetType != "" {
		value := gl.EventTargetTypeValue(targetType)
		filters.TargetType = &value
	}
	if sort != "" {
		filters.Sort = &sort
	}
	return filters, nil
}

// formatAuthor returns the author username prefixed with @ for Markdown display.
func formatAuthor(username string) string {
	if username == "" {
		return ""
	}
	return "@" + username
}

// FillContributionCapturedKeys sets what client-go does not model on each
// event from the captured answer to the listing they were converted from, one
// event per element in order, for either contribution listing
// ([ToContributionEventOutput]): the ref_count of a push payload, and the
// import origin, quick action changes and suggestions of a note event's note.
// A capture whose count of events differs from the converted one is an error.
func FillContributionCapturedKeys(captured *gitlabclient.ResponseCapture, events []ContributionEventOutput) error {
	extras, err := toolutil.CapturedEvents(captured, len(events))
	if err != nil {
		return err
	}
	for i := range events {
		if events[i].PushData != nil {
			events[i].PushData.RefCount = extras[i].PushRefCount()
		}
		if note, extra := events[i].Note, extras[i].Note; note != nil && extra != nil {
			note.Imported = extra.Imported
			note.ImportedFrom = extra.ImportedFrom
			note.CommandsChanges = extra.CommandsChanges
			note.Suggestions = extra.Suggestions
		}
	}
	return nil
}

// EnrichContributionEventURLs resolves project web URLs and sets TargetURL on
// each event, for either contribution listing ([ToContributionEventOutput]).
func EnrichContributionEventURLs(ctx context.Context, client *gitlabclient.Client, events []ContributionEventOutput) {
	ids := make([]int64, 0, len(events))
	for i := range events {
		ids = append(ids, events[i].ProjectID)
	}
	urls := toolutil.ResolveProjectWebURLs(ctx, client.GL().Projects, ids)
	for i := range events {
		events[i].TargetURL = toolutil.BuildTargetURL(urls[events[i].ProjectID], events[i].TargetType, events[i].TargetIID)
	}
}

// enrichProjectEventURLs resolves project web URLs and sets TargetURL on each event.
func enrichProjectEventURLs(ctx context.Context, client *gitlabclient.Client, events []ProjectEventOutput) {
	ids := make([]int64, 0, len(events))
	for i := range events {
		ids = append(ids, events[i].ProjectID)
	}
	urls := toolutil.ResolveProjectWebURLs(ctx, client.GL().Projects, ids)
	for i := range events {
		events[i].TargetURL = toolutil.BuildTargetURL(urls[events[i].ProjectID], events[i].TargetType, events[i].TargetIID)
	}
}
