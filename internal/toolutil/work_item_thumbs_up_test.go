// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_thumbs_up_test.go holds the explanation of a thumbs up GitLab
// cannot count to the updates that meet it: every name GitLab takes for one,
// beside a change to the item, and answered with a server error.
package toolutil

import (
	"net/http"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestThumbsUpWatch_Option_ReadsTheNamesGitLabCountsAsAThumbsUp verifies the
// option exists for every name GitLab resolves to a thumbs up, its aliases, its
// skin tones and the colons around one included, and for no other reaction, nor
// for a call without one.
func TestThumbsUpWatch_Option_ReadsTheNamesGitLabCountsAsAThumbsUp(t *testing.T) {
	for name, counted := range map[string]bool{
		"thumbsup": true, ":thumbsup:": true, "+1": true, "thumbs_up": true,
		"thumbsup_tone1": true, "+1_tone5": true, "thumbs_up_medium_light_skin_tone": true, "thumbs_up_dark_skin_tone": true,
		"thumbsdown": false, "-1": false, "tada": false, "thumbsup_tone6": false, "thumbsup_all": false, "THUMBSUP": false, "": false,
	} {
		t.Run(name, func(t *testing.T) {
			var watch ThumbsUpWatch
			if got := watch.Option(&WorkItemAwardEmoji{Action: "ADD", Name: name}) != nil; got != counted {
				t.Errorf("Option(%q) watches the update = %t, want %t", name, got, counted)
			}
		})
	}
	t.Run("no reaction", func(t *testing.T) {
		var watch ThumbsUpWatch
		if watch.Option(nil) != nil {
			t.Error("Option(nil) returned an option, want none")
		}
	})
}

// TestThumbsUpWatch_Refusal_ExplainsTheUpdateGitLabCannotRun drives an update
// with a thumbs up through client-go and holds the explanation to the one that
// changes the item beside it and meets a server error. An update that changes
// what the caller alone has on the item, one GitLab answers with another error,
// and one whose lookup failed before the mutation went out keep their own.
func TestThumbsUpWatch_Refusal_ExplainsTheUpdateGitLabCannotRun(t *testing.T) {
	thumbsUp := WorkItemActivityInputs{AwardEmoji: &WorkItemAwardEmoji{Action: "ADD", Name: "+1"}}
	withSubscription := thumbsUp
	withSubscription.Subscribed = new(true)
	withSubscription.CurrentUserTodos = &WorkItemTodoChange{Action: "ADD"}
	withEstimate := thumbsUp
	withEstimate.TimeEstimate = new("1h")

	for _, tc := range []struct {
		name         string
		opts         gl.UpdateWorkItemOptions
		activity     WorkItemActivityInputs
		status       int
		lookupStatus int
		explains     bool
	}{
		{name: "beside a title", opts: gl.UpdateWorkItemOptions{Title: new("T")}, activity: thumbsUp, status: http.StatusInternalServerError, explains: true},
		{name: "beside an estimate", activity: withEstimate, status: http.StatusInternalServerError, explains: true},
		{name: "alone", activity: thumbsUp, status: http.StatusInternalServerError},
		{name: "beside a lock version", opts: gl.UpdateWorkItemOptions{LockVersion: new(int64(3))}, activity: thumbsUp, status: http.StatusInternalServerError},
		{name: "beside a subscription and a to-do", activity: withSubscription, status: http.StatusInternalServerError},
		{name: "another status", opts: gl.UpdateWorkItemOptions{Title: new("T")}, activity: thumbsUp, status: http.StatusForbidden},
		{name: "a lookup that failed", opts: gl.UpdateWorkItemOptions{Title: new("T")}, activity: thumbsUp, lookupStatus: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				vars, err := testutil.ParseGraphQLVariables(r)
				if err != nil {
					t.Errorf("ParseGraphQLVariables: %v", err)
				}
				_, isUpdate := vars["input"]
				switch {
				case isUpdate:
					testutil.RespondJSON(w, tc.status, `{"errors":[{"message":"refused"}]}`)
				case tc.lookupStatus != 0:
					testutil.RespondJSON(w, tc.lookupStatus, `{"errors":[{"message":"refused"}]}`)
				default:
					testutil.RespondJSON(w, http.StatusOK, workItemLookupAnswer)
				}
			}))
			var watch ThumbsUpWatch
			_, _, err := client.GL().WorkItems.UpdateWorkItem("g/p", 42, &tc.opts, gl.WithContext(t.Context()),
				SendWorkItemInput(workItemParams(t, WorkItemContentInputs{}, tc.activity)), watch.Option(tc.activity.AwardEmoji))
			if err == nil {
				t.Fatal("UpdateWorkItem() error = nil, want the refusal")
			}
			refused := watch.Refusal("op", err)
			if got := refused != nil; got != tc.explains {
				t.Fatalf("Refusal() = %v, want an explanation = %t", refused, tc.explains)
			}
			if refused != nil && !strings.Contains(refused.Error(), "send award_emoji in a call of its own") {
				t.Errorf("Refusal() = %v, want it to say to send the reaction alone", refused)
			}
		})
	}
}
