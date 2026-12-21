// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package telemetry

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode"

	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	// For what it does while it is initialized.
	_ "github.com/jmrplens/gitlab-mcp-server/v3/internal/telemetry/envlimits"
)

// The exporters are constructed with no options on purpose.
//
// Each one reads the standard OTEL_EXPORTER_OTLP_* environment itself:
// endpoint, headers, compression, timeout, and TLS material. Passing our own
// options would mean either duplicating that surface or, worse, overriding
// parts of it, so that an operator setting OTEL_EXPORTER_OTLP_ENDPOINT would
// find it silently ignored. The one decision this server makes is which
// transport to construct, because the Go exporters are separate packages and
// nothing in them reads OTEL_EXPORTER_OTLP_PROTOCOL to choose between them.

// validateTLSMaterial refuses a start whose configured exporter TLS material
// cannot be loaded, for the signals that would actually read it.
//
// # Why this is not left to the exporters
//
// They read these variables themselves, and on a failure they log and carry on
// **without** the material: withTLSConfig applies a tls.Config only when a pool
// or a certificate was loaded, so an unreadable CA file leaves the client
// verifying against the system roots and an unloadable client certificate
// leaves mutual TLS silently unconfigured. Start does not observe that error,
// so it returns a working provider and the server logs "telemetry enabled".
// An operator who pinned a private CA is then verifying against public roots
// and has been told the opposite. Reproduced against an impostor collector: the
// batches, and the collector credential with them, went to the impostor.
//
// Worse and completely silent: WithClientCert reads its certificate and key
// together and returns with no log at all when only one of the pair is set, so
// a typo in one variable name disables mutual TLS without a word. That case is
// treated as a refusal here for the reason cmd/server/listen.go already states
// about this server's own listener: a cert without its key is a deployment that
// thinks it is encrypting and is not.
//
// # Why per signal, and why the precedence matters
//
// A signal reads its own variable when it has one and the shared variable
// otherwise. Checking every variable that is set would refuse a start over a
// stale shared value that no enabled signal would ever read, which is a
// failure the operator cannot act on. Checking only the shared one would miss
// the per-signal file entirely.
//
// The specification permits this: an SDK may "fail fast and cause the
// application to fail on initialization ... because of a bad user config". The
// caller turns it into a disabled provider with a named message rather than a
// dead server.
func validateTLSMaterial(signals Signals) error {
	for _, signal := range []struct {
		name   string
		prefix string
		on     bool
	}{
		{"traces", "OTEL_EXPORTER_OTLP_TRACES_", signals.Traces},
		{"metrics", "OTEL_EXPORTER_OTLP_METRICS_", signals.Metrics},
		{"logs", "OTEL_EXPORTER_OTLP_LOGS_", signals.Logs},
	} {
		if !signal.on {
			continue
		}
		if err := validateCertPool(signal.prefix); err != nil {
			return fmt.Errorf("%s: %w", signal.name, err)
		}
		if err := validateClientCert(signal.prefix); err != nil {
			return fmt.Errorf("%s: %w", signal.name, err)
		}
	}
	return nil
}

// sharedEnvPrefix is the prefix every signal falls back to when it has no
// variable of its own.
const sharedEnvPrefix = "OTEL_EXPORTER_OTLP_"

// validateCertPool checks the CA a signal would verify its collector against.
func validateCertPool(prefix string) error {
	key, path := firstSetEnv(prefix, "CERTIFICATE")
	if path == "" {
		return nil
	}
	pem, err := os.ReadFile(path) //#nosec G703 -- the CA file the operator named for the exporter
	if err != nil {
		return fmt.Errorf("the file %s names could not be read %s: %w", key, config.NotShown, config.CauseOf(err))
	}
	if !x509.NewCertPool().AppendCertsFromPEM(pem) {
		return fmt.Errorf("the file %s names holds no certificate; the collector would be verified against the system roots instead", key)
	}
	return nil
}

// validateClientCert checks the client certificate and key a signal would
// present, and that both halves are there.
//
// The pair is resolved per prefix rather than half by half, because that is how
// the exporters resolve it: WithClientCert takes the two names of one prefix
// together and returns when either is unset, so a certificate under the signal
// prefix and a key under the shared one is two incomplete pairs, not one
// complete one. Resolving each half independently accepted exactly that, which
// is the silent no-mutual-TLS this function exists to refuse.
//
// A prefix whose pair is complete settles it, signal first, matching the order
// the exporters apply the two options in. So an incomplete signal pair beside a
// complete shared one is accepted: the exporters use the shared pair, mutual
// TLS is configured, and refusing there would deny a start over a variable that
// changes nothing.
func validateClientCert(prefix string) error {
	// Whichever half is seen first, for a message that names a variable the
	// operator actually set.
	var certKey, keyKey string
	for _, p := range []string{prefix, sharedEnvPrefix} {
		certName, keyName := p+"CLIENT_CERTIFICATE", p+"CLIENT_KEY"
		certPath := strings.TrimSpace(os.Getenv(certName))
		keyPath := strings.TrimSpace(os.Getenv(keyName))
		if certPath != "" && keyPath != "" {
			// Neither value is shown: the key itself is what ends up in the
			// variable that takes the name of its file.
			if _, err := tls.LoadX509KeyPair(certPath, keyPath); err != nil {
				return fmt.Errorf("the pair of files %s and %s name could not be loaded %s: %w", certName, keyName, config.NotShown, config.CauseOf(err))
			}
			return nil
		}
		if certPath != "" && certKey == "" {
			certKey = certName
		}
		if keyPath != "" && keyKey == "" {
			keyKey = keyName
		}
	}

	// A chain of ifs rather than a tagless switch: Go's coverage records no
	// block for a case expression, so mutation testing reads every mutant of
	// one as never reached.
	if certKey == "" && keyKey == "" {
		return nil
	}
	if keyKey == "" {
		return fmt.Errorf("%s is set without its key; mutual TLS would be silently disabled", certKey)
	}
	if certKey == "" {
		return fmt.Errorf("%s is set without its certificate; mutual TLS would be silently disabled", keyKey)
	}
	return fmt.Errorf("%s and %s are under different prefixes, and the exporters pair a certificate only with the key of its own prefix; mutual TLS would be silently disabled", certKey, keyKey)
}

// firstSetEnv resolves one variable the way the exporters do: the signal's own
// name first, the shared name second.
//
// It returns the name it read as well as the value, because a message naming
// the variable an operator actually set is the difference between a fix and a
// search.
func firstSetEnv(signalPrefix, suffix string) (key, value string) {
	for _, name := range []string{signalPrefix + suffix, sharedEnvPrefix + suffix} {
		if configured := strings.TrimSpace(os.Getenv(name)); configured != "" {
			return name, configured
		}
	}
	return "", ""
}

// newTraceExporter builds the span exporter for the selected protocol.
func newTraceExporter(ctx context.Context, protocol string) (sdktrace.SpanExporter, error) {
	if protocol == ProtocolGRPC {
		return otlptracegrpc.New(ctx)
	}
	return otlptracehttp.New(ctx)
}

// newMetricExporter builds the metric exporter for the selected protocol.
func newMetricExporter(ctx context.Context, protocol string) (sdkmetric.Exporter, error) {
	if protocol == ProtocolGRPC {
		return otlpmetricgrpc.New(ctx)
	}
	return otlpmetrichttp.New(ctx)
}

// newLogExporter builds the log record exporter for the selected protocol.
func newLogExporter(ctx context.Context, protocol string) (sdklog.Exporter, error) {
	if protocol == ProtocolGRPC {
		return otlploggrpc.New(ctx)
	}
	return otlploghttp.New(ctx)
}

// endpointFromEnv reports the collector address this deployment exports to, for
// the server card only.
//
// It reads the same variables the exporters do and applies the same precedence,
// the signal-specific one first. It is deliberately a report rather than a
// decision: nothing here is passed to an exporter, so a disagreement between
// this and what the SDK resolves can misinform the card but cannot misdirect a
// single span.
//
// Empty means the exporters fall back to their own default, localhost on the
// standard port, which is a collector on the same host and not worth
// publishing as an address.
// endpointForSignal resolves the endpoint one signal will actually use.
//
// The signal-specific variable wins over the shared one, which is the
// precedence the configuration specification defines, and the same order the
// exporters themselves apply. Reading only the traces variable, as this did,
// described a metrics-only deployment by a value it would never use.
func endpointForSignal(signalKey string) string {
	for _, key := range []string{signalKey, "OTEL_EXPORTER_OTLP_ENDPOINT"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return shownEndpoint(value)
		}
	}
	return ""
}

// validateEndpoints refuses a start whose collector address holds a credential
// no exporter can use: a GitLab token or another setting, such as a
// GITLAB_TOKEN= with no line end before it, or a login in an address that is
// not an absolute URL, which the gRPC exporters take whole for the address to
// dial and name in every failed export. No address holds a space either: it is
// a header pasted there, "Bearer" and its key, which the exporters name in a
// spelling of their own. A login the parser reads, and an at sign in the path
// of a URL, are left to the collector, and kept out of the log by
// [newCredentialRedactor].
func validateEndpoints(signals Signals) error {
	for _, signal := range []struct {
		key string
		on  bool
	}{
		{tracesEndpointKey, signals.Traces},
		{metricsEndpointKey, signals.Metrics},
		{logsEndpointKey, signals.Logs},
	} {
		if !signal.on {
			continue
		}
		for _, key := range []string{signal.key, "OTEL_EXPORTER_OTLP_ENDPOINT"} {
			value := strings.TrimSpace(os.Getenv(key))
			if !hasHost(value) && strings.Contains(value, "@") {
				return fmt.Errorf("%s has a login and is not an absolute URL: write its scheme, and percent-encode what the login holds %s", key, config.NotShown)
			}
			if config.AddressHoldsCredential(value) || strings.ContainsFunc(value, unicode.IsSpace) || runsPastHost(value) {
				return fmt.Errorf("%s holds a token or another setting, or a space that is not percent-encoded %s", key, config.NotShown)
			}
			if value != "" {
				break
			}
		}
	}
	return nil
}

// hasHost reports whether an endpoint is a URL with a host.
func hasHost(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	return err == nil && parsed.Host != ""
}

// runsPastHost reports whether the host of an absolute URL is more than a host:
// another setting after it, which a failed export names with it.
func runsPastHost(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	return err == nil && !config.IsURLHost(parsed.Host)
}

// withoutLogin returns an endpoint without the login the URL parser reads in
// it. One that is not an absolute URL has none, whatever it holds: a bare
// user:password@host:port parses with the user for its scheme, and the gRPC
// exporter is handed all of it as the address to dial.
func withoutLogin(endpoint string) string {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" {
		return endpoint
	}
	parsed.User = nil
	return parsed.String()
}

// misplacedLogin reports whether an endpoint holds an at sign anywhere but at
// the end of its login. In a password with a slash, what stands before the
// slash is read as the host and the rest of it as the path, and an at sign a
// collector has in its own path looks the same.
func misplacedLogin(endpoint string) bool {
	return strings.Contains(withoutLogin(endpoint), "@")
}

// shownHost matches the host of an address as it may be displayed: a name or
// an IP address, its port included.
var shownHost = regexp.MustCompile(`^(?:[A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(?::\d{1,5})?$`)

// shownEndpoint returns the part of an endpoint that says which collector it
// is: the scheme, the host and the port.
//
// The value here is display-only: the exporters read the variable themselves,
// so nothing functional passes through this path. An operator can write
// user:password@host into a URL, and a hosted collector may take its key in
// the path or the query, and the startup summary that logs the endpoint is
// itself exported through the log bridge, so none of the three is shown.
func shownEndpoint(endpoint string) string {
	if misplacedLogin(endpoint) || config.AddressHoldsCredential(endpoint) {
		return config.NotShown
	}
	if parsed, err := url.Parse(endpoint); err == nil && parsed.Host != "" {
		if shownHost.MatchString(parsed.Host) {
			return (&url.URL{Scheme: parsed.Scheme, Host: parsed.Host}).String()
		}
		return config.NotShown
	}
	// An address with no scheme, which the gRPC exporters take. The port is
	// asked for, since a bare word is as likely a key as a host.
	if _, _, err := net.SplitHostPort(endpoint); err == nil && shownHost.MatchString(endpoint) {
		return endpoint
	}
	return config.NotShown
}
