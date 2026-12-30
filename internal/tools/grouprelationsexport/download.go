// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package grouprelationsexport

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opDownload names the download of one relation's export in every error it
// wraps.
const opDownload = "group_relations_download"

// The hints a refusal of the download carries: a file too large for one
// response, and a 404, which GitLab answers for a relation whose export has
// not finished as it does for one never exported.
const (
	hintDownloadTooLarge = "the relation's export is too large to return in one MCP response; download it from GitLab directly (GET /groups/:id/export_relations/download)"
	hintDownloadNotFound = "GitLab serves a relation's export only once group.group_relations_list_status reports it finished: schedule it with group.group_relations_schedule and wait; for a batched export pass batched with the batch_number the status lists"
)

// DownloadInput names the relation whose finished export is downloaded.
type DownloadInput struct {
	GroupID     toolutil.StringOrInt `json:"group_id"               jsonschema:"Group ID or URL-encoded path,required"`
	Relation    string               `json:"relation"               jsonschema:"Name of the relation whose export is downloaded, such as labels, milestones or epics, as group.group_relations_list_status names it,required"`
	Batched     *bool                `json:"batched,omitempty"      jsonschema:"Whether the export was made in batches, as group.group_relations_list_status reports it"`
	BatchNumber *int64               `json:"batch_number,omitempty" jsonschema:"Number of the batch to download, for a batched export"`
}

// DownloadOutput is one relation's downloaded export, its bytes
// base64-encoded and bounded by [toolutil.MaxDownloadBytes]: an NDJSON file
// GitLab gzips.
type DownloadOutput struct {
	toolutil.HintableOutput
	GroupID       string `json:"group_id"`
	Relation      string `json:"relation"`
	BatchNumber   int64  `json:"batch_number,omitempty"`
	SizeBytes     int    `json:"size_bytes"`
	ContentBase64 string `json:"content_base64"`
}

// Download downloads the finished export of one relation of a group,
// through GET /groups/:id/export_relations/download. The body is read under
// the shared download ceiling and refused whole above it.
func Download(ctx context.Context, client *gitlabclient.Client, input DownloadInput) (DownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return DownloadOutput{}, err
	}
	if input.GroupID.String() == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opDownload, "group_id")
	}
	if strings.TrimSpace(input.Relation) == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opDownload, "relation")
	}
	opts := &gl.GroupRelationsDownloadOptions{Relation: &input.Relation, Batched: input.Batched, BatchNumber: input.BatchNumber}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	body, _, err := client.GL().GroupRelationsExport.ExportDownload(input.GroupID.String(), opts, gl.WithContext(limited))
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return DownloadOutput{}, toolutil.WrapErrWithHint(opDownload, err, hintDownloadTooLarge)
		}
		return DownloadOutput{}, toolutil.WrapErrWithStatusHint(opDownload, err, http.StatusNotFound, hintDownloadNotFound)
	}
	// client-go read the whole body under the ceiling the request carried, so
	// what is left is a copy out of memory, which neither fails nor exceeds it.
	data := make([]byte, body.Len())
	_, _ = body.Read(data)
	out := DownloadOutput{GroupID: input.GroupID.String(), Relation: input.Relation, SizeBytes: len(data), ContentBase64: base64.StdEncoding.EncodeToString(data)}
	if input.BatchNumber != nil {
		out.BatchNumber = *input.BatchNumber
	}
	return out, nil
}

// FormatDownloadMarkdown renders a relation's downloaded export as the card
// of one object; the bytes travel in the structured output.
func FormatDownloadMarkdown(out DownloadOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Group Relation Export: "+out.Relation)
	c.Field("Group", out.GroupID)
	c.Count("Batch", out.BatchNumber)
	c.Field("Size", fmt.Sprintf("%d bytes", out.SizeBytes))
	c.Note("_Content is base64-encoded (gzipped NDJSON) in the structured JSON output._")
	c.End(toolutil.HintAction("group.group_relations_list_status", "see which other relations have finished"))
	return b.String()
}
