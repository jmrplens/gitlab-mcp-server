// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_config.go builds the config of a streaming destination, one JSON
// value GitLab closes to a schema per category, from typed settings, and
// refuses by name what GitLab would answer with "Config must be a valid json
// schema". Two rules of those schemas are left to GitLab, which answers a value
// that breaks one with that sentence: that url is a whole URI and that
// client_email has the form of an email address. It is also where the values
// of the custom headers are held, and nothing here writes one of them, or an
// address, into an error.

package auditevents

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The categories of a streaming destination, spelled as the mutations take
// them. GitLab's field descriptions name the last two gcpLogging and
// amazonS3, which the enum of the model (AuditEvents::ExternallyStreamable)
// does not hold.
const (
	streamCategoryHTTP = "http"
	streamCategoryGCP  = "gcp"
	streamCategoryAWS  = "aws"
)

// streamCategories are the values of category, in GitLab's order.
var streamCategories = []string{streamCategoryHTTP, streamCategoryGCP, streamCategoryAWS}

// The limits GitLab holds a destination to at v19.7.0-ee: the name and the
// secret of any category (AuditEvents::ExternallyStreamable), the token of an
// HTTP one (AuditEvents::HttpDestinationValidator) and its headers
// (audit_events_http_external_streaming_destination_config.json).
const (
	streamMaxName        = 72
	streamMaxSecret      = 4096
	streamMinHTTPToken   = 16
	streamMaxHTTPToken   = 24
	streamMaxHeaders     = 20
	streamMaxHeaderValue = 2000
)

// streamTokenHeader is the header GitLab sends the token of an HTTP
// destination in. A call cannot add it as a custom header.
const streamTokenHeader = "X-Gitlab-Event-Streaming-Token" //nolint:gosec // G101: the name of a header, not a credential.

// streamDefaultLogID is the log GitLab writes to for a destination whose log
// ID is blank, on an update as on a creation (assign_default_log_id in
// AuditEvents::ExternallyStreamable).
const streamDefaultLogID = "audit-events"

// StreamSettings are the settings of a destination that depend on its
// category. Each is a pointer, so an empty one is refused by name, or for the
// log ID sent as GitLab's default, rather than read as one the call left out.
type StreamSettings struct {
	URL             *string `json:"url,omitempty"               secret:"true" jsonschema:"http: address the audit events are posted to, up to 255 characters. Required for an http destination"`
	AccessKeyID     *string `json:"access_key_id,omitempty"     jsonschema:"aws: access key ID, 16 to 128 letters, digits or underscores. Required for an aws destination, with the secret access key in secret_token"`
	BucketName      *string `json:"bucket_name,omitempty"       jsonschema:"aws: name of the S3 bucket, up to 63 characters. Required for an aws destination"`
	AWSRegion       *string `json:"aws_region,omitempty"        jsonschema:"aws: region code of the bucket, for example us-east-1. Required for an aws destination"`
	GoogleProjectID *string `json:"google_project_id,omitempty" jsonschema:"gcp: ID of the Google Cloud project, 6 to 30 characters. Required for a gcp destination"`
	ClientEmail     *string `json:"client_email,omitempty"      jsonschema:"gcp: email of the service account that writes the log, up to 254 characters. Required for a gcp destination, and so is secret_token"`
	LogID           *string `json:"log_id,omitempty"            jsonschema:"gcp: ID of the log the events are written to, up to 511 characters. A new destination without one gets audit-events, GitLab's default. On an update, omit it to keep the log the destination has, or send an empty string to go back to audit-events"`
}

// StreamHeaderInput is one custom header of a new HTTP destination.
type StreamHeaderInput struct {
	Name   string  `json:"name"             jsonschema:"Name of the header, for example Authorization,required"`
	Value  *string `json:"value"            secret:"true" jsonschema:"Value of the header, up to 2000 characters. The streaming actions never show it, but GitLab writes it to its audit events when a later update changes the settings or the headers,required"`
	Active *bool   `json:"active,omitempty" jsonschema:"Whether GitLab sends the header with each event (default true)"`
}

// StreamHeaderUpdateInput is one custom header an update adds or changes.
type StreamHeaderUpdateInput struct {
	Name   string  `json:"name"             jsonschema:"Name of the header, for example Authorization,required"`
	Value  *string `json:"value,omitempty"  secret:"true" jsonschema:"New value of the header, up to 2000 characters. Required for a header the destination does not have. A header it has keeps its value when this is left out. GitLab writes the old and the new value to its audit events"`
	Active *bool   `json:"active,omitempty" jsonschema:"Whether GitLab sends the header with each event. A new header is sent by default and an existing one stays as it is"`
}

// streamConfig is the config GitLab stores for a destination, under its own
// keys. One struct holds the three categories, since each schema refuses the
// keys of the others and an unset one is left out.
type streamConfig struct {
	URL             string                        `json:"url,omitempty"`
	Headers         map[string]streamConfigHeader `json:"headers,omitempty"`
	AccessKeyID     string                        `json:"accessKeyXid,omitempty"`
	BucketName      string                        `json:"bucketName,omitempty"`
	AWSRegion       string                        `json:"awsRegion,omitempty"`
	GoogleProjectID string                        `json:"googleProjectIdName,omitempty"`
	ClientEmail     string                        `json:"clientEmail,omitempty"`
	LogID           string                        `json:"logIdName,omitempty"`
}

// streamConfigHeader is one custom header as config holds it. GitLab sends a
// header only when active is true in what it stores, so it is always written,
// although the schema calls true its default.
type streamConfigHeader struct {
	Value  string `json:"value"`
	Active bool   `json:"active"`
}

// readStreamConfig decodes the config GitLab answered. It stores one that was
// sent as text and parses it on the way out, and answers the text itself when
// it does not parse, so both shapes are read. The error never carries what
// was read, since the headers in it are credentials.
func readStreamConfig(raw json.RawMessage) (streamConfig, error) {
	document := []byte(raw)
	var text string
	if json.Unmarshal(raw, &text) == nil {
		document = []byte(text)
	}
	var config streamConfig
	if json.Unmarshal(document, &config) != nil {
		return streamConfig{}, errors.New("GitLab answered its settings in a shape this server does not read")
	}
	return config, nil
}

// streamSetting is one of [StreamSettings]: the category it belongs to, where
// the call and the stored config hold it, and what GitLab's schema accepts of
// it, said in words for a value it does not. A trimmed one is stored without
// the spaces around it, so it is sent, and compared with the stored one,
// without them. An empty value of one with a blank is sent as that value,
// which is what GitLab stores for it, so the question an update asks names
// where the events really go.
type streamSetting struct {
	name     string
	category string
	required bool
	trimmed  bool
	blank    string
	given    func(StreamSettings) *string
	stored   func(*streamConfig) *string
	accepts  func(string) bool
	needs    string
}

// The patterns of the three config schemas and of the two validators that add
// to them, at v19.7.0-ee.
var (
	streamURLPattern           = regexp.MustCompile(`^(https?://.+|\$[A-Za-z]+)`)
	streamAccessKeyPattern     = regexp.MustCompile(`^[a-zA-Z0-9_]{16,128}$`)
	streamBucketPattern        = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,62}$`)
	streamRegionPattern        = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,48}[a-z0-9])?$`)
	streamGoogleProjectPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
	streamLogPattern           = regexp.MustCompile(`^[0-9A-Za-z_/.-]+$`)
	streamHeaderNamePattern    = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,255}$")
	streamHeaderValuePattern   = regexp.MustCompile(`^(?:[[:graph:]\x{a1}-\x{ff}](?:[[:graph:]\x{a1}-\x{ff} \t]*[[:graph:]\x{a1}-\x{ff}])?)?$`)
)

// upToCharacters reports whether value has between one character and limit.
func upToCharacters(value string, limit int) bool {
	return value != "" && utf8.RuneCountInString(value) <= limit
}

// streamSettings are the settings of every category, in the order the
// parameters are documented in.
var streamSettings = []streamSetting{
	{
		name: "url", category: streamCategoryHTTP, required: true,
		given: func(s StreamSettings) *string { return s.URL }, stored: func(c *streamConfig) *string { return &c.URL },
		accepts: func(v string) bool {
			return upToCharacters(v, 255) && streamURLPattern.MatchString(v) && !strings.Contains(v, toolutil.RedactedSecretValue)
		},
		needs: "an http:// or https:// address of at most 255 characters, with the real values where this server shows " + toolutil.RedactedSecretValue,
	},
	{
		name: "access_key_id", category: streamCategoryAWS, required: true,
		given: func(s StreamSettings) *string { return s.AccessKeyID }, stored: func(c *streamConfig) *string { return &c.AccessKeyID },
		accepts: streamAccessKeyPattern.MatchString, needs: "16 to 128 letters, digits or underscores",
	},
	{
		name: "bucket_name", category: streamCategoryAWS, required: true,
		given: func(s StreamSettings) *string { return s.BucketName }, stored: func(c *streamConfig) *string { return &c.BucketName },
		accepts: streamBucketPattern.MatchString, needs: "1 to 63 lowercase letters, digits, dots or hyphens, starting with a letter or a digit",
	},
	{
		name: "aws_region", category: streamCategoryAWS, required: true, trimmed: true,
		given: func(s StreamSettings) *string { return s.AWSRegion }, stored: func(c *streamConfig) *string { return &c.AWSRegion },
		accepts: func(v string) bool { return streamRegionPattern.MatchString(strings.TrimSpace(v)) }, needs: "a region code such as us-east-1",
	},
	{
		name: "google_project_id", category: streamCategoryGCP, required: true,
		given: func(s StreamSettings) *string { return s.GoogleProjectID }, stored: func(c *streamConfig) *string { return &c.GoogleProjectID },
		accepts: streamGoogleProjectPattern.MatchString, needs: "6 to 30 lowercase letters, digits or hyphens, starting with a letter and not ending in a hyphen",
	},
	{
		name: "client_email", category: streamCategoryGCP, required: true,
		given: func(s StreamSettings) *string { return s.ClientEmail }, stored: func(c *streamConfig) *string { return &c.ClientEmail },
		accepts: func(v string) bool { return upToCharacters(v, 254) }, needs: "an email address of at most 254 characters",
	},
	{
		name: "log_id", category: streamCategoryGCP,
		given: func(s StreamSettings) *string { return s.LogID }, stored: func(c *streamConfig) *string { return &c.LogID },
		blank:   streamDefaultLogID,
		accepts: func(v string) bool { return v == "" || upToCharacters(v, 511) && streamLogPattern.MatchString(v) },
		needs:   "1 to 511 letters, digits, underscores, slashes, dots or hyphens, or empty for GitLab's default, " + streamDefaultLogID,
	},
}

// anyGiven reports whether the call names any setting of any category.
func (s StreamSettings) anyGiven() bool {
	return slices.ContainsFunc(streamSettings, func(setting streamSetting) bool { return setting.given(s) != nil })
}

// check refuses, under op, a setting GitLab's schema would not accept,
// without repeating its value.
func (s StreamSettings) check(op string) error {
	for _, setting := range streamSettings {
		if value := setting.given(s); value != nil && !setting.accepts(*value) {
			return fmt.Errorf("%s: %s must be %s", op, setting.name, setting.needs)
		}
	}
	return nil
}

// checkCategory refuses, under op, a setting of a category other than the
// destination's, and, for a destination whose config is written whole, one
// the category requires and the call leaves out.
func (s StreamSettings) checkCategory(op, category string, whole bool) error {
	for _, setting := range streamSettings {
		value := setting.given(s)
		if value != nil && setting.category != category {
			return fmt.Errorf("%s: %s is a setting of the %s category, and this destination's is %s: leave it out", op, setting.name, setting.category, category)
		}
		if value == nil && whole && setting.required && setting.category == category {
			return fmt.Errorf("%s: a destination of the %s category needs %s", op, category, setting.name)
		}
	}
	return nil
}

// apply writes the settings the call names over config.
func (s StreamSettings) apply(config *streamConfig) {
	for _, setting := range streamSettings {
		value := setting.given(s)
		if value == nil {
			continue
		}
		stored := setting.stored(config)
		*stored = *value
		if setting.trimmed {
			*stored = strings.TrimSpace(*value)
		}
		*stored = cmp.Or(*stored, setting.blank)
	}
}

// checkStreamCategory refuses a category GitLab does not have.
func checkStreamCategory(op, category string) error {
	if !slices.Contains(streamCategories, category) {
		return fmt.Errorf("%s: %w", op, toolutil.ErrInvalidEnum("category", category, streamCategories))
	}
	return nil
}

// checkStreamName refuses a name longer than GitLab stores. An empty one is
// passed on, since GitLab stores it.
func checkStreamName(op string, name *string) error {
	if name != nil && utf8.RuneCountInString(*name) > streamMaxName {
		return fmt.Errorf("%s: name is longer than the %d characters GitLab accepts", op, streamMaxName)
	}
	return nil
}

// checkStreamSecret refuses a secret_token GitLab would, for the category it
// is sent to. It never repeats the value.
func checkStreamSecret(op, category string, secret *string) error {
	if secret == nil {
		return nil
	}
	length := utf8.RuneCountInString(*secret)
	if category == streamCategoryHTTP {
		if length < streamMinHTTPToken || length > streamMaxHTTPToken {
			return fmt.Errorf("%s: secret_token of an http destination must have %d to %d characters, and this one has %d", op, streamMinHTTPToken, streamMaxHTTPToken, length)
		}
		return nil
	}
	if strings.TrimSpace(*secret) == "" {
		return fmt.Errorf("%s: secret_token cannot be empty for a destination of the %s category, which signs in with it", op, category)
	}
	if length > streamMaxSecret {
		return fmt.Errorf("%s: secret_token is longer than the %d characters GitLab accepts", op, streamMaxSecret)
	}
	return nil
}

// checkStreamHeaders refuses, under op, a list of headers GitLab would refuse
// or would store without checking: it holds the value of a header only when
// the name is one its schema knows, so a name that is not a header's reaches
// the request it builds. Names are compared without case, as HTTP reads them.
func checkStreamHeaders(op string, headers []StreamHeaderUpdateInput) error {
	if headers != nil && len(headers) == 0 {
		return fmt.Errorf("%s: headers is an empty list: leave it out to send no custom header, or to keep the ones the destination has", op)
	}
	seen := make(map[string]bool, len(headers))
	for i, header := range headers {
		if !streamHeaderNamePattern.MatchString(header.Name) {
			return fmt.Errorf("%s: headers[%d].name must be a header name of 1 to 255 letters, digits or any of !#$%%&'*+.^_`|~-", op, i)
		}
		folded := strings.ToLower(header.Name)
		if seen[folded] {
			return fmt.Errorf("%s: headers names %s twice, and a header name is read without case", op, header.Name)
		}
		seen[folded] = true
		if header.Value != nil && !acceptsHeaderValue(*header.Value) {
			return fmt.Errorf("%s: headers[%d].value, of %s, must have at most %d characters, with no line break, no other control character and no space at either end", op, i, header.Name, streamMaxHeaderValue)
		}
	}
	return nil
}

// acceptsHeaderValue reports whether GitLab's schema accepts value for a
// header. It accepts an empty one.
func acceptsHeaderValue(value string) bool {
	return utf8.RuneCountInString(value) <= streamMaxHeaderValue && streamHeaderValuePattern.MatchString(value)
}

// checkRemovedHeaders refuses, under op, a remove_headers GitLab could not be
// asked for: an empty one, and one that names a header the same call sets.
func checkRemovedHeaders(op string, remove []string, set []StreamHeaderUpdateInput) error {
	if remove != nil && len(remove) == 0 {
		return fmt.Errorf("%s: remove_headers is an empty list: leave it out to remove no header", op)
	}
	for _, name := range remove {
		if slices.ContainsFunc(set, func(header StreamHeaderUpdateInput) bool { return strings.EqualFold(header.Name, name) }) {
			return fmt.Errorf("%s: headers and remove_headers both name %s: send it in one of them", op, name)
		}
	}
	return nil
}

// headerEdit is what setting and removing headers did to the ones a
// destination had: the names whose value was replaced and the names removed,
// which are the two ways the value of a header stops being sent.
type headerEdit struct {
	replaced []string
	removed  []string
}

// editHeaders removes and sets headers on config, and keeps every other one
// with the value it has. GitLab replaces config whole on an update, so a
// header left out of what is sent is a header deleted, and the caller cannot
// see that: no streaming action shows the values. The names are matched without case,
// and one that is set takes the spelling the call gave it.
func (c *streamConfig) editHeaders(op string, set []StreamHeaderUpdateInput, remove []string) (headerEdit, error) {
	headers := make(map[string]streamConfigHeader, len(c.Headers))
	spelled := make(map[string]string, len(c.Headers))
	for name, header := range c.Headers {
		headers[name] = header
		spelled[strings.ToLower(name)] = name
	}
	var edit headerEdit
	for _, name := range remove {
		stored, has := spelled[strings.ToLower(name)]
		if !has {
			return headerEdit{}, fmt.Errorf("%s: remove_headers names a header the destination does not have, or names it twice: %s", op, name)
		}
		delete(headers, stored)
		delete(spelled, strings.ToLower(name))
		edit.removed = append(edit.removed, stored)
	}
	for _, header := range set {
		stored, has := spelled[strings.ToLower(header.Name)]
		next, err := nextHeader(op, header, headers[stored], has)
		if err != nil {
			return headerEdit{}, err
		}
		if has && next.Value != headers[stored].Value {
			edit.replaced = append(edit.replaced, header.Name)
		}
		delete(headers, stored)
		headers[header.Name] = next
	}
	if len(headers) > streamMaxHeaders {
		return headerEdit{}, fmt.Errorf("%s: the destination would have %d custom headers, and GitLab accepts %d", op, len(headers), streamMaxHeaders)
	}
	c.Headers = headers
	return edit, nil
}

// nextHeader is a header as the destination will hold it: what the call says
// of it over what is stored, or, for one the destination does not have, over
// a header that is sent.
func nextHeader(op string, header StreamHeaderUpdateInput, stored streamConfigHeader, has bool) (streamConfigHeader, error) {
	next := stored
	if !has {
		if strings.EqualFold(header.Name, streamTokenHeader) {
			return streamConfigHeader{}, fmt.Errorf("%s: headers cannot add %s, which GitLab sends itself with the value of secret_token", op, streamTokenHeader)
		}
		if header.Value == nil {
			return streamConfigHeader{}, fmt.Errorf("%s: the destination has no header %s, so headers has to give its value", op, header.Name)
		}
		next.Active = true
	}
	if header.Value != nil {
		next.Value = *header.Value
	}
	if header.Active != nil {
		next.Active = *header.Active
	}
	return next, nil
}

// StreamHeader is a custom header of a destination as this server publishes
// it: that it has a value, never which.
type StreamHeader struct {
	Name     string `json:"name"`
	Active   bool   `json:"active"`
	ValueSet bool   `json:"value_set"`
}

// publishedHeaders are the headers of config without their values, by name.
func (c *streamConfig) publishedHeaders() []StreamHeader {
	headers := make([]StreamHeader, 0, len(c.Headers))
	for name, header := range c.Headers {
		headers = append(headers, StreamHeader{Name: name, Active: header.Active, ValueSet: header.Value != ""})
	}
	slices.SortFunc(headers, func(a, b StreamHeader) int { return strings.Compare(a.Name, b.Name) })
	return headers
}

// publishedStreamURL is a destination's address as this server publishes it:
// the scheme, host and path, with the user, the query values and the fragment
// replaced by [toolutil.RedactedSecretValue], where a receiver that takes its
// token in the address keeps it.
func publishedStreamURL(address string) string {
	type published struct {
		URL string `json:"url" secret:"url"`
	}
	answer := toolutil.RedactSecretParams(reflect.TypeFor[published](), map[string]any{"url": address})
	text, _ := answer["url"].(string)
	return text
}
