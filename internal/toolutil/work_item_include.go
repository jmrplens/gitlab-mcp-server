// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_include.go completes the query client-go reads a work item with,
// so that a call can name the features it wants beside the ones client-go
// asks for, and reads them out of the same answer. The read, its errors and
// the fields client-go decodes stay client-go's.

package toolutil

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"

	retryablehttp "github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// workItemIncludeParam is the input a call names the features in.
const workItemIncludeParam = "include"

// workItemReadOpening is where the selection of the item opens in client-go's
// query of one.
const workItemReadOpening = "workItem(iid: $iid) {"

// WorkItemInclude is the features one read asks for beside client-go's own.
type WorkItemInclude struct {
	names   []string
	capture *gitlabclient.ResponseCapture
}

// WorkItemFeatureNames are the features a read can name, in the order
// [WorkItemFeatures] holds them.
func WorkItemFeatureNames() []string {
	features := reflect.TypeFor[WorkItemFeatures]()
	names := make([]string, features.NumField())
	for i := range names {
		names[i] = jsonName(features.Field(i))
	}
	return names
}

// WorkItemIncludeOverride publishes the features an action offers as the
// values its include input takes.
func WorkItemIncludeOverride(offered []string) InputSchemaOverride {
	values := make([]any, len(offered))
	for i, name := range offered {
		values[i] = name
	}
	return SchemaItemsOverride(workItemIncludeParam, map[string]any{"enum": values})
}

// WorkItemIncludeNeeds returns what each feature a license pays for needs, by
// its path in the include input, for [ActionRoute.WithMemberNeeds]. The tier is
// the one [WorkItemFeatures] tags it with. Those are also the features
// Community Edition's schema lacks, among the ones a read can name: it refuses
// the whole read over one, and an Enterprise Edition instance without the
// license answers null for it
// (ee/app/graphql/ee/types/work_items/widget_interface.rb at v19.7.0-ee).
func WorkItemIncludeNeeds() map[string]string {
	needs := map[string]string{}
	for field := range reflect.TypeFor[WorkItemFeatures]().Fields() {
		if tier := field.Tag.Get("tier"); tier != "" {
			needs[ListValuePath(workItemIncludeParam, jsonName(field))] = tier
		}
	}
	return needs
}

// WorkItemSortNeeds returns what each order of work items a license pays for
// needs, by its path in the sort input of the list and of a saved view, for
// [ActionRoute.WithMemberNeeds]. GitLab builds its WorkItemSort enum from the
// widgets of the edition (app/models/work_items/sorting_keys.rb), and only
// Enterprise Edition's weight, status, health status and linked items widgets
// add these (ee/app/models/work_items/widgets and
// ee/app/models/ee/work_items/widgets/linked_items.rb at v19.7.0-ee), so
// Community Edition refuses a query naming one.
func WorkItemSortNeeds() map[string]string {
	return ValueNeeds("sort", map[string]string{
		"BLOCKING_ISSUES_ASC": "premium", "BLOCKING_ISSUES_DESC": "premium",
		"HEALTH_STATUS_ASC": "ultimate", "HEALTH_STATUS_DESC": "ultimate",
		"STATUS_ASC": "premium", "STATUS_DESC": "premium",
		"WEIGHT_ASC": "premium", "WEIGHT_DESC": "premium",
	})
}

// IncludeWorkItemFeatures prepares a read that names features, refusing one
// the action does not offer. The context it returns is the one the read is
// sent under. A call that names none gets its own context back, and its read
// goes out and is answered as client-go has it.
func IncludeWorkItemFeatures(ctx context.Context, names, offered []string) (context.Context, *WorkItemInclude, error) {
	for _, name := range names {
		if !slices.Contains(offered, name) {
			return ctx, nil, ErrInvalidEnum(workItemIncludeParam, name, offered)
		}
	}
	include := &WorkItemInclude{names: names}
	if len(names) > 0 {
		ctx, include.capture = gitlabclient.WithResponseCapture(ctx)
	}
	return ctx, include, nil
}

// SendWorkItemInclude returns the request option that adds the features of
// include to the query, or nil when the call named none.
//
// They go in a selection of features of their own, under the name included,
// since client-go selects features itself and what GitLab answers has to reach
// client-go under the keys it reads. On Community Edition the fields inside a
// feature that a license pays for stay out, such as the feature flags of
// development: its schema lacks them, and it refuses the whole read over one
// (ee/app/graphql/ee/types/work_items/widgets/development_type.rb at
// v19.7.0-ee).
func SendWorkItemInclude(client *gitlabclient.Client, include *WorkItemInclude) gl.RequestOptionFunc {
	if len(include.names) == 0 {
		return nil
	}
	selection := graphQLSelection{community: client.Build() == edition.BuildCommunity}
	selection.WriteString(" included: features {")
	for field := range reflect.TypeFor[WorkItemFeatures]().Fields() {
		if slices.Contains(include.names, jsonName(field)) {
			selection.writeField(field)
		}
	}
	selection.WriteString(" }")
	return func(req *retryablehttp.Request) error {
		return editGraphQLRequest(req, func(query string, _ map[string]any) (string, error) {
			return insertAfter(query, workItemReadOpening, selection.String())
		})
	}
}

// Features reads the features out of the answer, after a read that succeeded.
// It is nil when the call named none.
func (i *WorkItemInclude) Features() (*WorkItemFeatures, error) {
	var answer struct {
		Data struct {
			Namespace struct {
				WorkItem struct {
					Included *WorkItemFeatures `json:"included"`
				} `json:"workItem"`
			} `json:"namespace"`
		} `json:"data"`
	}
	if len(i.names) > 0 {
		if err := i.capture.Decode(&answer); err != nil {
			return nil, err
		}
	}
	return answer.Data.Namespace.WorkItem.Included, nil
}

// missingFeature matches a feature GitLab says its schema does not have.
var missingFeature = regexp.MustCompile(`Field '(\w+)' doesn't exist on type 'WorkItemFeatures'`)

// Hint says what to change in the include of a read GitLab refused because of
// it, or nothing when the refusal is about something else. Community Edition
// lacks features client-go's own part of the query selects, and refuses the
// read whatever it includes while its build is unknown to this server
// ([WorkItemDocumentForBuild]), so a refusal that names one of those is left
// to say so by itself.
func (i *WorkItemInclude) Hint(err error) string {
	if len(i.names) == 0 {
		return ""
	}
	if ContainsAny(err, "exceeds max complexity") {
		return "include names more than GitLab answers in one query: name fewer widgets, and read the others in another call"
	}
	if !ContainsAny(err, "doesn't exist on type") {
		return ""
	}
	for _, missing := range missingFeature.FindAllStringSubmatch(err.Error(), -1) {
		if !slices.ContainsFunc(i.names, func(name string) bool { return camelCase(name) == missing[1] }) {
			return ""
		}
	}
	return "this GitLab has no such widget, or an older version of it: leave the widget its message is about out of include"
}

// graphQLTag is the struct tag that says how a field is asked for when its
// JSON name in camel case does not: a field with arguments, one GitLab spells
// otherwise, or a whole fragment.
const graphQLTag = "gql"

// graphQLSelection is a selection being written out of the types that decode
// its answer.
type graphQLSelection struct {
	strings.Builder
	// community says the selection is for Community Edition, whose schema has
	// no field a license pays for or another edition alone has.
	community bool
}

// writeObject writes the selection a value of type t is decoded from: each
// field under its JSON name, so what a type decodes is what it publishes, and
// the selection cannot add a field, nor leave one out but for the build.
func (b *graphQLSelection) writeObject(t reflect.Type) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	b.WriteString(" {")
	for field := range t.Fields() {
		if !b.community || field.Tag.Get("tier") == "" && field.Tag.Get("build") == "" {
			b.writeField(field)
		}
	}
	b.WriteString(" }")
}

// writeField writes one field of a selection, with the selection of the object
// it holds.
func (b *graphQLSelection) writeField(field reflect.StructField) {
	name, asked := jsonName(field), field.Tag.Get(graphQLTag)
	if strings.HasPrefix(asked, "...") {
		b.WriteString(" " + asked)
		return
	}
	if asked == "" {
		asked = camelCase(name)
	}
	b.WriteString(" ")
	if asked != name {
		b.WriteString(name + ": ")
	}
	b.WriteString(asked)
	b.writeObject(field.Type)
}

// camelCase is a snake_case name as GraphQL spells it.
func camelCase(name string) string {
	first, rest, _ := strings.Cut(name, "_")
	var b strings.Builder
	b.WriteString(first)
	for word := range strings.SplitSeq(rest, "_") {
		if word != "" {
			b.WriteString(strings.ToUpper(word[:1]) + word[1:])
		}
	}
	return b.String()
}

// encodedInstant matches a field of an encoded feature that holds an instant.
// A quote inside a value is escaped there, so nothing a person wrote matches.
var encodedInstant = regexp.MustCompile(`_at": "[^"]+"`)

// WriteWorkItemFeatures writes the features a read named into the card of the
// item, as the answer carries them but for their instants, which read as
// everywhere else in a card: they are many shapes, and a caller names one to
// read it whole.
func WriteWorkItemFeatures(c *Card, features *WorkItemFeatures) {
	if features == nil {
		return
	}
	if *features == (WorkItemFeatures{}) {
		c.Note("GitLab answered none of the widgets include names: the item has none of them, or the token may not read them.")
		return
	}
	if encoded, err := json.MarshalIndent(features, "", "  "); err == nil {
		c.Fence("Included widgets", "json", encodedInstant.ReplaceAllStringFunc(string(encoded), func(field string) string {
			key, value, _ := strings.Cut(field, `": "`)
			return key + `": "` + FormatTime(strings.TrimSuffix(value, `"`)) + `"`
		}))
	}
}
