// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"reflect"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// An embedded user is a user GitLab renders inside another object: a merge
// request's author and reviewers, an issue's assignees, the user who awarded
// an emoji or created a membership. GitLab renders every one of them with
// lib/api/entities/user_basic.rb or an entity built on it (UserSafe below it,
// MergeRequestAuthor and UserPublic above it), and client-go decodes them into
// structs that leave out what this file reads: BasicUser carries neither
// public_email, locked nor custom_attributes, MergeRequest's author carries
// no bot, the author of a commit comment or a snippet is decoded into a
// struct that carries no avatar_url or web_url either, and a board list's
// assignee into one that carries no public_email.
//
// The keys are read from the captured response (ADR-0021) by the user's ID
// rather than by the user's position in the object, because one answer names
// the same user under several properties (the author of a merge request is
// often its assignee and its merge user too) and GitLab renders the same
// record each time: the keys read here are attributes of the user, not of
// the place the user is named. That is what lets one reader serve every
// output that embeds a user, where a positional reader would mirror the
// structure of each response.
//
// The client-go structs whose keys this stands in for are declared in the
// 1:1 audit's waits table (cmd/audit_1to1/internal/waits), one LacksKey per
// struct and key, so the client-go release that models one of them fails the
// gate on the day it is pinned and the fill can give way to the SDK's field.

// embeddedUserKeyNames are the keys [FillEmbeddedUsers] reads off a captured
// user and copies into an output field with the same JSON name. Each is sent
// by the entity that renders the user: public_email, locked, avatar_url and
// web_url on UserBasic, public_email alone on UserSafe, bot on
// MergeRequestAuthor and UserPublic, and custom_attributes on UserBasic when
// the request asked with with_custom_attributes.
var embeddedUserKeyNames = []string{"public_email", "locked", "bot", "avatar_url", "web_url", "custom_attributes"} //nolint:gochecknoglobals // a fixed list of GitLab key names

// embeddedUserIndex holds, per user ID, the keys a captured answer sent on
// that user, each kept as JSON re-encoded from the one decode of the answer,
// in which a number is a [json.Number] and so keeps every digit GitLab sent.
type embeddedUserIndex map[int64]map[string]json.RawMessage

// collect walks the decoded answer in memory and records every user it holds.
// The answer is decoded once, by [FillEmbeddedUsers], so a subtree is never
// decoded again at each level it is nested under. An object is a user when it
// carries an integer id and a string username, which no other object GitLab
// renders does: a project and a group name themselves by path, and a
// namespace by its path and kind.
func (index embeddedUserIndex) collect(value any) {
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

// record keeps the keys of one object if it is a user. A user named twice
// gains the keys each rendering adds, since a UserSafe rendering of a user
// carries fewer keys than a UserBasic one of the same user; two renderings of
// one answer read the same record, so they never disagree on a key, and the
// value kept is whichever was read first.
func (index embeddedUserIndex) record(object map[string]any) {
	number, isNumber := object["id"].(json.Number)
	if !isNumber {
		return
	}
	id, err := number.Int64()
	if err != nil {
		return
	}
	if _, isString := object["username"].(string); !isString {
		return
	}
	keys := index[id]
	if keys == nil {
		keys = map[string]json.RawMessage{}
		index[id] = keys
	}
	for _, name := range embeddedUserKeyNames {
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

// FillEmbeddedUsers copies, into every embedded user out holds, the keys the
// captured answer sent on that user and the SDK's struct did not carry. out is
// the output the handler built from the same answer.
//
// An output struct is an embedded user when it has a field whose JSON name is
// id, of an integer kind, and one whose JSON name is username, of string
// kind; its fields named public_email, locked, bot, avatar_url, web_url and
// custom_attributes are the ones filled. A field is filled only while it
// holds its zero value, so a value the handler read from the SDK is never
// replaced, and a user the answer did not carry keeps the zero values, which
// every such field publishes as omitted.
//
// It returns nothing because nothing it reads can fail once the SDK call it
// follows succeeded: the capture transport recorded that answer, and
// [gitlabclient.ResponseCapture.DecodeValue] reads it the way client-go read
// it. A capture nothing filled, which only a handler that never made its
// request could hand it, holds no user, and fills nothing. A captured key
// whose value the output field cannot hold is left out the same way, which
// GitLab's entities never send.
func FillEmbeddedUsers[T any](capture *gitlabclient.ResponseCapture, out *T) {
	if out == nil {
		return
	}
	var body any
	if capture.DecodeValue(&body) != nil {
		return
	}
	index := embeddedUserIndex{}
	index.collect(body)
	if len(index) == 0 {
		return
	}
	index.fill(reflect.ValueOf(out).Elem())
}

// fill walks one output value and fills every embedded user it finds.
func (index embeddedUserIndex) fill(value reflect.Value) {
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
		index.fillStruct(value)
	}
}

// fillStruct fills one struct if it is an embedded user, and walks its
// exported fields for users nested deeper.
func (index embeddedUserIndex) fillStruct(value reflect.Value) {
	if value.CanSet() {
		if id, ok := embeddedUserID(value); ok {
			index.fillUser(value, index[id])
		}
	}
	for i := range value.NumField() {
		if value.Type().Field(i).IsExported() {
			index.fill(value.Field(i))
		}
	}
}

// embeddedUserID reports the ID of a struct shaped as a user, by the JSON
// names of its own fields.
func embeddedUserID(value reflect.Value) (int64, bool) {
	var id int64
	var hasID, hasUsername bool
	for i := range value.NumField() {
		field := value.Type().Field(i)
		switch jsonName(field) {
		case "id":
			if value.Field(i).CanInt() {
				id, hasID = value.Field(i).Int(), true
			}
		case "username":
			hasUsername = field.Type.Kind() == reflect.String
		}
	}
	return id, hasID && hasUsername
}

// fillUser copies the captured keys of one user into the struct's fields of
// the same JSON names that still hold their zero value.
func (index embeddedUserIndex) fillUser(value reflect.Value, keys map[string]json.RawMessage) {
	if len(keys) == 0 {
		return
	}
	for i := range value.NumField() {
		field := value.Field(i)
		captured, present := keys[jsonName(value.Type().Field(i))]
		if !present || !field.IsZero() {
			continue
		}
		setCapturedKey(field, captured)
	}
}

// setCapturedKey stores a captured value in a field by decoding it into the
// field's type, the way the field would have read the key had the output's
// own type decoded the answer, and leaves the field alone when that type
// cannot hold the value: a boolean GitLab sent is never stored in a number,
// nor a list in a string.
func setCapturedKey(field reflect.Value, captured json.RawMessage) {
	target := reflect.New(field.Type())
	if json.Unmarshal(captured, target.Interface()) != nil {
		return
	}
	field.Set(target.Elem())
}

// jsonName is the name a field is published under, or "" for one that is not.
func jsonName(field reflect.StructField) string {
	tag, ok := field.Tag.Lookup("json")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "-" {
		return ""
	}
	return name
}
