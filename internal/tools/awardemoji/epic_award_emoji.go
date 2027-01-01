// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package awardemoji

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The four routes of a group epic's award emoji and of its notes', which
// lib/api/award_emoji.rb mounts for the Epic awardable in GitLab's Enterprise
// Edition. They take the epic's iid, the number shown in the group, and
// client-go's AwardEmojiService models the issue, merge request and snippet
// routes only, so every request is built here.
const (
	epicAwardsPathFormat     = "groups/%s/epics/%d/award_emoji"
	epicAwardPathFormat      = "groups/%s/epics/%d/award_emoji/%d"
	epicNoteAwardsPathFormat = "groups/%s/epics/%d/notes/%d/award_emoji"
	epicNoteAwardPathFormat  = "groups/%s/epics/%d/notes/%d/award_emoji/%d"
)

// The hints a refused epic award request carries. GitLab answers 404 for an
// epic the caller cannot read as for one that does not exist, and the REST
// epic routes are a Premium feature. GitLab answers every refused award
// create with 404 as well (lib/api/award_emoji.rb), an unknown emoji name
// and one the user already awarded included, so the create hint goes on the
// 404 rather than on a status GitLab never sends there.
const (
	epicEmojiNotFoundHint     = "verify full_path and epic_iid with group.epic_list (epics need GitLab Premium or Ultimate); GitLab answers 404 for an epic the caller cannot read"
	epicNoteEmojiNotFoundHint = "verify note_id with group.epic_note_list and the epic with group.epic_list; GitLab answers 404 for a note or epic the caller cannot read"
	epicEmojiCreateHint       = "GitLab also answers 404 for an emoji name it does not know: the name must be a GitLab shortname without colons (e.g. \"thumbsup\")"
	epicEmojiAwardedHint      = "the user already awarded this emoji here; list the awards with %s to find it, or pick another name"
)

// EpicListInput names the epic whose awards are listed. It offers no order_by
// or sort: the epic award routes declare only the page and per_page, and
// GitLab drops an ordering it is sent there without an error.
type EpicListInput struct {
	FullPath toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group the epic belongs to,required"`
	EpicIID  int64                `json:"epic_iid" jsonschema:"Epic IID (the number shown in the group, not the global epic ID),required"`
	toolutil.PaginationInput
}

// EpicNoteListInput names the epic note whose awards are listed. Like
// [EpicListInput], it offers only the pagination its route declares.
type EpicNoteListInput struct {
	FullPath toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group the epic belongs to,required"`
	EpicIID  int64                `json:"epic_iid" jsonschema:"Epic IID (the number shown in the group, not the global epic ID),required"`
	NoteID   int64                `json:"note_id" jsonschema:"Numeric ID of the note on the epic,required"`
	toolutil.PaginationInput
}

// EpicAwardInput names one award on an epic.
type EpicAwardInput struct {
	FullPath toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group the epic belongs to,required"`
	EpicIID  int64                `json:"epic_iid" jsonschema:"Epic IID (the number shown in the group, not the global epic ID),required"`
	AwardID  int64                `json:"award_id" jsonschema:"Award emoji ID,required"`
}

// EpicNoteAwardInput names one award on an epic note.
type EpicNoteAwardInput struct {
	FullPath toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group the epic belongs to,required"`
	EpicIID  int64                `json:"epic_iid" jsonschema:"Epic IID (the number shown in the group, not the global epic ID),required"`
	NoteID   int64                `json:"note_id" jsonschema:"Numeric ID of the note on the epic,required"`
	AwardID  int64                `json:"award_id" jsonschema:"Award emoji ID,required"`
}

// EpicCreateInput names the epic to react to and the emoji.
type EpicCreateInput struct {
	FullPath toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group the epic belongs to,required"`
	EpicIID  int64                `json:"epic_iid" jsonschema:"Epic IID (the number shown in the group, not the global epic ID),required"`
	Name     string               `json:"name" jsonschema:"Emoji name without colons (e.g. thumbsup),required"`
}

// EpicNoteCreateInput names the epic note to react to and the emoji.
type EpicNoteCreateInput struct {
	FullPath toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group the epic belongs to,required"`
	EpicIID  int64                `json:"epic_iid" jsonschema:"Epic IID (the number shown in the group, not the global epic ID),required"`
	NoteID   int64                `json:"note_id" jsonschema:"Numeric ID of the note on the epic,required"`
	Name     string               `json:"name" jsonschema:"Emoji name without colons (e.g. thumbsup),required"`
}

// epicTarget is the epic, and for a note action the note, a request names,
// checked and with the group escaped for the path.
type epicTarget struct {
	group string
	iid   int64
	note  int64
}

// requireEpic checks the group and epic every epic award action names.
func requireEpic(ctx context.Context, op string, fullPath toolutil.StringOrInt, iid int64) (epicTarget, error) {
	if err := ctx.Err(); err != nil {
		return epicTarget{}, err
	}
	if fullPath == "" {
		return epicTarget{}, toolutil.ErrRequiredString(op, "full_path")
	}
	if iid <= 0 {
		return epicTarget{}, toolutil.ErrRequiredInt64(op, "epic_iid")
	}
	return epicTarget{group: gl.PathEscape(string(fullPath)), iid: iid}, nil
}

// requireEpicNote checks the group, the epic and the note of a note award
// action.
func requireEpicNote(ctx context.Context, op string, fullPath toolutil.StringOrInt, iid, noteID int64) (epicTarget, error) {
	target, err := requireEpic(ctx, op, fullPath, iid)
	if err != nil {
		return epicTarget{}, err
	}
	if noteID <= 0 {
		return epicTarget{}, toolutil.ErrRequiredInt64(op, "note_id")
	}
	target.note = noteID
	return target, nil
}

// requireEpicAward checks the group, the epic and the award an epic award
// get or delete names.
func requireEpicAward(ctx context.Context, op string, fullPath toolutil.StringOrInt, iid, awardID int64) (epicTarget, error) {
	target, err := requireEpic(ctx, op, fullPath, iid)
	if err != nil {
		return epicTarget{}, err
	}
	if awardID <= 0 {
		return epicTarget{}, toolutil.ErrRequiredInt64(op, "award_id")
	}
	return target, nil
}

// requireEpicNoteAward checks the group, the epic, the note and the award an
// epic note award get or delete names.
func requireEpicNoteAward(ctx context.Context, op string, fullPath toolutil.StringOrInt, iid, noteID, awardID int64) (epicTarget, error) {
	target, err := requireEpicNote(ctx, op, fullPath, iid, noteID)
	if err != nil {
		return epicTarget{}, err
	}
	if awardID <= 0 {
		return epicTarget{}, toolutil.ErrRequiredInt64(op, "award_id")
	}
	return target, nil
}

// listEpicAwards sends a listing and decodes the page with the image URL each
// custom emoji carries.
func listEpicAwards(ctx context.Context, client *gitlabclient.Client, op, path string, query emojiListQuery, hint string) (ListOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(http.MethodGet, path, query.applyTo(), []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(op, err)
	}
	var emojis []*gl.AwardEmoji
	resp, err := client.GL().Do(req, &emojis)
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hint)
	}
	return capturedListOutput(op, emojis, resp, captured)
}

// doEpicAward sends a request answered with one award and decodes it with
// the image URL a custom emoji carries. A refused request also returns the
// body GitLab refused it with, read from the capture: client-go answers
// every 404 with its shared ErrNotFound, which drops the message, and the
// award create folds its reason into a 404's message.
func doEpicAward(ctx context.Context, client *gitlabclient.Client, method, path string, body any) (Output, string, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, "", err
	}
	emoji := new(gl.AwardEmoji)
	if _, err = client.GL().Do(req, emoji); err != nil {
		// A body that is not JSON, or no body, leaves the refusal empty: it
		// only refines the hint, and the error is returned either way.
		var refusal json.RawMessage
		_ = captured.Decode(&refusal)
		return Output{}, string(refusal), err
	}
	var extra awardExtra
	if decodeErr := captured.Decode(&extra); decodeErr != nil {
		return Output{}, "", decodeErr
	}
	out := toOutput(emoji)
	out.URL = extra.URL
	return out, "", nil
}

// createWrap wraps a refused award with the hint that names its usual causes.
// GitLab answers a duplicate award with 404 too, its reason in the message
// ("404 Award Emoji Name has already been taken Not Found"), so the body it
// refused the award with is read before the status.
func createWrap(op string, err error, refusal, notFoundHint, listAction string) error {
	switch {
	case strings.Contains(strings.ToLower(refusal), "has already been taken"):
		return toolutil.WrapErrWithHint(op, err, fmt.Sprintf(epicEmojiAwardedHint, listAction))
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, notFoundHint+". "+epicEmojiCreateHint)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}

// deleteWrap wraps a refused award removal: GitLab refuses anyone but the
// awarder or an administrator with 401 rather than 403.
func deleteWrap(op string, err error, listAction string) error {
	switch {
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintEmojiOwnerOnly)
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, "award already removed or never existed. List awards with "+listAction+" to verify award_id")
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}

// ListEpicAwardEmoji lists the awards on an epic, through GET
// /groups/:id/epics/:epic_iid/award_emoji.
func ListEpicAwardEmoji(ctx context.Context, client *gitlabclient.Client, input EpicListInput) (ListOutput, error) {
	const op = "epic_emoji_list"
	target, err := requireEpic(ctx, op, input.FullPath, input.EpicIID)
	if err != nil {
		return ListOutput{}, err
	}
	query := emojiListQuery{pagination: input.PaginationInput}
	return listEpicAwards(ctx, client, op, fmt.Sprintf(epicAwardsPathFormat, target.group, target.iid), query, epicEmojiNotFoundHint)
}

// GetEpicAwardEmoji reads one award on an epic, through GET
// /groups/:id/epics/:epic_iid/award_emoji/:award_id.
func GetEpicAwardEmoji(ctx context.Context, client *gitlabclient.Client, input EpicAwardInput) (Output, error) {
	const op = "epic_emoji_get"
	target, err := requireEpicAward(ctx, op, input.FullPath, input.EpicIID, input.AwardID)
	if err != nil {
		return Output{}, err
	}
	out, _, err := doEpicAward(ctx, client, http.MethodGet, fmt.Sprintf(epicAwardPathFormat, target.group, target.iid, input.AwardID), nil)
	if err != nil {
		return Output{}, toolutil.WrapErrWithMessage(op, err)
	}
	return out, nil
}

// CreateEpicAwardEmoji awards an emoji to an epic, through POST
// /groups/:id/epics/:epic_iid/award_emoji.
func CreateEpicAwardEmoji(ctx context.Context, client *gitlabclient.Client, input EpicCreateInput) (Output, error) {
	const op = "epic_emoji_create"
	target, err := requireEpic(ctx, op, input.FullPath, input.EpicIID)
	if err != nil {
		return Output{}, err
	}
	if input.Name == "" {
		return Output{}, toolutil.ErrRequiredString(op, "name")
	}
	out, refusal, err := doEpicAward(ctx, client, http.MethodPost, fmt.Sprintf(epicAwardsPathFormat, target.group, target.iid), &gl.CreateAwardEmojiOptions{Name: input.Name})
	if err != nil {
		return Output{}, createWrap(op, err, refusal, epicEmojiNotFoundHint, actionEpicEmojiList)
	}
	return out, nil
}

// DeleteEpicAwardEmoji removes an award from an epic, through DELETE
// /groups/:id/epics/:epic_iid/award_emoji/:award_id.
func DeleteEpicAwardEmoji(ctx context.Context, client *gitlabclient.Client, input EpicAwardInput) error {
	const op = "epic_emoji_delete"
	target, err := requireEpicAward(ctx, op, input.FullPath, input.EpicIID, input.AwardID)
	if err != nil {
		return err
	}
	req, err := client.GL().NewRequest(http.MethodDelete, fmt.Sprintf(epicAwardPathFormat, target.group, target.iid, input.AwardID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return deleteWrap(op, err, actionEpicEmojiList)
	}
	return nil
}

// ListEpicNoteAwardEmoji lists the awards on a note of an epic, through GET
// /groups/:id/epics/:epic_iid/notes/:note_id/award_emoji.
func ListEpicNoteAwardEmoji(ctx context.Context, client *gitlabclient.Client, input EpicNoteListInput) (ListOutput, error) {
	const op = "epic_note_emoji_list"
	target, err := requireEpicNote(ctx, op, input.FullPath, input.EpicIID, input.NoteID)
	if err != nil {
		return ListOutput{}, err
	}
	query := emojiListQuery{pagination: input.PaginationInput}
	return listEpicAwards(ctx, client, op, fmt.Sprintf(epicNoteAwardsPathFormat, target.group, target.iid, target.note), query, epicNoteEmojiNotFoundHint)
}

// GetEpicNoteAwardEmoji reads one award on a note of an epic, through GET
// /groups/:id/epics/:epic_iid/notes/:note_id/award_emoji/:award_id.
func GetEpicNoteAwardEmoji(ctx context.Context, client *gitlabclient.Client, input EpicNoteAwardInput) (Output, error) {
	const op = "epic_note_emoji_get"
	target, err := requireEpicNoteAward(ctx, op, input.FullPath, input.EpicIID, input.NoteID, input.AwardID)
	if err != nil {
		return Output{}, err
	}
	out, _, err := doEpicAward(ctx, client, http.MethodGet, fmt.Sprintf(epicNoteAwardPathFormat, target.group, target.iid, target.note, input.AwardID), nil)
	if err != nil {
		return Output{}, toolutil.WrapErrWithMessage(op, err)
	}
	return out, nil
}

// CreateEpicNoteAwardEmoji awards an emoji to a note of an epic, through POST
// /groups/:id/epics/:epic_iid/notes/:note_id/award_emoji.
func CreateEpicNoteAwardEmoji(ctx context.Context, client *gitlabclient.Client, input EpicNoteCreateInput) (Output, error) {
	const op = "epic_note_emoji_create"
	target, err := requireEpicNote(ctx, op, input.FullPath, input.EpicIID, input.NoteID)
	if err != nil {
		return Output{}, err
	}
	if input.Name == "" {
		return Output{}, toolutil.ErrRequiredString(op, "name")
	}
	out, refusal, err := doEpicAward(ctx, client, http.MethodPost, fmt.Sprintf(epicNoteAwardsPathFormat, target.group, target.iid, target.note), &gl.CreateAwardEmojiOptions{Name: input.Name})
	if err != nil {
		return Output{}, createWrap(op, err, refusal, epicNoteEmojiNotFoundHint, actionEpicNoteEmojiList)
	}
	return out, nil
}

// DeleteEpicNoteAwardEmoji removes an award from a note of an epic, through
// DELETE /groups/:id/epics/:epic_iid/notes/:note_id/award_emoji/:award_id.
func DeleteEpicNoteAwardEmoji(ctx context.Context, client *gitlabclient.Client, input EpicNoteAwardInput) error {
	const op = "epic_note_emoji_delete"
	target, err := requireEpicNoteAward(ctx, op, input.FullPath, input.EpicIID, input.NoteID, input.AwardID)
	if err != nil {
		return err
	}
	req, err := client.GL().NewRequest(http.MethodDelete, fmt.Sprintf(epicNoteAwardPathFormat, target.group, target.iid, target.note, input.AwardID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return deleteWrap(op, err, actionEpicNoteEmojiList)
	}
	return nil
}
