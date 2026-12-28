// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_specs_test.go holds the specs of the streaming actions to the
// semantics each surface reads from them and to the handlers behind them.

package auditevents

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestStreamSpecs_Semantics holds every streaming action to its tier and to
// the two properties a client asks about: whether it only reads, and whether
// it needs a confirmation.
func TestStreamSpecs_Semantics(t *testing.T) {
	type semantics struct{ readOnly, destructive bool }
	want := map[string]semantics{}
	for _, scope := range []string{"group", "instance"} {
		want["stream_list_"+scope] = semantics{readOnly: true}
		want["stream_create_"+scope] = semantics{destructive: true}
		want["stream_update_"+scope] = semantics{}
		want["stream_delete_"+scope] = semantics{destructive: true}
		want["stream_event_allow_add_"+scope] = semantics{destructive: true}
		want["stream_event_allow_remove_"+scope] = semantics{destructive: true}
		want["stream_event_deny_add_"+scope] = semantics{destructive: true}
		want["stream_event_deny_remove_"+scope] = semantics{destructive: true}
		want["stream_namespace_filter_create_"+scope] = semantics{destructive: true}
		want["stream_namespace_filter_delete_"+scope] = semantics{destructive: true}
	}
	got := map[string]semantics{}
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	for _, spec := range append(streamSpecs(client), streamFilterSpecs(client)...) {
		got[spec.Name] = semantics{readOnly: spec.ReadOnly, destructive: spec.Destructive}
		t.Run(spec.Name, func(t *testing.T) {
			if spec.Edition != "ultimate" || spec.OwnerPackage != "auditevents" || spec.IndividualTool.Name != "gitlab_audit_event_"+spec.Name {
				t.Errorf("edition %q, owner %q, tool %q", spec.Edition, spec.OwnerPackage, spec.IndividualTool.Name)
			}
		})
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("semantics = %v, want %v", got, want)
	}
	if described := len(streamMeta) + len(streamFilterMeta); described != len(want) {
		t.Errorf("the metadata describes %d actions, want the %d there are", described, len(want))
	}
}

// TestStreamFilterSpecs_Usage_SaysWhatHappensToTheEvents holds each filter
// action to the sentence a caller needs before using it: what an empty
// allowlist lets through, and that events held back are not sent later.
func TestStreamFilterSpecs_Usage_SaysWhatHappensToTheEvents(t *testing.T) {
	want := map[string]string{
		"stream_event_allow_add": "an empty allowlist lets every type through", "stream_event_allow_remove": "the destination is sent every type again",
		"stream_event_deny_add": "never sent later", "stream_event_deny_remove": "sent the events of those types again",
		"stream_namespace_filter_create": "never sent later", "stream_namespace_filter_delete": "unless it was the last filter",
	}
	for _, spec := range streamFilterSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		t.Run(spec.Name, func(t *testing.T) {
			sentence, known := want[strings.TrimSuffix(strings.TrimSuffix(spec.Name, "_group"), "_instance")]
			if !known || !strings.Contains(spec.Usage, sentence) {
				t.Errorf("usage lacks %q: %s", sentence, spec.Usage)
			}
		})
	}
}

// TestDefinitionSpecs_IsAPremiumRead holds the list of event types to the
// tier GitLab documents it at, below that of the streaming it serves.
func TestDefinitionSpecs_IsAPremiumRead(t *testing.T) {
	specs := definitionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))
	if len(specs) != 1 || specs[0].Name != "kind_catalog_list" || specs[0].Edition != "premium" || !specs[0].ReadOnly || specs[0].Destructive {
		t.Errorf("specs = %+v, want one Premium read", specs)
	}
}

// TestStreamSpecs_Usage_SaysWhatTheCallerCannotSee holds the usages to what no
// answer shows by itself: that GitLab marks the API an experiment, in every
// action, that an empty list of the instance may be a list the caller is not
// shown, and that an update leaves the values it changes in GitLab's audit
// events.
func TestStreamSpecs_Usage_SaysWhatTheCallerCannotSee(t *testing.T) {
	for name, meta := range streamMeta {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(meta.usage, streamExperiment) {
				t.Error("the usage does not say that the API is an experiment")
			}
			if got, want := strings.Contains(meta.usage, "Needs GitLab 18.2 or later."), !strings.HasPrefix(name, "stream_delete_"); got != want {
				t.Errorf("the usage names GitLab 18.2: %t, want %t", got, want)
			}
			if got, want := strings.Contains(meta.usage, streamInstanceEmptyUsage), name == "stream_list_instance"; got != want {
				t.Errorf("the usage says what an empty list of the instance means: %t, want %t", got, want)
			}
			kept := "GitLab writes the old and the new ones to its own audit events"
			if got, want := strings.Contains(meta.usage, kept), strings.HasPrefix(name, "stream_update_"); got != want {
				t.Errorf("the usage says that GitLab keeps the changed values: %t, want %t", got, want)
			}
		})
	}
}

// TestStreamFilterSpecs_Usage_SaysWhichReleaseHoldsEventsBack holds each
// filter action to the release that applies its filter: an older GitLab takes
// the call and goes on sending every event, which no answer shows.
func TestStreamFilterSpecs_Usage_SaysWhichReleaseHoldsEventsBack(t *testing.T) {
	const applied = "GitLab applies this filter from 18.6."
	want := map[string]string{
		"stream_event_allow_add_group": applied, "stream_event_allow_add_instance": applied,
		"stream_event_allow_remove_group": applied, "stream_event_allow_remove_instance": applied,
		"stream_namespace_filter_create_group": applied, "stream_namespace_filter_create_instance": applied,
		"stream_namespace_filter_delete_group": applied, "stream_namespace_filter_delete_instance": applied,
		"stream_event_deny_add_group":       "Needs GitLab 19.1 or later. On 19.1 the call succeeds and no event is held back unless",
		"stream_event_deny_remove_group":    "Needs GitLab 19.1 or later. On 19.1 the call succeeds and no event is held back unless",
		"stream_event_deny_add_instance":    "Needs GitLab 19.6 or later.",
		"stream_event_deny_remove_instance": "Needs GitLab 19.6 or later.",
	}
	for name, meta := range streamFilterMeta {
		t.Run(name, func(t *testing.T) {
			if sentence, known := want[name]; !known || !strings.Contains(meta.usage, sentence) {
				t.Errorf("usage lacks %q: %s", sentence, meta.usage)
			}
		})
	}
}

// TestStreamFilterSpecs_Usage_SaysTheAPIIsAnExperiment holds the usage of
// every filter action to the note the destinations carry.
func TestStreamFilterSpecs_Usage_SaysTheAPIIsAnExperiment(t *testing.T) {
	for name, meta := range streamFilterMeta {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(meta.usage, streamExperiment) {
				t.Error("the usage does not say that the API is an experiment")
			}
		})
	}
}

// TestStreamSpecs_Updatable_NamesEveryParameterButTheTarget holds the rule
// that an update sends something to the parameters it has, so one added to the
// input cannot be left out of the rule. The target and the confirmation are
// the ones that change nothing.
func TestStreamSpecs_Updatable_NamesEveryParameterButTheTarget(t *testing.T) {
	for _, spec := range streamSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		if !strings.HasPrefix(spec.Name, "stream_update_") {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
			var names []string
			for name := range properties {
				if name != "group_path" && name != "destination_id" && name != "confirm" {
					names = append(names, name)
				}
			}
			slices.Sort(names)
			if want := slices.Sorted(slices.Values(streamUpdatable)); !slices.Equal(names, want) {
				t.Errorf("the input takes %v, and the rule names %v", names, want)
			}
		})
	}
}

// TestStreamSpecs_Category_IsTheClosedSet holds category to the values GitLab
// takes, in every action that has one.
func TestStreamSpecs_Category_IsTheClosedSet(t *testing.T) {
	for _, spec := range streamSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
		category, has := properties["category"].(map[string]any)
		if !has {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			if want := []any{"http", "gcp", "aws"}; !reflect.DeepEqual(category["enum"], want) {
				t.Errorf("enum = %v, want %v", category["enum"], want)
			}
		})
	}
}

// TestStreamInputs_CredentialsAreTagged holds the parameters that carry a
// credential to the tag a safe-mode preview and a log read.
func TestStreamInputs_CredentialsAreTagged(t *testing.T) {
	params := map[string]any{
		"url": streamTestURL, "secret_token": streamTestSent, "category": "http",
		"headers": []any{map[string]any{"name": "Authorization", "value": streamTestNewHeader}},
	}
	for name, input := range map[string]reflect.Type{
		"create group": reflect.TypeFor[StreamCreateGroupInput](), "create instance": reflect.TypeFor[StreamCreateInstanceInput](),
		"update group": reflect.TypeFor[StreamUpdateGroupInput](), "update instance": reflect.TypeFor[StreamUpdateInstanceInput](),
	} {
		t.Run(name, func(t *testing.T) {
			shown := toolutil.RedactSecretParams(input, params)
			want := map[string]any{
				"url": toolutil.RedactedSecretValue, "secret_token": toolutil.RedactedSecretValue, "category": "http",
				"headers": []any{map[string]any{"name": "Authorization", "value": toolutil.RedactedSecretValue}},
			}
			if !reflect.DeepEqual(shown, want) {
				t.Errorf("a preview shows %v, want %v", shown, want)
			}
		})
	}
}
