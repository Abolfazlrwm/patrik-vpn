// Package billing implements plans, subscriptions and the payment-provider
// abstraction. Card data never touches PATRIK systems: paid checkouts are
// hosted by the provider and confirmed through signed webhooks.
package billing

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
)

// CheckoutRequest starts a paid subscription.
type CheckoutRequest struct {
	UserID     uuid.UUID
	Email      string
	PlanID     string
	SuccessURL string
	CancelURL  string
}

// Checkout is the provider's answer. Hosted providers return URL; the
// development sandbox completes immediately.
type Checkout struct {
	URL                    string
	Completed              bool
	ProviderSubscriptionID string
	ProviderCustomerID     string
	PeriodEnd              time.Time
}

// SubscriptionRef identifies a provider subscription.
type SubscriptionRef struct {
	Provider               string
	ProviderSubscriptionID string
}

// Event is a normalized provider webhook event.
type Event struct {
	ID                     string
	Kind                   string // checkout_completed | subscription_updated | subscription_deleted | invoice_paid | invoice_failed
	UserID                 *uuid.UUID
	PlanID                 string
	ProviderSubscriptionID string
	ProviderCustomerID     string
	Status                 string // active | past_due | canceled (for subscription events)
	CancelAtPeriodEnd      bool
	PeriodStart            *time.Time
	PeriodEnd              *time.Time
	// Invoice/payment fields.
	InvoiceID     string
	InvoiceNumber string
	PaymentID     string
	AmountCents   int64
	Currency      string
	HostedURL     string
}

// Provider is a payment service.
type Provider interface {
	Name() string
	CreateCheckout(ctx context.Context, req CheckoutRequest) (*Checkout, error)
	ChangePlan(ctx context.Context, ref SubscriptionRef, newPlanID string) error
	SetCancelAtPeriodEnd(ctx context.Context, ref SubscriptionRef, cancel bool) error
	CancelNow(ctx context.Context, ref SubscriptionRef) error
	ParseWebhook(payload []byte, header http.Header) (*Event, error)
}

// Sandbox is a DEVELOPMENT-ONLY provider that completes checkouts instantly
// without moving money. Configuration refuses it in production.
type Sandbox struct{}

// Name implements Provider.
func (Sandbox) Name() string { return "sandbox" }

// CreateCheckout implements Provider.
func (Sandbox) CreateCheckout(_ context.Context, _ CheckoutRequest) (*Checkout, error) {
	return &Checkout{Completed: true, ProviderSubscriptionID: "sandbox_sub_" + uuid.NewString(), ProviderCustomerID: "sandbox_cus"}, nil
}

// ChangePlan implements Provider.
func (Sandbox) ChangePlan(context.Context, SubscriptionRef, string) error { return nil }

// SetCancelAtPeriodEnd implements Provider.
func (Sandbox) SetCancelAtPeriodEnd(context.Context, SubscriptionRef, bool) error { return nil }

// CancelNow implements Provider.
func (Sandbox) CancelNow(context.Context, SubscriptionRef) error { return nil }

// ParseWebhook implements Provider; the sandbox has no webhooks.
func (Sandbox) ParseWebhook([]byte, http.Header) (*Event, error) { return nil, errNoWebhooks }
