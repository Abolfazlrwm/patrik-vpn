package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	errNoWebhooks       = errors.New("billing: provider has no webhooks")
	errBadSignature     = errors.New("billing: invalid webhook signature")
	errUnsupportedEvent = errors.New("billing: unsupported event type")
)

// Stripe talks to the Stripe REST API (hosted Checkout + webhooks). It was
// written against Stripe's documented API and verified with unit tests only;
// it has not been exercised against a live Stripe account in this repository.
type Stripe struct {
	SecretKey     string
	WebhookSecret string
	Prices        map[string]string // plan id -> price id
	BaseURL       string            // https://api.stripe.com
	HTTP          *http.Client
	Now           func() time.Time
}

// Name implements Provider.
func (s *Stripe) Name() string { return "stripe" }

func (s *Stripe) call(ctx context.Context, method, path string, form url.Values, out any) error {
	base := s.BaseURL
	if base == "" {
		base = "https://api.stripe.com"
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return err
	}
	req.SetBasicAuth(s.SecretKey, "")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Idempotency-Key", uuid.NewString())
	}
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("stripe: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		return fmt.Errorf("stripe: %s %s: %d %s", method, path, resp.StatusCode, e.Error.Message)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// CreateCheckout implements Provider.
func (s *Stripe) CreateCheckout(ctx context.Context, req CheckoutRequest) (*Checkout, error) {
	price, ok := s.Prices[req.PlanID]
	if !ok {
		return nil, fmt.Errorf("stripe: no price configured for plan %q", req.PlanID)
	}
	f := url.Values{}
	f.Set("mode", "subscription")
	f.Set("line_items[0][price]", price)
	f.Set("line_items[0][quantity]", "1")
	f.Set("success_url", req.SuccessURL)
	f.Set("cancel_url", req.CancelURL)
	f.Set("client_reference_id", req.UserID.String())
	f.Set("customer_email", req.Email)
	f.Set("metadata[plan_id]", req.PlanID)
	f.Set("subscription_data[metadata][user_id]", req.UserID.String())
	f.Set("subscription_data[metadata][plan_id]", req.PlanID)
	var out struct {
		URL string `json:"url"`
	}
	if err := s.call(ctx, http.MethodPost, "/v1/checkout/sessions", f, &out); err != nil {
		return nil, err
	}
	return &Checkout{URL: out.URL}, nil
}

// ChangePlan implements Provider (prorated price swap on the first item).
func (s *Stripe) ChangePlan(ctx context.Context, ref SubscriptionRef, newPlanID string) error {
	price, ok := s.Prices[newPlanID]
	if !ok {
		return fmt.Errorf("stripe: no price configured for plan %q", newPlanID)
	}
	var sub struct {
		Items struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		} `json:"items"`
	}
	if err := s.call(ctx, http.MethodGet, "/v1/subscriptions/"+url.PathEscape(ref.ProviderSubscriptionID), nil, &sub); err != nil {
		return err
	}
	if len(sub.Items.Data) == 0 {
		return errors.New("stripe: subscription has no items")
	}
	f := url.Values{}
	f.Set("items[0][id]", sub.Items.Data[0].ID)
	f.Set("items[0][price]", price)
	f.Set("proration_behavior", "create_prorations")
	f.Set("metadata[plan_id]", newPlanID)
	return s.call(ctx, http.MethodPost, "/v1/subscriptions/"+url.PathEscape(ref.ProviderSubscriptionID), f, nil)
}

// SetCancelAtPeriodEnd implements Provider.
func (s *Stripe) SetCancelAtPeriodEnd(ctx context.Context, ref SubscriptionRef, cancel bool) error {
	f := url.Values{}
	f.Set("cancel_at_period_end", strconv.FormatBool(cancel))
	return s.call(ctx, http.MethodPost, "/v1/subscriptions/"+url.PathEscape(ref.ProviderSubscriptionID), f, nil)
}

// CancelNow implements Provider.
func (s *Stripe) CancelNow(ctx context.Context, ref SubscriptionRef) error {
	return s.call(ctx, http.MethodDelete, "/v1/subscriptions/"+url.PathEscape(ref.ProviderSubscriptionID), nil, nil)
}

// VerifySignature validates a Stripe-Signature header (HMAC-SHA256 over
// "timestamp.payload") with a 5-minute tolerance against replay.
func VerifySignature(payload []byte, header, secret string, now time.Time) error {
	var ts int64
	var sigs [][]byte
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts, _ = strconv.ParseInt(v, 10, 64)
		case "v1":
			if b, err := hex.DecodeString(v); err == nil {
				sigs = append(sigs, b)
			}
		}
	}
	if ts == 0 || len(sigs) == 0 {
		return errBadSignature
	}
	if d := now.Sub(time.Unix(ts, 0)); d > 5*time.Minute || d < -5*time.Minute {
		return errBadSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts, 10) + "."))
	mac.Write(payload)
	want := mac.Sum(nil)
	for _, s := range sigs {
		if hmac.Equal(s, want) {
			return nil
		}
	}
	return errBadSignature
}

type stripeEvent struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data struct {
		Object json.RawMessage `json:"object"`
	} `json:"data"`
}

// ParseWebhook implements Provider.
func (s *Stripe) ParseWebhook(payload []byte, header http.Header) (*Event, error) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	if err := VerifySignature(payload, header.Get("Stripe-Signature"), s.WebhookSecret, now); err != nil {
		return nil, err
	}
	var se stripeEvent
	if err := json.Unmarshal(payload, &se); err != nil {
		return nil, err
	}
	ev := &Event{ID: se.ID}
	switch se.Type {
	case "checkout.session.completed":
		var o struct {
			ClientReferenceID string            `json:"client_reference_id"`
			Customer          string            `json:"customer"`
			Subscription      string            `json:"subscription"`
			Metadata          map[string]string `json:"metadata"`
		}
		if err := json.Unmarshal(se.Data.Object, &o); err != nil {
			return nil, err
		}
		ev.Kind = "checkout_completed"
		ev.ProviderCustomerID, ev.ProviderSubscriptionID, ev.PlanID = o.Customer, o.Subscription, o.Metadata["plan_id"]
		if id, err := uuid.Parse(o.ClientReferenceID); err == nil {
			ev.UserID = &id
		}
	case "customer.subscription.updated", "customer.subscription.deleted":
		var o struct {
			ID                 string            `json:"id"`
			Customer           string            `json:"customer"`
			Status             string            `json:"status"`
			CancelAtPeriodEnd  bool              `json:"cancel_at_period_end"`
			CurrentPeriodStart int64             `json:"current_period_start"`
			CurrentPeriodEnd   int64             `json:"current_period_end"`
			Metadata           map[string]string `json:"metadata"`
			Items              struct {
				Data []struct {
					CurrentPeriodStart int64 `json:"current_period_start"`
					CurrentPeriodEnd   int64 `json:"current_period_end"`
					Price              struct {
						ID string `json:"id"`
					} `json:"price"`
				} `json:"data"`
			} `json:"items"`
		}
		if err := json.Unmarshal(se.Data.Object, &o); err != nil {
			return nil, err
		}
		ev.Kind = "subscription_updated"
		if se.Type == "customer.subscription.deleted" {
			ev.Kind = "subscription_deleted"
		}
		ev.ProviderSubscriptionID, ev.ProviderCustomerID, ev.CancelAtPeriodEnd = o.ID, o.Customer, o.CancelAtPeriodEnd
		switch o.Status {
		case "active", "trialing":
			ev.Status = "active"
		case "past_due", "unpaid", "incomplete":
			ev.Status = "past_due"
		default:
			ev.Status = "canceled"
		}
		start, end := o.CurrentPeriodStart, o.CurrentPeriodEnd
		if len(o.Items.Data) > 0 { // newer API versions report periods per item
			if start == 0 {
				start = o.Items.Data[0].CurrentPeriodStart
			}
			if end == 0 {
				end = o.Items.Data[0].CurrentPeriodEnd
			}
			ev.PlanID = s.planForPrice(o.Items.Data[0].Price.ID)
		}
		if ev.PlanID == "" {
			ev.PlanID = o.Metadata["plan_id"]
		}
		ev.PeriodStart, ev.PeriodEnd = unixPtr(start), unixPtr(end)
		if id, err := uuid.Parse(o.Metadata["user_id"]); err == nil {
			ev.UserID = &id
		}
	case "invoice.paid", "invoice.payment_failed":
		var o struct {
			ID               string `json:"id"`
			Number           string `json:"number"`
			Customer         string `json:"customer"`
			Subscription     string `json:"subscription"`
			AmountPaid       int64  `json:"amount_paid"`
			AmountDue        int64  `json:"amount_due"`
			Currency         string `json:"currency"`
			HostedInvoiceURL string `json:"hosted_invoice_url"`
			PeriodStart      int64  `json:"period_start"`
			PeriodEnd        int64  `json:"period_end"`
			PaymentIntent    string `json:"payment_intent"`
			Parent           struct {
				SubscriptionDetails struct {
					Subscription string `json:"subscription"`
				} `json:"subscription_details"`
			} `json:"parent"`
		}
		if err := json.Unmarshal(se.Data.Object, &o); err != nil {
			return nil, err
		}
		ev.Kind = "invoice_paid"
		ev.AmountCents = o.AmountPaid
		if se.Type == "invoice.payment_failed" {
			ev.Kind, ev.AmountCents = "invoice_failed", o.AmountDue
		}
		ev.ProviderSubscriptionID = o.Subscription
		if ev.ProviderSubscriptionID == "" {
			ev.ProviderSubscriptionID = o.Parent.SubscriptionDetails.Subscription
		}
		ev.ProviderCustomerID, ev.InvoiceID, ev.InvoiceNumber = o.Customer, o.ID, o.Number
		ev.Currency, ev.HostedURL, ev.PaymentID = strings.ToUpper(o.Currency), o.HostedInvoiceURL, o.PaymentIntent
		if ev.PaymentID == "" {
			ev.PaymentID = o.ID
		}
		ev.PeriodStart, ev.PeriodEnd = unixPtr(o.PeriodStart), unixPtr(o.PeriodEnd)
	default:
		return nil, errUnsupportedEvent
	}
	return ev, nil
}

func (s *Stripe) planForPrice(price string) string {
	for plan, p := range s.Prices {
		if p == price {
			return plan
		}
	}
	return ""
}

func unixPtr(sec int64) *time.Time {
	if sec == 0 {
		return nil
	}
	t := time.Unix(sec, 0).UTC()
	return &t
}
