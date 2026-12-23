// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// hook_params.go holds the params of a system hook's create and edit that
// client-go's AddHookOptions and EditHookOptions have no field for: the custom
// headers and URL variables a hook is written with whole, and which deliveries
// it records.

package systemhooks

import (
	"fmt"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// HookCustomHeaderInput is one custom HTTP header the hook sends with every
// delivery.
type HookCustomHeaderInput struct {
	Key   string `json:"key"   jsonschema:"Header name, such as X-Api-Key. Letters, then digits if any, and further groups of letters and digits joined by a dot, an underscore or a hyphen, at most 255 characters,required"`
	Value string `json:"value" jsonschema:"Header value, which GitLab stores and never returns. One line of at most 2048 characters, with no space at either end and no encoded newline,required" secret:"true"`
}

// HookURLVariableInput is one value of the hook URL's {key} placeholders,
// which GitLab substitutes when it delivers.
type HookURLVariableInput struct {
	Key   string `json:"key"   jsonschema:"Variable name, as the placeholder in the URL spells it. Letters, then digits if any, and further groups of letters and digits joined by a dot, an underscore or a hyphen,required"`
	Value string `json:"value" jsonschema:"Variable value, which GitLab stores and never returns. At most 2048 characters,required" secret:"true"`
}

// hookKeys are the names of the custom headers and URL variables one call
// sends.
type hookKeys struct {
	headers, variables []string
}

// readHookKeys returns the names the two lists carry, refusing under op an
// entry that lacks its key or its value: GitLab answers one with a 400 or a
// 422 that does not say which entry it was.
func readHookKeys(op string, headers []HookCustomHeaderInput, variables []HookURLVariableInput) (hookKeys, error) {
	var keys hookKeys
	for i, header := range headers {
		if header.Key == "" || header.Value == "" {
			return hookKeys{}, incompleteEntry(op, "custom_headers", i)
		}
		keys.headers = append(keys.headers, header.Key)
	}
	for i, variable := range variables {
		if variable.Key == "" || variable.Value == "" {
			return hookKeys{}, incompleteEntry(op, "url_variables", i)
		}
		keys.variables = append(keys.variables, variable.Key)
	}
	return keys, nil
}

// incompleteEntry refuses the entry at index of the list called field.
func incompleteEntry(op, field string, index int) error {
	return fmt.Errorf("%s: %s[%d] needs both a key and a value, neither of them empty. Send each entry as {\"key\": ..., \"value\": ...}", op, field, index)
}

// hookUnmodeled are the params an add and an edit send beside client-go's
// options, each only when the caller gave it.
func hookUnmodeled(headers []HookCustomHeaderInput, variables []HookURLVariableInput, logSuccessful, logFailed *bool) toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"custom_headers":            headers,
		"url_variables":             variables,
		"log_successful_deliveries": logSuccessful,
		"log_failed_deliveries":     logFailed,
	}
}
