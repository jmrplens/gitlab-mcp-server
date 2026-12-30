// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"reflect"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// embeddedObjectsFixture is an output shaped like the ones the board, label
// event and release handlers build: labels under two properties, a label
// behind an interface, release milestones, and a struct with an id, a name
// and a color that is not a label because it publishes no description_html or
// archived, which an index of labels must still leave untouched.
type embeddedObjectsFixture struct {
	Labels     []*BoardLabelDetailsOutput `json:"labels"`
	ListLabel  *BoardLabelOutput          `json:"list_label"`
	Any        any                        `json:"any"`
	Milestones []MilestoneOutput          `json:"milestones"`
	Unrelated  *colorOnly                 `json:"unrelated"`
	NoID       *labelWithoutID            `json:"no_id"`
	unexposed  *BoardLabelOutput
}

// colorOnly carries a label's identity keys and none of the keys read.
type colorOnly struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// labelWithoutID publishes the label keys under no id, so it cannot be
// matched to a captured object.
type labelWithoutID struct {
	Name     string `json:"name"`
	Color    string `json:"color"`
	Archived bool   `json:"archived"`
}

// embeddedObjectsBody is the answer every fill case reads: label 1 under two
// properties with a different key set each time (two renderings of one record
// agree on what both carry, and the walk visits a map in no fixed order),
// label 2, milestones 5 and 6,
// an issue that carries an iid and a title but no expired, and an object with
// a name and a color but a string id.
const embeddedObjectsBody = `{
	"labels": [
		{"id": 1, "name": "bug", "color": "#f00", "description_html": "<p>bug</p>"},
		{"id": 2, "name": "doc", "color": "#00f", "text_color": "#fff", "archived": false}
	],
	"list": {"label": {"id": 1, "name": "bug", "color": "#f00", "archived": true, "description_html": "<p>bug</p>"}},
	"milestones": [
		{"id": 5, "iid": 1, "title": "v1", "expired": true, "project_id": 42, "group_id": null},
		{"id": 6, "iid": 2, "title": "v2", "expired": false, "group_id": 7}
	],
	"issue": {"id": 6, "iid": 9, "title": "an issue", "project_id": 99},
	"odd": {"id": "3", "name": "x", "color": "#000", "archived": true}
}`

// TestFillEmbeddedObjects_CapturedKeys_FillEveryObjectOfItsKind pins how the
// captured keys reach the output: by the object's ID and kind wherever the
// object sits, from the union of the keys its renderings carry, never over a
// value the handler set, and never into an object of another kind that shares
// the ID.
func TestFillEmbeddedObjects_CapturedKeys_FillEveryObjectOfItsKind(t *testing.T) {
	tests := []struct {
		name string
		fill func(*gitlabclient.ResponseCapture, *embeddedObjectsFixture)
		out  embeddedObjectsFixture
		want embeddedObjectsFixture
	}{
		{
			name: "labels_filled_by_id",
			fill: FillEmbeddedLabels[embeddedObjectsFixture],
			out: embeddedObjectsFixture{
				Labels:     []*BoardLabelDetailsOutput{{ID: 1, Name: "bug"}, {ID: 2, Name: "doc", TextColor: "#000"}, nil},
				ListLabel:  &BoardLabelOutput{ID: 1, Name: "bug"},
				Any:        &BoardLabelOutput{ID: 2, Name: "doc"},
				Milestones: []MilestoneOutput{{ID: 1, Title: "v1"}},
				Unrelated:  &colorOnly{ID: 1, Name: "bug"},
				NoID:       &labelWithoutID{Name: "bug"},
				unexposed:  &BoardLabelOutput{ID: 1},
			},
			want: embeddedObjectsFixture{
				Labels: []*BoardLabelDetailsOutput{
					{ID: 1, Name: "bug", DescriptionHTML: "<p>bug</p>", Archived: true},
					{ID: 2, Name: "doc", TextColor: "#000"},
					nil,
				},
				ListLabel:  &BoardLabelOutput{ID: 1, Name: "bug", DescriptionHTML: "<p>bug</p>", Archived: true},
				Any:        &BoardLabelOutput{ID: 2, Name: "doc", TextColor: "#fff"},
				Milestones: []MilestoneOutput{{ID: 1, Title: "v1"}},
				Unrelated:  &colorOnly{ID: 1, Name: "bug"},
				NoID:       &labelWithoutID{Name: "bug"},
				unexposed:  &BoardLabelOutput{ID: 1},
			},
		},
		{
			name: "milestones_filled_by_id_never_from_an_issue",
			fill: FillEmbeddedMilestones[embeddedObjectsFixture],
			out: embeddedObjectsFixture{
				Milestones: []MilestoneOutput{{ID: 5, Title: "v1"}, {ID: 6, Title: "v2"}, {ID: 8}},
				ListLabel:  &BoardLabelOutput{ID: 1},
			},
			want: embeddedObjectsFixture{
				Milestones: []MilestoneOutput{
					{ID: 5, Title: "v1", ProjectID: 42, Expired: true},
					{ID: 6, Title: "v2", GroupID: 7},
					{ID: 8},
				},
				ListLabel: &BoardLabelOutput{ID: 1},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := tt.out
			tt.fill(gitlabclient.CapturedBody([]byte(embeddedObjectsBody)), &out)
			if !reflect.DeepEqual(out, tt.want) {
				t.Errorf("filled =\n%s\nwant\n%s", describeObjects(out), describeObjects(tt.want))
			}
		})
	}
}

// describeObjects renders a fixture as JSON, so a failure names the values
// behind its pointers rather than their addresses.
func describeObjects(f embeddedObjectsFixture) string {
	raw, err := json.Marshal(f)
	if err != nil {
		return err.Error()
	}
	return string(raw)
}

// TestFillEmbeddedObjects_AnswersThatFillNothing pins the answers that leave
// the output as the handler built it: a capture no request filled, a body
// that is not JSON, a body without a single object of the kind (an id that is
// a fraction, a missing identity key), and an output that is nil.
func TestFillEmbeddedObjects_AnswersThatFillNothing(t *testing.T) {
	tests := []struct {
		name    string
		capture *gitlabclient.ResponseCapture
	}{
		{name: "nothing_captured", capture: &gitlabclient.ResponseCapture{}},
		{name: "not_json", capture: gitlabclient.CapturedBody([]byte(`<html>`))},
		{name: "fractional_id", capture: gitlabclient.CapturedBody([]byte(`[{"id": 1.5, "name": "bug", "color": "#f00", "archived": true}]`))},
		{name: "no_color", capture: gitlabclient.CapturedBody([]byte(`[{"id": 1, "name": "bug", "archived": true}]`))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := []*BoardLabelOutput{{ID: 1, Name: "bug", Color: "#f00"}}
			FillEmbeddedLabels(tt.capture, &out)
			if want := (BoardLabelOutput{ID: 1, Name: "bug", Color: "#f00"}); *out[0] != want {
				t.Errorf("filled = %+v, want %+v", *out[0], want)
			}
		})
	}
	t.Run("nil_output", func(t *testing.T) {
		FillEmbeddedLabels[[]*BoardLabelOutput](gitlabclient.CapturedBody([]byte(embeddedObjectsBody)), nil)
	})
}

// labelWithStringID publishes a label's keys under an id that is not an
// integer, so it cannot be matched to a captured object.
type labelWithStringID struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Archived bool   `json:"archived"`
}

// TestFillEmbeddedObjects_ArrayAndUnsettableValues_FillOnlyWhatCanBeSet pins
// the rest of the walk: a label in an array is filled as one in a slice is,
// while a label held by value behind an interface, which reflect cannot set,
// and a struct whose id is not an integer are left as the handler built them.
func TestFillEmbeddedObjects_ArrayAndUnsettableValues_FillOnlyWhatCanBeSet(t *testing.T) {
	type fixture struct {
		Array    [1]BoardLabelOutput `json:"array"`
		ByValue  any                 `json:"by_value"`
		StringID *labelWithStringID  `json:"string_id"`
	}
	out := fixture{
		Array:    [1]BoardLabelOutput{{ID: 2, Name: "doc"}},
		ByValue:  BoardLabelOutput{ID: 2, Name: "doc"},
		StringID: &labelWithStringID{ID: "1", Name: "bug"},
	}
	FillEmbeddedLabels(gitlabclient.CapturedBody([]byte(embeddedObjectsBody)), &out)
	want := fixture{
		Array:    [1]BoardLabelOutput{{ID: 2, Name: "doc", TextColor: "#fff"}},
		ByValue:  BoardLabelOutput{ID: 2, Name: "doc"},
		StringID: &labelWithStringID{ID: "1", Name: "bug"},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("filled = %+v (string id %+v), want %+v (string id %+v)", out, *out.StringID, want, *want.StringID)
	}
}

// TestEmbeddedObjectIndex_KeyThatCannotBeEncoded_IsLeftOut pins that a
// captured value json cannot encode again is left out of the index rather
// than recorded broken. A decoded answer never holds one, so the object is
// handed to record directly.
func TestEmbeddedObjectIndex_KeyThatCannotBeEncoded_IsLeftOut(t *testing.T) {
	index := embeddedObjectIndex{kind: embeddedLabel, objects: map[int64]map[string]json.RawMessage{}}
	index.record(map[string]any{
		"id": json.Number("1"), "name": "bug", "color": "#f00",
		"archived": func() {}, "text_color": "#fff",
	})
	keys := index.objects[1]
	if _, kept := keys["archived"]; kept {
		t.Errorf("archived recorded as %s, want it left out", keys["archived"])
	}
	if string(keys["text_color"]) != `"#fff"` {
		t.Errorf("text_color = %s, want \"#fff\"", keys["text_color"])
	}
}

// TestFillEmbeddedObjects_KeyNullInOneRendering_IsReadFromAnother verifies
// that a key an answer sends as null does not stand for the object: another
// rendering of the same milestone that carries a value is the one read.
func TestFillEmbeddedObjects_KeyNullInOneRendering_IsReadFromAnother(t *testing.T) {
	capture := gitlabclient.CapturedBody([]byte(`[{"id":5,"iid":1,"title":"v1","expired":true,"project_id":null},` +
		`{"id":5,"iid":1,"title":"v1","expired":true,"project_id":42}]`))
	out := []MilestoneOutput{{ID: 5, Title: "v1"}}
	FillEmbeddedMilestones(capture, &out)
	if out[0].ProjectID != 42 {
		t.Errorf("project_id = %d, want 42, the value the second rendering carries", out[0].ProjectID)
	}
}
