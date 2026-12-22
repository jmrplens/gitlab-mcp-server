// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package snippetstoragemoves

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListInput holds the pagination parameters for listing all snippet storage
// moves. Offset pagination is supported, mirroring
// gl.RetrieveAllSnippetStorageMovesOptions (embedded gl.ListOptions), whose
// keyset fields are not offered since GitLab pages this list by offset alone.
type ListInput struct {
	toolutil.PaginationInput
}

// ListForSnippetInput holds parameters for listing storage moves for a specific
// snippet. Offset pagination is supported, mirroring
// gl.RetrieveAllSnippetStorageMovesOptions (embedded gl.ListOptions), whose
// keyset fields are not offered since GitLab pages this list by offset alone.
type ListForSnippetInput struct {
	SnippetID int64 `json:"snippet_id"         jsonschema:"Numeric ID of the snippet,required"`
	toolutil.PaginationInput
}

// IDInput holds parameters for getting a single storage move by ID.
type IDInput struct {
	ID int64 `json:"id" jsonschema:"Numeric ID of the storage move,required"`
}

// SnippetMoveInput holds parameters for getting a storage move for a specific snippet.
type SnippetMoveInput struct {
	SnippetID int64 `json:"snippet_id" jsonschema:"Numeric ID of the snippet,required"`
	ID        int64 `json:"id"         jsonschema:"Numeric ID of the storage move,required"`
}

// ScheduleInput holds parameters for scheduling a storage move for a snippet.
type ScheduleInput struct {
	SnippetID              int64   `json:"snippet_id"                jsonschema:"Numeric ID of the snippet,required"`
	DestinationStorageName *string `json:"destination_storage_name,omitempty" jsonschema:"Name of the destination storage shard"`
}

// ScheduleAllInput holds parameters for scheduling storage moves for all snippets.
type ScheduleAllInput struct {
	SourceStorageName      *string `json:"source_storage_name,omitempty"      jsonschema:"Name of the source storage shard,required"`
	DestinationStorageName *string `json:"destination_storage_name,omitempty" jsonschema:"Name of the destination storage shard"`
}

// Output represents a single snippet repository storage move.
type Output struct {
	toolutil.HintableOutput
	ID                     int64          `json:"id"`
	CreatedAt              time.Time      `json:"created_at"`
	State                  string         `json:"state"`
	SourceStorageName      string         `json:"source_storage_name"`
	DestinationStorageName string         `json:"destination_storage_name"`
	ErrorMessage           string         `json:"error_message,omitempty"`
	Snippet                *SnippetOutput `json:"snippet,omitempty"`
}

// SnippetOutput is the snippet a storage move embeds, published whole:
// lib/api/entities/snippet_repository_storage_move.rb renders it with
// ::API::Entities::BasicSnippet. Every key but author is a field of
// gl.RepositorySnippet; the author, which it does not model, is read from the
// captured answer (ADR-0021).
type SnippetOutput struct {
	ID            int64                     `json:"id"`
	Title         string                    `json:"title"`
	Description   string                    `json:"description,omitempty"`
	Visibility    string                    `json:"visibility,omitempty"`
	Author        *toolutil.UserBasicOutput `json:"author,omitempty"`
	UpdatedAt     *time.Time                `json:"updated_at,omitempty"`
	CreatedAt     *time.Time                `json:"created_at,omitempty"`
	ProjectID     int64                     `json:"project_id,omitempty"`
	WebURL        string                    `json:"web_url,omitempty"`
	RawURL        string                    `json:"raw_url,omitempty"`
	SSHURLToRepo  string                    `json:"ssh_url_to_repo,omitempty"`
	HTTPURLToRepo string                    `json:"http_url_to_repo,omitempty"`
}

// moveExtra is what a snippet storage move sends that
// gl.SnippetRepositoryStorageMove does not carry: its snippet's author.
type moveExtra struct {
	Snippet *struct {
		Author *toolutil.UserBasicOutput `json:"author"`
	} `json:"snippet"`
}

// author is the snippet author the extra carries, or nil.
func (x moveExtra) author() *toolutil.UserBasicOutput {
	if x.Snippet == nil {
		return nil
	}
	return x.Snippet.Author
}

// capturedMove converts a move client-go decoded with the author its
// captured answer carried, or reports an answer the reader cannot hold,
// under op.
func capturedMove(op string, m *gl.SnippetRepositoryStorageMove, captured *gitlabclient.ResponseCapture) (Output, error) {
	var extra moveExtra
	if err := captured.Decode(&extra); err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	return toOutput(m, extra), nil
}

// capturedMoves converts a page of moves, each with the author the captured
// answer carried at the same position, the count held to client-go's.
func capturedMoves(op string, moves []*gl.SnippetRepositoryStorageMove, captured *gitlabclient.ResponseCapture) ([]Output, error) {
	var extras []moveExtra
	if err := captured.Decode(&extras); err != nil {
		return nil, toolutil.WrapErr(op, err)
	}
	if len(extras) != len(moves) {
		return nil, toolutil.WrapErr(op,
			fmt.Errorf("the captured answer holds %d storage moves and the SDK decoded %d", len(extras), len(moves)))
	}
	out := make([]Output, 0, len(moves))
	for i, m := range moves {
		out = append(out, toOutput(m, extras[i]))
	}
	return out, nil
}

// ListOutput represents a paginated list of snippet storage moves.
type ListOutput struct {
	toolutil.HintableOutput
	Moves      []Output                  `json:"moves"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ScheduleAllOutput represents the result of scheduling all snippet storage moves.
type ScheduleAllOutput struct {
	toolutil.HintableOutput
	Message string `json:"message"`
}

// RetrieveAll retrieves all snippet repository storage moves.
func RetrieveAll(ctx context.Context, client *gitlabclient.Client, in ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}

	opts := gl.RetrieveAllSnippetStorageMovesOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, in.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	moves, resp, err := client.GL().SnippetRepositoryStorageMove.RetrieveAllStorageMoves(opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("retrieve all snippet storage moves", err, http.StatusForbidden,
			"requires administrator access; self-managed only; storage moves are repository shard migrations between Gitaly nodes")
	}
	items, err := capturedMoves("retrieve all snippet storage moves", moves, captured)
	if err != nil {
		return ListOutput{}, err
	}
	return ListOutput{Moves: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// RetrieveForSnippet retrieves all storage moves for a specific snippet.
func RetrieveForSnippet(ctx context.Context, client *gitlabclient.Client, in ListForSnippetInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if in.SnippetID == 0 {
		return ListOutput{}, toolutil.ErrFieldRequired("snippet_id")
	}

	opts := gl.RetrieveAllSnippetStorageMovesOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, in.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	moves, resp, err := client.GL().SnippetRepositoryStorageMove.RetrieveAllStorageMovesForSnippet(in.SnippetID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("retrieve snippet storage moves", err, http.StatusNotFound,
			"requires admin; verify snippet_id exists; only storage moves for the given snippet are returned")
	}
	items, err := capturedMoves("retrieve snippet storage moves", moves, captured)
	if err != nil {
		return ListOutput{}, err
	}
	return ListOutput{Moves: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// Get retrieves a single snippet repository storage move by ID.
func Get(ctx context.Context, client *gitlabclient.Client, in IDInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if in.ID == 0 {
		return Output{}, toolutil.ErrFieldRequired("id")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	move, _, err := client.GL().SnippetRepositoryStorageMove.GetStorageMove(in.ID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("get snippet storage move", err, http.StatusNotFound,
			"requires admin; verify id with storage_move.retrieve_all_snippet; the move record may have been pruned after completion")
	}
	return capturedMove("get snippet storage move", move, captured)
}

// GetForSnippet retrieves a single storage move for a specific snippet.
func GetForSnippet(ctx context.Context, client *gitlabclient.Client, in SnippetMoveInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if in.SnippetID == 0 {
		return Output{}, toolutil.ErrFieldRequired("snippet_id")
	}
	if in.ID == 0 {
		return Output{}, toolutil.ErrFieldRequired("id")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	move, _, err := client.GL().SnippetRepositoryStorageMove.GetStorageMoveForSnippet(in.SnippetID, in.ID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("get snippet storage move for snippet", err, http.StatusNotFound,
			"requires admin; verify the snippet_id + id pair with storage_move.retrieve_snippet, which lists this snippet's own moves; a move id belonging to another snippet answers 404 here, and the record may have been pruned after completion")
	}
	return capturedMove("get snippet storage move for snippet", move, captured)
}

// Schedule schedules a repository storage move for a snippet.
func Schedule(ctx context.Context, client *gitlabclient.Client, in ScheduleInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if in.SnippetID == 0 {
		return Output{}, toolutil.ErrFieldRequired("snippet_id")
	}

	opts := gl.ScheduleStorageMoveForSnippetOptions{
		DestinationStorageName: in.DestinationStorageName,
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	move, _, err := client.GL().SnippetRepositoryStorageMove.ScheduleStorageMoveForSnippet(in.SnippetID, opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("schedule snippet storage move", err, http.StatusBadRequest,
			"requires admin; destination_storage_name must reference an existing Gitaly storage shard configured on the instance; cannot move to the same shard the snippet is already on")
	}
	return capturedMove("schedule snippet storage move", move, captured)
}

// ScheduleAll schedules storage moves for all snippets on a storage shard.
func ScheduleAll(ctx context.Context, client *gitlabclient.Client, in ScheduleAllInput) (ScheduleAllOutput, error) {
	if err := ctx.Err(); err != nil {
		return ScheduleAllOutput{}, err
	}

	opts := gl.ScheduleAllSnippetStorageMovesOptions{
		SourceStorageName:      in.SourceStorageName,
		DestinationStorageName: in.DestinationStorageName,
	}
	_, err := client.GL().SnippetRepositoryStorageMove.ScheduleAllStorageMoves(opts, gl.WithContext(ctx))
	if err != nil {
		return ScheduleAllOutput{}, toolutil.WrapErrWithStatusHint("schedule all snippet storage moves", err, http.StatusBadRequest,
			"requires admin; source_storage_name and destination_storage_name must reference configured Gitaly shards; bulk operation. May schedule many concurrent moves")
	}
	return ScheduleAllOutput{Message: "All snippet repository storage moves have been scheduled"}, nil
}

// toOutput converts a move, its snippet's author taken from extra.
func toOutput(m *gl.SnippetRepositoryStorageMove, extra moveExtra) Output {
	o := Output{
		ID:                     m.ID,
		State:                  m.State,
		SourceStorageName:      m.SourceStorageName,
		DestinationStorageName: m.DestinationStorageName,
		ErrorMessage:           m.ErrorMessage,
	}
	if m.CreatedAt != nil {
		o.CreatedAt = *m.CreatedAt
	}
	if m.Snippet != nil {
		o.Snippet = &SnippetOutput{
			ID:            m.Snippet.ID,
			Title:         m.Snippet.Title,
			Description:   m.Snippet.Description,
			Visibility:    string(m.Snippet.Visibility),
			Author:        extra.author(),
			UpdatedAt:     m.Snippet.UpdatedAt,
			CreatedAt:     m.Snippet.CreatedAt,
			ProjectID:     m.Snippet.ProjectID,
			WebURL:        m.Snippet.WebURL,
			RawURL:        m.Snippet.RawURL,
			SSHURLToRepo:  m.Snippet.SSHURLToRepo,
			HTTPURLToRepo: m.Snippet.HTTPURLToRepo,
		}
	}
	return o
}
