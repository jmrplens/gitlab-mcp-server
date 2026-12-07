// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"reflect"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// NoteUserOutput mirrors GitLab's UserBasic entity, which is what a note's
// author and resolver are rendered with: the identity fields, the account
// state and lock, and the two URLs. It carries no email, since UserBasic
// exposes `public_email` and never `email`; client-go's NoteAuthor carries
// an `email` GitLab does not send, and `public_email` and `locked` it does
// not model, which is why the two shared values come from the captured
// response (see [NoteUserExtra]).
type NoteUserOutput = UserBasicOutput

// NoteUserExtra is what a note's author or resolver carries that client-go's
// NoteAuthor and NoteResolvedBy do not model, read from the captured
// response.
type NoteUserExtra struct {
	PublicEmail string `json:"public_email"`
	Locked      bool   `json:"locked"`
}

// NewNoteUserOutputFromAuthor converts a gl.NoteAuthor value into the
// additive author object. The author is always present on a note, so this
// returns a pointer to a populated value (never nil) to keep the canonical
// `author` key stable.
func NewNoteUserOutputFromAuthor(a gl.NoteAuthor, extra NoteUserExtra) *NoteUserOutput {
	return &NoteUserOutput{
		ID: a.ID, Username: a.Username, PublicEmail: extra.PublicEmail, Name: a.Name,
		State: a.State, Locked: extra.Locked, AvatarURL: a.AvatarURL, WebURL: a.WebURL,
	}
}

// NewNoteUserOutputFromResolvedBy converts a gl.NoteResolvedBy value into
// the resolved-by object, returning nil when no user has resolved the note
// (zero ID + empty username).
func NewNoteUserOutputFromResolvedBy(r gl.NoteResolvedBy, extra NoteUserExtra) *NoteUserOutput {
	if r.ID == 0 && r.Username == "" {
		return nil
	}
	return &NoteUserOutput{
		ID: r.ID, Username: r.Username, PublicEmail: extra.PublicEmail, Name: r.Name,
		State: r.State, Locked: extra.Locked, AvatarURL: r.AvatarURL, WebURL: r.WebURL,
	}
}

// LinePositionOutput mirrors gl.LinePosition: one endpoint (start or end)
// of a multi-line diff note position.
type LinePositionOutput struct {
	LineCode string `json:"line_code,omitempty"`
	Type     string `json:"type,omitempty"`
	OldLine  int64  `json:"old_line,omitempty"`
	NewLine  int64  `json:"new_line,omitempty"`
}

// LineRangeOutput mirrors gl.LineRange (the start/end of a multi-line diff
// note position). The full *LinePositionOutput objects are surfaced on the
// canonical `start` / `end` keys (mirroring gl.LineRange.StartRange /
// gl.LineRange.EndRange, whose JSON tags are `start` / `end`).
type LineRangeOutput struct {
	Start *LinePositionOutput `json:"start,omitempty"`
	End   *LinePositionOutput `json:"end,omitempty"`
}

// NewLinePositionOutput converts a *gl.LinePosition into the canonical-key
// line-position object, returning nil when the SDK value is nil.
func NewLinePositionOutput(p *gl.LinePosition) *LinePositionOutput {
	if p == nil {
		return nil
	}
	return &LinePositionOutput{
		LineCode: p.LineCode, Type: p.Type,
		OldLine: p.OldLine, NewLine: p.NewLine,
	}
}

// NotePositionOutput mirrors gl.NotePosition: the diff position of a note
// that is attached to a specific line of a file.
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

// NewNotePositionOutput converts a *gl.NotePosition into the position
// object, returning nil when the note has no diff position.
func NewNotePositionOutput(p *gl.NotePosition) *NotePositionOutput {
	if p == nil {
		return nil
	}
	return &NotePositionOutput{
		BaseSHA: p.BaseSHA, StartSHA: p.StartSHA, HeadSHA: p.HeadSHA,
		PositionType: p.PositionType, NewPath: p.NewPath, NewLine: p.NewLine,
		OldPath: p.OldPath, OldLine: p.OldLine,
		LineRange: NewLineRangeOutput(p.LineRange),
	}
}

// NewLineRangeOutput converts a *gl.LineRange into the line-range object,
// returning nil when absent (or when both endpoints are nil).
func NewLineRangeOutput(lr *gl.LineRange) *LineRangeOutput {
	if lr == nil {
		return nil
	}
	out := &LineRangeOutput{
		Start: NewLinePositionOutput(lr.StartRange),
		End:   NewLinePositionOutput(lr.EndRange),
	}
	if out.Start == nil && out.End == nil {
		return nil
	}
	return out
}

// SuggestionOutput mirrors GitLab's Suggestion entity, the code suggestion a
// merge request diff note carries.
type SuggestionOutput struct {
	ID          int64  `json:"id"`
	FromLine    int64  `json:"from_line"`
	ToLine      int64  `json:"to_line"`
	Appliable   bool   `json:"appliable"`
	Applied     bool   `json:"applied"`
	FromContent string `json:"from_content"`
	ToContent   string `json:"to_content"`
}

// NoteExtra is what GitLab's Note entity sends that client-go's Note does not
// model, read from the captured response beside the SDK's own decoding (see
// [CapturedNote]). `confidential` is here too: client-go carries it as a
// deprecated field some converters read and others mirror from `internal`,
// and reading GitLab's own value ends that difference.
type NoteExtra struct {
	Confidential    bool               `json:"confidential"`
	Imported        bool               `json:"imported"`
	ImportedFrom    string             `json:"imported_from"`
	CommandsChanges map[string]any     `json:"commands_changes"`
	Suggestions     []SuggestionOutput `json:"suggestions"`
	Author          NoteUserExtra      `json:"author"`
	ResolvedBy      NoteUserExtra      `json:"resolved_by"`
	// QuickActions is set only by [CapturedNoteWrite], from GitLab's 202
	// answer to a write whose body held only quick actions: that answer is
	// no note at all, and the converters publish the commands alone.
	QuickActions *QuickActionsStatusOutput `json:"-"`
	// DeletedNoteID is set only by [CapturedNoteEdit] beside QuickActions:
	// the note an edit was given, which GitLab deletes when the new body
	// held only quick actions.
	DeletedNoteID int64 `json:"-"`
}

// NoteOutput mirrors every field of GitLab's Note entity as the REST Notes
// API sends it (notes on merge requests, issues, snippets, etc.): the fields
// client-go's Note models, and the ones only the captured response carries.
// It is the canonical shared output shape for standalone note tools
// (mrnotes, issuenotes). Field order and JSON tags are locked; any change is
// a breaking wire-format change.
//
// `attachment`, `title`, `file_name` and `expires_at`, which client-go's
// Note still carries, are not here: GitLab's entity does not expose them,
// and the R-PATH type grain reported them as fields no operation sends.
//
// `quick_actions_status` is not a field of the Note entity. It is how a
// create or edit whose body held only quick actions is published: GitLab
// answers that one with 202 and its NoteCommands entity rather than a note
// (see [CapturedNoteWrite]), and the output then carries `commands_changes`
// and the status alone, `commands_only` true and GitLab's `summary` as its
// `messages`, which is what the summary is in GitLab's own code. An edit
// answered so has deleted the note it was given (Notes::UpdateService), and
// `deleted_note_id` names it. `id`, `body` and the two times are omitted
// when empty, which only that answer is, since a note GitLab keeps always
// has them, and publishing them as zeros read as a note with ID 0.
type NoteOutput struct {
	HintableOutput
	ID              int64               `json:"id,omitempty"`
	Body            string              `json:"body,omitempty"`
	Author          *NoteUserOutput     `json:"author,omitempty"`
	CreatedAt       string              `json:"created_at,omitempty"`
	UpdatedAt       string              `json:"updated_at,omitempty"`
	System          bool                `json:"system"`
	Internal        bool                `json:"internal"`
	Resolvable      bool                `json:"resolvable,omitempty"`
	Resolved        bool                `json:"resolved,omitempty"`
	ResolvedAt      string              `json:"resolved_at,omitempty"`
	ResolvedBy      *NoteUserOutput     `json:"resolved_by,omitempty"`
	NoteableType    string              `json:"noteable_type,omitempty"`
	NoteableID      int64               `json:"noteable_id,omitempty"`
	NoteableIID     int64               `json:"noteable_iid,omitempty"`
	CommitID        string              `json:"commit_id,omitempty"`
	Type            string              `json:"type,omitempty"`
	Position        *NotePositionOutput `json:"position,omitempty"`
	ProjectID       int64               `json:"project_id,omitempty"`
	Confidential    bool                `json:"confidential"`
	Imported        bool                `json:"imported"`
	ImportedFrom    string              `json:"imported_from,omitempty"`
	CommandsChanges map[string]any      `json:"commands_changes,omitempty"`
	Suggestions     []SuggestionOutput  `json:"suggestions,omitempty"`
	// QuickActionsStatus is set only on the answer to a write whose body
	// held only quick actions, which GitLab keeps as no note.
	QuickActionsStatus *QuickActionsStatusOutput `json:"quick_actions_status,omitempty"`
	// DeletedNoteID is set only beside QuickActionsStatus on the answer to
	// an edit: the note the edit was given, which GitLab deleted.
	DeletedNoteID int64 `json:"deleted_note_id,omitempty"`
}

// AuthorUsername returns the author's username, or "" when the note carries
// no author object. It is the one nil guard every note formatter used to copy.
func (n NoteOutput) AuthorUsername() string {
	if n.Author == nil {
		return ""
	}
	return n.Author.Username
}

// ResolvedByUsername returns the resolver's username, or "" when nobody has
// resolved the note.
func (n NoteOutput) ResolvedByUsername() string {
	if n.ResolvedBy == nil {
		return ""
	}
	return n.ResolvedBy.Username
}

// NoteOutputFromGitLab converts a [gl.Note] and what the captured response
// adds to it into the canonical [NoteOutput] shape used by standalone note
// tools (mrnotes, issuenotes). Timestamps are formatted as RFC 3339 strings.
//
// An extra that carries a commands-only status converts to the commands
// alone, and to the note an edit deleted: the note client-go decoded from
// that answer is a zero value, and publishing its zero author and empty
// times would read as a note.
func NoteOutputFromGitLab(n *gl.Note, extra NoteExtra) NoteOutput {
	if extra.QuickActions != nil {
		return NoteOutput{CommandsChanges: extra.CommandsChanges, QuickActionsStatus: extra.QuickActions, DeletedNoteID: extra.DeletedNoteID}
	}
	out := NoteOutput{
		ID:              n.ID,
		Body:            n.Body,
		Author:          NewNoteUserOutputFromAuthor(n.Author, extra.Author),
		System:          n.System,
		Internal:        n.Internal,
		Resolvable:      n.Resolvable,
		Resolved:        n.Resolved,
		ResolvedBy:      NewNoteUserOutputFromResolvedBy(n.ResolvedBy, extra.ResolvedBy),
		NoteableType:    n.NoteableType,
		NoteableID:      n.NoteableID,
		NoteableIID:     n.NoteableIID,
		CommitID:        n.CommitID,
		Type:            string(n.Type),
		Position:        NewNotePositionOutput(n.Position),
		ProjectID:       n.ProjectID,
		Confidential:    extra.Confidential,
		Imported:        extra.Imported,
		ImportedFrom:    extra.ImportedFrom,
		CommandsChanges: extra.CommandsChanges,
		Suggestions:     extra.Suggestions,
	}
	out.CreatedAt = FormatTimePtr(n.CreatedAt)
	out.UpdatedAt = FormatTimePtr(n.UpdatedAt)
	out.ResolvedAt = FormatTimePtr(n.ResolvedAt)
	return out
}

// DiscussionThreadNoteOutput mirrors every field of GitLab's Note entity as
// it appears within a REST discussion thread (mrdiscussions,
// commitdiscussions, issuediscussions, snippetdiscussions). The shape differs
// from [NoteOutput] in omitempty semantics: UpdatedAt carries omitempty
// (absent on notes created without an update), while Resolved and Resolvable
// are always emitted (never omitted) because thread resolution state is always
// meaningful. Field order and JSON tags are locked. `id`, `body` and
// `created_at` are omitted when empty, which only the commands-only answer
// to a reply or an edit is (see [NoteOutput]), and `deleted_note_id` names
// the note such an edit deleted.
type DiscussionThreadNoteOutput struct {
	HintableOutput
	ID              int64               `json:"id,omitempty"`
	Body            string              `json:"body,omitempty"`
	Author          *NoteUserOutput     `json:"author,omitempty"`
	CreatedAt       string              `json:"created_at,omitempty"`
	UpdatedAt       string              `json:"updated_at,omitempty"`
	Resolved        bool                `json:"resolved"`
	Resolvable      bool                `json:"resolvable"`
	ResolvedAt      string              `json:"resolved_at,omitempty"`
	ResolvedBy      *NoteUserOutput     `json:"resolved_by,omitempty"`
	System          bool                `json:"system"`
	Internal        bool                `json:"internal"`
	Confidential    bool                `json:"confidential"`
	Type            string              `json:"type,omitempty"`
	NoteableType    string              `json:"noteable_type,omitempty"`
	NoteableID      int64               `json:"noteable_id,omitempty"`
	NoteableIID     int64               `json:"noteable_iid,omitempty"`
	CommitID        string              `json:"commit_id,omitempty"`
	Position        *NotePositionOutput `json:"position,omitempty"`
	ProjectID       int64               `json:"project_id,omitempty"`
	Imported        bool                `json:"imported"`
	ImportedFrom    string              `json:"imported_from,omitempty"`
	CommandsChanges map[string]any      `json:"commands_changes,omitempty"`
	Suggestions     []SuggestionOutput  `json:"suggestions,omitempty"`
	// QuickActionsStatus is set only on the answer to a reply or an edit
	// whose body held only quick actions, as on [NoteOutput].
	QuickActionsStatus *QuickActionsStatusOutput `json:"quick_actions_status,omitempty"`
	// DeletedNoteID is set only beside QuickActionsStatus on the answer to
	// an edit, as on [NoteOutput].
	DeletedNoteID int64 `json:"deleted_note_id,omitempty"`
}

// DiscussionThreadNoteOutputFromGitLab converts a [gl.Note] within a
// discussion thread, and what the captured response adds to it, into the
// thread note shape. A nil note converts to the zero value, since the SDK
// returns []*gl.Note and an element may be nil, and an extra that carries a
// commands-only status converts to the commands alone, as
// [NoteOutputFromGitLab] does.
func DiscussionThreadNoteOutputFromGitLab(n *gl.Note, extra NoteExtra) DiscussionThreadNoteOutput {
	if extra.QuickActions != nil {
		return DiscussionThreadNoteOutput{CommandsChanges: extra.CommandsChanges, QuickActionsStatus: extra.QuickActions, DeletedNoteID: extra.DeletedNoteID}
	}
	if n == nil {
		return DiscussionThreadNoteOutput{}
	}
	return DiscussionThreadNoteOutput{
		ID:              n.ID,
		Body:            n.Body,
		Author:          NewNoteUserOutputFromAuthor(n.Author, extra.Author),
		CreatedAt:       FormatTimePtr(n.CreatedAt),
		UpdatedAt:       FormatTimePtr(n.UpdatedAt),
		Resolved:        n.Resolved,
		Resolvable:      n.Resolvable,
		ResolvedAt:      FormatTimePtr(n.ResolvedAt),
		ResolvedBy:      NewNoteUserOutputFromResolvedBy(n.ResolvedBy, extra.ResolvedBy),
		System:          n.System,
		Internal:        n.Internal,
		Confidential:    extra.Confidential,
		Type:            string(n.Type),
		NoteableType:    n.NoteableType,
		NoteableID:      n.NoteableID,
		NoteableIID:     n.NoteableIID,
		CommitID:        n.CommitID,
		Position:        NewNotePositionOutput(n.Position),
		ProjectID:       n.ProjectID,
		Imported:        extra.Imported,
		ImportedFrom:    extra.ImportedFrom,
		CommandsChanges: extra.CommandsChanges,
		Suggestions:     extra.Suggestions,
	}
}

// AuthorUsername returns the author's username, or "" when the note carries
// no author object.
func (n DiscussionThreadNoteOutput) AuthorUsername() string {
	if n.Author == nil {
		return ""
	}
	return n.Author.Username
}

// ResolvedByUsername returns the resolver's username, or "" when nobody has
// resolved the note.
func (n DiscussionThreadNoteOutput) ResolvedByUsername() string {
	if n.ResolvedBy == nil {
		return ""
	}
	return n.ResolvedBy.Username
}

// MarkdownNote returns the shared Markdown view model for a thread note: the
// author by username, and the flags and resolution state the note carries,
// which the view model used to leave out and the discussion card could not
// show.
func (n DiscussionThreadNoteOutput) MarkdownNote() NoteMarkdown {
	flags := NoteMarkdownFlags{System: n.System, Internal: n.Internal, Resolvable: n.Resolvable, Resolved: n.Resolved}
	return NewNoteMarkdown(n.ID, n.Body, n.AuthorUsername(), n.CreatedAt, flags, n.ResolvedByUsername())
}

// DiscussionExtra is what GitLab's Discussion entity sends that client-go's
// Discussion does not model, the thread's own resolution state, read from the
// captured response beside the notes' own extras (see [CapturedDiscussion]).
type DiscussionExtra struct {
	Resolvable bool        `json:"resolvable"`
	Resolved   bool        `json:"resolved"`
	Notes      []NoteExtra `json:"notes"`
	// CommandsChanges and QuickActions are set only by
	// [CapturedDiscussionWrite], from GitLab's 202 answer to a thread whose
	// first note held only quick actions, which opens no thread.
	CommandsChanges map[string]any            `json:"-"`
	QuickActions    *QuickActionsStatusOutput `json:"-"`
}

// DiscussionThreadOutput mirrors GitLab's Discussion entity with its full note
// payloads as returned by the REST Discussions API. Notes are pointer elements
// because the SDK returns []*gl.Note and individual notes may be nil in edge
// cases. `resolvable` and `resolved` are the thread's own, which client-go
// does not model; `resolved` is sent only for a resolvable thread.
//
// `commands_changes` and `quick_actions_status` are not fields of the
// Discussion entity: they are set only on the answer to a create whose body
// held only quick actions, which GitLab runs and answers with 202 and its
// NoteCommands entity rather than a thread (see [CapturedDiscussionWrite]),
// and that answer is the only one whose `id` is empty and omitted.
type DiscussionThreadOutput struct {
	HintableOutput
	ID                 string                        `json:"id,omitempty"`
	IndividualNote     bool                          `json:"individual_note"`
	Resolvable         bool                          `json:"resolvable"`
	Resolved           bool                          `json:"resolved,omitempty"`
	Notes              []*DiscussionThreadNoteOutput `json:"notes"`
	CommandsChanges    map[string]any                `json:"commands_changes,omitempty"`
	QuickActionsStatus *QuickActionsStatusOutput     `json:"quick_actions_status,omitempty"`
}

// DiscussionThreadOutputFromGitLab converts a [gl.Discussion] and what the
// captured response adds to it into the thread shape, every note included.
// A note the capture holds no extra for, which cannot happen for an answer
// the SDK decoded, converts with none; a nil discussion converts to the zero
// value, and an extra that carries a commands-only status converts to the
// commands alone, with no note.
func DiscussionThreadOutputFromGitLab(d *gl.Discussion, extra DiscussionExtra) DiscussionThreadOutput {
	if extra.QuickActions != nil {
		return DiscussionThreadOutput{
			Notes:              []*DiscussionThreadNoteOutput{},
			CommandsChanges:    extra.CommandsChanges,
			QuickActionsStatus: extra.QuickActions,
		}
	}
	if d == nil {
		return DiscussionThreadOutput{}
	}
	notes := make([]*DiscussionThreadNoteOutput, len(d.Notes))
	for i, n := range d.Notes {
		var noteExtra NoteExtra
		if i < len(extra.Notes) {
			noteExtra = extra.Notes[i]
		}
		note := DiscussionThreadNoteOutputFromGitLab(n, noteExtra)
		notes[i] = &note
	}
	return DiscussionThreadOutput{
		ID:             d.ID,
		IndividualNote: d.IndividualNote,
		Resolvable:     extra.Resolvable,
		Resolved:       extra.Resolved,
		Notes:          notes,
	}
}

// DiscussionThreadOutputAs converts one discussion with what its captured
// answer adds into T, the thread type the caller's package declares over
// [DiscussionThreadOutput] (see convertShape). It is the conversion
// [CapturedThreadWrite] ends with, for a caller that reads the extra itself
// and wraps the reader's error under its own operation once.
func DiscussionThreadOutputAs[T any](d *gl.Discussion, extra DiscussionExtra) T {
	return convertShape[T](DiscussionThreadOutputFromGitLab(d, extra))
}

// DiscussionThreadOutputsFromGitLab converts a list of discussions with the
// extras the captured list answer holds for each, by position, into T, the
// thread type the caller's package declares over [DiscussionThreadOutput]
// (see convertShape).
func DiscussionThreadOutputsFromGitLab[T any](discussions []*gl.Discussion, extras []DiscussionExtra) []T {
	out := make([]T, 0, len(discussions))
	for i, d := range discussions {
		var extra DiscussionExtra
		if i < len(extras) {
			extra = extras[i]
		}
		out = append(out, convertShape[T](DiscussionThreadOutputFromGitLab(d, extra)))
	}
	return out
}

// convertShape converts value into T, a type declared over value's own type,
// as each note and discussion package declares its output over a shared shape
// so the Markdown registry finds its own formatter. Go writes that conversion
// only where T is named: a type parameter admits every type declared over a
// struct only under a constraint spelling the struct's fields again, so the
// conversion is made through reflect, and a T of any other underlying type
// panics on the first call, which each handler's tests make. The assertion
// after it cannot fail, since Convert answers with a value of type T or
// panics.
func convertShape[T, V any](value V) T {
	converted, _ := reflect.TypeAssert[T](reflect.ValueOf(value).Convert(reflect.TypeFor[T]()))
	return converted
}

// MarkdownDiscussion returns the shared Markdown view model for a thread.
func (d DiscussionThreadOutput) MarkdownDiscussion() DiscussionMarkdown {
	notes := make([]DiscussionNoteMarkdown, 0, len(d.Notes))
	for _, note := range d.Notes {
		if note != nil {
			notes = append(notes, note.MarkdownNote())
		}
	}
	return NewDiscussionMarkdown(d.ID, notes)
}

// DiscussionThreadOutputMarkdowns maps thread outputs to Markdown view
// models.
func DiscussionThreadOutputMarkdowns(discussions []DiscussionThreadOutput) []DiscussionMarkdown {
	return DiscussionMarkdowns(discussions, DiscussionThreadOutput.MarkdownDiscussion)
}
