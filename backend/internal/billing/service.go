package billing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/patrikvpn/patrik-vpn/backend/internal/notify"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
	"github.com/patrikvpn/patrik-vpn/backend/internal/vpn"
)

// Plan is a purchasable plan.
type Plan struct {
	ID                    string `json:"id"`
	Name                  string `json:"name"`
	Tier                  string `json:"tier"`
	BillingInterval       string `json:"billing_interval"`
	PriceCents            int    `json:"price_cents"`
	Currency              string `json:"currency"`
	DeviceLimit           int    `json:"device_limit"`
	MonthlyDataLimitBytes *int64 `json:"monthly_data_limit_bytes"`
	Multihop              bool   `json:"multihop"`
	Obfuscation           bool   `json:"obfuscation"`
}

// Subscription is the API view of a subscription.
type Subscription struct {
	ID                 uuid.UUID  `json:"id"`
	PlanID             string     `json:"plan_id"`
	Status             string     `json:"status"`
	Provider           string     `json:"provider"`
	CurrentPeriodStart time.Time  `json:"current_period_start"`
	CurrentPeriodEnd   *time.Time `json:"current_period_end"`
	CancelAtPeriodEnd  bool       `json:"cancel_at_period_end"`
	CanceledAt         *time.Time `json:"canceled_at"`
	CreatedAt          time.Time  `json:"created_at"`

	providerSubID *string
}

// Service implements subscription use cases.
type Service struct {
	Pool       *pgxpool.Pool
	Provider   Provider
	Peers      *vpn.Peers
	WebBaseURL string
	Now        func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Plans lists active plans.
func (s *Service) Plans(ctx context.Context) ([]Plan, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, name, tier, billing_interval, price_cents, currency, device_limit, monthly_data_limit_bytes,
		multihop, obfuscation FROM plans WHERE active ORDER BY sort_order`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Plan, error) {
		var p Plan
		err := row.Scan(&p.ID, &p.Name, &p.Tier, &p.BillingInterval, &p.PriceCents, &p.Currency, &p.DeviceLimit,
			&p.MonthlyDataLimitBytes, &p.Multihop, &p.Obfuscation)
		return p, err
	})
}

func (s *Service) plan(ctx context.Context, db store.DBTX, id string) (*Plan, error) {
	var p Plan
	err := db.QueryRow(ctx, `SELECT id, name, tier, billing_interval, price_cents, currency, device_limit, monthly_data_limit_bytes,
		multihop, obfuscation FROM plans WHERE id = $1 AND active`, id).Scan(&p.ID, &p.Name, &p.Tier, &p.BillingInterval, &p.PriceCents,
		&p.Currency, &p.DeviceLimit, &p.MonthlyDataLimitBytes, &p.Multihop, &p.Obfuscation)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NewError(http.StatusUnprocessableEntity, "unknown_plan", "unknown plan")
	}
	return &p, err
}

// Current returns the user's current subscription.
func (s *Service) Current(ctx context.Context, db store.DBTX, userID uuid.UUID, forUpdate bool) (*Subscription, error) {
	q := `SELECT id, plan_id, status, provider, provider_subscription_id, current_period_start, current_period_end,
		cancel_at_period_end, canceled_at, created_at FROM subscriptions WHERE user_id = $1 AND status IN ('active','trialing','past_due')`
	if forUpdate {
		q += " FOR UPDATE"
	}
	var sub Subscription
	err := db.QueryRow(ctx, q, userID).Scan(&sub.ID, &sub.PlanID, &sub.Status, &sub.Provider, &sub.providerSubID,
		&sub.CurrentPeriodStart, &sub.CurrentPeriodEnd, &sub.CancelAtPeriodEnd, &sub.CanceledAt, &sub.CreatedAt)
	if err != nil {
		return nil, store.NotFound(err)
	}
	return &sub, nil
}

func addInterval(t time.Time, interval string) time.Time {
	if interval == "year" {
		return t.AddDate(1, 0, 0)
	}
	return t.AddDate(0, 1, 0)
}

func event(ctx context.Context, db store.DBTX, subID *uuid.UUID, userID uuid.UUID, kind, from, to string) error {
	_, err := db.Exec(ctx, `INSERT INTO subscription_events (subscription_id, user_id, kind, from_plan, to_plan) VALUES ($1,$2,$3,$4,$5)`,
		subID, userID, kind, nullable(from), nullable(to))
	return err
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Checkout starts a paid plan for a user currently on the free plan.
func (s *Service) Checkout(ctx context.Context, userID uuid.UUID, email, planID, locale string) (map[string]any, error) {
	p, err := s.plan(ctx, s.Pool, planID)
	if err != nil {
		return nil, err
	}
	if p.Tier == "free" {
		return nil, httpx.BadRequest("free_plan", "the free plan needs no checkout")
	}
	cur, err := s.Current(ctx, s.Pool, userID, false)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if cur != nil && cur.Provider != "none" {
		return nil, httpx.Conflict("already_subscribed", "you already have a paid subscription; change plan instead")
	}
	co, err := s.Provider.CreateCheckout(ctx, CheckoutRequest{UserID: userID, Email: email, PlanID: planID,
		SuccessURL: s.WebBaseURL + "/" + locale + "/dashboard/subscription?checkout=success",
		CancelURL:  s.WebBaseURL + "/" + locale + "/dashboard/subscription?checkout=canceled"})
	if err != nil {
		return nil, httpx.NewError(http.StatusBadGateway, "payment_provider_error", "the payment provider could not start checkout")
	}
	if !co.Completed {
		return map[string]any{"status": "pending", "checkout_url": co.URL}, nil
	}
	start := s.now()
	end := addInterval(start, p.BillingInterval)
	if err := s.Activate(ctx, userID, planID, s.Provider.Name(), co.ProviderSubscriptionID, co.ProviderCustomerID, start, end); err != nil {
		return nil, err
	}
	// Sandbox: record a zero-risk simulated payment so billing history works in development.
	if err := s.RecordPayment(ctx, userID, s.Provider.Name(), "sandbox_pay_"+uuid.NewString(), "", int64(p.PriceCents), p.Currency, "succeeded", "", &start, &end); err != nil {
		return nil, err
	}
	sub, err := s.Current(ctx, s.Pool, userID, false)
	return map[string]any{"status": "active", "subscription": sub}, err
}

// Activate makes planID the user's current subscription (upgrade from free or
// provider confirmation). Idempotent per provider subscription id.
func (s *Service) Activate(ctx context.Context, userID uuid.UUID, planID, provider, providerSubID, customerID string, start, end time.Time) error {
	var nodes []uuid.UUID
	err := store.WithTx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := s.plan(ctx, tx, planID); err != nil {
			return err
		}
		cur, err := s.Current(ctx, tx, userID, true)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if cur != nil && cur.providerSubID != nil && *cur.providerSubID == providerSubID {
			_, err := tx.Exec(ctx, `UPDATE subscriptions SET plan_id = $2, status = 'active', current_period_start = $3, current_period_end = $4, updated_at = now() WHERE id = $1`,
				cur.ID, planID, start, end)
			return err
		}
		from := ""
		if cur != nil {
			from = cur.PlanID
			if _, err := tx.Exec(ctx, `UPDATE subscriptions SET status = 'canceled', canceled_at = now(), updated_at = now() WHERE id = $1`, cur.ID); err != nil {
				return err
			}
		}
		id, _ := uuid.NewV7()
		if _, err := tx.Exec(ctx, `INSERT INTO subscriptions (id, user_id, plan_id, status, provider, provider_customer_id, provider_subscription_id,
			current_period_start, current_period_end) VALUES ($1,$2,$3,'active',$4,$5,$6,$7,$8)`,
			id, userID, planID, provider, nullable(customerID), providerSubID, start, end); err != nil {
			return err
		}
		if err := event(ctx, tx, &id, userID, "upgraded", from, planID); err != nil {
			return err
		}
		if err := notify.Create(ctx, tx, userID, "subscription", "Subscription active", "Your plan is now "+planID+".", nil); err != nil {
			return err
		}
		nodes, err = s.Peers.BumpUserNodes(ctx, tx, userID)
		return err
	})
	if err == nil {
		s.Peers.Notify(ctx, nodes)
	}
	return err
}

// ChangePlan switches between paid plans (e.g. monthly ↔ annual).
func (s *Service) ChangePlan(ctx context.Context, userID uuid.UUID, planID string) (*Subscription, error) {
	p, err := s.plan(ctx, s.Pool, planID)
	if err != nil {
		return nil, err
	}
	if p.Tier == "free" {
		return nil, httpx.BadRequest("use_cancel", "to move to the free plan, cancel your subscription")
	}
	cur, err := s.Current(ctx, s.Pool, userID, false)
	if errors.Is(err, store.ErrNotFound) || (err == nil && cur.Provider == "none") {
		return nil, httpx.BadRequest("no_paid_subscription", "start a paid subscription first")
	}
	if err != nil {
		return nil, err
	}
	if cur.PlanID == planID {
		return nil, httpx.Conflict("same_plan", "you are already on this plan")
	}
	if err := s.Provider.ChangePlan(ctx, SubscriptionRef{Provider: cur.Provider, ProviderSubscriptionID: deref(cur.providerSubID)}, planID); err != nil {
		slog.ErrorContext(ctx, "provider change plan failed", "err", err)
		return nil, httpx.NewError(http.StatusBadGateway, "payment_provider_error", "the payment provider rejected the change")
	}
	err = store.WithTx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE subscriptions SET plan_id = $2, updated_at = now() WHERE id = $1`, cur.ID, planID); err != nil {
			return err
		}
		return event(ctx, tx, &cur.ID, userID, "plan_changed", cur.PlanID, planID)
	})
	if err != nil {
		return nil, err
	}
	return s.Current(ctx, s.Pool, userID, false)
}

// SetCancel schedules (cancel=true) or withdraws cancellation at period end.
func (s *Service) SetCancel(ctx context.Context, userID uuid.UUID, cancel bool) (*Subscription, error) {
	cur, err := s.Current(ctx, s.Pool, userID, false)
	if errors.Is(err, store.ErrNotFound) || (err == nil && cur.Provider == "none") {
		return nil, httpx.BadRequest("no_paid_subscription", "there is no paid subscription to change")
	}
	if err != nil {
		return nil, err
	}
	if cur.CancelAtPeriodEnd == cancel {
		return cur, nil
	}
	if err := s.Provider.SetCancelAtPeriodEnd(ctx, SubscriptionRef{Provider: cur.Provider, ProviderSubscriptionID: deref(cur.providerSubID)}, cancel); err != nil {
		slog.ErrorContext(ctx, "provider cancel failed", "err", err)
		return nil, httpx.NewError(http.StatusBadGateway, "payment_provider_error", "the payment provider rejected the request")
	}
	kind := "resumed"
	if cancel {
		kind = "cancel_scheduled"
	}
	err = store.WithTx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE subscriptions SET cancel_at_period_end = $2, updated_at = now() WHERE id = $1`, cur.ID, cancel); err != nil {
			return err
		}
		return event(ctx, tx, &cur.ID, userID, kind, cur.PlanID, "")
	})
	if err != nil {
		return nil, err
	}
	return s.Current(ctx, s.Pool, userID, false)
}

// CancelImmediately ends a paid subscription now (used by account deletion).
func (s *Service) CancelImmediately(ctx context.Context, userID uuid.UUID) error {
	cur, err := s.Current(ctx, s.Pool, userID, false)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if cur.Provider != "none" && cur.providerSubID != nil {
		if err := s.Provider.CancelNow(ctx, SubscriptionRef{Provider: cur.Provider, ProviderSubscriptionID: *cur.providerSubID}); err != nil {
			slog.ErrorContext(ctx, "provider immediate cancel failed", "err", err)
			return httpx.NewError(http.StatusBadGateway, "payment_provider_error", "could not cancel the paid subscription; try again or contact support")
		}
	}
	return nil
}

// ExpireToFree ends a subscription and moves the user to the free plan.
func (s *Service) ExpireToFree(ctx context.Context, subID uuid.UUID, reason string) error {
	var nodes []uuid.UUID
	err := store.WithTx(ctx, s.Pool, func(tx pgx.Tx) error {
		var userID uuid.UUID
		var planID string
		err := tx.QueryRow(ctx, `UPDATE subscriptions SET status = 'expired', canceled_at = coalesce(canceled_at, now()), updated_at = now()
			WHERE id = $1 AND status IN ('active','trialing','past_due') RETURNING user_id, plan_id`, subID).Scan(&userID, &planID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // already handled
		}
		if err != nil {
			return err
		}
		id, _ := uuid.NewV7()
		if _, err := tx.Exec(ctx, `INSERT INTO subscriptions (id, user_id, plan_id, status, current_period_start) VALUES ($1,$2,'free','active',now())`, id, userID); err != nil {
			return err
		}
		if err := event(ctx, tx, &subID, userID, reason, planID, "free"); err != nil {
			return err
		}
		if err := notify.Create(ctx, tx, userID, "subscription", "Subscription ended", "Your account is now on the Free plan.", nil); err != nil {
			return err
		}
		nodes, err = s.Peers.BumpUserNodes(ctx, tx, userID)
		return err
	})
	if err == nil {
		s.Peers.Notify(ctx, nodes)
	}
	return err
}

// RecordPayment stores a payment and its invoice (idempotent per provider id).
func (s *Service) RecordPayment(ctx context.Context, userID uuid.UUID, provider, providerPaymentID, invoiceNumber string,
	amount int64, currency, status, hostedURL string, periodStart, periodEnd *time.Time) error {
	return store.WithTx(ctx, s.Pool, func(tx pgx.Tx) error {
		pid, _ := uuid.NewV7()
		var subID *uuid.UUID
		if cur, err := s.Current(ctx, tx, userID, false); err == nil {
			subID = &cur.ID
		}
		tag, err := tx.Exec(ctx, `INSERT INTO payments (id, user_id, subscription_id, provider, provider_payment_id, amount_cents, currency, status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (provider, provider_payment_id) DO NOTHING`,
			pid, userID, subID, provider, providerPaymentID, amount, currency, status)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		invStatus := "paid"
		if status != "succeeded" {
			invStatus = "open"
		}
		iid, _ := uuid.NewV7()
		_, err = tx.Exec(ctx, `INSERT INTO invoices (id, user_id, payment_id, number, amount_cents, currency, status, period_start, period_end, hosted_url)
			VALUES ($1,$2,$3, CASE WHEN $4 = '' THEN 'PV-' || to_char(now(),'YYYY') || '-' || lpad(nextval('invoice_number_seq')::text, 6, '0') ELSE $4 END,
			$5,$6,$7,$8,$9,$10)`, iid, userID, pid, invoiceNumber, amount, currency, invStatus, periodStart, periodEnd, nullable(hostedURL))
		return err
	})
}

// HandleEvent applies a verified provider webhook event.
func (s *Service) HandleEvent(ctx context.Context, ev *Event) error {
	userID, err := s.resolveUser(ctx, ev)
	if err != nil {
		return err
	}
	switch ev.Kind {
	case "checkout_completed":
		if userID == nil || ev.PlanID == "" {
			return fmt.Errorf("billing: checkout event %s lacks user or plan", ev.ID)
		}
		p, err := s.plan(ctx, s.Pool, ev.PlanID)
		if err != nil {
			return err
		}
		start := s.now()
		return s.Activate(ctx, *userID, ev.PlanID, s.Provider.Name(), ev.ProviderSubscriptionID, ev.ProviderCustomerID, start, addInterval(start, p.BillingInterval))
	case "subscription_updated":
		if ev.Status == "canceled" {
			return s.expireByProviderID(ctx, ev.ProviderSubscriptionID)
		}
		_, err := s.Pool.Exec(ctx, `UPDATE subscriptions SET status = $2, cancel_at_period_end = $3,
			current_period_start = coalesce($4, current_period_start), current_period_end = coalesce($5, current_period_end),
			plan_id = CASE WHEN $6 = '' THEN plan_id ELSE $6 END, updated_at = now()
			WHERE provider = $7 AND provider_subscription_id = $1 AND status IN ('active','trialing','past_due')`,
			ev.ProviderSubscriptionID, ev.Status, ev.CancelAtPeriodEnd, ev.PeriodStart, ev.PeriodEnd, ev.PlanID, s.Provider.Name())
		return err
	case "subscription_deleted":
		return s.expireByProviderID(ctx, ev.ProviderSubscriptionID)
	case "invoice_paid", "invoice_failed":
		if userID == nil {
			return fmt.Errorf("billing: invoice event %s has no known subscription", ev.ID)
		}
		status := "succeeded"
		if ev.Kind == "invoice_failed" {
			status = "failed"
			if _, err := s.Pool.Exec(ctx, `UPDATE subscriptions SET status = 'past_due', updated_at = now()
				WHERE provider = $2 AND provider_subscription_id = $1 AND status = 'active'`, ev.ProviderSubscriptionID, s.Provider.Name()); err != nil {
				return err
			}
			_ = notify.Create(ctx, s.Pool, *userID, "billing", "Payment failed", "We could not collect your subscription payment. Update your payment method to keep Premium.", nil)
		}
		return s.RecordPayment(ctx, *userID, s.Provider.Name(), ev.PaymentID, ev.InvoiceNumber, ev.AmountCents, ev.Currency, status, ev.HostedURL, ev.PeriodStart, ev.PeriodEnd)
	}
	return nil
}

func (s *Service) resolveUser(ctx context.Context, ev *Event) (*uuid.UUID, error) {
	if ev.UserID != nil {
		return ev.UserID, nil
	}
	if ev.ProviderSubscriptionID == "" {
		return nil, nil
	}
	var id uuid.UUID
	err := s.Pool.QueryRow(ctx, `SELECT user_id FROM subscriptions WHERE provider = $1 AND provider_subscription_id = $2 ORDER BY created_at DESC LIMIT 1`,
		s.Provider.Name(), ev.ProviderSubscriptionID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &id, err
}

func (s *Service) expireByProviderID(ctx context.Context, providerSubID string) error {
	var id uuid.UUID
	err := s.Pool.QueryRow(ctx, `SELECT id FROM subscriptions WHERE provider = $1 AND provider_subscription_id = $2 AND status IN ('active','trialing','past_due')`,
		s.Provider.Name(), providerSubID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.ExpireToFree(ctx, id, "expired")
}

// RenewSandbox simulates renewal for development sandbox subscriptions that
// reached their period end without cancellation.
func (s *Service) RenewSandbox(ctx context.Context) (int, error) {
	if s.Provider.Name() != "sandbox" {
		return 0, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT s.id, s.user_id, p.billing_interval, p.price_cents, p.currency, s.current_period_end
		FROM subscriptions s JOIN plans p ON p.id = s.plan_id
		WHERE s.provider = 'sandbox' AND s.status = 'active' AND NOT s.cancel_at_period_end AND s.current_period_end < now()`)
	if err != nil {
		return 0, err
	}
	type due struct {
		id, user uuid.UUID
		interval string
		price    int64
		currency string
		end      time.Time
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (due, error) {
		var d due
		err := row.Scan(&d.id, &d.user, &d.interval, &d.price, &d.currency, &d.end)
		return d, err
	})
	if err != nil {
		return 0, err
	}
	for _, d := range list {
		newEnd := addInterval(d.end, d.interval)
		if _, err := s.Pool.Exec(ctx, `UPDATE subscriptions SET current_period_start = $2, current_period_end = $3, updated_at = now() WHERE id = $1`, d.id, d.end, newEnd); err != nil {
			return 0, err
		}
		_ = event(ctx, s.Pool, &d.id, d.user, "renewed", "", "")
		if err := s.RecordPayment(ctx, d.user, "sandbox", "sandbox_pay_"+uuid.NewString(), "", d.price, d.currency, "succeeded", "", &d.end, &newEnd); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
