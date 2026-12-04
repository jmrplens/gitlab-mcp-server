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

// creditCardPath is the route of a user's credit card validation.
const creditCardPath = "user/%s/credit_card_validation" //#nosec G101 -- route, not a credential

// opCreditCard is the operation the card validation wraps its errors with.
const opCreditCard = "credit_card_validation_update"

// CreditCardInput records that a user validated a credit card. The card's
// data is sent to GitLab and never published.
type CreditCardInput struct {
	UserID                 toolutil.StringOrInt `json:"user_id"                             jsonschema:"ID or username of the user,required"`
	CreditCardValidatedAt  string               `json:"credit_card_validated_at"            jsonschema:"Moment the card was validated, an ISO 8601 date and time,required"`
	ExpirationMonth        int64                `json:"credit_card_expiration_month"        jsonschema:"Month the card expires, 1 to 12,required"`
	ExpirationYear         int64                `json:"credit_card_expiration_year"         jsonschema:"Year the card expires,required"`
	HolderName             string               `json:"credit_card_holder_name"             jsonschema:"Name of the card's holder,required"`
	MaskNumber             string               `json:"credit_card_mask_number"             jsonschema:"Last four digits of the card's number,required"`
	CardType               string               `json:"credit_card_type"                    jsonschema:"Card network, such as visa or mastercard,required"`
	StripeCardFingerprint  *string              `json:"stripe_card_fingerprint,omitempty"   jsonschema:"Stripe fingerprint of the card"`
	StripePaymentMethodXID *string              `json:"stripe_payment_method_xid,omitempty" jsonschema:"ID of the Stripe payment method"`
	StripeSetupIntentXID   *string              `json:"stripe_setup_intent_xid,omitempty"   jsonschema:"ID of the Stripe setup intent"`
	ZuoraPaymentMethodXID  *string              `json:"zuora_payment_method_xid,omitempty"  jsonschema:"ID of the Zuora payment method"`
}

// creditCardBody is the body of the validation's record.
type creditCardBody struct {
	CreditCardValidatedAt  string  `json:"credit_card_validated_at"`
	ExpirationMonth        int64   `json:"credit_card_expiration_month"`
	ExpirationYear         int64   `json:"credit_card_expiration_year"`
	HolderName             string  `json:"credit_card_holder_name"`
	MaskNumber             string  `json:"credit_card_mask_number"`
	CardType               string  `json:"credit_card_type"`
	StripeCardFingerprint  *string `json:"stripe_card_fingerprint,omitempty"`
	StripePaymentMethodXID *string `json:"stripe_payment_method_xid,omitempty"`
	StripeSetupIntentXID   *string `json:"stripe_setup_intent_xid,omitempty"`
	ZuoraPaymentMethodXID  *string `json:"zuora_payment_method_xid,omitempty"`
}

// CreditCardOutput is what GitLab answers of a validation: the user and the
// moment, and nothing of the card.
type CreditCardOutput struct {
	toolutil.HintableOutput
	UserID                int64  `json:"user_id"`
	CreditCardValidatedAt string `json:"credit_card_validated_at"`
}

// CreditCardUpdate records that a user validated a credit card, through PUT
// /user/:user_id/credit_card_validation.
func CreditCardUpdate(ctx context.Context, client *gitlabclient.Client, input CreditCardInput) (CreditCardOutput, error) {
	if err := ctx.Err(); err != nil {
		return CreditCardOutput{}, err
	}
	if strings.TrimSpace(input.UserID.String()) == "" {
		return CreditCardOutput{}, toolutil.ErrRequiredString(opCreditCard, "user_id")
	}
	if input.ExpirationMonth < 1 || input.ExpirationMonth > 12 {
		return CreditCardOutput{}, fmt.Errorf("%s: credit_card_expiration_month must be from 1 to 12", opCreditCard)
	}
	if input.ExpirationYear <= 0 {
		return CreditCardOutput{}, toolutil.ErrRequiredInt64(opCreditCard, "credit_card_expiration_year")
	}
	if err := requireStrings(opCreditCard,
		[2]string{"credit_card_validated_at", input.CreditCardValidatedAt},
		[2]string{"credit_card_holder_name", input.HolderName},
		[2]string{"credit_card_mask_number", input.MaskNumber},
		[2]string{"credit_card_type", input.CardType},
	); err != nil {
		return CreditCardOutput{}, err
	}
	if _, err := toolutil.ParseTimeField("credit_card_validated_at", input.CreditCardValidatedAt); err != nil {
		return CreditCardOutput{}, err
	}
	body := creditCardBody{
		CreditCardValidatedAt:  input.CreditCardValidatedAt,
		ExpirationMonth:        input.ExpirationMonth,
		ExpirationYear:         input.ExpirationYear,
		HolderName:             input.HolderName,
		MaskNumber:             input.MaskNumber,
		CardType:               input.CardType,
		StripeCardFingerprint:  input.StripeCardFingerprint,
		StripePaymentMethodXID: input.StripePaymentMethodXID,
		StripeSetupIntentXID:   input.StripeSetupIntentXID,
		ZuoraPaymentMethodXID:  input.ZuoraPaymentMethodXID,
	}
	var out CreditCardOutput
	err := send(ctx, client, opCreditCard, http.MethodPut, fmt.Sprintf(creditCardPath, toolutil.EscapePathSegment(input.UserID.String())), body, &out)
	return out, err
}
