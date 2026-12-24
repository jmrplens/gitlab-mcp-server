// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// graphQLBlanks are what GraphQL reads as nothing inside a line: blanks, commas
// and the byte order mark, which it takes anywhere between two tokens.
const graphQLBlanks = " \t,\uFEFF"

// graphQLLineRest matches what may follow the last token of a line: blanks, a
// comment and a carriage return, which ends the line whether or not a line
// feed follows it.
var graphQLLineRest = regexp.MustCompile("^[" + graphQLBlanks + "]*(?:#[^\r\n]*)?\r?")

// TrimGraphQLDocument returns the part of document one call sends: the
// variables it gives a value to, the arguments that spend them, and the
// optional selections include names.
//
// GitLab refuses a whole document that names an argument or a field it does
// not have, whether or not the variable behind it was given and even under
// @include(if: false). A document naming every filter GitLab 19.7 has would
// therefore stop working on 19.6 for a caller who used none of them. Trimmed,
// the document a caller sends names only what that caller asked for, so an
// input left out changes nothing on the wire and the oldest GitLab a call
// works on is decided by the inputs it uses.
//
// The document stays one constant that names everything, which is what the
// schema gates and the audits read. It holds one operation, and:
//
//   - an argument, or a field of an input object, whose whole value is a
//     nullable variable with no default is taken out when the call gives the
//     variable no value. One with a default stays, since a call that leaves
//     it out asks for the default, and so does a non-null one, so a call that
//     forgets it is told so by GitLab rather than answered for something else;
//   - a selection under @include(if: $flag) is taken out unless include names
//     the flag, and sent without the directive when it does. The flag is a
//     Boolean variable passed to nothing else, so it never reaches GitLab;
//   - a selection set nothing is left of selects __typename, since GraphQL has
//     no empty one. The field above it stays, so its answer still tells an
//     object that is not there from one nothing was asked of;
//   - a variable is declared when what is left spends it, and only then.
//
// It reads tokens rather than lines, so how the document is laid out decides
// nothing, and a valid document stays valid. One shape is outside that: a
// fragment definition is never taken out, so a document must not leave its
// only spread of one behind a flag. The test of cmd/internal/graphqldocs that
// trims every document of this repository holds both.
func TrimGraphQLDocument(document string, variables map[string]any, include ...string) string {
	t := graphQLTrimmer{
		document: document,
		tokens:   graphQLTokens(document),
		include:  include,
	}
	t.unset = t.omittable()
	for given := range variables {
		delete(t.unset, given)
	}
	return t.trim()
}

// graphQLSpan is where a token starts in a document and where it ends.
type graphQLSpan struct {
	start, end int
}

// graphQLTokens returns the tokens of a document: everything but its blanks,
// its line ends and its comments. A string is one token whatever it holds, so
// nothing written inside one is read as GraphQL.
func graphQLTokens(document string) []graphQLSpan {
	var tokens []graphQLSpan
	for i := 0; i < len(document); {
		start := i
		switch r, size := utf8.DecodeRuneInString(document[i:]); r {
		case ' ', '\t', '\r', '\n', ',', '\uFEFF':
			i += size
			continue
		case '#':
			i += len(graphQLLineRest.FindString(document[i:]))
			continue
		case '"':
			i = graphQLStringEnd(document, i)
		default:
			i = graphQLWordEnd(document, i)
		}
		tokens = append(tokens, graphQLSpan{start, i})
	}
	return tokens
}

// graphQLWordEnd returns where the token at i ends when it is no string: a
// name, a number, the dots of a fragment, or a punctuator of one byte.
func graphQLWordEnd(document string, i int) int {
	if strings.HasPrefix(document[i:], "...") {
		return i + len("...")
	}
	number := strings.IndexByte("-0123456789", document[i]) >= 0
	if !number && !isGraphQLNameByte(document[i]) {
		return i + 1
	}
	for i++; i < len(document); i++ {
		if !isGraphQLNameByte(document[i]) && (!number || strings.IndexByte("+-.", document[i]) < 0) {
			break
		}
	}
	return i
}

// graphQLStringEnd returns where the string at i ends. A block string ends at
// the first three quotes no backslash stands before, and any other at the
// first quote that is not escaped.
func graphQLStringEnd(document string, i int) int {
	const block = `"""`
	if !strings.HasPrefix(document[i:], block) {
		for i++; i < len(document) && document[i] != '"'; i++ {
			if document[i] == '\\' {
				i++
			}
		}
		return min(i+1, len(document))
	}
	for i += len(block); ; {
		next := strings.Index(document[i:], block)
		if next < 0 {
			return len(document)
		}
		i += next + len(block)
		if document[i-len(block)-1] != '\\' {
			return i
		}
	}
}

// graphQLTrimmer takes tokens out of a document. The readers below each take
// the index of a construct's first token and return the index after its last,
// and every one moves on by at least a token, so a document that is not
// GraphQL ends the reading too.
type graphQLTrimmer struct {
	document string
	tokens   []graphQLSpan
	include  []string
	// unset holds the variables whose arguments go.
	unset map[string]bool
	// cuts never overlap: what cuts a construct drops the cuts made inside it.
	cuts []graphQLCut
}

// graphQLCut takes out the tokens from one index up to another, and puts a
// token in their place when it carries one.
type graphQLCut struct {
	from, to int
	put      string
}

// at returns the token at i, or nothing past the last one.
func (t *graphQLTrimmer) at(i int) string {
	if i >= len(t.tokens) {
		return ""
	}
	return t.document[t.tokens[i].start:t.tokens[i].end]
}

// omittable returns the variables that stand for nothing when a call leaves
// them out: the ones declared nullable and with no default. A variable
// followed by a colon is being declared.
func (t *graphQLTrimmer) omittable() map[string]bool {
	omittable := map[string]bool{}
	for i := range t.tokens {
		if t.at(i) != "$" || t.at(i+2) != ":" {
			continue
		}
		end := i + 3
		for t.at(end) == "[" {
			end++
		}
		end++
		for t.at(end) == "]" || t.at(end) == "!" {
			end++
		}
		omittable[t.at(i+1)] = t.at(end-1) != "!" && t.at(end) != "="
	}
	return omittable
}

// trim reads the document's definitions and returns it without what the call
// did not ask for.
func (t *graphQLTrimmer) trim() string {
	definitions := len(t.tokens)
	for i := 0; t.at(i) != ""; {
		switch t.at(i) {
		case "{":
			i = t.selectionSet(i)
		case "@":
			_, i = t.directive(i)
		case "(":
			definitions = i
			i = t.closed(i)
		default:
			i++
		}
	}
	t.variableDefinitions(definitions)
	return t.text()
}

// closed returns the index after the bracket that closes the one at i.
func (t *graphQLTrimmer) closed(i int) int {
	depth := 0
	for ; t.at(i) != ""; i++ {
		switch t.at(i) {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return i
}

// selectionSet reads the selections of the set the brace at open begins.
func (t *graphQLTrimmer) selectionSet(open int) int {
	cuts, kept := len(t.cuts), false
	i := open + 1
	for t.at(i) != "" && t.at(i) != "}" {
		var asked bool
		i, asked = t.selection(i)
		kept = kept || asked
	}
	if !kept && i > open+1 {
		t.cuts = append(t.cuts[:cuts], graphQLCut{from: open + 1, to: i, put: "__typename"})
	}
	return i + 1
}

// selection reads one field, fragment spread or inline fragment, and reports
// whether the call asked for it, cutting it when the call did not.
func (t *graphQLTrimmer) selection(start int) (end int, asked bool) {
	cuts, asked := len(t.cuts), true
	i := t.selectionName(start)
	if t.at(i) == "(" {
		i = t.arguments(i)
	}
	for t.at(i) == "@" {
		flag, after := t.directive(i)
		if flag != "" {
			asked = slices.Contains(t.include, flag)
			t.cuts = append(t.cuts, graphQLCut{from: i, to: after})
		}
		i = after
	}
	if t.at(i) == "{" {
		i = t.selectionSet(i)
	}
	if !asked {
		t.cuts = append(t.cuts[:cuts], graphQLCut{from: start, to: i})
	}
	return i, asked
}

// selectionName reads what a selection starts with: a field's name with the
// alias before it, or the dots of a fragment with the fragment's name or its
// type condition.
func (t *graphQLTrimmer) selectionName(i int) int {
	if t.at(i) != "..." {
		if t.at(i+1) == ":" {
			return i + 3
		}
		return i + 1
	}
	switch t.at(i + 1) {
	case "on":
		return i + 3
	case "@", "{":
		return i + 1
	default:
		return i + 2
	}
}

// directive reads a directive, and returns the variable it includes a
// selection on, or nothing for any other directive.
func (t *graphQLTrimmer) directive(i int) (flag string, end int) {
	if t.at(i+1) == "include" && t.at(i+5) == "$" {
		flag = t.at(i + 6)
	}
	end = i + 2
	if t.at(end) == "(" {
		end = t.closed(end)
	}
	return flag, end
}

// arguments reads the arguments of a field, or the fields of an input object,
// from the bracket at open, and cuts the ones that spend a variable the call
// left out. Parentheses go with the last argument between them, since GraphQL
// has no empty ones; an empty object is a value.
func (t *graphQLTrimmer) arguments(open int) int {
	cuts, kept := len(t.cuts), false
	i := open + 1
	for t.at(i) != "" && t.at(i) != ")" && t.at(i) != "}" {
		end := t.value(i + 2)
		if t.at(i+2) == "$" && t.unset[t.at(i+3)] {
			t.cuts = append(t.cuts, graphQLCut{from: i, to: end})
		} else {
			kept = true
		}
		i = end
	}
	if !kept && t.at(open) == "(" {
		t.cuts = append(t.cuts[:cuts], graphQLCut{from: open, to: i + 1})
	}
	return i + 1
}

// value reads the value of an argument.
func (t *graphQLTrimmer) value(i int) int {
	switch t.at(i) {
	case "$":
		return i + 2
	case "{":
		return t.arguments(i)
	case "[":
		i++
		for t.at(i) != "" && t.at(i) != "]" {
			i = t.value(i)
		}
	}
	return i + 1
}

// variableDefinitions reads the variables declared from the parenthesis at
// open, once every other cut is made, and cuts the ones nothing left spends,
// with the parentheses when that is all of them.
func (t *graphQLTrimmer) variableDefinitions(open int) {
	spent := t.spent()
	cuts, kept := len(t.cuts), false
	i := open + 1
	for t.at(i) == "$" {
		start := i
		i++
		for t.at(i) != "" && t.at(i) != "$" && t.at(i) != ")" {
			if t.at(i) == "(" {
				i = t.closed(i)
			} else {
				i++
			}
		}
		if spent[t.at(start+1)] {
			kept = true
		} else {
			t.cuts = append(t.cuts, graphQLCut{from: start, to: i})
		}
	}
	if !kept && i > open+1 {
		t.cuts = append(t.cuts[:cuts], graphQLCut{from: open, to: i + 1})
	}
}

// spent returns the variables something outside the cuts spends. A variable
// followed by a colon is being declared.
func (t *graphQLTrimmer) spent() map[string]bool {
	spent, cuts := map[string]bool{}, t.cuts
	for i := 0; t.at(i) != ""; {
		if len(cuts) > 0 && cuts[0].from == i {
			i, cuts = cuts[0].to, cuts[1:]
			continue
		}
		if t.at(i) == "$" && t.at(i+2) != ":" {
			spent[t.at(i+1)] = true
		}
		i++
	}
	return spent
}

// text returns the document without the cuts. Cuts with nothing kept between
// them are one, so the lines they fill go together.
func (t *graphQLTrimmer) text() string {
	slices.SortFunc(t.cuts, func(a, b graphQLCut) int { return cmp.Compare(a.from, b.from) })
	var b strings.Builder
	written := 0
	for i := 0; i < len(t.cuts); i++ {
		cut := t.cuts[i]
		for i+1 < len(t.cuts) && t.cuts[i+1].from == cut.to {
			i++
			cut.to = t.cuts[i].to
		}
		from, to, put := t.edges(cut)
		b.WriteString(t.document[written:from])
		b.WriteString(put)
		written = to
	}
	b.WriteString(t.document[written:])
	return b.String()
}

// edges returns the bytes a cut takes out and what goes in their place. A cut
// that leaves nothing on its lines takes the lines, and any other takes the
// blanks on one side of it, so the rest reads as if the document had been
// written without what was cut.
func (t *graphQLTrimmer) edges(cut graphQLCut) (from, to int, put string) {
	start, end := t.tokens[cut.from].start, t.tokens[min(cut.to, len(t.tokens))-1].end
	if cut.put != "" {
		return start, end, cut.put
	}
	before := strings.TrimRight(t.document[:start], graphQLBlanks)
	rest := end + len(graphQLLineRest.FindString(t.document[end:]))
	if before == "" || strings.HasSuffix(before, "\n") || strings.HasSuffix(before, "\r") {
		if rest == len(t.document) || t.document[rest] == '\n' {
			return len(before), min(rest+1, len(t.document)), ""
		}
		if t.document[rest-1] == '\r' {
			return len(before), rest, ""
		}
		return start, rest, ""
	}
	last := before[len(before)-1]
	if strings.IndexByte("({[", last) >= 0 {
		return start, rest, ""
	}
	if isGraphQLNameByte(last) && end < len(t.document) && isGraphQLNameByte(t.document[end]) {
		return len(before), end, " "
	}
	return len(before), end, ""
}
