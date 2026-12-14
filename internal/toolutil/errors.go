// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// UnattributedRequestMessage is what a caller is told when this server could
// not decide which credential a request belongs to.
//
// It says what happened and asks for a report, because nothing the caller sent
// is wrong and nothing they can change will help: on a server shared by a
// configuration shape every handler resolves the caller's client from the
// request, and a handler that resolved none has run without one. The wording
// matches the refusal the subscription path already gives for the same cause,
// so an operator meeting both sees one fact rather than two symptoms.
//
// What it deliberately does not say is "not found" or "your token lacks
// access". Both were what a caller used to see, and both send someone to check
// permissions that are perfectly fine.
//
// It is one literal rather than a concatenation, as are the two descriptions
// of a 401 below: a constant has no statement to cover, so the mutation gate
// reports every operator of a concatenation as a mutant nothing can reach.
const UnattributedRequestMessage = "this request could not be attributed to a credential and was not sent to GitLab; retry, and report it if it persists"

// DestinationRefusedMessage is what a caller is told when this server declined
// to open the connection an action needed.
//
// It says the request never left the process, because that is the fact every
// other reading of the symptom gets wrong: nothing was sent, nothing answered,
// and no credential was disclosed to the address named in the cause. Retrying
// changes nothing, which is why the sentence does not suggest it and the hint
// names a flag instead.
const DestinationRefusedMessage = "this server refused to connect to that address, so the request never left the process"

// RequestPathRefusedMessage is what a caller is told when a request was not
// sent because its path had a "." or ".." segment, whichever of the two checks
// in this process refused it ([refusedRequestPath]).
//
// It says a path argument was refused and that the request never left the
// process, for the reason [DestinationRefusedMessage] says the latter: nothing
// was sent and nothing answered, so a reading of the symptom as a network or
// TLS failure sends the caller to check a connection that was never made.
const RequestPathRefusedMessage = `this server refused a path argument with a "." or ".." segment, so the request never left the process`

// tlsFailureMessage is [ClassifyError]'s sentence for a request whose TLS
// handshake failed.
//
// It names the trust store first and turning verification off last. A
// certificate signed by an authority the host does not trust is most often a
// host with no CA store at all, a minimal container image for one, which then
// fails on gitlab.com's certificate as on a private CA's, and the fix there is
// the store or SSL_CERT_FILE, which Go reads on Linux and the BSDs. Skipping
// verification is for a self-signed certificate nothing can be made to trust.
const tlsFailureMessage = "TLS/SSL handshake failed. If the host has no CA certificates or does not trust the instance's CA, " +
	"install ca-certificates (or the instance's CA) or set SSL_CERT_FILE to a PEM bundle that holds it; " +
	"only for a self-signed certificate nothing can be made to trust, set GITLAB_MCP_SKIP_TLS_VERIFY=true"

// graphQLRefusalDescription describes a GraphQL request GitLab answered with
// HTTP 200 and refused in the response's top-level errors, which carry the
// reason: the request reached GitLab, so nothing about the connection is
// wrong, and no status says more than the errors do.
const graphQLRefusalDescription = "GitLab refused the GraphQL request; its errors say why"

// RequestPathRefusedHint is the next step offered with a request path
// refusal: the path is built from the action's arguments, so what changes the
// outcome is the argument the segment came from, and the cause names the path
// or the value to look for the segment in.
const RequestPathRefusedHint = `pass each path argument with no "." or ".." segment, written plainly or percent-encoded`

// UnattributedRequestError is [UnattributedRequestMessage] as a JSON-RPC
// internal error, for the surfaces that answer with an error value rather than
// a classified string.
//
// Internal rather than invalid-request for the reason the message gives: the
// request was well formed and this server failed to route it.
func UnattributedRequestError() error {
	return &jsonrpc.Error{
		Code:    jsonrpc.CodeInternalError,
		Message: UnattributedRequestMessage,
	}
}

// UnattributedRequestErrorFor is [UnattributedRequestError] for a request that
// is still live, and the reason it ended for one that is not.
//
// Not every unattributed request is a wiring defect, which is what the message
// says it is. A POST the client abandoned takes its carrier with it, and the
// carrier is where the credential is read from, so the binding finds nothing
// and the handler resolves the credential-less client: a legitimate cause,
// answered with a sentence asking the caller to report a bug. The tools path
// never had this problem, because [ClassifyError] checks cancellation first and
// that check is what it hits.
//
// Consulting the context is what tells them apart. A cancelled request is over
// and nobody is reading the answer, so what matters is only that it is not
// blamed on the wiring in a log an operator does read.
//
// One cause it cannot distinguish, and does not claim to: the pool evicting the
// entry between the gate resolving it and the gate looking up its state. The
// request is alive and unattributable, and the honest thing to tell that caller
// is exactly what the message already says, since retrying rebuilds the entry.
func UnattributedRequestErrorFor(ctx context.Context) error {
	if ctx != nil {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
	}
	return UnattributedRequestError()
}

// ToolError represents a structured error from a tool handler.
type ToolError struct {
	Tool       string `json:"tool"`
	Message    string `json:"message"`
	StatusCode int    `json:"status_code,omitempty"`
}

// Error returns a human-readable representation of the tool error.
// When StatusCode is set, it is appended as "(HTTP <code>)".
func (e *ToolError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("%s: %s (HTTP %d)", e.Tool, e.Message, e.StatusCode)
	}
	return fmt.Sprintf("%s: %s", e.Tool, e.Message)
}

// WrapErr classifies the error, enriches it with a semantic message, and
// wraps it with the operation name. All tool handlers funnel through here
// so connectivity and auth problems are reported consistently.
func WrapErr(operation string, err error) error {
	if unattributed := wrapUnattributed(operation, err); unattributed != nil {
		return unattributed
	}
	if refused := wrapDestinationRefused(operation, err); refused != nil {
		return refused
	}
	if refused := wrapRequestPathRefused(operation, err); refused != nil {
		return refused
	}
	semantic := ClassifyError(err)
	return fmt.Errorf("%s: %s: %w", operation, semantic, sanitize(err))
}

// wrapDestinationRefused returns the message for a request this server
// declined to send, or nil when that is not the cause.
//
// The interception is here, in the one funnel every handler passes through,
// rather than in the 178 packages under internal/tools: a destination refusal
// can happen on any call that reaches GitLab, including a redirect hop away
// from an instance that was perfectly reachable, so there is no subset of
// handlers it belongs to.
//
// The cause is kept, unlike [wrapUnattributed]: it names the address that was
// refused and which of the two rules refused it, which is the whole of the
// diagnosis. What it does not carry is the next step, and that is what the
// hint adds: the flag that changes a tier B outcome, or, for a cloud metadata
// address, where to look instead, since no flag changes that one
// ([gitlabclient.DestinationRefusedHintFor]).
func wrapDestinationRefused(operation string, err error) error {
	if !errors.Is(err, gitlabclient.ErrDestinationRefused) {
		return nil
	}
	return hintedError(operation, err, gitlabclient.DestinationRefusedHintFor(err))
}

// wrapRequestPathRefused returns the message for a request that was not sent
// because its path had a "." or ".." segment, or nil when that is not the
// cause.
//
// It is here for the reason [wrapDestinationRefused] is: the transport refuses
// such a path on any call, so there is no subset of handlers the refusal
// belongs to. The cause is kept, since it names the path and the segment, or
// the value the segment is in, and the hint is [RequestPathRefusedHint] in
// place of the handler's, which advises about GitLab state when GitLab was
// never asked.
func wrapRequestPathRefused(operation string, err error) error {
	if !refusedRequestPath(err) {
		return nil
	}
	return hintedError(operation, err, RequestPathRefusedHint)
}

// refusedRequestPath reports whether err is a request path refused in this
// process for a "." or ".." segment.
//
// Two checks refuse one. The transport reads every path it is about to send
// ([gitlabclient.ErrRequestPathRefused]). client-go refuses such a segment
// earlier, from v3.56.1, in a value one of its routes places into the path
// without escaping it (gl.ErrInvalidPathSegment), before there is a request
// for the transport to read; it splits on "/" alone, so a segment set off by a
// backslash is still the transport's to refuse. What the caller has to do is
// the same for both, so both are one refusal here.
func refusedRequestPath(err error) bool {
	return errors.Is(err, gitlabclient.ErrRequestPathRefused) || errors.Is(err, gl.ErrInvalidPathSegment)
}

// wrapUnattributed returns the whole message for a request that never reached
// GitLab because no credential was bound to it, or nil when that is not the
// cause.
//
// The cause is deliberately not appended, which makes this the one wrapping in
// this file that does not end with the error it wraps. Everywhere else that
// tail is GitLab's own words and the useful half of the message; here it is
// net/http's, and it reads "Get \"https://gitlab.invalid/api/v4/...\"", naming
// a synthetic host the shared catalog is registered against, for a request that
// never left this process. So the model was handed the attribution sentence
// followed by a DNS wild-goose chase, which is the exact hunt the sentence was
// written to prevent. [ClassifyError] alone could not fix that: it decides the
// sentence, not the composition.
//
// A hint goes the same way, for the same reason. It advises about GitLab state
// ("use branch.unprotect first"), and nothing was asked of GitLab.
//
// The chain is kept, so errors.Is and errors.As behave exactly as before.
func wrapUnattributed(operation string, err error) error {
	if !errors.Is(err, gitlabclient.ErrUnboundClient) {
		return nil
	}
	return &sanitizedCauseError{
		text:  operation + ": " + UnattributedRequestMessage,
		cause: err,
	}
}

// ClassifyError inspects the error chain and returns a short, human-friendly
// diagnostic message explaining what went wrong at a high level.
func ClassifyError(err error) string {
	if err == nil {
		return "unknown error"
	}

	// GitLab ran the quick actions a note held and answered 202 with a body
	// this server could not read. The write happened, so this is not a failed
	// write: said as one, it is retried, and the retry runs the quick actions
	// again. Checked first, before the cancellation below too: a caller that
	// went away while the 202's body was being read cancels a read, not the
	// write GitLab had already run, and the network branches match the text
	// of the error, which quotes GitLab's body.
	if errors.Is(err, ErrCommandsOnlyAnswerUnreadable) {
		return commandsOnlyUnreadableDescription(err)
	}

	// The caller went away. Checked before anything else because a canceled
	// request often surfaces as a transport failure underneath — a closed
	// connection, an aborted round trip — and every classification below would
	// describe that symptom as though GitLab had done something wrong. Saying
	// "unexpected error" about a client pressing stop is both untrue and
	// unhelpful: nothing is wrong and there is nothing to check.
	if errors.Is(err, context.Canceled) {
		return "the request was canceled by the client"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "the request exceeded its deadline and was canceled"
	}

	// The request never reached GitLab, because this server could not say which
	// credential it belonged to. Checked here rather than left to the network
	// branches below, which would otherwise describe it as a host being
	// unreachable and name the synthetic host the shared catalog is registered
	// against, sending an operator to check DNS for a hostname that does not
	// exist.
	if errors.Is(err, gitlabclient.ErrUnboundClient) {
		return UnattributedRequestMessage
	}

	// This server declined to open the connection. Checked here for the same
	// reason as the line above: the network branches below would call it a
	// host being unreachable and send an operator to check DNS and firewalls
	// for a connection that was never attempted.
	if errors.Is(err, gitlabclient.ErrDestinationRefused) {
		return DestinationRefusedMessage
	}

	// A request whose path had a "." or ".." segment was not sent. Checked here
	// for the same reason as the line above, and for one more: the TLS branch
	// below matches the text of the error, which carries the request URL or the
	// refused value, so a path with the word "certificate" in it would read as
	// a failed handshake and the caller would be told to turn verification off.
	if refusedRequestPath(err) {
		return RequestPathRefusedMessage
	}

	// GitLab refused the call under its fine-grained token rules. Checked
	// before the status, because the 403 sentence below names a missing scope
	// or role, and neither is what is missing: see [fineGrainedRefusalOf].
	if refusal, refused := fineGrainedRefusalOf(err); refused {
		return describeFineGrainedRefusal(refusal)
	}

	// GitLab answered, over REST or over GraphQL. A 404 is among the answers
	// although it carries no response, which is what [answeredStatus] is for.
	if glErr, ok := gitLabResponseOf(err); ok {
		if status := answeredStatus(glErr); status != 0 {
			return classifyGitLabResponse(glErr, status)
		}
	}

	// GitLab answered with HTTP 200 and refused the request in the top-level
	// errors of a GraphQL response, which client-go hands over with no
	// response ([swapAnsweredGraphQLRefusal]). Checked before the network
	// branches, two of which match the text of the error: a refusal naming a
	// "certificate" field read as a failed handshake, and one quoting
	// "connection refused" as an unreachable server (issue 1784).
	if _, refused := errors.AsType[*gl.GraphQLResponseError](err); refused {
		return graphQLRefusalDescription
	}

	// Network-level errors (connection refused, DNS, timeout, TLS)
	if isConnectionRefused(err) {
		return "GitLab server is unreachable (connection refused). Check GITLAB_URL and whether the server is running"
	}
	if isDNSError(err) {
		return "GitLab server hostname could not be resolved (DNS error). Check GITLAB_URL"
	}
	if isTimeout(err) {
		return "Request to GitLab timed out. The server may be overloaded or unreachable"
	}
	// The trust store comes first (issue 1592): a host with no CA store, a
	// minimal container image for one, fails on every certificate, a public
	// CA's included, and turning verification off there is the wrong fix.
	if isTLSError(err) {
		return tlsFailureMessage
	}

	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		return fmt.Sprintf("network error reaching GitLab (%s)", urlErr.Op)
	}

	return "unexpected error"
}

// gitLabResponseOf returns the GitLab response err carries, if it carries one.
//
// client-go hands back a GraphQL call GitLab refused as
// *gl.GraphQLResponseError, which keeps the response in its Err field and
// unwraps to it from v3.53.1. client-go builds that type when the body
// decodes into its GenericGraphQLErrors, which the literal null does and a
// JSON object does when its errors member, if present, is an array of objects
// whose message, if present, is a string. GitLab answers every GraphQL refusal
// with such an object. Any other body, an empty one included, reaches this
// function as a *gl.ErrorResponse wrapped by fmt.Errorf. errors.As finds the
// response in either, and is still not enough where one error carries two.
//
// A 404 carries no response over either surface: client-go answers every 404
// with its ErrNotFound sentinel without reading the body, so over GraphQL the
// sentinel has no body to decode and arrives wrapped by fmt.Errorf like any
// other, and over REST it arrives as it is.
//
// The GraphQL wrapper is read first, because one error can match both. Three
// client-go writes (UpdateSecurityAttribute, CreateSecurityCategory and
// UpdateSecurityCategory) return the top-level errors of a mutation GitLab
// refused with HTTP 200 as an error that unwraps both to the wrapper and to
// the ErrNotFound sentinel, so that callers written when they returned the
// sentinel for a refusal keep matching it. Read through the sentinel, that
// refusal was a 404 to every reader below (issue 1784). The wrapper's Err
// holds a response only when GitLab answered with another status than 200,
// and a refusal answered with 200 carries none.
//
// It is the one way this file finds the response, and every reader goes
// through it: [ClassifyError], [NewDetailedError], [IsHTTPStatus],
// [ExtractGitLabMessage] and [sanitize]. They used to disagree about a GraphQL
// refusal, the first two reading through the wrapper and the other three
// stopping at it, so one 403 was classified as access denied while
// [WrapErrWithStatusHint] dropped the hint it was given for exactly that
// status and the raw body was reflected past the sanitizer.
func gitLabResponseOf(err error) (*gl.ErrorResponse, bool) {
	if gqlErr, ok := errors.AsType[*gl.GraphQLResponseError](err); ok {
		return errors.AsType[*gl.ErrorResponse](gqlErr.Err)
	}
	return errors.AsType[*gl.ErrorResponse](err)
}

// matchesNotFoundSentinel reports whether err is client-go's ErrNotFound
// sentinel, the 404 it answers without reading the body, and not a GraphQL
// refusal that matches the sentinel only for compatibility, which
// [gitLabResponseOf] explains.
func matchesNotFoundSentinel(err error) bool {
	if _, refused := errors.AsType[*gl.GraphQLResponseError](err); refused {
		return false
	}
	return errors.Is(err, gl.ErrNotFound)
}

// answeredStatus returns the status GitLab answered with, and zero for an
// error that records none.
//
// The response is where client-go records it, except for a 404: client-go
// answers every one with its ErrNotFound sentinel, a single value shared by
// every call, which carries the status and no response. Reading the status off
// the response alone described every 404 as an unexpected error and gave its
// error card no status.
//
// client-go v3.13.0 added gl.StatusCode, the StatusCode field of the first
// *gl.ErrorResponse in an error's chain, and neither this nor
// [gitLabResponseOf] is built on it, because the two do not answer the same
// everywhere. They agree on a REST refusal client-go built, which records the
// status in both places, on the 404 sentinel, and, from v3.53.1, on a GraphQL
// refusal GitLab answered with another status than 200, which
// *gl.GraphQLResponseError unwraps to. gl.StatusCode reads zero for a refusal
// built with a response and no status, which mergerequests.CreateTodo builds
// for a 304, and a 404 for the mutation refusals answered with HTTP 200 that
// [gitLabResponseOf] describes, through the sentinel they match for
// compatibility. Using it would misread both in every status reader of this
// file; TestAnsweredStatus_GLStatusCodeAgreesOnlyOnAPlainChain notices the day
// that changes upstream.
func answeredStatus(glErr *gl.ErrorResponse) int {
	if glErr.Response != nil {
		return glErr.Response.StatusCode
	}
	return glErr.StatusCode
}

// classifyGitLabResponse describes a response GitLab answered with status:
// the status description, except where the response says more than its
// status does.
//
// It says more in one direction only. A 401 whose credential GitLab itself
// rejected is described as that, because the permission half of
// [unauthorizedDescription] cannot apply to it. The opposite verdict cannot be
// read off a response: a token GitLab has no record of is answered with the
// same body as a permission refusal, so a 401 without the signal keeps the
// sentence that names both causes.
//
// Which 401 names the credential is [gitlabclient.UnauthorizedNamesCredential]'s
// to say, and not this file's. The HTTP pool reads the same rule to decide
// whether a refused call ends the caller's credential at once, so a copy here
// could describe a permission refusal to the model while the pool treats the
// same answer as a revoked token, or the reverse.
//
// A 405 that refuses a moved project's old path says more as well
// ([IsMovedProjectRefusal]): it is described as that, naming project.get and
// the retry with the ID, since the status sentence sent a model to look at the
// state of what the call was about. Every other 405 keeps that sentence.
func classifyGitLabResponse(glErr *gl.ErrorResponse, status int) string {
	if status == http.StatusUnauthorized && gitlabclient.UnauthorizedNamesCredential(answeredRequest(glErr), glErr.Body) {
		return rejectedTokenDescription()
	}
	if isMovedProjectRefusal(glErr) {
		return movedProjectDescription
	}
	return ClassifyHTTPStatus(status)
}

// answeredRequest returns the request GitLab answered, or nil for an error that
// carries no response. client-go builds none with a 401, since only its 404
// sentinel lacks a response, so the nil is for an error built by hand.
func answeredRequest(glErr *gl.ErrorResponse) *http.Request {
	if glErr.Response == nil {
		return nil
	}
	return glErr.Response.Request
}

// unauthorizedDescription is what a 401 means when nothing but its status is
// known.
//
// GitLab answers 401 for two different things. Its API guard answers it for a
// credential it cannot use, and at a family of routes GitLab's API helper
// unauthorized! answers it for a valid credential that lacks a permission: approving a merge
// request the caller opened where author approval is prevented, merging
// without push access, reading remote mirrors or access tokens without the
// role. The status cannot tell the two apart, so the one sentence true of
// every 401 names both and ends with the test a reader can run to tell which
// applies. It opens with
// "unauthorized" rather than "authentication failed", because for the second
// cause authentication succeeded, and a model told otherwise checked the
// credential, found nothing wrong with it and stopped. The credential is
// named by [credentialInUse].
func unauthorizedDescription() string {
	return "unauthorized: either " + credentialInUse() + " is invalid or expired, or it is valid and lacks a permission this action needs, since some GitLab endpoints answer a missing permission with 401 rather than 403. If the token works for other calls, treat this as a permission refusal"
}

// rejectedTokenDescription is what a 401 means when GitLab said the credential
// itself was the problem, which [gitlabclient.UnauthorizedNamesCredential]
// decides. The credential is named by [credentialInUse].
//
// The scope is named because the GraphQL endpoint authenticates a token only
// when it carries api or read_api, and answers one without either with the
// same 401 "Invalid token" as an expired one (request_authenticator.rb looks
// the user up with those scopes and treats the scope error as no user). Over
// REST the same token is answered 403 insufficient_scope, which the 403
// description names as a missing scope, so leaving the scope out here would
// have the two surfaces describe one cause two ways. Replacing the token is the
// remedy for all four causes.
func rejectedTokenDescription() string {
	return "authentication failed: GitLab rejected " + credentialInUse() + " itself as invalid, expired, revoked or without the api or read_api scope, so renew or replace it"
}

// credentialInUse names the credential a 401 is about, by the transport this
// process serves (issue 1333).
//
// A stdio process authenticates every call with the token it was started with,
// from GITLAB_TOKEN. Over HTTP each request brings its own, in a PRIVATE-TOKEN
// header or as an Authorization bearer token (the OAuth access token in oauth
// mode), and GITLAB_TOKEN is a setting of a process that caller cannot see:
// naming it after a token was revoked mid-session sent a model to fix a
// variable it has no access to. The transport is the one
// [SetLocalFilesystemAccess] records, which the server settles from the
// transport it actually serves before any handler runs.
func credentialInUse() string {
	if localFilesystemAllowed.Load() {
		return "the token (GITLAB_TOKEN)"
	}
	return "the token this request presented (its PRIVATE-TOKEN or Authorization header)"
}

// httpStatusDescriptions maps HTTP status codes to semantic descriptions. A
// 401 is not among them: its sentence names the credential, which depends on
// the transport, so [ClassifyHTTPStatus] builds it when it is asked for.
var httpStatusDescriptions = map[int]string{
	400: "bad request: check your input parameters",
	403: "access denied: your token lacks the required permissions. This can mean: (1) missing API scope on the token, (2) insufficient project role (some operations require Maintainer or Owner), or (3) the feature is restricted by instance admin settings",
	404: "not found: the requested resource does not exist, you lack access, or the feature requires a higher GitLab tier. Verify the ID/path is correct",
	405: "method not allowed: the action cannot be performed on this resource in its current state",
	409: "conflict: the resource already exists or there is a state conflict",
	422: "validation failed: GitLab rejected the request due to invalid data",
	429: "rate limited: too many requests, please wait before retrying",
	500: "GitLab internal server error: the server encountered an unexpected condition",
	502: "GitLab is temporarily unavailable (bad gateway): try again shortly",
	503: "GitLab is under maintenance or overloaded (service unavailable): try again shortly",
}

// fineGrainedRefusalOf reports whether GitLab refused err's call under its
// fine-grained token rules, and which of its refusals it was.
//
// GitLab writes those refusals in one service (Authz::Tokens::
// AuthorizeGranularScopesService at v19.4.1-ee), which [gitlabclient.
// ParseGranularRefusal] reads, and they reach a handler three ways, each read
// here as GitLab wrote it and never searched for inside other text:
//
//   - Over REST, as a 403 whose body carries [gitlabclient.
//     GranularScopeRefusalCode] ([gitlabclient.PermissionRefusal]). The code
//     is the evidence, so a sentence this server cannot read is still a
//     refusal, described as one ([gitlabclient.GranularRefusalUnrecognized]).
//   - Over GraphQL, as the message of one errors[] entry of a mutation,
//     answered with HTTP 200: in [GraphQLTopLevelError]'s error, which every
//     handler of this repository that decodes the entries builds, and in
//     client-go's *gl.GraphQLResponseError, which its work item and saved
//     view services build. There "404 Not Found" is the service's too.
//   - Over GraphQL through client-go's achievement and scan profile services,
//     which join the entries' messages with "; " into an error of their own.
//     That error is the innermost of the chain, and each of its parts is read
//     whole; "404 Not Found" is not read there, since client-go's 404 sentinel
//     is that same text.
//
// The error from an undeclared GraphQL mutation (GitLab's generic "The
// resource that you are attempting to access does not exist or you don't have
// permission to perform this action") is none of these: GitLab answers every
// token with those words wherever a permission is missing, so only a reader
// that knows the action reaches such a mutation can say more, and this one
// does not.
func fineGrainedRefusalOf(err error) (gitlabclient.GranularRefusal, bool) {
	if glErr, ok := gitLabResponseOf(err); ok && answeredStatus(glErr) == http.StatusForbidden {
		if sentence, refused := gitlabclient.PermissionRefusal(glErr.Body); refused {
			return gitlabclient.ParseGranularRefusal(sentence), true
		}
	}
	for _, message := range graphQLErrorMessages(err) {
		if refusal := gitlabclient.ParseGraphQLGranularRefusal(message); refusal.Kind != gitlabclient.GranularRefusalUnrecognized {
			return refusal, true
		}
	}
	return joinedGraphQLRefusal(err)
}

// graphQLErrorMessages returns the messages of the GraphQL errors[] entries
// err carries whole: those [GraphQLTopLevelError] kept, then those client-go's
// *gl.GraphQLResponseError decoded.
func graphQLErrorMessages(err error) []string {
	var messages []string
	if topLevel, ok := errors.AsType[*topLevelGraphQLError](err); ok {
		messages = append(messages, topLevel.messages...)
	}
	if gqlErr, ok := errors.AsType[*gl.GraphQLResponseError](err); ok {
		for _, entry := range gqlErr.Errors.Errors {
			messages = append(messages, entry.Message)
		}
	}
	return messages
}

// joinedGraphQLRefusal reads the innermost error of err's chain as client-go's
// achievement and scan profile services build one from a response's errors[]
// entries, their messages joined with "; ", and reports the first part that is
// one of GitLab's fine-grained refusal sentences.
//
// A GitLab response is never read this way: its refusal is judged by its body.
func joinedGraphQLRefusal(err error) (gitlabclient.GranularRefusal, bool) {
	leaf := innermostError(err)
	if _, answered := errors.AsType[*gl.ErrorResponse](leaf); answered {
		return gitlabclient.GranularRefusal{}, false
	}
	for part := range strings.SplitSeq(recoveredErrorText(leaf), "; ") {
		if refusal := gitlabclient.ParseGranularRefusal(part); refusal.Kind != gitlabclient.GranularRefusalUnrecognized {
			return refusal, true
		}
	}
	return gitlabclient.GranularRefusal{}, false
}

// innermostError returns the last error of err's chain of single wraps: err
// itself when it wraps nothing.
//
// It recurses rather than loops so that a mistake in its one condition ends
// the run instead of hanging it: a condition that never lets go of a nil
// error exhausts the stack at once, where a loop would spin forever, which
// the mutation gate can only report as timed out.
func innermostError(err error) error {
	if next := errors.Unwrap(err); next != nil {
		return innermostError(next)
	}
	return err
}

// classicTokenWayOut is how every fine-grained refusal's description ends
// when a classic token can call what the fine-grained one could not. It is
// qualified for both of GitLab's enforcement forms: on GitLab.com a top-level
// group can refuse classic tokens under it, and on a self-managed instance
// enforcement blocks creating or rotating classic tokens after its date while
// existing ones keep working (doc/auth/tokens/fine_grained_access_tokens.md at
// v19.4.1-ee).
//
// It is one literal rather than a concatenation: a constant has no statement
// to cover, so the mutation gate reports every operator of a concatenation as
// a mutant nothing can reach.
const classicTokenWayOut = "use a classic token with the api scope, or read_api for a read (an existing one, on an instance that no longer lets you create them), where the group does not refuse classic tokens"

// describeFineGrainedRefusal is what [ClassifyError] says about a refusal
// [fineGrainedRefusalOf] found: which refusal it is and the way out of each,
// which differ. The way out of a missing permission is a new token, since a
// token's grant cannot be changed after it is created, and the description
// says that a classic token is refused the same way under a group that
// requires fine-grained tokens, because this layer does not know which kind
// of token the call carried.
//
// What it quotes of GitLab's sentence is bounded: the two labels by
// [gitlabclient.ParseGranularRefusal], and the permission list as a GitLab
// message is ([boundedGitLabMessage]), since both are the instance's text.
func describeFineGrainedRefusal(refusal gitlabclient.GranularRefusal) string {
	switch refusal.Kind {
	case gitlabclient.GranularRefusalMissingPermissions:
		return describeMissingPermissions(refusal)
	case gitlabclient.GranularRefusalUnsupported:
		return "access denied: GitLab declares no fine-grained permission for this operation, so no fine-grained " +
			refusal.TokenType + " can call it on this instance. Instead, " + classicTokenWayOut
	case gitlabclient.GranularRefusalDisabled:
		return "access denied: fine-grained " + refusal.TokenType + " are not enabled for this token's user on this instance " +
			"(GitLab's granular_personal_access_tokens feature flag), so GitLab refuses every call the token makes. Instead, " +
			classicTokenWayOut + ", or ask the instance's administrator to enable them"
	case gitlabclient.GranularRefusalNotFound:
		return "not found: GitLab could not find what this call names, or the token may not see it: a fine-grained token " +
			"sees only the projects and groups its grant covers, and GitLab answers one outside it the same way. " +
			"Verify the ID or path, and that the token's grant covers its project or group"
	default:
		return "access denied: GitLab refused this call under its fine-grained token rules (insufficient_granular_scope), " +
			"in words this server does not recognize, which follow. A token's grant cannot be changed after it is created, " +
			"so a permission it lacks needs a new token that grants it, or " + classicTokenWayOut
	}
}

// describeMissingPermissions is what [describeFineGrainedRefusal] says about
// GitLab's missing-permissions sentence.
//
// GitLab answers that one sentence for three causes it does not tell apart at
// a project or a group: a grant that does not hold the permission, a grant
// that holds it only for other projects or groups, and a token whose user is
// not a member of the project or group the call targets, which no grant
// reaches past (boundary_policy.rb enables a granted permission only for a
// member). The description names all three there, since saying the token
// was not granted the permission sent a reader holding it for another project
// to create a second token that failed the same way (issue 1336). A
// permission at the user or instance boundary is not held per project or
// group, so there the grant either holds it or it does not.
func describeMissingPermissions(refusal gitlabclient.GranularRefusal) string {
	noun, pronoun := "permission", "it"
	if len(refusal.Permissions) > 1 {
		noun, pronoun = "permissions", "them"
	}
	list := "[" + boundedGitLabMessage(strings.Join(refusal.Permissions, ", ")) + "]"
	causes, grant := "The grant does not hold "+pronoun+".", "holds "+pronoun
	if refusal.Boundary == "project" || refusal.Boundary == "group" {
		causes = "Either the grant does not hold " + pronoun + ", or it holds " + pronoun +
			" only for other projects or groups, or the token's user is not a member of this " + refusal.Boundary +
			", and a grant reaches only the projects and groups its user is a member of."
		grant = "names this " + refusal.Boundary + ", or a group above it, with " + pronoun + ", for a user who is a member there"
	}
	return "access denied: this call needs the fine-grained " + refusal.Boundary + " " + noun + " " + list +
		", which GitLab did not find in the token's grant for the " + refusal.Boundary + " this call targets. " + causes +
		" A token's grant cannot be changed after it is created, so create a fine-grained " + refusal.TokenType +
		" whose grant " + grant + ", or " + classicTokenWayOut +
		". A classic token refused this way is under a group that requires fine-grained tokens, where only a fine-grained token that grants " +
		pronoun + " will do"
}

// ClassifyHTTPStatus returns a semantic description for common HTTP status codes.
// It describes the status alone, so a 401 gets the sentence true of both of its
// causes; [ClassifyError], which holds the whole response, can say which one.
func ClassifyHTTPStatus(code int) string {
	if code == http.StatusUnauthorized {
		return unauthorizedDescription()
	}
	if desc, ok := httpStatusDescriptions[code]; ok {
		return desc
	}
	return fmt.Sprintf("GitLab returned HTTP %d", code)
}

// isConnectionRefused checks for ECONNREFUSED at any depth in the error chain.
func isConnectionRefused(err error) bool {
	if opErr, ok := errors.AsType[*net.OpError](err); ok {
		if errors.Is(opErr.Err, syscall.ECONNREFUSED) {
			return true
		}
	}
	return ContainsAny(err, "connection refused", "connectex:")
}

// isDNSError checks for DNS resolution failures.
func isDNSError(err error) bool {
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr)
}

// isTimeout checks for context deadline or network timeout errors.
func isTimeout(err error) bool {
	type timeouter interface{ Timeout() bool }
	var t timeouter
	return errors.As(err, &t) && t.Timeout()
}

// isTLSError detects TLS handshake failures from error message patterns.
func isTLSError(err error) bool {
	return ContainsAny(err, "tls:", "certificate", "x509:")
}

// ContainsAny returns true if err.Error() contains any of the substrings.
func ContainsAny(err error, substrs ...string) bool {
	msg := strings.ToLower(err.Error())
	for _, s := range substrs {
		if strings.Contains(msg, strings.ToLower(s)) {
			return true
		}
	}
	return false
}

// DetailedError represents a rich, structured error with domain context for
// diagnostic output. It extends ToolError with additional fields useful for
// automated issue creation and Markdown error reporting.
type DetailedError struct {
	Domain       string `json:"domain"`
	Action       string `json:"action"`
	Message      string `json:"message"`
	Details      string `json:"details,omitempty"`
	GitLabStatus int    `json:"gitlab_status,omitempty"`
	RequestID    string `json:"request_id,omitempty"`
}

// Error returns a concise representation: "domain/action: message".
func (e *DetailedError) Error() string {
	base := fmt.Sprintf("%s/%s: %s", e.Domain, e.Action, e.Message)
	if e.GitLabStatus > 0 {
		return fmt.Sprintf("%s (HTTP %d)", base, e.GitLabStatus)
	}
	return base
}

// Markdown renders the error as a card suitable for an MCP tool result, with
// every field the error carries as a row. The domain and action are the
// handler's own, compiled in; the message and the details carry GitLab's
// words, and the card escapes them on their rows, where they used to be
// written raw on four consecutive bullet-less lines that rendered as one
// run-on paragraph. The request ID is a code span, so a reader can copy it.
//
// The status row carries the code and its reason phrase and no reading of
// them, because the message already is the reading of the whole response. A
// second classification of the status alone used to sit beside it, and for a
// 401 the two disagreed on one card: the message said GitLab had rejected the
// token itself, and two rows down the status said the token might be fine and
// the refusal a missing permission.
func (e *DetailedError) Markdown() string {
	var b strings.Builder
	c := NewCard(&b, EmojiCross+" Error: "+e.Domain+"/"+e.Action)
	c.Field("Message", e.Message)
	if e.GitLabStatus > 0 {
		c.Field("HTTP Status", httpStatusLine(e.GitLabStatus))
	}
	c.Field("Details", e.Details)
	c.Code("Request ID", e.RequestID)
	return b.String()
}

// httpStatusLine renders a status as its code followed by the reason phrase
// net/http knows it by, and as the bare code for one it does not know.
func httpStatusLine(code int) string {
	if text := http.StatusText(code); text != "" {
		return strconv.Itoa(code) + " " + text
	}
	return strconv.Itoa(code)
}

// NewDetailedError creates a DetailedError from a GitLab API error, extracting
// HTTP status and request ID when available.
func NewDetailedError(domain, action string, err error) *DetailedError {
	de := &DetailedError{
		Domain:  domain,
		Action:  action,
		Message: ClassifyError(err),
	}

	// Sanitized for the same reason the wrappers are: Details is rendered into
	// the Markdown of an error result, which is model-facing text, so it carries
	// the request line and status plus GitLab's own message when the body
	// actually parsed as one, and never the body itself. sanitize never
	// renders the two client-go errors whose Error method dereferences a nil
	// pointer ([unrenderableText]); the recovery is for any other Error method
	// that panics, whose Details are then GitLab's message alone.
	func() {
		defer func() { _ = recover() }()
		de.Details = sanitize(err).Error()
	}()
	if msg := ExtractGitLabMessage(err); msg != "" {
		if de.Details == "" {
			de.Details = msg
		} else {
			de.Details += " (" + msg + ")"
		}
	}

	// The request ID is stored as GitLab sent it: the JSON field carries the
	// value, and the card escapes it where it renders. The response is found
	// the way ClassifyError finds it, so a GraphQL refusal carries its status
	// and request ID too, although client-go wraps it in a type that does not
	// unwrap to the response. A 404 carries its status and no request ID,
	// because client-go's ErrNotFound sentinel carries no response to read
	// one from.
	if glErr, ok := gitLabResponseOf(err); ok {
		de.GitLabStatus = answeredStatus(glErr)
		if glErr.Response != nil {
			de.RequestID = glErr.Response.Header.Get("X-Request-Id")
		}
	}

	return de
}

// ErrFieldRequired returns a validation error indicating that a required field
// is missing or empty. It produces the message "<field> is required", which is
// the standard validation pattern used across all tool handlers.
func ErrFieldRequired(field string) error {
	return fmt.Errorf("%s is required", field)
}

// ErrRequiredInt64 returns a formatted error when a required int64 field is
// missing or has its zero value. This catches silent deserialization failures
// in meta-tool dispatch, where a misnamed JSON parameter (e.g. "mr_iid"
// instead of "merge_request_iid") is silently ignored and the field defaults to 0.
func ErrRequiredInt64(operation, field string) error {
	return fmt.Errorf("%s: %s is required (must be > 0). Ensure you use the exact parameter name '%s' as documented in the tool description", operation, field, field)
}

// ErrRequiredString returns a formatted error when a required string field is
// missing or empty. Like ErrRequiredInt64, this guides LLMs to use the exact
// parameter name when silent deserialization failures occur.
func ErrRequiredString(operation, field string) error {
	return fmt.Errorf("%s: %s is required (must be non-empty). Ensure you use the exact parameter name '%s' as documented in the tool description", operation, field, field)
}

// RequireProjectItem refuses, under operation, what a handler acting on one
// item of a project is handed when it names none: a context that has already
// ended, no project_id, or no positive id under the parameter field names. It
// sends nothing. The issue and snippet discussion handlers each start with
// these three checks, in this order and in these words.
func RequireProjectItem(ctx context.Context, operation string, projectID StringOrInt, field string, id int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if projectID == "" {
		return fmt.Errorf("%s: project_id is required", operation)
	}
	if id <= 0 {
		return ErrRequiredInt64(operation, field)
	}
	return nil
}

// ErrInvalidEnum returns a validation error indicating that a field value
// is not one of the allowed options. The error message lists the valid values
// to guide LLMs toward correct parameter usage.
func ErrInvalidEnum(field, value string, validValues []string) error {
	return fmt.Errorf("invalid %s %q, must be one of: %s", field, value, strings.Join(validValues, ", "))
}

// IsHTTPStatus reports whether GitLab answered err with the given HTTP status
// code, over REST or over GraphQL. Useful for handling specific API responses
// like 404 (feature not available on CE) or 403 (insufficient permissions).
//
// The status is read the way [ClassifyError] reads it, so the two never
// disagree about one error: a GraphQL refusal is looked through, and a 404
// is recognized by client-go's sentinel, which carries no response, unless
// the error is a GraphQL refusal that matches the sentinel only for
// compatibility and was answered with HTTP 200.
func IsHTTPStatus(err error, code int) bool {
	if code == http.StatusNotFound && matchesNotFoundSentinel(err) {
		return true
	}
	glErr, ok := gitLabResponseOf(err)
	return ok && answeredStatus(glErr) == code
}

// IsPermissionRefusal reports whether GitLab answered err with a refusal that
// can be a valid credential lacking a permission: a REST 401 or 403 whose body
// carries no RFC 6750 error code and does not refuse the account itself, which
// [gitlabclient.RefusalMayBePermission] decides. It is what a handler keys a
// hint naming a role, a license or an owner on, where [IsHTTPStatus] with 403
// used to be.
//
// The 401 is the reason it exists. At a family of REST routes (the ones this
// server serves are listed in permission401Routes, internal/tools), GitLab
// refuses a missing permission with 401, so a hint scoped to 403 was never shown there. A hint scoped to 401
// alone is wrong the other way: [ClassifyError] describes a 401 that GitLab
// said was about the credential as the token itself being refused, and a role
// suggestion after that verdict contradicts it. This predicate is false for
// those answers, for every other 401 or 403 the API guard writes a code on
// (a DPoP refusal or a restricted language server client, which ClassifyError
// does not describe as the token being refused, are among them), for its 403
// about a missing token scope, and for its 403 refusing an account the API
// will not serve (blocked, deactivated, the Terms of Service not accepted and
// the like), so the hint follows only a description that leaves a permission
// refusal open. [gitlabclient.RefusalMayBePermission] holds the full rule.
//
// A handler whose route answers a 403 that means something else, a license or
// an archived project rather than a role, pairs it with IsHTTPStatus to tell
// the two apart. The 403 is kept here because it is what these routes would
// answer if GitLab stopped answering a missing permission with 401 there, and
// then a handler that keys one hint on this predicate alone needs no change. The handlers that pair it with a
// status do, since each reads the status as the cause: the security settings
// routes, the three external status check merge request routes and the
// create and the delete of a project's status check, the fork link and the
// merge train add. Those are the ones to revisit when that 401 goes.
func IsPermissionRefusal(err error) bool {
	glErr, ok := gitLabResponseOf(err)
	return ok && gitlabclient.RefusalMayBePermission(answeredStatus(glErr), answeredRequest(glErr), glErr.Body)
}

// IsNotFound reports whether err represents a 404 Not Found, either via a
// structured GitLab ErrorResponse status code or via a plain-text error
// message from client-go (which may contain "404 Not Found" as text).
func IsNotFound(err error) bool {
	if err == nil {
		return false
	}
	if IsHTTPStatus(err, http.StatusNotFound) {
		return true
	}
	return ContainsAny(err, "404 Not Found")
}

// unparsedBodyPrefix is what client-go puts in ErrorResponse.Message when the
// upstream body is not JSON it recognizes: the prefix, then the whole body.
//
// The body is whatever answered between this server and GitLab. On a pinned
// deployment that is still not necessarily GitLab — an nginx 502, a WAF block
// page, a captive portal — and those carry internal hostnames, request
// identifiers and the operator's own error detail. None of it is a message for
// a model to read, and none of it should be in a tenant's context or in the
// server's logs, so a message wearing this prefix is dropped rather than
// truncated.
const unparsedBodyPrefix = "failed to parse unknown error format:"

// gitLabErrorBodyKeys is the whole of GitLab's documented API error body: a
// "message", an "error", and the "error_description" the OAuth endpoints add
// beside it.
var gitLabErrorBodyKeys = map[string]bool{"message": true, "error": true, "error_description": true}

// workhorseQueryRefusalCodes are the codes POST /orbit/query writes beside a
// message when it refuses a query for a fault in the query or the request
// itself: the query did not compile against the DSL or the ontology, a value in
// it was not one the route takes, or the request was otherwise invalid. These
// are the codes a caller can correct, so their messages are reflected; the
// others the route writes, which describe the service rather than the request
// (execution_error, internal_error, timeout, quota_exhausted), are not.
//
// The route moved from Workhorse to Rails (ee/lib/api/orbit/data.rb), which
// answers invalid_request beside the compile_error and validation_error
// Workhorse wrote in the same {code, message} shape; the name is kept because
// the shape and the match are unchanged.
var workhorseQueryRefusalCodes = map[string]bool{"compile_error": true, "validation_error": true, "invalid_request": true}

// orbitQueryPath is the path of the Orbit query, POST /api/v4/orbit/query,
// the one route whose answer is reflected here in [isWorkhorseQueryRefusal]'s
// shape. It is matched as a suffix, so an instance served under a relative URL
// root (https://host/gitlab/api/v4/orbit/query) is matched too, while a named
// query (POST /api/v4/orbit/query/:name), which Workhorse answers the same
// way, is not: internal/tools/orbit reads its refusal itself, for its route
// alone, and bounds it with [BoundedGitLabMessage].
const orbitQueryPath = "/api/v4/orbit/query"

// gitLabAuthoredMessage returns the response message when the body it was
// parsed from is GitLab's own error shape, and the empty string otherwise.
//
// [unparsedBodyPrefix] only catches an interloper whose body is not JSON.
// An API gateway, a JSON-speaking WAF or an ingress error page answers in JSON
// too, and client-go flattens any object into Message, so a body like
// {"error":"upstream timeout","upstream":"gitlab-web-03.internal:8181"} was
// reflected as though GitLab had written it. GitLab's own error body carries
// nothing but the keys above, so a top-level key outside that set is the
// evidence that something else composed the body; the status and the
// classification still describe what happened.
//
// The one other shape GitLab writes that is reflected here is Workhorse's
// refusal of an Orbit query, and only on the Orbit query route
// ([isWorkhorseQueryRefusal]): it is the only account of what was wrong with
// the query, and a model that is not told cannot correct it. The two others
// that reach a caller, a named Orbit query's refusal and the billing group
// Orbit asks for, are read by internal/tools/orbit for their own routes and
// rendered by [BoundedGitLabMessage].
//
// A response with no body at all is trusted, because client-go fills Message
// and Body together: an ErrorResponse carrying a message and no body was
// composed by something other than CheckResponse.
func gitLabAuthoredMessage(glErr *gl.ErrorResponse) string {
	if len(glErr.Body) == 0 {
		return glErr.Message
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(glErr.Body, &body); err != nil {
		return ""
	}
	if isWorkhorseQueryRefusal(answeredRequest(glErr), body) {
		return glErr.Message
	}
	named := false
	for key := range body {
		if !gitLabErrorBodyKeys[key] {
			return ""
		}
		if key != "error_description" {
			named = true
		}
	}
	if !named {
		return ""
	}
	return glErr.Message
}

// isWorkhorseQueryRefusal reports whether body, answered to req, is
// Workhorse's refusal of an Orbit query a caller can correct:
// queryErrorResponse in workhorse/internal/orbit/sendquery.go, which is
// exactly a string code and a string message when its reason is empty, as it
// is for every code [workhorseQueryRefusalCodes] holds. GitLab.com answers
// {"code":"compile_error","message":"schema violation: ..."} to a query the
// DSL refuses, and client-go renders it as "{code: compile_error}, {message:
// schema violation: ...}", which is what a caller is shown.
//
// The match is on the request as well as on the body: the request has to be
// the Orbit query, POST [orbitQueryPath], the one route this package knows to
// be refused by Workhorse in this shape. A JSON-speaking gateway or WAF
// that happened to answer another route with the same two keys would otherwise
// have its message reflected, which is the case [gitLabAuthoredMessage]
// exists to withhold. A request that cannot be read, as in an error built by
// hand, is not the Orbit query. On the body, the match is on the whole shape
// and on the code's value, so a body that carries anything else, or a code
// describing the service rather than the query, is judged by the rule every
// other body is.
func isWorkhorseQueryRefusal(req *http.Request, body map[string]json.RawMessage) bool {
	if req == nil || req.URL == nil || req.Method != http.MethodPost || !strings.HasSuffix(req.URL.EscapedPath(), orbitQueryPath) {
		return false
	}
	if len(body) != 2 {
		return false
	}
	// encoding/json decodes a JSON null into a string as the empty string,
	// without an error, so the message is decoded through a pointer: a null
	// one is left nil and is not the string the shape names.
	var code string
	var message *string
	if json.Unmarshal(body["code"], &code) != nil || json.Unmarshal(body["message"], &message) != nil {
		return false
	}
	return message != nil && workhorseQueryRefusalCodes[code]
}

// ExtractGitLabMessage extracts the specific error message from the GitLab
// response err carries, found over REST and GraphQL alike by
// [gitLabResponseOf]. Returns empty string if not found, if the
// message only repeats the HTTP status text (e.g. "405 Method Not Allowed"), or
// if it is an unparsed upstream response body rather than a GitLab message.
//
// The unparsed-body drop belongs to [boundedGitLabMessage], which every path out
// of here returns through, so it is not tested a second time on the way in: a
// copy of that test could only agree with the one below it.
//
// What survives is flattened onto one line and truncated to
// [maxGitLabMessageLen] bytes. GitLab's messages routinely quote input an
// attacker chose (a branch name, a path, a title), so the span has to stay a
// span: with its newlines intact it could add structure to the error text a
// model reads.
func ExtractGitLabMessage(err error) string {
	glErr, ok := gitLabResponseOf(err)
	if !ok {
		return ""
	}
	msg := gitLabAuthoredMessage(glErr)
	if msg == "" {
		return ""
	}
	// Filter out messages that are just the HTTP status text — they add no information
	// beyond what ClassifyHTTPStatus already provides. The status is read the
	// way the classifier reads it, because client-go's ErrNotFound sentinel
	// carries its status and no response: reading the response alone let the
	// sentinel's own "Not Found" through, so every 404 a mutating wrapper
	// described ended with it in parentheses. The status text without its code
	// restates the status as much as the pair does, which is what the sentinel
	// carries.
	if status := answeredStatus(glErr); status != 0 {
		statusText := strconv.Itoa(status)
		normalized := strings.TrimSpace(msg)
		if normalized == statusText || strings.HasPrefix(normalized, statusText+" ") ||
			strings.EqualFold(normalized, http.StatusText(status)) {
			return ""
		}
		// Also filter wrapped status messages like "{message: 405 Method Not Allowed}"
		if strings.Contains(normalized, statusText+" ") && !strings.ContainsAny(normalized, "[]") {
			inner := normalized
			inner = strings.TrimPrefix(inner, "{message: ")
			inner = strings.TrimSuffix(inner, "}")
			inner = strings.TrimSpace(inner)
			if strings.HasPrefix(inner, statusText+" ") {
				return ""
			}
		}
	}
	return boundedGitLabMessage(msg)
}

// maxGitLabMessageLen caps how much of GitLab's own message is reflected, in
// bytes: one REST message, and the list of a GraphQL refusal's messages taken
// as one. Register row RQB-010 declares this constant as one of its
// enforcement sites; the register holds no copy of the value, which lives
// here alone.
//
// It is sized by the longest refusal GitLab is known to write for a mistake a
// caller can correct: an Orbit query naming a relationship type the ontology
// does not hold is refused with every type it does hold, 60 names and 854
// bytes as client-go renders the body (GitLab.com, Orbit 0.137.0, read
// 2026-10-05). At the 300 bytes this bound used to be, that list was cut
// after its seventeenth name, so the one a query most often needs,
// IN_PROJECT, never reached the model. A schema violation also quotes the
// part of the caller's query it refuses before it says where that part is,
// which is why the bound is more than twice the longest list rather than
// just above it.
const maxGitLabMessageLen = 2048

// BoundedGitLabMessage renders text a handler read out of GitLab's answer
// itself the way every reflected message is rendered, on one line, without
// control characters and capped at [maxGitLabMessageLen]. It is for a refusal
// [ExtractGitLabMessage] does not reflect because its body is not GitLab's
// error shape, which the handler recognizes by the route and the exact shape
// GitLab answers there.
func BoundedGitLabMessage(text string) string {
	return boundedGitLabMessage(text)
}

// boundedGitLabMessage renders ErrorResponse.Message for a reader: an unparsed
// upstream body is dropped entirely, what remains is flattened onto one line
// and capped. It is the only path by which any part of an upstream response
// body reaches a model or a log line, and it is taken twice for a GraphQL
// refusal: once for the message client-go parsed out of the body, and once
// for the list of that body's errors[].message values, which client-go's
// *gl.GraphQLResponseError appends after the response's own rendering and
// which [boundedGraphQLMessages] caps as a whole at the same length.
func boundedGitLabMessage(msg string) string {
	if msg == "" || strings.HasPrefix(strings.TrimSpace(msg), unparsedBodyPrefix) {
		return ""
	}
	msg = flattenErrorText(msg)
	if len(msg) > maxGitLabMessageLen {
		msg = strings.ToValidUTF8(msg[:maxGitLabMessageLen], "") + "..."
	}
	return msg
}

// flattenErrorText renders error text as a single line with no control
// characters: runs of whitespace collapse to one space, and everything else in
// the C0 and C1 ranges is dropped.
func flattenErrorText(s string) string {
	return strings.Join(strings.Fields(StripControlBytes(s)), " ")
}

// sanitizedCauseError is an error that renders a bounded, control-free summary of
// the error it wraps while leaving the original reachable through
// [errors.As] and [errors.Is].
//
// It exists because the %w verb renders as well as wraps. Every tool error in
// this package ends with the cause, and for a GitLab failure that cause is
// *gl.ErrorResponse, whose Error() appends Message — which, for a body
// client-go could not parse, is the entire body. So the raw upstream bytes
// arrived in the text a model reads and in the slog "tool call failed" line,
// uncapped, even though ExtractGitLabMessage was capping its own copy of them
// a few lines earlier.
type sanitizedCauseError struct {
	text  string
	cause error
}

// Error returns the sanitized rendering.
func (e *sanitizedCauseError) Error() string { return e.text }

// Unwrap returns the original error, so status checks and sentinel comparisons
// behave exactly as they did before the wrapper existed.
func (e *sanitizedCauseError) Unwrap() error { return e.cause }

// sanitize returns err with a rendering that reflects no upstream response
// body.
//
// The GitLab response's own rendering is swapped for the bounded one inside the
// text rather than replacing the text wholesale, because the handlers wrap
// before they hand the error over — "could not read .gitmodules from project
// 42: %w" — and that context is the useful half of the message. Only the
// dangerous substring changes. If the swap does not land, which would mean a
// wrapper rendered the cause some way other than %w or %v, the safe rendering
// replaces the lot rather than letting the body through.
//
// A GraphQL refusal is found through its wrapper like any other response
// ([gitLabResponseOf]), and it is the wrapper's rendering that is swapped,
// because it carries more than the response's: client-go's
// *gl.GraphQLResponseError renders the response and then appends
// " (GraphQL errors: ...)" with every errors[].message of the body verbatim.
// Swapping the response's rendering alone left that list in the text,
// uncapped, and judged for authorship by nothing. The safe rendering of the
// wrapper is the response's followed by [boundedGraphQLMessages], and a
// message the bounded list does not carry whole counts as one that may not be
// reflected, so the fallback above covers it too. A refusal GitLab answered
// with HTTP 200 carries no response at all, and its list is bounded the same
// way by [swapAnsweredGraphQLRefusal].
//
// A chain holding one of the two client-go errors whose rendering
// dereferences a nil pointer ([unrenderableText]) is not rendered at all, so
// the handler's context, which only its rendering carries, is lost with it:
// the bounded rendering built from that error's fields is the whole text, and
// it is returned wrapped even when nothing else changed, because a caller
// that wraps the result with %w renders it at once.
func sanitize(err error) error {
	if err == nil {
		return nil
	}
	if text, unrenderable := unrenderableText(err); unrenderable {
		return &sanitizedCauseError{text: flattenErrorText(text), cause: err}
	}
	original := renderRecovering(err)
	text := original
	if glErr, ok := gitLabResponseOf(err); ok {
		text = swapGitLabResponse(text, err, glErr)
	} else if gqlErr, refused := errors.AsType[*gl.GraphQLResponseError](err); refused {
		text = swapAnsweredGraphQLRefusal(text, gqlErr)
	}
	text = replaceUnboundRendering(text, err)
	text = flattenErrorText(text)
	if text == original {
		return err
	}
	return &sanitizedCauseError{text: text, cause: err}
}

// swapGitLabResponse replaces the rendering of glErr inside text with its
// bounded one, and returns the bounded one alone when a message that may not
// be reflected is still in the text afterwards. err is the chain glErr was
// found in, read again for the GraphQL wrapper whose rendering embeds it.
//
// client-go's own rendering is the one swapped out, and when it cannot be had,
// because an Error method in the chain panicked, the text is left as it is:
// the rendering fmt made of that panic carries nothing of the body.
func swapGitLabResponse(text string, err error, glErr *gl.ErrorResponse) string {
	safe := describeGitLabResponse(glErr)
	raw := recoveredErrorText(glErr)
	unsafe := []string{unreflectableMessage(glErr)}
	if gqlErr, ok := errors.AsType[*gl.GraphQLResponseError](err); ok {
		listed, withheld := boundedGraphQLMessages(gqlErr, graphQLAuthored(glErr))
		safe += listed
		raw = recoveredErrorText(gqlErr)
		unsafe = append(unsafe, withheld...)
	}
	if raw == "" || raw == safe {
		return text
	}
	text = strings.ReplaceAll(text, raw, safe)
	for _, message := range unsafe {
		if message != "" && strings.Contains(text, message) {
			return safe
		}
	}
	return text
}

// swapAnsweredGraphQLRefusal replaces the rendering of gqlErr inside text with
// its bounded one, for a GraphQL refusal that carries no response, and returns
// the bounded one alone when a message the bounded list does not carry whole
// is still in the text afterwards.
//
// That is how client-go hands over a refusal GitLab answered with HTTP 200:
// the top-level errors of a body it decoded into the method's own result, and
// an Err of its own words ("mutation.securityCategoryUpdate failed") with no
// response, so [gitLabResponseOf] finds none and [swapGitLabResponse] never
// saw the list. The body answered 200 and decoded as the method's GraphQL
// result, so its messages are GitLab's and are listed, bounded as one message
// the way a refusal answered with any other status is (issue 1784).
func swapAnsweredGraphQLRefusal(text string, gqlErr *gl.GraphQLResponseError) string {
	raw := recoveredErrorText(gqlErr)
	if raw == "" {
		return text
	}
	listed, withheld := boundedGraphQLMessages(gqlErr, true)
	safe := renderRecovering(gqlErr.Err) + listed
	if raw == safe {
		return text
	}
	text = strings.ReplaceAll(text, raw, safe)
	// boundedGraphQLMessages never withholds an empty message, since every
	// list carries one, so no entry here needs the guard swapGitLabResponse
	// gives the response's own message.
	for _, message := range withheld {
		if strings.Contains(text, message) {
			return safe
		}
	}
	return text
}

// graphQLNoMessages is what client-go's *gl.GraphQLResponseError appends when
// the body listed no errors: its own words, carrying nothing of the body.
const graphQLNoMessages = " (no additional error messages)"

// graphQLResponseKeys is the whole of a GraphQL response as the GraphQL
// specification defines one: "data", "errors" and "extensions". GitLab's
// GraphQL endpoint answers every refusal inside that shape, so a top-level key
// outside it is the evidence that something else composed the body, the same
// evidence [gitLabErrorBodyKeys] is for a REST one.
var graphQLResponseKeys = map[string]bool{"data": true, "errors": true, "extensions": true}

// boundedGraphQLMessages returns the suffix that replaces the one client-go's
// *gl.GraphQLResponseError appends after the response it wraps, and the
// messages of the body that suffix does not carry whole.
//
// The messages are joined the way client-go joins them and bounded as one
// list by [boundedGitLabMessage], so the most of them a reader sees is what it
// would see of a REST message. They are dropped altogether when the body
// carries a key a GraphQL response does not have, since GitLab did not compose
// that body, which authored says. A body that listed no errors keeps
// client-go's own words.
func boundedGraphQLMessages(gqlErr *gl.GraphQLResponseError, authored bool) (suffix string, withheld []string) {
	if len(gqlErr.Errors.Errors) == 0 {
		return graphQLNoMessages, nil
	}
	messages := make([]string, 0, len(gqlErr.Errors.Errors))
	for _, graphQLError := range gqlErr.Errors.Errors {
		messages = append(messages, graphQLError.Message)
	}
	listed := ""
	if authored {
		listed = boundedGitLabMessage(strings.Join(messages, ", "))
	}
	// An empty message is carried by any list, so it is never withheld, and
	// needs no test of its own to stay out of the fallback's way.
	for _, message := range messages {
		trimmed := strings.TrimSpace(message)
		if !strings.Contains(listed, flattenErrorText(trimmed)) {
			withheld = append(withheld, trimmed)
		}
	}
	if listed == "" {
		return "", withheld
	}
	return " (GraphQL errors: " + listed + ")", withheld
}

// graphQLAuthored reports whether the body a GraphQL refusal was decoded from
// is a GraphQL response and nothing else: a JSON object every top-level key of
// which is one [graphQLResponseKeys] names.
func graphQLAuthored(glErr *gl.ErrorResponse) bool {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(glErr.Body, &body); err != nil {
		return false
	}
	for key := range body {
		if !graphQLResponseKeys[key] {
			return false
		}
	}
	return true
}

// replaceUnboundRendering swaps the part of text that describes a request made
// through the credential-less client for the sentence that explains it.
//
// The unbound client refuses at the transport, so net/http hands back a
// *url.Error naming the synthetic host the shared catalog is registered
// against. To a model that reads as a DNS failure against a hostname that does
// not exist, for a request that never left this process.
//
// The four wrapping helpers answer this for themselves ([wrapUnattributed]) and
// forty-eight handlers do not reach them: they wrap their GitLab error with a
// plain fmt.Errorf, so their message carried the synthetic host and no
// explanation at all. Every action's error passes [SanitizeError] at its
// dispatcher, which is why the swap is made here too, and why those handlers
// need no change to stop sending anyone hunting for a DNS record.
//
// The substring is replaced rather than the whole text, for the reason
// [sanitize] gives: the handler's own context ("listing group service accounts")
// is the useful half. The fallback replaces the sentinel's own words, for a
// chain that never went through an HTTP round trip.
func replaceUnboundRendering(text string, err error) string {
	if !errors.Is(err, gitlabclient.ErrUnboundClient) {
		return text
	}
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		if raw := renderRecovering(urlErr); strings.Contains(text, raw) {
			return strings.ReplaceAll(text, raw, UnattributedRequestMessage)
		}
	}
	return strings.ReplaceAll(text, gitlabclient.ErrUnboundClient.Error(), UnattributedRequestMessage)
}

// renderRecovering renders an error the way fmt's %v would, and is the one
// way this file turns an error it did not build into text.
//
// It exists so that Error() is never called directly on such a value: fmt
// recovers a panic raised inside an Error method and renders a placeholder in
// its place, while a direct call would carry the panic up through the
// handler. url.Error.Error() delegates to whatever it wraps, and so does any
// wrapper a handler did not build with fmt, so a panic can reach here from
// anywhere in the chain of a handler's error. The parameter is typed any on
// purpose: it is what lets the call site read as a rendering rather than as
// a Sprintf that a linter would rewrite to the very call this avoids.
//
// The two shapes of client-go error whose rendering dereferences a nil
// pointer are not left to that recovery: [unrenderableText] finds them first,
// and the bounded rendering it builds from their fields is returned instead.
func renderRecovering(v any) string {
	if err, isErr := v.(error); isErr {
		if text, unrenderable := unrenderableText(err); unrenderable {
			return text
		}
	}
	return fmt.Sprint(v)
}

// unrenderableText reports whether rendering err would reach one of the two
// client-go errors whose Error method dereferences a nil pointer, and returns
// the bounded rendering built from their fields that stands in for it.
//
// The two are a *gl.ErrorResponse that carries a response without its request
// or the request's URL, which ErrorResponse.Error() reads without checking,
// and a *gl.GraphQLResponseError whose Err is nil, which
// GraphQLResponseError.Error() renders first. client-go builds neither: every
// response it records carries the request that was sent, and every GraphQL
// refusal the error that refused it. Only an error built by hand has one, and
// recovering the panic its rendering raises is not enough, because that
// panic begins as a nil dereference. On Windows a nil dereference is a
// hardware exception the runtime turns into a panic, and on a host whose
// processor saves AMX state the exception's context overruns the stack the
// runtime reserves for it, which kills the process instead
// (https://github.com/golang/go/issues/81238, issue 467). So the two are
// found by their fields and never rendered, and recovery stays the last
// resort for any other error whose rendering panics.
//
// The chain is followed through Unwrap returning one error or many, in the
// order [errors.As] walks it, and the first such error found decides. An As
// method of a wrapper is not consulted, since it answers for a target type
// rather than handing over the error it holds, so an error reachable only
// through one is left to the renderers' recovery. A GraphQL refusal around
// it carries its bounded list of messages after the rendering of what it
// wraps, as [swapGitLabResponse] renders one, judged for authorship by the
// response when there is one; a refusal with no error at all is its list
// alone. That includes a refusal with neither an error nor a message, which
// client-go would render without a fault, as "%!s(<nil>)" before its note
// that there are no messages: the note alone says the same without the
// formatting verb's complaint.
func unrenderableText(err error) (text string, unrenderable bool) {
	switch e := err.(type) { //nolint:errorlint // each error of the chain is judged by its own fields, and the cases below walk the chain through Unwrap as errors.As does
	case *gl.ErrorResponse:
		if e.Response != nil && (e.Response.Request == nil || e.Response.Request.URL == nil) {
			return describeGitLabResponse(e), true
		}
	case *gl.GraphQLResponseError:
		inner, innerUnrenderable := "", e.Err == nil
		if !innerUnrenderable {
			inner, innerUnrenderable = unrenderableText(e.Err)
		}
		if !innerUnrenderable {
			return "", false
		}
		glErr, answered := errors.AsType[*gl.ErrorResponse](e.Err)
		listed, _ := boundedGraphQLMessages(e, !answered || graphQLAuthored(glErr))
		return inner + listed, true
	case interface{ Unwrap() error }:
		return unrenderableText(e.Unwrap())
	case interface{ Unwrap() []error }:
		for _, next := range e.Unwrap() {
			if found, foundUnrenderable := unrenderableText(next); foundUnrenderable {
				return found, true
			}
		}
	}
	return "", false
}

// SanitizeError returns err with a rendering that reflects no upstream response
// body, leaving the chain intact for [errors.As] and [errors.Is].
//
// The four wrapping helpers in this file already do this to what they wrap, but
// a handler is free to wrap a client-go error itself with %w, and a good many
// do, so for those actions nothing between the handler and the SDK ever bounded
// the body. Calling this at the dispatchers, where every action's error passes
// on its way to the model and to the "tool call failed" log line, makes the
// wrapping helpers defense in depth rather than the only gate.
//
// The same holds for what a fine-grained refusal means, which the wrapping
// helpers say through [ClassifyError]: an error that carries one and reaches
// a dispatcher without that description, as a GraphQL refusal a handler
// returns straight from [GraphQLTopLevelError] does, gets it here.
func SanitizeError(err error) error { return describedFineGrainedRefusal(sanitize(err)) }

// describedFineGrainedRefusal returns err with the description
// [ClassifyError] gives a fine-grained refusal in front of its text, when err
// carries one ([fineGrainedRefusalOf]) and its text does not already say it.
// The text already says it when one of the wrapping helpers composed it, so
// no error is described twice. The chain is kept.
func describedFineGrainedRefusal(err error) error {
	if err == nil {
		return nil
	}
	refusal, refused := fineGrainedRefusalOf(err)
	if !refused {
		return err
	}
	description := describeFineGrainedRefusal(refusal)
	text := renderRecovering(err)
	if strings.Contains(text, description) {
		return err
	}
	return &sanitizedCauseError{text: description + ": " + text, cause: err}
}

// recoveredErrorText returns e.Error(), and the empty string when that call
// would dereference a nil pointer ([unrenderableText]) or panics. Unlike
// [renderRecovering] it renders no placeholder, because what it returns is
// looked for inside a text, and a placeholder is found nowhere. The two
// client-go shapes are refused before the call rather than recovered after
// it, for the reason [unrenderableText] gives; the recovery is the last resort
// for any other Error method that panics.
func recoveredErrorText(e error) (text string) {
	if _, unrenderable := unrenderableText(e); unrenderable {
		return ""
	}
	defer func() { _ = recover() }()
	return e.Error()
}

// unreflectableMessage returns the response message when no part of it may be
// reflected verbatim: an unparsed upstream body, a body GitLab did not compose,
// or one long enough that [boundedGitLabMessage] would have to cut it.
func unreflectableMessage(glErr *gl.ErrorResponse) string {
	msg := strings.TrimSpace(glErr.Message)
	if msg == "" {
		return ""
	}
	if gitLabAuthoredMessage(glErr) == "" {
		return msg
	}
	if boundedGitLabMessage(msg) == flattenErrorText(msg) {
		return ""
	}
	return msg
}

// describeGitLabResponse renders a GitLab error response the way client-go's
// own Error() does — request line, status, message — with the message put
// through [gitLabAuthoredMessage] and [boundedGitLabMessage] first. That is the
// whole difference: a body GitLab did not compose is dropped instead of being
// pasted in full, and a message it did is flattened and capped.
func describeGitLabResponse(glErr *gl.ErrorResponse) string {
	status := answeredStatus(glErr)
	msg := boundedGitLabMessage(gitLabAuthoredMessage(glErr))
	if glErr.Response == nil || glErr.Response.Request == nil || glErr.Response.Request.URL == nil {
		if msg == "" {
			return fmt.Sprintf("HTTP %d", status)
		}
		return fmt.Sprintf("%d %s", status, msg)
	}
	req := glErr.Response.Request
	path := req.URL.RawPath
	if path == "" {
		path = req.URL.Path
	}
	line := fmt.Sprintf("%s %s://%s%s: %d", req.Method, req.URL.Scheme, req.URL.Host, path, status)
	if msg == "" {
		return line
	}
	return line + " " + msg
}

// WrapErrWithMessage works like WrapErr but also includes the specific GitLab
// error message (from ErrorResponse.Message) when available. The composition
// is the operation, the classification, GitLab's message in parentheses, and
// the sanitized cause, which carries the request line, the status and that
// same message once more:
//
//	"fileCreate: bad request: check your input parameters ({message: A file with this name already exists}): POST https://gitlab.example.com/api/v4/projects/1/repository/files/README.md: 400 {message: A file with this name already exists}"
//
// Use WrapErrWithMessage for mutating operations where the specific GitLab
// error detail helps the LLM understand what went wrong. Use WrapErr for
// read-only operations where the generic classification suffices.
func WrapErrWithMessage(operation string, err error) error {
	if unattributed := wrapUnattributed(operation, err); unattributed != nil {
		return unattributed
	}
	if refused := wrapDestinationRefused(operation, err); refused != nil {
		return refused
	}
	if refused := wrapRequestPathRefused(operation, err); refused != nil {
		return refused
	}
	semantic := ClassifyError(err)
	glMsg := ExtractGitLabMessage(err)
	if glMsg != "" {
		return fmt.Errorf("%s: %s (%s): %w", operation, semantic, glMsg, sanitize(err))
	}
	return fmt.Errorf("%s: %s: %w", operation, semantic, sanitize(err))
}

// WrapErrWithHint works like WrapErrWithMessage but appends an actionable hint
// that tells the LLM what to do next, after the classification and GitLab's
// message and before the cause:
//
//	"branchDelete: conflict: the resource already exists or there is a state conflict ({message: Cannot delete: protected branch}). Suggestion: use branch.unprotect first, then retry deletion: DELETE https://gitlab.example.com/api/v4/projects/1/repository/branches/main: 409 {message: Cannot delete: protected branch}"
//
// The hint should be a concise suggestion starting with a verb (e.g., "use
// branch.list to verify the branch name"), and names an action by its
// canonical ID rather than by a tool name, which only one surface of three
// registers; cmd/audit_action_ids fails on one.
//
// The hint is left out where it cannot be right: for a request this server
// never sent or declined to send, and for a refusal of a fine-grained token's
// grant, whose description already says what is missing.
func WrapErrWithHint(operation string, err error, hint string) error {
	if unattributed := wrapUnattributed(operation, err); unattributed != nil {
		return unattributed
	}
	// The caller's hint is replaced rather than kept alongside, for the reason
	// [wrapUnattributed] drops one altogether: a handler's hint advises about
	// GitLab state ("check the job id"), and GitLab was never asked. The one
	// suggestion that can change this outcome is the flag.
	if refused := wrapDestinationRefused(operation, err); refused != nil {
		return refused
	}
	// A refused request path is replaced the same way: GitLab was not asked,
	// and the one suggestion that changes the outcome is the argument.
	if refused := wrapRequestPathRefused(operation, err); refused != nil {
		return refused
	}
	// A refusal under GitLab's fine-grained token rules drops the hint too,
	// and the composition is [WrapErrWithMessage]'s. What [ClassifyError]
	// says of it names what the token's grant lacks and the way out, which no
	// handler's hint knows: a hint is written for GitLab's ordinary refusal,
	// and one keyed on a 403, which this is, names a role, a license, an owner
	// or an administrator, so keeping it would tell a model that is missing as
	// well. [IsPermissionRefusal] is false for such a refusal, which keeps the
	// hints keyed on it away; this keeps away the ones keyed on the status or
	// on nothing.
	if _, refused := fineGrainedRefusalOf(err); refused {
		return WrapErrWithMessage(operation, err)
	}
	return hintedError(operation, err, hint)
}

// hintedError is the composition [WrapErrWithHint] produces, shared with
// [wrapDestinationRefused] and [wrapRequestPathRefused] so a refusal reads
// exactly like every other hinted error rather than like a second format that
// has to be kept in step by hand.
func hintedError(operation string, err error, hint string) error {
	semantic := ClassifyError(err)
	glMsg := ExtractGitLabMessage(err)
	if glMsg != "" {
		return fmt.Errorf("%s: %s (%s). Suggestion: %s: %w", operation, semantic, glMsg, hint, sanitize(err))
	}
	return fmt.Errorf("%s: %s. Suggestion: %s: %w", operation, semantic, hint, sanitize(err))
}

// WrapErrWithStatusHint returns WrapErrWithHint(operation, err, hint) when err
// matches the given HTTP status code, otherwise falls back to
// WrapErrWithMessage(operation, err). It compresses the common pattern:
//
//	if toolutil.IsHTTPStatus(err, 404) {
//	    return ..., toolutil.WrapErrWithHint(op, err, hint)
//	}
//	return ..., toolutil.WrapErrWithMessage(op, err)
//
// into a single call. For handlers that need different hints per status, use
// a switch over IsHTTPStatus checks; this helper covers the dominant single-
// status case.
func WrapErrWithStatusHint(operation string, err error, code int, hint string) error {
	if IsHTTPStatus(err, code) {
		return WrapErrWithHint(operation, err, hint)
	}
	return WrapErrWithMessage(operation, err)
}

// ErrorResultMarkdown creates an MCP tool error result carrying the
// [DetailedError] card for err, through [ErrorResultAnnotated]: it is the one
// path a handler has to a rich error result, and it travels in the same
// envelope as every other refusal.
func ErrorResultMarkdown(domain, action string, err error) *mcp.CallToolResult {
	return ErrorResultAnnotated(NewDetailedError(domain, action, err).Markdown(), ContentMutate)
}
