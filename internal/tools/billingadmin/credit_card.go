// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package billingadmin

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// creditCardPath is the route of a user's credit card validation.
const creditCardPath = "user/%s/credit_card_validation" //#nosec G101 -- route, not a credential

// opCreditCard is the operation the card validation wraps its errors with.
const opCreditCard = "credit_card_validation_update"

// paramMaskNumber is the parameter that carries the card's last four digits.
const paramMaskNumber = "credit_card_mask_number"

// The hints of a refused card validation. The route is the Community
// Edition's own, so a 404 means the user does not exist rather than an
// unmounted route; 401 or 403 answer a caller who is not an administrator;
// 400 or 422 answer values it does not accept, and the one moment the route
// takes is a date and time rather than the billing routes' plain dates.
const (
	hintCardUserNotFound = "GitLab finds no such user. Pass the user's numeric ID, as user.get shows it"
	hintCardRefused      = "recording a credit card validation needs an administrator token"
	hintCardInvalid      = "GitLab refused the values, and the message names the parameter. credit_card_validated_at is an ISO 8601 date and time, such as 2026-12-04T10:00:00Z"
)

// CreditCardInput records that a user validated a credit card. The card's
// data is sent to GitLab and never published. The user is named by numeric
// ID only: GitLab's route finds a user by username too, but then stores the
// validation under the raw user_id on an integer column, so a username is
// answered with a plain 400 that names no parameter.
type CreditCardInput struct {
	UserID                 toolutil.StringOrInt `json:"user_id"                             jsonschema:"Numeric ID of the user. A username is refused before anything is sent,required"`
	CreditCardValidatedAt  string               `json:"credit_card_validated_at"            jsonschema:"Moment the card was validated, an ISO 8601 date and time,required"`
	ExpirationMonth        int64                `json:"credit_card_expiration_month"        jsonschema:"Month the card expires, 1 to 12,required"`
	ExpirationYear         int64                `json:"credit_card_expiration_year"         jsonschema:"Year the card expires,required"`
	HolderName             string               `json:"credit_card_holder_name"             jsonschema:"Name of the card's holder,required" secret:"true"`
	MaskNumber             string               `json:"credit_card_mask_number"             jsonschema:"Exactly the last four digits of the card's number, never the whole number. Any other value is refused before anything is sent,required"`
	CardType               string               `json:"credit_card_type"                    jsonschema:"Card network, such as visa or mastercard,required"`
	StripeCardFingerprint  *string              `json:"stripe_card_fingerprint,omitempty"   jsonschema:"Stripe fingerprint of the card" secret:"true"`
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
	userID, idErr := input.UserID.Int64()
	if idErr != nil || userID <= 0 {
		return CreditCardOutput{}, fmt.Errorf("%s: user_id must be the user's numeric ID, as user.get shows it, not %q: GitLab stores the validation under the raw value and refuses a username with a 400 that names no parameter, so nothing was sent", opCreditCard, input.UserID.String())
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
		[2]string{paramMaskNumber, input.MaskNumber},
		[2]string{"credit_card_type", input.CardType},
	); err != nil {
		return CreditCardOutput{}, err
	}
	if _, err := toolutil.ParseTimeField("credit_card_validated_at", input.CreditCardValidatedAt); err != nil {
		return CreditCardOutput{}, err
	}
	if !isLastFourDigits(input.MaskNumber) {
		return CreditCardOutput{}, fmt.Errorf("%s: %s must be exactly the last four digits of the card's number, and nothing was sent", opCreditCard, paramMaskNumber)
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
	req, err := client.GL().NewRequest(http.MethodPut, fmt.Sprintf(creditCardPath, strconv.FormatInt(userID, 10)), body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return CreditCardOutput{}, toolutil.WrapErr(opCreditCard, err)
	}
	var out CreditCardOutput
	if _, err = client.GL().Do(req, &out); err != nil {
		return CreditCardOutput{}, creditCardRefusal(err)
	}
	return out, nil
}

// isLastFourDigits reports whether value is exactly four ASCII digits, the
// only mask number GitLab stores. Anything longer could be a whole card
// number, which GitLab would write to its request log before refusing it:
// credit_card_mask_number matches none of its filtered parameter names.
func isLastFourDigits(value string) bool {
	if len(value) != 4 {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// creditCardRefusal wraps what GitLab refused a card validation with, adding
// the way out its status names. The administrator hint follows a permission
// refusal rather than a 403, since GitLab refuses a missing permission with
// 401 at a family of REST routes.
func creditCardRefusal(err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(opCreditCard, err, hintCardUserNotFound)
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest), toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		return toolutil.WrapErrWithHint(opCreditCard, err, hintCardInvalid)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opCreditCard, err, hintCardRefused)
	default:
		return toolutil.WrapErrWithMessage(opCreditCard, err)
	}
}
