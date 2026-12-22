// This file holds the panel's subscriber aggregate: one row per Phone Number
// that bought something through the application. The aggregate is SQL rather
// than a fold in Go because "one row per buyer, newest terms, last expiry" is a
// question Postgres answers with one index scan while a page of Transaction rows
// would answer it only by reading every purchase the buyer ever made.
package repository

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"
)

// subscriberProvisioned is the predicate every subscriber read shares: only a
// provisioned purchase ever reached FreeRADIUS, and only a row carrying the
// target expiration has an Active Period end to report. A pending or expired
// purchase, and an account created directly in FreeRADIUS, are both excluded by
// it (PRD slice 2 butir 3).
const subscriberProvisioned = `state = 'provisioned' AND provision_target_expiration IS NOT NULL`

// subscriberExpiry is the one expression for "the Active Period end the
// application's own purchases imply". The list and the verification both build
// on it, so a row and its verification cannot disagree about which purchase
// counts.
const subscriberExpiry = `MAX(provision_target_expiration)`

// subscriberCTE is the aggregate every subscriber read starts from. DISTINCT ON
// keeps the newest provisioned Transaction per Phone Number (for its snapshot),
// while the window functions still see every row of the partition — they are
// evaluated before DISTINCT — so MAX and COUNT describe all of the buyer's
// purchases, not just the newest one.
const subscriberCTE = `
WITH subscribers AS (
    SELECT DISTINCT ON (phone_number)
        phone_number,
        ` + subscriberExpiry + ` OVER (PARTITION BY phone_number) AS app_expires_at,
        COUNT(*) OVER (PARTITION BY phone_number) AS purchase_count,
        package_id,
        package_name,
        amount_idr,
        created_at AS last_purchase_at
    FROM transactions
    WHERE ` + subscriberProvisioned + `
    ORDER BY phone_number, created_at DESC, id DESC
)`

// ListSubscribers is the panel's subscriber list. The count and the page are
// built from one CTE, so the total always describes the rows the caller asked
// for. Soonest expiring first: the operator's next call is the buyer whose
// Active Period ends first.
func (r *transactionRepository) ListSubscribers(
	ctx context.Context,
	params SubscriberListParams,
) ([]SubscriberAggregate, int64, error) {
	// The page bounds belong with the SQL: a zero PageSize would otherwise mean
	// "no LIMIT" and hand back every buyer the system ever had.
	if params.Page < 1 {
		params.Page = 1
	}
	if params.PageSize < 1 {
		params.PageSize = 1
	}

	where, filters := subscriberWhere(params)

	var total int64
	countQuery := subscriberCTE + `
SELECT COUNT(*) FROM subscribers` + where
	if err := r.db.WithContext(ctx).Raw(countQuery, filters...).Scan(&total).Error; err != nil {
		r.logger.Error("count panel subscribers", zap.Error(err))
		return nil, 0, fmt.Errorf("count panel subscribers: %w", err)
	}

	pageQuery := subscriberCTE + `
SELECT phone_number, app_expires_at, purchase_count, package_id, package_name, amount_idr, last_purchase_at
FROM subscribers` + where + `
ORDER BY app_expires_at ASC, phone_number ASC
LIMIT ? OFFSET ?`

	rows := make([]SubscriberAggregate, 0, params.PageSize)
	if err := r.db.WithContext(ctx).
		Raw(pageQuery, append(filters, params.PageSize, (params.Page-1)*params.PageSize)...).
		Scan(&rows).Error; err != nil {
		r.logger.Error("read panel subscribers", zap.Error(err))
		return nil, 0, fmt.Errorf("read panel subscribers: %w", err)
	}
	return rows, total, nil
}

// SubscriberExpiration answers for one Phone Number with the same predicate and
// expression the list uses (subscriberProvisioned, subscriberExpiry), so a row
// can never show one end while its verification compares another.
func (r *transactionRepository) SubscriberExpiration(
	ctx context.Context,
	phoneNumber string,
) (time.Time, bool, error) {
	query := `
SELECT ` + subscriberExpiry + ` AS app_expires_at
FROM transactions
WHERE phone_number = ?
  AND ` + subscriberProvisioned

	var row struct {
		AppExpiresAt *time.Time `gorm:"column:app_expires_at"`
	}
	if err := r.db.WithContext(ctx).Raw(query, phoneNumber).Scan(&row).Error; err != nil {
		r.logger.Error("read subscriber expiration",
			zap.String("phone_number", phoneNumber), zap.Error(err))
		return time.Time{}, false, fmt.Errorf("read subscriber expiration: %w", err)
	}
	if row.AppExpiresAt == nil {
		// No provisioned purchase: the aggregate has no row to report. That is the
		// honest "this application never sold to this number", not an error.
		return time.Time{}, false, nil
	}
	return *row.AppExpiresAt, true, nil
}

// subscriberWhere renders the filter clauses shared by the count and the page.
// The arguments are returned separately so the caller can append its own page
// bounds without rebuilding the list.
func subscriberWhere(params SubscriberListParams) (string, []any) {
	where := " WHERE 1 = 1"
	filters := make([]any, 0, 3)

	if params.PhoneNumber != "" {
		where += " AND phone_number = ?"
		filters = append(filters, params.PhoneNumber)
	}
	if params.ExpiresFrom != nil {
		where += " AND app_expires_at >= ?"
		filters = append(filters, *params.ExpiresFrom)
	}
	if params.ExpiresTo != nil {
		where += " AND app_expires_at < ?"
		filters = append(filters, *params.ExpiresTo)
	}
	return where, filters
}
