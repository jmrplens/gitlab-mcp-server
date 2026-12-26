// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// VersionedGitLab is a stand-in GitLab that answers GET /version with a status
// and a body, hands every other request to Next, and counts both. It is the
// fixture for a write that carries a parameter older instances ignore
// ([gitlabclient.Client.RunsRelease]): whether the version was asked for, and
// whether anything was sent to an instance not known to read the parameter.
type VersionedGitLab struct {
	VersionStatus int
	VersionBody   string
	Next          http.Handler

	asked, sent atomic.Int64
}

// ServeHTTP counts the request and answers it.
func (g *VersionedGitLab) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/api/v4/version" {
		g.asked.Add(1)
		RespondJSON(w, g.VersionStatus, g.VersionBody)
		return
	}
	g.sent.Add(1)
	g.Next.ServeHTTP(w, r)
}

// Asked returns how many times the version was read.
func (g *VersionedGitLab) Asked() int64 { return g.asked.Load() }

// Sent returns how many requests other than a read of the version arrived.
func (g *VersionedGitLab) Sent() int64 { return g.sent.Load() }

// ReleaseCase is one answer to GET /version and what
// [gitlabclient.Client.RunsRelease] makes of it.
type ReleaseCase struct {
	Name   string
	Status int
	Body   string
	// Reads is whether the instance is known to run the release.
	Reads bool
	// Reports is what a refusal says of the instance, empty where Reads.
	Reports string
}

// AssertHeld holds a write that carries a parameter older instances ignore to
// what the case says of the instance, given the error the handler returned:
// the version read once, then the write sent once without an error where the
// instance reads the parameter, and nothing sent where it is not known to. The
// refusal has to say each of says and what the instance reports.
func (c ReleaseCase) AssertHeld(t *testing.T, gitlab *VersionedGitLab, err error, says ...string) {
	t.Helper()
	if gitlab.Asked() != 1 {
		t.Errorf("the version was read %d time(s), want once", gitlab.Asked())
	}
	if c.Reads {
		if err != nil || gitlab.Sent() != 1 {
			t.Errorf("error = %v after %d write(s), want the write sent once", err, gitlab.Sent())
		}
		return
	}
	if gitlab.Sent() != 0 {
		t.Errorf("%d write(s) were sent, want none to an instance not known to read the parameter", gitlab.Sent())
	}
	if err == nil {
		t.Error("error = nil, want the parameter refused")
		return
	}
	for _, want := range append(says, c.Reports) {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to say %q", err, want)
		}
	}
}

// ReleaseCases returns the answers a write held to release major.minor has to
// tell apart: the release, its Enterprise Edition and a prerelease of the next
// minor run it, and the release before, a prerelease of the release itself and
// a version that was refused, was not answered or is not one are not known to.
// The release before the first of a major is the last of the major before it,
// GitLab's twelfth.
func ReleaseCases(major, minor int) []ReleaseCase {
	const unread = "this instance's version could not be read"
	before := fmt.Sprintf("%d.%d.4-ee", major, minor-1)
	if minor == 0 {
		before = fmt.Sprintf("%d.11.4-ee", major-1)
	}
	versions := []struct {
		name, version string
		reads         bool
	}{
		{"the release", fmt.Sprintf("%d.%d.0", major, minor), true},
		{"its Enterprise Edition", fmt.Sprintf("%d.%d.1-ee", major, minor), true},
		{"a prerelease of the next minor", fmt.Sprintf("%d.%d.0-pre", major, minor+1), true},
		{"the release before", before, false},
		{"a prerelease of the release", fmt.Sprintf("%d.%d.0-pre", major, minor), false},
		{"a release candidate of the release", fmt.Sprintf("%d.%d.0-rc42", major, minor), false},
		{"its Enterprise Edition release candidate", fmt.Sprintf("%d.%d.0-rc42-ee", major, minor), false},
	}
	cases := make([]ReleaseCase, 0, len(versions)+3)
	for _, v := range versions {
		released := ReleaseCase{Name: v.name, Status: http.StatusOK, Body: `{"version":"` + v.version + `"}`, Reads: v.reads}
		if !v.reads {
			released.Reports = "this instance reports " + v.version
		}
		cases = append(cases, released)
	}
	return append(cases,
		ReleaseCase{
			Name: "a version refused to the token", Status: http.StatusForbidden,
			Reports: "this instance refused this token its version, which a fine-grained token reads only when it grants Metadata: Read",
			Body:    `{"error":"insufficient_granular_scope","error_description":"Access denied: Your Personal Access Token lacks the required permissions: [Metadata: Read]."}`,
		},
		ReleaseCase{Name: "a version not answered", Status: http.StatusNotFound, Body: `{"message":"404 Not Found"}`, Reports: unread},
		ReleaseCase{Name: "a version that is not one", Status: http.StatusOK, Body: `{"version":"unknown"}`, Reports: unread},
	)
}
