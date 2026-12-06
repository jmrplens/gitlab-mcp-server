// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package billingadmin

import (
	"context"
	"fmt"
	"net/http"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// addOnPurchasePath is the route of a namespace's purchase of one add-on.
const addOnPurchasePath = "namespaces/%s/subscription_add_on_purchase/%s"

// The operations the add-on purchase actions wrap their errors with.
const (
	opAddOnGet    = "namespace_add_on_purchase_get"
	opAddOnCreate = "namespace_add_on_purchase_create"
	opAddOnUpdate = "namespace_add_on_purchase_update"
)

// paramAddOnName is the parameter that names the add-on.
const paramAddOnName = "add_on_name"

// AddOnGetInput names a namespace's purchase of one add-on.
type AddOnGetInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id" jsonschema:"Namespace ID or full path, not URL-encoded,required"`
	AddOnName   string               `json:"add_on_name"  jsonschema:"Name of the add-on, such as code_suggestions or duo_enterprise,required"`
}

// AddOnCreateInput records a namespace's purchase of an add-on.
type AddOnCreateInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"    jsonschema:"Namespace ID or full path, not URL-encoded,required"`
	AddOnName   string               `json:"add_on_name"     jsonschema:"Name of the add-on, such as code_suggestions or duo_enterprise,required"`
	Quantity    int64                `json:"quantity"        jsonschema:"Number of seats purchased,required"`
	StartedOn   string               `json:"started_on"      jsonschema:"Date the purchase takes effect, YYYY-MM-DD,required"`
	ExpiresOn   string               `json:"expires_on"      jsonschema:"Date the purchase expires, YYYY-MM-DD,required"`
	PurchaseXID string               `json:"purchase_xid"    jsonschema:"Identifier of the purchase, such as the subscription name,required"`
	Trial       *bool                `json:"trial,omitempty" jsonschema:"Whether the purchase is a trial. GitLab defaults to false"`
}

// addOnCreateBody is the body of a purchase's record.
type addOnCreateBody struct {
	Quantity    int64  `json:"quantity"`
	StartedOn   string `json:"started_on"`
	ExpiresOn   string `json:"expires_on"`
	PurchaseXID string `json:"purchase_xid"`
	Trial       *bool  `json:"trial,omitempty"`
}

// AddOnUpdateInput changes a namespace's purchase of an add-on. GitLab
// requires both dates on every update.
type AddOnUpdateInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"           jsonschema:"Namespace ID or full path, not URL-encoded,required"`
	AddOnName   string               `json:"add_on_name"            jsonschema:"Name of the add-on, such as code_suggestions or duo_enterprise,required"`
	StartedOn   string               `json:"started_on"             jsonschema:"Date the purchase takes effect, YYYY-MM-DD. GitLab requires it on every update,required"`
	ExpiresOn   string               `json:"expires_on"             jsonschema:"Date the purchase expires, YYYY-MM-DD. GitLab requires it on every update,required"`
	Quantity    *int64               `json:"quantity,omitempty"     jsonschema:"Number of seats purchased"`
	PurchaseXID *string              `json:"purchase_xid,omitempty" jsonschema:"Identifier of the purchase, such as the subscription name"`
	Trial       *bool                `json:"trial,omitempty"        jsonschema:"Whether the purchase is a trial"`
}

// addOnUpdateBody is the body of a purchase's update.
type addOnUpdateBody struct {
	StartedOn   string  `json:"started_on"`
	ExpiresOn   string  `json:"expires_on"`
	Quantity    *int64  `json:"quantity,omitempty"`
	PurchaseXID *string `json:"purchase_xid,omitempty"`
	Trial       *bool   `json:"trial,omitempty"`
}

// AddOnPurchase is a namespace's purchase of an add-on as
// API::Entities::GitlabSubscriptions::AddOnPurchase renders it.
type AddOnPurchase struct {
	toolutil.HintableOutput
	NamespaceID   int64  `json:"namespace_id"`
	NamespaceName string `json:"namespace_name"`
	AddOnName     string `json:"add_on"`
	Quantity      int64  `json:"quantity"`
	StartedOn     string `json:"started_on,omitempty"`
	ExpiresOn     string `json:"expires_on,omitempty"`
	PurchaseXID   string `json:"purchase_xid,omitempty"`
	Trial         bool   `json:"trial"`
}

// AddOnGet reads a namespace's purchase of an add-on, through GET
// /namespaces/:id/subscription_add_on_purchase/:add_on_name.
func AddOnGet(ctx context.Context, client *gitlabclient.Client, input AddOnGetInput) (AddOnPurchase, error) {
	if err := requireAddOn(ctx, opAddOnGet, input.NamespaceID, input.AddOnName); err != nil {
		return AddOnPurchase{}, err
	}
	path := fmt.Sprintf(addOnPurchasePath, toolutil.EscapePathSegment(input.NamespaceID.String()), toolutil.EscapePathSegment(input.AddOnName))
	var out AddOnPurchase
	err := send(ctx, client, opAddOnGet, http.MethodGet, path, nil, &out)
	return out, err
}

// AddOnCreate records a namespace's purchase of an add-on, through POST
// /namespaces/:id/subscription_add_on_purchase/:add_on_name.
func AddOnCreate(ctx context.Context, client *gitlabclient.Client, input AddOnCreateInput) (AddOnPurchase, error) {
	if err := requireAddOn(ctx, opAddOnCreate, input.NamespaceID, input.AddOnName); err != nil {
		return AddOnPurchase{}, err
	}
	if input.Quantity <= 0 {
		return AddOnPurchase{}, toolutil.ErrRequiredInt64(opAddOnCreate, "quantity")
	}
	if err := requireStrings(opAddOnCreate, [2]string{"started_on", input.StartedOn}, [2]string{"expires_on", input.ExpiresOn}, [2]string{"purchase_xid", input.PurchaseXID}); err != nil {
		return AddOnPurchase{}, err
	}
	if err := checkDates(dateField{name: "started_on", value: &input.StartedOn}, dateField{name: "expires_on", value: &input.ExpiresOn}); err != nil {
		return AddOnPurchase{}, err
	}
	path := fmt.Sprintf(addOnPurchasePath, toolutil.EscapePathSegment(input.NamespaceID.String()), toolutil.EscapePathSegment(input.AddOnName))
	body := addOnCreateBody{Quantity: input.Quantity, StartedOn: input.StartedOn, ExpiresOn: input.ExpiresOn, PurchaseXID: input.PurchaseXID, Trial: input.Trial}
	var out AddOnPurchase
	err := send(ctx, client, opAddOnCreate, http.MethodPost, path, body, &out)
	return out, err
}

// AddOnUpdate changes a namespace's purchase of an add-on, through PUT
// /namespaces/:id/subscription_add_on_purchase/:add_on_name.
func AddOnUpdate(ctx context.Context, client *gitlabclient.Client, input AddOnUpdateInput) (AddOnPurchase, error) {
	if err := requireAddOn(ctx, opAddOnUpdate, input.NamespaceID, input.AddOnName); err != nil {
		return AddOnPurchase{}, err
	}
	if err := requireStrings(opAddOnUpdate, [2]string{"started_on", input.StartedOn}, [2]string{"expires_on", input.ExpiresOn}); err != nil {
		return AddOnPurchase{}, err
	}
	if err := checkDates(dateField{name: "started_on", value: &input.StartedOn}, dateField{name: "expires_on", value: &input.ExpiresOn}); err != nil {
		return AddOnPurchase{}, err
	}
	path := fmt.Sprintf(addOnPurchasePath, toolutil.EscapePathSegment(input.NamespaceID.String()), toolutil.EscapePathSegment(input.AddOnName))
	body := addOnUpdateBody{StartedOn: input.StartedOn, ExpiresOn: input.ExpiresOn, Quantity: input.Quantity, PurchaseXID: input.PurchaseXID, Trial: input.Trial}
	var out AddOnPurchase
	err := send(ctx, client, opAddOnUpdate, http.MethodPut, path, body, &out)
	return out, err
}

// requireAddOn refuses a call that has ended or names no namespace or no
// add-on, and an add-on name that would leave its path segment.
func requireAddOn(ctx context.Context, op string, namespaceID toolutil.StringOrInt, addOnName string) error {
	if err := requireNamespace(ctx, op, namespaceID); err != nil {
		return err
	}
	if err := requireStrings(op, [2]string{paramAddOnName, addOnName}); err != nil {
		return err
	}
	return toolutil.RejectTraversalArg(op, paramAddOnName, addOnName)
}
