// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"path"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// RegisterMetaCatalog registers visible meta-tools from the canonical
// action catalog. Each catalog group becomes one visible MCP meta-tool
// whose name matches the group ToolName and whose routes come from the
// group's [actioncatalog.Group.ActionMap]. Read-only groups use
// [toolutil.AddReadOnlyMetaTool] so the registered annotations reflect
// the read-only semantics; mutating groups use [toolutil.AddMetaTool].
// Nil server or catalog inputs are accepted as no-ops.
func RegisterMetaCatalog(server *mcp.Server, catalog *actioncatalog.Catalog) {
	// There is deliberately no nil guard in front of this loop. Either nil is
	// already a no-op one call down — Groups() answers nil for a nil catalog,
	// and AddMetaTool and AddReadOnlyMetaTool both refuse a nil server — so an
	// early return here decided nothing any caller could observe, which is a
	// branch no test can hold to its meaning. The contract is stated by
	// [TestRegisterMetaCatalog_NilInputs] instead, over all three nil
	// combinations, so the day one of those refusals goes away it fails there
	// rather than passing here. Its sibling in RegisterIndividualCatalogTools
	// keeps its guard, since mcp.AddTool dereferences the server it is given.
	calls := MetaActionCalls(catalog)
	for _, group := range catalog.Groups() {
		formatResult := group.FormatResult
		if formatResult == nil {
			formatResult = markdownForResult
		}
		formatResult = toolutil.WithResolvedNextSteps(formatResult, calls)
		if group.ReadOnly {
			toolutil.AddReadOnlyMetaTool(server, group.ToolName, group.Description, group.ActionMap(), group.Icons, formatResult)
			continue
		}
		toolutil.AddMetaTool(server, group.ToolName, group.Description, group.ActionMap(), group.Icons, formatResult)
	}
}

// servedGroupDescription returns the description of a group without what it
// says of the actions the instance does not have, which the group was built
// without: a Free session was told that deployment_approve_or_reject cannot be
// reversed and which params it takes, and the call was refused. The curated
// text is written over the widest catalog.
//
// It is the instance that is read, its tier, its build and its class, and not
// what an operator or a token's scopes take out of the catalog later, such as
// read-only mode: the writes are half of what most sentences of the text are
// about, and what would be left of those says little.
func servedGroupDescription(specGroup ActionSpecGroup) string {
	served := make(map[string]bool, len(specGroup.Actions))
	for _, spec := range specGroup.Actions {
		served[spec.Name] = true
	}
	actions := describedActions{known: catalogMetaToolActions[specGroup.ToolName], served: served}
	return actions.narrow(specGroup.Description)
}

// describedActions is what a meta tool's description may name: every action of
// its group, and the ones the instance has.
type describedActions struct{ known, served map[string]bool }

// The parts of a line of a description that name actions. A name is written
// alone, or as a pattern for a family ("*_delete", "bulk_import_*"), and names
// are listed with a slash or a comma between them.
var (
	actionToken   = regexp.MustCompile(`[A-Za-z0-9_*.]+`)
	actionListSep = regexp.MustCompile(`^(?: ?/ ?|, )$`)
	actionHead    = regexp.MustCompile(`^([a-z0-9_*]+)(?: \(.*\))?$`)
	proseLabel    = regexp.MustCompile(`^(?:- )?[A-Z][A-Za-z ]+: `)
)

// narrow takes out of a description what names an action the session lacks: the
// line of its params, its place in a list of names, and the sentence or the
// parenthesis that is about it alone. The line that opens a list of entries
// goes with the last of them. A description that names none is returned as it is.
func (d describedActions) narrow(description string) string {
	if !d.lacksAny() {
		return description
	}
	var kept []string
	// opener is where the line that opens the entries being read is in kept,
	// for as long as none of them is.
	const none = -1
	opener := none
	lines := strings.Split(description, "\n")
	for i, line := range lines {
		isEntry := strings.HasPrefix(line, "- ")
		if !isEntry && opener != none {
			kept = kept[:opener]
			opener = none
			if line == "" {
				continue
			}
		}
		narrowed := d.line(line)
		if narrowed == "" && line != "" {
			continue
		}
		if isEntry {
			opener = none
		} else if line != "" && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "- ") {
			opener = len(kept)
		}
		kept = append(kept, narrowed)
	}
	if opener != none {
		kept = kept[:opener]
	}
	return strings.TrimRight(strings.Join(kept, "\n"), "\n")
}

// lacksAny reports whether the session is without an action of the group.
func (d describedActions) lacksAny() bool {
	for name := range d.known {
		if !d.served[name] {
			return true
		}
	}
	return false
}

// matches returns the actions of the group a name stands for, itself or the
// ones its pattern takes, and how many of them the session holds. A star that
// marks a required param, "project_id*", is no pattern. A param written with its
// action, "hook_add.url", stands for the action.
func (d describedActions) matches(name string) (actions, held int) {
	name, _, _ = strings.Cut(name, ".")
	if strings.HasSuffix(name, "*") && !strings.HasSuffix(name, "_*") {
		return 0, 0
	}
	for action := range d.known {
		// A pattern is made of the characters actionToken and actionHead take,
		// none of which path.Match can find malformed.
		if matched, _ := path.Match(name, action); !matched {
			continue
		}
		actions++
		if d.served[action] {
			held++
		}
	}
	return actions, held
}

// names reports whether a word names an action of the group or a family of
// them.
func (d describedActions) names(word string) bool {
	actions, _ := d.matches(word)
	return actions > 0
}

// lacks reports whether a name stands for actions the session has none of.
func (d describedActions) lacks(name string) bool {
	actions, held := d.matches(name)
	return actions > 0 && held == 0
}

// isHeading reports whether a line opens a section rather than says something
// of its own.
func isHeading(line string) bool {
	return strings.HasSuffix(line, ":") && !strings.HasPrefix(line, "- ")
}

// line narrows one line, to nothing when all of it is about what the session
// lacks.
func (d describedActions) line(line string) string {
	if isHeading(line) {
		return line
	}
	if head, tail, isEntry := d.entry(line); isEntry {
		if head == "" {
			return ""
		}
		return strings.TrimRight("- "+head+d.prose(tail), " ")
	}
	label := proseLabel.FindString(line)
	body := line[len(label):]
	kept := d.prose(body)
	if kept == "" && body != "" {
		return ""
	}
	return strings.TrimRight(label+kept, " ")
}

// entry splits a line that says which params some actions take, "- get /
// delete: project_id*", into the names the session has, joined as they were,
// and what follows them. It is not one when anything else opens the line.
func (d describedActions) entry(line string) (head, tail string, isEntry bool) {
	body, isBullet := strings.CutPrefix(line, "- ")
	if !isBullet {
		return "", "", false
	}
	end := topLevelIndex(body, ":")
	if end < 0 {
		end = len(body)
	}
	separator := " / "
	if topLevelIndex(body[:end], separator) < 0 {
		separator = ", "
	}
	var kept []string
	for _, element := range splitTopLevel(body[:end], separator) {
		match := actionHead.FindStringSubmatch(element)
		if len(match) < 2 || !d.names(match[1]) {
			return "", "", false
		}
		if !d.lacks(match[1]) {
			kept = append(kept, element)
		}
	}
	return strings.Join(kept, separator), body[end:], true
}

// prose narrows running text sentence by sentence.
func (d describedActions) prose(text string) string {
	var kept strings.Builder
	for _, sentence := range splitSentences(text) {
		kept.WriteString(d.sentence(sentence))
	}
	return kept.String()
}

// sentence narrows one sentence: a list of names loses the ones the session
// lacks, a parenthesis with nothing left goes, and the sentence goes when what
// it is about, an action named alone or a whole list, does.
func (d describedActions) sentence(sentence string) string {
	var kept strings.Builder
	for sentence != "" {
		open, end := firstParenthesis(sentence)
		plain, stands := d.listed(sentence[:open])
		if !stands {
			return ""
		}
		if open == end {
			kept.WriteString(plain)
			break
		}
		inner := sentence[open+1 : end]
		narrowed := d.prose(inner)
		switch {
		case narrowed == inner:
			kept.WriteString(plain + sentence[open:end+1])
		case strings.TrimSpace(narrowed) == "":
			kept.WriteString(strings.TrimRight(plain, " "))
		default:
			kept.WriteString(plain + "(" + strings.TrimRight(narrowed, ". ") + ")")
		}
		sentence = sentence[end+1:]
	}
	return kept.String()
}

// listed takes the names the session lacks out of the lists text holds, and
// reports false when a whole list or an action named alone is one of them. A
// word such as "delete" names an action in a list of names, or with a param of
// it, "delete.force": alone it is the verb.
func (d describedActions) listed(text string) (kept string, stands bool) {
	var out strings.Builder
	written := 0
	words := actionToken.FindAllStringIndex(text, -1)
	for first := 0; first < len(words); {
		last := first
		for last+1 < len(words) && d.names(wordAt(text, words[last])) && d.names(wordAt(text, words[last+1])) &&
			actionListSep.MatchString(text[words[last][1]:words[last+1][0]]) {
			last++
		}
		if last == first && !strings.ContainsAny(wordAt(text, words[first]), "_.") {
			first++
			continue
		}
		out.WriteString(text[written:words[first][0]])
		held := 0
		for i := first; i <= last; i++ {
			name := wordAt(text, words[i])
			if d.lacks(name) {
				continue
			}
			if held > 0 {
				out.WriteString(text[words[i-1][1]:words[i][0]])
			}
			held++
			out.WriteString(name)
		}
		if held == 0 {
			return "", false
		}
		written = words[last][0] + len(wordAt(text, words[last]))
		first = last + 1
	}
	return out.String() + text[written:], true
}

// wordAt is the word at a place of text, without the period that ends a
// sentence.
func wordAt(text string, at []int) string {
	return strings.TrimRight(text[at[0]:at[1]], ".")
}

// splitSentences splits text after each period that a space follows outside a
// parenthesis, each sentence with the space that ends it.
func splitSentences(text string) []string {
	var sentences []string
	depth, start := 0, 0
	for i := range len(text) {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ' ':
			if depth == 0 && i > 0 && text[i-1] == '.' {
				sentences = append(sentences, text[start:i+1])
				start = i + 1
			}
		}
	}
	return append(sentences, text[start:])
}

// firstParenthesis is where the first parenthesis of text opens and closes, or
// the length of a text that holds none, or none that closes, twice.
func firstParenthesis(text string) (opens, closes int) {
	opens = strings.IndexByte(text, '(')
	depth := 0
	for i := max(opens, 0); i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return opens, i
			}
		}
	}
	return len(text), len(text)
}

// topLevelIndex is the index of the first separator outside a parenthesis, or
// -1.
func topLevelIndex(text, separator string) int {
	depth := 0
	for i := range len(text) {
		switch {
		case text[i] == '(':
			depth++
		case text[i] == ')':
			depth--
		case depth == 0 && strings.HasPrefix(text[i:], separator):
			return i
		}
	}
	return -1
}

// splitTopLevel splits text at every separator outside a parenthesis.
func splitTopLevel(text, separator string) []string {
	var parts []string
	for at := topLevelIndex(text, separator); at >= 0; at = topLevelIndex(text, separator) {
		parts = append(parts, text[:at])
		text = text[at+len(separator):]
	}
	return append(parts, text)
}

// MetaActionCalls answers how the meta surface calls each action of catalog:
// the meta tool of the action's group with the action's name within it,
// "gitlab_issue with action 'update'" for issue.update (issue 1325). The meta
// tool's action argument refuses a canonical ID, so a next step written as one
// was a call the model could not make as written. An action catalog does not
// hold, which the surface therefore does not serve, is not answered, and the
// step that names it is left as it was written.
func MetaActionCalls(catalog *actioncatalog.Catalog) toolutil.ActionCallResolver {
	calls := make(map[string]string)
	for _, action := range catalog.Actions() {
		calls[string(action.ID)] = action.ToolName + " with action '" + action.Name + "'"
	}
	return func(actionID string) (string, bool) {
		call, ok := calls[actionID]
		return call, ok
	}
}
