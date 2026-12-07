// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
)

// minAuthenticatingRoutes is the floor below which the authentication half of
// a record is not describing a GitLab, for the failure every other floor
// exists for: a walk that half ran records fewer routes rather than failing,
// and a route it lost reads downstream as one GitLab's public bypass serves.
//
// It was set before the first version 7 recording, from GitLab 19.6.1's
// source: the 202 API classes whose filters call authenticate! or
// authenticated_as_admin! unconditionally mount about 930 routes, and
// authenticate_non_get! guards about 146 more that are not a GET, before any
// route block that authenticates on its own. This keeps well under
// two-thirds of that, the margin the other floors keep, and the first
// recording replaces it with two-thirds of what it counts.
const minAuthenticatingRoutes = 600

// authenticationProblems reports the ways the authentication half of a
// version 7 record cannot be rested on: too few routes recorded as
// authenticating, every route recorded as one, which is a filter every route
// runs read as authenticating, and a site a reader would misread.
func authenticationProblems(doc apilive.Document) []string {
	var problems []string
	got := doc.AuthenticatingRoutes()
	if got < minAuthenticatingRoutes {
		problems = append(problems, fmt.Sprintf(
			"it holds %d routes whose code refuses an anonymous request and a GitLab has at least %d: the authentication "+
				"walk did not finish, or an introspection that does not walk it wrote the record",
			got, minAuthenticatingRoutes,
		))
	}
	if got > 0 && got == len(doc.Routes) {
		problems = append(problems, fmt.Sprintf(
			"every one of its %d routes refuses an anonymous request: GitLab serves some anonymously, so the walk read "+
				"a filter every route runs as one that authenticates, and no read would be left public",
			got,
		))
	}
	return append(problems, authenticationSiteProblems(doc.Routes)...)
}

// authenticationSiteProblems holds every recorded authentication to what a
// reader takes from it: a place Grape runs before the route serves, a chain
// ending at a helper that refuses an anonymous request, a line to read, and
// no authenticate_non_get! on a route mounted for GET or HEAD, which that
// helper lets through.
func authenticationSiteProblems(routes []apilive.Route) []string {
	places := apilive.AuthenticatedAt()
	var unknown, unended, unlocated, readMethod []string
	for _, route := range routes {
		site := route.Authentication
		if site == nil {
			continue
		}
		name := route.Method + " " + route.Path
		if !slices.Contains(places, site.At) {
			unknown = append(unknown, name+" "+quoted(site.At))
		}
		if !site.EndsAtARefusal() {
			unended = append(unended, name+" "+quoted(site.Terminal()))
		}
		if site.File == "" || site.Line <= 0 {
			unlocated = append(unlocated, name)
		}
		if site.Terminal() == apilive.HelperAuthenticateNonGet && (route.Method == http.MethodGet || route.Method == http.MethodHead) {
			readMethod = append(readMethod, name+" "+site.File+":"+strconv.Itoa(site.Line))
		}
	}
	problems := reportSites(nil, unknown,
		"%d authentications name a place nothing here reads (%s): introspect.rb records a filter this build does not know")
	problems = reportSites(problems, unended,
		"%d authentications end at no helper that refuses an anonymous request (%s): the route would read as refusing "+
			"one on the strength of a call that does not")
	problems = reportSites(problems, unlocated,
		"%d authentications carry no file and line (%s): nobody could read the code that refuses the request")
	return reportSites(problems, readMethod,
		"%d routes mounted for GET or HEAD are recorded as authenticated by authenticate_non_get! (%s): that helper "+
			"lets those methods through, so the route serves an anonymous request")
}

// authenticationSummary is the authentication line of a report: how many
// routes refuse an anonymous request, which no public bypass serves from
// GitLab 19.6 on.
func authenticationSummary(doc apilive.Document) string {
	return fmt.Sprintf("%d routes refuse an anonymous request before they serve, and no public project or group serves "+
		"them to a fine-grained token its grant does not cover", doc.Source.AuthenticatingRoutes)
}
