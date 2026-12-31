// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Get.

// GetInput is the input for getting application settings. GitLab answers with
// every setting and takes no filter; Names narrows what the caller is given.
type GetInput struct {
	Names []string `json:"names,omitempty" jsonschema:"Only the settings whose name contains one of these (e.g. two_factor, signup_enabled), with what the ones this server describes take and do. undescribed_settings lists the others. One this instance does not take says what it needs. Omit for every setting with its value alone."`
}

// GetOutput contains the application settings object GitLab answered with, as
// a JSON map keyed the way the instance spells it. The map is left out rather
// than written as null when there is none, since the output schema types it
// as an object and null fails it.
//
// About is set for a read of named settings: what the server knows of the ones
// it describes, those GitLab takes and does not send back included, and what
// the ones this instance does not take need ([notTaken]).
type GetOutput struct {
	toolutil.HintableOutput
	Settings map[string]any    `json:"settings,omitempty"`
	About    map[string]string `json:"about,omitempty"`
	// Undescribed are the matched settings About says nothing of.
	Undescribed []string `json:"undescribed_settings,omitempty"`
}

// Get retrieves the current application settings (admin-only).
//
// The map is decoded from the captured response (ADR-0021) rather than from
// the settings struct client-go decoded, because this is the one endpoint
// whose whole value is "tell me everything this instance has set" and that
// struct is a model of the settings rather than the settings. Measured against
// the pinned live record (GitLab 19.3.1-ee), the entity exposes 648 field names
// and client-go's Settings carries 424: re-encoding the struct dropped 253 of
// the keys the instance sent and, since one field of the struct has omitempty,
// added 29 keys it never mentioned, each at a plausible zero value. So a model
// asking "is abuse notification configured?" read an empty string GitLab had
// not said anything about, and a setting newer than the SDK's struct answered
// "GitLab does not have that setting".
//
// The SDK call is unchanged, so the route, the options and the retries stay
// what client-go makes them, and its own decode still refuses a body that is
// not the settings object before this reads the same bytes.
//
// The credentials of the object are hidden ([publishedSettings]): GitLab sends
// an administrator the keys and tokens the instance signs in to other services
// with, and what this returns is read by a model and kept in its transcript.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (output GetOutput, err error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	if _, _, err = client.GL().Settings.GetSettings(gl.WithContext(ctx)); err != nil {
		return output, toolutil.WrapErrWithStatusHint("settings_get", err, http.StatusForbidden,
			"requires administrator access; this is an instance-wide endpoint. Not available on GitLab.com SaaS")
	}

	values, err := readCapturedSettings(captured)
	if err != nil {
		return output, toolutil.WrapErr("settings_get", err)
	}

	published := publishedSettings(values)
	if wanted := wantedNames(input.Names); len(wanted) > 0 {
		return narrowed(published, wanted, notTaken(client))
	}
	output.Settings = published
	return output, nil
}

// Update.

// UpdateInput is the input for updating application settings.
// Settings is a map of setting keys to their new values,
// matching the JSON field names from the GitLab API (snake_case).
type UpdateInput struct {
	Settings map[string]any `json:"settings" jsonschema:"Map of setting_name to new value. Use snake_case keys matching GitLab API fields (e.g. signup_enabled, default_project_visibility, max_artifacts_size). The patch is all or nothing: an unknown name or a value a setting does not take is refused with what it takes and nothing is sent. The properties below are not all of them: they are settings known to lock users out or delete data, and settings with a closed list of values. Any other is taken as well and may have such an effect too, except one only a GitLab edition or tier this instance does not have takes, which is refused with what it needs. admin.settings_get with names describes some of the others and lists the ones it does not in undescribed_settings. Read GitLab's documentation before changing one of those.,required" secret:"names"`
}

// UpdateOutput contains the application settings object GitLab answered the
// update with, keyed the way the instance spells it, and the settings of the
// patch that object does not hold as they were sent ([unconfirmedSettings]).
type UpdateOutput struct {
	toolutil.HintableOutput
	Settings    map[string]any `json:"settings,omitempty"`
	Unconfirmed []string       `json:"unconfirmed_settings,omitempty"`
}

// Update modifies application settings (admin-only).
//
// It accepts a map of setting keys and values and sends them in one request:
// the settings client-go's UpdateSettingsOptions models through it, the nulls
// among them, which that struct leaves out, by hand ([clearSettings]), and the
// ones it does not model ([unmodeledSettingParams]) beside them.
//
// A patch is all or nothing. encoding/json drops a member its target does not
// carry without a word, and GitLab drops a param its route does not declare
// the same way, so a patch naming either used to be answered 200 and reported
// to the model as a reconfiguration that never happened in full. Whatever
// cannot be sent as written ([unsendable]) is therefore named and the whole
// patch refused before anything is sent: a half-applied patch reported as
// applied is the one outcome worth refusing for, which is the condition this
// repository states for preferring a refusal to a decode that fails open.
//
// The answer is read from the captured response for the reason [Get] is.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (output UpdateOutput, err error) {
	if refused := unsendableSettings(input.Settings); refused.count() > 0 {
		return output, refused.refusal(len(input.Settings))
	}

	raw, err := json.Marshal(input.Settings)
	if err != nil {
		return output, toolutil.WrapErrWithMessage("settings_update", fmt.Errorf("marshal input: %w", err))
	}

	var opts gl.UpdateSettingsOptions
	if err = json.Unmarshal(raw, &opts); err != nil {
		return output, toolutil.WrapErrWithMessage("settings_update", fmt.Errorf("unmarshal to options: %w", err))
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	if _, _, err = client.GL().Settings.UpdateSettings(&opts, gl.WithContext(ctx),
		clearSettings(input.Settings),
		toolutil.SendUnmodeledParams(unmodeledSettingParams(input.Settings))); err != nil {
		// Every name was checked before the request, so a 400 is about a value.
		return output, toolutil.WrapErrWithStatusHint("settings_update", err, http.StatusBadRequest,
			"every name in this patch is a setting GitLab takes, so it refused a value, and its message says which and why; correct that one and send the patch again, or use admin.settings_get to see what the settings hold now")
	}

	values, err := readCapturedSettings(captured)
	if err != nil {
		return output, toolutil.WrapErrWithMessage("settings_update", err)
	}

	output.Settings = publishedSettings(values)
	output.Unconfirmed = unconfirmedSettings(input.Settings, values)
	return output, nil
}

// readCapturedSettings is the reader Get and Update call. It is a test seam:
// since no answer through the transport can make [capturedSettings] fail (see
// below), the handlers' branch for a read that failed is driven by a test
// standing in for one here.
var readCapturedSettings = capturedSettings // test seam

// capturedSettings reads the settings object out of the answer GitLab sent,
// which is the whole published surface of both handlers and not a field beside
// it. A body that does not decode is reported rather than swallowed.
//
// No answer can actually reach that report, and the reason is worth writing
// down because it is not the usual one: client-go's Settings.UnmarshalJSON
// decodes the whole body into a map[string]any of its own before it fills its
// struct, so every body this map refuses the SDK has already refused, one
// decode earlier. The guard stays because a reader is answerable for what it
// decodes, not because a live exchange can trip it.
func capturedSettings(capture *gitlabclient.ResponseCapture) (map[string]any, error) {
	var values map[string]any
	if err := capture.Decode(&values); err != nil {
		return nil, err
	}
	return values, nil
}

// maxNamedSettings bounds how many entries of each kind a refusal spells out.
// A patch naming hundreds of unknown settings would otherwise answer with a
// wall of names a model pays to read, and the first twenty are enough to show
// what the refusal is about.
const maxNamedSettings = 20

// unsendable is what a patch holds that cannot be sent as written, by the
// reason, each entry in the words the refusal gives it.
type unsendable struct {
	// unknown are the names neither client-go nor [describedSettings] has.
	unknown []string
	// undeclared are the settings client-go models and the update route does
	// not declare ([undeclaredSettingKeys]), which GitLab would discard.
	undeclared []string
	// renamed are the names another one replaced ([renamedSettings]).
	renamed []string
	// misfits are the settings given a value they do not take, a null of one
	// [clearableSettings] does not list and a null inside one ([nullsInside])
	// included.
	misfits []string
	// lost are the object settings holding a member that would be dropped
	// ([settingSpec.lostMembers]).
	lost []string
	// hidden are the settings given the value an answer hid a credential
	// behind ([holdsHiddenValue]).
	hidden []string
}

// unsendableSettings reads a patch for what cannot be sent as written. A
// setting of [describedSettings] is held to its row, whether or not client-go
// models it. The value of any other one client-go models is left to its options
// struct and to GitLab, but for a null, which that struct would leave out in
// silence or, inside a list or a map, turn into a value, and for the members of
// an object, which it and GitLab drop the same way.
func unsendableSettings(patch map[string]any) unsendable {
	var found unsendable
	modeled, clearable := modeledSettingKeys(), clearableSettings().Set
	for _, key := range slices.Sorted(maps.Keys(patch)) {
		name := strings.ToLower(key)
		if holdsHiddenValue(patch[key]) {
			found.hidden = append(found.hidden, key)
			continue
		}
		if _, ok := modeled[name]; ok {
			_, dropped := undeclaredSettingKeys[name]
			_, clears := clearable[name]
			spec, described := describedSettings[name]
			switch {
			case dropped:
				found.undeclared = append(found.undeclared, key)
			case described && !spec.accepts(patch[key]):
				found.misfits = append(found.misfits, spec.misfit(key))
			case patch[key] == nil && !clears:
				found.misfits = append(found.misfits, fmt.Sprintf(takesNoNull, key))
			default:
				object, held := modeledObjects[name]
				found.lost = withLost(found.lost, object.lostMembers(key, patch[key], true))
				if nulls := nullsInside(key, patch[key]); !held && len(nulls) > 0 {
					found.misfits = append(found.misfits, fmt.Sprintf("%s takes no null inside it (%s): send the value each has to hold or leave it out", key, strings.Join(nulls, ", ")))
				}
			}
			continue
		}
		if present, ok := renamedSettings[key]; ok {
			found.renamed = append(found.renamed, fmt.Sprintf("for %s, send %s", key, present))
			continue
		}
		spec, ok := describedSettings[key]
		switch {
		case !ok:
			found.unknown = append(found.unknown, key)
		case !spec.accepts(patch[key]):
			found.misfits = append(found.misfits, spec.misfit(key))
		default:
			found.lost = withLost(found.lost, spec.lostMembers(key, patch[key], false))
		}
	}
	return found
}

// nullsInside names, by its path from path, every null inside a list or an
// object. client-go's options struct holds those settings as lists and maps of
// plain values, so it would send false, 0 or "" in a null's place: a Kroki
// format turned off, or a storage no new project goes to.
func nullsInside(path string, value any) []string {
	var nulls []string
	inside := func(at string, item any) {
		if item == nil {
			nulls = append(nulls, at)
			return
		}
		nulls = append(nulls, nullsInside(at, item)...)
	}
	switch typed := value.(type) {
	case []any:
		for i, item := range typed {
			inside(fmt.Sprintf("%s[%d]", path, i), item)
		}
	case map[string]any:
		for _, member := range slices.Sorted(maps.Keys(typed)) {
			inside(path+"."+member, typed[member])
		}
	}
	return nulls
}

// withLost adds the members one setting would lose to the ones of the settings
// before it, as one entry, so that [unsendable.count] goes on counting keys of
// the patch.
func withLost(lost, members []string) []string {
	if len(members) == 0 {
		return lost
	}
	return append(lost, strings.Join(members, ", and "))
}

// count is how many keys of the patch cannot be sent.
func (u unsendable) count() int {
	return len(u.unknown) + len(u.undeclared) + len(u.renamed) + len(u.misfits) + len(u.lost) + len(u.hidden)
}

// refusal names what cannot be sent under its reason, and says what to do
// about it. It never repeats a value, which can be a credential.
func (u unsendable) refusal(patched int) error {
	var named strings.Builder
	for _, reason := range []struct {
		says    string
		entries []string
	}{
		{says: "Names this server knows no setting by, so check the spelling, which is lower case: ", entries: u.unknown},
		{says: "Keys GitLab's update route does not take, which it drops although the client models them: ", entries: u.undeclared},
		{says: "Names that no longer work: ", entries: u.renamed},
		{says: "Values that cannot be sent: ", entries: u.misfits},
		{says: "Members that would be dropped without an error, the rest of the object applied without them: ", entries: u.lost},
		{says: toolutil.RedactedSecretValue + " is what this server shows in place of a credential, or of the user, password and query values of a URL, and GitLab would store it as written, so send the value it stands for: ", entries: u.hidden},
	} {
		if len(reason.entries) > 0 {
			named.WriteString(" " + reason.says + namedSettings(reason.entries) + ".")
		}
	}
	return fmt.Errorf("settings_update: %d of the %d keys in this patch cannot be sent as written, so nothing was sent and no setting changed.%s Correct or remove them, then send the patch again",
		u.count(), patched, named.String())
}

// namedSettings spells out up to [maxNamedSettings] entries and counts the
// rest.
func namedSettings(entries []string) string {
	named, tail := entries, ""
	if len(named) > maxNamedSettings {
		tail = fmt.Sprintf(" and %d more", len(named)-maxNamedSettings)
		named = named[:maxNamedSettings]
	}
	return strings.Join(named, "; ") + tail
}

// undeclaredSettingKeys are the settings client-go's update options model and
// GitLab's PUT /application/settings does not declare, as the pinned live
// record of GitLab 19.7.0 and client-go v3.81.0 have them. GitLab's handler
// reads the declared params alone, so a patch naming one of these beside a
// setting it takes is applied without it and answered 200.
//
// The list is written out because the server does not carry the record, and
// TestUndeclaredSettingKeys_AreTheModeledKeysTheUpdateRouteDoesNotDeclare
// holds it to both: a client-go release that models another such setting, or
// a GitLab release that declares or retires one, fails that test until the
// list follows. It retires when client-go stops modeling them.
var undeclaredSettingKeys = map[string]struct{}{
	"autocomplete_users":                                   {},
	"autocomplete_users_unauthenticated":                   {},
	"ci_partitions_size_limit":                             {},
	"container_registry_import_created_before":             {},
	"container_registry_import_max_retries":                {},
	"container_registry_import_max_step_duration":          {},
	"container_registry_import_max_tags_count":             {},
	"container_registry_import_start_max_retries":          {},
	"container_registry_import_target_plan":                {},
	"delayed_group_deletion":                               {},
	"delayed_project_deletion":                             {},
	"enforce_pat_expiration":                               {},
	"enforce_ssh_key_expiration":                           {},
	"help_text":                                            {},
	"housekeeping_bitmaps_enabled":                         {},
	"in_product_marketing_emails_enabled":                  {},
	"pseudonymizer_enabled":                                {},
	"repository_storages":                                  {},
	"send_user_confirmation_email":                         {},
	"sign_in_text":                                         {},
	"suggest_pipeline_enabled":                             {},
	"throttle_unauthenticated_git_lfs_enabled":             {},
	"throttle_unauthenticated_git_lfs_period_in_seconds":   {},
	"throttle_unauthenticated_git_lfs_requests_per_period": {},
	"user_email_lookup_limit":                              {},
	"web_ide_clientside_preview_enabled":                   {},
}

// modeledSettingKeys is the set of setting names client-go's update options
// carry, read from the struct rather than listed here so that a client-go
// release modeling more settings widens what this tool accepts on its own.
//
// The names are keyed in lower case because that is the question being asked:
// not "is this the json tag" but "would encoding/json bind this member to a
// field", and under v1 semantics it matches a member to a field
// case-insensitively when no exact match exists.
var modeledSettingKeys = sync.OnceValue(func() map[string]struct{} {
	keys := make(map[string]struct{})
	collectModeledKeys(reflect.TypeFor[gl.UpdateSettingsOptions](), keys)
	return keys
})

// collectModeledKeys adds the names one struct binds to keys, descending into
// an embedded struct whose fields encoding/json promotes rather than placing
// under a key of their own. Nothing in the options struct is embedded today;
// the descent is here so that a client-go release that factors a group of
// settings into an embedded struct widens the set instead of silently
// narrowing what this tool accepts.
func collectModeledKeys(t reflect.Type, keys map[string]struct{}) {
	for field := range t.Fields() {
		// The order below is encoding/json's own, and the two rules it puts
		// before the exported check are the ones easy to get backwards: an
		// embedded struct of an unexported type still contributes, since its
		// own fields may be exported, and it contributes them under a name
		// when its tag gives one rather than promoting them.
		embedded := field.Type
		if embedded.Kind() == reflect.Pointer {
			embedded = embedded.Elem()
		}
		embeddedStruct := field.Anonymous && embedded.Kind() == reflect.Struct
		if !field.IsExported() && !embeddedStruct {
			continue
		}
		tag, tagged := field.Tag.Lookup("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" && embeddedStruct {
			collectModeledKeys(embedded, keys)
			continue
		}
		if !tagged || name == "" {
			name = field.Name
		}
		keys[strings.ToLower(name)] = struct{}{}
	}
}
