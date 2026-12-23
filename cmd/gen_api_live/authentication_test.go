// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
)

// authenticationSite is the authentication route i of a fixture carries: a
// class filter calling authenticate!, located on a line of its own.
func authenticationSite(i int) *apilive.Authentication {
	return &apilive.Authentication{
		At: apilive.AuthenticatedBefore, Calls: []string{apilive.HelperAuthenticate},
		File: "lib/api/fixture.rb", Line: 10 + i, Text: "before { authenticate! }",
	}
}

// authenticationDocument is a document holding count routes whose code
// refuses an anonymous request and, after them, the floor's worth of GET
// routes that serve one, which every authentication rule passes: the base
// each case below edits.
func authenticationDocument(count int) apilive.Document {
	doc := apilive.Document{}
	for i := range count {
		doc.Routes = append(doc.Routes, apilive.Route{Method: "GET", Path: routePath(i), Authentication: authenticationSite(i)})
	}
	for i := range minAnonymousReads {
		doc.Routes = append(doc.Routes, apilive.Route{Method: "GET", Path: "/api/:version/anonymous/" + itoa(i)})
	}
	return doc
}

// anonymousReadsProblem is the sentence the floor on anonymous reads refuses a
// record leaving got GET routes anonymous with.
func anonymousReadsProblem(got int) string {
	return fmt.Sprintf("it leaves %d GET routes serving an anonymous request and a GitLab has at least %d: the walk "+
		"read a helper many routes share as one that refuses an anonymous request, and the reads it marked would be "+
		"withheld from every fine-grained token whose grant does not cover them while GitLab serves them",
		got, minAnonymousReads)
}

// TestAuthenticationProblems_EachRule_NamesWhatItRefuses walks every
// authentication rule from a document that passes them all, one edit at a
// time, and holds the whole sentence each produces, so a rule that fires on
// the wrong route, counts the wrong things or fires for a shape it should pass
// reads differently.
func TestAuthenticationProblems_EachRule_NamesWhatItRefuses(t *testing.T) {
	for _, testCase := range []struct {
		name string
		edit func(*apilive.Document)
		want []string
	}{
		{name: "a record at the floor with every site readable", edit: func(*apilive.Document) {}},
		{
			name: "one route short of the floor",
			edit: func(d *apilive.Document) { d.Routes[0].Authentication = nil },
			want: []string{fmt.Sprintf("it holds %d routes whose code refuses an anonymous request and a GitLab has at "+
				"least %d: the authentication walk did not finish, or an introspection that does not walk it wrote the record",
				minAuthenticatingRoutes-1, minAuthenticatingRoutes)},
		},
		{
			name: "one anonymous GET short of the floor",
			edit: func(d *apilive.Document) { d.Routes = d.Routes[:len(d.Routes)-1] },
			want: []string{anonymousReadsProblem(minAnonymousReads - 1)},
		},
		{
			name: "an anonymous route mounted for another method does not count toward the floor",
			edit: func(d *apilive.Document) { d.Routes[len(d.Routes)-1].Method = "HEAD" },
			want: []string{anonymousReadsProblem(minAnonymousReads - 1)},
		},
		{
			name: "every route recorded as refusing an anonymous request",
			edit: func(d *apilive.Document) { d.Routes = d.Routes[:minAuthenticatingRoutes] },
			want: []string{anonymousReadsProblem(0)},
		},
		{
			name: "sites naming a place nothing reads, ending at no refusal, and carrying no place",
			edit: func(d *apilive.Document) {
				d.Routes[1].Authentication.At = "finally"
				d.Routes[2].Authentication.At = ""
				d.Routes[3].Authentication.Calls = []string{"authorize_read_issues!"}
				d.Routes[4].Authentication.Calls = nil
				d.Routes[5].Authentication.File = ""
				d.Routes[6].Authentication.Line = 0
			},
			want: []string{
				"2 authentications name a place nothing here reads (GET /api/:version/fixture/1 finally, " +
					`GET /api/:version/fixture/2 ""): introspect.rb records a filter this build does not know`,
				"2 authentications end at no helper that refuses an anonymous request (GET /api/:version/fixture/3 " +
					`authorize_read_issues!, GET /api/:version/fixture/4 ""): the route would read as refusing one on the ` +
					"strength of a call that does not",
				"2 authentications carry no file and line (GET /api/:version/fixture/5, GET /api/:version/fixture/6): " +
					"nobody could read the code that refuses the request",
			},
		},
		{
			name: "authenticate_non_get! recorded on a GET and a HEAD",
			edit: func(d *apilive.Document) {
				d.Routes[7].Authentication.Calls = []string{apilive.HelperAuthenticateNonGet}
				d.Routes[8].Method = "HEAD"
				d.Routes[8].Authentication.Calls = []string{apilive.HelperAuthenticateNonGet}
			},
			want: []string{"2 routes mounted for GET or HEAD are recorded as authenticated by authenticate_non_get! " +
				"(GET /api/:version/fixture/7 lib/api/fixture.rb:17, HEAD /api/:version/fixture/8 lib/api/fixture.rb:18): " +
				"that helper lets those methods through, so the route serves an anonymous request"},
		},
		{
			name: "authenticate_non_get! on a POST, and every other place in Grape's order, pass",
			edit: func(d *apilive.Document) {
				d.Routes[9].Method = "POST"
				d.Routes[9].Authentication.Calls = []string{apilive.HelperAuthenticateNonGet}
				d.Routes[10].Authentication.At = apilive.AuthenticatedBeforeValidation
				d.Routes[11].Authentication.At = apilive.AuthenticatedAfterValidation
				d.Routes[12].Authentication.At = apilive.AuthenticatedEndpoint
				d.Routes[12].Authentication.Calls = []string{"authenticated_as_admin!", apilive.HelperAuthenticate}
				d.Routes[13].Authentication.Line = 1
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			doc := authenticationDocument(minAuthenticatingRoutes)
			testCase.edit(&doc)

			assertProblems(t, authenticationProblems(doc), testCase.want)
		})
	}
}

// TestRunGenerate_ARouteThatAuthenticates_ComesOutMarked verifies the
// generator half of schema version 7: an introspection whose route carries an
// authentication writes a record in which that route carries it, every field
// of it, beside the count, and a route the introspection did not mark comes
// out unmarked rather than as anything a reader would take for refusing an
// anonymous request.
//
// The site is 19.6.1's issue links, whose class opens with
// `before { authenticate! }`, given the chain an administrator route's block
// makes so the field that carries more than one call travels too.
func TestRunGenerate_ARouteThatAuthenticates_ComesOutMarked(t *testing.T) {
	dump := asJSON(t, wholeEnough())
	site := asJSON(t, map[string]any{
		"at": "endpoint", "calls": []string{"authenticated_as_admin!", "authenticate!"},
		"file": "lib/api/issue_links.rb", "line": 7, "text": "authenticated_as_admin!",
	})
	jsonRoute(dump, 0)["authentication"] = site
	dumpPath := filepath.Join(t.TempDir(), "introspect.json")
	writeJSONFile(t, dumpPath, dump)
	dir := t.TempDir()

	if err := runGenerate(dir, dumpFrom{path: dumpPath}, "gitlab/gitlab-ee:19.6.1-ee.0", false); err != nil {
		t.Fatalf("runGenerate: %v", err)
	}

	record := readJSONFile(t, apilive.Path(dir))
	t.Run("the route keeps its authentication, every field of it", func(t *testing.T) {
		if got := jsonRoute(record, 0)["authentication"]; !reflect.DeepEqual(got, site) {
			t.Errorf("authentication = %v, want %v", got, site)
		}
	})
	t.Run("a route the introspection did not mark comes out unmarked", func(t *testing.T) {
		if got, has := jsonRoute(record, minAuthenticatingRoutes+1)["authentication"]; has {
			t.Errorf("authentication = %v, want none", got)
		}
	})
	t.Run("the source block counts the routes refusing an anonymous request", func(t *testing.T) {
		source, _ := record["source"].(map[string]any)
		if got := source["authenticating_routes"]; got != float64(minAuthenticatingRoutes+1) {
			t.Errorf("authenticating_routes = %v, want %d", got, minAuthenticatingRoutes+1)
		}
	})
}

// TestRunGenerate_AnAuthenticationNothingReads_IsRefused verifies the
// generator refuses to write what the gate would refuse, and writes nothing:
// a site naming a filter the build does not know is fixed by teaching the
// script, and written down it would hand a reader a route on the strength of
// something nothing here reads.
func TestRunGenerate_AnAuthenticationNothingReads_IsRefused(t *testing.T) {
	dump := asJSON(t, wholeEnough())
	jsonRoute(dump, 2)["authentication"].(map[string]any)["at"] = "finally"
	dumpPath := filepath.Join(t.TempDir(), "introspect.json")
	writeJSONFile(t, dumpPath, dump)
	dir := t.TempDir()

	err := runGenerate(dir, dumpFrom{path: dumpPath}, "gitlab/gitlab-ee:19.6.1-ee.0", false)

	want := "refusing to write a record whose authentication cannot be read:\n  1 authentications name a place nothing " +
		"here reads (GET /api/:version/fixture/2 finally): introspect.rb records a filter this build does not know"
	if err == nil || err.Error() != want {
		t.Errorf("runGenerate = %v, want %q", err, want)
	}
	if _, statErr := os.Stat(apilive.Path(dir)); statErr == nil {
		t.Error("a refused record was written anyway")
	}
}

// TestRunCheck_AVersion6RecordLabeled7_IsRefused verifies the inversion
// schema version 7 exists to stop: a record with no authentication half at
// all, as a version 6 introspection writes it, labeled 7. Read as version 7 it
// says that no route refuses an anonymous request, so every route GitLab's
// public bypass cannot serve would read as a public read again, and the gate
// refuses it by the floor.
func TestRunCheck_AVersion6RecordLabeled7_IsRefused(t *testing.T) {
	dir := t.TempDir()
	writeRecordAt(t, dir, wholeEnough(), today())
	record := readJSONFile(t, apilive.Path(dir))
	delete(record["source"].(map[string]any), "authenticating_routes")
	for _, route := range record["routes"].([]any) {
		delete(route.(map[string]any), "authentication")
	}
	writeJSONFile(t, apilive.Path(dir), record)

	err := runCheck(dir, time.Now())

	want := "the live API record cannot be rested on:\n" + fmt.Sprintf("  it holds 0 routes whose code refuses an "+
		"anonymous request and a GitLab has at least %d: the authentication walk did not finish, or an introspection "+
		"that does not walk it wrote the record", minAuthenticatingRoutes)
	if err == nil || err.Error() != want {
		t.Errorf("runCheck = %v, want %q", err, want)
	}
}

// TestIntrospectScript_SpellsEveryAuthenticationTheGateReads holds the names
// introspect.rb writes an authentication with to the ones the gate and every
// reader take, since the two are separate files a maintainer edits one at a
// time: a place or a helper renamed on one side only would have every site
// refused at the next boot, twenty minutes later, or, for a helper, read as
// one that does not refuse.
func TestIntrospectScript_SpellsEveryAuthenticationTheGateReads(t *testing.T) {
	t.Parallel()
	for _, spelled := range []string{
		`befores: "` + apilive.AuthenticatedBefore + `"`,
		`before_validations: "` + apilive.AuthenticatedBeforeValidation + `"`,
		`after_validations: "` + apilive.AuthenticatedAfterValidation + `"`,
		`ROUTE_BLOCK = "` + apilive.AuthenticatedEndpoint + `"`,
		"AUTHENTICATE = :" + apilive.HelperAuthenticate + "\n",
		"AUTHENTICATE_NON_GET = :" + apilive.HelperAuthenticateNonGet + "\n",
		`entry["authentication"] = authentication if authentication`,
	} {
		t.Run(spelled, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(introspectScript, spelled) {
				t.Errorf("introspect.rb does not spell %q, which the gate reads", spelled)
			}
		})
	}
}

// authenticationWalkStubs stand in for what introspect.rb's walk reads from
// the rest of the script and from a booted GitLab: every method with a source
// file counts as GitLab's own, and the text of a line is not read.
const authenticationWalkStubs = `ISEQ_FORMAT = "YARVInstructionSequence/SimpleDataFormat"
VM_CALL_FCALL = 1 << 2
def squeeze(text)
  text.to_s.strip
end
def repo_relative(path)
  File.basename(path.to_s)
end
def line_text(_path, _line)
  ""
end
def iseq_array?(value)
  value.is_a?(Array) && value.first == ISEQ_FORMAT
end
def gitlab_method?(method)
  !method.source_location.nil?
end
`

// authenticationWalkFixture defines the helpers the walk is run against, one
// per form of Ruby the walk has to read, and prints, for each case, the calls
// of the site the walk finds in a block calling its helper, or nil.
const authenticationWalkFixture = `module BaseHelpers
  def by_super
    authenticate!
  end
end
module Helpers
  include BaseHelpers
  def direct
    authenticate!
  end
  def by_super
    super
  end
  def by_chain
    direct
  end
  def twice
    direct
    authenticate!
  end
  def behind_branch(flag = rand > 2)
    authenticate! if flag
  end
  def after_return(flag = rand > 2)
    return if flag
    authenticate!
  end
  def after_rescue
    begin
      Integer("x")
    rescue ArgumentError
      nil
    end
    authenticate!
  end
  def non_get
    authenticate_non_get!
  end
end
class Host
  include Helpers
end
[
  ["direct", "GET", proc { direct }],
  ["by_super", "GET", proc { by_super }],
  ["by_chain", "GET", proc { by_chain }],
  ["twice below", "GET", proc { twice }],
  ["twice in the block", "GET", proc { direct; authenticate! }],
  ["behind_branch", "GET", proc { behind_branch }],
  ["after_return", "GET", proc { after_return }],
  ["after_rescue", "GET", proc { after_rescue }],
  ["non_get on GET", "GET", proc { non_get }],
  ["non_get on POST", "POST", proc { non_get }],
].each do |name, method, block|
  site = AuthenticationWalk.new(Host, method).site(block, "endpoint")
  puts "#{name}=#{site ? site["calls"].join(">") : "nil"}"
end
`

// authenticationWalkSource is introspect.rb's AuthenticationWalk with the
// constants it reads, from AUTHENTICATE to the end of the class, which runs
// on its own beside [authenticationWalkStubs].
func authenticationWalkSource(t *testing.T) string {
	t.Helper()
	start := strings.Index(introspectScript, "\nAUTHENTICATE = :authenticate!")
	class := strings.Index(introspectScript, "\nclass AuthenticationWalk")
	if start < 0 || class < start {
		t.Fatal("introspect.rb holds no AUTHENTICATE constant before class AuthenticationWalk")
	}
	end := strings.Index(introspectScript[class:], "\nend\n")
	if end < 0 {
		t.Fatal("introspect.rb's class AuthenticationWalk is never closed")
	}
	return introspectScript[start : class+end+len("\nend\n")]
}

// TestAuthenticationWalk_RubyForms_AreReadAsTheyRun runs introspect.rb's
// AuthenticationWalk itself, with Ruby, over helpers written in each form it
// has to read: authenticate! called directly, through another helper, and
// through super, which Ruby compiles with no method name in its calldata, all
// authenticate every request; code that authenticates twice, a helper's or the
// block's own, is recorded by the first of its calls; behind a branch, after an
// early return and after a rescue clause it does not; and authenticate_non_get!
// does only on a route mounted for a method other than GET or HEAD. The count
// floors and the table checks read the walk's output over all of GitLab; this
// reads how it takes each form apart. Without Ruby on the path the test is
// skipped.
func TestAuthenticationWalk_RubyForms_AreReadAsTheyRun(t *testing.T) {
	t.Parallel()
	got := runRuby(t, authenticationWalkStubs+authenticationWalkSource(t)+"\n"+authenticationWalkFixture)
	want := []string{
		"direct=direct>authenticate!",
		"by_super=by_super>super>authenticate!",
		"by_chain=by_chain>direct>authenticate!",
		"twice below=twice>direct>authenticate!",
		"twice in the block=direct>authenticate!",
		"behind_branch=nil",
		"after_return=nil",
		"after_rescue=nil",
		"non_get on GET=nil",
		"non_get on POST=non_get>authenticate_non_get!",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the walk read the fixture as\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// authenticationOfFixture stands in for the endpoints Grape mounts, each with
// the filters it runs before its block and the block, and prints for each
// route where authentication_of finds that every request is authenticated and
// through which call. A filter list left out is nil, as Grape answers for a
// namespace that stacked none.
const authenticationOfFixture = `module Grape
  Endpoint = Struct.new(:befores, :before_validations, :after_validations, :source, keyword_init: true) do
    def build_helpers
      Module.new do
        def signed_in
          authenticate!
        end
        def noted
          rand
        end
      end
    end
  end
end
Route = Struct.new(:app, :request_method)
walked = proc { authenticate! }
helped = proc { signed_in }
idle = proc { noted }
{
  "a filter before" => { befores: [walked], source: helped },
  "the second filter of a list" => { befores: [idle, helped], source: walked },
  "a filter of the second list" => { befores: [idle], before_validations: [helped], after_validations: [walked] },
  "a filter of the last list" => { befores: [], after_validations: [walked], source: helped },
  "the block alone" => { befores: [idle], source: helped },
  "no filter and no block" => {},
  "nothing that authenticates" => { befores: [idle], after_validations: [idle], source: idle },
}.each do |name, parts|
  site = authentication_of(Route.new(Grape::Endpoint.new(**parts), "GET"))
  puts "#{name}=#{site ? "#{site["at"]}:#{site["calls"].join(">")}" : "nil"}"
end
puts "a mounted application=#{authentication_of(Route.new(Object.new, "GET")).inspect}"
`

// authenticationOfSource is introspect.rb's authentication_of, which runs
// beside [authenticationWalkSource].
func authenticationOfSource(t *testing.T) string {
	t.Helper()
	_, rest, found := strings.Cut(introspectScript, "\ndef authentication_of(")
	body, _, closed := strings.Cut(rest, "\nend\n")
	if !found || !closed {
		t.Fatal("introspect.rb holds no whole authentication_of")
	}
	return "\ndef authentication_of(" + body + "\nend\n"
}

// TestAuthenticationOf_FiltersAndBlock_TheFirstThatAuthenticatesIsTheSite runs
// introspect.rb's authentication_of itself, with Ruby, over stand-in endpoints:
// the site is the first of the filters, in the order Grape runs them, that
// authenticates every request, whatever a later one or the block does; the
// block is the site only when no filter is; and an endpoint with neither, one
// whose code authenticates nobody and a route that mounts another application
// have none. Without Ruby on the path the test is skipped.
func TestAuthenticationOf_FiltersAndBlock_TheFirstThatAuthenticatesIsTheSite(t *testing.T) {
	t.Parallel()
	got := runRuby(t, authenticationWalkStubs+authenticationWalkSource(t)+authenticationOfSource(t)+authenticationOfFixture)
	want := []string{
		"a filter before=before:authenticate!",
		"the second filter of a list=before:signed_in>authenticate!",
		"a filter of the second list=before_validation:signed_in>authenticate!",
		"a filter of the last list=after_validation:authenticate!",
		"the block alone=endpoint:signed_in>authenticate!",
		"no filter and no block=nil",
		"nothing that authenticates=nil",
		"a mounted application=nil",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("authentication_of read the fixture as\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// runRuby runs script with Ruby and returns the lines it prints, or skips the
// test where Ruby is not on the path. Ruby on Windows ends each line with
// CRLF, which is read as the end of one.
func runRuby(t *testing.T, script string) []string {
	t.Helper()
	ruby, err := exec.LookPath("ruby")
	if err != nil {
		t.Skip("ruby is not installed")
	}
	path := filepath.Join(t.TempDir(), "fixture.rb")
	if err = os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), ruby, "-W0", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ruby %s: %v\n%s", path, err, out)
	}
	return strings.Split(strings.ReplaceAll(strings.TrimSpace(string(out)), "\r\n", "\n"), "\n")
}

// TestAuthenticationFixtures_ClearTheFloor holds the fixture every other case
// starts from to the floor it has to clear without tripping the floor on the
// GET routes left anonymous.
func TestAuthenticationFixtures_ClearTheFloor(t *testing.T) {
	t.Parallel()
	doc := documentOf(wholeEnough())
	if got := doc.AuthenticatingRoutes(); got != minAuthenticatingRoutes+1 {
		t.Errorf("wholeEnough marks %d routes, want one above the floor of %d", got, minAuthenticatingRoutes)
	}
	if got := anonymousReads(doc.Routes); got < minAnonymousReads {
		t.Errorf("wholeEnough leaves %d GET routes anonymous, under the floor of %d", got, minAnonymousReads)
	}
}
