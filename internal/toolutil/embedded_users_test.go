// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"reflect"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// embeddedUsersFixture is an output shaped like the ones handlers build: a
// merge request author with bot, a list of basic users, a user behind an
// interface, a pointer-typed key, a user with custom attributes, and an
// object that names an ID without a username, which is not a user and must
// be left alone.
type embeddedUsersFixture struct {
	Author    *MergeRequestAuthorOutput `json:"author"`
	Assignees []*BasicUserOutput        `json:"assignees"`
	Owner     any                       `json:"owner"`
	Pointer   *pointerUser              `json:"pointer"`
	Creator   *attributedUser           `json:"creator"`
	Project   *projectLike              `json:"project"`
	unexposed *BasicUserOutput
}

// pointerUser is a user whose captured keys are pointer-typed fields, with a
// bot field of a kind the captured value cannot be stored in and a field
// published under no name that shares the name of a captured key.
type pointerUser struct {
	ID          int64   `json:"id"`
	Username    string  `json:"username"`
	PublicEmail *string `json:"public_email,omitempty"`
	Locked      *bool   `json:"locked,omitempty"`
	Bot         int     `json:"bot,omitempty"`
	WebURL      string  `json:"-"`
}

// attributedUser is a user that publishes custom_attributes.
type attributedUser struct {
	ID               int64                   `json:"id"`
	Username         string                  `json:"username"`
	CustomAttributes []CustomAttributeOutput `json:"custom_attributes,omitempty"`
}

// projectLike names an ID and a web_url but no username.
type projectLike struct {
	ID     int64  `json:"id"`
	WebURL string `json:"web_url"`
}

// embeddedUsersBody is the answer every fill case reads: users 1, 2, 4 and
// 5, user 1 twice with a different set of keys each time, and an object with
// no username.
const embeddedUsersBody = `{
	"author": {"id": 1, "username": "a", "public_email": "a@example.com", "locked": true, "bot": true,
		"avatar_url": "https://a.png", "web_url": "https://gitlab.example.com/a"},
	"assignees": [
		{"id": 2, "username": "b", "public_email": "", "locked": false, "web_url": "https://gitlab.example.com/b"},
		{"id": 1, "username": "a", "public_email": "a@example.com"}
	],
	"project": {"id": 3, "web_url": "https://gitlab.example.com/g/p"},
	"owner": {"id": 4, "username": "d", "public_email": null, "locked": true, "bot": "yes", "web_url": "https://gitlab.example.com/d"},
	"creator": {"id": 5, "username": "e", "custom_attributes": [{"key": "team", "value": "core"}]}
}`

// TestFillEmbeddedUsers_CapturedKeys_FillEveryUserByID pins how the captured
// keys reach the output: by the user's ID wherever the user sits, never over a
// value the handler set, never into a struct that is not a user nor into a
// field published under no name, and only into a field whose type can hold
// the captured value.
func TestFillEmbeddedUsers_CapturedKeys_FillEveryUserByID(t *testing.T) {
	tests := []struct {
		name string
		out  embeddedUsersFixture
		want embeddedUsersFixture
	}{
		{
			name: "every_user_filled_by_id",
			out: embeddedUsersFixture{
				Author:    &MergeRequestAuthorOutput{ID: 1, Username: "a"},
				Assignees: []*BasicUserOutput{{ID: 2, Username: "b"}, {ID: 1, Username: "a"}, nil},
				Owner:     &BasicUserOutput{ID: 4, Username: "d"},
				Pointer:   &pointerUser{ID: 4, Username: "d", Bot: 0},
				Creator:   &attributedUser{ID: 5, Username: "e"},
				Project:   &projectLike{ID: 3},
				unexposed: &BasicUserOutput{ID: 1, Username: "a"},
			},
			want: embeddedUsersFixture{
				Author: &MergeRequestAuthorOutput{
					ID: 1, Username: "a", PublicEmail: "a@example.com", Locked: true, Bot: true,
					AvatarURL: "https://a.png", WebURL: "https://gitlab.example.com/a",
				},
				Assignees: []*BasicUserOutput{
					{ID: 2, Username: "b", WebURL: "https://gitlab.example.com/b"},
					{
						ID: 1, Username: "a", PublicEmail: "a@example.com", Locked: true,
						AvatarURL: "https://a.png", WebURL: "https://gitlab.example.com/a",
					},
					nil,
				},
				Owner:     &BasicUserOutput{ID: 4, Username: "d", Locked: true, WebURL: "https://gitlab.example.com/d"},
				Pointer:   &pointerUser{ID: 4, Username: "d", Locked: new(true)},
				Creator:   &attributedUser{ID: 5, Username: "e", CustomAttributes: []CustomAttributeOutput{{Key: "team", Value: "core"}}},
				Project:   &projectLike{ID: 3},
				unexposed: &BasicUserOutput{ID: 1, Username: "a"},
			},
		},
		{
			name: "value_set_by_handler_kept",
			out: embeddedUsersFixture{
				Author: &MergeRequestAuthorOutput{ID: 1, Username: "a", WebURL: "https://kept", AvatarURL: "https://kept.png"},
			},
			want: embeddedUsersFixture{
				Author: &MergeRequestAuthorOutput{
					ID: 1, Username: "a", PublicEmail: "a@example.com", Locked: true, Bot: true,
					AvatarURL: "https://kept.png", WebURL: "https://kept",
				},
			},
		},
		{
			name: "user_the_answer_did_not_carry_left_zero",
			out:  embeddedUsersFixture{Author: &MergeRequestAuthorOutput{ID: 9, Username: "z"}},
			want: embeddedUsersFixture{Author: &MergeRequestAuthorOutput{ID: 9, Username: "z"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := tt.out
			FillEmbeddedUsers(gitlabclient.CapturedBody([]byte(embeddedUsersBody)), &out)
			if !reflect.DeepEqual(out, tt.want) {
				t.Errorf("filled =\n%s\nwant\n%s", describeFixture(out), describeFixture(tt.want))
			}
		})
	}
}

// describeFixture renders a fixture as JSON, so a failure names the values
// behind its pointers rather than their addresses.
func describeFixture(f embeddedUsersFixture) string {
	raw, err := json.Marshal(f)
	if err != nil {
		return err.Error()
	}
	return string(raw)
}

// TestFillEmbeddedUsers_AnswersThatFillNothing pins the answers that leave the
// output as the handler built it: a capture no request filled, a body that is
// not JSON, a body with no value at all, a scalar body, and a body without a
// single user, where an id that is a string, a fraction or beyond int64, a
// missing id and a username that is not a string each disqualify an object.
// A body the SDK accepted with bytes after its value is read as the SDK read
// it.
func TestFillEmbeddedUsers_AnswersThatFillNothing(t *testing.T) {
	tests := []struct {
		name    string
		capture *gitlabclient.ResponseCapture
		want    BasicUserOutput
	}{
		{"nothing_captured", &gitlabclient.ResponseCapture{}, BasicUserOutput{ID: 1, Username: "a"}},
		{"not_json", gitlabclient.CapturedBody([]byte(`<html>`)), BasicUserOutput{ID: 1, Username: "a"}},
		{"empty_body", gitlabclient.CapturedBody(nil), BasicUserOutput{ID: 1, Username: "a"}},
		{"scalar_body", gitlabclient.CapturedBody([]byte(`"text"`)), BasicUserOutput{ID: 1, Username: "a"}},
		{
			"no_user",
			gitlabclient.CapturedBody([]byte(`[{"id":"1","username":"a","locked":true},{"id":1.5,"username":"a","locked":true},` +
				`{"id":100000000000000000001,"username":"a","locked":true},` +
				`{"id":1,"locked":true},{"id":1,"username":null,"locked":true},{"id":1,"username":7,"locked":true}]`)),
			BasicUserOutput{ID: 1, Username: "a"},
		},
		{
			"trailing_bytes_after_the_value",
			gitlabclient.CapturedBody([]byte(`{"id":1,"username":"a","locked":true} trailing`)),
			BasicUserOutput{ID: 1, Username: "a", Locked: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user := BasicUserOutput{ID: 1, Username: "a"}
			FillEmbeddedUsers(tt.capture, &user)
			if user != tt.want {
				t.Errorf("user = %+v, want %+v", user, tt.want)
			}
		})
	}
}

// TestFillEmbeddedUsers_IDBeyondFloatPrecision_MatchesItsOwnUser pins that the
// answer's IDs are read with every digit: 9007199254740993 and
// 9007199254740992 are one number as a float64, so a reader that decoded the
// answer's numbers as floats would hand the keys of one user to the other.
func TestFillEmbeddedUsers_IDBeyondFloatPrecision_MatchesItsOwnUser(t *testing.T) {
	capture := gitlabclient.CapturedBody([]byte(`[{"id":9007199254740993,"username":"a","locked":true},` +
		`{"id":9007199254740992,"username":"b","public_email":"b@example.com"}]`))
	out := []BasicUserOutput{{ID: 9007199254740993, Username: "a"}, {ID: 9007199254740992, Username: "b"}}
	FillEmbeddedUsers(capture, &out)
	want := []BasicUserOutput{
		{ID: 9007199254740993, Username: "a", Locked: true},
		{ID: 9007199254740992, Username: "b", PublicEmail: "b@example.com"},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("filled = %+v, want %+v", out, want)
	}
}

// userShapesFixture holds the shapes the fill walks past or declines: a user
// in an array, a user stored by value behind an interface, and two structs
// that name an id and a username of kinds no user output declares.
type userShapesFixture struct {
	Pair       [1]BasicUserOutput `json:"pair"`
	ByValue    any                `json:"by_value"`
	TextID     *textIDUser        `json:"text_id"`
	NumberName *numberNameUser    `json:"number_name"`
}

// textIDUser names its id as a string, so it is not read as a user.
type textIDUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Locked   bool   `json:"locked"`
}

// numberNameUser names its username as a number, so it is not read as a user.
type numberNameUser struct {
	ID       int64 `json:"id"`
	Username int   `json:"username"`
	Locked   bool  `json:"locked"`
}

// TestFillEmbeddedUsers_OutputShapes_FillOnlyAddressableUsers pins how the
// fill reads the output's own shape: a user inside an array is filled like
// one inside a slice; a user stored by value behind an interface cannot be
// set through it and keeps what the handler built; and a struct whose id is
// not an integer, or whose username is not a string, is not a user at all,
// even when the answer carries a user with that ID.
func TestFillEmbeddedUsers_OutputShapes_FillOnlyAddressableUsers(t *testing.T) {
	capture := `{"id":1,"username":"a","locked":true}`
	tests := []struct {
		name string
		out  userShapesFixture
		want userShapesFixture
	}{
		{
			name: "user_in_an_array_filled",
			out:  userShapesFixture{Pair: [1]BasicUserOutput{{ID: 1, Username: "a"}}},
			want: userShapesFixture{Pair: [1]BasicUserOutput{{ID: 1, Username: "a", Locked: true}}},
		},
		{
			name: "user_by_value_behind_an_interface_left_alone",
			out:  userShapesFixture{ByValue: BasicUserOutput{ID: 1, Username: "a"}},
			want: userShapesFixture{ByValue: BasicUserOutput{ID: 1, Username: "a"}},
		},
		{
			name: "id_that_is_not_an_integer_is_not_a_user",
			out:  userShapesFixture{TextID: &textIDUser{ID: "1", Username: "a"}},
			want: userShapesFixture{TextID: &textIDUser{ID: "1", Username: "a"}},
		},
		{
			name: "username_that_is_not_a_string_is_not_a_user",
			out:  userShapesFixture{NumberName: &numberNameUser{ID: 1, Username: 7}},
			want: userShapesFixture{NumberName: &numberNameUser{ID: 1, Username: 7}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := tt.out
			FillEmbeddedUsers(gitlabclient.CapturedBody([]byte(capture)), &out)
			if !reflect.DeepEqual(out, tt.want) {
				t.Errorf("filled = %+v, want %+v", out, tt.want)
			}
		})
	}
}

// TestEmbeddedUserIndex_KeyThatCannotBeEncoded_IsLeftOut pins that a key
// whose decoded value does not encode back to JSON is left out of the index
// rather than kept as an empty value. The one decode of a captured answer
// never yields such a value, so the case is built by hand: a number literal
// that is not a valid number.
func TestEmbeddedUserIndex_KeyThatCannotBeEncoded_IsLeftOut(t *testing.T) {
	index := embeddedUserIndex{}
	index.record(map[string]any{
		"id":           json.Number("1"),
		"username":     "a",
		"public_email": json.Number("not a number"),
		"locked":       true,
	})
	keys := index[1]
	if _, kept := keys["public_email"]; kept {
		t.Errorf("public_email kept as %q, want it left out", keys["public_email"])
	}
	if got := string(keys["locked"]); got != "true" {
		t.Errorf("locked = %q, want true", got)
	}
}

// TestFillEmbeddedUsers_NilOutput_IsLeftAlone verifies that a nil output is
// not dereferenced: the call returning without a panic is the assertion.
func TestFillEmbeddedUsers_NilOutput_IsLeftAlone(t *testing.T) {
	defer func() {
		if recovered := recover(); recovered != nil {
			t.Errorf("FillEmbeddedUsers panicked on a nil output: %v", recovered)
		}
	}()
	var out *BasicUserOutput
	FillEmbeddedUsers(gitlabclient.CapturedBody([]byte(`{"id":1,"username":"a"}`)), out)
}

// TestFillEmbeddedUsers_KeyNullInOneRendering_IsReadFromAnother verifies that
// a key an answer sends as null does not stand for the user: another rendering
// of the same user that carries a value is the one read.
func TestFillEmbeddedUsers_KeyNullInOneRendering_IsReadFromAnother(t *testing.T) {
	capture := gitlabclient.CapturedBody([]byte(`[{"id":1,"username":"a","public_email":null},` +
		`{"id":1,"username":"a","public_email":"a@example.com"}]`))
	user := BasicUserOutput{ID: 1, Username: "a"}
	FillEmbeddedUsers(capture, &user)
	if user.PublicEmail != "a@example.com" {
		t.Errorf("public_email = %q, want the value the second rendering carries", user.PublicEmail)
	}
}
