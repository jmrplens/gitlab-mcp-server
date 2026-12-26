// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains canonical-route tests for merge request draft note actions.
package mrdraftnotes

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	draftNoteActionJSON     = `{"id":10,"author_id":1,"merge_request_id":1,"note":"Draft comment","commit_id":"abc123","discussion_id":"disc1","resolve_discussion":false}`
	draftNoteActionListJSON = `[` + draftNoteActionJSON + `]`
)

// TestActionSpecs_CallAllRoutes exercises every draft note tool through its canonical route.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := mrDraftNoteSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, mrDraftNotesActionHandler())))

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"gitlab_mr_draft_note_list", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_draft_note_get", map[string]any{"project_id": "42", "merge_request_iid": 1, "note_id": 10}},
		{"gitlab_mr_draft_note_create", map[string]any{"project_id": "42", "merge_request_iid": 1, "note": "new draft"}},
		{"gitlab_mr_draft_note_update", map[string]any{"project_id": "42", "merge_request_iid": 1, "note_id": 10, "note": "updated"}},
		{"gitlab_mr_draft_note_delete", map[string]any{"project_id": "42", "merge_request_iid": 1, "note_id": 10}},
		{"gitlab_mr_draft_note_publish", map[string]any{"project_id": "42", "merge_request_iid": 1, "note_id": 10}},
		{"gitlab_mr_draft_note_publish_all", map[string]any{"project_id": "42", "merge_request_iid": 1}},
	}

	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			result, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.tool)
			}
		})
	}
}

// TestActionSpecs_ErrorPaths verifies canonical routes propagate backend errors.
func TestActionSpecs_ErrorPaths(t *testing.T) {
	byTool := mrDraftNoteSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))))

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"gitlab_mr_draft_note_list", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_draft_note_create", map[string]any{"project_id": "42", "merge_request_iid": 1, "note": "x"}},
		{"gitlab_mr_draft_note_update", map[string]any{"project_id": "42", "merge_request_iid": 1, "note_id": 1, "note": "x"}},
		{"gitlab_mr_draft_note_delete", map[string]any{"project_id": "42", "merge_request_iid": 1, "note_id": 1}},
		{"gitlab_mr_draft_note_publish", map[string]any{"project_id": "42", "merge_request_iid": 1, "note_id": 1}},
		{"gitlab_mr_draft_note_publish_all", map[string]any{"project_id": "42", "merge_request_iid": 1}},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			_, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err == nil {
				t.Fatal("expected route error")
			}
		})
	}
}

// TestActionSpecs_GetNotFound verifies the get route reports missing draft notes as errors.
func TestActionSpecs_GetNotFound(t *testing.T) {
	byTool := mrDraftNoteSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))))

	_, err := byTool["gitlab_mr_draft_note_get"].Route.Handler(t.Context(), map[string]any{
		"project_id": "42", "merge_request_iid": 1, "note_id": 999,
	})
	if err == nil {
		t.Fatal("expected route error for missing draft note")
	}
}

// TestActionSpecs_DeleteOutput verifies the delete route preserves its success message.
func TestActionSpecs_DeleteOutput(t *testing.T) {
	byTool := mrDraftNoteSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, mrDraftNotesActionHandler())))

	result, err := byTool["gitlab_mr_draft_note_delete"].Route.Handler(t.Context(), map[string]any{
		"project_id": "42", "merge_request_iid": 1, "note_id": 10,
	})
	if err != nil {
		t.Fatalf("Route.Handler(gitlab_mr_draft_note_delete) error: %v", err)
	}
	out, ok := result.(toolutil.DeleteOutput)
	if !ok {
		t.Fatalf("Route.Handler(gitlab_mr_draft_note_delete) returned %T, want toolutil.DeleteOutput", result)
	}
	if out.Message != "Successfully deleted draft note 10 from MR !1 in project 42." {
		t.Fatalf("delete message = %q", out.Message)
	}
}

// TestActionSpecs_PublishOutputsIncludeStatus verifies publish routes return structured success status.
func TestActionSpecs_PublishOutputsIncludeStatus(t *testing.T) {
	byTool := mrDraftNoteSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, mrDraftNotesActionHandler())))

	tests := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"gitlab_mr_draft_note_publish", map[string]any{"project_id": "42", "merge_request_iid": 1, "note_id": 10}, "Draft note 10 published on MR !1 in project 42"},
		{"gitlab_mr_draft_note_publish_all", map[string]any{"project_id": "42", "merge_request_iid": 1}, "Asked GitLab to publish all your draft notes on MR !1 in project 42. GitLab does not report a draft it could not publish, so check what is left with mr_review.draft_note_list"},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			result, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			out, ok := result.(toolutil.DeleteOutput)
			if !ok {
				t.Fatalf("Route.Handler(%s) returned %T, want toolutil.DeleteOutput", tt.tool, result)
			}
			if out.Status != "success" {
				t.Fatalf("Status = %q, want success", out.Status)
			}
			if out.Message != tt.want {
				t.Fatalf("Message = %q, want %q", out.Message, tt.want)
			}
		})
	}
}

// TestActionSpecs_PublishAllWithIDs_ConfirmsOnlyTheNamedDrafts holds the
// confirmation of a partial publication to the drafts it named: it does not
// say every draft was published, and it says the listing is where a draft
// GitLab left out shows, since GitLab answers the two alike.
func TestActionSpecs_PublishAllWithIDs_ConfirmsOnlyTheNamedDrafts(t *testing.T) {
	gitlab := &bulkPublishGitLab{versionStatus: http.StatusOK, versionBody: `{"version":"19.7.0-ee"}`}
	byTool := mrDraftNoteSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, gitlab)))

	result, err := byTool["gitlab_mr_draft_note_publish_all"].Route.Handler(t.Context(), map[string]any{
		"project_id": "42", "merge_request_iid": 1, "ids": []int64{7, 9},
	})
	if err != nil {
		t.Fatalf("Route.Handler(gitlab_mr_draft_note_publish_all) error: %v", err)
	}
	want := toolutil.DeleteOutput{Status: "success", Message: "Asked GitLab to publish the draft notes named in ids (7, 9) on MR !1 in project 42. " +
		"Any other draft of yours is still a draft. GitLab does not report an ID that is not one of your drafts, or a draft it could not publish, so check what is left with mr_review.draft_note_list"}
	if !reflect.DeepEqual(result, want) {
		t.Errorf("Route.Handler() = %+v, want %+v", result, want)
	}
}

// TestCatalogSurface_DeleteConfirmDeclined covers destructive confirmation when the user declines.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	byTool := mrDraftNoteSpecsByTool(t, ActionSpecs(client))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	toolutil.RegisterSurfaceToolFromSpec(server, byTool["gitlab_mr_draft_note_delete"], toolutil.SurfaceToolRegisterOptions{
		Description: "Test MR draft note destructive confirmation.",
		Icons:       toolutil.IconDiscussion,
	})

	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Wait()
	})

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gitlab_mr_draft_note_delete",
		Arguments: map[string]any{"project_id": "42", "merge_request_iid": 1, "note_id": 1},
	})
	if err != nil {
		t.Fatalf("CallTool error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result for declined confirmation")
	}
}

// TestCreate_MissingBody covers Create validation when note is empty.
func TestCreate_MissingBody(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "1", MRIID: 1})
	if err == nil {
		t.Fatal("expected error for missing body")
	}
}

// TestUpdate_MissingBody covers Update validation when note is empty.
func TestUpdate_MissingBody(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "1", MRIID: 1, NoteID: 1})
	if err == nil {
		t.Fatal("expected error for missing body")
	}
}

// TestCreate_BadRequest verifies Create returns guidance for invalid draft note payloads.
func TestCreate_BadRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"bad request"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "1", MRIID: 1, Note: "bad"})
	if err == nil {
		t.Fatal("expected bad request error")
	}
	if !strings.Contains(err.Error(), "note body is required") {
		t.Fatalf("error = %v, want create payload hint", err)
	}
}

// TestUpdate_Forbidden verifies Update returns guidance for author-only draft
// notes. The draft is answered, since a body sent alone to an instance whose
// version is not known reads it first, and the update is refused.
func TestUpdate_Forbidden(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/draft_notes/") {
			testutil.RespondJSON(w, http.StatusOK, draftNoteActionJSON)
			return
		}
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"forbidden"}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "1", MRIID: 1, NoteID: 1, Note: "updated"})
	if err == nil {
		t.Fatal("expected forbidden error")
	}
	if !strings.Contains(err.Error(), "only the draft author can update") {
		t.Fatalf("error = %v, want author-only hint", err)
	}
}

// TestCreate_InvalidPosition_RejectsMissingFile refuses a file absent from a stable diff.
func TestCreate_InvalidPosition_RejectsMissingFile(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/1/merge_requests/1" {
			testutil.RespondJSON(w, http.StatusOK, `{"diff_refs":{"base_sha":"base","start_sha":"start","head_sha":"head"}}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/diffs") {
			testutil.RespondJSON(w, http.StatusOK, `[{"new_path":"other.go","old_path":"other.go","diff":"@@ -1 +1 @@\n-old\n+new"}]`)
			return
		}
		t.Errorf("invalid position reached write: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
	}))
	position := &DiffPosition{BaseSHA: "base", StartSHA: "start", HeadSHA: "head", NewPath: "missing.go", NewLine: 1}

	_, err := Create(t.Context(), client, CreateInput{ProjectID: "1", MRIID: 1, Note: "inline", Position: position})

	if err == nil || !strings.Contains(err.Error(), "missing.go") {
		t.Fatalf("error = %v, want missing file hint", err)
	}
}

// TestUpdate_InvalidPosition_RejectsMissingFile keeps update validation in-process.
func TestUpdate_InvalidPosition_RejectsMissingFile(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/1/merge_requests/1" {
			testutil.RespondJSON(w, http.StatusOK, `{"diff_refs":{"base_sha":"base","start_sha":"start","head_sha":"head"}}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/diffs") {
			testutil.RespondJSON(w, http.StatusOK, `[{"new_path":"other.go","old_path":"other.go","diff":"@@ -1 +1 @@\n-old\n+new"}]`)
			return
		}
		t.Errorf("invalid position reached write: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
	}))
	position := &DiffPosition{BaseSHA: "base", StartSHA: "start", HeadSHA: "head", NewPath: "missing.go", NewLine: 1}

	_, err := Update(t.Context(), client, UpdateInput{ProjectID: "1", MRIID: 1, NoteID: 1, Note: "inline", Position: position})

	if err == nil || !strings.Contains(err.Error(), "missing.go") {
		t.Fatalf("error = %v, want missing file hint", err)
	}
}

func mrDraftNotesActionHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/draft_notes"):
			testutil.RespondJSON(w, http.StatusOK, draftNoteActionListJSON)
		case r.Method == http.MethodGet && strings.Contains(path, "/draft_notes/"):
			testutil.RespondJSON(w, http.StatusOK, draftNoteActionJSON)
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/draft_notes"):
			testutil.RespondJSON(w, http.StatusCreated, draftNoteActionJSON)
		case r.Method == http.MethodPut && strings.HasSuffix(path, "/publish"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPut && strings.Contains(path, "/draft_notes/"):
			testutil.RespondJSON(w, http.StatusOK, draftNoteActionJSON)
		case r.Method == http.MethodDelete && strings.Contains(path, "/draft_notes/"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/bulk_publish"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
}

func mrDraftNoteSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		toolName := spec.IndividualTool.Name
		if toolName == "" {
			t.Fatalf("spec %s missing IndividualTool.Name", spec.Name)
		}
		if _, exists := byTool[toolName]; exists {
			t.Fatalf("duplicate individual tool %q", toolName)
		}
		byTool[toolName] = spec
	}
	return byTool
}

// TestActionSpecs_InputSchemaOverrides_AreTheEnumsGitLabDeclares verifies
// that each draft note action publishes as an enum exactly the values
// GitLab's route declares for it: the bulk publish its two reviewer_state
// values, and the create and the update the three position_type values of
// the positional params they share, as mr_review.discussion_create does.
// The update carries one more, the root requirement of a body or a position,
// since it keeps whichever of the two it is not given (Update) and has
// nothing to change without either. No other draft note action carries a
// schema override, since none of them takes either parameter.
//
// On the parent the create and the update publish position_type as a free
// string, so a model could not see the three values without a refusal.
func TestActionSpecs_InputSchemaOverrides_AreTheEnumsGitLabDeclares(t *testing.T) {
	byTool := mrDraftNoteSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())))
	positionType := toolutil.InputSchemaOverride{
		PropertyPath: "position.position_type", Values: map[string]any{"enum": []any{"text", "image", "file"}},
	}
	want := map[string][]toolutil.InputSchemaOverride{
		"gitlab_mr_draft_note_publish_all": {
			{PropertyPath: "reviewer_state", Values: map[string]any{"enum": []any{"requested_changes", "reviewed"}}},
		},
		"gitlab_mr_draft_note_create": {positionType},
		"gitlab_mr_draft_note_update": {positionType, {Values: map[string]any{"anyOf": []any{
			map[string]any{"required": []string{"note"}},
			map[string]any{"required": []string{"position"}},
		}}}},
	}
	for tool, spec := range byTool {
		t.Run(tool, func(t *testing.T) {
			if !reflect.DeepEqual(spec.InputSchemaOverrides, want[tool]) {
				t.Errorf("input schema overrides =\n got %#v\nwant %#v", spec.InputSchemaOverrides, want[tool])
			}
		})
	}
}

// TestActionSpecs_PublishAll_RouteSendsTheReviewOptions verifies that the
// canonical route decodes note, internal and reviewer_state from the caller's
// arguments and that each reaches the bulk_publish body with its value, so the
// schema a model reads and the request GitLab receives name the same three.
func TestActionSpecs_PublishAll_RouteSendsTheReviewOptions(t *testing.T) {
	var body []byte
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/bulk_publish") {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		read, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			http.Error(w, "read body", http.StatusInternalServerError)
			return
		}
		body = read
		w.WriteHeader(http.StatusNoContent)
	}))
	byTool := mrDraftNoteSpecsByTool(t, ActionSpecs(client))

	if _, err := byTool["gitlab_mr_draft_note_publish_all"].Route.Handler(t.Context(), map[string]any{
		"project_id": "42", "merge_request_iid": 1,
		"note": "Summary", "internal": true, "reviewer_state": "requested_changes",
	}); err != nil {
		t.Fatalf("Route.Handler(gitlab_mr_draft_note_publish_all) error: %v", err)
	}
	var sent map[string]any
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", body, err)
	}
	want := map[string]any{"note": "Summary", "internal": true, "reviewer_state": "requested_changes"}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("bulk_publish body = %#v, want %#v", sent, want)
	}
}

// TestDiffPosition_ImageMeasures_AreDescribedInWholePixels verifies that every
// field of a position that carries an image measure, and the position_type
// that lists them, says the measures are whole pixels. The inputs take
// integers, as GitLab declares width, height, x and y (lib/api/draft_notes.rb),
// and a fraction is refused when the arguments are read, but a reference that
// prints a field's description and not its type, as the tool reference does
// for the update's position, gave no hint of it.
func TestDiffPosition_ImageMeasures_AreDescribedInWholePixels(t *testing.T) {
	for _, name := range []string{"PositionType", "Width", "Height", "X", "Y"} {
		t.Run(name, func(t *testing.T) {
			field, _ := reflect.TypeFor[DiffPosition]().FieldByName(name)
			if description := field.Tag.Get("jsonschema"); !strings.Contains(description, "whole pixels") {
				t.Errorf("%s description = %q, want it to say the measures are whole pixels", name, description)
			}
		})
	}
}

// bothPathsConfusion is the sentence the position guidance of both writes
// asks for both of the file's paths with.
const bothPathsConfusion = "Send old_path and new_path, both from the file's entry in mr_review.changes_get, which repeats the path for a file that was not renamed."

// outsideTheDiffConfusion is the sentence the position guidance of both
// writes says where a file outside the diff takes its paths in. Such a file,
// which an image or file position may name, has no entry in
// mr_review.changes_get, and the guidance used to send the caller there for
// both paths whatever the file.
const outsideTheDiffConfusion = "A file outside the diff has no entry there, so the path repository.tree lists at head_sha goes in both."

// onePathConfusion is the sentence the position guidance of both writes says
// which positions are refused with one path in: a file position
// (toolutil.ValidateFilePosition) and a text position on a file the diff
// renames (toolutil.ValidateRenamedFilePosition), and no other.
const onePathConfusion = "A file position needs both, and so does a text position on a file the diff renames, since GitLab finds a renamed file's lines only by both. A text or image position on a file that was not renamed is taken with one, although GitLab documents both for a text position."

// lineRule is the rule the position guidance, the update's position
// parameter and the 400 hint give a text position's line by. GitLab finds the
// line only where both of its numbers match the diff line
// (Gitlab::Diff::File#line_for_position), so an unchanged line needs both,
// and the check before the write refuses it with one when it can read the
// diff (toolutil.ValidateDiffPosition).
const lineRule = "new_line for an added line, old_line for a removed one, both for an unchanged one"

// noLineRefusal opens the refusal of a text position that names no line
// (toolutil.ValidateTextPosition), which gives the line by [lineRule]. It
// used to ask for new_line or old_line.
const noLineRefusal = "a text position needs its line (" + lineRule + ")"

// assertBothPathsAsked checks that the old_path and new_path descriptions
// each ask for the other path beside it and name the positions that need
// both, and that the create's Usage asks for both paths from
// mr_review.changes_get.
func assertBothPathsAsked(t *testing.T, createUsage string) {
	t.Helper()
	for name, otherPath := range map[string]string{"OldPath": "Send it with new_path", "NewPath": "Send it with old_path"} {
		t.Run(name, func(t *testing.T) {
			field, _ := reflect.TypeFor[DiffPosition]().FieldByName(name)
			description := field.Tag.Get("jsonschema")
			for _, want := range []string{
				otherPath,
				"or from repository.tree for a file outside the diff.",
				"Required for position_type 'file' and for a text position on a renamed file.",
			} {
				if !strings.Contains(description, want) {
					t.Errorf("%s description = %q, want it to say %q", name, description, want)
				}
			}
		})
	}
	if want := "the file's old_path and new_path from mr_review.changes_get, or both from repository.tree for a file outside the diff."; !strings.Contains(createUsage, want) {
		t.Errorf("create usage = %q, want it to say %q", createUsage, want)
	}
}

// assertWriteGuidance checks the position guidance of one of the two writes:
// where it sends a caller for each part of a position, and the sentences
// that ask for both of the file's paths, say where a file outside the diff
// takes them, and name the positions refused with one.
func assertWriteGuidance(t *testing.T, guidance toolutil.ParameterGuidance) {
	t.Helper()
	for _, want := range []string{
		"base_sha, start_sha and head_sha are the diff_refs of merge_request.get.",
		"The file's old_path and new_path, and a line for a text position, come from mr_review.changes_get.",
		"whose path repository.tree lists at head_sha.",
	} {
		if !strings.Contains(guidance.ValueSource, want) {
			t.Errorf("position guidance = %q, want it to say %q", guidance.ValueSource, want)
		}
	}
	confusions := strings.Join(guidance.CommonConfusions, " ")
	for _, want := range []string{bothPathsConfusion, outsideTheDiffConfusion, onePathConfusion} {
		if !strings.Contains(confusions, want) {
			t.Errorf("position guidance confusions = %q, want them to say %q", confusions, want)
		}
	}
}

// TestActionSpecs_PositionGuidance_NamesWhereEachPartComesFrom verifies that
// the create and the update send a caller for the three SHAs of a position to
// merge_request.get, whose output carries them as diff_refs, and for the
// file and the line to mr_review.changes_get, and that a file outside the
// diff, which an image or file position may name, is looked up in
// repository.tree. The guidance used to send a caller to
// mr_review.changes_get for the SHAs too, which lists the diff's files and
// none of its SHAs. The update replaces the position whole, so its guidance
// and the description of the parameter itself also say what each
// position_type needs. The update had no position guidance at all.
//
// Both writes, the create's Usage and the two path fields ask for both of
// the file's paths, as GitLab documents for a text position, and say that
// one is enough only on a file that was not renamed. They used to offer
// either path as sufficient. Asking for both is a recommendation, not a rule
// for every position: the check before the write refuses one path only for
// a file position and for a text position on a file the diff renames, so the
// guidance, the path fields and the update's parameter say which positions
// those are. The update's parameter and guidance used to say every position
// needs both.
//
// They also give a text position's line by [lineRule], the create's Usage
// included: an unchanged line needs both of its numbers, where they used to
// ask for new_line or old_line. And they say that a file outside the diff,
// which has no entry in mr_review.changes_get, takes the path
// repository.tree lists as both, the create's Usage and the two path fields
// included, where they used to send the caller to that entry for every file.
func TestActionSpecs_PositionGuidance_NamesWhereEachPartComesFrom(t *testing.T) {
	diffRefs, ok := reflect.TypeFor[toolutil.MergeRequestOutput]().FieldByName("DiffRefs")
	if !ok || !strings.HasPrefix(diffRefs.Tag.Get("json"), "diff_refs") {
		t.Fatalf("merge_request.get's output has no diff_refs for the guidance to point at")
	}
	byTool := mrDraftNoteSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())))
	for _, tool := range []string{"gitlab_mr_draft_note_create", "gitlab_mr_draft_note_update"} {
		t.Run(tool, func(t *testing.T) {
			guidance, found := byTool[tool].ParameterGuidance["position"]
			if !found {
				t.Fatalf("%s carries no guidance for position", tool)
			}
			assertWriteGuidance(t, guidance)
		})
	}
	assertBothPathsAsked(t, byTool["gitlab_mr_draft_note_create"].Usage)
	if usage, want := byTool["gitlab_mr_draft_note_create"].Usage, "A text position (the default) also needs a line of the diff: "+lineRule+"."; !strings.Contains(usage, want) {
		t.Errorf("create usage = %q, want it to say %q", usage, want)
	}
	update := strings.Join(byTool["gitlab_mr_draft_note_update"].ParameterGuidance["position"].CommonConfusions, " ")
	field, _ := reflect.TypeFor[UpdateInput]().FieldByName("Position")
	description := field.Tag.Get("jsonschema")
	const onePathDescription = "Send old_path and new_path. A text position on a renamed file needs both too, and a text or image position on a file that was not renamed is taken with one."
	if !strings.Contains(description, onePathDescription) {
		t.Errorf("update position description = %q, want it to say %q", description, onePathDescription)
	}
	for _, want := range []string{
		"base_sha, start_sha and head_sha",
		"the file's path, and by position_type",
		"a line of the diff (text, the default: " + lineRule + ")",
		"width, height, x and y in whole pixels (image)",
		"both old_path and new_path (file)",
	} {
		t.Run("the update names "+want, func(t *testing.T) {
			if !strings.Contains(update, want) {
				t.Errorf("update position guidance = %q, want it to say %q", update, want)
			}
			if !strings.Contains(description, want) {
				t.Errorf("update position description = %q, want it to say %q", description, want)
			}
		})
	}
}

// TestDecorateDraftNoteMeta_UnknownTool verifies the metadata decorator leaves
// options unchanged for a tool name that is not in the metadata map.
func TestDecorateDraftNoteMeta_UnknownTool(t *testing.T) {
	options := mrDraftNoteOptions("gitlab_unknown_tool")
	before := options.Usage
	toolutil.ApplyActionMeta(&options, draftNoteActionMeta["gitlab_unknown_tool"])
	if options.Usage != before {
		t.Errorf("expected usage unchanged for unknown tool, got %q", options.Usage)
	}
	if options.IndividualTool.Description != "" {
		t.Errorf("expected empty description for unknown tool, got %q", options.IndividualTool.Description)
	}
}
