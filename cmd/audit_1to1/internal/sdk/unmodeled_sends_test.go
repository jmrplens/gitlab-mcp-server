// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package sdk

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// unmodeledTool is a tool package that sends params client-go does not model,
// one function per way a handler can build them: the ways the walk reads, and
// the ones it must report rather than read as a send of nothing.
const unmodeledTool = `package senders

import (
	gl "example.com/fixture/gitlab.com/gitlab-org/api/client-go/v3"
	"example.com/fixture/internal/toolutil"
)

const colorKey = "color"

type input struct{ Color, Shape *string }

func (in input) unmodeled() toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{colorKey: in.Color, "shape": in.Shape}
}

func Literal(c *gl.Client, in input) error {
	_, _, err := c.Widgets.UpdateWidget(1, &gl.UpdateWidgetOptions{}, gl.WithContext(nil), toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
		"color": in.Color, "not[shape]": in.Shape,
	}))
	return err
}

func Method(c *gl.Client, in input) error {
	_, _, err := c.Widgets.ListWidgets(nil, (toolutil.SendUnmodeledParams(in.unmodeled())))
	return err
}

func built(in input) toolutil.UnmodeledParams {
	params := toolutil.UnmodeledParams{"color": in.Color}
	if in.Shape != nil {
		params["shape"] = *in.Shape
	}
	other := map[string]any{}
	other["never"] = len(params)
	each := func() int { return 1 }
	params["weight"] = each()
	return params
}

func Variable(c *gl.Client, in input) error {
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(built(in)))
	return err
}

// early returns one variable from two places, so the walk meets it twice.
func early(in input) toolutil.UnmodeledParams {
	params := toolutil.UnmodeledParams{"color": in.Color}
	if in.Shape == nil {
		return params
	}
	params["shape"] = *in.Shape
	return params
}

func Early(c *gl.Client, in input) error {
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(early(in)))
	return err
}

func checked(in input) (toolutil.UnmodeledParams, error) {
	if in.Color == nil {
		return nil, nil
	}
	return toolutil.UnmodeledParams{"checked": in.Color}, nil
}

func forwarded(in input) (toolutil.UnmodeledParams, error) { return checked(in) }

func Checked(c *gl.Client, in input) error {
	params, err := forwarded(in)
	if err != nil {
		return err
	}
	_, err = c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func counted(in input) (int, toolutil.UnmodeledParams) {
	return 1, toolutil.UnmodeledParams{"counted": in.Color}
}

func Counted(c *gl.Client, in input) error {
	id, params := counted(in)
	_, err := c.Widgets.ArchiveWidget(int64(id), toolutil.SendUnmodeledParams(params))
	return err
}

func Declared(c *gl.Client, in input) error {
	var params toolutil.UnmodeledParams
	var extra, more = toolutil.UnmodeledParams{"extra": 1}, 2
	if in.Color != nil {
		params = extra
	}
	_, err := c.Widgets.ArchiveWidget(int64(more), toolutil.SendUnmodeledParams(params))
	return err
}

func Nothing(c *gl.Client) error {
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(nil))
	return err
}

func loop(n int) toolutil.UnmodeledParams {
	if n > 0 {
		return loop(n - 1)
	}
	return toolutil.UnmodeledParams{"looped": n}
}

func Looped(c *gl.Client) error {
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(loop(3)))
	return err
}

func Computed(c *gl.Client, key string) error {
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{key: 1, "known": 2}))
	return err
}

func Outside(c *gl.Client, params toolutil.UnmodeledParams) error {
	params["added"] = 1
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func fill(params toolutil.UnmodeledParams) { params["filled"] = 1 }

func HandedOn(c *gl.Client) error {
	params := toolutil.UnmodeledParams{"known": 1}
	fill(params)
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func named() (params toolutil.UnmodeledParams) {
	params = toolutil.UnmodeledParams{"known": 1}
	return
}

func NamedResult(c *gl.Client) error {
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(named()))
	return err
}

type holder struct{ params toolutil.UnmodeledParams }

func Aliased(c *gl.Client) error {
	params := toolutil.UnmodeledParams{"known": 1}
	alias := params
	alias["invented"] = 2
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func Kept(c *gl.Client) error {
	params := toolutil.UnmodeledParams{"known": 1}
	kept := holder{params: params}
	kept.params["invented"] = 2
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func Appended(c *gl.Client) error {
	params := toolutil.UnmodeledParams{"known": 1}
	list := append([]toolutil.UnmodeledParams{}, params)
	list[0]["invented"] = 2
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func Pointed(c *gl.Client) error {
	params := toolutil.UnmodeledParams{"known": 1}
	pointer := new(params)
	(*pointer)["invented"] = 2
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func pointed() (params toolutil.UnmodeledParams) {
	defer func() { (*new(params))["invented"] = 2 }()
	return toolutil.UnmodeledParams{"known": 1}
}

func PointedResult(c *gl.Client) error {
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(pointed()))
	return err
}

func Panicked(c *gl.Client) (err error) {
	params := toolutil.UnmodeledParams{"known": 1}
	defer func() {
		recover().(toolutil.UnmodeledParams)["invented"] = 2
		_, err = c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	}()
	panic(params)
}

func Emptied(c *gl.Client) error {
	params := toolutil.UnmodeledParams{"known": 1}
	delete(params, "known")
	clear(params)
	params["kept"] = 2
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func Renamed(c *gl.Client) error {
	params := toolutil.UnmodeledParams{"known": 1}
	sent := params
	sent["added"] = 2
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(sent))
	return err
}

func Consulted(c *gl.Client) error {
	var params toolutil.UnmodeledParams
	if params == nil {
		params = toolutil.UnmodeledParams{"known": 1}
	}
	count := len(params)
	for range params {
		count++
	}
	if params["known"] != nil {
		params["counted"] = count
	}
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func Field(c *gl.Client, h holder) error {
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(h.params))
	return err
}

func Converted(c *gl.Client, params map[string]any) error {
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(toolutil.UnmodeledParams(params)))
	return err
}

func Held(c *gl.Client) error {
	option := toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"known": 1})
	_, err := c.Widgets.ArchiveWidget(1, option)
	return err
}
`

// TestReadToolRequests_ParamsSentAheadOfClientGo_AreReadOrReported verifies
// the walk of toolutil.SendUnmodeledParams on a package of one function per
// way the params are built. A literal in place, one a method or a function of
// the package returns, a variable with the keys assigned into it, a declared
// one, one sent under a second name, one compared, measured, ranged over and
// indexed on the way, one a delete and a clear take keys out of, whose keys
// all count, the value of a call that returns another before or after it, a
// named result a bare return answers and a function that calls itself are
// each read into the client-go method and the sorted keys; nil adds nothing. A
// computed key, params the caller hands in, params handed to another function,
// params kept under another name, in a struct, in a list, behind the pointer
// new answers or in a panic, a field, a conversion and an option kept in a
// variable are each a problem, with the keys that could be read beside it, so
// no send passes as one of nothing.
func TestReadToolRequests_ParamsSentAheadOfClientGo_AreReadOrReported(t *testing.T) {
	fixture := newWaitsFixtureWith(t, nil, map[string]string{"internal/tools/senders/senders.go": unmodeledTool})

	read, err := ReadToolRequests(fixture.root)
	if err != nil {
		t.Fatalf("ReadToolRequests: %v", err)
	}
	const archive = "Widgets.ArchiveWidget"
	want := []UnmodeledSend{
		{Site: "senders.Aliased", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "senders.Appended", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "senders.Checked", Method: archive, Params: []string{"checked"}},
		{Site: "senders.Computed", Method: archive, Params: []string{"known"}, Problem: problemComputedKey},
		{Site: "senders.Consulted", Method: archive, Params: []string{"counted", "known"}},
		{Site: "senders.Converted", Method: archive, Problem: problemUnreadable},
		{Site: "senders.Counted", Method: archive, Params: []string{"counted"}},
		{Site: "senders.Declared", Method: archive, Params: []string{"extra"}},
		{Site: "senders.Early", Method: archive, Params: []string{"color", "shape"}},
		{Site: "senders.Emptied", Method: archive, Params: []string{"kept", "known"}},
		{Site: "senders.Field", Method: archive, Problem: problemUnreadable},
		{Site: "senders.HandedOn", Method: archive, Params: []string{"known"}, Problem: problemHandedOn},
		{Site: "senders.Held", Params: []string{"known"}, Problem: problemNotHanded},
		{Site: "senders.Kept", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "senders.Literal", Method: "Widgets.UpdateWidget", Params: []string{"color", "not[shape]"}},
		{Site: "senders.Looped", Method: archive, Params: []string{"looped"}},
		{Site: "senders.Method", Method: "Widgets.ListWidgets", Params: []string{"color", "shape"}},
		{Site: "senders.NamedResult", Method: archive, Params: []string{"known"}},
		{Site: "senders.Nothing", Method: archive},
		{Site: "senders.Outside", Method: archive, Params: []string{"added"}, Problem: problemOutside},
		{Site: "senders.Panicked", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "senders.Pointed", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "senders.PointedResult", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "senders.Renamed", Method: archive, Params: []string{"added", "known"}},
		{Site: "senders.Variable", Method: archive, Params: []string{"color", "shape", "weight"}},
	}
	assertSends(t, read.Unmodeled, want)
	if !slices.IsSortedFunc(read.Unmodeled, func(a, b UnmodeledSend) int { return strings.Compare(a.Site, b.Site) }) {
		t.Errorf("sends are not sorted by site: %+v", read.Unmodeled)
	}
}

// assertSends holds the sends read to the ones wanted, one per site, each
// under a subtest named after its site.
func assertSends(t *testing.T, sends, want []UnmodeledSend) {
	t.Helper()
	if len(sends) != len(want) {
		t.Errorf("read %d sends, want %d: %+v", len(sends), len(want), sends)
	}
	for _, expected := range want {
		t.Run(expected.Site, func(t *testing.T) {
			index := slices.IndexFunc(sends, func(send UnmodeledSend) bool { return send.Site == expected.Site })
			if index < 0 {
				t.Fatalf("no send of %s", expected.Site)
			}
			got := sends[index]
			if got.Method != expected.Method || got.Problem != expected.Problem || !slices.Equal(got.Params, expected.Params) {
				t.Errorf("send = %+v, want %+v", got, expected)
			}
		})
	}
}

// ownedTool is a tool package whose params variables are declared in every
// place one can be: by the function, as its parameter or its result, by a
// closure in it, by a range and by the package. Each is assigned in the
// function that sends it, which says nothing about what it held before.
const ownedTool = `package owners

import (
	gl "example.com/fixture/gitlab.com/gitlab-org/api/client-go/v3"
	"example.com/fixture/internal/toolutil"
)

var shared = toolutil.UnmodeledParams{"hidden": 1}

func Parameter(c *gl.Client, params toolutil.UnmodeledParams) error {
	if params == nil {
		params = toolutil.UnmodeledParams{"known": 1}
	}
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func PackageVariable(c *gl.Client, reset bool) error {
	if reset {
		shared = toolutil.UnmodeledParams{"known": 1}
	}
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(shared))
	return err
}

func ClosureParameter(c *gl.Client) error {
	send := func(params toolutil.UnmodeledParams) error {
		if params == nil {
			params = toolutil.UnmodeledParams{"known": 1}
		}
		_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
		return err
	}
	return send(toolutil.UnmodeledParams{"hidden": 1})
}

func ClosureResult(c *gl.Client) {
	build := func() (params toolutil.UnmodeledParams) {
		params = toolutil.UnmodeledParams{"known": 1}
		defer func() { _, _ = c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params)) }()
		return toolutil.UnmodeledParams{"hidden": 1}
	}
	build()
}

func ClosureVariable(c *gl.Client) error {
	params := toolutil.UnmodeledParams{"known": 1}
	add := func() { (params["added"]) = 1 }
	add()
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func Result(c *gl.Client) (params toolutil.UnmodeledParams, err error) {
	params = toolutil.UnmodeledParams{"known": 1}
	defer func() { _, err = c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params)) }()
	if err != nil {
		return params, err
	}
	return toolutil.UnmodeledParams{"answered": 1}, nil
}

func ResultBare(c *gl.Client) (params toolutil.UnmodeledParams, send func()) {
	params = toolutil.UnmodeledParams{"known": 1}
	send = func() { _, _ = c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params)) }
	return
}

func ResultExplicit(c *gl.Client) (params toolutil.UnmodeledParams, send func()) {
	params = toolutil.UnmodeledParams{"known": 1}
	return params, func() { _, _ = c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params)) }
}

func ResultUnnamed(c *gl.Client) (toolutil.UnmodeledParams, func()) {
	params := toolutil.UnmodeledParams{"known": 1}
	return params, func() { _, _ = c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params)) }
}

func ResultConcurrent(c *gl.Client) (params toolutil.UnmodeledParams) {
	params = toolutil.UnmodeledParams{"known": 1}
	go func() { _, _ = c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params)) }()
	return params
}

var ResultOfLiteral = func(c *gl.Client) (params toolutil.UnmodeledParams, send func()) {
	params = toolutil.UnmodeledParams{"known": 1}
	return params, func() { _, _ = c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params)) }
}

func Callers(c *gl.Client) {
	params, send := ResultExplicit(c)
	params["hidden"] = 1
	send()
	ResultConcurrent(c)["hidden"] = 1
}

func deferred()(params toolutil.UnmodeledParams) {
	defer func() { params["late"] = 1 }()
	return toolutil.UnmodeledParams{"known": 1}
}

func Deferred(c *gl.Client) error {
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(deferred()))
	return err
}

func RangeDeclared(c *gl.Client, list []toolutil.UnmodeledParams) error {
	for _, params := range list {
		params["known"] = 1
		if _, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params)); err != nil {
			return err
		}
	}
	return nil
}

func RangeAssigned(c *gl.Client, list []toolutil.UnmodeledParams) error {
	var params toolutil.UnmodeledParams
	for _, params = range list {
	}
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func RangeKey(c *gl.Client) error {
	params := toolutil.UnmodeledParams{}
	for params["counted"] = range 3 {
	}
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func RangeChannel(c *gl.Client, queue chan toolutil.UnmodeledParams) error {
	var params toolutil.UnmodeledParams
	for params = range queue {
	}
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func TypeSwitch(c *gl.Client, value any) error {
	switch params := value.(type) {
	case toolutil.UnmodeledParams:
		params["known"] = 1
		_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
		return err
	}
	return nil
}
`

// TestReadToolRequests_AVariableDeclaredElsewhere_IsNotTakenForLocal verifies
// that where a params variable is declared, and not where it is assigned,
// decides whether the walk has seen all it can hold. One the caller hands in,
// to the function or to a closure, and one of the package carry keys nobody
// here wrote, so an assignment beside them leaves the problem standing. A
// range hands over the maps of a list, or those a channel delivers, and a type
// switch the value it looks at, a problem each, and a range writes a key when a
// key is its target. A
// named result of the function a call asks for it is local: it holds what the
// body assigns it, what each return hands it and what a deferred function adds
// after. One of the function that sends holds the same and leaves with the
// caller as well, who can add a key before a returned closure or a goroutine
// sends it, so it is reported as the unnamed result of the same function is. A
// closure's holds what its returns hand it, which the walk does not follow and
// reports.
func TestReadToolRequests_AVariableDeclaredElsewhere_IsNotTakenForLocal(t *testing.T) {
	fixture := newWaitsFixtureWith(t, nil, map[string]string{"internal/tools/owners/owners.go": ownedTool})

	read, err := ReadToolRequests(fixture.root)
	if err != nil {
		t.Fatalf("ReadToolRequests: %v", err)
	}
	const archive = "Widgets.ArchiveWidget"
	assertSends(t, read.Unmodeled, []UnmodeledSend{
		{Site: "owners.ClosureParameter", Method: archive, Params: []string{"known"}, Problem: problemOutside},
		{Site: "owners.ClosureResult", Method: archive, Params: []string{"known"}, Problem: problemUnreadable},
		{Site: "owners.ClosureVariable", Method: archive, Params: []string{"added", "known"}},
		{Site: "owners.Deferred", Method: archive, Params: []string{"known", "late"}},
		{Site: "owners.PackageVariable", Method: archive, Params: []string{"known"}, Problem: problemOutside},
		{Site: "owners.Parameter", Method: archive, Params: []string{"known"}, Problem: problemOutside},
		{Site: "owners.RangeAssigned", Method: archive, Problem: problemUnreadable},
		{Site: "owners.RangeChannel", Method: archive, Problem: problemUnreadable},
		{Site: "owners.RangeDeclared", Method: archive, Params: []string{"known"}, Problem: problemUnreadable},
		{Site: "owners.RangeKey", Method: archive, Params: []string{"counted"}},
		{Site: "owners.Result", Method: archive, Params: []string{"answered", "known"}, Problem: problemKeptElsewhere},
		{Site: "owners.ResultBare", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "owners.ResultConcurrent", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "owners.ResultExplicit", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "owners.ResultOfLiteral", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "owners.ResultUnnamed", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "owners.TypeSwitch", Method: archive, Params: []string{"known"}, Problem: problemUnreadable},
	})
}

// pairedTool is a tool package whose helpers return two maps of params, both
// of which reach one send: a helper that writes them in its return, one that
// names its results, and one that calls itself with the two places swapped.
const pairedTool = `package pairs

import (
	gl "example.com/fixture/gitlab.com/gitlab-org/api/client-go/v3"
	"example.com/fixture/internal/toolutil"
)

func written() (toolutil.UnmodeledParams, toolutil.UnmodeledParams) {
	return toolutil.UnmodeledParams{"first": 1}, toolutil.UnmodeledParams{"second": 2}
}

func Written(c *gl.Client, swap bool) error {
	params, other := written()
	if swap {
		params = other
	}
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func named() (params, other toolutil.UnmodeledParams) {
	params = toolutil.UnmodeledParams{"first": 1}
	other = toolutil.UnmodeledParams{"second": 2}
	return
}

func Named(c *gl.Client, swap bool) error {
	params, other := named()
	if swap {
		params = other
	}
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func swapped(n int) (toolutil.UnmodeledParams, toolutil.UnmodeledParams) {
	if n > 0 {
		params, other := swapped(n - 1)
		return other, params
	}
	return toolutil.UnmodeledParams{"first": 1}, toolutil.UnmodeledParams{"second": 2}
}

func Swapped(c *gl.Client) error {
	params, _ := swapped(3)
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func One(c *gl.Client) error {
	_, other := written()
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(other))
	return err
}
`

// TestReadToolRequests_AHelperWithTwoResults_IsReadAtEach verifies that a
// helper is remembered with the result that was read of it. A send that both
// results of one helper can reach carries the keys of both, whether the helper
// writes them in its return, names them or is met again through itself, which
// still ends; one that a single result reaches carries that one's alone.
func TestReadToolRequests_AHelperWithTwoResults_IsReadAtEach(t *testing.T) {
	fixture := newWaitsFixtureWith(t, nil, map[string]string{"internal/tools/pairs/pairs.go": pairedTool})

	read, err := ReadToolRequests(fixture.root)
	if err != nil {
		t.Fatalf("ReadToolRequests: %v", err)
	}
	const archive = "Widgets.ArchiveWidget"
	both := []string{"first", "second"}
	assertSends(t, read.Unmodeled, []UnmodeledSend{
		{Site: "pairs.Named", Method: archive, Params: both},
		{Site: "pairs.One", Method: archive, Params: []string{"second"}},
		{Site: "pairs.Swapped", Method: archive, Params: both},
		{Site: "pairs.Written", Method: archive, Params: both},
	})
}

// sharedTool is a tool package whose helpers answer one map at two places, so
// the caller can write a key through the result it does not send: with named
// results and a bare return, with the same results spelled out, by returning
// one of them at both places, with results that have no name, and by calling
// itself. The last helper keeps its map at one place, under a second name of
// its own.
const sharedTool = `package twins

import (
	gl "example.com/fixture/gitlab.com/gitlab-org/api/client-go/v3"
	"example.com/fixture/internal/toolutil"
)

func bare() (params, other toolutil.UnmodeledParams) {
	params = toolutil.UnmodeledParams{"known": 1}
	other = params
	return
}

func Bare(c *gl.Client) error {
	kept, params := bare()
	kept["hidden"] = 2
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func explicit() (params, other toolutil.UnmodeledParams) {
	params = toolutil.UnmodeledParams{"known": 1}
	other = params
	return params, other
}

func Explicit(c *gl.Client) error {
	kept, params := explicit()
	kept["hidden"] = 2
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func repeated() (params, other toolutil.UnmodeledParams) {
	params = toolutil.UnmodeledParams{"known": 1}
	return params, params
}

func Repeated(c *gl.Client) error {
	kept, params := repeated()
	kept["hidden"] = 2
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func unnamed() (toolutil.UnmodeledParams, toolutil.UnmodeledParams) {
	params := toolutil.UnmodeledParams{"known": 1}
	return params, params
}

func Unnamed(c *gl.Client, again bool) error {
	params, _ := unnamed()
	if again {
		kept, second := unnamed()
		kept["hidden"] = 2
		params = second
	}
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}

func Again(c *gl.Client, n int) (params, other toolutil.UnmodeledParams) {
	if n > 0 {
		kept, sent := Again(c, n-1)
		kept["hidden"] = 2
		_, _ = c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(sent))
	}
	params = toolutil.UnmodeledParams{"known": 1}
	other = params
	return
}

func single() (params toolutil.UnmodeledParams, err error) {
	params = toolutil.UnmodeledParams{"known": 1}
	built := params
	built["added"] = 2
	return built, nil
}

func Single(c *gl.Client) error {
	params, err := single()
	if err != nil {
		return err
	}
	_, err = c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(params))
	return err
}
`

// TestReadToolRequests_AMapTwoResultsShare_IsReported verifies that a map a
// helper answers at two places is kept under another name, whichever way the
// helper writes it there. The caller can add a key through the result that is
// not sent, which no read of the other sees, so it is reported even when the
// caller sends both places of one call and one of the next, and when the helper
// is the function that sends. A map a helper names twice and answers once is
// read whole.
func TestReadToolRequests_AMapTwoResultsShare_IsReported(t *testing.T) {
	fixture := newWaitsFixtureWith(t, nil, map[string]string{"internal/tools/twins/twins.go": sharedTool})

	read, err := ReadToolRequests(fixture.root)
	if err != nil {
		t.Fatalf("ReadToolRequests: %v", err)
	}
	const archive = "Widgets.ArchiveWidget"
	known := []string{"known"}
	assertSends(t, read.Unmodeled, []UnmodeledSend{
		{Site: "twins.Again", Method: archive, Params: known, Problem: problemKeptElsewhere},
		{Site: "twins.Bare", Method: archive, Params: known, Problem: problemKeptElsewhere},
		{Site: "twins.Explicit", Method: archive, Params: known, Problem: problemKeptElsewhere},
		{Site: "twins.Repeated", Method: archive, Params: known, Problem: problemKeptElsewhere},
		{Site: "twins.Single", Method: archive, Params: []string{"added", "known"}},
		{Site: "twins.Unnamed", Method: archive, Params: known, Problem: problemKeptElsewhere},
	})
}

// namedTool is a tool package that reaches toolutil.SendUnmodeledParams by
// something other than a call of it in a function: each way the function
// value can be handed about, and a call in a literal nested inside a package
// variable's value.
const namedTool = `package names

import (
	gl "example.com/fixture/gitlab.com/gitlab-org/api/client-go/v3"
	"example.com/fixture/internal/toolutil"
)

type option func(toolutil.UnmodeledParams) gl.RequestOptionFunc

type sender struct{ add option }

var other, packageAlias = 1, toolutil.SendUnmodeledParams

var table = sender{add: func(params toolutil.UnmodeledParams) gl.RequestOptionFunc {
	return toolutil.SendUnmodeledParams(params)
}}

func ThroughThePackage(c *gl.Client) error {
	_, err := c.Widgets.ArchiveWidget(1, packageAlias(toolutil.UnmodeledParams{"hidden": 1}))
	return err
}

func Alias(c *gl.Client) error {
	send := toolutil.SendUnmodeledParams
	_, err := c.Widgets.ArchiveWidget(1, send(toolutil.UnmodeledParams{"hidden": 1}))
	return err
}

func Kept(c *gl.Client) error {
	kept := sender{add: toolutil.SendUnmodeledParams}
	_, err := c.Widgets.ArchiveWidget(1, kept.add(toolutil.UnmodeledParams{"hidden": 1}))
	return err
}

func apply(add option) gl.RequestOptionFunc { return add(toolutil.UnmodeledParams{"hidden": 1}) }

func Argument(c *gl.Client) error {
	_, err := c.Widgets.ArchiveWidget(1, apply(toolutil.SendUnmodeledParams))
	return err
}

func returned() option { return toolutil.SendUnmodeledParams }

func Returned(c *gl.Client) error {
	_, err := c.Widgets.ArchiveWidget(1, returned()(toolutil.UnmodeledParams{"hidden": 1}))
	return err
}

func Converted(c *gl.Client) error {
	_, err := c.Widgets.ArchiveWidget(1, option(toolutil.SendUnmodeledParams)(toolutil.UnmodeledParams{"hidden": 1}))
	return err
}

type wrapper struct{}

func (wrapper) add(params toolutil.UnmodeledParams) gl.RequestOptionFunc {
	return toolutil.SendUnmodeledParams(params)
}

func MethodValue(c *gl.Client) error {
	send := wrapper{}.add
	_, err := c.Widgets.ArchiveWidget(1, send(toolutil.UnmodeledParams{"hidden": 1}))
	return err
}

func Parenthesized(c *gl.Client) error {
	_, err := c.Widgets.ArchiveWidget(1, (toolutil.SendUnmodeledParams)(toolutil.UnmodeledParams{"known": 1}))
	return err
}

var build = func() toolutil.UnmodeledParams { return toolutil.UnmodeledParams{"known": 1} }

func Rebuild() {
	build = func() toolutil.UnmodeledParams { return toolutil.UnmodeledParams{"hidden": 1} }
}

func Seam(c *gl.Client) error {
	_, err := c.Widgets.ArchiveWidget(1, toolutil.SendUnmodeledParams(build()))
	return err
}
`

// TestUncalledUses_ADeclarationTheParserCouldNotRead_IsPassedOver verifies that
// a declaration with nothing to walk ends nothing: a use the next declaration
// of the same file holds is still reported.
func TestUncalledUses_ADeclarationTheParserCouldNotRead_IsPassedOver(t *testing.T) {
	use := ast.NewIdent(sendUnmodeledName)
	file := &ast.File{Decls: []ast.Decl{
		&ast.BadDecl{},
		&ast.GenDecl{Tok: token.VAR, Specs: []ast.Spec{&ast.ValueSpec{Names: []*ast.Ident{ast.NewIdent("alias")}, Values: []ast.Expr{use}}}},
	}}
	helper := types.NewFunc(token.NoPos, types.NewPackage("example.com/x/internal/toolutil", "toolutil"), sendUnmodeledName, types.NewSignatureType(nil, nil, nil, nil, nil, false))
	pkg := &packages.Package{
		PkgPath: "example.com/x/internal/tools/p", Syntax: []*ast.File{file},
		TypesInfo: &types.Info{Uses: map[*ast.Ident]types.Object{use: helper}},
	}

	if got := uncalledUses(pkg, sendUnmodeledName, nil); !slices.Equal(got, []string{"p.alias"}) {
		t.Errorf("uncalledUses = %v, want the variable after the unreadable declaration", got)
	}
}

// TestReadToolRequests_AFunctionReachedAsAValue_IsReported verifies that no
// send is lost behind a function value. toolutil.SendUnmodeledParams under a
// local or a package name, in a struct field, handed to a function, returned,
// converted, and called in a literal nested inside a package variable's value
// are each reported where the function is named; a method that wraps it is
// reported for the params its caller hands in, so a method value of it hides
// nothing. The call in parentheses is a call like any other and is read.
// Params built by a function a variable holds are unreadable, since another
// assignment can put another function there.
func TestReadToolRequests_AFunctionReachedAsAValue_IsReported(t *testing.T) {
	fixture := newWaitsFixtureWith(t, nil, map[string]string{"internal/tools/names/names.go": namedTool})

	read, err := ReadToolRequests(fixture.root)
	if err != nil {
		t.Fatalf("ReadToolRequests: %v", err)
	}
	const archive = "Widgets.ArchiveWidget"
	assertSends(t, read.Unmodeled, []UnmodeledSend{
		{Site: "names.Alias", Problem: problemUncalled},
		{Site: "names.Argument", Problem: problemUncalled},
		{Site: "names.Converted", Problem: problemUncalled},
		{Site: "names.Kept", Problem: problemUncalled},
		{Site: "names.Parenthesized", Method: archive, Params: []string{"known"}},
		{Site: "names.Seam", Method: archive, Problem: problemUnreadable},
		{Site: "names.packageAlias", Problem: problemUncalled},
		{Site: "names.returned", Problem: problemUncalled},
		{Site: "names.table", Problem: problemUncalled},
		{Site: "names.wrapper.add", Problem: problemNotHanded + "; " + problemOutside},
	})
}
