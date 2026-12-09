package billing

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func sign(payload []byte, secret string, ts int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts, 10) + "."))
	mac.Write(payload)
	return "t=" + strconv.FormatInt(ts, 10) + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

func TestVerifySignature(t *testing.T) {
	payload := []byte(`{"id":"evt_1"}`)
	now := time.Unix(1_700_000_000, 0)
	good := sign(payload, "whsec_test", now.Unix())
	if err := VerifySignature(payload, good, "whsec_test", now); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err := VerifySignature(payload, good, "whsec_other", now); err == nil {
		t.Fatal("wrong secret accepted")
	}
	if err := VerifySignature([]byte(`{"id":"evt_2"}`), good, "whsec_test", now); err == nil {
		t.Fatal("modified payload accepted")
	}
	if err := VerifySignature(payload, good, "whsec_test", now.Add(10*time.Minute)); err == nil {
		t.Fatal("replayed (stale) signature accepted")
	}
	if err := VerifySignature(payload, "v1=abc", "whsec_test", now); err == nil {
		t.Fatal("missing timestamp accepted")
	}
}

func TestParseWebhookEvents(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s := &Stripe{WebhookSecret: "whsec_x", Prices: map[string]string{"premium_monthly": "price_m"}, Now: func() time.Time { return now }}
	parse := func(body string) (*Event, error) {
		h := http.Header{}
		h.Set("Stripe-Signature", sign([]byte(body), "whsec_x", now.Unix()))
		return s.ParseWebhook([]byte(body), h)
	}
	ev, err := parse(`{"id":"evt_c","type":"checkout.session.completed","data":{"object":{"client_reference_id":"0190f7f8-2b7c-7c9e-8d55-5a0c1c1e0c11","customer":"cus_1","subscription":"sub_1","metadata":{"plan_id":"premium_monthly"}}}}`)
	if err != nil || ev.Kind != "checkout_completed" || ev.UserID == nil || ev.PlanID != "premium_monthly" || ev.ProviderSubscriptionID != "sub_1" {
		t.Fatalf("checkout: %+v %v", ev, err)
	}
	// Newer API shape: periods and price on the subscription item.
	ev, err = parse(`{"id":"evt_u","type":"customer.subscription.updated","data":{"object":{"id":"sub_1","status":"past_due","cancel_at_period_end":true,"items":{"data":[{"current_period_start":1700000000,"current_period_end":1702592000,"price":{"id":"price_m"}}]}}}}`)
	if err != nil || ev.Status != "past_due" || !ev.CancelAtPeriodEnd || ev.PeriodEnd == nil || ev.PlanID != "premium_monthly" {
		t.Fatalf("subscription updated: %+v %v", ev, err)
	}
	ev, err = parse(`{"id":"evt_i","type":"invoice.paid","data":{"object":{"id":"in_1","number":"A-1","amount_paid":999,"currency":"usd","parent":{"subscription_details":{"subscription":"sub_9"}}}}}`)
	if err != nil || ev.Kind != "invoice_paid" || ev.ProviderSubscriptionID != "sub_9" || ev.Currency != "USD" || ev.AmountCents != 999 {
		t.Fatalf("invoice: %+v %v", ev, err)
	}
	if _, err := parse(`{"id":"evt_x","type":"charge.refunded","data":{"object":{}}}`); err != errUnsupportedEvent {
		t.Fatalf("unsupported event: %v", err)
	}
}
