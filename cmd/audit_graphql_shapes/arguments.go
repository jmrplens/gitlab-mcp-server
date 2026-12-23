// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"go/token"
	"io"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
)

// pagingArguments are the four arguments of a Relay connection. A list says
// where it ends through its pageInfo, which the shape leg reads, and a nested
// connection read whole is a bound a document chose rather than a filter it
// left out, so none of them is asked about.
var pagingArguments = map[string]bool{"first": true, "after": true, "last": true, "before": true} //nolint:gochecknoglobals // the arguments no row is about

// argumentGap is an argument the schema offers on a field, or on an input
// object, that a document names and no document of the same package passes.
//
// The walk above asks what GitLab answers and nobody reads; this one asks what
// GitLab takes and nobody sends: a filter, an order, a narrowing. It is filed
// under the package that sends the document, or the client-go service on the
// -sdk run, because an argument is offered by the action that sends it.
type argumentGap struct {
	Package string `json:"package"`
	// SchemaType is the object the field is on, or the input object the
	// argument is a field of.
	SchemaType string `json:"schema_type"`
	// Field is the field that takes the argument, and is empty for a field of
	// an input object.
	Field        string `json:"field,omitempty"`
	Argument     string `json:"argument"`
	ArgumentType string `json:"argument_type"`
	Document     string `json:"document"`
	Position     string `json:"position"`
	Category     string `json:"category,omitempty"`
	Reason       string `json:"reason,omitempty"`

	position token.Position
	origin   token.Position
}

// key is what two sights of one argument share.
func (g argumentGap) key() string {
	return strings.Join([]string{g.Package, g.SchemaType, g.Field, g.Argument}, "|")
}

// place names where GitLab takes the argument, the way a reader of the schema
// finds it: Type.field(argument) for a field and Type.argument for an input
// object.
func (g argumentGap) place() string {
	if g.Field == "" {
		return g.SchemaType + "." + g.Argument
	}
	return g.SchemaType + "." + g.Field + "(" + g.Argument + ")"
}

// declared reports whether a declaration answers the gap.
func (g argumentGap) declared() bool { return g.Category != "" }

// argumentWalk reads the arguments of one run's documents: what each field
// they name offers, and what they pass.
type argumentWalk struct {
	schema  *ast.Schema
	offered []argumentGap
	passed  map[string]bool
}

// newArgumentWalk starts a walk over documents judged by schema.
func newArgumentWalk(schema *ast.Schema) *argumentWalk {
	return &argumentWalk{schema: schema, passed: map[string]bool{}}
}

// add reads the document p sends. A pairing filed under a unit, which the
// client-go run sets to the service, is filed under it here too.
func (w *argumentWalk) add(document *ast.QueryDocument, p *pairing) {
	sent := argumentGap{Package: p.Package, Document: p.Label(), position: p.Position, origin: p.Origin}
	if p.Unit != "" {
		sent.Package = p.Unit
	}
	for _, operation := range document.Operations {
		w.selections(operation.SelectionSet, sent)
	}
	for _, fragment := range document.Fragments {
		w.selections(fragment.SelectionSet, sent)
	}
}

// selections reads the fields of one selection set and of every set below it.
// A fragment spread is left alone: the fragment it names is read once, where
// the document defines it.
func (w *argumentWalk) selections(set ast.SelectionSet, sent argumentGap) {
	for _, selection := range set {
		switch s := selection.(type) {
		case *ast.InlineFragment:
			w.selections(s.SelectionSet, sent)
		case *ast.Field:
			w.field(s, sent)
			w.selections(s.SelectionSet, sent)
		}
	}
}

// field reads what one selected field takes and what the document gives it.
func (w *argumentWalk) field(field *ast.Field, sent argumentGap) {
	sent.SchemaType, sent.Field = field.ObjectDefinition.Name, field.Name
	for _, argument := range field.Definition.Arguments {
		if pagingArguments[argument.Name] {
			continue
		}
		given := field.Arguments.ForName(argument.Name)
		w.offer(sent, argument.Name, argument.Type, given != nil)
		if given != nil {
			w.input(argument.Type, given.Value, sent)
		}
	}
}

// input reads the fields of an input object the document writes out. One it
// passes as a variable is built by the handler, so which of its fields are
// sent is Go this walk does not read, and none of them is asked about.
func (w *argumentWalk) input(inputType *ast.Type, value *ast.Value, sent argumentGap) {
	if inputType.Elem != nil {
		inputType = inputType.Elem
	}
	if value.Kind == ast.ListValue {
		for _, item := range value.Children {
			w.input(inputType, item.Value, sent)
		}
		return
	}
	if value.Kind != ast.ObjectValue {
		return
	}
	definition := w.schema.Types[inputType.Name()]
	sent.SchemaType, sent.Field = definition.Name, ""
	for _, field := range definition.Fields {
		if field.Name == mutationIDField {
			continue
		}
		given := value.Children.ForName(field.Name)
		w.offer(sent, field.Name, field.Type, given != nil)
		if given != nil {
			w.input(field.Type, given, sent)
		}
	}
}

// offer records one argument and whether the document passes it.
func (w *argumentWalk) offer(at argumentGap, name string, argumentType *ast.Type, given bool) {
	at.Argument, at.ArgumentType = name, argumentType.String()
	if given {
		w.passed[at.key()] = true
		return
	}
	w.offered = append(w.offered, at)
}

// gaps are the arguments no document of their package passes, one row each,
// in the order a reader reads them.
func (w *argumentWalk) gaps(root string) []argumentGap {
	var found []argumentGap
	seen := map[string]bool{}
	for _, offered := range w.offered {
		if w.passed[offered.key()] || seen[offered.key()] {
			continue
		}
		seen[offered.key()] = true
		offered.Position = sendWhere(root, offered.position, offered.origin)
		found = append(found, offered)
	}
	slices.SortFunc(found, func(a, b argumentGap) int { return strings.Compare(a.key(), b.key()) })
	return found
}

// argumentLine renders one gap.
func argumentLine(gap argumentGap) string {
	return fmt.Sprintf("%s %s, a %s: GitLab takes it in %s (%s) and no document filed there passes it",
		gap.Package[strings.LastIndex(gap.Package, "/")+1:], gap.place(), gap.ArgumentType, gap.Document, gap.Position)
}

// undeclaredArguments counts, for the summary of a run that fails, the
// arguments nothing declares, and is empty when there is none.
func undeclaredArguments(count int) string {
	if count == 0 {
		return ""
	}
	return fmt.Sprintf(", %d argument(s) no document passes and nothing declares", count)
}

// declaredArgumentsClause counts, for the summary of a run that passes, the
// arguments left out, every one of which a declaration answers. It is empty
// when there is none.
func declaredArgumentsClause(count int) string {
	if count == 0 {
		return ""
	}
	return fmt.Sprintf(", %d argument(s) left out, every one declared", count)
}

// reportArguments writes every argument nothing declares to stderr, and the
// declared ones to stdout under -v, and returns how many fail the run.
func reportArguments(out, errOut io.Writer, verbose bool, arguments []argumentGap) int {
	failing := 0
	for _, gap := range arguments {
		failing += reportDeclared(out, errOut, verbose, argumentLine(gap), gap.declared(), gap.Reason)
	}
	return failing
}
