// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package billingadmin

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a namespace's purchased compute minutes.
const (
	minutesPath     = "namespaces/%s/minutes"
	minutesMovePath = "namespaces/%s/minutes/move/%s"
)

// The operations the compute minutes actions wrap their errors with.
const (
	opMinutesCreate = "namespace_compute_minutes_create"
	opMinutesMove   = "namespace_compute_minutes_move"
)

// paramTargetID is the namespace the packs move to.
const paramTargetID = "target_id"

// MinutesPack is one pack of compute minutes a namespace bought.
type MinutesPack struct {
	NumberOfMinutes int64  `json:"number_of_minutes" jsonschema:"Number of compute minutes in the pack,required"`
	ExpiresAt       string `json:"expires_at"        jsonschema:"Date the pack expires, YYYY-MM-DD,required"`
	PurchaseXID     string `json:"purchase_xid"      jsonschema:"Purchase ID of the pack,required"`
}

// MinutesCreateInput records the packs a namespace bought.
type MinutesCreateInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id" jsonschema:"Namespace ID,required"`
	Packs       []MinutesPack        `json:"packs"        jsonschema:"The packs bought,required"`
}

// minutesBody is the body of the packs' record.
type minutesBody struct {
	Packs []MinutesPack `json:"packs"`
}

// MinutesMoveInput names the namespace whose packs move and where to.
type MinutesMoveInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id" jsonschema:"ID of the namespace the packs move from,required"`
	TargetID    toolutil.StringOrInt `json:"target_id"    jsonschema:"ID of the namespace the packs move to,required"`
}

// AdditionalPack is one recorded pack as
// API::Entities::Ci::Minutes::AdditionalPack renders it.
type AdditionalPack struct {
	NamespaceID     int64  `json:"namespace_id"`
	NumberOfMinutes int64  `json:"number_of_minutes"`
	ExpiresAt       string `json:"expires_at"`
	PurchaseXID     string `json:"purchase_xid"`
}

// MinutesCreateOutput is the packs GitLab recorded.
type MinutesCreateOutput struct {
	toolutil.HintableOutput
	Packs []AdditionalPack `json:"packs"`
}

// MinutesMoveOutput is GitLab's acceptance of the move, which it carries out
// in the background.
type MinutesMoveOutput struct {
	toolutil.HintableOutput
	NamespaceID string `json:"namespace_id"`
	TargetID    string `json:"target_id"`
	Message     string `json:"message"`
}

// MinutesCreate records compute minute packs a namespace bought, through
// POST /namespaces/:id/minutes.
func MinutesCreate(ctx context.Context, client *gitlabclient.Client, input MinutesCreateInput) (MinutesCreateOutput, error) {
	if err := requireNamespace(ctx, opMinutesCreate, input.NamespaceID); err != nil {
		return MinutesCreateOutput{}, err
	}
	if len(input.Packs) == 0 {
		return MinutesCreateOutput{}, toolutil.ErrFieldRequired("packs")
	}
	for _, pack := range input.Packs {
		if pack.NumberOfMinutes <= 0 {
			return MinutesCreateOutput{}, toolutil.ErrRequiredInt64(opMinutesCreate, "packs.number_of_minutes")
		}
		if err := requireStrings(opMinutesCreate, [2]string{"packs.expires_at", pack.ExpiresAt}, [2]string{"packs.purchase_xid", pack.PurchaseXID}); err != nil {
			return MinutesCreateOutput{}, err
		}
		if err := checkDates(dateField{name: "packs.expires_at", value: &pack.ExpiresAt}); err != nil {
			return MinutesCreateOutput{}, err
		}
	}
	var packs []AdditionalPack
	path := fmt.Sprintf(minutesPath, toolutil.EscapePathSegment(input.NamespaceID.String()))
	if err := send(ctx, client, opMinutesCreate, http.MethodPost, path, minutesBody{Packs: input.Packs}, &packs); err != nil {
		return MinutesCreateOutput{}, err
	}
	if packs == nil {
		packs = []AdditionalPack{}
	}
	return MinutesCreateOutput{Packs: packs}, nil
}

// MinutesMove moves a namespace's purchased compute minute packs to another
// namespace, through PATCH /namespaces/:id/minutes/move/:target_id.
func MinutesMove(ctx context.Context, client *gitlabclient.Client, input MinutesMoveInput) (MinutesMoveOutput, error) {
	if err := requireNamespace(ctx, opMinutesMove, input.NamespaceID); err != nil {
		return MinutesMoveOutput{}, err
	}
	if strings.TrimSpace(input.TargetID.String()) == "" {
		return MinutesMoveOutput{}, toolutil.ErrRequiredString(opMinutesMove, paramTargetID)
	}
	path := fmt.Sprintf(minutesMovePath, toolutil.EscapePathSegment(input.NamespaceID.String()), toolutil.EscapePathSegment(input.TargetID.String()))
	var answer struct {
		Message string `json:"message"`
	}
	if err := send(ctx, client, opMinutesMove, http.MethodPatch, path, nil, &answer); err != nil {
		return MinutesMoveOutput{}, err
	}
	return MinutesMoveOutput{NamespaceID: input.NamespaceID.String(), TargetID: input.TargetID.String(), Message: answer.Message}, nil
}
