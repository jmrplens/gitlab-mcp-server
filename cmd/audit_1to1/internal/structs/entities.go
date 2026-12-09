// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package structs

// EntityVerdict is what GitLab's record says about one field a client-go
// result struct declares and the output type converted from it does not
// publish.
//
// The struct is not what GitLab sends. client-go declares one struct per
// resource and reuses it on every route that answers with any rendering of
// that resource, so a type filled from a route rendering the smaller entity
// (a project nested in an environment, a note on an epic) was held to every
// field of the whole one, and a field client-go models that no route sends at
// all was reported as a gap of ours. Measured on 2026-12-08, the record
// answered 405 of the 457 missing output fields this scope reported: 239 not
// sent where the type is filled from and 166 declared. The verdict is
// read from the paths scope's type grain, which holds each output type to the
// entity GitLab's record says the routes it is filled from render (issue
// 1881).
type EntityVerdict string

// The verdicts. Only [EntityUnjudged] and [EntitySent] leave the field a
// finding of this scope.
const (
	// EntityUnjudged is a field of a type the record could not judge: no route
	// the type is filled from is described there, the type is not one the type
	// grain compares, or the grain skipped it as a response of its own (no
	// pairing, no route, no schema) and holds it only nested in another. So is
	// a field none of the routes searched sends when the grain held the type
	// against only some of the routes it is filled from, the record matching
	// no route to the others exactly or giving them no response. The field
	// stays a finding, since a type nothing judged is no evidence about what
	// GitLab sends.
	EntityUnjudged EntityVerdict = "unjudged"
	// EntityNotSent is a field no entity the type's routes render sends: the
	// smaller entity of a nested reference, or a field client-go models that
	// GitLab does not send on those routes.
	EntityNotSent EntityVerdict = "not-sent"
	// EntityPublished is a field the routes send that the type does publish
	// where the paths scope reads it, though not where the converter's own
	// struct declares it: read from the captured response (ADR-0021) or carried
	// by a shape the type embeds.
	EntityPublished EntityVerdict = "published"
	// EntityDeclared is a field the routes send whose absence a declaration in
	// cmd/audit_1to1/internal/paths/sent_declarations.go accounts for, the one
	// account of what each route sends this repository keeps.
	EntityDeclared EntityVerdict = "declared"
	// EntitySent is a field the routes send that the type neither publishes nor
	// declares: a real gap.
	EntitySent EntityVerdict = "sent"
)

// reported says whether a field with this verdict stays a finding.
func (v EntityVerdict) reported() bool {
	return v == EntityUnjudged || v == EntitySent
}

// EntityJudgment is the verdict on one field, with what it was read from.
type EntityJudgment struct {
	Verdict EntityVerdict
	// Entity is the component GitLab's record says renders the field, for a
	// field the routes send.
	Entity string
	// Category is the declaration's category, for [EntityDeclared].
	Category string
}

// EntityJudge judges a field an output type leaves out. pkg is the package as
// this scope spells it (a domain name, or toolutil), mcpType the output
// type's name in it, and tag the json name the client-go struct gives the
// field.
type EntityJudge func(pkg, mcpType, tag string) EntityJudgment

// entityAnswer is a field the record answered, listed so a reader can see why
// a field the struct declares is not a finding.
type entityAnswer struct {
	Package  string        `json:"package"`
	MCPType  string        `json:"mcp_type"`
	SDKType  string        `json:"sdk_type"`
	Tag      string        `json:"tag"`
	Verdict  EntityVerdict `json:"verdict"`
	Entity   string        `json:"entity,omitempty"`
	Category string        `json:"category,omitempty"`
}

// judgeMissing asks the run's judge about a field an output type leaves out,
// recording the answer when it takes the field off the list. A run with no
// judge reports every such field, and marks none of them unjudged, since no
// record was asked about any.
func (r *diffRun) judgeMissing(pkg, mcpType, sdkType, tag string) EntityJudgment {
	if r.entities == nil {
		return EntityJudgment{Verdict: EntityUnjudged}
	}
	judgment := r.entities(pkg, mcpType, tag)
	if !judgment.Verdict.reported() {
		r.entityAnswers = append(r.entityAnswers, entityAnswer{
			Package: pkg, MCPType: mcpType, SDKType: sdkType, Tag: tag,
			Verdict: judgment.Verdict, Entity: judgment.Entity, Category: judgment.Category,
		})
	}
	return judgment
}

// countAnswers tallies the answered fields by verdict into the summary.
func countAnswers(s *reportSummary, answers []entityAnswer) {
	for _, answer := range answers {
		switch answer.Verdict {
		case EntityNotSent:
			s.MissingOutputNotSent++
		case EntityPublished:
			s.MissingOutputPublished++
		case EntityDeclared:
			s.MissingOutputDeclared++
		}
	}
}
