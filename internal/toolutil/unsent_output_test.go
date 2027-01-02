// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
)

// unsentInner is an object and a list entry of [unsentOutput].
type unsentInner struct {
	ID        int64 `json:"id"`
	Receptive bool  `json:"receptive" build:"ee"`
}

// unsentOutput is an output with the shapes a field only an Enterprise Edition
// sends takes: written whatever it holds, left out when it is empty, below an
// object, and in the entries of a list.
type unsentOutput struct {
	Lock    bool          `json:"lock" build:"ee"`
	ID      int64         `json:"id"`
	Admin   bool          `json:"admin"`
	Auditor bool          `json:"auditor" tier:"premium"`
	Pending int64         `json:"pending" build:"ee"`
	Omitted bool          `json:"omitted,omitempty" build:"ee"`
	Sent    *bool         `json:"sent,omitempty" build:"ee"`
	Agent   *unsentInner  `json:"agent"`
	Agents  []unsentInner `json:"agents"`
	Name    string        `json:"name"`
	Minutes *int64        `json:"minutes" build:"gitlab.com"`
}

// TestUnsentOutputFields_EachBuild_ListsWhatItNeverSends verifies the fields an
// answer must not state: on a Community Edition, the ones the build lacks and
// the output writes whatever they hold, at every depth, and none of the ones it
// leaves out when they are empty; on an Enterprise Edition that is not
// GitLab.com, the ones GitLab.com alone sends; and on GitLab.com, and on a
// build nobody read, none, since GitLab may have sent the zero.
func TestUnsentOutputFields_EachBuild_ListsWhatItNeverSends(t *testing.T) {
	cases := []struct {
		name  string
		rt    reflect.Type
		build edition.Build
		want  []string
	}{
		{
			name: "Community Edition", rt: reflect.TypeFor[unsentOutput](), build: edition.BuildCommunity,
			want: []string{"agent.receptive", "agents[].receptive", "auditor", "lock", "minutes", "pending"},
		},
		{name: "a pointer to the output", rt: reflect.TypeFor[*unsentInner](), build: edition.BuildCommunity, want: []string{"receptive"}},
		{name: "an output every build sends whole", rt: reflect.TypeFor[struct {
			ID int64 `json:"id"`
		}](), build: edition.BuildCommunity},
		{name: "an Enterprise Edition", rt: reflect.TypeFor[unsentOutput](), build: edition.BuildEnterprise, want: []string{"minutes"}},
		{name: "GitLab.com", rt: reflect.TypeFor[unsentOutput](), build: edition.BuildGitLabDotCom},
		{name: "a build nobody read", rt: reflect.TypeFor[unsentOutput](), build: edition.BuildUnknown},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := UnsentOutputFields(testCase.rt, testCase.build)

			if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, testCase.want) {
				t.Errorf("UnsentOutputFields() = %v, want %v", names, testCase.want)
			}
		})
	}
}

// TestFinishToolResult_UnsentFields_AreLeftOutWhereTheyHoldNothing verifies the
// answer of a Community Edition states no value for a key its GitLab never
// sent, at any depth and keeping the order of the rest, while a value that is
// there stays, since only GitLab can have sent it, and so does a zero of a field
// every build sends. An answer with nothing to leave out keeps its type.
func TestFinishToolResult_UnsentFields_AreLeftOutWhereTheyHoldNothing(t *testing.T) {
	sent := false
	cases := []struct {
		name   string
		unsent map[string]bool
		output any
		want   string
	}{
		{
			name: "Community Edition", unsent: UnsentOutputFields(reflect.TypeFor[unsentOutput](), edition.BuildCommunity),
			output: unsentOutput{ID: 7, Sent: &sent, Agent: &unsentInner{ID: 1}, Agents: []unsentInner{{ID: 2}, {ID: 3, Receptive: true}}, Name: "<a>"},
			want:   `{"id":7,"admin":false,"sent":false,"agent":{"id":1},"agents":[{"id":2},{"id":3,"receptive":true}],"name":"<a>"}`,
		},
		{
			name: "values a GitLab of that build sent", unsent: map[string]bool{"lock": true, "pending": true, "minutes": true},
			output: unsentOutput{Lock: true, Pending: 4},
			want:   `{"lock":true,"id":0,"admin":false,"auditor":false,"pending":4,"agent":null,"agents":null,"name":""}`,
		},
		{
			name: "an Enterprise Edition", unsent: UnsentOutputFields(reflect.TypeFor[unsentOutput](), edition.BuildEnterprise),
			output: unsentOutput{ID: 7},
			want:   `{"lock":false,"id":7,"admin":false,"auditor":false,"pending":0,"agent":null,"agents":null,"name":""}`,
		},
		{
			name:   "GitLab.com",
			output: unsentOutput{ID: 7},
			want:   `{"lock":false,"id":7,"admin":false,"auditor":false,"pending":0,"agent":null,"agents":null,"name":"","minutes":null}`,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			formatted := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}

			_, structured := FinishToolResult(formatted, testCase.output, ActionRoute{UnsentOutput: testCase.unsent}, nil)

			encoded, err := json.Marshal(structured)
			if err != nil {
				t.Fatalf("encoding the structured output: %v", err)
			}
			var got, want any
			if err = json.Unmarshal(encoded, &got); err != nil {
				t.Fatalf("decoding the structured output: %v", err)
			}
			if err = json.Unmarshal([]byte(testCase.want), &want); err != nil {
				t.Fatalf("decoding the expectation: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("structured output = %s, want %s", encoded, testCase.want)
			}
		})
	}
}

// unsentCommit is an output that names its own canonical resource and has a
// field only an Enterprise Edition sends.
type unsentCommit struct {
	selfNamedCommit
	Lock bool `json:"lock" build:"ee"`
}

// TestFinishToolResult_AnOutputThatNamesItself_StillDoesWithoutAnUnsentField
// verifies that leaving a key out of an answer leaves the rest of the output
// as it was to what runs next: the resource embedded after it carries the URI
// the output names, not the reference the call gave, and the same JSON the
// structured output is.
func TestFinishToolResult_AnOutputThatNamesItself_StillDoesWithoutAnUnsentField(t *testing.T) {
	route := ActionRoute{
		EmbeddedResource: "gitlab://project/{project_id}/commit/{sha}",
		UnsentOutput:     UnsentOutputFields(reflect.TypeFor[unsentCommit](), edition.BuildCommunity),
	}
	formatted := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "commit"}}}

	result, structured := FinishToolResult(formatted, unsentCommit{SHA: "0123abcd"}, route, map[string]any{"project_id": "42", "sha": "main"})

	const want = `{"id":"0123abcd"}`
	encoded, err := json.Marshal(structured)
	if err != nil || string(encoded) != want {
		t.Errorf("structured output = %s, %v; want %s", encoded, err, want)
	}
	if len(result.Content) != 2 {
		t.Fatalf("content blocks = %d, want the text and the resource", len(result.Content))
	}
	embedded, ok := result.Content[1].(*mcp.EmbeddedResource)
	if !ok {
		t.Fatalf("second block = %T, want *mcp.EmbeddedResource", result.Content[1])
	}
	if embedded.Resource.URI != "gitlab://project/42/commit/0123abcd" || embedded.Resource.Text != want {
		t.Errorf("embedded %s holding %s, want the commit's own URI and %s", embedded.Resource.URI, embedded.Resource.Text, want)
	}
}

// TestWithoutUnsentFields_WhatItCannotRead_ComesBackAsItCame verifies the
// outputs the pass leaves to the encoder that runs next: one that does not
// encode, one with nothing to leave out, and a document cut short at either of
// the two places it is read.
func TestWithoutUnsentFields_WhatItCannotRead_ComesBackAsItCame(t *testing.T) {
	route := ActionRoute{UnsentOutput: map[string]bool{"lock": true}}
	channel := make(chan int)
	if got := withoutUnsentFields(channel, route); got != any(channel) {
		t.Errorf("withoutUnsentFields() = %v for a value JSON cannot hold, want it back", got)
	}
	inner := unsentInner{ID: 1}
	if got := withoutUnsentFields(inner, route); got != any(inner) {
		t.Errorf("withoutUnsentFields() = %#v with nothing to leave out, want the typed output", got)
	}
	for _, document := range []string{`{"id":1,"lock":`, `{"lock":false,"id"`, `{"lock":false}]`} {
		t.Run(document, func(t *testing.T) {
			got, dropped := dropEmptyMembers([]byte(document), route.UnsentOutput)
			if dropped || string(got) != document {
				t.Errorf("dropEmptyMembers() = %s, %t; want the document back and nothing dropped", got, dropped)
			}
		})
	}
}

// TestDropEmptyMembers_KeepsTheOrderAndEveryOtherMember verifies what is left
// reads as it did: the order of the members, a number with every digit, a name
// of an unsent field at another depth, and a list or an object under the name of
// one, which says something even when it is empty.
func TestDropEmptyMembers_KeepsTheOrderAndEveryOtherMember(t *testing.T) {
	document := `{"lock":null,"z":12345678901234567890,"a":{"lock":false},"text":"","plan":"","count":0,"list":[],"b":[[{"lock":false}]]}`
	unsent := map[string]bool{"lock": true, "plan": true, "count": true, "list": true}

	got, dropped := dropEmptyMembers([]byte(document), unsent)

	want := `{"z":12345678901234567890,"a":{"lock":false},"text":"","list":[],"b":[[{"lock":false}]]}`
	if !dropped || string(got) != want {
		t.Errorf("dropEmptyMembers() = %s, %t; want %s", got, dropped, want)
	}
}
