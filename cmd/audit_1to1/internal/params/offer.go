// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

import (
	"slices"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/shared"
)

// offerer says whether an input of the actions reaching one route can place
// a param GitLab declares there.
type offerer struct {
	schemas map[string]map[string]any
	aliases map[string]map[string]string
	actions []string
}

// offers reports whether any of the actions' inputs offers param.
//
// A param is found among an input's fields by name, since the inputs here
// spell a param the way GitLab does, or under the field an alias R-REQUIRED
// declares names for it. A param with brackets is found under the one name an
// input flattens it to (`not[author_id]` as `not_author_id`, which is how
// every negated filter here is spelled) or through the nested schema of the
// field it sits under (`custom_headers[key]` as the key property of the items
// of `custom_headers`). The placement rules of R-REQUIRED pass over a
// bracketed name, which is why this one reads it.
func (o offerer) offers(param string) bool {
	for _, action := range o.actions {
		properties := schemaProperties(o.schemas[action])
		name := param
		if alias, aliased := o.aliases[action][param]; aliased {
			name = alias
		}
		if _, offered := properties[name]; offered {
			return true
		}
		if !strings.Contains(param, "[") {
			continue
		}
		if _, flattened := properties[shared.NormalizeSDKTag(param)]; flattened || nestedOffers(properties, param) {
			return true
		}
	}
	return false
}

// nestedOffers reports whether the schema properties hold the bracketed
// param through the field each segment names, a list's items read through.
func nestedOffers(properties map[string]any, param string) bool {
	segments := paramSegments(param)
	last := len(segments) - 1
	for _, segment := range segments[:last] {
		node, declared := properties[segment].(map[string]any)
		if !declared {
			return false
		}
		properties = schemaProperties(itemsOf(node))
	}
	_, declared := properties[segments[last]]
	return declared
}

// paramSegments are the names a param's brackets nest, outermost first, and
// the param alone when it has none.
func paramSegments(param string) []string {
	return strings.Split(strings.NewReplacer("[]", "", "]", "").Replace(param), "[")
}

// filterVariants are the containers of a list whose members carry the names of
// the list's plain filters: the negated ones, the ones any of which may match,
// and the dates relative to now (`relative_date_filters[closed_after][unit]`
// beside `closed_after`).
var filterVariants = []string{"not", "or", "relative_date_filters"}

// closedUnder is the field among properties that could be the one an input
// closed a gap with, and empty when none could. offers finds a param by the
// name GitLab gives it, and an input seldom keeps that name for a widget: it
// spells `features[notes][discussion_locked]` as discussion_locked. So a gap
// is looked for under the end of the param, alone and with each name it sits
// under (award_emoji_name), under each container (status for `status[name]`)
// and under the GraphQL argument that carries it, in the case an input
// writes. A field named some other way is not seen.
//
// The features every widget of a work item sits under names none of them, and
// the names inside a [filterVariants] container are those of the plain
// filters, which an input offers beside it, so neither is looked for. A
// container the input has as an object was already read through its members,
// and is still a gap for the one it lacks.
func closedUnder(properties map[string]any, param, argument string) string {
	segments := paramSegments(param)
	if segments[0] == "features" && len(segments) > 1 {
		segments = segments[1:]
	}
	names := []string{shared.NormalizeSDKTag(strings.TrimSuffix(argument[strings.LastIndexAny(argument, ".(")+1:], ")")), segments[0]}
	if !slices.Contains(filterVariants, segments[0]) {
		names = append(names, segments[:len(segments)-1]...)
		for from := range segments {
			names = append(names, strings.Join(segments[from:], "_"))
		}
	}
	for _, name := range names {
		if node, declared := properties[name].(map[string]any); declared && len(schemaProperties(itemsOf(node))) == 0 {
			return name
		}
	}
	return ""
}

// itemsOf returns the schema a list's elements are held to, or the node
// itself for anything that is not a list.
func itemsOf(node map[string]any) map[string]any {
	if items, isList := node["items"].(map[string]any); isList {
		return items
	}
	return node
}

// schemaProperties returns the properties of a schema node.
func schemaProperties(schema map[string]any) map[string]any {
	properties, _ := schema["properties"].(map[string]any)
	return properties
}
