// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package gitlab

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/netfixture"
)

// The answers of GitLab 19.7.0, read from an instance of each build.
const (
	communityVersionAnswer  = `{"version":"19.7.0","revision":"abc","enterprise":false}`
	enterpriseVersionAnswer = `{"version":"19.7.0-ee","revision":"abc","enterprise":true}`
	// communityLicenseAnswer is what Community Edition answers GET /license to
	// everybody: no route is mounted there.
	communityLicenseAnswer = `{"error":"404 Not Found"}`
	// forbiddenLicenseAnswer is what Enterprise Edition answers a caller that
	// is not an administrator.
	forbiddenLicenseAnswer = `{"message":"403 Forbidden"}`
)

// buildInstance stands in for an instance that says which build it is by its
// version, its license route, or neither, and records what it was asked.
type buildInstance struct {
	url string

	// namespaces is what GET /namespaces answers, and empty for the 404 of
	// every other path. Set it before anything is asked.
	namespaces string

	mu    sync.Mutex
	asked []string
	// tokens is the token each request carried, in the order of asked.
	tokens []string
}

// buildAnswer is one endpoint's answer. A zero status hangs up on the caller.
type buildAnswer struct {
	status int
	body   string
}

// newBuildInstance starts the stand-in. Every other path answers 404 the way
// GitLab's API answers a missing object.
func newBuildInstance(t *testing.T, version, license buildAnswer) *buildInstance {
	t.Helper()
	instance := &buildInstance{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v4")
		instance.mu.Lock()
		instance.asked = append(instance.asked, path)
		instance.tokens = append(instance.tokens, r.Header.Get("PRIVATE-TOKEN"))
		instance.mu.Unlock()
		answer := buildAnswer{status: http.StatusNotFound, body: `{"message":"404 Not found"}`}
		switch path {
		case "/version":
			answer = version
		case "/license":
			answer = license
		case "/namespaces":
			if instance.namespaces != "" {
				answer = buildAnswer{http.StatusOK, instance.namespaces}
			}
		}
		if answer.status == 0 {
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer.status)
		_, _ = w.Write([]byte(answer.body))
	}))
	t.Cleanup(server.Close)
	instance.url = server.URL
	return instance
}

// times is how often path was asked.
func (i *buildInstance) times(path string) int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(i.asked), func(asked string) bool { return asked != path }))
}

// tokensOf is the token each request of path carried.
func (i *buildInstance) tokensOf(path string) []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	var tokens []string
	for at, asked := range i.asked {
		if asked == path {
			tokens = append(tokens, i.tokens[at])
		}
	}
	return tokens
}

// client returns a client of the instance.
func (i *buildInstance) client(t *testing.T) *Client {
	t.Helper()
	client, err := NewClient(newTestConfig(i.url, testValidToken))
	if err != nil {
		t.Fatalf(fmtNewClientErr, err)
	}
	return client
}

// TestResolveBuild_ReadsTheVersionThenTheLicenseRoute holds the build to what
// GitLab answers: the version says it, by its field or its suffix, and where it
// does not, how GET /license is answered. Only GitLab's own words count: a 404
// is Community Edition when the API says that no route is mounted, and a page
// of a proxy or a server error says nothing about the build.
func TestResolveBuild_ReadsTheVersionThenTheLicenseRoute(t *testing.T) {
	noVersion := buildAnswer{status: http.StatusForbidden, body: `{"error":"insufficient_granular_scope"}`}
	cases := []struct {
		name         string
		version      buildAnswer
		license      buildAnswer
		want         edition.Build
		licenseAsked bool
	}{
		{name: "the version says Community Edition", version: buildAnswer{http.StatusOK, communityVersionAnswer}, want: edition.BuildCommunity},
		{name: "the version says Enterprise Edition", version: buildAnswer{http.StatusOK, enterpriseVersionAnswer}, want: edition.BuildEnterprise},
		{name: "a version without the field ending in -ee", version: buildAnswer{http.StatusOK, `{"version":"15.0.0-ee"}`}, want: edition.BuildEnterprise},
		{name: "a version saying nothing, the license route not mounted", version: buildAnswer{http.StatusOK, `{"version":"15.0.0"}`}, license: buildAnswer{http.StatusNotFound, communityLicenseAnswer}, want: edition.BuildCommunity, licenseAsked: true},
		{name: "a refused version, the license route not mounted", version: noVersion, license: buildAnswer{http.StatusNotFound, communityLicenseAnswer}, want: edition.BuildCommunity, licenseAsked: true},
		{name: "a refused version, no license", version: noVersion, license: buildAnswer{http.StatusOK, " null\n"}, want: edition.BuildEnterprise, licenseAsked: true},
		{name: "a refused version, a license", version: noVersion, license: buildAnswer{http.StatusOK, `{"id":1,"plan":"ultimate"}`}, want: edition.BuildEnterprise, licenseAsked: true},
		{name: "a refused version, the license forbidden", version: noVersion, license: buildAnswer{http.StatusForbidden, forbiddenLicenseAnswer}, want: edition.BuildEnterprise, licenseAsked: true},
		{name: "a refused version, the token refused", version: noVersion, license: buildAnswer{http.StatusUnauthorized, `{"error":"invalid_token"}`}, want: edition.BuildEnterprise, licenseAsked: true},
		{name: "a 200 of another shape", version: noVersion, license: buildAnswer{http.StatusOK, `{"status":"ok"}`}, licenseAsked: true},
		{name: "a 403 of another shape", version: noVersion, license: buildAnswer{http.StatusForbidden, `{}`}, licenseAsked: true},
		{name: "a missing object's 404", version: noVersion, license: buildAnswer{http.StatusNotFound, `{"message":"404 Not found"}`}, licenseAsked: true},
		{name: "a proxy's 404 page", version: noVersion, license: buildAnswer{http.StatusNotFound, `<html>404 Not Found</html>`}, licenseAsked: true},
		{name: "a server error", version: noVersion, license: buildAnswer{http.StatusBadGateway, `{"error":"404 Not Found"}`}, licenseAsked: true},
		{name: "nobody answers the license", version: noVersion, licenseAsked: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			instance := newBuildInstance(t, tc.version, tc.license)
			client := instance.client(t)
			if got := client.Build(); got != edition.BuildUnknown {
				t.Fatalf("Build() = %s before anything was asked, want unknown", got)
			}
			if got := client.ResolveBuild(t.Context()); got != tc.want {
				t.Errorf("ResolveBuild() = %s, want %s", got, tc.want)
			}
			if got := client.Build(); got != tc.want {
				t.Errorf("Build() = %s after it, want %s", got, tc.want)
			}
			if asked := instance.times("/license") > 0; asked != tc.licenseAsked {
				t.Errorf("the license was asked = %t, want %t", asked, tc.licenseAsked)
			}
		})
	}
}

// TestResolveBuild_AnUnansweredVersion_StillAsksTheLicense verifies that a
// version read GitLab did not answer costs the build nothing: the license route
// is asked after it, and a build once known is not asked again.
func TestResolveBuild_AnUnansweredVersion_StillAsksTheLicense(t *testing.T) {
	instance := newBuildInstance(t, buildAnswer{}, buildAnswer{http.StatusNotFound, communityLicenseAnswer})
	client := instance.client(t)
	for range 2 {
		if got := client.ResolveBuild(t.Context()); got != edition.BuildCommunity {
			t.Errorf("ResolveBuild() = %s, want ce", got)
		}
	}
	// One request, and it is the client's own: an instance that answers no
	// anonymous request would say nothing of its build to one without a token.
	if got := instance.tokensOf("/license"); !slices.Equal(got, []string{testValidToken}) {
		t.Errorf("the license was asked with the tokens %q, want once with the client's", got)
	}
}

// TestResolveBuild_AVersionThatNamedNoBuild_IsNotAskedAgain verifies that a
// version already answered without saying the build leaves the license route
// alone to be asked.
func TestResolveBuild_AVersionThatNamedNoBuild_IsNotAskedAgain(t *testing.T) {
	instance := newBuildInstance(t, buildAnswer{http.StatusOK, `{"version":"15.0.0"}`}, buildAnswer{http.StatusNotFound, communityLicenseAnswer})
	client := instance.client(t)
	if _, err := client.Initialize(t.Context()); err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	if got := client.ResolveBuild(t.Context()); got != edition.BuildCommunity {
		t.Errorf("ResolveBuild() = %s, want ce", got)
	}
	if got := instance.times("/version"); got != 1 {
		t.Errorf("the version was asked %d times, want once", got)
	}
}

// TestResolveBuild_ARefusedVersion_IsNotAskedAgain verifies that a token
// GitLab refused the version, which asking again does not change, is told the
// build by the license route without a second version read.
func TestResolveBuild_ARefusedVersion_IsNotAskedAgain(t *testing.T) {
	refused := buildAnswer{http.StatusForbidden, `{"error":"insufficient_granular_scope"}`}
	instance := newBuildInstance(t, refused, buildAnswer{http.StatusForbidden, forbiddenLicenseAnswer})
	client := instance.client(t)
	if _, answered := client.ReadVersion(t.Context()); !answered {
		t.Fatal("the refusal of the version is not read as an answer")
	}
	if _, known := client.VersionRefusal(); !known {
		t.Fatal("the refusal of the version is not kept")
	}
	if got := client.ResolveBuild(t.Context()); got != edition.BuildEnterprise {
		t.Errorf("ResolveBuild() = %s, want ee", got)
	}
	if got := instance.times("/version"); got != 1 {
		t.Errorf("the version was asked %d times, want once", got)
	}
}

// TestBuild_AnAddressThatDoesNotParse_IsNotGitLabDotCom verifies that a client
// whose address cannot be read as one is taken for an instance that has not
// said its build, rather than for GitLab.com or a crash.
func TestBuild_AnAddressThatDoesNotParse_IsNotGitLabDotCom(t *testing.T) {
	if got := (&Client{baseURL: "https://staging.gitlab.com:port"}).Build(); got != edition.BuildUnknown {
		t.Errorf("Build() = %s, want unknown", got)
	}
}

// TestTierResolution_Unread_NamesWhatIsAskedAgain verifies the names a line
// about an answer to ask again gives: the steps left unread, and the build.
func TestTierResolution_Unread_NamesWhatIsAskedAgain(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  TierResolution
		want []string
	}{
		{name: "read whole", got: TierResolution{Answered: true, Build: edition.BuildCommunity}},
		{name: "a step", got: TierResolution{Provisional: true, Unresolved: []string{tierStepLicense}, Build: edition.BuildEnterprise}, want: []string{"license"}},
		{name: "a step and the build", got: TierResolution{Provisional: true, Unresolved: []string{tierStepLicense}}, want: []string{"license", "build"}},
		{name: "nothing asked", got: TierResolution{Provisional: true, Unresolved: []string{UnresolvedTier}}, want: []string{"tier", "build"}},
		{name: "the build under a pin", got: TierResolution{Answered: true}, want: []string{"build"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.got.Unread(); !slices.Equal(got, tc.want) {
				t.Errorf("Unread() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestLicenseRouteBuild_ARequestThatCannotBeMadeOrRead_TellsNothing covers the
// three ways the license read ends before GitLab said anything: an address no
// request can be built for, one nothing answers, and an answer cut short.
func TestLicenseRouteBuild_ARequestThatCannotBeMadeOrRead_TellsNothing(t *testing.T) {
	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("null"))
	}))
	t.Cleanup(short.Close)
	for _, tc := range []struct{ name, url string }{
		{name: "an address no request can be built for", url: "http://[::1"},
		{name: "an address nothing answers", url: netfixture.DeadEndpoint(t)},
		{name: "an answer cut short", url: short.URL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newBuildInstance(t, buildAnswer{}, buildAnswer{}).client(t)
			client.baseURL = tc.url
			if got, err := client.licenseRouteBuild(t.Context()); err == nil || got != edition.BuildUnknown {
				t.Errorf("licenseRouteBuild() = %s, %v, want unknown and an error", got, err)
			}
		})
	}
}

// TestBuild_GitLabDotCom_IsToldByItsHostUnasked verifies that GitLab.com is
// asked nothing for its build, that a host below it counts as GitLab itself
// counts one, and that a host that only spells it, or a Dedicated instance, is
// told nothing by its name.
func TestBuild_GitLabDotCom_IsToldByItsHostUnasked(t *testing.T) {
	for host, want := range map[string]edition.Build{
		GitLabDotComHost:                edition.BuildGitLabDotCom,
		"staging.gitlab.com":            edition.BuildGitLabDotCom,
		"Staging.GitLab.com":            edition.BuildGitLabDotCom,
		"notgitlab.com":                 edition.BuildUnknown,
		"gitlab.com.example.org":        edition.BuildUnknown,
		"tenant.gitlab-dedicated.com":   edition.BuildUnknown,
		"gitlab.example.com/gitlab.com": edition.BuildUnknown,
	} {
		t.Run(host, func(t *testing.T) {
			client, err := NewClient(newTestConfig("https://"+host, testValidToken))
			if err != nil {
				t.Fatalf(fmtNewClientErr, err)
			}
			if got := client.Build(); got != want {
				t.Errorf("Build() = %s, want %s", got, want)
			}
		})
	}
}

// TestResolveTier_CarriesTheBuild verifies the build a detection concludes with:
// read from the license step's own answer rather than asked twice, Enterprise
// Edition under a paid tier, and Community Edition ending a detection a step
// left open, since that build takes no license.
func TestResolveTier_CarriesTheBuild(t *testing.T) {
	noVersion := buildAnswer{status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`}
	cases := []struct {
		name    string
		version buildAnswer
		license buildAnswer
		want    TierResolution
	}{
		{
			name: "a license", version: noVersion, license: buildAnswer{http.StatusOK, `{"id":1,"plan":"premium"}`},
			want: TierResolution{Tier: edition.Premium, Answered: true, Build: edition.BuildEnterprise},
		},
		{
			name: "no license", version: noVersion, license: buildAnswer{http.StatusOK, "null"},
			want: TierResolution{Build: edition.BuildEnterprise},
		},
		{
			name: "the license refused", version: noVersion, license: buildAnswer{http.StatusForbidden, forbiddenLicenseAnswer},
			want: TierResolution{Build: edition.BuildEnterprise},
		},
		{
			name: "no license route", version: noVersion, license: buildAnswer{http.StatusNotFound, communityLicenseAnswer},
			want: TierResolution{Build: edition.BuildCommunity},
		},
		{
			name: "no license route and an unanswered version", version: buildAnswer{status: http.StatusBadGateway}, license: buildAnswer{http.StatusNotFound, communityLicenseAnswer},
			want: TierResolution{Build: edition.BuildCommunity},
		},
		{
			name: "nothing said", version: noVersion, license: buildAnswer{http.StatusNotFound, `<html>`},
			want: TierResolution{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			instance := newBuildInstance(t, tc.version, tc.license)
			got := instance.client(t).ResolveTier(t.Context(), t.Context())
			if got.Tier != tc.want.Tier || got.Build != tc.want.Build || got.Provisional || len(got.Unresolved) != 0 {
				t.Errorf("ResolveTier() = %+v, want %+v", got, tc.want)
			}
			if asked := instance.times("/license"); asked != 1 {
				t.Errorf("the license was asked %d times, want once", asked)
			}
		})
	}
}

// TestResolveTier_APaidTierNobodyNamedTheBuildOf_IsEnterpriseEdition verifies
// that a tier read from a namespace's plan answers for the build where neither
// the version nor the license route did: no Community Edition has it.
func TestResolveTier_APaidTierNobodyNamedTheBuildOf_IsEnterpriseEdition(t *testing.T) {
	instance := newBuildInstance(t, buildAnswer{http.StatusForbidden, `{"message":"403 Forbidden"}`}, buildAnswer{http.StatusNotFound, `<html>`})
	instance.namespaces = `[{"id":1,"full_path":"paid","plan":"premium"}]`
	got := instance.client(t).ResolveTier(t.Context(), t.Context())
	if got.Tier != edition.Premium || got.Build != edition.BuildEnterprise {
		t.Errorf("ResolveTier() = %+v, want premium on ee", got)
	}
}

// TestDetectPinnedTier_TheBuildDecidesWhatAPinHolds verifies what a tier the
// operator named is served as on each build, and the one line said about it: a
// paid pin is Free on Community Edition, with a warning naming the pin, as given
// elsewhere, and with a warning while nobody read the build; free written "ce"
// is told on Enterprise Edition that it names no build. The license is asked
// about only for the build.
func TestDetectPinnedTier_TheBuildDecidesWhatAPinHolds(t *testing.T) {
	community := buildAnswer{http.StatusOK, communityVersionAnswer}
	enterprise := buildAnswer{http.StatusOK, enterpriseVersionAnswer}
	unread := buildAnswer{http.StatusForbidden, `{"message":"403 Forbidden"}`}
	cases := []struct {
		name      string
		version   buildAnswer
		pinned    edition.Tier
		spelledCE bool
		want      edition.Tier
		build     edition.Build
		level     string
		says      string
	}{
		{name: "ultimate on Community Edition", version: community, pinned: edition.Ultimate, want: edition.Free, build: edition.BuildCommunity, level: "WARN", says: `"pinned":"ultimate"`},
		{name: "premium on Enterprise Edition", version: enterprise, pinned: edition.Premium, want: edition.Premium, build: edition.BuildEnterprise},
		{name: "ultimate on a build nobody read", version: unread, pinned: edition.Ultimate, want: edition.Ultimate, level: "WARN", says: "the pinned tier is served as given until the instance says"},
		{name: "free on Community Edition", version: community, pinned: edition.Free, want: edition.Free, build: edition.BuildCommunity},
		{name: "free on Enterprise Edition", version: enterprise, pinned: edition.Free, want: edition.Free, build: edition.BuildEnterprise},
		{name: "ce on Community Edition", version: community, pinned: edition.Free, spelledCE: true, want: edition.Free, build: edition.BuildCommunity},
		{name: "ce on Enterprise Edition", version: enterprise, pinned: edition.Free, spelledCE: true, want: edition.Free, build: edition.BuildEnterprise, level: "INFO", says: "the older spelling of free"},
		{name: "free on a build nobody read", version: unread, pinned: edition.Free, want: edition.Free, level: "WARN", says: unreadBuildLine},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := newBuildInstance(t, tc.version, buildAnswer{http.StatusBadGateway, ""}).client(t)
			logged := captureClientLog(t)
			got := client.DetectPinnedTier(t.Context(), tc.pinned, tc.spelledCE)
			if got.Tier != tc.want || got.Build != tc.build || !got.Answered || got.Provisional {
				t.Errorf("DetectPinnedTier() = %+v, want %s on %s, answered", got, tc.want, tc.build)
			}
			if client.Tier() != tc.want {
				t.Errorf("the client's tier = %s, want %s", client.Tier(), tc.want)
			}
			assertTierLine(t, logged.String(), tc.level, tc.says)
		})
	}
}

// assertTierLine holds a log to one line of level saying says, and to none of
// INFO or above when level is empty.
func assertTierLine(t *testing.T, logged, level, says string) {
	t.Helper()
	var lines []string
	for line := range strings.Lines(logged) {
		if !strings.Contains(line, `"level":"DEBUG"`) {
			lines = append(lines, line)
		}
	}
	if level == "" {
		if len(lines) != 0 {
			t.Errorf("logged %q, want nothing", lines)
		}
		return
	}
	if len(lines) != 1 || !strings.Contains(lines[0], `"level":"`+level+`"`) || !strings.Contains(lines[0], says) {
		t.Errorf("logged %q, want one %s line saying %q", lines, level, says)
	}
}

// TestTierResolution_Over_IsWhatASessionIsServedAfterAReread verifies what a
// re-read makes of what a session is served, and whether it leaves anything to
// ask again.
func TestTierResolution_Over_IsWhatASessionIsServedAfterAReread(t *testing.T) {
	free := edition.Served{Tier: edition.Free}
	cases := []struct {
		name  string
		got   TierResolution
		from  edition.Served
		want  edition.Served
		again bool
	}{
		{name: "a build read at Free", got: TierResolution{Build: edition.BuildEnterprise}, from: free, want: edition.Served{Build: edition.BuildEnterprise}},
		{name: "nothing read", got: TierResolution{Provisional: true}, from: free, want: free, again: true},
		{name: "a higher tier still provisional", got: TierResolution{Tier: edition.Premium, Provisional: true, Build: edition.BuildEnterprise}, from: free, want: edition.Served{Tier: edition.Premium, Build: edition.BuildEnterprise}, again: true},
		{name: "a lower tier still provisional", got: TierResolution{Provisional: true, Build: edition.BuildEnterprise}, from: edition.Served{Tier: edition.Premium, Build: edition.BuildEnterprise}, want: edition.Served{Tier: edition.Premium, Build: edition.BuildEnterprise}, again: true},
		{name: "a lower tier read whole", got: TierResolution{Build: edition.BuildEnterprise}, from: edition.Served{Tier: edition.Ultimate, Build: edition.BuildEnterprise}, want: edition.Served{Build: edition.BuildEnterprise}},
		{name: "a pin on Community Edition", got: TierResolution{Tier: edition.Free, Answered: true, Build: edition.BuildCommunity}, from: edition.Served{Tier: edition.Ultimate, Pinned: true}, want: edition.Served{Pinned: true, Build: edition.BuildCommunity}},
		{name: "Community Edition read under a tier no re-read lowers", got: TierResolution{Provisional: true, Build: edition.BuildCommunity}, from: edition.Served{Tier: edition.Premium}, want: edition.Served{Build: edition.BuildCommunity}, again: true},
		{name: "a build read before and not this time", got: TierResolution{Tier: edition.Free, Answered: true}, from: edition.Served{Pinned: true, Build: edition.BuildEnterprise}, want: edition.Served{Pinned: true, Build: edition.BuildEnterprise}, again: true},
		{name: "a build that stays unread", got: TierResolution{Tier: edition.Free, Answered: true}, from: edition.Served{Pinned: true}, want: edition.Served{Pinned: true}, again: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.got.Over(tc.from); got != tc.want {
				t.Errorf("Over(%+v) = %+v, want %+v", tc.from, got, tc.want)
			}
			if got := tc.got.AskAgain(); got != tc.again {
				t.Errorf("AskAgain() = %t, want %t", got, tc.again)
			}
		})
	}
}
