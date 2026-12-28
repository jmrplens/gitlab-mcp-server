// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// own_words_test covers the words a query has to say before the search scores
// an action that lists them: how a query may write one, that the table fits the
// catalog, and that the names of an action find it.
package dynamic

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/freshness"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestSpellsOwnWord_Spellings verifies that a query says an own word as the
// table writes it, in each regular plural, in the possessive, with one letter
// of either wrong when the word is long enough, with the punctuation of a
// sentence around it, and in no other way.
func TestSpellsOwnWord_Spellings(t *testing.T) {
	for _, tt := range []struct {
		name string
		raw  string
		word string
		want bool
	}{
		{name: "the word", raw: "finding", word: "finding", want: true},
		{name: "plural in s", raw: "types", word: "type", want: true},
		{name: "plural in ies", raw: "vulnerabilities", word: "vulnerability", want: true},
		{name: "possessive", raw: "finding's", word: "finding", want: true},
		{name: "one letter wrong", raw: "findng", word: "finding", want: true},
		{name: "one letter wrong in the plural", raw: "findngs", word: "finding", want: true},
		{name: "one letter wrong in the plural in ies", raw: "vulnerabilties", word: "vulnerability", want: true},
		{name: "one letter wrong in the plural of a short word", raw: "tapes", word: "type", want: false},
		{name: "two letters wrong in the plural", raw: "findgs", word: "finding", want: false},
		{name: "a question mark after it", raw: "finding?", word: "finding", want: true},
		{name: "a question mark after the plural", raw: "findings?", word: "finding", want: true},
		{name: "a comma after the possessive", raw: "finding's,", word: "finding", want: true},
		{name: "a typographic apostrophe", raw: "finding\u2019s", word: "finding", want: true},
		{name: "possessive of a short word", raw: "kind's", word: "kind", want: true},
		{name: "possessive of a short word, typographic", raw: "kind\u2019s", word: "kind", want: true},
		{name: "in quotes", raw: `"finding"`, word: "finding", want: true},
		{name: "in parentheses", raw: "(soc2)", word: "soc2", want: true},
		{name: "punctuation alone", raw: "?", word: "s3", want: false},
		{name: "two letters wrong", raw: "findg", word: "finding", want: false},
		{name: "one letter wrong at the least length", raw: "leakd", word: "leaked", want: true},
		{name: "one letter wrong in a short word", raw: "tape", word: "type", want: false},
		{name: "one letter wrong one below the least length", raw: "shard", word: "sharp", want: false},
		{name: "the singular of a plural word", raw: "type", word: "types", want: false},
		{name: "another word", raw: "schedule", word: "finding", want: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := spellsOwnWord(tt.raw, tt.word); got != tt.want {
				t.Errorf("spellsOwnWord(%q, %q) = %t, want %t", tt.raw, tt.word, got, tt.want)
			}
		})
	}
}

// TestSearch_OwnWords_AskedBeforeScoring verifies that an action with own words
// is left out of a query that says none of them, although its name spells every
// word asked, that it is found by a query that says one, or every word of an
// entry of several, that an entry for a name said alone is not said by a query
// with one word more, and that an action with no own words is found by any. The
// first query matches nothing better, so it also reaches the fuzzy pass.
func TestSearch_OwnWords_AskedBeforeScoring(t *testing.T) {
	handler := func(context.Context, map[string]any) (any, error) { return struct{}{}, nil }
	schema := map[string]any{"type": "object"}
	registry := NewRegistry(map[string]toolutil.ActionMap{
		"gitlab_security_finding": {
			"external_issue_create": {Handler: handler, InputSchema: schema},
			"state_dismiss":         {Handler: handler, InputSchema: schema},
			"list":                  {Handler: handler, InputSchema: schema},
		},
	})
	for _, tt := range []struct {
		name  string
		query string
		id    string
		want  bool
	}{
		{name: "none of its words", query: "dismiss", id: "security_finding.state_dismiss", want: false},
		{name: "one of its words", query: "dismiss finding", id: "security_finding.state_dismiss", want: true},
		{name: "one of its words at the end of a question", query: "how do I dismiss findings?", id: "security_finding.state_dismiss", want: true},
		{name: "one of its words in the plural and misspelled", query: "dismiss findngs", id: "security_finding.state_dismiss", want: true},
		{name: "part of an entry of several words", query: "external issue", id: "security_finding.external_issue_create", want: false},
		{name: "every word of an entry in another order", query: "create external issues", id: "security_finding.external_issue_create", want: true},
		{name: "a name said alone", query: "dismiss the states", id: "security_finding.state_dismiss", want: true},
		{name: "part of a name said alone", query: "state", id: "security_finding.state_dismiss", want: false},
		{name: "a name said alone with one word more", query: "dismiss approval state", id: "security_finding.state_dismiss", want: false},
		{name: "no own words", query: "security list", id: "security_finding.list", want: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, output, err := registry.Search(t.Context(), nil, SearchInput{Query: tt.query, Limit: 5})
			if err != nil {
				t.Fatalf("Search(%q) error = %v", tt.query, err)
			}
			got := slices.ContainsFunc(output.Results, func(result SearchResult) bool { return result.ID == tt.id })
			if got != tt.want {
				t.Errorf("Search(%q) finds %s: %t, want %t: %+v", tt.query, tt.id, got, tt.want, output.Results)
			}
		})
	}
}

// TestSearch_OwnWords_WrittenAsAPersonWrites verifies that a query of the full
// catalog whose own word ends a question, or is misspelled in the plural, still
// finds the action the word is of among the default results.
func TestSearch_OwnWords_WrittenAsAPersonWrites(t *testing.T) {
	registry := NewRegistryFromCatalog(mustCachedCatalog(t, true))
	for query, id := range map[string]string{
		"get security finding":             "security_finding.get",
		"get security findings":            "security_finding.get",
		"get security findngs":             "security_finding.get",
		"get a security finding?":          "security_finding.get",
		"dismiss security findings?":       "security_finding.state_dismiss",
		"list compliance violations?":      "compliance.violation_list",
		"list the compliance framworks":    "compliance.framework_list",
		"list audit streaming destnations": "audit_event.stream_list_group",
	} {
		t.Run(query, func(t *testing.T) {
			_, output, err := registry.Search(t.Context(), nil, SearchInput{Query: query})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if !slices.ContainsFunc(output.Results, func(result SearchResult) bool { return result.ID == id }) {
				t.Errorf("Search() does not find %s: %+v", id, output.Results)
			}
		})
	}
}

// TestOwnWords_EveryAlias_SaysOne verifies that each entry of [ownWords] names
// an action of the full catalog, that no action is under two entries, and that
// every alias of an action it names says one of its words, since an alias that
// says none would find nothing.
func TestOwnWords_EveryAlias_SaysOne(t *testing.T) {
	registry := NewRegistryFromCatalog(mustCachedCatalog(t, true))
	named := make(map[string]string)
	for prefix, words := range ownWords {
		t.Run(prefix, func(t *testing.T) {
			found := false
			for _, entry := range registry.entries {
				if !strings.HasPrefix(entry.ID, prefix) {
					continue
				}
				found = true
				if other, twice := named[entry.ID]; twice {
					t.Errorf("%s is under %q and %q", entry.ID, other, prefix)
				}
				named[entry.ID] = prefix
				for _, alias := range entry.Aliases {
					if !entry.askedForBy(normalizeSearchTerms(alias)) {
						t.Errorf("the alias %q of %s says none of %v", alias, entry.ID, words)
					}
				}
			}
			if !found {
				t.Errorf("the catalog holds no action under %q", prefix)
			}
		})
	}
}

// TestOwnWords_EveryName_FindsItsAction verifies, for every action with own
// words and at each paid tier that serves it, that find returns the action
// among its default results for the words of its ID, for its action name alone
// and for each of its aliases. The actions come from the catalog, so one added
// to the table later is held too.
//
// A name that says nothing of its own is not expected to find the action. It
// is one whose every word an action outside the table spells in its ID, so the
// query names that one: "issue create" is issue.create. The ID and the aliases
// get no such exception, since each has to find its action.
func TestOwnWords_EveryName_FindsItsAction(t *testing.T) {
	t.Parallel()
	assertOwnNamesFind(t, func(entry actionEntry, says func(string) bool) []string {
		names := append([]string{strings.Join(splitSearchFieldWords(entry.ID), " ")}, entry.Aliases...)
		if action := strings.Join(splitSearchFieldWords(entry.Action), " "); says(action) {
			names = append(names, action)
		}
		return names
	})
}

// TestOwnWords_GraphQLName_FindsItsAction verifies the same for the name
// GitLab gives what the action does: the words of the root field of each query
// or mutation its handler sends on every call. The names are read from the
// committed request record, which the top of a stack refreshes.
//
// A root field such as "group" says nothing of the action's own and is left
// out by the same rule. The field read below it is not held here, because the
// record gives it under the alias its document uses.
func TestOwnWords_GraphQLName_FindsItsAction(t *testing.T) {
	t.Parallel()
	freshness.SkipIfDeferred(t)
	fields := recordedRootFields(t)
	assertOwnNamesFind(t, func(entry actionEntry, says func(string) bool) []string {
		recorded, ok := fields[entry.ID]
		if !ok {
			t.Errorf("the request record holds no %s; run make gen-action-grants", entry.ID)
		}
		var names []string
		for _, field := range recorded {
			if name := camelCaseWords(field); says(name) {
				names = append(names, name)
			}
		}
		return names
	})
}

// assertOwnNamesFind asks find for every name namesOf returns for each action
// with own words, in the catalog of each paid tier, and fails for one that
// does not return its action among the default results. namesOf is given what
// tells whether a name says something of the action's own.
func assertOwnNamesFind(t *testing.T, namesOf func(entry actionEntry, says func(string) bool) []string) {
	t.Helper()
	for _, served := range []exampleCatalog{{name: "premium", tier: edition.Premium}, {name: "ultimate", tier: edition.Ultimate}} {
		registry := NewRegistryFromCatalog(buildServedCatalog(t, served))
		says := func(name string) bool { return !namedOutsideTheTable(registry, name) }
		for _, entry := range registry.entries {
			if len(entry.OwnWords) == 0 {
				continue
			}
			names := dedupeStrings(namesOf(entry, says))
			t.Run(served.name+"/"+entry.ID, func(t *testing.T) {
				t.Parallel()
				for _, name := range names {
					matches, err := registry.searchMatches(t.Context(), name, 0, false)
					if err != nil {
						t.Fatalf("searchMatches(%q) error = %v", name, err)
					}
					if !slices.ContainsFunc(matches, func(match scoredActionEntry) bool { return match.entry.ID == entry.ID }) {
						t.Errorf("find %q does not return %s, whose own words are %q", name, entry.ID, entry.OwnWords)
					}
				}
			})
		}
	}
}

// namedOutsideTheTable reports whether one action with no own words spells
// every word of name in its ID.
func namedOutsideTheTable(registry *Registry, name string) bool {
	terms := normalizeSearchTerms(name)
	return slices.ContainsFunc(registry.entries, func(entry actionEntry) bool {
		return len(entry.OwnWords) == 0 && !slices.ContainsFunc(terms, func(term searchTerm) bool {
			return !slices.Contains(entry.Document.IDWords, term.Raw)
		})
	})
}

// recordedRootFields reads, by action ID, the root fields of the GraphQL
// documents a handler sends on every call out of
// docs/development/action-requests.json. An action that sends none is there
// with no field.
func recordedRootFields(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "development", "action-requests.json"))
	if err != nil {
		t.Fatalf("read the action request record: %v", err)
	}
	var record struct {
		Actions []struct {
			ID       string `json:"id"`
			Requests []struct {
				Class      string   `json:"class"`
				RootFields []string `json:"root_fields"`
			} `json:"requests"`
		} `json:"actions"`
	}
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatalf("decode the action request record: %v", err)
	}
	fields := make(map[string][]string, len(record.Actions))
	for _, action := range record.Actions {
		fields[action.ID] = nil
		for _, request := range action.Requests {
			if request.Class == "mandatory" {
				fields[action.ID] = append(fields[action.ID], request.RootFields...)
			}
		}
	}
	return fields
}

// camelCaseWords spells a camel case name, such as securityFindingDismiss, in
// words.
func camelCaseWords(name string) string {
	var words strings.Builder
	for _, letter := range name {
		if unicode.IsUpper(letter) {
			words.WriteByte(' ')
		}
		words.WriteRune(unicode.ToLower(letter))
	}
	return words.String()
}
