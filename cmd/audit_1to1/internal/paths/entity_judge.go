// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/structs"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
)

// typeSite is one place the type grain held an output type against what
// GitLab's record says its routes send: the response itself, for a type
// compared at the top, or the object under one property, for a type nested in
// one that was.
type typeSite struct {
	// Package and Type are spelled the way the findings spell them: the
	// repository-relative package of the type compared, and the nested type's
	// name as that package names it, a shared shape qualified (toolutil.X).
	Package string
	Type    string
	// Under is the property a nested type sits under, empty at the top.
	Under string
	// Sent is what the record says the routes send there, and Published what
	// the type publishes.
	Sent      map[string]bool
	Published map[string]bool
	// EntityOf names, per key Sent holds, the entity the routes render it
	// with, which is the entity a finding about the key carries. Findings
	// name no parent type, so two types of one package nesting the same type
	// under the same property give two findings that differ in this alone,
	// when they differ at all.
	EntityOf map[string]string
	// Dropped names the routes of the type compared that were not searched,
	// for want of an exact match or a response in the record (see
	// [describedResponses.Dropped]). A site with any cannot say a key is not
	// sent.
	Dropped []string
	// Skipped marks the place of a type the type grain met as a top-level
	// candidate and did not hold against its own response: it had no pairing,
	// its endpoints no route, or their responses no schema. Such a site carries
	// nothing sent or published, and says only that what the type's own routes
	// send was never asked.
	Skipped bool
	// Shapes names the shared shapes the type is declared as or from (see
	// [publishedType.Shapes]). The structs scope names the type the converter
	// fills, which for a type declared as a shape is the shape, so the site is
	// indexed under each of those names too: a board list's label is
	// boards.LabelOutput, declared as toolutil.BoardLabelOutput, and the
	// structs scope asks about the second.
	Shapes []string
	// Via names, for a site of an embedded type, the type compared that embeds
	// it, which is what the findings about the site name: the embedded type
	// publishes nothing of its own to a caller, and what the embedding type
	// publishes, the embedded type's fields among it, is Published.
	Via string
}

// typeSites is every site of a run, in the order the type grain met them.
type typeSites []typeSite

// skip records a top-level candidate the type grain did not compare, so a type
// it holds only where another type nests it is not judged from that site
// alone: the nested site usually renders the smaller entity, and a field the
// type's own route sends would come back not sent and leave the list.
func (s *typeSites) skip(candidate publishedType) {
	*s = append(*s, typeSite{Package: candidate.Package, Type: candidate.Name, Skipped: true, Shapes: candidate.Shapes})
}

// record adds the sites one compared type was held at: its own response, the
// same response for every type it embeds, and the object under each property
// the record describes one for, which is the set [unpublishedNested] compares
// and no other.
//
// An embedded type is held where it is embedded, since that is the response
// its converter fills it for: mrapprovals.EnterpriseApprovalState is filled
// from an approvals answer and only ever embedded in the two outputs built
// from one, so it had no site of its own and every field of
// MergeRequestApprovals it leaves out stayed unjudged, the four the outputs
// embedding it publish beside it among them.
func (s *typeSites) record(candidate publishedType, described describedResponses) {
	published := fieldSet(candidate.Fields)
	*s = append(*s, typeSite{
		Package: candidate.Package, Type: candidate.Name,
		Sent: described.Known, Published: published,
		EntityOf: described.EntityOf, Dropped: described.Dropped, Shapes: candidate.Shapes,
	})
	for _, embedded := range candidate.Embeds {
		*s = append(*s, typeSite{
			Package: candidate.Package, Type: embedded,
			Sent: described.Known, Published: published,
			EntityOf: described.EntityOf, Dropped: described.Dropped, Via: candidate.Name,
		})
	}
	for _, tag := range sortedKeys(candidate.Nested) {
		sent := described.Nested[tag]
		if len(sent) == 0 {
			continue
		}
		child := candidate.Nested[tag]
		*s = append(*s, typeSite{
			Package: candidate.Package, Type: child.Name, Under: tag,
			Sent: sent, Published: fieldSet(child.Fields),
			EntityOf: described.NestedEntityOf[tag], Dropped: described.Dropped, Shapes: child.Shapes,
		})
	}
}

// fieldSet is a list of json names as a set.
func fieldSet(fields []string) map[string]bool {
	set := make(map[string]bool, len(fields))
	for _, field := range fields {
		set[field] = true
	}
	return set
}

// structsKey is how the structs scope names the type a site is about: the
// package it is declared in, as a domain name or toolutil, and its bare name.
// A nested shared shape is declared in internal/toolutil whatever package
// nests it, and its name says so.
func (site typeSite) structsKey() [2]string {
	if pkg, name, qualified := strings.Cut(site.Type, "."); qualified {
		return [2]string{pkg, name}
	}
	return [2]string{shortPackage(site.Package), site.Type}
}

// entityIndex answers the structs scope's question about a missing output
// field from the sites of one run and the classified unsurfaced findings.
type entityIndex struct {
	sites    map[[2]string][]typeSite
	findings map[findingKey]UnsurfacedField
}

// findingKey names a type-grain finding by everything a declaration's
// [sentDeclaration.covers] reads of it: the package, the type, the property
// it sits under, the field and the entity. Two findings sharing a key are
// answered by the same declaration or by none, so keeping either one loses
// nothing; without the entity, the findings two parent types of one package
// give a type both nest under one property would collide, and the one kept
// would answer for the other parent's site.
type findingKey struct {
	pkg, mcpType, under, field, entity string
}

// findingKey names the type-grain finding a site gives a field, which for a
// site of an embedded type is the finding about the type embedding it: the
// grain compares that type, and its findings name it.
func (site typeSite) findingKey(tag string) findingKey {
	compared := site.Type
	if site.Via != "" {
		compared = site.Via
	}
	return findingKey{site.Package, compared, site.Under, tag, site.EntityOf[tag]}
}

// newEntityIndex indexes the sites by the type the structs scope names, and by
// every shared shape the type is declared as or from, and the
// findings by the site, field and entity they are about.
func newEntityIndex(sites typeSites, findings []UnsurfacedField) entityIndex {
	index := entityIndex{sites: map[[2]string][]typeSite{}, findings: map[findingKey]UnsurfacedField{}}
	for _, site := range sites {
		key := site.structsKey()
		index.sites[key] = append(index.sites[key], site)
		for _, shape := range site.Shapes {
			pkg, name, _ := strings.Cut(shape, ".")
			index.sites[[2]string{pkg, name}] = append(index.sites[[2]string{pkg, name}], site)
		}
	}
	for _, finding := range findings {
		index.findings[findingKey{finding.Package, finding.Type, finding.Under, finding.Field, finding.Entity}] = finding
	}
	return index
}

// judge is the [structs.EntityJudge] the index answers with.
//
// A field is judged at every site of its type and the worst answer wins: a
// site that sends it with nothing accounting for its absence makes it a gap,
// whatever the other sites say, since one route answering with the field is
// enough for a caller to be missing it. Below that, a declaration outranks a
// publication, which outranks a site that does not send the field, so the
// verdict names the strongest reason the field is not a gap.
//
// A type the grain skipped at the top is unjudged unless a site already makes
// the field a gap, whatever the sites it was held at nested say: those render
// another route's entity, and nothing asked what the type's own routes send.
// So is a field no site answers when a site was held against only some of the
// routes the type is filled from: a route the record could not describe may
// be the one that sends it.
func (index entityIndex) judge(pkg, mcpType, tag string) structs.EntityJudgment {
	sites := index.sites[[2]string{pkg, mcpType}]
	if len(sites) == 0 {
		return structs.EntityJudgment{Verdict: structs.EntityUnjudged}
	}
	best := structs.EntityJudgment{Verdict: structs.EntityNotSent}
	skipped, partial := false, false
	for _, site := range sites {
		if site.Skipped {
			skipped = true
			continue
		}
		if len(site.Dropped) > 0 {
			partial = true
		}
		if !site.Sent[tag] {
			continue
		}
		if site.Published[tag] {
			best = stronger(best, structs.EntityJudgment{Verdict: structs.EntityPublished})
			continue
		}
		finding := index.findings[site.findingKey(tag)]
		if finding.declared() {
			best = stronger(best, structs.EntityJudgment{Verdict: structs.EntityDeclared, Entity: finding.Entity, Category: finding.Category})
			continue
		}
		return structs.EntityJudgment{Verdict: structs.EntitySent, Entity: site.EntityOf[tag]}
	}
	if skipped || (partial && best.Verdict == structs.EntityNotSent) {
		return structs.EntityJudgment{Verdict: structs.EntityUnjudged}
	}
	return best
}

// verdictRank orders the verdicts a site can give a field that is not a gap,
// weakest first.
var verdictRank = []structs.EntityVerdict{structs.EntityNotSent, structs.EntityPublished, structs.EntityDeclared}

// stronger returns whichever judgment ranks higher, the first on a tie.
func stronger(current, candidate structs.EntityJudgment) structs.EntityJudgment {
	if slices.Index(verdictRank, candidate.Verdict) > slices.Index(verdictRank, current.Verdict) {
		return candidate
	}
	return current
}

// Seams for the two reads [EntityJudge] makes of the tree, which a test
// answers with a fixture.
var (
	readRecord    = apilive.Read
	readPublished = publishedTypes
)

// errTypeGrainDidNotRun is returned when the type grain compared nothing,
// since a judge built from no comparison would take every field the structs
// scope reports for unjudged and hide that nothing was asked.
var errTypeGrainDidNotRun = errors.New("the type grain did not run: the tool packages could not be loaded or named no client-go")

// EntityJudge builds the judgment the structs scope makes of each output field
// a client-go struct declares and the type converted from it leaves out (issue
// 1881): the type grain holds every output type to the entity the routes it is
// filled from render, and the declarations in sent_declarations.go, the one
// account of what each route sends, say why a field sent there is not
// published. Nothing here keeps a second account.
func EntityJudge(root string) (structs.EntityJudge, error) {
	record, err := readRecord(recordDir(root))
	if err != nil {
		return nil, fmt.Errorf("read GitLab's live API record: %w", err)
	}
	check, sites := judgeTypes(root, newOperationIndex(record), newConditionIndex(record), readPublished(root))
	if !check.Ran {
		return nil, errTypeGrainDidNotRun
	}
	_, typed, nested, _ := classifySentFindings(declaredUnsurfaced, nil, check.Unsurfaced, check.NestedUnsurfaced)
	return newEntityIndex(sites, slices.Concat(typed, nested)).judge, nil
}
