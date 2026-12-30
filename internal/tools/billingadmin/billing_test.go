// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// billing_test.go covers the thirteen billing actions: the method, route,
// query and body each sends with the namespace escaped as one segment, what
// they publish and their tables and cards, the card data that never comes
// back, the refusals before any request, the hints of GitLab's refusals, a
// request that cannot be built and the context each request carries.
package billingadmin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The answers the mock GitLab gives, one entity each.
const (
	subscriptionJSON = `{"plan":{"code":"premium","name":"Premium","trial":false,"auto_renew":null,"upgradable":true,"exclude_guests":false},` +
		`"usage":{"seats_in_subscription":10,"seats_in_use":1,"max_seats_used":1,"seats_owed":0},` +
		`"billing":{"subscription_start_date":"2026-12-01","subscription_end_date":"2027-12-01","trial_ends_on":null}}`
	namespaceJSON  = `{"id":8,"name":"acme","path":"acme","kind":"group","full_path":"acme","plan":"premium","shared_runners_minutes_limit":400,"extra_shared_runners_minutes_limit":null}`
	packsJSON      = `[{"namespace_id":8,"expires_at":"2027-12-01","number_of_minutes":1000,"purchase_xid":"P-1"}]`
	exclusionJSON  = `{"id":3,"namespace_id":8,"namespace_name":"acme|corp","reason":"support"}`
	addOnJSON      = `{"namespace_id":8,"namespace_name":"acme","add_on":"Code Suggestions","quantity":5,"started_on":"2026-12-01","expires_on":"2027-12-01","purchase_xid":"A-1","trial":false}`
	creditCardJSON = `{"user_id":2,"credit_card_validated_at":"2026-12-04T10:00:00.000Z"}`
)

// cardHolder is the card holder name the tests send, which no output may
// carry.
const cardHolder = "Jane Q Cardholder"

// request is what one request carried.
type request struct {
	method, path, query, body string
}

// recordingClient answers every request with status and body and stores what
// the request carried.
func recordingClient(t *testing.T, status int, body string, headers map[string]string, got *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		got.Store(request{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: strings.TrimSpace(string(payload))})
		for name, value := range headers {
			w.Header().Set(name, value)
		}
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// decodeEntity decodes one of the mock's answers into T.
func decodeEntity[T any](t *testing.T, raw string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return out
}

// TestActions_SendTheirRequest holds every action to its method, route and
// body, and to what it publishes.
func TestActions_SendTheirRequest(t *testing.T) {
	tests := []struct {
		name   string
		status int
		answer string
		call   func(context.Context, *gitlabclient.Client) (any, error)
		want   request
		check  func(any) bool
	}{
		{name: "subscription get", status: http.StatusOK, answer: subscriptionJSON, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return SubscriptionGet(ctx, c, SubscriptionGetInput{NamespaceID: "acme/sub"})
		}, want: request{method: http.MethodGet, path: "/api/v4/namespaces/acme%2Fsub/gitlab_subscription"}, check: func(out any) bool {
			s := out.(SubscriptionOutput)
			return deref(s.Plan.Code) == "premium" && s.Plan.AutoRenew == nil && count(s.Usage.SeatsInSubscription) == "10"
		}},
		{name: "subscription create", status: http.StatusCreated, answer: subscriptionJSON, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return SubscriptionCreate(ctx, c, SubscriptionCreateInput{NamespaceID: "8", StartDate: "2026-12-01", PlanCode: new("premium"), Seats: new(int64(10))})
		}, want: request{method: http.MethodPost, path: "/api/v4/namespaces/8/gitlab_subscription", body: `{"start_date":"2026-12-01","plan_code":"premium","seats":10}`}},
		{name: "subscription update clears a date", status: http.StatusOK, answer: subscriptionJSON, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return SubscriptionUpdate(ctx, c, SubscriptionUpdateInput{NamespaceID: "8", TrialEndsOn: new(""), AutoRenew: new(false)})
		}, want: request{method: http.MethodPut, path: "/api/v4/namespaces/8/gitlab_subscription", body: `{"auto_renew":false,"trial_ends_on":""}`}},
		{name: "namespace update", status: http.StatusOK, answer: namespaceJSON, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return NamespaceUpdate(ctx, c, NamespaceUpdateInput{
				NamespaceID: "8", SharedRunnersMinutesLimit: new(int64(400)),
				GitLabSubscriptionAttributes: &NamespaceSubscriptionAttributes{Seats: new(int64(5))},
			})
		}, want: request{method: http.MethodPut, path: "/api/v4/namespaces/8", body: `{"shared_runners_minutes_limit":400,"gitlab_subscription_attributes":{"seats":5}}`}, check: func(out any) bool {
			n := out.(NamespaceOutput)
			return n.Plan == "premium" && count(n.SharedRunnersMinutesLimit) == "400" && n.ExtraSharedRunnersMinutesLimit == nil
		}},
		{name: "minutes create", status: http.StatusCreated, answer: packsJSON, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return MinutesCreate(ctx, c, MinutesCreateInput{NamespaceID: "8", Packs: []MinutesPack{{NumberOfMinutes: 1000, ExpiresAt: "2027-12-01", PurchaseXID: "P-1"}}})
		}, want: request{method: http.MethodPost, path: "/api/v4/namespaces/8/minutes", body: `{"packs":[{"number_of_minutes":1000,"expires_at":"2027-12-01","purchase_xid":"P-1"}]}`}, check: func(out any) bool {
			return len(out.(MinutesCreateOutput).Packs) == 1
		}},
		{name: "minutes move", status: http.StatusAccepted, answer: `{"message":"202 Accepted"}`, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return MinutesMove(ctx, c, MinutesMoveInput{NamespaceID: "8", TargetID: "9"})
		}, want: request{method: http.MethodPatch, path: "/api/v4/namespaces/8/minutes/move/9"}, check: func(out any) bool {
			return out.(MinutesMoveOutput).Message == "202 Accepted"
		}},
		{name: "exclusion create", status: http.StatusCreated, answer: exclusionJSON, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return ExclusionCreate(ctx, c, ExclusionCreateInput{NamespaceID: "8", Reason: "support"})
		}, want: request{method: http.MethodPost, path: "/api/v4/namespaces/8/storage/limit_exclusion", body: `{"reason":"support"}`}},
		{name: "exclusion delete", status: http.StatusNoContent, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return nil, ExclusionDelete(ctx, c, ExclusionDeleteInput{NamespaceID: "8"})
		}, want: request{method: http.MethodDelete, path: "/api/v4/namespaces/8/storage/limit_exclusion"}},
		{name: "add-on get", status: http.StatusOK, answer: addOnJSON, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return AddOnGet(ctx, c, AddOnGetInput{NamespaceID: "8", AddOnName: "code_suggestions"})
		}, want: request{method: http.MethodGet, path: "/api/v4/namespaces/8/subscription_add_on_purchase/code_suggestions"}, check: func(out any) bool {
			return out.(AddOnPurchase).Quantity == 5
		}},
		{name: "add-on create", status: http.StatusCreated, answer: addOnJSON, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return AddOnCreate(ctx, c, AddOnCreateInput{NamespaceID: "8", AddOnName: "code_suggestions", Quantity: 5, StartedOn: "2026-12-01", ExpiresOn: "2027-12-01", PurchaseXID: "A-1"})
		}, want: request{
			method: http.MethodPost, path: "/api/v4/namespaces/8/subscription_add_on_purchase/code_suggestions",
			body: `{"quantity":5,"started_on":"2026-12-01","expires_on":"2027-12-01","purchase_xid":"A-1"}`,
		}},
		{name: "add-on update", status: http.StatusOK, answer: addOnJSON, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return AddOnUpdate(ctx, c, AddOnUpdateInput{NamespaceID: "8", AddOnName: "code_suggestions", StartedOn: "2026-12-01", ExpiresOn: "2028-01-01", Quantity: new(int64(7))})
		}, want: request{
			method: http.MethodPut, path: "/api/v4/namespaces/8/subscription_add_on_purchase/code_suggestions",
			body: `{"started_on":"2026-12-01","expires_on":"2028-01-01","quantity":7}`,
		}},
		{
			name: "credit card", status: http.StatusOK, answer: creditCardJSON, call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return CreditCardUpdate(ctx, c, CreditCardInput{
					UserID: "2", CreditCardValidatedAt: "2026-12-04T10:00:00Z", ExpirationMonth: 12, ExpirationYear: 2030,
					HolderName: cardHolder, MaskNumber: "4242", CardType: "visa",
				})
			}, want: request{
				method: http.MethodPut, path: "/api/v4/user/2/credit_card_validation",
				body: `{"credit_card_validated_at":"2026-12-04T10:00:00Z","credit_card_expiration_month":12,"credit_card_expiration_year":2030,"credit_card_holder_name":"` + cardHolder + `","credit_card_mask_number":"4242","credit_card_type":"visa"}`,
			},
			check: func(out any) bool {
				published, err := json.Marshal(out.(CreditCardOutput))
				return err == nil && out.(CreditCardOutput).UserID == 2 && !strings.Contains(string(published), cardHolder) && !strings.Contains(FormatCreditCardMarkdown(out.(CreditCardOutput)), cardHolder)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			out, err := tt.call(t.Context(), recordingClient(t, tt.status, tt.answer, nil, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if req := got.Load().(request); req != tt.want {
				t.Errorf("request = %+v, want %+v", req, tt.want)
			}
			if tt.check != nil && !tt.check(out) {
				t.Errorf("output = %+v", out)
			}
		})
	}
}

// everySubscriptionAttribute is a SubscriptionAttributes with every field
// set, and the body it encodes to.
func everySubscriptionAttribute() (SubscriptionAttributes, map[string]any) {
	attributes := SubscriptionAttributes{
		EndDate: new("2027-12-01"), PlanCode: new("ultimate"), Seats: new(int64(10)), MaxSeatsUsed: new(int64(4)),
		AutoRenew: new(true), Trial: new(true), TrialStartsOn: new("2026-12-01"), TrialEndsOn: new("2027-01-01"),
		TrialExtensionType: new(int64(1)),
	}
	body := map[string]any{
		"end_date": "2027-12-01", "plan_code": "ultimate", "seats": float64(10), "max_seats_used": float64(4),
		"auto_renew": true, "trial": true, "trial_starts_on": "2026-12-01", "trial_ends_on": "2027-01-01",
		"trial_extension_type": float64(1),
	}
	return attributes, body
}

// TestWrites_EveryOfferedFieldReachesTheBody sets every field the input of
// each billing write offers and holds the body to carrying each one under
// GitLab's name, and nothing else: a subscription's create and update, a
// namespace update with the subscription it nests, a compute minutes pack,
// an add-on purchase's record and update, and a credit card validation with
// its payment processor IDs.
func TestWrites_EveryOfferedFieldReachesTheBody(t *testing.T) {
	attributes, attributesBody := everySubscriptionAttribute()
	withStartDate := func(start string) map[string]any {
		body := map[string]any{"start_date": start}
		maps.Copy(body, attributesBody)
		return body
	}
	tests := []struct {
		name   string
		status int
		answer string
		call   func(context.Context, *gitlabclient.Client) error
		want   map[string]any
	}{
		{name: "subscription create", status: http.StatusCreated, answer: subscriptionJSON, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SubscriptionCreate(ctx, c, SubscriptionCreateInput{NamespaceID: "8", StartDate: "2026-12-01", SubscriptionAttributes: attributes})
			return err
		}, want: withStartDate("2026-12-01")},
		{name: "subscription update", status: http.StatusOK, answer: subscriptionJSON, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SubscriptionUpdate(ctx, c, SubscriptionUpdateInput{NamespaceID: "8", StartDate: new("2026-11-01"), SubscriptionAttributes: attributes})
			return err
		}, want: withStartDate("2026-11-01")},
		{name: "namespace update", status: http.StatusOK, answer: namespaceJSON, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NamespaceUpdate(ctx, c, NamespaceUpdateInput{
				NamespaceID: "8", SharedRunnersMinutesLimit: new(int64(400)), ExtraSharedRunnersMinutesLimit: new(int64(50)),
				AdditionalPurchasedStorageSize: new(int64(1024)), AdditionalPurchasedStorageEndsOn: new("2027-06-01"),
				GitLabSubscriptionAttributes: &NamespaceSubscriptionAttributes{StartDate: new("2026-10-01"), SubscriptionAttributes: attributes},
			})
			return err
		}, want: map[string]any{
			"shared_runners_minutes_limit": float64(400), "extra_shared_runners_minutes_limit": float64(50),
			"additional_purchased_storage_size": float64(1024), "additional_purchased_storage_ends_on": "2027-06-01",
			"gitlab_subscription_attributes": withStartDate("2026-10-01"),
		}},
		{name: "minutes create", status: http.StatusCreated, answer: packsJSON, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := MinutesCreate(ctx, c, MinutesCreateInput{NamespaceID: "8", Packs: []MinutesPack{{NumberOfMinutes: 1000, ExpiresAt: "2027-12-01", PurchaseXID: "P-1"}}})
			return err
		}, want: map[string]any{"packs": []any{map[string]any{"number_of_minutes": float64(1000), "expires_at": "2027-12-01", "purchase_xid": "P-1"}}}},
		{name: "add-on create", status: http.StatusCreated, answer: addOnJSON, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := AddOnCreate(ctx, c, AddOnCreateInput{
				NamespaceID: "8", AddOnName: "duo_enterprise", Quantity: 5, StartedOn: "2026-12-01", ExpiresOn: "2027-12-01", PurchaseXID: "A-1", Trial: new(true),
			})
			return err
		}, want: map[string]any{"quantity": float64(5), "started_on": "2026-12-01", "expires_on": "2027-12-01", "purchase_xid": "A-1", "trial": true}},
		{name: "add-on update", status: http.StatusOK, answer: addOnJSON, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := AddOnUpdate(ctx, c, AddOnUpdateInput{
				NamespaceID: "8", AddOnName: "duo_enterprise", StartedOn: "2026-12-01", ExpiresOn: "2028-01-01",
				Quantity: new(int64(7)), PurchaseXID: new("A-2"), Trial: new(false),
			})
			return err
		}, want: map[string]any{"started_on": "2026-12-01", "expires_on": "2028-01-01", "quantity": float64(7), "purchase_xid": "A-2", "trial": false}},
		{name: "credit card", status: http.StatusOK, answer: creditCardJSON, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreditCardUpdate(ctx, c, CreditCardInput{
				UserID: "2", CreditCardValidatedAt: "2026-12-04T10:00:00Z", ExpirationMonth: 12, ExpirationYear: 2030,
				HolderName: cardHolder, MaskNumber: "4242", CardType: "visa", StripeCardFingerprint: new("fp_1"),
				StripePaymentMethodXID: new("pm_1"), StripeSetupIntentXID: new("seti_1"), ZuoraPaymentMethodXID: new("zpm_1"),
			})
			return err
		}, want: map[string]any{
			"credit_card_validated_at": "2026-12-04T10:00:00Z", "credit_card_expiration_month": float64(12),
			"credit_card_expiration_year": float64(2030), "credit_card_holder_name": cardHolder, "credit_card_mask_number": "4242",
			"credit_card_type": "visa", "stripe_card_fingerprint": "fp_1", "stripe_payment_method_xid": "pm_1",
			"stripe_setup_intent_xid": "seti_1", "zuora_payment_method_xid": "zpm_1",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			if err := tt.call(t.Context(), recordingClient(t, tt.status, tt.answer, nil, &got)); err != nil {
				t.Fatalf("error: %v", err)
			}
			body := decodeEntity[map[string]any](t, got.Load().(request).body)
			if !reflect.DeepEqual(body, tt.want) {
				t.Errorf("body = %v, want %v", body, tt.want)
			}
		})
	}
}

// TestExclusionList_SendsThePageAndPublishesTheExclusions holds the list to
// its route and page, and its table to the escaped namespace name.
func TestExclusionList_SendsThePageAndPublishesTheExclusions(t *testing.T) {
	var got atomic.Value
	out, err := ExclusionList(t.Context(), recordingClient(t, http.StatusOK, "["+exclusionJSON+"]", map[string]string{"X-Page": "1", "X-Per-Page": "20"}, &got),
		ExclusionListInput{Page: 1, PerPage: 50})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if req := got.Load().(request); req.path != "/api/v4/namespaces/storage/limit_exclusions" || req.query != "page=1&per_page=50" {
		t.Errorf("request = %+v", req)
	}
	if md := FormatExclusionListMarkdown(out); !strings.Contains(md, "| 3 | 8 | acme&#124;corp | support |") || !strings.Contains(md, actionExclusionDelete) {
		t.Errorf("markdown = %s", md)
	}
	if empty := FormatExclusionListMarkdown(ExclusionListOutput{}); empty != toolutil.EmptyMessage("storage limit exclusions") {
		t.Errorf("empty = %q", empty)
	}
}

// TestFormatters_ShowWhatGitLabSent holds the cards to the values of the
// entity they render and to the action each points to.
func TestFormatters_ShowWhatGitLabSent(t *testing.T) {
	subscription := decodeEntity[SubscriptionOutput](t, subscriptionJSON)
	namespace := decodeEntity[NamespaceOutput](t, namespaceJSON)
	addOn := decodeEntity[AddOnPurchase](t, addOnJSON)
	exclusion := decodeEntity[Exclusion](t, exclusionJSON)
	tests := []struct {
		name, md string
		want     []string
	}{
		{name: "subscription", md: FormatSubscriptionMarkdown(subscription), want: []string{"`premium`", "Seats in Subscription", "1 Dec 2027", actionSubscriptionUpdate}},
		{name: "namespace", md: FormatNamespaceMarkdown(namespace), want: []string{"Namespace acme", "400", actionSubscriptionGet}},
		{name: "add-on", md: FormatAddOnPurchaseMarkdown(addOn), want: []string{"Code Suggestions", "`A-1`", actionAddOnUpdate}},
		{name: "exclusion", md: FormatExclusionMarkdown(exclusion), want: []string{"Storage Limit Exclusion #3", "support"}},
		{name: "minutes", md: FormatMinutesCreateMarkdown(MinutesCreateOutput{Packs: []AdditionalPack{{NamespaceID: 8, NumberOfMinutes: 1000, ExpiresAt: "2027-12-01", PurchaseXID: "P-1"}}}), want: []string{"| 8 | 1000 | 1 Dec 2027 | P-1 |"}},
		{name: "move", md: FormatMinutesMoveMarkdown(MinutesMoveOutput{NamespaceID: "8", TargetID: "9", Message: "202 Accepted"}), want: []string{"`8`", "`9`", "202 Accepted"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.want {
				if !strings.Contains(tt.md, want) {
					t.Errorf("markdown lacks %q:\n%s", want, tt.md)
				}
			}
		})
	}
	if empty := FormatMinutesCreateMarkdown(MinutesCreateOutput{}); empty != toolutil.EmptyMessage("compute minute packs") {
		t.Errorf("empty = %q", empty)
	}
}

// TestRefusals_CarryTheirHints holds GitLab's 404, 400, 422, 403 and 401 to
// the way out each names, and a status no hint is about to GitLab's message
// alone.
func TestRefusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{status: http.StatusNotFound, want: "Enterprise Edition"},
		{status: http.StatusBadRequest, want: "YYYY-MM-DD"},
		{status: http.StatusUnprocessableEntity, want: "YYYY-MM-DD"},
		{status: http.StatusForbidden, want: "GitLab.com only"},
		{status: http.StatusUnauthorized, want: "administrators only"},
		{status: http.StatusConflict, want: "refused"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var got atomic.Value
			_, err := ExclusionCreate(t.Context(), recordingClient(t, tt.status, `{"message":"refused"}`, nil, &got), ExclusionCreateInput{NamespaceID: "8", Reason: "r"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestCreditCardUpdate_Refusals_CarryTheirHints holds the card validation's
// refusals to its own hints: the route is the Community Edition's, so a 404
// names the user and never the Enterprise Edition codebase.
func TestCreditCardUpdate_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		status        int
		want, notWant string
	}{
		{status: http.StatusNotFound, want: "user.get", notWant: "Enterprise Edition"},
		{status: http.StatusBadRequest, want: "ISO 8601 date and time", notWant: "YYYY-MM-DD"},
		{status: http.StatusUnprocessableEntity, want: "names the parameter", notWant: "YYYY-MM-DD"},
		{status: http.StatusForbidden, want: "administrator token"},
		{status: http.StatusUnauthorized, want: "administrator token"},
		{status: http.StatusConflict, want: "refused", notWant: "administrator"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var got atomic.Value
			_, err := CreditCardUpdate(t.Context(), recordingClient(t, tt.status, `{"message":"refused"}`, nil, &got), CreditCardInput{
				UserID: "2", CreditCardValidatedAt: "2026-12-04T10:00:00Z", ExpirationMonth: 12, ExpirationYear: 2030,
				HolderName: "h", MaskNumber: "4242", CardType: "visa",
			})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
			if tt.notWant != "" && strings.Contains(err.Error(), tt.notWant) {
				t.Errorf("error = %v, want none naming %q", err, tt.notWant)
			}
		})
	}
}

// TestRefusals_SendNothing holds missing and unsafe parameters to a refusal
// before any request.
func TestRefusals_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	card := CreditCardInput{UserID: "2", CreditCardValidatedAt: "2026-12-04T10:00:00Z", ExpirationMonth: 12, ExpirationYear: 2030, HolderName: "h", MaskNumber: "4242", CardType: "visa"}
	tests := []struct {
		name, want string
		call       func(context.Context) error
	}{
		{name: "subscription without namespace", want: paramNamespaceID, call: func(ctx context.Context) error {
			_, err := SubscriptionGet(ctx, client, SubscriptionGetInput{NamespaceID: " "})
			return err
		}},
		{name: "subscription create without start", want: "start_date", call: func(ctx context.Context) error {
			_, err := SubscriptionCreate(ctx, client, SubscriptionCreateInput{NamespaceID: "8"})
			return err
		}},
		{name: "minutes without packs", want: "packs", call: func(ctx context.Context) error {
			_, err := MinutesCreate(ctx, client, MinutesCreateInput{NamespaceID: "8"})
			return err
		}},
		{name: "minutes pack without minutes", want: "number_of_minutes", call: func(ctx context.Context) error {
			_, err := MinutesCreate(ctx, client, MinutesCreateInput{NamespaceID: "8", Packs: []MinutesPack{{ExpiresAt: "2027-01-01", PurchaseXID: "p"}}})
			return err
		}},
		{name: "minutes pack without purchase", want: "purchase_xid", call: func(ctx context.Context) error {
			_, err := MinutesCreate(ctx, client, MinutesCreateInput{NamespaceID: "8", Packs: []MinutesPack{{NumberOfMinutes: 1, ExpiresAt: "2027-01-01"}}})
			return err
		}},
		{name: "move without target", want: paramTargetID, call: func(ctx context.Context) error {
			_, err := MinutesMove(ctx, client, MinutesMoveInput{NamespaceID: "8"})
			return err
		}},
		{name: "exclusion without reason", want: "reason", call: func(ctx context.Context) error {
			_, err := ExclusionCreate(ctx, client, ExclusionCreateInput{NamespaceID: "8"})
			return err
		}},
		{name: "add-on with a traversal", want: paramAddOnName, call: func(ctx context.Context) error {
			_, err := AddOnGet(ctx, client, AddOnGetInput{NamespaceID: "8", AddOnName: ".."})
			return err
		}},
		{name: "add-on create without quantity", want: "quantity", call: func(ctx context.Context) error {
			_, err := AddOnCreate(ctx, client, AddOnCreateInput{NamespaceID: "8", AddOnName: "a"})
			return err
		}},
		{name: "add-on update without start", want: "started_on", call: func(ctx context.Context) error {
			_, err := AddOnUpdate(ctx, client, AddOnUpdateInput{NamespaceID: "8", AddOnName: "a", ExpiresOn: "2027-01-01"})
			return err
		}},
		{name: "card without user", want: "user_id", call: func(ctx context.Context) error {
			c := card
			c.UserID = ""
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "card with a username", want: `user_id must be the user's numeric ID, as user.get shows it, not "alice"`, call: func(ctx context.Context) error {
			c := card
			c.UserID = "alice"
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "card with user zero", want: `user_id must be the user's numeric ID`, call: func(ctx context.Context) error {
			c := card
			c.UserID = "0"
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "card without month", want: "1 to 12", call: func(ctx context.Context) error {
			c := card
			c.ExpirationMonth = 0
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "card with month 13", want: "1 to 12", call: func(ctx context.Context) error {
			c := card
			c.ExpirationMonth = 13
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "card without year", want: "credit_card_expiration_year", call: func(ctx context.Context) error {
			c := card
			c.ExpirationYear = 0
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "subscription update with a bad date", want: `end_date must be a date in YYYY-MM-DD form such as 2025-01-31, got "tomorrow"`, call: func(ctx context.Context) error {
			_, err := SubscriptionUpdate(ctx, client, SubscriptionUpdateInput{NamespaceID: "8", EndDate: new("tomorrow")})
			return err
		}},
		{name: "namespace update with a bad subscription date", want: "gitlab_subscription_attributes.trial_ends_on", call: func(ctx context.Context) error {
			_, err := NamespaceUpdate(ctx, client, NamespaceUpdateInput{
				NamespaceID:                  "8",
				GitLabSubscriptionAttributes: &NamespaceSubscriptionAttributes{TrialEndsOn: new("soon")},
			})
			return err
		}},
		{name: "namespace update with a bad subscription end", want: "gitlab_subscription_attributes.end_date", call: func(ctx context.Context) error {
			_, err := NamespaceUpdate(ctx, client, NamespaceUpdateInput{
				NamespaceID:                  "8",
				GitLabSubscriptionAttributes: &NamespaceSubscriptionAttributes{EndDate: new("tomorrow")},
			})
			return err
		}},
		{name: "namespace update with a bad subscription trial start", want: "gitlab_subscription_attributes.trial_starts_on", call: func(ctx context.Context) error {
			_, err := NamespaceUpdate(ctx, client, NamespaceUpdateInput{
				NamespaceID:                  "8",
				GitLabSubscriptionAttributes: &NamespaceSubscriptionAttributes{TrialStartsOn: new("later")},
			})
			return err
		}},
		{name: "card with a bad timestamp", want: "credit_card_validated_at", call: func(ctx context.Context) error {
			c := card
			c.CreditCardValidatedAt = "yesterday"
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "card without holder", want: "credit_card_holder_name", call: func(ctx context.Context) error {
			c := card
			c.HolderName = " "
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "card with a whole card number as mask", want: paramMaskNumber, call: func(ctx context.Context) error {
			c := card
			c.MaskNumber = "4242424242424242"
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "card with a mask of three digits", want: paramMaskNumber, call: func(ctx context.Context) error {
			c := card
			c.MaskNumber = "424"
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "card with a mask that is not digits", want: paramMaskNumber, call: func(ctx context.Context) error {
			c := card
			c.MaskNumber = "42a2"
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "card with a mask holding a dash", want: paramMaskNumber, call: func(ctx context.Context) error {
			c := card
			c.MaskNumber = "4-42"
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
		{name: "card with a mask of non-ASCII digits", want: paramMaskNumber, call: func(ctx context.Context) error {
			c := card
			c.MaskNumber = "٤٢" // two Arabic-Indic digits, four bytes
			_, err := CreditCardUpdate(ctx, client, c)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "4242424242424242") {
				t.Errorf("error = %v, want one naming %s and echoing no card number", err, tt.want)
			}
		})
	}
}

// actionCall is one action with its input bound, its output dropped.
type actionCall func(context.Context, *gitlabclient.Client) error

// bind binds an action to its input.
func bind[I, O any](action func(context.Context, *gitlabclient.Client, I) (O, error), input I) actionCall {
	return func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := action(ctx, client, input)
		return err
	}
}

// TestRequiredInputs_EachMissing_IsRefusedByName holds every action to its
// own namespace, add-on and dates: with everything else given, the one that is
// missing is refused by its name under the action's own operation, and
// nothing is sent.
func TestRequiredInputs_EachMissing_IsRefusedByName(t *testing.T) {
	pack := []MinutesPack{{NumberOfMinutes: 1, ExpiresAt: "2027-01-01", PurchaseXID: "p"}}
	addOn := AddOnCreateInput{NamespaceID: "8", AddOnName: "a", Quantity: 1, StartedOn: "2026-12-01", ExpiresOn: "2027-01-01", PurchaseXID: "p"}
	addOnWithout := func(clearField func(*AddOnCreateInput)) actionCall {
		input := addOn
		clearField(&input)
		return bind(AddOnCreate, input)
	}
	tests := []struct {
		name, op, field string
		call            actionCall
	}{
		{name: "subscription get", op: opSubscriptionGet, field: paramNamespaceID, call: bind(SubscriptionGet, SubscriptionGetInput{})},
		{name: "subscription create", op: opSubscriptionCreate, field: paramNamespaceID, call: bind(SubscriptionCreate, SubscriptionCreateInput{StartDate: "2027-01-01"})},
		{name: "subscription update", op: opSubscriptionUpdate, field: paramNamespaceID, call: bind(SubscriptionUpdate, SubscriptionUpdateInput{Seats: new(int64(5))})},
		{name: "namespace update", op: opNamespaceUpdate, field: paramNamespaceID, call: bind(NamespaceUpdate, NamespaceUpdateInput{SharedRunnersMinutesLimit: new(int64(5))})},
		{name: "minutes create", op: opMinutesCreate, field: paramNamespaceID, call: bind(MinutesCreate, MinutesCreateInput{Packs: pack})},
		{name: "minutes create, a pack's expiry", op: opMinutesCreate, field: "packs.expires_at", call: bind(MinutesCreate, MinutesCreateInput{NamespaceID: "8", Packs: []MinutesPack{{NumberOfMinutes: 1, PurchaseXID: "p"}}})},
		{name: "minutes move", op: opMinutesMove, field: paramNamespaceID, call: bind(MinutesMove, MinutesMoveInput{TargetID: "9"})},
		{name: "exclusion create", op: opExclusionCreate, field: paramNamespaceID, call: bind(ExclusionCreate, ExclusionCreateInput{Reason: "r"})},
		{name: "exclusion delete", op: opExclusionDelete, field: paramNamespaceID, call: func(ctx context.Context, client *gitlabclient.Client) error {
			return ExclusionDelete(ctx, client, ExclusionDeleteInput{NamespaceID: " "})
		}},
		{name: "add-on get", op: opAddOnGet, field: paramNamespaceID, call: bind(AddOnGet, AddOnGetInput{AddOnName: "a"})},
		{name: "add-on get, the add-on", op: opAddOnGet, field: paramAddOnName, call: bind(AddOnGet, AddOnGetInput{NamespaceID: "8", AddOnName: " "})},
		{name: "add-on create", op: opAddOnCreate, field: paramNamespaceID, call: addOnWithout(func(in *AddOnCreateInput) { in.NamespaceID = "" })},
		{name: "add-on create, the add-on", op: opAddOnCreate, field: paramAddOnName, call: addOnWithout(func(in *AddOnCreateInput) { in.AddOnName = "" })},
		{name: "add-on create, the start", op: opAddOnCreate, field: "started_on", call: addOnWithout(func(in *AddOnCreateInput) { in.StartedOn = "" })},
		{name: "add-on create, the expiry", op: opAddOnCreate, field: "expires_on", call: addOnWithout(func(in *AddOnCreateInput) { in.ExpiresOn = "" })},
		{name: "add-on create, the purchase", op: opAddOnCreate, field: "purchase_xid", call: addOnWithout(func(in *AddOnCreateInput) { in.PurchaseXID = " " })},
		{name: "add-on update", op: opAddOnUpdate, field: paramNamespaceID, call: bind(AddOnUpdate, AddOnUpdateInput{AddOnName: "a", StartedOn: "2026-12-01", ExpiresOn: "2027-01-01"})},
		{name: "add-on update, the add-on", op: opAddOnUpdate, field: paramAddOnName, call: bind(AddOnUpdate, AddOnUpdateInput{NamespaceID: "8", StartedOn: "2026-12-01", ExpiresOn: "2027-01-01"})},
		{name: "add-on update, the expiry", op: opAddOnUpdate, field: "expires_on", call: bind(AddOnUpdate, AddOnUpdateInput{NamespaceID: "8", AddOnName: "a", StartedOn: "2026-12-01"})},
	}
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context(), client); err == nil || !strings.HasPrefix(err.Error(), tt.op+": "+tt.field+" is required") {
				t.Errorf("error = %v, want %s to say that %s is required", err, tt.op, tt.field)
			}
		})
	}
}

// TestDates_NotADate_AreRefusedByNameAndValue holds the dates of a compute
// minutes pack, an add-on purchase and a subscription's creation to
// YYYY-MM-DD: another form is refused naming the input and quoting the value,
// and nothing is sent.
func TestDates_NotADate_AreRefusedByNameAndValue(t *testing.T) {
	tests := []struct {
		name, field string
		call        actionCall
	}{
		{name: "minutes create", field: "packs.expires_at", call: bind(MinutesCreate, MinutesCreateInput{NamespaceID: "8", Packs: []MinutesPack{{NumberOfMinutes: 1, ExpiresAt: "soon", PurchaseXID: "p"}}})},
		{name: "add-on create, the start", field: "started_on", call: bind(AddOnCreate, AddOnCreateInput{NamespaceID: "8", AddOnName: "a", Quantity: 1, StartedOn: "soon", ExpiresOn: "2027-01-01", PurchaseXID: "p"})},
		{name: "add-on create, the expiry", field: "expires_on", call: bind(AddOnCreate, AddOnCreateInput{NamespaceID: "8", AddOnName: "a", Quantity: 1, StartedOn: "2026-12-01", ExpiresOn: "soon", PurchaseXID: "p"})},
		{name: "add-on update, the start", field: "started_on", call: bind(AddOnUpdate, AddOnUpdateInput{NamespaceID: "8", AddOnName: "a", StartedOn: "soon", ExpiresOn: "2027-01-01"})},
		{name: "add-on update, the expiry", field: "expires_on", call: bind(AddOnUpdate, AddOnUpdateInput{NamespaceID: "8", AddOnName: "a", StartedOn: "2026-12-01", ExpiresOn: "soon"})},
		{name: "subscription create, the start", field: "start_date", call: bind(SubscriptionCreate, SubscriptionCreateInput{NamespaceID: "8", StartDate: "soon"})},
		{name: "subscription create, the end", field: "end_date", call: bind(SubscriptionCreate, SubscriptionCreateInput{NamespaceID: "8", StartDate: "2026-12-01", EndDate: new("soon")})},
		{name: "subscription update, the start", field: "start_date", call: bind(SubscriptionUpdate, SubscriptionUpdateInput{NamespaceID: "8", StartDate: new("soon")})},
		{name: "namespace update, the storage's end", field: "additional_purchased_storage_ends_on", call: bind(NamespaceUpdate, NamespaceUpdateInput{NamespaceID: "8", AdditionalPurchasedStorageEndsOn: new("soon")})},
	}
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context(), client); err == nil || !strings.HasPrefix(err.Error(), tt.field+" must be a date") || !strings.Contains(err.Error(), `"soon"`) {
				t.Errorf("error = %v, want one saying that %s must be a date and quoting the value", err, tt.field)
			}
		})
	}
}

// TestLists_ANullAnswer_IsPublishedEmpty holds the two answers that are lists
// to publishing an empty one, never null, when GitLab answers null.
func TestLists_ANullAnswer_IsPublishedEmpty(t *testing.T) {
	var got atomic.Value
	exclusions, err := ExclusionList(t.Context(), recordingClient(t, http.StatusOK, "null", nil, &got), ExclusionListInput{})
	if err != nil || exclusions.Exclusions == nil || len(exclusions.Exclusions) != 0 {
		t.Errorf("exclusions = %#v, %v, want an empty list", exclusions.Exclusions, err)
	}
	minutes, err := MinutesCreate(t.Context(), recordingClient(t, http.StatusCreated, "null", nil, &got),
		MinutesCreateInput{NamespaceID: "8", Packs: []MinutesPack{{NumberOfMinutes: 1, ExpiresAt: "2027-01-01", PurchaseXID: "p"}}})
	if err != nil || minutes.Packs == nil || len(minutes.Packs) != 0 {
		t.Errorf("packs = %#v, %v, want an empty list", minutes.Packs, err)
	}
}

// billingAction is one action called with everything it requires, the
// operation its errors are under and the one request it sends.
type billingAction struct {
	name, op, method, path string
	call                   actionCall
}

// billingActions are the thirteen actions.
func billingActions() []billingAction {
	const namespace = "/api/v4/namespaces/8"
	return []billingAction{
		{name: "subscription get", op: opSubscriptionGet, method: http.MethodGet, path: namespace + "/gitlab_subscription", call: bind(SubscriptionGet, SubscriptionGetInput{NamespaceID: "8"})},
		{name: "subscription create", op: opSubscriptionCreate, method: http.MethodPost, path: namespace + "/gitlab_subscription", call: bind(SubscriptionCreate, SubscriptionCreateInput{NamespaceID: "8", StartDate: "2027-01-01"})},
		{name: "subscription update", op: opSubscriptionUpdate, method: http.MethodPut, path: namespace + "/gitlab_subscription", call: bind(SubscriptionUpdate, SubscriptionUpdateInput{NamespaceID: "8"})},
		{name: "namespace update", op: opNamespaceUpdate, method: http.MethodPut, path: namespace, call: bind(NamespaceUpdate, NamespaceUpdateInput{NamespaceID: "8"})},
		{name: "minutes create", op: opMinutesCreate, method: http.MethodPost, path: namespace + "/minutes", call: bind(MinutesCreate, MinutesCreateInput{NamespaceID: "8", Packs: []MinutesPack{{NumberOfMinutes: 1, ExpiresAt: "2027-01-01", PurchaseXID: "p"}}})},
		{name: "minutes move", op: opMinutesMove, method: http.MethodPatch, path: namespace + "/minutes/move/9", call: bind(MinutesMove, MinutesMoveInput{NamespaceID: "8", TargetID: "9"})},
		{name: "exclusion list", op: opExclusionList, method: http.MethodGet, path: "/api/v4/namespaces/storage/limit_exclusions", call: bind(ExclusionList, ExclusionListInput{})},
		{name: "exclusion create", op: opExclusionCreate, method: http.MethodPost, path: namespace + "/storage/limit_exclusion", call: bind(ExclusionCreate, ExclusionCreateInput{NamespaceID: "8", Reason: "r"})},
		{name: "exclusion delete", op: opExclusionDelete, method: http.MethodDelete, path: namespace + "/storage/limit_exclusion", call: func(ctx context.Context, client *gitlabclient.Client) error {
			return ExclusionDelete(ctx, client, ExclusionDeleteInput{NamespaceID: "8"})
		}},
		{name: "add-on get", op: opAddOnGet, method: http.MethodGet, path: namespace + "/subscription_add_on_purchase/a", call: bind(AddOnGet, AddOnGetInput{NamespaceID: "8", AddOnName: "a"})},
		{name: "add-on create", op: opAddOnCreate, method: http.MethodPost, path: namespace + "/subscription_add_on_purchase/a", call: bind(AddOnCreate, AddOnCreateInput{NamespaceID: "8", AddOnName: "a", Quantity: 1, StartedOn: "2027-01-01", ExpiresOn: "2027-01-01", PurchaseXID: "p"})},
		{name: "add-on update", op: opAddOnUpdate, method: http.MethodPut, path: namespace + "/subscription_add_on_purchase/a", call: bind(AddOnUpdate, AddOnUpdateInput{NamespaceID: "8", AddOnName: "a", StartedOn: "2027-01-01", ExpiresOn: "2027-01-01"})},
		{name: "credit card", op: opCreditCard, method: http.MethodPut, path: "/api/v4/user/2/credit_card_validation", call: bind(CreditCardUpdate, CreditCardInput{UserID: "2", CreditCardValidatedAt: "2026-12-04T10:00:00Z", ExpirationMonth: 1, ExpirationYear: 2030, HolderName: "h", MaskNumber: "0990", CardType: "v"})},
	}
}

// TestRequests_NotBuilt_EndTheAction holds each action to a request that
// could not be built: it ends in that failure under its own operation, having
// asked for that one request.
func TestRequests_NotBuilt_EndTheAction(t *testing.T) {
	for _, tt := range billingActions() {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want one under %s", err, tt.op)
			}
		})
	}
}

// TestActions_OnAnEndedContext_AnswerItsErrorAlone holds each action to
// stopping before it builds a request when its context has already ended:
// the error is the context's own, with no operation around it.
func TestActions_OnAnEndedContext_AnswerItsErrorAlone(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	for _, tt := range billingActions() {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(testutil.CancelledCtx(t), client); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %v and nothing around it", err, context.Canceled)
			}
		})
	}
}

// TestRequests_CarryTheCallersContext proves each action hands its context
// to the request it sends.
func TestRequests_CarryTheCallersContext(t *testing.T) {
	for _, tt := range billingActions() {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}
