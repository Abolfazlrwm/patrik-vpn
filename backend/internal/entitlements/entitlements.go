// Package entitlements resolves what a user's current plan allows and how much
// of the monthly allowance has been used.
package entitlements

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

// Entitlements of a user right now.
type Entitlements struct {
	PlanID            string     `json:"plan_id"`
	PlanName          string     `json:"plan_name"`
	Tier              string     `json:"tier"`
	DeviceLimit       int        `json:"device_limit"`
	DataLimitBytes    *int64     `json:"data_limit_bytes"`
	UsedBytes         int64      `json:"used_bytes"`
	Multihop          bool       `json:"multihop"`
	Obfuscation       bool       `json:"obfuscation"`
	ActiveDevices     int        `json:"active_devices"`
	PeriodEnd         *time.Time `json:"period_end"`
	SubscriptionID    uuid.UUID  `json:"subscription_id"`
	Status            string     `json:"status"`
	CancelAtPeriodEnd bool       `json:"cancel_at_period_end"`
}

// OverDataLimit reports whether the monthly data allowance is exhausted.
func (e *Entitlements) OverDataLimit() bool {
	return e.DataLimitBytes != nil && e.UsedBytes >= *e.DataLimitBytes
}

// MonthStart returns the first day of the current UTC month.
func MonthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// ForUser loads entitlements. Users without a current subscription (which the
// workers should never allow) fall back to the free plan.
func ForUser(ctx context.Context, db store.DBTX, userID uuid.UUID) (*Entitlements, error) {
	var e Entitlements
	err := db.QueryRow(ctx, `
		WITH cur AS (
			SELECT id, plan_id, status, current_period_end, cancel_at_period_end FROM subscriptions
			WHERE user_id = $1 AND status IN ('active','trialing','past_due') LIMIT 1
		)
		SELECT p.id, p.name, p.tier, p.device_limit, p.monthly_data_limit_bytes, p.multihop, p.obfuscation,
			coalesce((SELECT id FROM cur), '00000000-0000-0000-0000-000000000000'::uuid),
			coalesce((SELECT status FROM cur), 'none'),
			(SELECT current_period_end FROM cur),
			coalesce((SELECT cancel_at_period_end FROM cur), false),
			coalesce((SELECT rx_bytes + tx_bytes FROM user_usage WHERE user_id = $1 AND period_start = $2), 0),
			(SELECT count(*) FROM devices WHERE user_id = $1 AND revoked_at IS NULL)
		FROM plans p WHERE p.id = coalesce((SELECT plan_id FROM cur), 'free')`,
		userID, MonthStart(time.Now())).
		Scan(&e.PlanID, &e.PlanName, &e.Tier, &e.DeviceLimit, &e.DataLimitBytes, &e.Multihop, &e.Obfuscation,
			&e.SubscriptionID, &e.Status, &e.PeriodEnd, &e.CancelAtPeriodEnd, &e.UsedBytes, &e.ActiveDevices)
	if err != nil {
		return nil, store.NotFound(err)
	}
	return &e, nil
}
