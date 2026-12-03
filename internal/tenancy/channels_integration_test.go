// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// channels_integration_test.go holds the carried-channel matrix,
// tenancy.Carriages(), to the go-sdk this module pins. It drives the SDK in
// process, in both protocol eras, over its in-memory transport and over its
// streamable HTTP handler on httptest answering with an event stream and with
// a JSON body, and fails when a row lists a channel the SDK does not carry in
// an era the row holds in, or the SDK carries a channel this file attempts
// that the matrix does not list for that method and era. The pull request that
// bumps go-sdk is therefore the one that fails when a channel moves, and the
// failure names the row to edit.
//
// It also holds the facts the rows rest on without being rows: which codes a
// refusal keeps on the wire, the only statuses the SDK gives an in-band error,
// how it answers an empty input-request map, what a typed nil result does, and
// how a subscription stream can be answered.
//
// It is the external test package so that go-sdk stays out of the register:
// internal/tenancy is a leaf the server links for free, and an import made by
// a test file reaches no binary.
package tenancy_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
)

// The protocol revisions the two eras are driven as, spelled as the SDK
// spells them.
const (
	legacyVersion = "2025-11-25"
	modernVersion = "2026-07-28"
)

// The MCP methods this file sends, or watches for, by name.
const (
	methodInitialize   = "initialize"
	methodInitialized  = "notifications/initialized"
	methodToolsList    = "tools/list"
	methodToolsCall    = "tools/call"
	methodSubscribe    = "resources/subscribe"
	methodListen       = "subscriptions/listen"
	methodCompletion   = "completion/complete"
	methodAcknowledged = "notifications/subscriptions/acknowledged"
	methodUpdated      = "notifications/resources/updated"
)

// The names the matrix server registers.
const (
	okTool       = "ok"
	narrowedTool = "narrowed"
	withheldTool = "withheld"
	unknownTool  = "unknown"
	busyTool     = "busy"
	promptName   = "p"
	resourceURI  = "test://r"
	refusedURI   = "test://refused"
	sentinelURI  = "test://sentinel"
)

const (
	// wireWait bounds every wait for something the SDK is expected to send. A
	// passing run never reaches it: it is reached only when the SDK stopped
	// sending what is waited for, which is the change this file exists to see.
	wireWait = 10 * time.Second

	// sessionTimeout is the idle timeout the expiry row is driven with: short,
	// because the test waits it out, and long enough that the SDK's timer
	// cannot fire between creating a session and serving the POST that
	// created it, which is plain computation with no I/O in between.
	sessionTimeout = 100 * time.Millisecond

	// refusalText is the message every attempted in-band refusal carries, so
	// that a message the SDK rewrote is told apart from the one it was sent.
	refusalText = "refused by the carried-channel probe"

	// endReasonKey and endReason are what a middleware stamps on the result
	// that ends a stream, the way cmd/server stamps a watch-end reason.
	endReasonKey = "tenancy.test/end"
	endReason    = "probe_ended"

	// withheldText and unknownText are the two answers a narrowed tools/call
	// gives: one naming the cause, the other calling the action unknown.
	withheldText = "the action exists, and the credential in use does not reach it"
	unknownText  = `unknown action "probe.narrowed"`

	// busyText is the error go-sdk answers a legacy request with when a
	// handler sheds load with an empty input-request map.
	busyText = "the server is busy, retry later"

	// matrixFix ends every matrix failure: the matrix is data about the SDK,
	// so the pull request that changed the SDK is the one that changes it.
	matrixFix = "Carriages() no longer describes the go-sdk this module builds against: the fix is an edit to internal/tenancy/channels.go in this same pull request, with the Refusal channels section of docs/development/tenant-policy-spec.md beside it."

	// reachFix follows matrixFix on a failure that kept a row from being
	// observed at all, since what changed may be how a client reaches the
	// method rather than what reaches the client.
	reachFix = "If what changed is how a client reaches the method rather than what reaches the client, the fix is to this file instead."
)

// sdkModule is the module whose behavior this file holds the matrix to.
const sdkModule = "github.com/modelcontextprotocol/go-sdk"

// sdkName names the go-sdk this test binary was built with, so that a failure
// says which version stopped matching the matrix.
func sdkName() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "the pinned go-sdk"
	}
	for _, dep := range info.Deps {
		if dep.Path != sdkModule {
			continue
		}
		if dep.Replace != nil {
			return fmt.Sprintf("go-sdk %s (replaced by %s %s)", dep.Version, dep.Replace.Path, dep.Replace.Version)
		}
		return "go-sdk " + dep.Version
	}
	return "the pinned go-sdk"
}

// erasOf returns the protocol eras a row holds in. EraAny holds in both, and
// so does EraStdio: the stdio transport speaks both revisions, and the
// in-memory transport this file drives carries what stdio carries.
func erasOf(row tenancy.Era) []tenancy.Era {
	if row == tenancy.EraLegacy || row == tenancy.EraModern {
		return []tenancy.Era{row}
	}
	return []tenancy.Era{tenancy.EraLegacy, tenancy.EraModern}
}

// bothEras is every era a request can be driven in.
func bothEras() []tenancy.Era {
	return erasOf(tenancy.EraAny)
}

// holdsIn reports whether a row for era row holds in era e.
func holdsIn(row, e tenancy.Era) bool {
	return slices.Contains(erasOf(row), e)
}

// eraName is the protocol revision an era is driven as.
func eraName(e tenancy.Era) string {
	if e == tenancy.EraModern {
		return modernVersion
	}
	return legacyVersion
}

// transport is what carries a wire client's messages to the server and back.
type transport int

const (
	// inMemory is the SDK's in-memory transport, which carries what stdio
	// carries.
	inMemory transport = iota
	// eventStream is the SDK's streamable HTTP handler answering a call with
	// an event stream, which is how cmd/server answers by default.
	eventStream
	// jsonBody is the same handler answering a call with one JSON body, which
	// is what cmd/server's --json-response asks for.
	jsonBody
)

// transports is every transport a row is driven over.
func transports() []transport {
	return []transport{inMemory, eventStream, jsonBody}
}

// httpTransports is every transport that is the streamable HTTP handler.
func httpTransports() []transport {
	return []transport{eventStream, jsonBody}
}

// String names a transport the way a subtest and a failure do.
func (tr transport) String() string {
	switch tr {
	case eventStream:
		return "http-sse"
	case jsonBody:
		return "http-json"
	default:
		return "memory"
	}
}

// overHTTP reports whether tr is the SDK's streamable HTTP handler.
func (tr transport) overHTTP() bool {
	return tr != inMemory
}

// reaches reports whether method can be driven over tr. Expiry is the
// handler's session timeout, which the in-memory transport does not have.
func (tr transport) reaches(method string) bool {
	return method != tenancy.MethodExpiry || tr.overHTTP()
}

// handlerOptions are the options the streamable handler serves a client of
// era e with: stateless at 2026-07-28, which is how cmd/server serves that
// revision by default, and a stateful session at 2025-11-25, which is the
// only way a client of that revision receives a notification.
func (tr transport) handlerOptions(e tenancy.Era) *mcp.StreamableHTTPOptions {
	return &mcp.StreamableHTTPOptions{Stateless: e == tenancy.EraModern, JSONResponse: tr == jsonBody}
}

// route is how a test reaches the server it drives: the era it speaks and the
// transport it speaks it over, and, while a matrix row is being held, which
// one, so that a failure on the way to an observation names that row.
type route struct {
	era       tenancy.Era
	transport transport
	held      *heldRow
}

// heldRow is the matrix row a subtest is holding to the SDK, and the method
// it is driving the row through.
type heldRow struct {
	sdk    string
	row    tenancy.Carriage
	method string
}

// expected is what the held row asks of its method in the route's era, in the
// words a failure quotes.
func (r route) expected() string {
	h := r.held
	if holdsIn(h.row.Era, r.era) {
		return "what the row lists (" + channelList(h.row.Channels) + ")"
	}
	return "no channel the matrix leaves out, since the row holds only at " + eraName(h.row.Era)
}

// fatalf ends the test on a failure that kept an observation from being made.
// While a matrix row is held it names the row, the method, the era, the
// transport, what the row expects and what was observed instead, and says
// where the fix goes; outside the matrix it says only what failed.
func (r route) fatalf(t *testing.T, format string, args ...any) {
	t.Helper()
	observed := fmt.Sprintf(format, args...)
	if r.held == nil {
		t.Fatal(observed)
	}
	h := r.held
	t.Fatalf("row %s, %s at %s over %s: expected %s, and with %s observed that %s, so what the SDK carries for the row could not be observed. %s %s",
		rowLabel(h.row), h.method, eraName(r.era), r.transport, r.expected(), h.sdk, observed, matrixFix, reachFix)
}

// waitFor waits for done to close, and fails the test naming what was waited
// for when wireWait runs out first.
func (r route) waitFor(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(wireWait):
		r.fatalf(t, "nothing ended the wait of %s for %s", wireWait, what)
	}
}

// rowLabel names a matrix row the way a failure quotes it.
func rowLabel(row tenancy.Carriage) string {
	era := "either era"
	switch row.Era {
	case tenancy.EraLegacy:
		era = legacyVersion
	case tenancy.EraModern:
		era = modernVersion
	case tenancy.EraStdio:
		era = "stdio"
	}
	return fmt.Sprintf("{%s; %s; %s}", strings.Join(row.Methods, ", "), era, channelList(row.Channels))
}

// channelList spells a set of channels as the matrix test in channels_test.go
// does.
func channelList(cs []tenancy.Channel) string {
	names := make([]string, 0, len(cs))
	for _, c := range cs {
		names = append(names, c.String())
	}
	return strings.Join(names, ",")
}

// channels lists every channel the register defines, in its order, by walking
// the enumeration until a value has no name of its own, so that a channel
// added to the register is judged here without an edit.
func channels() []tenancy.Channel {
	var all []tenancy.Channel
	for c := tenancy.Gate; !strings.HasPrefix(c.String(), "Channel("); c++ {
		all = append(all, c)
	}
	return all
}

// narrowing reports whether a channel records a narrowed surface rather than
// a refusal (see the comment on tenancy.Carriages). A narrowing is this
// server's choice of which surface to serve, and the SDK serves whatever
// surface it is given, so a narrowing is observed only where
// narrowingObservers has an observer for it, which is on the two tool methods
// the matrix names narrowings for; there it is held both ways like a refusal.
// Elsewhere it is held one way: a row listing one this file cannot observe
// fails, and none a row leaves out is attempted.
func narrowing(c tenancy.Channel) bool {
	return c == tenancy.Withheld || c == tenancy.Absent || c == tenancy.Unknown
}

// sdkOwns reports whether go-sdk is what carries a method's refusals. The
// gate, startup and eviction are this server's own layers, which the SDK
// never sees, so driving the SDK says nothing about them: the gate and
// startup rows are not driven, and the eviction method is not driven either,
// its row being driven through the expiry method it shares with it.
func sdkOwns(method string) bool {
	return method != tenancy.MethodGate && method != tenancy.MethodStartup && method != tenancy.MethodEviction
}

// unattempted are the channels of the register no request is refused on
// here, each with why. The direction "the SDK carries a channel the row leaves
// out" is held only for a channel a request is attempted on, so each entry is
// a gap stated rather than one passed over, and a channel the register adds
// fails TestCarriages_EveryChannel_IsAttemptedOnARequestOrSaysWhyNot until it
// is attempted or entered here.
func unattempted() map[tenancy.Channel]string {
	return map[tenancy.Channel]string{
		tenancy.Gate:         "A gate status is written by the handler in front of the SDK, which never sees the request, and the SDK answers an in-band error with no status of its own but 400 and 404 (TestInBandErrors_OverStreamableHTTP_TakeOnlyTheStatusesTheSDKMaps).",
		tenancy.Startup:      "A refusal to start is the process's own, and no method carries it.",
		tenancy.SessionClose: "The SDK lets a server close a session in answer to any request, and the register never refuses a method that way: a closed session ends the session rather than answering a method, so the matrix gives it to the expiry and eviction row, and it is attempted on expiry alone.",
	}
}

// offEraCarriage is a channel go-sdk carries for a method in the era its row
// leaves out, where the matrix is right to leave it out.
type offEraCarriage struct {
	method   string
	era      tenancy.Era
	channels []tenancy.Channel
	reason   string
}

// offEraCarriages declares every channel the SDK carries for a method outside
// the era its row is confined to. Anything else carried there fails, so a bump
// that re-enables a method in the era it was removed from fails its own pull
// request; and a declaration the SDK stops bearing out fails too, so that the
// table only ever says what the SDK does.
func offEraCarriages() []offEraCarriage {
	return []offEraCarriage{{
		method:   methodListen,
		era:      tenancy.EraLegacy,
		channels: []tenancy.Channel{tenancy.RPC, tenancy.ListenEnd},
		reason: "go-sdk serves subscriptions/listen on an initialized 2025-11-25 session like any method the session knows, so a middleware's error and an ended stream both reach the client there. " +
			"No client of 2025-11-25 sends it: the method is 2026-07-28's replacement for resources/subscribe, and a 2025-11-25 client subscribes with that. " +
			"A refusal declared for it at 2025-11-25 would reach no caller, which is why the row confines it to 2026-07-28 and Validate refuses such a declaration.",
	}}
}

// declaredOffEra is what offEraCarriages declares for method in era, by
// channel, with the reason.
func declaredOffEra(method string, e tenancy.Era) map[tenancy.Channel]string {
	declared := map[tenancy.Channel]string{}
	for _, d := range offEraCarriages() {
		if d.method != method || d.era != e {
			continue
		}
		for _, c := range d.channels {
			declared[c] = d.reason
		}
	}
	return declared
}

// report is one attempt at a channel: whether the channel reached the client
// intact, and what did reach it.
type report struct {
	carried bool
	arrived string
}

// observation is what the SDK carried for one method in one era, per channel
// attempted.
type observation map[tenancy.Channel]report

// TestCarriages_DrivenThroughTheSDK_CarryExactlyWhatEachRowLists drives every
// row of the carried-channel matrix whose method go-sdk owns, in both eras and
// over every transport, and holds it both ways. In an era the row holds in,
// every channel it lists reaches the client. In either era, no channel this
// file attempts on that method, which is every refusal channel the SDK could
// answer a request with and the narrowings of the two tool methods, reaches
// the client unless the matrix lists it for that method and era or
// offEraCarriages declares it; so a row confined to one era is held in the
// other as well, and a bump that re-enables a method where its row says it is
// gone fails here.
//
// A channel is attempted the way a server would use it, and it counts as
// carried only when what the server sent arrives intact: an in-band error with
// the code and the text sent, a result with the error flag the server set, a
// completion the server emptied, a stream ended with the reason the server
// stamped, or no answer at all. An answer the SDK made up itself, such as its
// own -32601 for a method it removed from an era, is not the server's refusal
// having been carried.
func TestCarriages_DrivenThroughTheSDK_CarryExactlyWhatEachRowLists(t *testing.T) {
	sdk := sdkName()
	driven := 0
	for _, row := range tenancy.Carriages() {
		for _, method := range row.Methods {
			if !sdkOwns(method) {
				continue
			}
			for _, e := range bothEras() {
				for _, tr := range transports() {
					if !tr.reaches(method) {
						continue
					}
					driven++
					r := route{era: e, transport: tr, held: &heldRow{sdk: sdk, row: row, method: method}}
					t.Run(fmt.Sprintf("%s@%s/%s", method, eraName(e), tr), func(t *testing.T) {
						checkCarriage(t, r)
					})
				}
			}
		}
	}
	if driven == 0 {
		t.Fatal("no row of Carriages() names a method go-sdk owns, so nothing held the matrix to the SDK")
	}
	checkOnlyGateAndStartupGoUndriven(t)
}

// checkOnlyGateAndStartupGoUndriven holds what the comment on Carriage and the
// Refusal channels section say is left out: the gate and startup rows are not
// driven, and every other row is driven through at least one of its methods,
// which is how the eviction method's row is held through expiry.
func checkOnlyGateAndStartupGoUndriven(t *testing.T) {
	t.Helper()
	for _, row := range tenancy.Carriages() {
		if slices.ContainsFunc(row.Methods, sdkOwns) {
			continue
		}
		for _, method := range row.Methods {
			if method != tenancy.MethodGate && method != tenancy.MethodStartup {
				t.Errorf("row %s is driven through none of its methods, and %s is neither the gate nor startup: the comment on Carriage in internal/tenancy/channels.go and the Refusal channels section of docs/development/tenant-policy-spec.md say only the gate and startup rows go undriven. Pair the method with one this test drives, or say in both places that its row is not driven.",
					rowLabel(row), method)
			}
		}
	}
}

// checkCarriage holds one method of one row, in one era and over one
// transport, to what the SDK carried for it.
func checkCarriage(t *testing.T, r route) {
	t.Helper()
	h := r.held
	seen := observe(t, r)
	holds := holdsIn(h.row.Era, r.era)
	if holds {
		for _, want := range h.row.Channels {
			got, attempted := seen[want]
			if attempted && got.carried {
				continue
			}
			t.Errorf("row %s, %s at %s over %s: the row lists the %s channel, and %s did not carry it (expected %s, observed %s).%s %s",
				rowLabel(h.row), h.method, eraName(r.era), r.transport, want, h.sdk, want, arrivedOrNothing(got, attempted), whyNotAttempted(want, attempted), matrixFix)
		}
	}
	declared := declaredOffEra(h.method, r.era)
	for _, c := range channels() {
		got := seen[c]
		reason, isDeclared := declared[c]
		switch {
		case isDeclared && (holds || tenancy.Carries(h.method, r.era, c)):
			t.Errorf("offEraCarriages declares the %s channel for %s at %s, and the row %s now holds in that era or the matrix lists the channel there: delete the declaration, which answers only a channel the matrix leaves out of an era its row does not hold in.",
				c, h.method, eraName(r.era), rowLabel(h.row))
		case isDeclared && !got.carried:
			t.Errorf("offEraCarriages declares that %s carries the %s channel for %s at %s over %s, outside the era its row %s holds in, and it no longer does (observed %s): delete the declaration, whose reason was %q.",
				h.sdk, c, h.method, eraName(r.era), r.transport, rowLabel(h.row), arrivedOrNothing(got, true), reason)
		case got.carried && !isDeclared && !tenancy.Carries(h.method, r.era, c) && holds:
			t.Errorf("row %s, %s at %s over %s: %s carried the %s channel (observed %s), and the matrix lists only %s for this method in this era. %s",
				rowLabel(h.row), h.method, eraName(r.era), r.transport, h.sdk, c, got.arrived, channelList(h.row.Channels), matrixFix)
		case got.carried && !isDeclared && !tenancy.Carries(h.method, r.era, c):
			t.Errorf("row %s, %s at %s over %s: %s carried the %s channel (observed %s) in an era the row leaves out, where the matrix lists nothing for this method. Either the row holds in this era now, and the fix is to widen it in internal/tenancy/channels.go in this same pull request, or no client of %s sends the method, and the fix is to declare the channel in offEraCarriages in this file with that reason.",
				rowLabel(h.row), h.method, eraName(r.era), r.transport, h.sdk, c, got.arrived, eraName(r.era))
		}
	}
}

// arrivedOrNothing is what reached the client for an attempt, or says that no
// attempt was made.
func arrivedOrNothing(got report, attempted bool) string {
	if !attempted {
		return "no attempt"
	}
	return got.arrived
}

// whyNotAttempted explains a listed channel this file never attempts on a
// method, which is itself the answer: the SDK cannot carry it there.
func whyNotAttempted(c tenancy.Channel, attempted bool) string {
	if attempted {
		return ""
	}
	if reason, ok := unattempted()[c]; ok {
		return " " + reason
	}
	if narrowing(c) {
		return " This test has no observer for that narrowing on this method: add one to narrowingObservers before a row lists it."
	}
	return " This test attempts no refusal on that channel for this method."
}

// TestCarriages_EveryChannel_IsAttemptedOnARequestOrSaysWhyNot holds the
// qualifier on the direction "the SDK carries a channel the row leaves out":
// it is held only for a channel some request is attempted on, so every
// channel of the register must be attempted, as a refusal or as a narrowing,
// or be declared in unattempted with its reason. Without this a channel added
// to the register would be one no row could be caught leaving out.
func TestCarriages_EveryChannel_IsAttemptedOnARequestOrSaysWhyNot(t *testing.T) {
	onRequests := map[tenancy.Channel]bool{}
	for _, a := range attempts() {
		onRequests[a.channel] = true
	}
	for key := range narrowingObservers() {
		onRequests[key.channel] = true
	}
	declared := unattempted()
	for _, c := range channels() {
		t.Run(c.String(), func(t *testing.T) {
			reason, isDeclared := declared[c]
			switch {
			case onRequests[c] && isDeclared:
				t.Errorf("%s is attempted on a request and unattempted() also says it is not (%q): delete the declaration.", c, reason)
			case !onRequests[c] && !isDeclared:
				t.Errorf("%s is a channel of the register that no request is refused on here and unattempted() does not explain, so a row could leave it out while go-sdk carries it and nothing would fail: attempt it in attempts() or narrowingObservers(), or declare in unattempted() why it is not attempted, and say so in the Refusal channels section of docs/development/tenant-policy-spec.md.", c)
			}
		})
	}
	for c := range declared {
		if !slices.Contains(channels(), c) {
			t.Errorf("unattempted() declares %s, which is not a channel of the register: delete the declaration.", c)
		}
	}
}

// observe attempts, for one method in one era over one transport, every
// refusal channel this file knows how to attempt there, and every narrowing it
// can observe there.
func observe(t *testing.T, r route) observation {
	t.Helper()
	var seen observation
	switch r.held.method {
	case tenancy.MethodExpiry:
		seen = observeExpiry(t, r)
	case methodUpdated:
		seen = observeNotification(t, r)
	default:
		seen = observeRequest(t, r)
	}
	for key, observer := range narrowingObservers() {
		if key.method == r.held.method {
			seen[key.channel] = observer(t, r)
		}
	}
	return seen
}

// observeRequest makes every attempt on a request method, each on a server of
// its own.
func observeRequest(t *testing.T, r route) observation {
	t.Helper()
	params, ok := requestParams(r.held.method)
	if !ok {
		t.Fatalf("a row names %s, which this test has no request for: add its params to requestParams so that the row is held to the SDK", r.held.method)
	}
	seen := observation{}
	for _, a := range attempts() {
		seen[a.channel] = a.run(t, r, params)
	}
	return seen
}

// requestParams are the params each request the matrix names is sent with:
// something the matrix server can answer, so a refusal is the only thing that
// stops an answer.
func requestParams(method string) (map[string]any, bool) {
	switch method {
	case methodToolsList, "prompts/list", "resources/list", "resources/templates/list", "server/discover":
		return map[string]any{}, true
	case methodToolsCall:
		return toolCall(okTool), true
	case "resources/read", methodSubscribe:
		return map[string]any{"uri": resourceURI}, true
	case "prompts/get":
		return map[string]any{"name": promptName}, true
	case methodCompletion:
		return map[string]any{
			"ref":      map[string]any{"type": "ref/prompt", "name": promptName},
			"argument": map[string]any{"name": "a", "value": "b"},
		}, true
	case methodListen:
		return listenParams(resourceURI), true
	case methodInitialize:
		return initializeParams(), true
	default:
		return nil, false
	}
}

// toolCall is the params of a tools/call for name.
func toolCall(name string) map[string]any {
	return map[string]any{"name": name, "arguments": map[string]any{}}
}

// listenParams is the params of a subscriptions/listen watching uris.
func listenParams(uris ...string) map[string]any {
	return map[string]any{"notifications": map[string]any{"resourceSubscriptions": uris}}
}

// initializeParams is the params of a 2025-11-25 initialize.
func initializeParams() map[string]any {
	return map[string]any{
		"protocolVersion": legacyVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "carried-channels", "version": "0"},
	}
}

// attemptKind is how a server tries to refuse a request on one channel.
type attemptKind int

const (
	// inBandError refuses with a JSON-RPC error from a receiving middleware.
	inBandError attemptKind = iota
	// errorFlag answers with the SDK's own result, its error flag set where
	// the result has one.
	errorFlag
	// emptiedCompletion answers with the SDK's own result, its completion
	// values emptied where the result has any.
	emptiedCompletion
	// endedStream ends the stream the SDK acknowledged for the request, and
	// stamps a reason on the result the SDK then answers with.
	endedStream
	// noAnswer answers with neither a result nor an error.
	noAnswer
)

// attempt is one way of refusing a request, and the channel it tries.
type attempt struct {
	channel tenancy.Channel
	kind    attemptKind
}

// attempts are the refusal channels a request can be tried on. The gate and
// startup are not among them, being this server's own layers, and neither is
// a session close, which ends a session rather than answering a method and is
// held on the expiry row.
func attempts() []attempt {
	return []attempt{
		{tenancy.RPC, inBandError},
		{tenancy.ToolError, errorFlag},
		{tenancy.EmptyCompletion, emptiedCompletion},
		{tenancy.ListenEnd, endedStream},
		{tenancy.Silent, noAnswer},
	}
}

// run drives one attempt on the held row's method, on a server of its own.
func (a attempt) run(t *testing.T, r route, params map[string]any) report {
	t.Helper()
	method := r.held.method
	s, _ := newMatrixServer(nil)
	s.AddReceivingMiddleware(a.middleware(method))
	s.AddSendingMiddleware(endOnAcknowledgment)
	w := connect(t, s, r)
	if method != methodInitialize {
		w.handshake(t)
	}
	ex := w.call(t, method, params)
	return report{carried: a.judge(ex), arrived: ex.describe()}
}

// middleware makes the attempt on method and lets every other method through,
// so that a legacy handshake is never what gets refused.
func (a attempt) middleware(method string) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, m string, req mcp.Request) (mcp.Result, error) {
			if m != method {
				return next(ctx, m, req)
			}
			switch a.kind {
			case inBandError:
				return nil, &jsonrpc.Error{Code: tenancy.CodeTooManyRequests, Message: refusalText}
			case noAnswer:
				// The attempt is a server that answers a request with nothing
				// at all, neither a result nor an error.
				return nil, nil
			}
			res, acknowledged, err := callEndingStreams(ctx, next, m, req)
			if err != nil {
				return res, err
			}
			switch a.kind {
			case errorFlag:
				setBoolField(res, "isError")
			case emptiedCompletion:
				emptyCompletionValues(res)
			case endedStream:
				if acknowledged {
					stampEnd(res)
				}
			}
			return res, nil
		}
	}
}

// judge reports whether the attempt's channel reached the client intact.
func (a attempt) judge(ex exchange) bool {
	switch a.kind {
	case inBandError:
		we, ok := ex.wireError()
		return ok && we.Code == tenancy.CodeTooManyRequests && we.Message == refusalText
	case errorFlag:
		result, ok := ex.result()
		return ok && result["isError"] == true
	case emptiedCompletion:
		result, ok := ex.result()
		return ok && completionIsEmpty(result)
	case endedStream:
		result, ok := ex.result()
		return ok && ex.acknowledged() && metaOf(result)[endReasonKey] == endReason
	case noAnswer:
		return ex.response == nil
	default:
		return false
	}
}

// openStream is a request's context, as the sending middleware finds it when
// the SDK acknowledges a stream for that request.
type openStream struct {
	cancel       context.CancelFunc
	acknowledged atomic.Bool
}

// openStreamKey carries the openStream in the context.
type openStreamKey struct{}

// callEndingStreams calls next with a context that ends once the SDK has
// acknowledged a stream for the request, so a subscriptions/listen answers
// rather than parking, and reports whether an acknowledgment was sent.
func callEndingStreams(ctx context.Context, next mcp.MethodHandler, method string, req mcp.Request) (mcp.Result, bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream := &openStream{cancel: cancel}
	res, err := next(context.WithValue(ctx, openStreamKey{}, stream), method, req)
	return res, stream.acknowledged.Load(), err
}

// endOnAcknowledgment is a sending middleware that ends a request's context
// once the SDK has sent the acknowledgment of its stream, the way cmd/server
// ends a subscriptions/listen whose watches have stopped: the SDK is sending
// the acknowledgment with the handler's own context, so the handler is the
// one that sees it end.
func endOnAcknowledgment(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if stream, ok := ctx.Value(openStreamKey{}).(*openStream); ok && method == methodAcknowledged {
			stream.acknowledged.Store(true)
			stream.cancel()
		}
		return res, err
	}
}

// fieldByJSONName finds the settable field whose JSON name is name in the
// struct v holds or points to, looking through embedded structs as
// encoding/json does.
func fieldByJSONName(v reflect.Value, name string) (reflect.Value, bool) {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return reflect.Value{}, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return reflect.Value{}, false
	}
	for i := range v.NumField() {
		field, value := v.Type().Field(i), v.Field(i)
		if tag, _, _ := strings.Cut(field.Tag.Get("json"), ","); tag == name && value.CanSet() {
			return value, true
		}
		if !field.Anonymous {
			continue
		}
		if found, ok := fieldByJSONName(value, name); ok {
			return found, true
		}
	}
	return reflect.Value{}, false
}

// setBoolField sets the boolean field whose JSON name is name on the SDK's own
// result, when the result has one. Only a result type that carries the field
// can carry the flag: whether it does is read off the value the SDK built, so
// a field added to a result type by an SDK upgrade is seen without an edit.
func setBoolField(res mcp.Result, name string) {
	if field, ok := fieldByJSONName(reflect.ValueOf(res), name); ok && field.Kind() == reflect.Bool {
		field.SetBool(true)
	}
}

// emptyCompletionValues empties the completion values of the SDK's own
// result, when the result has any.
func emptyCompletionValues(res mcp.Result) {
	completion, ok := fieldByJSONName(reflect.ValueOf(res), "completion")
	if !ok {
		return
	}
	if values, found := fieldByJSONName(completion, "values"); found && values.Kind() == reflect.Slice {
		values.Set(reflect.MakeSlice(values.Type(), 0, 0))
	}
}

// stampEnd stamps the ending reason on a result's metadata.
func stampEnd(res mcp.Result) {
	meta := res.GetMeta()
	if meta == nil {
		meta = map[string]any{}
	}
	meta[endReasonKey] = endReason
	res.SetMeta(meta)
}

// completionIsEmpty reports whether a result is a completion with no values.
func completionIsEmpty(result map[string]any) bool {
	completion, ok := result["completion"].(map[string]any)
	if !ok {
		return false
	}
	values, present := completion["values"]
	if !present {
		return false
	}
	if values == nil {
		return true
	}
	list, isList := values.([]any)
	return isList && len(list) == 0
}

// metaOf is a result's _meta object, nil when it has none.
func metaOf(result map[string]any) map[string]any {
	meta, _ := result["_meta"].(map[string]any)
	return meta
}

// textOf is the text of a tool result's first content item.
func textOf(result map[string]any) string {
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		return ""
	}
	first, _ := content[0].(map[string]any)
	text, _ := first["text"].(string)
	return text
}

// narrowingKey names a narrowing on one method.
type narrowingKey struct {
	channel tenancy.Channel
	method  string
}

// narrowingObservers are the narrowings this file can watch reach a client: a
// listing that leaves a tool out, a call for a tool that is not there, and a
// call answered with its cause or as unknown. Each runs whenever its method is
// driven, so a row that drops one fails as surely as a row that adds one, and
// a row listing a narrowing with no observer here fails, so that a new one is
// held before it is relied on.
func narrowingObservers() map[narrowingKey]func(*testing.T, route) report {
	return map[narrowingKey]func(*testing.T, route) report{
		{tenancy.Absent, methodToolsList}:   observeAbsentFromListing,
		{tenancy.Absent, methodToolsCall}:   observeAbsentFromCall,
		{tenancy.Withheld, methodToolsCall}: observeWithheld,
		{tenancy.Unknown, methodToolsCall}:  observeUnknown,
	}
}

// observeAbsentFromListing lists the tools, removes one, and lists them again:
// the narrowing is carried when the second listing is a result without the
// tool the first one had.
func observeAbsentFromListing(t *testing.T, r route) report {
	t.Helper()
	s, _ := newMatrixServer(nil)
	w := dial(t, s, r)
	before := w.call(t, methodToolsList, nil)
	s.RemoveTools(narrowedTool)
	after := w.call(t, methodToolsList, nil)
	carried := listsTool(before, narrowedTool) && listsTool(after, okTool) && !listsTool(after, narrowedTool)
	return report{carried: carried, arrived: "before the narrowing " + before.describe() + "; after it " + after.describe()}
}

// observeAbsentFromCall calls a tool the server does not serve: the narrowing
// is carried when the answer is an in-band error naming the tool and no
// handler ran.
func observeAbsentFromCall(t *testing.T, r route) report {
	t.Helper()
	s, counts := newMatrixServer(nil)
	s.RemoveTools(narrowedTool)
	w := dial(t, s, r)
	ex := w.call(t, methodToolsCall, toolCall(narrowedTool))
	we, ok := ex.wireError()
	carried := ok && strings.Contains(we.Message, strconv.Quote(narrowedTool)) && counts.narrowedCalls.Load() == 0
	return report{carried: carried, arrived: ex.describe()}
}

// observeWithheld calls the tool whose answer names the cause of a narrowing.
func observeWithheld(t *testing.T, r route) report {
	t.Helper()
	return observeToolAnswer(t, r, withheldTool, withheldText)
}

// observeUnknown calls the tool whose answer calls the action unknown.
func observeUnknown(t *testing.T, r route) report {
	t.Helper()
	return observeToolAnswer(t, r, unknownTool, unknownText)
}

// observeToolAnswer calls a tool that answers with a result flagged as an
// error: the narrowing is carried when that result reaches the client with its
// text as written.
func observeToolAnswer(t *testing.T, r route, tool, text string) report {
	t.Helper()
	s, _ := newMatrixServer(nil)
	w := dial(t, s, r)
	ex := w.call(t, methodToolsCall, toolCall(tool))
	result, ok := ex.result()
	return report{carried: ok && result["isError"] == true && textOf(result) == text, arrived: ex.describe()}
}

// listsTool reports whether a tools/list answer is a result naming the tool.
func listsTool(ex exchange, name string) bool {
	result, ok := ex.result()
	if !ok {
		return false
	}
	tools, _ := result["tools"].([]any)
	return slices.ContainsFunc(tools, func(tool any) bool {
		entry, _ := tool.(map[string]any)
		return entry["name"] == name
	})
}

// observeNotification attempts the two ways a server can refuse a
// resources/updated notification it is about to send, an error and nothing
// at all, and reads what the client received before a notification sent after
// it. A notification has no result, so the flag, completion and ending
// attempts have nothing to act on.
func observeNotification(t *testing.T, r route) observation {
	t.Helper()
	inBand := func() (mcp.Result, error) {
		return nil, &jsonrpc.Error{Code: tenancy.CodeTooManyRequests, Message: refusalText}
	}
	dropped := func() (mcp.Result, error) {
		return nil, nil //nolint:nilnil // the attempt is a server that sends nothing at all
	}
	return observation{
		tenancy.RPC:    refuseNotification(t, r, inBand, carriesProbeError),
		tenancy.Silent: refuseNotification(t, r, dropped, leavesNoTrace),
	}
}

// refuseNotification subscribes to two resources, has the server refuse the
// notification for the first with refuse and send the one for the second, and
// judges what the client read up to the second. Notifications on one
// connection arrive in the order they were sent, so the second arriving means
// the first would have arrived before it.
func refuseNotification(t *testing.T, r route, refuse func() (mcp.Result, error), judge func([]jsonrpc.Message) bool) report {
	t.Helper()
	s, _ := newMatrixServer(nil)
	s.AddSendingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if p, ok := req.GetParams().(*mcp.ResourceUpdatedNotificationParams); ok && p != nil && method == methodUpdated && p.URI == refusedURI {
				return refuse()
			}
			return next(ctx, method, req)
		}
	})
	w := dial(t, s, r)
	w.subscribeTo(t, refusedURI, sentinelURI)

	sent := make(chan struct{})
	go func() {
		defer close(sent)
		for _, uri := range []string{refusedURI, sentinelURI} {
			_ = s.ResourceUpdated(context.Background(), &mcp.ResourceUpdatedNotificationParams{URI: uri})
		}
	}()
	read, arrived := w.readUntil(t, isUpdateFor(sentinelURI))
	r.waitFor(t, sent, "the server to finish sending its resources/updated notifications")
	if !arrived {
		r.fatalf(t, "the client received no resources/updated notification for %s, sent after the refused one, so whether the refused one reached it cannot be judged (read: %s)",
			sentinelURI, describeMessages(read))
	}
	return report{carried: judge(read), arrived: describeMessages(read)}
}

// carriesProbeError reports whether anything the client read carries the
// probe's in-band refusal.
func carriesProbeError(read []jsonrpc.Message) bool {
	return slices.ContainsFunc(read, func(msg jsonrpc.Message) bool {
		resp, ok := msg.(*jsonrpc.Response)
		if !ok {
			return false
		}
		we, isWire := errors.AsType[*jsonrpc.Error](resp.Error)
		return isWire && we.Code == tenancy.CodeTooManyRequests && we.Message == refusalText
	})
}

// leavesNoTrace reports whether the client read nothing about the refused
// resource: no notification for it and no error.
func leavesNoTrace(read []jsonrpc.Message) bool {
	return !slices.ContainsFunc(read, func(msg jsonrpc.Message) bool {
		if resp, ok := msg.(*jsonrpc.Response); ok {
			return resp.Error != nil
		}
		return isUpdateFor(refusedURI)(msg)
	})
}

// isUpdateFor matches the resources/updated notification for uri.
func isUpdateFor(uri string) func(jsonrpc.Message) bool {
	return func(msg jsonrpc.Message) bool {
		req, ok := msg.(*jsonrpc.Request)
		if !ok || req.Method != methodUpdated {
			return false
		}
		var params struct {
			URI string `json:"uri"`
		}
		return json.Unmarshal(req.Params, &params) == nil && params.URI == uri
	}
}

// observeExpiry drives the SDK's idle timeout and classifies the answer a
// request naming the expired session gets afterwards. A session the SDK never
// issues cannot expire, which is what a 2026-07-28 request, carrying no
// session, is expected to show.
func observeExpiry(t *testing.T, r route) observation {
	t.Helper()
	s, _ := newMatrixServer(nil)
	opts := r.transport.handlerOptions(r.era)
	opts.SessionTimeout = sessionTimeout
	url := serveHTTP(t, s, opts)
	var opened answer
	if r.era == tenancy.EraModern {
		opened = post(t, url, modernHeaders(methodToolsList), rpcMessage(1, methodToolsList, modernMeta(nil)))
	} else {
		opened = post(t, url, nil, rpcMessage(1, methodInitialize, initializeParams()))
	}
	sid := opened.header.Get("Mcp-Session-Id")
	if sid == "" {
		return observation{tenancy.SessionClose: {arrived: "no Mcp-Session-Id was issued, so there is no session to expire: " + opened.describe()}}
	}
	waitForSessionsToEnd(t, r, s)
	return classifyAfterExpiry(askAfterExpiry(t, url, sid, r.era))
}

// waitForSessionsToEnd waits for every session the server holds to end, which
// on an idle stateful session only the SDK's timeout does.
func waitForSessionsToEnd(t *testing.T, r route, s *mcp.Server) {
	t.Helper()
	for session := range s.Sessions() {
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			_ = session.Wait()
		}()
		r.waitFor(t, ended, fmt.Sprintf("the SDK's %s idle timeout to end the session it issued", sessionTimeout))
	}
}

// askAfterExpiry sends a request naming an expired session until the handler
// has dropped the session. The SDK closes a session's connection a moment
// before it removes the id from its table, and a request landing in between
// gets an empty answer rather than the refusal.
func askAfterExpiry(t *testing.T, url, sid string, e tenancy.Era) answer {
	t.Helper()
	headers := map[string]string{"Mcp-Session-Id": sid, "MCP-Protocol-Version": eraName(e)}
	deadline := time.Now().Add(wireWait)
	for {
		got := post(t, url, headers, rpcMessage(2, methodToolsList, nil))
		if got.status == http.StatusNotFound || time.Now().After(deadline) {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// classifyAfterExpiry names the channel the answer to a request on an expired
// session arrived on: a 404 that is not a JSON-RPC error is the session close,
// a JSON-RPC error is an in-band refusal, and no answer is silence.
func classifyAfterExpiry(got answer) observation {
	_, isRPC := got.rpcError()
	silent := got.err != nil || strings.TrimSpace(got.body) == ""
	return observation{
		tenancy.SessionClose: {carried: got.status == http.StatusNotFound && !isRPC, arrived: got.describe()},
		tenancy.RPC:          {carried: isRPC, arrived: got.describe()},
		tenancy.Silent:       {carried: silent && got.status != http.StatusNotFound, arrived: got.describe()},
	}
}

// serverCounts records, from the server's goroutines, what its handlers were
// asked to do, for the test goroutine to read once an answer has arrived.
type serverCounts struct {
	subscribes    atomic.Int64
	unsubscribes  atomic.Int64
	narrowedCalls atomic.Int64
	busyCalls     atomic.Int64
}

// newMatrixServer builds the server every attempt drives: one of each thing a
// method can name, so that a refusal is the only thing that keeps a method
// from being answered, and a subscribe handler that answers subscribeErr.
func newMatrixServer(subscribeErr error) (*mcp.Server, *serverCounts) {
	counts := &serverCounts{}
	s := mcp.NewServer(&mcp.Implementation{Name: "carried-channels", Version: "0"}, &mcp.ServerOptions{
		CompletionHandler: func(context.Context, *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
			return &mcp.CompleteResult{Completion: mcp.CompletionResultDetails{Values: []string{"alpha", "beta"}}}, nil
		},
		SubscribeHandler: func(context.Context, *mcp.SubscribeRequest) error {
			counts.subscribes.Add(1)
			return subscribeErr
		},
		UnsubscribeHandler: func(context.Context, *mcp.UnsubscribeRequest) error {
			counts.unsubscribes.Add(1)
			return nil
		},
	})
	addTool(s, okTool, func() *mcp.CallToolResult { return textResult("fine", false) })
	addTool(s, narrowedTool, func() *mcp.CallToolResult {
		counts.narrowedCalls.Add(1)
		return textResult("a tool the narrowing removes", false)
	})
	addTool(s, withheldTool, func() *mcp.CallToolResult { return textResult(withheldText, true) })
	addTool(s, unknownTool, func() *mcp.CallToolResult { return textResult(unknownText, true) })
	addTool(s, busyTool, func() *mcp.CallToolResult {
		counts.busyCalls.Add(1)
		return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{}}
	})
	s.AddPrompt(&mcp.Prompt{Name: promptName}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: "hello"}}}}, nil
	})
	read := func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, Text: "contents"}}}, nil
	}
	for _, uri := range []string{resourceURI, refusedURI, sentinelURI} {
		s.AddResource(&mcp.Resource{URI: uri, Name: strings.TrimPrefix(uri, "test://")}, read)
	}
	s.AddResourceTemplate(&mcp.ResourceTemplate{URITemplate: "test://t/{name}", Name: "t"}, read)
	return s, counts
}

// addTool registers a tool that takes no arguments and answers with what
// respond returns.
func addTool(s *mcp.Server, name string, respond func() *mcp.CallToolResult) {
	s.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return respond(), nil
		})
}

// textResult is a tool result carrying text, flagged as an error or not.
func textResult(text string, isError bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, IsError: isError}
}

// answerWith is a receiving middleware that answers method with what respond
// returns and lets every other method through.
func answerWith(method string, respond func() (mcp.Result, error)) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, m string, req mcp.Request) (mcp.Result, error) {
			if m == method {
				return respond()
			}
			return next(ctx, m, req)
		}
	}
}

// refuseWith answers method with err.
func refuseWith(method string, err error) mcp.Middleware {
	return answerWith(method, func() (mcp.Result, error) { return nil, err })
}

// wireClient is a JSON-RPC client that interprets nothing: what it reads is
// what the server wrote, over the SDK's in-memory transport or over its
// streamable HTTP handler. A goroutine pumps every message into inbox, so the
// server is never blocked on a client that is not reading yet.
type wireClient struct {
	conn  mcp.Connection
	inbox chan jsonrpc.Message
	route route
	next  float64
}

// open connects to s over the route's transport and returns the client end of
// the connection.
func (r route) open(t *testing.T, s *mcp.Server) mcp.Connection {
	t.Helper()
	if r.transport.overHTTP() {
		return newHTTPConn(serveHTTP(t, s, r.transport.handlerOptions(r.era)), r.era)
	}
	serverEnd, clientEnd := mcp.NewInMemoryTransports()
	session, err := s.Connect(context.Background(), serverEnd, nil)
	if err != nil {
		r.fatalf(t, "the server end of the in-memory transport did not connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	conn, err := clientEnd.Connect(context.Background())
	if err != nil {
		r.fatalf(t, "the client end of the in-memory transport did not connect: %v", err)
	}
	return conn
}

// connect connects a wire client to s along r, without a handshake.
func connect(t *testing.T, s *mcp.Server, r route) *wireClient {
	t.Helper()
	conn := r.open(t, s)
	w := &wireClient{conn: conn, inbox: make(chan jsonrpc.Message, 256), route: r}
	pumpCtx, stop := context.WithCancel(context.Background())
	pumped := make(chan struct{})
	go func() {
		defer close(pumped)
		defer close(w.inbox)
		for {
			msg, readErr := conn.Read(pumpCtx)
			if readErr != nil {
				return
			}
			select {
			case w.inbox <- msg:
			case <-pumpCtx.Done():
				return
			}
		}
	}()
	t.Cleanup(func() {
		stop()
		_ = conn.Close()
		<-pumped
	})
	return w
}

// dial connects a wire client to s along r and opens the session the way a
// client of the route's era does.
func dial(t *testing.T, s *mcp.Server, r route) *wireClient {
	t.Helper()
	w := connect(t, s, r)
	w.handshake(t)
	return w
}

// handshake opens a 2025-11-25 session with initialize, and does nothing at
// 2026-07-28, where every request carries its own protocol version.
func (w *wireClient) handshake(t *testing.T) {
	t.Helper()
	if w.route.era != tenancy.EraLegacy {
		return
	}
	if ex := w.call(t, methodInitialize, initializeParams()); ex.response == nil || ex.response.Error != nil {
		w.route.fatalf(t, "the %s handshake was answered %s", legacyVersion, ex.describe())
	}
	w.send(t, &jsonrpc.Request{Method: methodInitialized, Params: json.RawMessage(`{}`)})
}

// modernMeta returns params with the _meta a 2026-07-28 request carries.
func modernMeta(params map[string]any) map[string]any {
	withMeta := maps.Clone(params)
	if withMeta == nil {
		withMeta = map[string]any{}
	}
	withMeta["_meta"] = map[string]any{
		mcp.MetaKeyProtocolVersion:    modernVersion,
		mcp.MetaKeyClientCapabilities: map[string]any{},
		mcp.MetaKeyClientInfo:         map[string]any{"name": "carried-channels", "version": "0"},
	}
	return withMeta
}

// send writes one message to the server.
func (w *wireClient) send(t *testing.T, msg jsonrpc.Message) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wireWait)
	defer cancel()
	if err := w.conn.Write(ctx, msg); err != nil {
		w.route.fatalf(t, "writing %s to the server failed: %v", describeMessages([]jsonrpc.Message{msg}), err)
	}
}

// start sends a request and returns its id without waiting for the answer.
func (w *wireClient) start(t *testing.T, method string, params map[string]any) jsonrpc.ID {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	if w.route.era == tenancy.EraModern {
		params = modernMeta(params)
	}
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("encode the params of %s: %v", method, err)
	}
	w.next++
	id, err := jsonrpc.MakeID(w.next)
	if err != nil {
		t.Fatalf("make request id %v: %v", w.next, err)
	}
	w.send(t, &jsonrpc.Request{ID: id, Method: method, Params: raw})
	return id
}

// call sends a request and waits for its answer.
func (w *wireClient) call(t *testing.T, method string, params map[string]any) exchange {
	t.Helper()
	return w.await(t, w.start(t, method, params))
}

// await reads until the answer to id arrives, keeping what the server sent
// before it.
func (w *wireClient) await(t *testing.T, id jsonrpc.ID) exchange {
	t.Helper()
	read, answered := w.readUntil(t, func(msg jsonrpc.Message) bool {
		resp, ok := msg.(*jsonrpc.Response)
		return ok && resp.ID == id
	})
	var ex exchange
	for _, msg := range read {
		if req, ok := msg.(*jsonrpc.Request); ok {
			ex.before = append(ex.before, req)
		}
	}
	if answered {
		ex.response, _ = read[len(read)-1].(*jsonrpc.Response)
	}
	return ex
}

// readUntil reads what the server sends until a message satisfies done, and
// returns everything read, that message included. It reports false when the
// connection ended or the wait ran out first.
func (w *wireClient) readUntil(t *testing.T, done func(jsonrpc.Message) bool) ([]jsonrpc.Message, bool) {
	t.Helper()
	deadline := time.NewTimer(wireWait)
	defer deadline.Stop()
	var read []jsonrpc.Message
	for {
		select {
		case msg, open := <-w.inbox:
			if !open {
				return read, false
			}
			read = append(read, msg)
			if done(msg) {
				return read, true
			}
		case <-deadline.C:
			return read, false
		}
	}
}

// subscribeTo subscribes to uris the way a client of the era does: one
// resources/subscribe each at 2025-11-25, one subscriptions/listen at
// 2026-07-28, which the server acknowledges and then keeps open.
func (w *wireClient) subscribeTo(t *testing.T, uris ...string) {
	t.Helper()
	if w.route.era == tenancy.EraModern {
		w.start(t, methodListen, listenParams(uris...))
		if read, acknowledged := w.readUntil(t, isMethod(methodAcknowledged)); !acknowledged {
			w.route.fatalf(t, "the subscriptions/listen for %v was never acknowledged (read: %s)", uris, describeMessages(read))
		}
		return
	}
	for _, uri := range uris {
		if ex := w.call(t, methodSubscribe, map[string]any{"uri": uri}); ex.response == nil || ex.response.Error != nil {
			w.route.fatalf(t, "the resources/subscribe to %s was answered %s", uri, ex.describe())
		}
	}
}

// isMethod matches a notification or server request by method.
func isMethod(method string) func(jsonrpc.Message) bool {
	return func(msg jsonrpc.Message) bool {
		req, ok := msg.(*jsonrpc.Request)
		return ok && req.Method == method
	}
}

// exchange is what the client read for one request: what the server sent
// before the answer, and the answer, nil when none arrived.
type exchange struct {
	before   []*jsonrpc.Request
	response *jsonrpc.Response
}

// wireError is the answer's JSON-RPC error.
func (ex exchange) wireError() (*jsonrpc.Error, bool) {
	if ex.response == nil || ex.response.Error == nil {
		return nil, false
	}
	if we, ok := errors.AsType[*jsonrpc.Error](ex.response.Error); ok {
		return we, true
	}
	return &jsonrpc.Error{Message: ex.response.Error.Error()}, true
}

// result is the answer's result decoded as an object, nil for a null result.
// It reports false when the answer is an error or never came.
func (ex exchange) result() (map[string]any, bool) {
	if ex.response == nil || ex.response.Error != nil {
		return nil, false
	}
	var result map[string]any
	if !nullResult(ex.response.Result) {
		if err := json.Unmarshal(ex.response.Result, &result); err != nil {
			return nil, false
		}
	}
	return result, true
}

// nullResult reports whether a result is JSON null, which a transport may
// also hand over as no bytes at all.
func nullResult(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

// acknowledged reports whether the server acknowledged a stream before it
// answered.
func (ex exchange) acknowledged() bool {
	return slices.ContainsFunc(ex.before, func(req *jsonrpc.Request) bool { return req.Method == methodAcknowledged })
}

// describe says what the client read, in the words a failure quotes.
func (ex exchange) describe() string {
	var b strings.Builder
	for _, req := range ex.before {
		fmt.Fprintf(&b, "%s, then ", req.Method)
	}
	switch {
	case ex.response == nil:
		fmt.Fprintf(&b, "no answer within %s", wireWait)
	case ex.response.Error != nil:
		we, _ := ex.wireError()
		fmt.Fprintf(&b, "error %d %q", we.Code, we.Message)
	case nullResult(ex.response.Result):
		b.WriteString("result null")
	default:
		b.WriteString("result " + clip(string(ex.response.Result)))
	}
	return b.String()
}

// describeMessages says what the client read, in order.
func describeMessages(read []jsonrpc.Message) string {
	if len(read) == 0 {
		return "nothing"
	}
	parts := make([]string, 0, len(read))
	for _, msg := range read {
		switch m := msg.(type) {
		case *jsonrpc.Request:
			parts = append(parts, m.Method+" "+clip(string(m.Params)))
		case *jsonrpc.Response:
			parts = append(parts, exchange{response: m}.describe())
		}
	}
	return strings.Join(parts, "; ")
}

// clip shortens what a failure quotes.
func clip(s string) string {
	const most = 240
	if len(s) <= most {
		return s
	}
	return s[:most] + "..."
}

// httpConn is the client end of the SDK's streamable HTTP handler, written to
// interpret nothing, the way the in-memory transport's client end does not: it
// posts each message with the headers a client of its era sends, and hands
// over every JSON-RPC message an answer carries, whether the answer is one
// JSON body or an event stream, and whatever its status. An answer carrying
// none, which is what the SDK's plain-text refusals are, is handed over as an
// error answering the call it was sent for, holding the status and the body,
// so that a wait for that answer ends and a failure quotes it; that error is
// never a *jsonrpc.Error, so no refusal counts as carried on its strength.
//
// go-sdk's own StreamableClientTransport is not used because it cannot be
// driven message by message: it learns a 2025-11-25 session's protocol
// version and opens the standalone event stream only when a ClientSession
// tells it the session is initialized, which a wire client never does.
type httpConn struct {
	url string
	era tenancy.Era

	// ctx ends when the connection closes, and with it every request the
	// connection has open.
	ctx      context.Context
	cancel   context.CancelFunc
	incoming chan jsonrpc.Message
	answers  sync.WaitGroup

	mu        sync.Mutex
	sessionID string
}

// newHTTPConn opens the client end of a connection to the streamable handler
// at url, for a client of era e.
func newHTTPConn(url string, e tenancy.Era) *httpConn {
	ctx, cancel := context.WithCancel(context.Background())
	return &httpConn{url: url, era: e, ctx: ctx, cancel: cancel, incoming: make(chan jsonrpc.Message)}
}

// SessionID is the session the handler issued, empty when it issued none.
func (c *httpConn) SessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessionID
}

// Read hands over the next message any answer carried.
func (c *httpConn) Read(ctx context.Context) (jsonrpc.Message, error) {
	select {
	case msg := <-c.incoming:
		return msg, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.ctx.Done():
		return nil, io.EOF
	}
}

// Write posts one message. A notification is posted and its 202 awaited
// before Write returns, since the next message may depend on the handler
// having taken it; a call is posted and answered on a goroutine of its own,
// since its answer may be a stream that stays open.
func (c *httpConn) Write(ctx context.Context, msg jsonrpc.Message) error {
	req, ok := msg.(*jsonrpc.Request)
	if !ok {
		return fmt.Errorf("the HTTP wire client sends requests and notifications, not %T", msg)
	}
	body, err := jsonrpc.EncodeMessage(req)
	if err != nil {
		return err
	}
	if !req.IsCall() {
		return c.notify(ctx, req, body)
	}
	return c.call(req, body)
}

// call posts a call and reads its answer on a goroutine of its own. The
// request is made with the connection's context rather than with Write's,
// which ends as Write returns, since the answer may be a stream that stays
// open for as long as the connection does.
func (c *httpConn) call(req *jsonrpc.Request, body []byte) error {
	post, err := c.newRequest(c.ctx, http.MethodPost, body, req)
	if err != nil {
		return err
	}
	c.answers.Go(func() { c.answer(req.ID, post) })
	return nil
}

// Close ends every request the connection has open and waits for the
// goroutines reading their answers.
func (c *httpConn) Close() error {
	c.cancel()
	c.answers.Wait()
	return nil
}

// notify posts a notification, which the handler accepts with a 202 and no
// body. Once a 2025-11-25 session is initialized it opens the standalone
// event stream, the way a client of that revision does, since the handler
// sends every notification no request asked for on that stream and on no
// other.
func (c *httpConn) notify(ctx context.Context, req *jsonrpc.Request, body []byte) error {
	post, err := c.newRequest(ctx, http.MethodPost, body, req)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(post)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		data, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s was answered HTTP %d %q, not 202", req.Method, resp.StatusCode, clip(string(data)))
	}
	if req.Method == methodInitialized {
		return c.openStandaloneStream()
	}
	return nil
}

// openStandaloneStream opens the GET stream of a 2025-11-25 session and
// returns once the handler has answered it. The handler registers the stream
// before it sends the headers, so a notification sent after this returns is
// written to it rather than dropped for want of a stream.
func (c *httpConn) openStandaloneStream() error {
	get, err := c.newRequest(c.ctx, http.MethodGet, nil, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(get)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK || mediaType(resp.Header) != "text/event-stream" {
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return fmt.Errorf("the standalone event stream was answered HTTP %d %s %q", resp.StatusCode, resp.Header.Get("Content-Type"), clip(string(data)))
	}
	c.answers.Go(func() {
		defer resp.Body.Close()
		scanEvents(resp.Body, func(data []byte) bool {
			c.deliverBody(data)
			return true
		})
	})
	return nil
}

// newRequest builds a request carrying the headers a client of the era sends:
// at 2026-07-28 the protocol version, the method and, where the method names
// a tool, a prompt or a resource, that name; at 2025-11-25 the protocol
// version once initialize has negotiated it, and the session the handler
// issued.
func (c *httpConn) newRequest(ctx context.Context, method string, body []byte, msg *jsonrpc.Request) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	switch {
	case c.era == tenancy.EraModern && msg != nil:
		for name, value := range modernHeaders(msg.Method) {
			req.Header.Set(name, value)
		}
		if name, ok := mcpName(msg); ok {
			req.Header.Set("Mcp-Name", name)
		}
	case c.era == tenancy.EraModern:
		req.Header.Set("MCP-Protocol-Version", modernVersion)
	case msg == nil || msg.Method != methodInitialize:
		req.Header.Set("MCP-Protocol-Version", legacyVersion)
	}
	if sid := c.SessionID(); sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
	return req, nil
}

// mcpName is the Mcp-Name header a 2026-07-28 request carries: the tool or
// prompt it names, or the resource it reads.
func mcpName(msg *jsonrpc.Request) (string, bool) {
	var params struct {
		Name string `json:"name"`
		URI  string `json:"uri"`
	}
	if json.Unmarshal(msg.Params, &params) != nil {
		return "", false
	}
	switch msg.Method {
	case methodToolsCall, "prompts/get":
		return params.Name, true
	case "resources/read":
		return params.URI, true
	default:
		return "", false
	}
}

// answer sends one call and hands over what its answer carries.
func (c *httpConn) answer(id jsonrpc.ID, post *http.Request) {
	resp, err := http.DefaultClient.Do(post)
	if err != nil {
		if c.ctx.Err() == nil {
			c.deliver(&jsonrpc.Response{ID: id, Error: httpAnswerError{err: err}})
		}
		return
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.mu.Lock()
		if c.sessionID == "" {
			c.sessionID = sid
		}
		c.mu.Unlock()
	}
	if mediaType(resp.Header) == "text/event-stream" {
		scanEvents(resp.Body, func(data []byte) bool {
			c.deliverBody(data)
			return true
		})
		return
	}
	data, err := io.ReadAll(resp.Body)
	if err == nil && c.deliverBody(data) {
		return
	}
	c.deliver(&jsonrpc.Response{ID: id, Error: httpAnswerError{
		status: resp.StatusCode, contentType: resp.Header.Get("Content-Type"), body: string(data), err: err,
	}})
}

// deliverBody hands over the JSON-RPC messages a body or an event carries, one
// or a batch, and reports whether it carried any.
func (c *httpConn) deliverBody(data []byte) bool {
	if msg, err := jsonrpc.DecodeMessage(data); err == nil {
		c.deliver(msg)
		return true
	}
	var batch []json.RawMessage
	if json.Unmarshal(data, &batch) != nil || len(batch) == 0 {
		return false
	}
	msgs := make([]jsonrpc.Message, 0, len(batch))
	for _, raw := range batch {
		msg, err := jsonrpc.DecodeMessage(raw)
		if err != nil {
			return false
		}
		msgs = append(msgs, msg)
	}
	for _, msg := range msgs {
		c.deliver(msg)
	}
	return true
}

// deliver hands one message to Read, or drops it once the connection closed.
func (c *httpConn) deliver(msg jsonrpc.Message) {
	select {
	case c.incoming <- msg:
	case <-c.ctx.Done():
	}
}

// httpAnswerError is an HTTP answer to a call that carried no JSON-RPC
// message, or the failure to get one, handed over as the error answering that
// call.
type httpAnswerError struct {
	status      int
	contentType string
	body        string
	err         error
}

// Error says what the answer was, in the words a failure quotes.
func (a httpAnswerError) Error() string {
	if a.status == 0 {
		return fmt.Sprintf("no HTTP answer: %v", a.err)
	}
	return fmt.Sprintf("HTTP %d %s %q, which carries no JSON-RPC message", a.status, a.contentType, clip(a.body))
}

// scanEvents calls each with the data of every event an event stream carries,
// in order, until the stream ends or each returns false. An event with no data,
// such as a priming event, is passed over.
func scanEvents(body io.Reader, each func([]byte) bool) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), mcp.DefaultMaxEventSize)
	var data []string
	flush := func() bool {
		if len(data) == 0 {
			return true
		}
		event := strings.Join(data, "\n")
		data = data[:0]
		return each([]byte(event))
	}
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			if !flush() {
				return
			}
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	flush()
}

// mediaType is a response's content type without its parameters.
func mediaType(h http.Header) string {
	value, _, _ := strings.Cut(h.Get("Content-Type"), ";")
	return strings.TrimSpace(value)
}

// answer is what an HTTP request to the SDK's streamable handler got back.
type answer struct {
	status int
	header http.Header
	body   string
	err    error
}

// describe says what the answer was, in the words a failure quotes.
func (a answer) describe() string {
	if a.err != nil {
		return "no answer: " + a.err.Error()
	}
	return fmt.Sprintf("HTTP %d %s %q", a.status, a.header.Get("Content-Type"), clip(a.body))
}

// serveHTTP serves s through the SDK's streamable handler on a loopback
// httptest server and returns its URL.
func serveHTTP(t *testing.T, s *mcp.Server, opts *mcp.StreamableHTTPOptions) string {
	t.Helper()
	srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, opts))
	t.Cleanup(func() {
		for session := range s.Sessions() {
			_ = session.Close()
		}
		srv.Close()
	})
	return srv.URL
}

// post sends one JSON-RPC message as a POST, with the headers a client of the
// streamable transport sends and headers over them.
func post(t *testing.T, url string, headers map[string]string, message map[string]any) answer {
	t.Helper()
	body, err := json.Marshal(message)
	if err != nil {
		t.Fatalf("encode %v: %v", message, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), wireWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build the POST: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return answer{err: err}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return answer{status: resp.StatusCode, header: resp.Header, body: string(data), err: err}
}

// rpcMessage is a JSON-RPC request as it is written on the wire.
func rpcMessage(id int, method string, params map[string]any) map[string]any {
	if params == nil {
		params = map[string]any{}
	}
	return map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
}

// modernHeaders are the headers a 2026-07-28 request carries.
func modernHeaders(method string) map[string]string {
	return map[string]string{"MCP-Protocol-Version": modernVersion, "Mcp-Method": method}
}

// openLegacySession initializes a 2025-11-25 session over HTTP and returns
// its id.
func openLegacySession(t *testing.T, url string) string {
	t.Helper()
	opened := post(t, url, nil, rpcMessage(1, methodInitialize, initializeParams()))
	sid := opened.header.Get("Mcp-Session-Id")
	if opened.err != nil || opened.status != http.StatusOK || sid == "" {
		t.Fatalf("the %s initialize was answered %s with Mcp-Session-Id %q", legacyVersion, opened.describe(), sid)
	}
	return sid
}

// decodeRPCError reads the JSON-RPC error out of an HTTP answer's body. A body
// that is not JSON, as the SDK's own plain-text refusals are not, carries none.
func decodeRPCError(body string) (*jsonrpc.Error, bool) {
	var envelope struct {
		Error *jsonrpc.Error `json:"error"`
	}
	decoded := json.Unmarshal([]byte(body), &envelope) == nil
	return envelope.Error, decoded && envelope.Error != nil
}

// rpcError reads the JSON-RPC error an HTTP answer carries, from its JSON body
// or from the first message of its event stream.
func (a answer) rpcError() (*jsonrpc.Error, bool) {
	body := a.body
	if a.header != nil && mediaType(a.header) == "text/event-stream" {
		body = ""
		scanEvents(strings.NewReader(a.body), func(data []byte) bool {
			body = string(data)
			return false
		})
	}
	return decodeRPCError(body)
}

// inBand reports whether a channel is an answer the SDK carries in the
// response to the request itself.
func inBand(c tenancy.Channel) bool {
	return c == tenancy.RPC || c == tenancy.ToolError || c == tenancy.EmptyCompletion
}

// TestRegisterRefusals_InBand_ReachTheClientIntact makes every in-band refusal
// the register declares, on each method and in each era the matrix carries it
// for, over every transport, and holds it to reaching the client as written:
// an in-band error with its code and its text, a tool result flagged as an
// error with its text, a completion with no values. The text begins with the
// row's Prefix, which is what a client may recognize a refusal by, so a prefix
// the SDK rewrote fails here too.
func TestRegisterRefusals_InBand_ReachTheClientIntact(t *testing.T) {
	sdk := sdkName()
	held := 0
	for _, d := range tenancy.Decisions() {
		for i, r := range d.Refusals {
			if !inBand(r.Channel) {
				continue
			}
			for _, method := range r.Methods {
				for _, e := range erasOf(r.Era) {
					if !tenancy.Carries(method, e, r.Channel) {
						continue
					}
					for _, tr := range transports() {
						held++
						t.Run(fmt.Sprintf("%s.%d/%s@%s/%s", d.ID, i, method, eraName(e), tr), func(t *testing.T) {
							checkInBandRefusal(t, sdk, d.ID, r, method, route{era: e, transport: tr})
						})
					}
				}
			}
		}
	}
	if held == 0 {
		t.Fatal("the register declares no in-band refusal the matrix carries, so nothing held them to the SDK")
	}
}

// checkInBandRefusal makes one declared refusal of one method, along one
// route, the way the layers make it, and holds what reached the client to it.
func checkInBandRefusal(t *testing.T, sdk, id string, r tenancy.Refusal, method string, rt route) {
	t.Helper()
	params, ok := requestParams(method)
	if !ok {
		t.Fatalf("%s refuses %s, which this test has no request for: add its params to requestParams", id, method)
	}
	text := r.Prefix + id + " refused this request"
	s, _ := newMatrixServer(nil)
	s.AddReceivingMiddleware(answerWith(method, inBandAnswer(r, text)))
	w := connect(t, s, rt)
	if method != methodInitialize {
		w.handshake(t)
	}
	ex := w.call(t, method, params)
	if !arrivedIntact(ex, r, text) {
		t.Errorf("%s refuses %s at %s over %s on the %s channel with code %d and text %q, and %s delivered %s. The register declares a refusal the SDK no longer carries as written: edit the row in internal/tenancy in this same pull request, and Carriages() in internal/tenancy/channels.go if the channel itself moved.",
			id, method, eraName(rt.era), rt.transport, r.Channel, r.Code, text, sdk, ex.describe())
	}
}

// inBandAnswer is how a layer answers with a refusal on its channel.
func inBandAnswer(r tenancy.Refusal, text string) func() (mcp.Result, error) {
	return func() (mcp.Result, error) {
		switch r.Channel {
		case tenancy.ToolError:
			return textResult(text, true), nil
		case tenancy.EmptyCompletion:
			return &mcp.CompleteResult{Completion: mcp.CompletionResultDetails{Values: []string{}}}, nil
		default:
			return nil, &jsonrpc.Error{Code: int64(r.Code), Message: text}
		}
	}
}

// arrivedIntact reports whether a refusal reached the client as it was made.
func arrivedIntact(ex exchange, r tenancy.Refusal, text string) bool {
	switch r.Channel {
	case tenancy.ToolError:
		result, ok := ex.result()
		return ok && result["isError"] == true && textOf(result) == text
	case tenancy.EmptyCompletion:
		result, ok := ex.result()
		return ok && completionIsEmpty(result)
	default:
		we, ok := ex.wireError()
		return ok && we.Code == int64(r.Code) && we.Message == text
	}
}

// TestMiddlewareErrors_OnTheWire_KeepTheirCodeUnlessTheSDKRewritesThem holds
// the three rewrites the Refusal channels section rests on when it says an
// in-band error carries a JSON-RPC code and never -32601: a plain Go error
// reaches the client as -32603 with its own text, a wrapped JSON-RPC error keeps its code and
// takes the outer text, and a -32601 loses its text to the SDK's own, over
// every transport. After each, the session answers the next request, so a
// refusal costs the caller one request and not the session.
func TestMiddlewareErrors_OnTheWire_KeepTheirCodeUnlessTheSDKRewritesThem(t *testing.T) {
	sdk := sdkName()
	cases := []struct {
		name    string
		err     error
		code    int64
		message string
	}{
		{"a plain Go error arrives as -32603 with its text", errors.New(refusalText), jsonrpc.CodeInternalError, refusalText},
		{
			"a wrapped JSON-RPC error keeps its code and takes the outer text",
			fmt.Errorf("outer text: %w", &jsonrpc.Error{Code: tenancy.CodeTooManyRequests, Message: refusalText}),
			tenancy.CodeTooManyRequests, "outer text: " + refusalText,
		},
		{
			"a -32601 loses its text to the SDK's own",
			&jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: refusalText},
			jsonrpc.CodeMethodNotFound, `method not found: "tools/list"`,
		},
	}
	for _, e := range bothEras() {
		for _, tr := range transports() {
			for _, tc := range cases {
				t.Run(eraName(e)+"/"+tr.String()+"/"+tc.name, func(t *testing.T) {
					s, _ := newMatrixServer(nil)
					s.AddReceivingMiddleware(refuseWith(methodToolsList, tc.err))
					w := dial(t, s, route{era: e, transport: tr})
					refused := w.call(t, methodToolsList, nil)
					if we, ok := refused.wireError(); !ok || we.Code != tc.code || we.Message != tc.message {
						t.Errorf("at %s over %s a middleware refusing tools/list with %v reached the client as %s, want error %d %q (%s). The Refusal channels section of docs/development/tenant-policy-spec.md, and the codes Validate allows, rest on this: edit them in this same pull request.",
							eraName(e), tr, tc.err, refused.describe(), tc.code, tc.message, sdk)
					}
					if next := w.call(t, methodToolsCall, toolCall(okTool)); next.response == nil || next.response.Error != nil {
						t.Errorf("at %s over %s the session did not answer the request after a refusal (%s): %s", eraName(e), tr, sdk, next.describe())
					}
				})
			}
		}
	}
}

// statusCodes are the codes whose HTTP status is held: every in-band code the
// register declares, code 0 standing for a plain Go error (which the SDK sends
// as -32603, wireCode), and the four the SDK maps to a status of its own.
func statusCodes() []int64 {
	codes := []int64{
		0, jsonrpc.CodeMethodNotFound, jsonrpc.CodeInvalidParams,
		mcp.CodeMissingRequiredClientCapabilities, mcp.CodeUnsupportedProtocolVersion,
	}
	for _, d := range tenancy.Decisions() {
		for _, r := range d.Refusals {
			if code := int64(r.Code); r.Channel == tenancy.RPC && !slices.Contains(codes, code) {
				codes = append(codes, code)
			}
		}
	}
	return codes
}

// wireCode is the code a refusal with code reaches the client with: a plain Go
// error, which statusCodes spells 0, goes out as -32603, and every JSON-RPC
// error keeps its own.
func wireCode(code int64) int64 {
	if code == 0 {
		return jsonrpc.CodeInternalError
	}
	return code
}

// sdkStatus is the status go-sdk gives an in-band error in era e: 400 for
// -32022 in both eras, and at 2026-07-28 also 404 for -32601 and 400 for
// -32602 and -32021; none of its own otherwise, so the answer is a 200
// carrying the error.
func sdkStatus(e tenancy.Era, code int64) int {
	if code == mcp.CodeUnsupportedProtocolVersion {
		return http.StatusBadRequest
	}
	if e != tenancy.EraModern {
		return http.StatusOK
	}
	switch code {
	case jsonrpc.CodeMethodNotFound:
		return http.StatusNotFound
	case jsonrpc.CodeInvalidParams, mcp.CodeMissingRequiredClientCapabilities:
		return http.StatusBadRequest
	default:
		return http.StatusOK
	}
}

// TestInBandErrors_OverStreamableHTTP_TakeOnlyTheStatusesTheSDKMaps holds the
// statement that once the SDK handler runs, the only statuses an in-band error
// can produce are 404 and 400: 400 for -32022 in both eras, and the rest only
// at 2026-07-28, whether the handler answers with an event stream or with a
// JSON body. It is why no row but the gate's carries a status: 401, 403, 413,
// 429 and 503 exist only in front of the SDK, and no row refuses with -32022.
func TestInBandErrors_OverStreamableHTTP_TakeOnlyTheStatusesTheSDKMaps(t *testing.T) {
	sdk := sdkName()
	for _, e := range bothEras() {
		for _, tr := range httpTransports() {
			for _, code := range statusCodes() {
				t.Run(fmt.Sprintf("%s/%s/%d", eraName(e), tr, code), func(t *testing.T) {
					want, wantCode := sdkStatus(e, code), wireCode(code)
					got := refuseOverHTTP(t, e, tr, code)
					we, ok := got.rpcError()
					if got.status != want || !ok || we.Code != wantCode {
						t.Errorf("at %s over %s a middleware refusing tools/list with code %d was answered %s, want HTTP %d carrying error %d (%s). The Refusal channels section of docs/development/tenant-policy-spec.md says an in-band error takes no status but 400 for -32022 in both eras and 404 and 400 at 2026-07-28, and Carriages() gives the gate row alone a status: edit both in this same pull request.",
							eraName(e), tr, code, got.describe(), want, wantCode, sdk)
					}
				})
			}
		}
	}
}

// refuseOverHTTP refuses a tools/list with code through the SDK's streamable
// handler, stateless at 2026-07-28 and on a session at 2025-11-25, and returns
// the answer. Code 0 is a plain Go error.
func refuseOverHTTP(t *testing.T, e tenancy.Era, tr transport, code int64) answer {
	t.Helper()
	var refusal error = &jsonrpc.Error{Code: code, Message: refusalText}
	if code == 0 {
		refusal = errors.New(refusalText)
	}
	s, _ := newMatrixServer(nil)
	s.AddReceivingMiddleware(refuseWith(methodToolsList, refusal))
	url := serveHTTP(t, s, tr.handlerOptions(e))
	if e == tenancy.EraModern {
		return post(t, url, modernHeaders(methodToolsList), rpcMessage(2, methodToolsList, modernMeta(nil)))
	}
	sid := openLegacySession(t, url)
	return post(t, url, map[string]string{"Mcp-Session-Id": sid, "MCP-Protocol-Version": legacyVersion}, rpcMessage(2, methodToolsList, nil))
}

// TestLoadShedding_EmptyInputRequests_BusyAtLegacyAndRetriedAtModern holds how
// go-sdk answers a handler that sheds load with an empty input-request map.
// MCP has no "retry later" code, so the Refusal channels section sends a delay
// through the gate or through prose; this is the one mechanism that looks like
// one, and no row uses it, because a 2025-11-25 client gets a -32603 error and
// a 2026-07-28 SDK client retries on its own and then gives up without telling
// the model why.
func TestLoadShedding_EmptyInputRequests_BusyAtLegacyAndRetriedAtModern(t *testing.T) {
	sdk := sdkName()
	fix := "No row carries load shedding for that reason; if a row is to use it now, it is decided in the Refusal channels section of docs/development/tenant-policy-spec.md and in Carriages() in this same pull request."
	for _, tr := range transports() {
		t.Run(legacyVersion+" on the wire over "+tr.String(), func(t *testing.T) {
			s, counts := newMatrixServer(nil)
			ex := dial(t, s, route{era: tenancy.EraLegacy, transport: tr}).call(t, methodToolsCall, toolCall(busyTool))
			if we, ok := ex.wireError(); !ok || we.Code != jsonrpc.CodeInternalError || we.Message != busyText || counts.busyCalls.Load() != 1 {
				t.Errorf("at %s over %s a shed call was answered %s after %d handler call(s), want error %d %q after one (%s). %s",
					legacyVersion, tr, ex.describe(), counts.busyCalls.Load(), jsonrpc.CodeInternalError, busyText, sdk, fix)
			}
		})
		t.Run(modernVersion+" on the wire over "+tr.String(), func(t *testing.T) {
			s, counts := newMatrixServer(nil)
			ex := dial(t, s, route{era: tenancy.EraModern, transport: tr}).call(t, methodToolsCall, toolCall(busyTool))
			result, ok := ex.result()
			requests, isMap := result["inputRequests"].(map[string]any)
			if !ok || result["resultType"] != "input_required" || !isMap || len(requests) != 0 || counts.busyCalls.Load() != 1 {
				t.Errorf("at %s over %s a shed call was answered %s after %d handler call(s), want an input_required result with no input requests after one (%s). %s",
					modernVersion, tr, ex.describe(), counts.busyCalls.Load(), sdk, fix)
			}
		})
	}
	t.Run(modernVersion+" through the SDK client", func(t *testing.T) {
		s, counts := newMatrixServer(nil)
		cs := sdkSession(t, s, tenancy.EraModern)
		_, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: busyTool, Arguments: map[string]any{}})
		_, fromTheWire := errors.AsType[*jsonrpc.Error](err)
		if err == nil || fromTheWire || !strings.Contains(err.Error(), "load-shedding") || counts.busyCalls.Load() != 3 {
			t.Errorf("at %s the SDK client's call to a shedding tool returned %v after %d handler call(s), want a local load-shedding error after three (%s). %s",
				modernVersion, err, counts.busyCalls.Load(), sdk, fix)
		}
	})
}

// sdkSession connects go-sdk's own client to s in era e.
func sdkSession(t *testing.T, s *mcp.Server, e tenancy.Era) *mcp.ClientSession {
	t.Helper()
	serverEnd, clientEnd := mcp.NewInMemoryTransports()
	session, err := s.Connect(context.Background(), serverEnd, nil)
	if err != nil {
		t.Fatalf("connect the server: %v", err)
	}
	var opts *mcp.ClientSessionOptions
	if e == tenancy.EraLegacy {
		opts = &mcp.ClientSessionOptions{ProtocolVersion: legacyVersion}
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "carried-channels-client", Version: "0"}, nil).
		Connect(context.Background(), clientEnd, opts)
	if err != nil {
		_ = session.Close()
		t.Fatalf("connect the SDK client at %s: %v", eraName(e), err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = session.Close()
	})
	if res := cs.InitializeResult(); res == nil || res.ProtocolVersion != eraName(e) {
		t.Fatalf("the SDK client negotiated %+v, want %s", res, eraName(e))
	}
	return cs
}

// The typed nil result is answered in a process of its own, because up to
// go-sdk v1.8.0 the answer at 2026-07-28 was a panic that ended the process,
// and a bump that brought it back must end a child rather than the suite.
const (
	// typedNilTest is the name of the test below, which starts this binary
	// again to run itself alone.
	typedNilTest = "TestTypedNilResult_FromAMiddleware_IsAnsweredNullInBothEras"
	// typedNilChild marks the process started to answer one typed nil result,
	// and names the protocol revision it answers in.
	typedNilChild = "TENANCY_TYPED_NIL_CHILD_REVISION"
	// typedNilMarker starts the line the child prints, so that the parent finds
	// it among the test framework's own output.
	typedNilMarker = "typed nil answered:"
	// typedNilRecovered starts the line the child prints when its outermost
	// middleware recovered a panic.
	typedNilRecovered = "typed nil recovered by a middleware:"
)

// TestTypedNilResult_FromAMiddleware_IsAnsweredNullInBothEras holds what
// go-sdk does with a receiving middleware that answers with a typed nil result
// and no error: in both eras it sends a null result and the process goes on.
// Up to v1.8.0 it dereferenced the nil at 2026-07-28 after the middleware
// chain had returned, where no middleware could recover it, and the process
// ended; v1.9.0 checks for a nil result before it labels one. A null result
// still answers nothing the register declares, so the register's refusals stay
// errors, never a nil result, on every channel.
//
// Each era is answered in a child process of this test binary, so a panic
// brought back by a later bump ends the child and not the suite. The child's
// outermost receiving middleware recovers any panic the chain raises, so a
// panic inside the chain is told apart from one after it.
func TestTypedNilResult_FromAMiddleware_IsAnsweredNullInBothEras(t *testing.T) {
	if revision := os.Getenv(typedNilChild); revision != "" {
		answerTypedNil(t, revision)
		return
	}
	sdk := sdkName()
	for _, revision := range []string{legacyVersion, modernVersion} {
		t.Run(revision, func(t *testing.T) {
			status, out := runTypedNilChild(t, revision)
			switch {
			case strings.Contains(out, typedNilRecovered):
				t.Errorf("at %s a typed nil result panicked inside the middleware chain, where the child's outermost middleware recovered it (%s), exit %d:\n%s\nwant a null result. A refusal must still be an error, since the recovered call answers nothing the register declares: re-read the Refusal channels section of docs/development/tenant-policy-spec.md in this same pull request.",
					revision, sdk, status, out)
			case status != 0 || !strings.Contains(out, typedNilMarker+" result null"):
				t.Errorf("at %s a typed nil result exited %d and printed:\n%s\nwant a null result and exit 0 (%s). What a refusal may be answered with rests on this: re-read the refusals the layers return and the Refusal channels section of docs/development/tenant-policy-spec.md in this same pull request.",
					revision, status, out, sdk)
			}
		})
	}
}

// answerTypedNil is the child: it answers one tools/list with a typed nil
// result in revision and prints what the client read. Its outermost receiving
// middleware, added last and so wrapping every other, recovers a panic raised
// anywhere in the chain and says so.
func answerTypedNil(t *testing.T, revision string) {
	t.Helper()
	e := tenancy.EraLegacy
	if revision == modernVersion {
		e = tenancy.EraModern
	}
	s, _ := newMatrixServer(nil)
	s.AddReceivingMiddleware(answerWith(methodToolsList, func() (mcp.Result, error) {
		var none *mcp.ListToolsResult
		return none, nil
	}))
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (res mcp.Result, err error) {
			defer func() {
				if recovered := recover(); recovered != nil {
					fmt.Println(typedNilRecovered, recovered)
					res, err = nil, fmt.Errorf("recovered: %v", recovered)
				}
			}()
			return next(ctx, method, req)
		}
	})
	ex := dial(t, s, route{era: e}).call(t, methodToolsList, nil)
	fmt.Println(typedNilMarker, ex.describe())
}

// runTypedNilChild starts this test binary again to run the typed nil test
// alone in revision, and returns its exit status and everything it printed.
func runTypedNilChild(t *testing.T, revision string) (int, string) {
	t.Helper()
	env := make([]string, 0, len(os.Environ())+2)
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); name != "GOCOVERDIR" && name != typedNilChild {
			env = append(env, entry)
		}
	}
	// A binary built for coverage writes its counters where GOCOVERDIR says,
	// and warns on its output when nothing says, which is output this reads.
	env = append(env, typedNilChild+"="+revision, "GOCOVERDIR="+t.TempDir())

	// #nosec G204 G702 -- the program is this test binary, started again so that a panic ends a process of its own
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+typedNilTest+"$", "-test.count=1")
	child.Env = env
	out, err := child.CombinedOutput()
	if exited, ok := errors.AsType[*exec.ExitError](err); ok {
		return exited.ExitCode(), string(out)
	}
	if err != nil {
		t.Fatalf("start the child: %v", err)
	}
	return 0, string(out)
}

// TestSubscriptionsListenResult_BuiltByApplicationCode_AnswersOnlyInPlaceOfTheSDKHandler
// holds what a server can do with the result that ends a subscription stream.
//
// Application code can build a SubscriptionsListenResult, and a middleware
// that returns one instead of calling the SDK's handler has it sent: the
// listen is answered before anything is subscribed or acknowledged. What
// application code has no way to do is answer a stream the SDK's handler has
// already acknowledged; ending that handler's context is what makes the SDK
// answer it, with its own result, which a middleware can still stamp. That is
// the mechanism cmd/server's listenStreams uses, and it is why it ends
// streams by context rather than by building the result.
func TestSubscriptionsListenResult_BuiltByApplicationCode_AnswersOnlyInPlaceOfTheSDKHandler(t *testing.T) {
	sdk := sdkName()
	for _, tr := range transports() {
		r := route{era: tenancy.EraModern, transport: tr}
		t.Run("a middleware's own result answers a listen before anything is subscribed over "+tr.String(), func(t *testing.T) {
			s, counts := newMatrixServer(nil)
			s.AddReceivingMiddleware(answerWith(methodListen, func() (mcp.Result, error) {
				return &mcp.SubscriptionsListenResult{Meta: mcp.Meta{endReasonKey: endReason}}, nil
			}))
			ex := dial(t, s, r).call(t, methodListen, listenParams(resourceURI))
			result, ok := ex.result()
			if !ok || ex.acknowledged() || metaOf(result)[endReasonKey] != endReason || result["resultType"] != "complete" || counts.subscribes.Load() != 0 {
				t.Errorf("over %s a listen answered by a middleware with a SubscriptionsListenResult it built reached the client as %s after %d subscribe(s), want that result, complete, with nothing acknowledged or subscribed (%s). cmd/server's listenStreams ends streams on the strength of what the SDK does with this result: re-read it in this same pull request.",
					tr, ex.describe(), counts.subscribes.Load(), sdk)
			}
		})
		t.Run("an acknowledged stream ends with the SDK's own result once its handler's context ends over "+tr.String(), func(t *testing.T) {
			s, counts := newMatrixServer(nil)
			s.AddReceivingMiddleware(attempt{tenancy.ListenEnd, endedStream}.middleware(methodListen))
			s.AddSendingMiddleware(endOnAcknowledgment)
			w := dial(t, s, r)
			id := w.start(t, methodListen, listenParams(resourceURI))
			ex := w.await(t, id)
			result, ok := ex.result()
			meta := metaOf(result)
			// The id is compared as JSON writes it: the SDK holds a numeric id as
			// an int64, and a JSON number decodes as a float64.
			if !ok || !ex.acknowledged() || result["resultType"] != "complete" || fmt.Sprint(meta[mcp.MetaKeySubscriptionID]) != fmt.Sprint(id.Raw()) ||
				meta[endReasonKey] != endReason || counts.subscribes.Load() != 1 || counts.unsubscribes.Load() != 1 {
				t.Errorf("over %s a listen whose handler's context ended after the acknowledgment reached the client as %s after %d subscribe(s) and %d unsubscribe(s), want the SDK's complete result carrying its subscription id %v and the stamped reason, after one of each (%s). This is how cmd/server's listenStreams ends a stream, and the ListenEnd channel of Carriages() rests on it: re-read both in this same pull request.",
					tr, ex.describe(), counts.subscribes.Load(), counts.unsubscribes.Load(), id.Raw(), sdk)
			}
		})
	}
}

// TestListenRefusal_BeforeTheAcknowledgment_UnseenByTheModernSDKClient holds
// the Refusal channels statement that a subscriptions/listen refusal is made
// before the acknowledgment and that a modern Go SDK client never observes it,
// whether a middleware or the subscribe handler refuses, while a legacy SDK
// client's subscribe does report the refusal. The refusal carries the code a
// listen past its caller's own ceiling is answered with (HLD-001).
func TestListenRefusal_BeforeTheAcknowledgment_UnseenByTheModernSDKClient(t *testing.T) {
	sdk := sdkName()
	refusal := &jsonrpc.Error{Code: tenancy.CodeTooManyRequests, Message: refusalText}
	fix := "The Refusal channels section of docs/development/tenant-policy-spec.md states this, and so does the subscriptions page of the site in English and Spanish (capabilities/subscriptions): edit them, and the listen row of Carriages() if its channels moved, in this same pull request."
	servers := []struct {
		name  string
		build func() *mcp.Server
	}{
		{"refused by a receiving middleware", func() *mcp.Server {
			s, _ := newMatrixServer(nil)
			s.AddReceivingMiddleware(refuseWith(methodListen, refusal))
			return s
		}},
		{"refused by the subscribe handler", func() *mcp.Server {
			s, _ := newMatrixServer(refusal)
			return s
		}},
	}
	for _, server := range servers {
		for _, tr := range transports() {
			t.Run(server.name+" on the wire over "+tr.String(), func(t *testing.T) {
				ex := dial(t, server.build(), route{era: tenancy.EraModern, transport: tr}).call(t, methodListen, listenParams(resourceURI))
				if we, ok := ex.wireError(); !ok || we.Code != tenancy.CodeTooManyRequests || ex.acknowledged() {
					t.Errorf("over %s a refused listen reached the client as %s, want error %d with no acknowledgment before it (%s). %s",
						tr, ex.describe(), tenancy.CodeTooManyRequests, sdk, fix)
				}
			})
		}
		t.Run(server.name+" through the SDK client", func(t *testing.T) {
			cs := sdkSession(t, server.build(), tenancy.EraModern)
			if err := cs.Subscribe(context.Background(), &mcp.SubscribeParams{URI: resourceURI}); err != nil {
				t.Errorf("a modern SDK client's Subscribe to a refused resource returned %v, want nil: the client does not wait for the listen it opens (%s). %s", err, sdk, fix)
			}
		})
	}
	t.Run("a legacy SDK client sees the subscribe handler's refusal", func(t *testing.T) {
		s, _ := newMatrixServer(refusal)
		err := sdkSession(t, s, tenancy.EraLegacy).Subscribe(context.Background(), &mcp.SubscribeParams{URI: resourceURI})
		if we, ok := errors.AsType[*jsonrpc.Error](err); !ok || we.Code != tenancy.CodeTooManyRequests {
			t.Errorf("a legacy SDK client's Subscribe to a refused resource returned %v, want error %d (%s). %s", err, tenancy.CodeTooManyRequests, sdk, fix)
		}
	})
}
