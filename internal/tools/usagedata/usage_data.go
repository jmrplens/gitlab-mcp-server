// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package usagedata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"
	"unicode/utf8"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ---------------------------------------------------------------------------
// GetServicePing
// ---------------------------------------------------------------------------.

// GetServicePingInput is the input (no params).
type GetServicePingInput struct{}

// GetServicePingOutput is the output for getting service ping data. Its maps
// are left out when GitLab sends none, which an instance with service ping
// disabled does (it answers {}): written as null they failed the output
// schema, which types them as objects, and the individual surface answered
// the call with a protocol error instead of a result.
//
// A count is published as GitLab sends it: nearly every one is a number, and a
// licensed instance sends some as an object, the AI audit events broken down
// by event name among them, and some as a boolean or a string
// (ee/config/metrics/counts_all, value_type).
type GetServicePingOutput struct {
	toolutil.HintableOutput
	RecordedAt string            `json:"recorded_at"`
	License    map[string]string `json:"license,omitempty"`
	Counts     map[string]any    `json:"counts,omitempty"`
}

// servicePingAnswer is the report as GitLab sends it.
type servicePingAnswer struct {
	RecordedAt *time.Time        `json:"recorded_at"`
	License    map[string]string `json:"license"`
	Counts     map[string]any    `json:"counts"`
}

// GetServicePing retrieves service ping data (admin-only).
//
// client-go types every count as an int64, so its decoding fails whole on a
// report that holds one GitLab sends as anything else. The report is read from
// the captured response instead (ADR-0021), and the SDK's failure to decode an
// answer it received is not reported.
func GetServicePing(ctx context.Context, client *gitlabclient.Client, _ GetServicePingInput) (GetServicePingOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	_, _, err := client.GL().UsageData.GetServicePing(gl.WithContext(ctx))
	if _, undecoded := errors.AsType[*json.UnmarshalTypeError](err); err != nil && !undecoded {
		return GetServicePingOutput{}, toolutil.WrapErrWithStatusHint("get_service_ping", err, http.StatusForbidden,
			"requires administrator access; only available on self-managed instances; service ping must be enabled in admin settings")
	}
	var data servicePingAnswer
	if err = captured.DecodeValue(&data); err != nil {
		return GetServicePingOutput{}, toolutil.WrapErr("get_service_ping", err)
	}
	recordedAt := ""
	if data.RecordedAt != nil {
		recordedAt = data.RecordedAt.Format(time.RFC3339)
	}
	return GetServicePingOutput{
		RecordedAt: recordedAt,
		License:    data.License,
		Counts:     data.Counts,
	}, nil
}

// ---------------------------------------------------------------------------
// GetNonSQLMetrics
// ---------------------------------------------------------------------------.

// GetNonSQLMetricsInput is the input (no params).
type GetNonSQLMetricsInput struct{}

// NonSQLMetricsOutput is the output for non-SQL metrics.
type NonSQLMetricsOutput struct {
	toolutil.HintableOutput
	RecordedAt            string            `json:"recorded_at"`
	UUID                  string            `json:"uuid"`
	Hostname              string            `json:"hostname"`
	Version               string            `json:"version"`
	InstallationType      string            `json:"installation_type"`
	ActiveUserCount       int64             `json:"active_user_count"`
	Edition               string            `json:"edition"`
	LicenseMD5            string            `json:"license_md5"`
	LicenseSHA256         string            `json:"license_sha256"`
	LicenseID             string            `json:"license_id"`
	HistoricalMaxUsers    int64             `json:"historical_max_users"`
	Licensee              map[string]string `json:"licensee,omitempty"`
	LicenseUserCount      int64             `json:"license_user_count"`
	LicenseStartsAt       string            `json:"license_starts_at"`
	LicenseExpiresAt      string            `json:"license_expires_at"`
	LicensePlan           string            `json:"license_plan"`
	LicenseAddOns         map[string]int64  `json:"license_add_ons,omitempty"`
	LicenseTrial          string            `json:"license_trial"`
	LicenseSubscriptionID string            `json:"license_subscription_id"`
	License               map[string]string `json:"license,omitempty"`
	Settings              map[string]string `json:"settings,omitempty"`
}

// GetNonSQLMetrics retrieves non-SQL service ping metrics (admin-only).
func GetNonSQLMetrics(ctx context.Context, client *gitlabclient.Client, _ GetNonSQLMetricsInput) (NonSQLMetricsOutput, error) {
	data, _, err := client.GL().UsageData.GetNonSQLMetrics(gl.WithContext(ctx))
	if err != nil {
		// GitLab 19 removed this endpoint: it returns 404 even with the
		// usage_data_non_sql_metrics feature flag enabled.
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return NonSQLMetricsOutput{}, toolutil.WrapErrWithHint("get_non_sql_metrics", err,
				"this endpoint is unavailable on GitLab 19 even with the usage_data_non_sql_metrics feature flag. Use admin.usage_data_metric_definitions or admin.usage_data_service_ping instead")
		}
		return NonSQLMetricsOutput{}, toolutil.WrapErrWithStatusHint("get_non_sql_metrics", err, http.StatusForbidden,
			"requires administrator access; self-managed only; service ping must be enabled")
	}
	return NonSQLMetricsOutput{
		RecordedAt:            data.RecordedAt,
		UUID:                  data.UUID,
		Hostname:              data.Hostname,
		Version:               data.Version,
		InstallationType:      data.InstallationType,
		ActiveUserCount:       data.ActiveUserCount,
		Edition:               data.Edition,
		LicenseMD5:            data.LicenseMD5,
		LicenseSHA256:         data.LicenseSHA256,
		LicenseID:             data.LicenseID,
		HistoricalMaxUsers:    data.HistoricalMaxUsers,
		Licensee:              data.Licensee,
		LicenseUserCount:      data.LicenseUserCount,
		LicenseStartsAt:       data.LicenseStartsAt,
		LicenseExpiresAt:      data.LicenseExpiresAt,
		LicensePlan:           data.LicensePlan,
		LicenseAddOns:         data.LicenseAddOns,
		LicenseTrial:          data.LicenseTrial,
		LicenseSubscriptionID: data.LicenseSubscriptionID,
		License:               data.License,
		Settings:              data.Settings,
	}, nil
}

// ---------------------------------------------------------------------------
// GetQueries
// ---------------------------------------------------------------------------.

// GetQueriesInput is the input (no params).
type GetQueriesInput struct{}

// QueriesOutput is the output for service ping queries.
type QueriesOutput struct {
	toolutil.HintableOutput
	RecordedAt            string            `json:"recorded_at"`
	UUID                  string            `json:"uuid"`
	Hostname              string            `json:"hostname"`
	Version               string            `json:"version"`
	InstallationType      string            `json:"installation_type"`
	ActiveUserCount       string            `json:"active_user_count"`
	Edition               string            `json:"edition"`
	LicenseMD5            string            `json:"license_md5"`
	LicenseSHA256         string            `json:"license_sha256"`
	LicenseID             string            `json:"license_id"`
	HistoricalMaxUsers    int64             `json:"historical_max_users"`
	Licensee              map[string]string `json:"licensee,omitempty"`
	LicenseUserCount      int64             `json:"license_user_count"`
	LicenseStartsAt       string            `json:"license_starts_at"`
	LicenseExpiresAt      string            `json:"license_expires_at"`
	LicensePlan           string            `json:"license_plan"`
	LicenseAddOns         map[string]int64  `json:"license_add_ons,omitempty"`
	LicenseTrial          string            `json:"license_trial"`
	LicenseSubscriptionID string            `json:"license_subscription_id"`
	License               map[string]string `json:"license,omitempty"`
	Settings              map[string]string `json:"settings,omitempty"`
	Counts                map[string]string `json:"counts,omitempty"`
}

// GetQueries retrieves service ping SQL queries (admin-only).
func GetQueries(ctx context.Context, client *gitlabclient.Client, _ GetQueriesInput) (QueriesOutput, error) {
	data, _, err := client.GL().UsageData.GetQueries(gl.WithContext(ctx))
	if err != nil {
		return QueriesOutput{}, toolutil.WrapErrWithStatusHint("get_usage_queries", err, http.StatusForbidden,
			"requires administrator access; self-managed only; returns the SQL queries that produce service ping counts")
	}
	recordedAt := ""
	if data.RecordedAt != nil {
		recordedAt = data.RecordedAt.Format(time.RFC3339)
	}
	return QueriesOutput{
		RecordedAt:            recordedAt,
		UUID:                  data.UUID,
		Hostname:              data.Hostname,
		Version:               data.Version,
		InstallationType:      data.InstallationType,
		ActiveUserCount:       data.ActiveUserCount,
		Edition:               data.Edition,
		LicenseMD5:            data.LicenseMD5,
		LicenseSHA256:         data.LicenseSHA256,
		LicenseID:             data.LicenseID,
		HistoricalMaxUsers:    data.HistoricalMaxUsers,
		Licensee:              data.Licensee,
		LicenseUserCount:      data.LicenseUserCount,
		LicenseStartsAt:       data.LicenseStartsAt,
		LicenseExpiresAt:      data.LicenseExpiresAt,
		LicensePlan:           data.LicensePlan,
		LicenseAddOns:         data.LicenseAddOns,
		LicenseTrial:          data.LicenseTrial,
		LicenseSubscriptionID: data.LicenseSubscriptionID,
		License:               data.License,
		Settings:              data.Settings,
		Counts:                data.Counts,
	}, nil
}

// ---------------------------------------------------------------------------
// GetMetricDefinitions (YAML)
// ---------------------------------------------------------------------------.

// GetMetricDefinitionsInput is the input for reading the metric definitions.
type GetMetricDefinitionsInput struct {
	IncludePaths bool `json:"include_paths,omitempty" jsonschema:"If true, each definition also carries file_path, the file of GitLab's source tree it is written in (GitLab's default: false)"`
}

// MetricDefinitionsOutput is the output for metric definitions.
type MetricDefinitionsOutput struct {
	toolutil.HintableOutput
	YAML string `json:"yaml"`
	// Truncated reports that the document was cut at [maxMetricDefinitionsBytes]
	// and that YAML holds a prefix rather than the whole definition set.
	Truncated bool `json:"truncated"`
}

// maxMetricDefinitionsBytes is the largest metric-definition document this
// action reads into memory.
//
// The ceiling is on the bytes read, which here is also the bytes returned:
// unlike the archive and avatar downloads this document is returned as text
// rather than base64, so there is no encoded copy a third larger to account for
// and the two ways of expressing the ceiling are the same number.
//
// 2 MiB sits above the definition set GitLab actually ships and below the 4 MiB
// default message ceiling both transports apply. That upper bound is the real
// constraint: the whole document goes into the JSON response, so a ceiling at
// or above the message limit would trade an unbounded read for a response the
// transport refuses, which answers the caller no better than the read did.
//
// This endpoint is admin-only, so it is not the ordinary-tenant exposure the
// avatar download is. It is bounded for the same reason regardless: an
// unbounded read of a remote response is a ceiling nobody chose, and being
// reachable only by an administrator makes it a smaller problem rather than
// a different one.
const maxMetricDefinitionsBytes = 2 << 20

// GetMetricDefinitions retrieves metric definitions as YAML (admin-only).
func GetMetricDefinitions(ctx context.Context, client *gitlabclient.Client, input GetMetricDefinitionsInput) (MetricDefinitionsOutput, error) {
	reader, _, err := client.GL().UsageData.GetMetricDefinitionsAsYAML(gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"include_paths": input.IncludePaths}))
	if err != nil {
		return MetricDefinitionsOutput{}, toolutil.WrapErrWithStatusHint("get_metric_definitions", err, http.StatusForbidden,
			"requires administrator access; returns YAML metric definitions; self-managed only")
	}
	defer reader.Close()

	return metricDefinitionsOutput(reader)
}

// metricDefinitionsOutput reads a definition document up to
// [maxMetricDefinitionsBytes] and reports whether it had to stop early.
//
// Split out from [GetMetricDefinitions] so a test can hand it a reader and
// observe how much of it was consumed. That is the only way to see this
// ceiling: truncating the slice afterwards produces the identical output
// whether or not the read itself was bounded, so a test written against the
// output alone passes with the bound removed and proves nothing.
func metricDefinitionsOutput(reader io.Reader) (MetricDefinitionsOutput, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxMetricDefinitionsBytes+1))
	if err != nil {
		return MetricDefinitionsOutput{}, toolutil.WrapErrWithMessage("get_metric_definitions", fmt.Errorf("reading response body: %w", err))
	}
	// Truncated rather than refused, which is the opposite of what the archive
	// and avatar downloads do: those return a file whose prefix is not a file,
	// while a prefix of this document still reads as the definitions it holds,
	// the way a truncated job trace does.
	truncated := len(data) > maxMetricDefinitionsBytes
	if truncated {
		data = truncateAtRuneBoundary(data, maxMetricDefinitionsBytes)
	}
	return MetricDefinitionsOutput{YAML: string(data), Truncated: truncated}, nil
}

// truncateAtRuneBoundary cuts data to at most limit bytes without splitting the
// character the limit falls inside.
//
// A byte count is the only ceiling a reader can be bounded by, and it lands
// wherever it lands: cutting at it directly leaves the leading bytes of a
// multi-byte character at the end of the document, which every consumer renders
// as U+FFFD and a strict UTF-8 decoder rejects outright. At most
// [utf8.UTFMax]-1 bytes are given back, so a document whose tail is genuinely
// not UTF-8 is shortened by no more than a character's worth rather than eaten
// back to the last valid one.
func truncateAtRuneBoundary(data []byte, limit int) []byte {
	if len(data) <= limit {
		return data
	}
	data = data[:limit]
	for range utf8.UTFMax - 1 {
		if r, size := utf8.DecodeLastRune(data); r != utf8.RuneError || size != 1 {
			break
		}
		data = data[:len(data)-1]
	}
	return data
}

// ---------------------------------------------------------------------------
// TrackEvent
// ---------------------------------------------------------------------------.

// TrackEventInput is the input for tracking a single event.
type TrackEventInput struct {
	Event                string            `json:"event" jsonschema:"Event name to track,required"`
	SendToSnowplow       *bool             `json:"send_to_snowplow,omitempty" jsonschema:"Whether to send event to Snowplow"`
	NamespaceID          *int64            `json:"namespace_id,omitempty" jsonschema:"Namespace ID"`
	ProjectID            *int64            `json:"project_id,omitempty" jsonschema:"Project ID"`
	ProjectPath          string            `json:"project_path,omitempty" jsonschema:"Full path of the project, such as my-group/my-project, in place of project_id: send one or the other. GitLab takes the namespace from it too when namespace_id is left out, and records the event with no project when it finds none at that path. GitLab reads it from 18.11, and an older instance ignores it"`
	AdditionalProperties map[string]string `json:"additional_properties,omitempty" jsonschema:"Additional event properties forwarded to the tracking endpoint" secret:"names"`
}

// errProjectNamedTwice refuses an event that names its project by ID and by
// path, which GitLab declares mutually exclusive.
var errProjectNamedTwice = errors.New("project_id and project_path name the same thing, and GitLab takes one of them: send the project's ID or its full path, not both")

// projectNamedTwice reports whether the event names its project both ways.
func (e TrackEventInput) projectNamedTwice() bool {
	return e.ProjectID != nil && e.ProjectPath != ""
}

// TrackEventOutput is the output for tracking a single event.
type TrackEventOutput struct {
	toolutil.HintableOutput
	Status string `json:"status"`
}

// TrackEvent tracks a single usage event.
func TrackEvent(ctx context.Context, client *gitlabclient.Client, input TrackEventInput) (TrackEventOutput, error) {
	if input.projectNamedTwice() {
		return TrackEventOutput{}, fmt.Errorf("track_event: %w", errProjectNamedTwice)
	}
	opts := &gl.TrackEventOptions{
		Event:                input.Event,
		SendToSnowplow:       input.SendToSnowplow,
		NamespaceID:          input.NamespaceID,
		ProjectID:            input.ProjectID,
		AdditionalProperties: input.AdditionalProperties,
	}

	_, err := client.GL().UsageData.TrackEvent(opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"project_path": input.ProjectPath}))
	if err != nil {
		return TrackEventOutput{}, toolutil.WrapErrWithStatusHint("track_event", err, http.StatusBadRequest,
			"event name must be a valid Snowplow event identifier; tracking may be disabled by admin or feature flag; verify namespace_id/project_id exist if provided")
	}
	return TrackEventOutput{Status: "accepted"}, nil
}

// ---------------------------------------------------------------------------
// TrackEvents (batch)
// ---------------------------------------------------------------------------.

// TrackEventsInput is the input for tracking multiple events.
type TrackEventsInput struct {
	Events []TrackEventInput `json:"events" jsonschema:"Array of events to track,required"`
}

// TrackEventsOutput is the output for tracking multiple events.
type TrackEventsOutput struct {
	toolutil.HintableOutput
	Status string `json:"status"`
	Count  int    `json:"count"`
}

// TrackEvents tracks multiple usage events in batch.
func TrackEvents(ctx context.Context, client *gitlabclient.Client, input TrackEventsInput) (TrackEventsOutput, error) {
	events := make([]gl.TrackEventOptions, 0, len(input.Events))
	paths := make(toolutil.EachEntry, 0, len(input.Events))
	for i, e := range input.Events {
		if e.projectNamedTwice() {
			return TrackEventsOutput{}, fmt.Errorf("track_events: events[%d]: %w", i, errProjectNamedTwice)
		}
		paths = append(paths, e.ProjectPath)
		events = append(events, gl.TrackEventOptions{
			Event:                e.Event,
			SendToSnowplow:       e.SendToSnowplow,
			NamespaceID:          e.NamespaceID,
			ProjectID:            e.ProjectID,
			AdditionalProperties: e.AdditionalProperties,
		})
	}

	_, err := client.GL().UsageData.TrackEvents(&gl.TrackEventsOptions{Events: events}, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"events[project_path]": paths}))
	if err != nil {
		return TrackEventsOutput{}, toolutil.WrapErrWithStatusHint("track_events", err, http.StatusBadRequest,
			"each event name must be a valid Snowplow event identifier; tracking may be disabled by admin or feature flag; max batch size applies")
	}
	return TrackEventsOutput{Status: "accepted", Count: len(input.Events)}, nil
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------.

// sortedKeys sorts keys deterministically.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
