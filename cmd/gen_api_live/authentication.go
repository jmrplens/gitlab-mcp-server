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
// The first version 7 recording, at 19.6.1-ee, has 1492 routes whose code
// refuses an anonymous request (511 GET, 415 POST, 323 PUT, 208 DELETE and 35
// PATCH), and this keeps the two-thirds margin the other floors keep.
const minAuthenticatingRoutes = 994

// minAnonymousReads is the floor on the other side: the GET routes a record
// leaves without an authentication, which are the reads GitLab's public
// bypass can serve. A walk that misreads a helper many classes share as one
// that always refuses marks hundreds of public reads at once, and every
// route it marks is withheld from a fine-grained token whose grant does not
// cover it while GitLab would serve it: nothing leaks, and sessions silently
// lose reads. The first version 7 recording, at 19.6.1-ee, leaves 481 GET
// routes anonymous, and this keeps the same two-thirds margin. A record in
// which every route authenticates is the extreme of the same misreading, and
// this floor refuses it too.
const minAnonymousReads = 320

// authenticationProblems reports the ways the authentication half of a
// version 7 record cannot be rested on: too few routes recorded as
// authenticating, too few GET routes left anonymous, which is a walk reading a
// shared helper as one that refuses, and a site a reader would misread.
func authenticationProblems(doc apilive.Document) []string {
	var problems []string
	if got := doc.AuthenticatingRoutes(); got < minAuthenticatingRoutes {
		problems = append(problems, fmt.Sprintf(
			"it holds %d routes whose code refuses an anonymous request and a GitLab has at least %d: the authentication "+
				"walk did not finish, or an introspection that does not walk it wrote the record",
			got, minAuthenticatingRoutes,
		))
	}
	if got := anonymousReads(doc.Routes); got < minAnonymousReads {
		problems = append(problems, fmt.Sprintf(
			"it leaves %d GET routes serving an anonymous request and a GitLab has at least %d: the walk read a helper "+
				"many routes share as one that refuses an anonymous request, and the reads it marked would be withheld "+
				"from every fine-grained token whose grant does not cover them while GitLab serves them",
			got, minAnonymousReads,
		))
	}
	return append(problems, authenticationSiteProblems(doc.Routes)...)
}

// anonymousReads counts the GET routes a record leaves without an
// authentication.
func anonymousReads(routes []apilive.Route) int {
	count := 0
	for _, route := range routes {
		if route.Method == http.MethodGet && route.Authentication == nil {
			count++
		}
	}
	return count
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
