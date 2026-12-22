// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"reflect"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// Labels and milestones are embedded in other objects the way users are: a
// board names its labels and its lists' labels, a label event the label it
// added or removed, a release the milestones it belongs to. GitLab renders the
// label with lib/api/entities/label_basic.rb and the milestone of a release
// with lib/api/entities/milestone_with_stats.rb, and client-go decodes each
// into a struct that leaves keys of that entity out: LabelEventLabel and
// LabelDetails carry no archived, Label and LabelEventLabel no
// description_html, and ReleaseMilestone neither group_id nor expired.
//
// They are read here from the captured response (ADR-0021) by the object's ID,
// for the reason [FillEmbeddedUsers] gives: one answer can name the same label
// under several properties (a board's labels and the label of one of its
// lists), and every rendering of it reads the same record. Each kind names the
// keys that make a captured object and an output struct one of its kind, so a
// label is never filled from a milestone that shares its ID, nor an issue from
// a milestone.

// embeddedKind is one kind of object GitLab embeds, told apart by the keys it
// carries, with the keys read off it.
type embeddedKind struct {
	// identity are the keys, besides an integer id, that an object of the
	// kind carries in the answer and that an output struct of the kind
	// publishes. No other object GitLab renders carries all of them.
	identity []string
	// keys are the keys copied into an output field of the same JSON name.
	keys []string
}

// embeddedLabel is a label as LabelBasic renders it: a name and a color,
// which no other entity carries together.
var embeddedLabel = embeddedKind{ //nolint:gochecknoglobals // a fixed list of GitLab key names
	identity: []string{"name", "color"},
	keys:     []string{"text_color", "description_html", "archived"},
}

// embeddedMilestone is a milestone as Milestone and MilestoneWithStats render
// it: an iid, a title and the expired flag, which an issue, the one other
// object with an iid and a title, does not carry.
var embeddedMilestone = embeddedKind{ //nolint:gochecknoglobals // a fixed list of GitLab key names
	identity: []string{"iid", "title", "expired"},
	keys:     []string{"expired", "group_id", "project_id"},
}

// FillEmbeddedLabels copies, into every embedded label out holds, the keys of
// [embeddedLabel] the captured answer sent on that label and the SDK's struct
// did not carry. A field is filled only while it holds its zero value, as
// [FillEmbeddedUsers] does, and nothing it reads can fail once the SDK call
// it follows succeeded.
func FillEmbeddedLabels[T any](capture *gitlabclient.ResponseCapture, out *T) {
	fillEmbedded(capture, out, embeddedLabel)
}

// FillEmbeddedMilestones does the same for every embedded milestone out holds,
// with the keys of [embeddedMilestone].
func FillEmbeddedMilestones[T any](capture *gitlabclient.ResponseCapture, out *T) {
	fillEmbedded(capture, out, embeddedMilestone)
}

// fillEmbedded indexes the captured answer's objects of one kind by ID and
// fills the output's structs of that kind from it.
func fillEmbedded[T any](capture *gitlabclient.ResponseCapture, out *T, kind embeddedKind) {
	if out == nil {
		return
	}
	var body any
	if capture.DecodeValue(&body) != nil {
		return
	}
	index := embeddedObjectIndex{kind: kind, objects: map[int64]map[string]json.RawMessage{}}
	index.collect(body)
	if len(index.objects) == 0 {
		return
	}
	index.fill(reflect.ValueOf(out).Elem())
}

// embeddedObjectIndex holds, per object ID, the keys a captured answer sent on
// the objects of one kind, each re-encoded from the one decode of the answer.
type embeddedObjectIndex struct {
	kind    embeddedKind
	objects map[int64]map[string]json.RawMessage
}

// collect walks the decoded answer and records every object of the kind.
func (index embeddedObjectIndex) collect(value any) {
	switch node := value.(type) {
	case map[string]any:
		index.record(node)
		for _, child := range node {
			index.collect(child)
		}
	case []any:
		for _, child := range node {
			index.collect(child)
		}
	}
}

// record keeps the keys of one object if it is of the kind. Two renderings of
// one object in an answer read the same record, so the value kept is
// whichever was read first.
func (index embeddedObjectIndex) record(object map[string]any) {
	number, isNumber := object["id"].(json.Number)
	if !isNumber {
		return
	}
	id, err := number.Int64()
	if err != nil {
		return
	}
	for _, name := range index.kind.identity {
		if _, present := object[name]; !present {
			return
		}
	}
	keys := index.objects[id]
	if keys == nil {
		keys = map[string]json.RawMessage{}
		index.objects[id] = keys
	}
	for _, name := range index.kind.keys {
		value, present := object[name]
		if !present || value == nil {
			continue
		}
		if _, kept := keys[name]; kept {
			continue
		}
		if encoded, encodeErr := json.Marshal(value); encodeErr == nil {
			keys[name] = encoded
		}
	}
}

// fill walks one output value and fills every object of the kind it finds.
func (index embeddedObjectIndex) fill(value reflect.Value) {
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !value.IsNil() {
			index.fill(value.Elem())
		}
	case reflect.Slice, reflect.Array:
		for i := range value.Len() {
			index.fill(value.Index(i))
		}
	case reflect.Struct:
		if value.CanSet() {
			if id, ok := index.objectID(value); ok {
				fillCapturedKeys(value, index.objects[id])
			}
		}
		for i := range value.NumField() {
			if value.Type().Field(i).IsExported() {
				index.fill(value.Field(i))
			}
		}
	}
}

// objectID reports the ID of a struct whose own fields publish an integer id
// and every identity key of the kind.
func (index embeddedObjectIndex) objectID(value reflect.Value) (int64, bool) {
	var id int64
	var hasID bool
	names := map[string]bool{}
	for i := range value.NumField() {
		name := jsonName(value.Type().Field(i))
		names[name] = true
		if name == "id" && value.Field(i).CanInt() {
			id, hasID = value.Field(i).Int(), true
		}
	}
	if !hasID {
		return 0, false
	}
	for _, name := range index.kind.identity {
		if !names[name] {
			return 0, false
		}
	}
	return id, true
}

// fillCapturedKeys copies the captured keys of one object into the struct's
// fields of the same JSON names that still hold their zero value.
func fillCapturedKeys(value reflect.Value, keys map[string]json.RawMessage) {
	for i := range value.NumField() {
		field := value.Field(i)
		captured, present := keys[jsonName(value.Type().Field(i))]
		if !present || !field.IsZero() {
			continue
		}
		setCapturedKey(field, captured)
	}
}
