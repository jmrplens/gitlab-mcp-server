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
	"slices"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// answeredSettings says what of the settings object is not read by its name.
// GitLab answers an administrator with the credentials the instance holds for
// other services, and [toolutil.RedactSecretParams] hides every member named
// like one, and the user, query values and fragment of every value that is a
// URL, whatever the setting is called. The members declared here are the ones
// that rule gets wrong: named like a credential and none, or a URL whose
// address is worth reading.
type answeredSettings struct {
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
// [publishedSettings] puts in a credential's place, alone or inside a URL, so
// that sending it would store the marker as the credential. Prose that only
// mentions the word is a text like any other.
func holdsHiddenValue(value any) bool {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed) == toolutil.RedactedSecretValue ||
			slices.ContainsFunc(strings.Fields(typed), func(word string) bool {
				return strings.Contains(word, "://") && strings.Contains(word, toolutil.RedactedSecretValue)
			})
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
		spec := unmodeledSettings[name]
		// A null that puts the default back is answered with the default.
		putBack := spec.resets && patch[key] == nil
		if !present || !putBack && !confirms(patch[key], answered, len(spec.values) > 0) {
			unconfirmed = append(unconfirmed, name)
		}
	}
	return unconfirmed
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

// narrowed returns the settings whose name holds one of wanted, and what the
// server knows of every setting so named, one GitLab does not send back
// included.
func narrowed(values map[string]any, wanted []string) (settings map[string]any, about map[string]string, err error) {
	isWanted := func(name string) bool {
		return slices.ContainsFunc(wanted, func(part string) bool { return strings.Contains(name, part) })
	}
	settings, about = map[string]any{}, map[string]string{}
	for name, value := range values {
		if isWanted(name) {
			settings[name] = value
		}
	}
	for name, spec := range knownSettings() {
		if isWanted(name) {
			about[name] = spec.describe()
		}
	}
	if len(settings)+len(about) == 0 {
		return nil, nil, fmt.Errorf("settings_get: no setting of this instance has a name that contains %s. Names are in snake_case; send a shorter part of one, or no names for every setting",
			namedSettings(wanted))
	}
	return settings, about, nil
}
