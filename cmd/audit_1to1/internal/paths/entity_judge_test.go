// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/structs"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
)

// approvalEntity names the entity the approvals fixture renders, so a
// declaration can be keyed on it and a verdict can be read back with it.
const approvalEntity = "API::Entities::MergeRequestApprovals"

// stubEntityJudgeInputs answers the two reads [EntityJudge] makes of the tree
// with a record built from operations and the published types given.
func stubEntityJudgeInputs(t *testing.T, operations map[string]response, published []publishedType) {
	t.Helper()
	previousRecord, previousPublished := readRecord, readPublished
	readRecord = func(string) (apilive.Document, error) { return fixtureDocument(operations), nil }
	readPublished = func(string) []publishedType { return published }
	t.Cleanup(func() { readRecord, readPublished = previousRecord, previousPublished })
}

// approvalsAnswer is what the record says both approval routes render: four
// keys and an approver object of two under approved_by.
var approvalsAnswer = response{
	Entity:   approvalEntity,
	Response: []string{"approved", "approved_by", "user_can_approve", "user_has_approved"},
	Nested:   map[string][]string{"approved_by": {"approved_at", "user"}},
}

// TestEntityJudge_AFieldTheStructsScopeReports_IsJudgedAgainstTheRoutesEntity
// verifies the judge issue 1881 hands the structs scope, end to end through
// the type grain. Both approval routes render four keys and an approver object
// of two; ConfigOutput publishes approved and approved_by, a declaration
// answers user_can_approve, and nothing answers user_has_approved, while the
// approver type under approved_by leaves approved_at out. client-go's struct
// declares more than the entity sends, approvals_before_merge among them.
func TestEntityJudge_AFieldTheStructsScopeReports_IsJudgedAgainstTheRoutesEntity(t *testing.T) {
	stubTypeGrainInputs(t, approvalPairing, nil, approvalRoutes)
	declaredUnsurfaced = []sentDeclaration{{
		Package: "internal/tools/mrapprovals", Type: "ConfigOutput", Entity: approvalEntity, Field: "user_can_approve",
		Category: categoryReadForItsOwnUse, Reason: "the planted declaration",
	}}
	stubEntityJudgeInputs(t, map[string]response{
		"GET /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approvals": approvalsAnswer,
		"POST /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approve":  approvalsAnswer,
	}, []publishedType{{
		Package: "internal/tools/mrapprovals", Name: "ConfigOutput", Fields: []string{"approved", "approved_by"},
		Nested: map[string]nestedType{"approved_by": {Name: "ApproverOutput", Fields: []string{"user"}}},
	}})

	judge, err := EntityJudge("")
	if err != nil {
		t.Fatalf("EntityJudge() error = %v", err)
	}

	cases := []struct {
		name    string
		mcpType string
		tag     string
		verdict structs.EntityVerdict
		// entity is checked when set; a nested object's entity is named by
		// the fixture, so the case asks only that one is named.
		entity   string
		category string
	}{
		{name: "a field client-go declares and the entity does not send", mcpType: "ConfigOutput", tag: "approvals_before_merge", verdict: structs.EntityNotSent},
		{name: "a field the type publishes where the record reads it", mcpType: "ConfigOutput", tag: "approved", verdict: structs.EntityPublished},
		{
			name: "a field a declaration answers", mcpType: "ConfigOutput", tag: "user_can_approve",
			verdict: structs.EntityDeclared, entity: approvalEntity, category: categoryReadForItsOwnUse,
		},
		{name: "a field the entity sends and nothing answers", mcpType: "ConfigOutput", tag: "user_has_approved", verdict: structs.EntitySent, entity: approvalEntity},
		{name: "a nested field the object sends and nothing answers", mcpType: "ApproverOutput", tag: "approved_at", verdict: structs.EntitySent},
		{name: "a nested field the object does not send", mcpType: "ApproverOutput", tag: "avatar_url", verdict: structs.EntityNotSent},
		{name: "a type the type grain never held", mcpType: "StateOutput", tag: "approved", verdict: structs.EntityUnjudged},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := judge("mrapprovals", testCase.mcpType, testCase.tag)

			if got.Verdict != testCase.verdict {
				t.Fatalf("verdict = %+v, want %q", got, testCase.verdict)
			}
			if testCase.entity != "" && got.Entity != testCase.entity {
				t.Errorf("entity = %q, want %q", got.Entity, testCase.entity)
			}
			if testCase.verdict == structs.EntitySent && got.Entity == "" {
				t.Error("a gap names no entity, so a reader cannot tell what sends it")
			}
			if got.Category != testCase.category {
				t.Errorf("category = %q, want %q", got.Category, testCase.category)
			}
		})
	}
}

// TestEntityJudge_AnInputItCannotRead_Fails verifies the two ways the judge
// cannot be built are errors, never a judge that calls every field unjudged
// and so hides that nothing was asked.
func TestEntityJudge_AnInputItCannotRead_Fails(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(t *testing.T)
		want    string
	}{
		{
			name: "the live record",
			arrange: func(t *testing.T) {
				t.Helper()
				stubTypeGrainInputs(t, approvalPairing, nil, approvalRoutes)
				stubEntityJudgeInputs(t, approvalOperations, nil)
				readRecord = func(string) (apilive.Document, error) { return apilive.Document{}, errors.New("no such file") }
			},
			want: "read GitLab's live API record: no such file",
		},
		{
			name: "the tool packages",
			arrange: func(t *testing.T) {
				t.Helper()
				stubTypeGrainInputs(t, structs.Pairings{}, errors.New("load failed"), nil)
				stubEntityJudgeInputs(t, approvalOperations, nil)
			},
			want: errTypeGrainDidNotRun.Error(),
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			testCase.arrange(t)

			judge, err := EntityJudge("")

			if judge != nil || err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("EntityJudge() = (%v, %v), want no judge and an error naming %q", judge != nil, err, testCase.want)
			}
		})
	}
}

// TestEntityJudge_ATypeSkippedAtTheTopAndHeldNested_IsNotJudgedFromTheNestedSite
// verifies the judge never reads a type only from where another type nests it
// when the type grain met it at the top and held it against nothing. Here
// ApproverOutput is also a top-level type with no pairing: the approver
// object under approved_by does not send avatar_url, which would have taken
// the field off the list although nothing asked what ApproverOutput's own
// routes send, while approved_at, which the nested object does send, stays a
// gap.
func TestEntityJudge_ATypeSkippedAtTheTopAndHeldNested_IsNotJudgedFromTheNestedSite(t *testing.T) {
	stubTypeGrainInputs(t, approvalPairing, nil, approvalRoutes)
	declaredUnsurfaced = nil
	stubEntityJudgeInputs(t, map[string]response{
		"GET /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approvals": approvalsAnswer,
		"POST /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approve":  approvalsAnswer,
	}, []publishedType{
		{
			Package: "internal/tools/mrapprovals", Name: "ConfigOutput", Fields: []string{"approved", "approved_by"},
			Nested: map[string]nestedType{"approved_by": {Name: "ApproverOutput", Fields: []string{"user"}}},
		},
		{Package: "internal/tools/mrapprovals", Name: "ApproverOutput", Fields: []string{"user"}},
	})

	judge, err := EntityJudge("")
	if err != nil {
		t.Fatalf("EntityJudge() error = %v", err)
	}

	cases := []struct {
		name    string
		tag     string
		verdict structs.EntityVerdict
	}{
		{name: "a field the nested object does not send", tag: "avatar_url", verdict: structs.EntityUnjudged},
		{name: "a field the nested object sends and nothing answers", tag: "approved_at", verdict: structs.EntitySent},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := judge("mrapprovals", "ApproverOutput", testCase.tag); got.Verdict != testCase.verdict {
				t.Errorf("verdict = %+v, want %q", got, testCase.verdict)
			}
		})
	}
}

// TestEntityJudge_EveryWayTheGrainSkipsATypeAtTheTop_LeavesItUnjudged
// verifies the other three ways the type grain meets a type at the top and
// holds it against nothing, each of which has to reach the judge as a skip:
// an unpaired payload, a pairing whose client-go struct no route answers with,
// and one whose routes the record gives no response. ApproverOutput is held
// nested under ConfigOutput's approved_by, where avatar_url is not sent, so a
// skip that never reached the judge would let that nested site call the field
// not sent; the first case is that reading, when the type is only nested.
func TestEntityJudge_EveryWayTheGrainSkipsATypeAtTheTop_LeavesItUnjudged(t *testing.T) {
	const approverRoute = "GET /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approvers"
	nestingOnly := publishedType{
		Package: "internal/tools/mrapprovals", Name: "ConfigOutput", Fields: []string{"approved", "approved_by"},
		Nested: map[string]nestedType{"approved_by": {Name: "ApproverOutput", Fields: []string{"user"}}},
	}
	approver := publishedType{Package: "internal/tools/mrapprovals", Name: "ApproverOutput", Fields: []string{"user"}}
	payload := approver
	payload.Inner, payload.Payload = true, true
	pairedApprover := structs.Pairings{
		ClientGoDir: approvalPairing.ClientGoDir,
		Outputs: append(slices.Clone(approvalPairing.Outputs),
			structs.OutputPairing{Package: "mrapprovals", MCPType: "ApproverOutput", SDKType: "MergeRequestApprover"}),
	}
	withApproverRoute := maps.Clone(approvalRoutes)
	withApproverRoute["MergeRequestApprover"] = []sdkRoute{{Method: "GET", Path: "/projects/:/merge_requests/:/approvers"}}

	cases := []struct {
		name      string
		pairings  structs.Pairings
		routes    map[string][]sdkRoute
		published []publishedType
		// withoutResponse adds the approvers route to the record with no
		// response.
		withoutResponse bool
		want            structs.EntityVerdict
	}{
		{name: "a type held only nested", pairings: approvalPairing, routes: approvalRoutes, published: []publishedType{nestingOnly}, want: structs.EntityNotSent},
		{name: "an unpaired payload", pairings: approvalPairing, routes: approvalRoutes, published: []publishedType{nestingOnly, payload}, want: structs.EntityUnjudged},
		{name: "a pairing no route answers with", pairings: pairedApprover, routes: approvalRoutes, published: []publishedType{nestingOnly, approver}, want: structs.EntityUnjudged},
		{
			name: "a pairing whose routes the record gives no response", pairings: pairedApprover, routes: withApproverRoute,
			published: []publishedType{nestingOnly, approver}, withoutResponse: true, want: structs.EntityUnjudged,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			stubTypeGrainInputs(t, testCase.pairings, nil, testCase.routes)
			operations := map[string]response{
				"GET /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approvals": approvalsAnswer,
				"POST /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approve":  approvalsAnswer,
			}
			if testCase.withoutResponse {
				operations[approverRoute] = response{}
			}
			stubEntityJudgeInputs(t, operations, testCase.published)

			judge, err := EntityJudge("")
			if err != nil {
				t.Fatalf("EntityJudge() error = %v", err)
			}

			if got := judge("mrapprovals", "ApproverOutput", "avatar_url"); got.Verdict != testCase.want {
				t.Errorf("verdict = %+v, want %q", got, testCase.want)
			}
		})
	}
}

// TestEntityJudge_ATypeHeldAgainstSomeOfItsRoutes_IsNotCalledNotSent
// verifies that a field none of the routes searched sends is unjudged rather
// than not sent when the type grain could not search every route the type is
// filled from: here the approve POST is missing from the record, or present
// with no response, so what it sends was never asked. A field a searched route
// sends and nothing answers is still a gap, since one route sending it is
// enough.
func TestEntityJudge_ATypeHeldAgainstSomeOfItsRoutes_IsNotCalledNotSent(t *testing.T) {
	const approveRoute = "POST /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approve"
	cases := []struct {
		name    string
		approve *response
		mcpType string
		tag     string
		want    structs.EntityVerdict
	}{
		{name: "a route the record does not hold", mcpType: "ConfigOutput", tag: "approvals_before_merge", want: structs.EntityUnjudged},
		{name: "a route the record gives no response", approve: &response{}, mcpType: "ConfigOutput", tag: "approvals_before_merge", want: structs.EntityUnjudged},
		{name: "a nested field under a type held against some of its routes", mcpType: "ApproverOutput", tag: "avatar_url", want: structs.EntityUnjudged},
		{name: "a field a searched route sends", mcpType: "ConfigOutput", tag: "user_has_approved", want: structs.EntitySent},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			stubTypeGrainInputs(t, approvalPairing, nil, approvalRoutes)
			operations := map[string]response{
				"GET /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approvals": approvalsAnswer,
			}
			if testCase.approve != nil {
				operations[approveRoute] = *testCase.approve
			}
			stubEntityJudgeInputs(t, operations, []publishedType{{
				Package: "internal/tools/mrapprovals", Name: "ConfigOutput", Fields: []string{"approved", "approved_by"},
				Nested: map[string]nestedType{"approved_by": {Name: "ApproverOutput", Fields: []string{"user"}}},
			}})

			judge, err := EntityJudge("")
			if err != nil {
				t.Fatalf("EntityJudge() error = %v", err)
			}

			if got := judge("mrapprovals", testCase.mcpType, testCase.tag); got.Verdict != testCase.want {
				t.Errorf("verdict = %+v, want %q", got, testCase.want)
			}
		})
	}
}

// TestEntityIndex_Judge_TheWorstSiteDecides verifies how one type held at
// several sites is judged: a site that sends the field with nothing answering
// its absence makes it a gap whatever the others say, and below that a
// declaration outranks a publication, which outranks a site that does not
// send it. A type the type grain skipped at the top is unjudged unless a site
// makes the field a gap, and so is a field no site answers when a site was
// held against only some of its routes. Two parent types nesting the type
// under one property are two sites, each answered by the finding about its
// own entity.
func TestEntityIndex_Judge_TheWorstSiteDecides(t *testing.T) {
	const (
		widget      = "API::Entities::Widget"
		parent      = "API::Entities::Parent"
		otherParent = "API::Entities::OtherParent"
	)
	sends := func(published bool) typeSite {
		return typeSite{
			Package: "internal/tools/widgets", Type: "Output",
			Sent: map[string]bool{"color": true}, Published: map[string]bool{"color": published}, EntityOf: map[string]string{"color": widget},
		}
	}
	silent := typeSite{Package: "internal/tools/widgets", Type: "Output", Sent: map[string]bool{"id": true}}
	partial := typeSite{Package: "internal/tools/widgets", Type: "Output", Sent: map[string]bool{"id": true}, Dropped: []string{"GET /widgets/:"}}
	nestedUnder := func(entity string) typeSite {
		return typeSite{Package: "internal/tools/widgets", Type: "Output", Under: "parent", Sent: map[string]bool{"color": true}, EntityOf: map[string]string{"color": entity}}
	}
	nested, nestedInOther := nestedUnder(parent), nestedUnder(otherParent)
	declared := UnsurfacedField{Package: "internal/tools/widgets", Type: "Output", Under: "parent", Field: "color", Entity: parent, Category: categoryReadForItsOwnUse}
	gapInOther := UnsurfacedField{Package: "internal/tools/widgets", Type: "Output", Under: "parent", Field: "color", Entity: otherParent}
	gap := UnsurfacedField{Package: "internal/tools/widgets", Type: "Output", Field: "color", Entity: widget}
	skippedTop := typeSite{Package: "internal/tools/widgets", Type: "Output", Skipped: true}

	cases := []struct {
		name     string
		sites    typeSites
		findings []UnsurfacedField
		want     structs.EntityJudgment
	}{
		{name: "no site sends the field", sites: typeSites{silent}, want: structs.EntityJudgment{Verdict: structs.EntityNotSent}},
		{name: "a publication outranks a site that does not send it", sites: typeSites{silent, sends(true)}, want: structs.EntityJudgment{Verdict: structs.EntityPublished}},
		{
			name: "a declaration outranks a publication", sites: typeSites{sends(true), nested}, findings: []UnsurfacedField{declared},
			want: structs.EntityJudgment{Verdict: structs.EntityDeclared, Entity: parent, Category: categoryReadForItsOwnUse},
		},
		{
			name: "a gap at one site outranks every answer at the others", sites: typeSites{nested, sends(true), sends(false)}, findings: []UnsurfacedField{declared, gap},
			want: structs.EntityJudgment{Verdict: structs.EntitySent, Entity: widget},
		},
		{
			// The declared finding comes last, so a key without the entity
			// would keep it alone and read it for both parents' sites.
			name: "a declaration about one parent's entity does not answer another parent's site", sites: typeSites{nested, nestedInOther},
			findings: []UnsurfacedField{gapInOther, declared},
			want:     structs.EntityJudgment{Verdict: structs.EntitySent, Entity: otherParent},
		},
		{name: "a site held against some of its routes does not call a field not sent", sites: typeSites{silent, partial}, want: structs.EntityJudgment{Verdict: structs.EntityUnjudged}},
		{name: "a publication outranks a site held against some of its routes", sites: typeSites{partial, sends(true)}, want: structs.EntityJudgment{Verdict: structs.EntityPublished}},
		{
			name: "a gap outranks a site held against some of its routes", sites: typeSites{partial, sends(false)}, findings: []UnsurfacedField{gap},
			want: structs.EntityJudgment{Verdict: structs.EntitySent, Entity: widget},
		},
		{name: "a type skipped at the top is not judged by a nested site that does not send it", sites: typeSites{skippedTop, silent}, want: structs.EntityJudgment{Verdict: structs.EntityUnjudged}},
		{
			name: "a type skipped at the top is not judged by a nested site that answers it", sites: typeSites{nested, skippedTop, sends(true)}, findings: []UnsurfacedField{declared},
			want: structs.EntityJudgment{Verdict: structs.EntityUnjudged},
		},
		{
			name: "a gap at a nested site outranks a skip at the top", sites: typeSites{skippedTop, sends(false)}, findings: []UnsurfacedField{gap},
			want: structs.EntityJudgment{Verdict: structs.EntitySent, Entity: widget},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := newEntityIndex(testCase.sites, testCase.findings).judge("widgets", "Output", "color")

			if !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("judge() = %+v, want %+v", got, testCase.want)
			}
		})
	}
}

// TestTypeSite_StructsKey_NamesTheTypeWhereItIsDeclared verifies the join to
// the structs scope's names: a shared shape a domain package nests is declared
// in toolutil, and the structs scope reports it there, so a site under
// releases holding toolutil.CommitOutput answers for toolutil's CommitOutput.
func TestTypeSite_StructsKey_NamesTheTypeWhereItIsDeclared(t *testing.T) {
	cases := []struct {
		name string
		site typeSite
		want [2]string
	}{
		{name: "a domain type", site: typeSite{Package: "internal/tools/mrapprovals", Type: "ConfigOutput"}, want: [2]string{"mrapprovals", "ConfigOutput"}},
		{name: "a shared shape", site: typeSite{Package: "internal/tools/releases", Type: "toolutil.CommitOutput"}, want: [2]string{"toolutil", "CommitOutput"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := testCase.site.structsKey(); got != testCase.want {
				t.Errorf("structsKey() = %v, want %v", got, testCase.want)
			}
		})
	}
}

// TestEntityJudge_AnEmbeddedType_IsJudgedWhereItIsEmbedded verifies the site
// an embed gives the type it embeds (issue 2021). StateOutput is filled from
// the approvals answer and only ever embedded in ConfigOutput, so before the
// embed was a site it was held nowhere and every field it left out was
// unjudged. It is held against the response ConfigOutput is held against,
// with what ConfigOutput publishes as published, and a finding about it is
// the finding about ConfigOutput, which is the type the grain compares: the
// declaration on ConfigOutput answers user_can_approve for StateOutput too.
func TestEntityJudge_AnEmbeddedType_IsJudgedWhereItIsEmbedded(t *testing.T) {
	stubTypeGrainInputs(t, approvalPairing, nil, approvalRoutes)
	declaredUnsurfaced = []sentDeclaration{{
		Package: "internal/tools/mrapprovals", Type: "ConfigOutput", Entity: approvalEntity, Field: "user_can_approve",
		Category: categoryReadForItsOwnUse, Reason: "the planted declaration",
	}}
	stubEntityJudgeInputs(t, map[string]response{
		"GET /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approvals": approvalsAnswer,
		"POST /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approve":  approvalsAnswer,
	}, []publishedType{
		{Package: "internal/tools/mrapprovals", Name: "ConfigOutput", Fields: []string{"approved", "approved_by"}, Embeds: []string{"StateOutput"}},
		{Package: "internal/tools/mrapprovals", Name: "StateOutput", Fields: []string{"approved"}, Inner: true},
	})

	judge, err := EntityJudge("")
	if err != nil {
		t.Fatalf("EntityJudge() error = %v", err)
	}

	cases := []struct {
		name string
		tag  string
		want structs.EntityJudgment
	}{
		{name: "a field the embedding type publishes", tag: "approved_by", want: structs.EntityJudgment{Verdict: structs.EntityPublished}},
		{name: "a field the response does not send", tag: "approvals_before_merge", want: structs.EntityJudgment{Verdict: structs.EntityNotSent}},
		{
			name: "a field the declaration on the embedding type answers", tag: "user_can_approve",
			want: structs.EntityJudgment{Verdict: structs.EntityDeclared, Entity: approvalEntity, Category: categoryReadForItsOwnUse},
		},
		{name: "a field the response sends and nothing answers", tag: "user_has_approved", want: structs.EntityJudgment{Verdict: structs.EntitySent, Entity: approvalEntity}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := judge("mrapprovals", "StateOutput", testCase.tag); !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("judge() = %+v, want %+v", got, testCase.want)
			}
		})
	}
}

// TestEntityIndex_ASiteOfATypeDeclaredAsAShape_AnswersForTheShape verifies
// the second name a site is indexed under. The structs scope names the type a
// converter fills, which for a type declared as a shared shape is the shape:
// a board list's label is boards.LabelOutput, declared as
// toolutil.BoardLabelOutput, and the structs scope asks about the second. A
// site skipped at the top carries its shapes as well, so the shape stays
// unjudged while one of its names was held against nothing.
func TestEntityIndex_ASiteOfATypeDeclaredAsAShape_AnswersForTheShape(t *testing.T) {
	held := typeSite{
		Package: "internal/tools/boards", Type: "LabelOutput", Shapes: []string{"toolutil.BoardLabelOutput"},
		Sent: map[string]bool{"color": true}, Published: map[string]bool{"color": true},
	}
	skipped := typeSite{Package: "internal/tools/groupboards", Type: "LabelOutput", Skipped: true, Shapes: []string{"toolutil.BoardLabelOutput"}}

	if got := newEntityIndex(typeSites{held}, nil).judge("toolutil", "BoardLabelOutput", "color"); got.Verdict != structs.EntityPublished {
		t.Errorf("judge() through the shape = %+v, want published", got)
	}
	if got := newEntityIndex(typeSites{held}, nil).judge("boards", "LabelOutput", "id"); got.Verdict != structs.EntityNotSent {
		t.Errorf("judge() under the type's own name = %+v, want not sent", got)
	}
	if got := newEntityIndex(typeSites{held, skipped}, nil).judge("toolutil", "BoardLabelOutput", "id"); got.Verdict != structs.EntityUnjudged {
		t.Errorf("judge() with a skipped site of the shape = %+v, want unjudged", got)
	}
}
