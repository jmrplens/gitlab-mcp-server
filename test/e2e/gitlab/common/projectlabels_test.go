// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// projectlabels_test.go covers what a project label offers beyond its own
// lifecycle: the subscription a caller can take out on it and give up, and
// its promotion to the group the project sits in, which a personal project
// has no group for.

package common

import (
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/labeldata"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestProjectLabels_SubscribeAndPromote_ReadBack creates a label in a
// personal project of each surface's own, reads it back with next steps that
// name the calls that surface takes, subscribes to it, reads the
// subscription back, ends it, and shows the promotion of a personal
// project's label refused; then promotes a label of a subgroup's project,
// finds it among the subgroup's labels, and reads it and a label of the group
// above from the project, with and without the ancestor groups.
//
// Replaces: TestMeta_ProjectLabelsDeep
func TestProjectLabels_SubscribeAndPromote_ReadBack(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		personal := fixture.NewProject(e, fixture.WithNamePrefix("personallabels"))
		params := map[string]any{"project_id": personal.IDParam()}
		name := e.Name("label")

		created := harness.Do[labeldata.Output](s, actionProjectLabelCreate, withParams(params, map[string]any{"name": name, "color": labelColor}))
		if created.ID == 0 || created.Name != name {
			e.T.Fatalf("label_create answered %+v, want the label %q with an ID", created, name)
		}
		label := withParams(params, map[string]any{"label_id": name})

		got := harness.Do[labeldata.Output](s, actionProjectLabelGet, label)
		if got.ID != created.ID || got.Subscribed {
			e.T.Errorf("label_get answered %+v, want label %d with no subscription yet", got, created.ID)
		}
		// The card names the update and the delete as its next steps, and
		// each has to read as a call this surface takes.
		assertNextStepsCall(e, s, "label_get", got.NextSteps, actionProjectLabelUpdate, actionProjectLabelDelete)
		subscribed := harness.Do[labeldata.Output](s, actionProjectLabelSubscribe, label)
		if subscribed.ID != created.ID || !subscribed.Subscribed {
			e.T.Errorf("label_subscribe answered %+v, want label %d subscribed", subscribed, created.ID)
		}
		// The unsubscribe answers no content, so the read afterwards is
		// what tells a subscription that ended from a call that returned.
		harness.DoVoid(s, actionProjectLabelUnsubscribe, label)
		unsubscribed := harness.Do[labeldata.Output](s, actionProjectLabelGet, label)
		if unsubscribed.Subscribed {
			e.T.Errorf("the label still reads as subscribed after the unsubscribe: %+v", unsubscribed)
		}

		refused := harness.ExpectToolError(s, actionProjectLabelPromote, label, "promote")
		e.T.Logf("the promotion of a personal project's label is refused: %s", firstLine(refused))

		parent := fixture.NewGroup(e, fixture.WithGroupNamePrefix("labelparent"))
		group := fixture.NewSubgroup(e, parent, fixture.WithShortGroupName("promotion"))
		grouped := fixture.NewProject(e, fixture.WithNamePrefix("groupedlabels"), fixture.InGroup(group))
		promotable := e.Name("promotable")
		groupedLabel := harness.Do[labeldata.Output](s, actionProjectLabelCreate, map[string]any{"project_id": grouped.IDParam(), "name": promotable, "color": labelColor})
		if groupedLabel.ID == 0 || groupedLabel.IsProjectLabel == nil || !*groupedLabel.IsProjectLabel {
			e.T.Fatalf("label_create answered %+v, want the project label %q with an ID", groupedLabel, promotable)
		}
		harness.DoVoid(s, actionProjectLabelPromote, map[string]any{"project_id": grouped.IDParam(), "label_id": promotable})
		if !groupHasLabel(e, group, promotable) {
			e.T.Errorf("group %d does not hold the label %q after its promotion", group.ID, promotable)
		}

		// The project always reads the labels of its own group, which now
		// holds the promoted one, and the labels of the groups above that
		// group unless include_ancestor_groups is false.
		above := fixture.NewGroupLabel(e, parent, "inherited")
		own := harness.Do[labeldata.Output](s, actionProjectLabelGet, map[string]any{
			"project_id": grouped.IDParam(), "label_id": promotable, "include_ancestor_groups": false,
		})
		if own.Name != promotable || own.IsProjectLabel == nil || *own.IsProjectLabel {
			e.T.Errorf("label_get without the ancestor groups answered %+v, want the group label %q", own, promotable)
		}
		inherited := map[string]any{"project_id": grouped.IDParam(), "label_id": above.Name}
		if found := harness.Do[labeldata.Output](s, actionProjectLabelGet, inherited); found.ID != above.ID {
			e.T.Errorf("label_get answered %+v, want the label %d of the group above", found, above.ID)
		}
		harness.Refused(s, actionProjectLabelGet, withParams(inherited, map[string]any{"include_ancestor_groups": false}), harness.FailureNotFound)
	})
}

// groupHasLabel reads a group's labels through client-go and reports
// whether one carries the name.
func groupHasLabel(e *harness.Env, group fixture.Group, name string) bool {
	e.T.Helper()
	labels, _, err := e.Client().GL().GroupLabels.ListGroupLabels(group.ID, &gl.ListGroupLabelsOptions{Search: new(name)}, gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("listing the labels of group %d through client-go: %v", group.ID, err)
	}
	for _, label := range labels {
		if label.Name == name {
			return true
		}
	}
	return false
}
