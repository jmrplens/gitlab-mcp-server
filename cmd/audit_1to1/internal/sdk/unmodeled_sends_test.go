// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package sdk

import (
	"slices"
	"strings"
	"testing"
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
// indexed on the way, the value of a call that returns another before or after
// it and a function that calls itself are each read into the client-go method
// and the sorted keys; nil adds nothing. A computed key, params the caller
// hands in, params handed to another function, params kept under another name,
// in a struct or in a list, a named result, a field, a conversion and an
// option kept in a variable are each a problem, with the keys that could be
// read beside it, so no send passes as one of nothing.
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
		{Site: "senders.Field", Method: archive, Problem: problemUnreadable},
		{Site: "senders.HandedOn", Method: archive, Params: []string{"known"}, Problem: problemHandedOn},
		{Site: "senders.Held", Params: []string{"known"}, Problem: problemNotHanded},
		{Site: "senders.Kept", Method: archive, Params: []string{"known"}, Problem: problemKeptElsewhere},
		{Site: "senders.Literal", Method: "Widgets.UpdateWidget", Params: []string{"color", "not[shape]"}},
		{Site: "senders.Looped", Method: archive, Params: []string{"looped"}},
		{Site: "senders.Method", Method: "Widgets.ListWidgets", Params: []string{"color", "shape"}},
		{Site: "senders.NamedResult", Method: archive, Problem: problemUnreadable},
		{Site: "senders.Nothing", Method: archive},
		{Site: "senders.Outside", Method: archive, Params: []string{"added"}, Problem: problemOutside},
		{Site: "senders.Renamed", Method: archive, Params: []string{"added", "known"}},
		{Site: "senders.Variable", Method: archive, Params: []string{"color", "shape", "weight"}},
	}
	if len(read.Unmodeled) != len(want) {
		t.Errorf("read %d sends, want %d: %+v", len(read.Unmodeled), len(want), read.Unmodeled)
	}
	for _, expected := range want {
		t.Run(strings.TrimPrefix(expected.Site, "senders."), func(t *testing.T) {
			index := slices.IndexFunc(read.Unmodeled, func(send UnmodeledSend) bool { return send.Site == expected.Site })
			if index < 0 {
				t.Fatalf("no send of %s", expected.Site)
			}
			got := read.Unmodeled[index]
			if got.Method != expected.Method || got.Problem != expected.Problem || !slices.Equal(got.Params, expected.Params) {
				t.Errorf("send = %+v, want %+v", got, expected)
			}
		})
	}
	if !slices.IsSortedFunc(read.Unmodeled, func(a, b UnmodeledSend) int { return strings.Compare(a.Site, b.Site) }) {
		t.Errorf("sends are not sorted by site: %+v", read.Unmodeled)
	}
}
