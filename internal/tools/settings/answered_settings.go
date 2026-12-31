// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// answered_settings.go reads the settings object GitLab answers with: what of
// it is a credential and is not published, which of its settings a caller
// asked for, and whether it holds what a patch sent.

package settings

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// answeredSettings says what of the settings object is not read by its name.
// GitLab answers an administrator with the credentials the instance holds for
// other services, and [toolutil.RedactSecretParams] hides every member named
// like one, and the user, query values and fragment of every value that is a
// URL, whatever the setting is called. The members declared here are the ones
// that rule gets wrong: named like a credential and none, a URL whose address
// is worth reading, or the URL templates GitLab puts in every project's Code
// menu, whose {url} placeholder is a query value and which are changed by
// sending the whole list back.
type answeredSettings struct {
	CodeDropdownCustomClients              any `json:"code_dropdown_custom_clients"`
	GranularTokensEnforcedAfter            any `json:"granular_tokens_enforced_after"`
	InstanceTokenPrefix                    any `json:"instance_token_prefix"`
	PersonalAccessTokenPrefix              any `json:"personal_access_token_prefix"`
	SecretDetectionRevocationTokenTypesURL any `json:"secret_detection_revocation_token_types_url" secret:"url"`
	SecretDetectionServiceURL              any `json:"secret_detection_service_url" secret:"url"`
	SecretDetectionTokenRevocationURL      any `json:"secret_detection_token_revocation_url" secret:"url"`
	SentryClientsideDSN                    any `json:"sentry_clientside_dsn"`
}

// publishedSettings is the settings object with every credential replaced by
// [toolutil.RedactedSecretValue]. An empty one stays empty, which says there
// is none.
func publishedSettings(values map[string]any) map[string]any {
	return toolutil.RedactSecretParams(reflect.TypeFor[answeredSettings](), values)
}

// holdsHiddenValue reports whether a value of a patch carries what
// [publishedSettings] puts in a credential's place, alone, inside a URL or as
// one address of a list, so that sending it would store the marker as the
// credential. Prose that only mentions the word is a text like any other, and
// so is a link with the word in its path or its host, where no answer puts it.
func holdsHiddenValue(value any) bool {
	switch typed := value.(type) {
	case string:
		return listsTheMarker(typed) || markerInAddress.MatchString(typed) || markerInRelativeAddress.MatchString(typed)
	case []any:
		return slices.ContainsFunc(typed, holdsHiddenValue)
	case map[string]any:
		for _, member := range typed {
			if holdsHiddenValue(member) {
				return true
			}
		}
	}
	return false
}

// listsTheMarker reports whether text is the marker, or a comma-separated list
// of URLs with the marker as one whole entry, which is what
// [toolutil.RedactSecretParams] leaves of an address it cannot read. An entry
// is one word, so a sentence with commas is no such list.
func listsTheMarker(text string) bool {
	marked, others := false, false
	for entry := range strings.SplitSeq(text, ",") {
		words := strings.Fields(entry)
		switch {
		case len(words) > 1:
			return false
		case slices.Contains(words, toolutil.RedactedSecretValue):
			marked = true
		case len(words) == 1:
			others = true
		}
	}
	return marked && (!others || strings.Contains(text, "://"))
}

// markedQueryValue matches the query of an address up to a value that is the
// marker, whatever follows it.
const markedQueryValue = `\?(?:[^\s#]*&)?[^\s=&#]*=` + toolutil.RedactedSecretValue

// markedUser matches the user of an address, from its two slashes, that is the
// marker or whose password is.
const markedUser = `//(?:` + toolutil.RedactedSecretValue + `(?::[^\s/?#]*)?|[^\s/?#]*:` + toolutil.RedactedSecretValue + `)@`

// markerInAddress matches an address with a scheme, anywhere in a text, that
// holds the marker where [toolutil.RedactSecretParams] writes it inside a URL:
// as the user, as a whole query value or as the whole fragment. A marker in
// the password is matched as well. It reads the text rather than parsing each
// address, since a comma can separate two or belong to one, and Markdown and
// HTML write one between brackets or quotes, which end the value here.
var markerInAddress = regexp.MustCompile(`:(?:` + markedUser + `|` +
	`//[^\s#]*` + markedQueryValue + `(?:[&#,)\]>"'\s]|$)|` +
	`//[^\s#]*#` + toolutil.RedactedSecretValue + `(?:[,)\]>"'\s]|$))`)

// markerInRelativeAddress matches a text that is one address with no scheme,
// which GitLab takes for grafana_url, with the marker as the user, as a query
// value or as the fragment.
var markerInRelativeAddress = regexp.MustCompile(`^\s*(?:` + markedUser + `\S*|[^\s#]*(?:` +
	markedQueryValue + `(?:[&#]\S*)?|#` + toolutil.RedactedSecretValue + `))\s*$`)

// unconfirmedSettings are the settings of a patch the answer does not hold as
// they were sent, in order. GitLab saves what it accepts and answers 200
// whatever it dropped, so its answer is the only sign of a setting the license
// or the edition does not carry.
//
// Only a value GitLab has no other way to write is compared: true or false, a
// number, and text on a closed list. It rewrites free text, lists and objects
// as it saves them, so for those a difference says nothing, and only an answer
// with nothing where something was sent, or the reverse, does.
func unconfirmedSettings(patch, answer map[string]any) []string {
	var unconfirmed []string
	for _, key := range slices.Sorted(maps.Keys(patch)) {
		name := strings.ToLower(key)
		answered, present := answer[name]
		spec := describedSettings[name]
		// A null that puts the default back is answered with the default, and
		// so is an empty hostname for private commit emails. GitLab saves "all"
		// protocols for Git as an empty text.
		putBack := spec.resets && patch[key] == nil ||
			name == "commit_email_hostname" && isUnset(patch[key]) ||
			name == "enabled_git_access_protocol" && patch[key] == "all" && isUnset(answered)
		if !present || !putBack && !confirms(asAnswered(name, patch[key]), answered, len(spec.values) > 0) {
			unconfirmed = append(unconfirmed, name)
		}
	}
	return unconfirmed
}

// bytesPerMegabyte is what GitLab multiplies repository_size_limit by.
const bytesPerMegabyte = 1024 * 1024

// asAnswered is a value sent for a setting in the unit GitLab answers it in.
// repository_size_limit alone has two: it is sent in megabytes and saved, and
// answered, in bytes (ee/app/services/ee/application_settings/update_service.rb
// at v19.7.0-ee).
func asAnswered(name string, sent any) any {
	if number, isNumber := asNumber(sent); isNumber && name == "repository_size_limit" {
		return number * bytesPerMegabyte
	}
	return sent
}

// confirms reports whether answered can be what GitLab says of a setting it
// saved as sent. closed says the setting is held to a closed list of values.
func confirms(sent, answered any, closed bool) bool {
	if isUnset(sent) || isUnset(answered) {
		return isUnset(sent) && isUnset(answered)
	}
	if number, isNumber := asNumber(sent); isNumber {
		other, alsoNumber := asNumber(answered)
		return !alsoNumber || number == other
	}
	switch typed := sent.(type) {
	case bool:
		other, isFlag := answered.(bool)
		return !isFlag || typed == other
	case string:
		return !closed || typed == answered
	}
	return true
}

// isUnset reports whether value is one of the ways GitLab writes a setting
// with nothing in it.
func isUnset(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return typed == ""
	case []any:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	}
	return false
}

// wantedNames are the names a read asks for, in the spelling settings have.
func wantedNames(names []string) []string {
	wanted := make([]string, 0, len(names))
	for _, name := range names {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
			wanted = append(wanted, name)
		}
	}
	return wanted
}

// narrowed returns the settings whose name holds one of wanted, what the
// server knows of every setting so named, one GitLab does not send back
// included, and the names it has no description of, among them the settings the
// update takes whether or not GitLab sends them back. reasons are the settings
// this instance does not take, each with why ([notTaken]), which is said of one
// in front of what it does.
func narrowed(values map[string]any, wanted []string, reasons map[string]string) (GetOutput, error) {
	isWanted := func(name string) bool {
		return slices.ContainsFunc(wanted, func(part string) bool { return strings.Contains(name, part) })
	}
	known := knownSettings()
	out := GetOutput{Settings: map[string]any{}, About: map[string]string{}}
	undescribed := map[string]struct{}{}
	for name, value := range values {
		if !isWanted(name) {
			continue
		}
		out.Settings[name] = value
		if _, described := known[name]; !described {
			undescribed[name] = struct{}{}
		}
	}
	for name := range modeledSettingKeys() {
		_, described := known[name]
		_, refused := undeclaredSettingKeys[name]
		if isWanted(name) && !described && !refused {
			undescribed[name] = struct{}{}
		}
	}
	for name, spec := range known {
		if isWanted(name) {
			out.About[name] = spec.describe()
		}
	}
	for name, reason := range reasons {
		if isWanted(name) {
			out.About[name] = strings.TrimSpace(reason + " " + out.About[name])
			delete(undescribed, name)
		}
	}
	out.Undescribed = slices.Sorted(maps.Keys(undescribed))
	if len(out.Settings)+len(out.About)+len(out.Undescribed) == 0 {
		return GetOutput{}, fmt.Errorf("settings_get: no setting of this instance has a name that contains %s. Names are in snake_case; send a shorter part of one, or no names for every setting",
			namedSettings(wanted))
	}
	return out, nil
}
