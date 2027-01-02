// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_thumbs_up.go tells the one server error GitLab gives a thumbs up
// changed in the same update as a field of the work item from every other
// server error an update with a reaction can meet.

package toolutil

import (
	"net/http"
	"regexp"
	"slices"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// thumbsUpName matches the names GitLab takes for a thumbs up, every skin tone
// of it included, with or without the colons around them: the ones its emoji
// index resolves to a name AwardEmoji.upvote_names lists
// (app/services/award_emojis/base_service.rb and app/models/award_emoji.rb at
// v19.7.0-ee, and version 0.13.0 of the tanuki_emoji gem it locks).
var thumbsUpName = regexp.MustCompile(`^:?((thumbsup|\+1)(_tone[1-5])?|thumbs_up(_(light|medium_light|medium|medium_dark|dark)_skin_tone)?):?$`)

// besideTheItem are the fields of the work item mutation that change nothing
// in the item's own row, so that a thumbs up beside them alone is counted.
var besideTheItem = []string{"id", "lockVersion", "awardEmojiWidget", "currentUserTodosWidget", "notificationsWidget"}

// ThumbsUpWatch says whether a work item update that failed is one GitLab
// cannot run: a thumbs up added or removed beside a change to the item.
// Counting it locks the item's row, and Rails raises when the call has changed
// that row already (Issue#update_upvotes_count in app/models/issue.rb at
// v19.7.0-ee), so the caller is told of an internal error alone.
//
// Any other reaction, and a thumbs up sent alone, is not counted that way. Nor
// did an update fail so when its mutation never went out, because the lookup
// client-go sends before it is what failed.
type ThumbsUpWatch struct {
	besideAField bool
}

// Option returns the request option that reads what the mutation carries, to
// be given after every option that adds to it, or nil when reaction is not a
// thumbs up.
func (w *ThumbsUpWatch) Option(reaction *WorkItemAwardEmoji) gl.RequestOptionFunc {
	if reaction == nil || !thumbsUpName.MatchString(reaction.Name) {
		return nil
	}
	return editWorkItemInput(func(input map[string]any) error {
		for field := range input {
			if !slices.Contains(besideTheItem, field) {
				w.besideAField = true
			}
		}
		return nil
	})
}

// Refusal returns err with what to send instead when it is the server error
// the watched update meets, and nil for any other failure, which keeps the
// handler's own error.
func (w *ThumbsUpWatch) Refusal(operation string, err error) error {
	if !w.besideAField || !IsHTTPStatus(err, http.StatusInternalServerError) {
		return nil
	}
	return WrapErrWithHint(operation, err,
		"GitLab 19.7 fails this way, and saves nothing, when a thumbs up changes in the same call as a field of the item: send award_emoji in a call of its own")
}
