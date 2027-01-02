// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// convert_test.go holds the change of a work item's type to the mutation
// GitLab takes and to the four ways it answers one.
package workitems

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// convertHandler answers the lookup of the work item and the conversion, and
// records the conversion's request into got.
func convertHandler(t *testing.T, got *graphQLRequest, answer string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "read request body", http.StatusInternalServerError)
			return
		}
		if !strings.Contains(string(raw), "workItemConvert") {
			testutil.RespondJSON(w, http.StatusOK, workItemGIDResponse)
			return
		}
		if err = json.Unmarshal(raw, got); err != nil {
			t.Errorf("decode GraphQL request: %v", err)
		}
		testutil.RespondJSON(w, http.StatusOK, answer)
	}
}

// convertInput is a conversion every required field of which is set.
func convertInput() ConvertInput {
	return ConvertInput{FullPath: testFullPath, IID: 42, WorkItemTypeID: testTypeGID}
}

// TestConvert_Success verifies a conversion sends the item's global ID and
// the type asked for, and publishes what GitLab answered, version 0 included.
func TestConvert_Success(t *testing.T) {
	var got graphQLRequest
	client := testutil.NewTestClient(t, convertHandler(t, &got, actionSpecWorkItemConvertGraphQLResponse))
	out, err := Convert(t.Context(), client, convertInput())
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	wantSent := map[string]any{"id": "gid://gitlab/WorkItem/42", "workItemTypeId": testTypeGID}
	if !reflect.DeepEqual(got.Variables, wantSent) {
		t.Errorf("variables = %#v, want %#v", got.Variables, wantSent)
	}
	want := ConvertOutput{
		ID: 10, IID: 10, Type: "Task", WorkItemTypeID: "gid://gitlab/WorkItems::Type/5",
		State: "OPEN", Title: "ActionSpec test",
		WebURL:      "https://gitlab.example.com/ns/proj/-/work_items/10",
		LockVersion: new(int64(0)),
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("Convert() = %+v, want %+v", out, want)
	}
}

// TestConvert_MissingInput_IsRefusedBeforeAnyRequest verifies each required
// field is asked for by name.
func TestConvert_MissingInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	for _, tc := range []struct {
		field string
		clear func(*ConvertInput)
	}{
		{"full_path", func(in *ConvertInput) { in.FullPath = "" }},
		{"work_item_iid", func(in *ConvertInput) { in.IID = 0 }},
		{"work_item_type_id", func(in *ConvertInput) { in.WorkItemTypeID = "" }},
	} {
		t.Run(tc.field, func(t *testing.T) {
			input := convertInput()
			tc.clear(&input)
			if _, err := Convert(t.Context(), client, input); err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Errorf("error = %v, want one naming %s", err, tc.field)
			}
		})
	}
}

// TestConvert_RefusedByGitLab_SaysWhy verifies the reason GitLab gives
// reaches the caller from each place it gives one: the payload's errors, the
// top-level errors beside a null payload, and neither.
func TestConvert_RefusedByGitLab_SaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name, answer, want string
	}{
		{"in the payload", `{"data":{"workItemConvert":{"workItem":null,"errors":["Work item type cannot be changed to Epic"]}}}`, "cannot be changed to Epic"},
		{"at the top level", `{"data":{"workItemConvert":null},"errors":[{"message":"You don't have permission"}]}`, "You don't have permission"},
		{"no payload and no reason", `{"data":{"workItemConvert":null}}`, "no workItemConvert payload"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got graphQLRequest
			client := testutil.NewTestClient(t, convertHandler(t, &got, tc.answer))
			if _, err := Convert(t.Context(), client, convertInput()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestConvert_ItemNotFound_SaysHowToVerifyIt verifies a conversion whose item
// GitLab cannot find, or refuses to read without saying which, names the
// inputs to verify and the action that lists the items.
func TestConvert_ItemNotFound_SaysHowToVerifyIt(t *testing.T) {
	for _, tc := range []struct {
		name, answer, want string
	}{
		{"no such namespace", `{"data":{"namespace":null}}`, "work item not found"},
		{"a refusal that names no cause", `{"data":{"namespace":null},"errors":[{"message":"` + toolutil.GraphQLResourceUnavailable + `"}]}`, toolutil.GraphQLResourceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tc.answer)
			}))
			_, err := Convert(t.Context(), client, convertInput())
			if err == nil || !strings.Contains(err.Error(), tc.want) ||
				!strings.HasSuffix(err.Error(), ". Suggestion: verify full_path and work_item_iid with issue.work_item_list") {
				t.Errorf("error = %v, want one saying %q and how to verify the item", err, tc.want)
			}
		})
	}
}

// TestConvert_HTTPFailure_IsReturned verifies a request GitLab fails at
// either step is an error: the lookup of the item, which stops the
// conversion, and the conversion itself. The status is one GitLab gives to
// nothing, so neither step has advice for it.
func TestConvert_HTTPFailure_IsReturned(t *testing.T) {
	for _, failing := range []string{"lookup", "conversion"} {
		t.Run(failing, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read request body: %v", err)
				}
				conversion := strings.Contains(string(body), "workItemConvert")
				if conversion != (failing == "conversion") {
					testutil.RespondJSON(w, http.StatusOK, workItemGIDResponse)
					return
				}
				testutil.RespondJSON(w, http.StatusTeapot, `{"message":"418 I'm a teapot"}`)
			}))
			_, err := Convert(t.Context(), client, convertInput())
			if err == nil || !strings.Contains(err.Error(), "418") || strings.Contains(err.Error(), "Suggestion:") {
				t.Errorf("error = %v, want the 418 and no suggestion", err)
			}
		})
	}
}

// TestConvert_AnsweredWithoutTheItem_SaysTheWriteMayHaveRun verifies a
// conversion answered without its work item and without a reason is an error,
// and one a fine-grained session is told was probably committed.
func TestConvert_AnsweredWithoutTheItem_SaysTheWriteMayHaveRun(t *testing.T) {
	const answer = `{"data":{"workItemConvert":{"workItem":null,"errors":[]}}}`
	var got graphQLRequest
	client := testutil.NewTestClient(t, convertHandler(t, &got, answer))
	if _, err := Convert(t.Context(), client, convertInput()); err == nil || errors.Is(err, finegrained.ErrUnconfirmedWrite) {
		t.Errorf("classic error = %v, want one of the handler's own", err)
	}
	client.SetAuthority(finegrained.Unevaluated(&finegrained.Table{Version: "19.7.0-ee"}, finegrained.FallbackNone, ""))
	if _, err := Convert(t.Context(), client, convertInput()); !errors.Is(err, finegrained.ErrUnconfirmedWrite) {
		t.Errorf("fine-grained error = %v, want an unconfirmed write", err)
	}
}

// TestConvert_PassesTheCallersContext verifies the conversion ends with the
// caller's context.
func TestConvert_PassesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, workItemGIDResponse)
	})
	if _, err := Convert(ctx, client, convertInput()); !errors.Is(err, context.Canceled) {
		t.Errorf("Convert() error = %v, want the cancellation", err)
	}
}

// TestFormatConvertMarkdown_NamesTheNewType verifies the card shows the type
// the item has now, its state and its address, and points at the read of the
// fields that type kept.
func TestFormatConvertMarkdown_NamesTheNewType(t *testing.T) {
	text := FormatConvertMarkdown(ConvertOutput{
		IID: 42, Title: "Retitled", Type: "Task", State: "OPEN", WebURL: "https://gitlab.example.com/ns/proj/-/work_items/42",
	})
	for _, want := range []string{"Work Item #42: Retitled", "Task", "OPEN", "https://gitlab.example.com/ns/proj/-/work_items/42", toolutil.HintAction(actionWorkItemGet, "read the fields the new type kept")} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(text, want) {
				t.Errorf("markdown lacks %q:\n%s", want, text)
			}
		})
	}
}
