// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// GraphQLIncludeParam is the input a caller names optional fields in.
const GraphQLIncludeParam = "include"

// graphQLMaxComplexity is the complexity GitLab refuses an authenticated query
// beyond, AUTHENTICATED_MAX_COMPLEXITY in its app/graphql/gitlab_schema.rb.
const graphQLMaxComplexity = 250

// GraphQLOptionalField is a field a document selects only for a call that asks
// for it: one GitLab may change without notice, one a supported GitLab does
// not have yet, or one that costs a page more than most callers get from it.
type GraphQLOptionalField struct {
	// Name is what a caller asks for the field by, which is the key it is
	// answered under. The document puts the field behind the flag the name
	// gives: due_date behind $withDueDate.
	Name string
	// Cost is what GitLab adds to a query's complexity for the field on one
	// node. The packages' tests hold each to testutil's estimate.
	Cost int
}

// GraphQLOptionalFields are the optional fields of one document.
type GraphQLOptionalFields []GraphQLOptionalField

// flag returns the variable a document puts the field behind.
func (f GraphQLOptionalField) flag() string {
	var b strings.Builder
	b.WriteString("with")
	for word := range strings.SplitSeq(f.Name, "_") {
		b.WriteString(strings.ToUpper(word[:1]) + word[1:])
	}
	return b.String()
}

// GraphQLIncludeName returns the name a call asks for the fields behind flag
// by, tracked_ref for withTrackedRef, or "" for a variable that is not named
// as an optional field's flag. It undoes [GraphQLOptionalField.flag], for a
// reader that has the document and not the fields it was written for.
func GraphQLIncludeName(flag string) string {
	words, named := strings.CutPrefix(flag, "with")
	if !named {
		return ""
	}
	var b strings.Builder
	for i, r := range words {
		if i > 0 && unicode.IsUpper(r) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// graphQLIncluded returns the names a call gave in its include input, in
// either shape [UnmarshalParams] takes a list of strings in: a list, or one
// name on its own. It judges nothing, since a name that is no field was
// refused before there was an answer to ask this about.
func graphQLIncluded(params map[string]any) []string {
	switch given := params[GraphQLIncludeParam].(type) {
	case string:
		return []string{given}
	case []string:
		return given
	case []any:
		names := make([]string, 0, len(given))
		for _, value := range given {
			if name, ok := value.(string); ok {
				names = append(names, name)
			}
		}
		return names
	default:
		return nil
	}
}

// names returns what a caller asks for the fields by.
func (f GraphQLOptionalFields) names() []string {
	names := make([]string, len(f))
	for i, field := range f {
		names[i] = field.Name
	}
	return names
}

// Override publishes the names the include input takes.
func (f GraphQLOptionalFields) Override() InputSchemaOverride {
	values := make([]any, len(f))
	for i, name := range f.names() {
		values[i] = name
	}
	return SchemaItemsOverride(GraphQLIncludeParam, map[string]any{"enum": values})
}

// Select reads the include input a call gave. It returns the flags
// [TrimGraphQLDocument] keeps the named fields for and what the fields cost on
// one node, and refuses a name that is none of them. A name given twice is one
// field.
func (f GraphQLOptionalFields) Select(include []string) (flags []string, cost int, err error) {
	known := f.names()
	for _, name := range include {
		at := slices.Index(known, name)
		if at < 0 {
			return nil, 0, ErrInvalidEnum(GraphQLIncludeParam, name, known)
		}
		if flag := f[at].flag(); !slices.Contains(flags, flag) {
			flags = append(flags, flag)
			cost += f[at].Cost
		}
	}
	return flags, cost, nil
}

// GraphQLPageCost is what a list document costs GitLab without any optional
// field: Fixed for what surrounds the connection, and PerPage for the
// connection itself, which GitLab charges once and then again in proportion to
// the page size, a full page of a hundred items costing it twice.
type GraphQLPageCost struct {
	Fixed, PerPage int
}

// complexity returns what GitLab computes for a page of size items whose
// nodes cost extra more.
func (c GraphQLPageCost) complexity(extra, size int) int {
	return c.Fixed + (c.PerPage+extra)*(GraphQLMaxFirst+size)/GraphQLMaxFirst
}

// Refuse answers a page GitLab would refuse as too complex, before it is
// asked, with the largest page that fits. variables are the call's, whose
// first or last is the page size, and extra what [GraphQLOptionalFields.Select]
// returned. GitLab's own refusal says only that the query is too complex, and
// neither input a caller could change.
func (c GraphQLPageCost) Refuse(variables map[string]any, extra int) error {
	size, param := 0, ""
	for _, name := range []string{"first", "last"} {
		if given, ok := variables[name].(int); ok {
			size, param = given, name
		}
	}
	if c.complexity(extra, size) <= graphQLMaxComplexity {
		return nil
	}
	fits := size
	for fits > 0 && c.complexity(extra, fits) > graphQLMaxComplexity {
		fits--
	}
	if fits == 0 {
		return fmt.Errorf("%s asks for more than GitLab answers in one query, however small the page: name fewer fields", GraphQLIncludeParam)
	}
	return fmt.Errorf("%s asks for more than GitLab answers in one query for a page of %d items: send %s %d or less, or name fewer fields",
		GraphQLIncludeParam, size, param, fits)
}
