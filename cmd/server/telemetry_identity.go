// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel/attribute"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// telemetryIdentityRotationFlag holds --telemetry-identity-rotation. A pointer,
// for the same reason the policy flag is one: an explicit empty value on the
// command line has to beat an environment variable, or the more specific
// instruction loses.
//
// The key deliberately has no flag. Process arguments are readable by any local
// principal through /proc, land in shell history, and get committed inside
// service definitions; the environment is not free of caveats, but it is the
// narrower channel and the one this project's other secrets already use.
var telemetryIdentityRotationFlag *string

// identityKeyring is the process's one keyring, built on first use.
//
// One, for the same reason there is one redactor: every pseudonym this process
// emits has to come from the same secret, or the same caller reads as two
// people across signals.
var (
	identityKeyringOnce sync.Once
	identityKeyringVal  *Keyring
)

// Keyring is the local alias, so this file reads without the package prefix on
// every line.
type Keyring = telemetry.Keyring

// The identity settings without their prefix, the names [config.Getenv] reads
// them under (issue 957). The telemetry package exports each in full:
// telemetry.EnvIdentityName and telemetry.EnvIdentityRotationName are the
// names a message gives when the value came from the environment, the error of
// a policy this server does not know and of a rotation that does not parse or
// lies out of range, and telemetry.EnvIdentityKeyName is the spelling the
// tests set.
const (
	telemetryIdentitySetting         = "TELEMETRY_IDENTITY"
	telemetryIdentityKeySetting      = "TELEMETRY_IDENTITY_KEY"
	telemetryIdentityRotationSetting = "TELEMETRY_IDENTITY_ROTATION"
)

// telemetryIdentityKey resolves the operator's pseudonymisation secret.
//
// Empty means none was supplied, which is the default and generates one
// instead. Environment only; see the note on telemetryIdentityRotationFlag for
// why this secret has no command-line form.
func telemetryIdentityKey() string {
	return config.Getenv(telemetryIdentityKeySetting)
}

// telemetryIdentityRotationValue is the rotation as the operator wrote it, and
// the name of what held it: the flag when it was passed, the variable
// otherwise. An error about the value gives that name, so it sends the
// operator to the one they typed rather than to one that holds nothing wrong.
func telemetryIdentityRotationValue() (value, source string) {
	if telemetryIdentityRotationFlag != nil && isFlagPassed("telemetry-identity-rotation") {
		return *telemetryIdentityRotationFlag, "--telemetry-identity-rotation"
	}
	return config.Getenv(telemetryIdentityRotationSetting), telemetry.EnvIdentityRotationName
}

// telemetryIdentityRotation resolves how long a generated key lives.
//
// Unparseable is fatal rather than silently defaulted, like the policy: an
// operator who typed "24" meaning hours should be told, not given a key that
// rotates every twenty-four nanoseconds. [validateTelemetryIdentity] is what
// makes it fatal, at startup; this only parses.
func telemetryIdentityRotation() (time.Duration, error) {
	value, source := telemetryIdentityRotationValue()
	if strings.TrimSpace(value) == "" {
		return telemetry.DefaultKeyRotation, nil
	}
	rotation, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", source, config.RefusedDuration())
	}
	return rotation, nil
}

// validateTelemetryIdentity refuses a start whose identity settings telemetry
// cannot use: a policy this server does not know and, when no key is
// configured, a rotation that does not parse or lies outside what a generated
// key may live (register row IDN-009, issue 957). Each refusal names the flag
// or the variable that held the value.
//
// [startTelemetry] hands it to telemetry.Start as the check Start asks once it
// knows telemetry is on, so a setting is judged only when telemetry would
// export under it: a typo beside telemetry that is off, or vetoed by
// OTEL_SDK_DISABLED, refuses nothing. The readers below keep their
// record-nothing answer to the same values as the inner guard, which is the
// answer a start with telemetry off, one this never ran for, still gets from
// them.
//
// With a key configured the rotation is not judged, as [identityKeyring] does
// not read it: a key the operator supplied is theirs to rotate, so an interval
// beside it is ignored whatever it says, and refusing the start over it would
// let a setting documented as ignored veto the one the operator relies on.
func validateTelemetryIdentity() error {
	if _, err := telemetryIdentityPolicy(); err != nil {
		return err
	}
	if telemetryIdentityKey() != "" {
		return nil
	}
	rotation, err := telemetryIdentityRotation()
	if err != nil {
		return err
	}
	if err = telemetry.CheckKeyRotation(rotation); err != nil {
		_, source := telemetryIdentityRotationValue()
		return fmt.Errorf("%s: %w", source, err)
	}
	return nil
}

// identityKeyring returns the process's keyring, building it the first time.
//
// A failure records nothing rather than stopping the process, as every reader
// here does once the process is running; the startup refusal is
// [validateTelemetryIdentity]'s. Telemetry that cannot pseudonymize must not
// fall back to naming people, and must not take a running server down either.
func identityKeyring() *Keyring {
	identityKeyringOnce.Do(func() {
		secret := telemetryIdentityKey()

		// The rotation is read only when it applies, which is when no key is
		// configured. Parsing it first let a typo in a setting that is
		// documented as ignored stop identity recording for an operator whose
		// key was fine.
		var rotation time.Duration
		if secret == "" {
			var err error
			rotation, err = telemetryIdentityRotation()
			if err != nil {
				slog.Error("telemetry identity key rotation is unusable; recording nothing about callers",
					"component", "telemetry", "error", err)
				return
			}
		}

		ring, err := telemetry.NewKeyring(secret, rotation)
		if err != nil {
			slog.Error("telemetry pseudonymisation keyring could not be built; recording nothing about callers",
				"component", "telemetry", "error", err)
			return
		}

		identityKeyringVal = ring
	})
	return identityKeyringVal
}

// announceIdentityChoice says what this deployment records about callers, and
// under which key, once those lines can actually leave the process.
//
// It is separate from building the redactor and the keyring on purpose, and the
// purpose is a defect this had: installSlogBridge asks identityRedactor what
// the exported leg may say, so building it there announced the choice through
// the handler that was about to be replaced. Both lines reached stderr,
// neither reached the collector, and the collector is where an operator running
// three replicas looks to confirm a setting took effect. A setting that works
// and cannot be confirmed is one somebody configures twice.
//
// Called after the bridge is installed, beside the rest of the startup summary.
func announceIdentityChoice() {
	policy, err := telemetryIdentityPolicy()
	if err != nil || policy == telemetry.IdentityNone {
		// Nothing to announce: an unusable value was already reported where it
		// was parsed, and a line saying "we are recording nothing" on every
		// startup is noise.
		return
	}

	// The keyring first: announcing that identity is recorded and then failing
	// to build the thing that records it would be the announcement lying.
	ring := identityKeyring()
	if ring == nil {
		return
	}

	logIdentityPolicy(policy)
	rotation, _ := telemetryIdentityRotation()
	logKeyringChoice(ring, rotation)
}

// logKeyringChoice says what an operator configured, including the case where
// one setting silently cancels another.
//
// The ignored rotation is the line worth having. Somebody who supplied a key
// and also asked for rotation has expressed two intentions that cannot both
// hold, and the one this server honors is the key, because rotating a secret
// its owner supplied would destroy the correlation they configured it for.
//
// Written as a chain of returns rather than a tagless switch, whose case
// expressions carry no statement counter for the mutation gate to see.
func logKeyringChoice(ring *Keyring, requested time.Duration) {
	if ring.Configured() && requested > 0 {
		slog.Warn("telemetry pseudonyms use the configured key; the rotation interval is ignored",
			"component", "telemetry", "requested_rotation", requested,
			"why", "a key supplied by the operator is theirs to rotate")
		return
	}
	if ring.Configured() {
		slog.Info("telemetry pseudonyms use the configured key, so they are stable across replicas and restarts",
			"component", "telemetry")
		return
	}
	if ring.Rotation() > 0 {
		slog.Info("telemetry pseudonyms use a generated key that rotates",
			"component", "telemetry", "rotation", ring.Rotation())
	}
}

// telemetryIdentityFlag holds --telemetry-identity.
//
// A pointer, like the telemetry switch itself, so that "not passed" stays
// distinguishable from "passed as the default". Without that an explicit
// --telemetry-identity=none could not beat an environment variable saying
// otherwise, which is backwards: a person typing a value on the command line
// has been more specific than one who exported it.
var telemetryIdentityFlag *string

// telemetryIdentityPolicy resolves how much this deployment records about who
// made a call.
//
// The default is none, and the reason is not caution for its own sake. The
// attributes involved are Opt-In in the semantic conventions, whose rule reads
// "Instrumentations SHOULD populate the attribute if and only if the user
// configures the instrumentation to do so". That is a SHOULD rather than a
// prohibition, and the harder MUST NOT beside it is scoped to instrumentation
// that cannot be configured, which this can. So the obligation is one we choose
// to honor: whether to record a person's identity in exported telemetry is the
// operator's decision about their own users, and a default that decides for
// them is the wrong default whichever way it points.
//
// An unparseable value is fatal rather than silently defaulted, and
// [validateTelemetryIdentity] is what makes it so, at startup. Falling back to
// none would leave an operator who typed "pseudonimous" believing they had
// per-user correlation, looking at an empty dashboard, with nothing anywhere
// saying why. The error names the flag when it was passed and the variable
// otherwise, the one the operator wrote the value in.
func telemetryIdentityPolicy() (telemetry.IdentityPolicy, error) {
	value, source := config.Getenv(telemetryIdentitySetting), telemetry.EnvIdentityName
	if telemetryIdentityFlag != nil && isFlagPassed("telemetry-identity") {
		value, source = *telemetryIdentityFlag, "--telemetry-identity"
	}
	policy, err := telemetry.ParseIdentityPolicy(value)
	if err != nil {
		return "", fmt.Errorf("%s: %w", source, err)
	}
	return policy, nil
}

// newUserAttributer connects the identity policy to the identity this server
// already resolves for its own log records.
//
// It is the whole point of the seam: internal/mcpotel knows nothing about
// GitLab identities, internal/telemetry knows nothing about MCP requests, and
// this function is the only place that knows both.
//
// The identity is read exactly the way every tool handler reads it, through
// toolutil.ResolveIdentity, so the span cannot disagree with the log line about
// who made a call. That matters more than it looks: two subsystems each doing
// their own resolution is how a trace ends up attributing a request to the
// wrong person after somebody changes one of them.
func newUserAttributer(redactor *telemetry.Redactor) mcpotel.UserAttributer {
	return mcpotel.UserAttributerFunc(func(ctx context.Context, req mcp.Request) []attribute.KeyValue {
		// ResolveIdentity takes a CallToolRequest because that is the only
		// request type carrying Extra.TokenInfo. For every other method the
		// context is the source, which is what stdio uses anyway.
		callReq, _ := req.(*mcp.CallToolRequest)
		identity := toolutil.ResolveIdentity(ctx, callReq)
		// The whole identity, the instance included (issue 953): a user id is
		// unique only within one instance, and the log line for the same call
		// names the instance too.
		return redactor.Attributes(telemetry.Identity{
			Instance: identity.Instance,
			UserID:   identity.UserID,
			Username: identity.Username,
		})
	})
}

// logIdentityPolicy tells the operator what they configured, once.
//
// Only when it is not the default. A line saying "we are recording nothing"
// on every startup is noise; a line saying "we are recording usernames" is the
// one somebody needs to see in a log they are skimming for surprises.
func logIdentityPolicy(policy telemetry.IdentityPolicy) {
	if policy == telemetry.DefaultIdentityPolicy {
		return
	}
	slog.Warn("telemetry records caller identity",
		"component", "telemetry",
		"policy", string(policy),
		"exported", telemetry.PolicyDescription(policy))
}

// identityRedactor is the process's one identity redactor, built on first use.
//
// One, deliberately. Each redactor generates its own salt, so a second would
// give the same person a different user.hash on a log record than on a span:
// one person appearing as two, which is worse than not recording them at all.
// It is also what keeps [TestRedactor_PseudonymDoesNotSurviveARestart] honest,
// since that test uses a new redactor as a stand-in for a new process.
//
// Nil under [telemetry.IdentityNone] and after any failure, which every
// consumer reads as "record nothing": the zero value of the policy.
var (
	identityRedactorOnce sync.Once
	identityRedactorVal  *telemetry.Redactor
)

// identityRedactor returns it, building it the first time.
func identityRedactor() *telemetry.Redactor {
	identityRedactorOnce.Do(func() {
		policy, err := telemetryIdentityPolicy()
		if err != nil {
			slog.Error("telemetry identity policy is unusable; recording nothing about callers",
				"component", "telemetry", "error", err)
			return
		}
		if policy == telemetry.IdentityNone {
			return
		}
		identityRedactorVal = telemetry.NewRedactor(policy, identityKeyring())
	})
	return identityRedactorVal
}

// telemetryUsers builds the attributer the middleware consults, or the one that
// answers nothing.
//
// A policy this server cannot parse is reported and treated as none. That is
// the opposite of what [validateTelemetryIdentity] does with it at startup, and
// deliberately so: by the time a server is registering middleware it is already
// running, and the safe answer to "I do not understand your privacy setting" is
// to record less rather than to guess or to crash mid-startup. The startup
// check is where a typo is caught loudly, whenever telemetry is on; with it
// off the value reaches this unchecked, and recording nothing is all it costs.
func telemetryUsers() mcpotel.UserAttributer {
	redactor := identityRedactor()
	if redactor == nil {
		// Nil rather than a redactor that returns nothing: it takes the
		// middleware's own no-op path and never allocates a salt for a policy
		// that will not use one.
		return nil
	}
	return newUserAttributer(redactor)
}

// telemetryResources builds the redactor that decides how much a span may say
// about which resource a request named.
//
// It reads the same policy as [telemetryUsers], deliberately: a resource URI in
// this server embeds project and group identifiers, so it is the same class of
// disclosure as a caller's name, and an operator has already made that decision
// once. Two flags would let one deployment export project paths while claiming
// to record nobody.
//
// Unlike the identity case, IdentityNone still gets a redactor rather than nil.
// Its answer under that policy is a keyed digest, which names no project and is
// what keeps two watchers of the same kind distinguishable in a trace.
func telemetryResources() mcpotel.ResourceAttributer {
	policy, err := telemetryIdentityPolicy()
	if err != nil {
		slog.Error("telemetry identity policy is unusable; recording nothing about resources",
			"component", "telemetry", "error", err)
		return nil
	}
	return telemetry.NewResourceRedactor(policy, identityKeyring())
}
