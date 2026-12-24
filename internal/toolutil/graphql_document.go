// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"regexp"
	"slices"
	"strings"
)

var (
	// graphQLIncludeFlag matches the directive that puts a field behind a
	// flag, with the space before it, so removing the match leaves the field
	// as it would have been written without one.
	graphQLIncludeFlag = regexp.MustCompile(` @include\(if: \$(\w+)\)`)
	// graphQLVariableLine matches a line that is one variable definition or
	// one argument spending a variable, and nothing else.
	graphQLVariableLine = regexp.MustCompile(`^\s*(?:\$(\w+): .*|\w+: \$(\w+))$`)
)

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
// schema gates and the audits read, and it is written so that lines can be
// taken out of it:
//
//   - one variable definition to a line, and one argument to a line wherever
//     the argument spends an optional variable;
//   - an optional field, or an optional block with its opening brace, on a
//     line of its own that carries @include(if: $flag), the flag declared as
//     a Boolean variable and passed to nothing else.
//
// A flag never reaches GitLab: a field it asked for is sent without the
// directive, and one it did not is left out. A non-null variable with no
// default is kept whether or not it was given, so a call that forgets one is
// told so by GitLab rather than answered for something else.
func TrimGraphQLDocument(document string, variables map[string]any, include ...string) string {
	flags := map[string]bool{}
	for _, match := range graphQLIncludeFlag.FindAllStringSubmatch(document, -1) {
		flags[match[1]] = true
	}
	declared, _ := graphQLDeclarations(document)
	sent := func(name string) bool {
		_, given := variables[name]
		return !flags[name] && (given || declared[name].mustBeProvided())
	}

	var kept []string
	skipping := 0
	for line := range strings.SplitSeq(document, "\n") {
		if skipping > 0 {
			skipping += braceBalance(line)
			continue
		}
		if flag := graphQLIncludeFlag.FindStringSubmatch(line); flag != nil {
			if !slices.Contains(include, flag[1]) {
				skipping = braceBalance(line)
				continue
			}
			line = graphQLIncludeFlag.ReplaceAllString(line, "")
		}
		if name := graphQLVariableLine.FindStringSubmatch(line); len(name) > 0 && !sent(name[1]+name[2]) {
			continue
		}
		// GraphQL has no empty parentheses, so a list of arguments nothing is
		// left of goes with them.
		if rest, closes := strings.CutPrefix(strings.TrimSpace(line), ")"); closes && len(kept) > 0 {
			if opening, empty := strings.CutSuffix(kept[len(kept)-1], "("); empty {
				kept[len(kept)-1] = opening + rest
				continue
			}
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// braceBalance returns how many selection sets line opens and leaves open,
// negative when it closes more than it opens.
func braceBalance(line string) int {
	return strings.Count(line, "{") - strings.Count(line, "}")
}
