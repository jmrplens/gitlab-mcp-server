// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"maps"
	"testing"
)

// PresenceCase is one state of an optional parameter GitLab gives a meaning of
// its own: left out, sent as its zero value, or sent as another value. A
// handler that reads a zero as "left out" loses the second state, and one that
// sends a zero for a parameter left out invents it.
type PresenceCase struct {
	// Name names the case as a subtest.
	Name string
	// Params is what the caller sends beside the parameters every case shares.
	Params map[string]any
	// Want is what the request must carry, by parameter name as GitLab spells
	// it, and "" for a parameter the request must not carry at all.
	Want map[string]string
}

// Carried looks one parameter up in the last request a fixture received, and
// reports whether the request carried it. [WriteRecorder.Member] and
// [QueryRecorder.Param] are the two the recorders offer.
type Carried func(name string) (string, bool)

// AssertPresence runs every case as a subtest: send calls the handler with
// base and the case's parameters together, and returns the lookup of the
// request that reached GitLab. A nil base is no shared parameter.
func AssertPresence(t *testing.T, base map[string]any, cases []PresenceCase, send func(t *testing.T, params map[string]any) Carried) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			params := make(map[string]any, len(base)+len(c.Params))
			maps.Copy(params, base)
			maps.Copy(params, c.Params)
			reportPresence(t, c, send(t, params))
		})
	}
}

// reportPresence reports every parameter of the case the request carries
// otherwise than the case wants.
func reportPresence(t memberReporter, c PresenceCase, carried Carried) {
	t.Helper()
	for name, want := range c.Want {
		if got, sent := carried(name); sent != (want != "") || got != want {
			t.Errorf("the request carries %s = %q (sent %v), want %q (sent %v)", name, got, sent, want, want != "")
		}
	}
}
