// Package repository is the persistence edge of the Transaction domain. Every
// state change is a single guarded UPDATE (`WHERE state = <expected>`), the same
// pattern the Magic Link (used_at IS NULL) and the SMS outbox use: two concurrent
// callers cannot both win, and the loser learns it changed nothing.
package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/entity"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/audit"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/database"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/phone"
)

// ErrNotFound means no Transaction matches the lookup (including one that
// belongs to another Phone Number: the service reports both as not found).
var ErrNotFound = errors.New("transaction not found")

// ListParams is the pagination this repository understands. It is owned here
// rather than reusing dto.TransactionFilter, so a change to the HTTP validation
// tags can never change what persistence queries on (golden rule 14).
type ListParams struct {
	Page     int
	PageSize int
}

// PanelListParams is the panel's Transaction search: the filters an operator types
// while answering a buyer's call. It is owned here rather than reusing
// dto.AdminTransactionFilter for the same reason ListParams is (golden rule 14).
//
// The time window is half-open — From inclusive, To exclusive — so two adjacent
// days never both match the same row and a day is always exactly 24 hours.
type PanelListParams struct {
	State       *entity.State
	PhoneNumber string
	PackageID   uint
	From        *time.Time
	To          *time.Time
	Page        int
	PageSize    int
}

// SubscriberListParams is the panel's subscriber search. The window bounds the
// Active Period end rather than the purchase date, because "who expires today" is
// the question an operator asks it, and it is half-open for the same reason the
// Transaction window is.
type SubscriberListParams struct {
	PhoneNumber string
	ExpiresFrom *time.Time
	ExpiresTo   *time.Time
	Page        int
	PageSize    int
}

// SubscriberAggregate is one Phone Number's purchased subscriptions as one row:
// the last Active Period end across its provisioned Transactions, the snapshot of
// its newest purchase, and how many purchases that took. It belongs to
// persistence rather than to a DTO: it is a query result, not an HTTP body.
type SubscriberAggregate struct {
	PhoneNumber    string    `gorm:"column:phone_number"`
	AppExpiresAt   time.Time `gorm:"column:app_expires_at"`
	PurchaseCount  int64     `gorm:"column:purchase_count"`
	PackageID      uint      `gorm:"column:package_id"`
	PackageName    string    `gorm:"column:package_name"`
	AmountIDR      int64     `gorm:"column:amount_idr"`
	LastPurchaseAt time.Time `gorm:"column:last_purchase_at"`
}

// SnapshotTarget is a pending Transaction whose catalog snapshot is still
// missing, reduced to the two fields the backfill needs. It belongs to
// persistence rather than to a DTO: it is a migration query result, not an HTTP
// body.
type SnapshotTarget struct {
	ID        uint
	PackageID uint
}

// Repository persists Transactions.
type Repository interface {
	// Create stores a new Transaction. When another pending Transaction already
	// exists for the same Phone Number and Package, the partial unique index
	// rejects this insert; the caller resolves that into the existing row.
	Create(ctx context.Context, transaction *entity.Transaction) error
	// GetByID returns one Transaction or ErrNotFound.
	GetByID(ctx context.Context, id uint) (*entity.Transaction, error)
	// GetByReference returns one Transaction by this system's reference or
	// ErrNotFound. Callbacks look transactions up this way.
	GetByReference(ctx context.Context, reference string) (*entity.Transaction, error)
	// Pending returns the live pending Transaction for one Phone Number and
	// Package, or nil when there is none. This is the idempotency read of
	// checkout: a repeat "Bayar" gets the same Transaction back.
	Pending(ctx context.Context, phoneNumber string, packageID uint, now time.Time) (*entity.Transaction, error)
	// Transition moves a Transaction from one state to another only when it is
	// still in the expected state, and reports whether it did. A repeated
	// callback loses the race here instead of transitioning twice.
	Transition(ctx context.Context, id uint, from, to entity.State, at time.Time) (bool, error)
	// SetProvisioningPlan stores the target Active Period end and the encrypted
	// PIN exactly once, and reports whether this call wrote them. Losing the guard
	// means another attempt already decided the plan (ADR 0016).
	SetProvisioningPlan(
		ctx context.Context, id uint, target time.Time, ciphertext []byte, keyVersion int, at time.Time,
	) (bool, error)
	// WithTx runs fn inside one Postgres transaction, so a caller can commit two
	// domains' writes together without holding a database handle (ADR 0016).
	WithTx(ctx context.Context, fn func(context.Context, database.Tx) error) error
	// MarkProvisioned moves paid → provisioned inside the caller's transaction and
	// reports whether this attempt won the guard.
	MarkProvisioned(ctx context.Context, tx database.Tx, id uint, at time.Time) (bool, error)
	// BumpProvisionAttempts increments this Transaction's attempt counter and
	// returns the new value, so the attempt log line can say which try this was
	// (ADR 0018).
	BumpProvisionAttempts(ctx context.Context, id uint, at time.Time) (int, error)
	// ProvisionCounts returns how many paid Transactions are still owed and how
	// many attempts they have cost, which is the operator's stuck-signal
	// (ADR 0018).
	ProvisionCounts(ctx context.Context) (ProvisionCounts, error)
	// PaidIDs returns the ids of paid Transactions provisioning still owes, oldest
	// first, so a sweep retries what a lost wake-up left behind.
	PaidIDs(ctx context.Context, limit int) ([]uint, error)
	// ReconcilableIDs returns the ids of pending Transactions still payable at
	// `now`, soonest deadline first, so the reconciliation sweep asks the gateway
	// only about payments whose deadline can still be met (ADR 0018).
	ReconcilableIDs(ctx context.Context, now time.Time, limit int) ([]uint, error)
	// LatestProvisioned returns the newest provisioned Transaction of one Phone
	// Number, or nil when the buyer has none. It is where the current PIN lives.
	LatestProvisioned(ctx context.Context, phoneNumber string) (*entity.Transaction, error)
	// ListByPhone returns one page of a Phone Number's Transactions, newest first,
	// plus the total number of rows, so Account Status can paginate its history
	// (ADR 0017).
	ListByPhone(ctx context.Context, phoneNumber string, params ListParams) ([]entity.Transaction, int64, error)
	// ListForPanel returns one page of the panel's Transaction search, newest
	// first, plus the total number of matching rows. Every field of the row is
	// returned because the panel shows the snapshot the buyer was sold; the PIN is
	// not part of the mapping and never leaves this repository for this caller.
	ListForPanel(ctx context.Context, params PanelListParams) ([]entity.Transaction, int64, error)
	// ListSubscribers returns one page of the panel's subscriber list: one row per
	// Phone Number with a provisioned Transaction, built by the aggregate in SQL so
	// a buyer with ten Extends is one row and not ten (PRD slice 2 butir 3).
	ListSubscribers(ctx context.Context, params SubscriberListParams) ([]SubscriberAggregate, int64, error)
	// SubscriberExpiration returns the Active Period end the application's own
	// recorded purchases imply for one Phone Number, or found=false when the number
	// has no provisioned Transaction. It is the "app" side of the panel's
	// verification against FreeRADIUS, and it reads the same expression the list
	// does so a row and its verification cannot disagree.
	SubscriberExpiration(ctx context.Context, phoneNumber string) (time.Time, bool, error)
	// RecordPINReveal appends the trail row of one PIN reveal attempt. A reveal
	// changes no row, so there is no change to commit the row with; this method
	// opens the transaction the entry is written in itself, through the same
	// WithinTx every writer uses (ADR 0027 §2, §4).
	RecordPINReveal(ctx context.Context, entry audit.Entry) error
	// UnprovisionedWithoutSnapshot returns paid and pending Transactions created
	// before the catalog terms were stored on the row, oldest first and after the
	// given id, so `migrate` can fill them in bounded batches (ADR 0026). A
	// provisioned row has no missing terms to fill: its effect is already in
	// FreeRADIUS.
	UnprovisionedWithoutSnapshot(
		ctx context.Context, afterID uint, limit int,
	) ([]SnapshotTarget, error)
	// FillSnapshot writes the catalog terms that are still missing on a pending or
	// paid Transaction and reports whether this call wrote them. Each column is
	// filled only when absent, so a valid duration is never overwritten because the
	// rate limit is empty. The state guard keeps a provisioned row's history
	// untouched.
	FillSnapshot(ctx context.Context, id uint, durationMinutes int, rateLimit string) (bool, error)
	// ExpireOverdue moves every pending Transaction whose deadline has passed to
	// expired and returns the rows it changed, so the caller can log one
	// transition per Transaction without reading them again (ADR 0018). The clock
	// is the caller's, so the rule stays testable.
	ExpireOverdue(ctx context.Context, now time.Time) ([]Expired, error)
	// ExpirePending closes the overdue pending Transaction for one Phone Number
	// and Package, if there is one. Checkout calls it before opening a new
	// Transaction so a deadline the worker has not swept yet cannot block the
	// partial unique index.
	ExpirePending(ctx context.Context, phoneNumber string, packageID uint, now time.Time) ([]Expired, error)
}

// ProvisionCounts is the provisioning backlog at one instant. It belongs to
// persistence rather than to a DTO: it is a query result, not an HTTP body.
type ProvisionCounts struct {
	PaidAwaiting int64 `gorm:"column:paid_awaiting"`
	Attempts     int64 `gorm:"column:attempts"`
}

// Expired is the part of a Transaction an expiry sweep needs to log the change it
// made: the identity, not the whole row. It belongs to persistence, not to HTTP.
type Expired struct {
	ID          uint
	Reference   string
	PhoneNumber string
}

type transactionRepository struct {
	db       *gorm.DB
	recorder audit.Recorder
	logger   *zap.Logger
}

// NewRepository builds the GORM-backed repository; Fx injects the handle and the
// audit recorder the one audited read needs (ADR 0027).
func NewRepository(db *gorm.DB, recorder audit.Recorder, logger *zap.Logger) Repository {
	return &transactionRepository{db: db, recorder: recorder, logger: logger}
}

func (r *transactionRepository) Create(ctx context.Context, transaction *entity.Transaction) error {
	if err := r.db.WithContext(ctx).Create(transaction).Error; err != nil {
		// The caller decides whether the failure is the "one pending per session"
		// guard; logging it as an error here would report normal races as faults.
		return fmt.Errorf("create transaction: %w", err)
	}
	return nil
}

func (r *transactionRepository) GetByID(ctx context.Context, id uint) (*entity.Transaction, error) {
	var row entity.Transaction
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		r.logger.Error("read transaction", zap.Uint("transaction_id", id), zap.Error(err))
		return nil, fmt.Errorf("read transaction %d: %w", id, err)
	}
	return &row, nil
}

func (r *transactionRepository) GetByReference(
	ctx context.Context,
	reference string,
) (*entity.Transaction, error) {
	var row entity.Transaction
	if err := r.db.WithContext(ctx).Where("reference = ?", reference).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		r.logger.Error("read transaction by reference", zap.String("reference", reference), zap.Error(err))
		return nil, fmt.Errorf("read transaction %s: %w", reference, err)
	}
	return &row, nil
}

func (r *transactionRepository) Pending(
	ctx context.Context,
	phoneNumber string,
	packageID uint,
	now time.Time,
) (*entity.Transaction, error) {
	var row entity.Transaction

	err := r.db.WithContext(ctx).
		Where("phone_number = ? AND package_id = ? AND state = ? AND expires_at > ?",
			phoneNumber, packageID, entity.StatePending, now).
		Order("id DESC").
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		r.logger.Error("read pending transaction", zap.Error(err))
		return nil, fmt.Errorf("read pending transaction: %w", err)
	}
	return &row, nil
}

func (r *transactionRepository) Transition(
	ctx context.Context,
	id uint,
	from, to entity.State,
	at time.Time,
) (bool, error) {
	updates := map[string]any{
		"state":      to,
		"updated_at": at,
	}
	if to == entity.StatePaid {
		updates["paid_at"] = at
	}

	result := r.db.WithContext(ctx).
		Model(&entity.Transaction{}).
		Where("id = ? AND state = ?", id, from).
		Updates(updates)
	if result.Error != nil {
		r.logger.Error("transition transaction",
			zap.Uint("transaction_id", id),
			zap.String("from", string(from)),
			zap.String("to", string(to)),
			zap.Error(result.Error),
		)
		return false, fmt.Errorf("transition transaction %d to %s: %w", id, to, result.Error)
	}
	return result.RowsAffected > 0, nil
}

func (r *transactionRepository) SetProvisioningPlan(
	ctx context.Context,
	id uint,
	target time.Time,
	ciphertext []byte,
	keyVersion int,
	at time.Time,
) (bool, error) {
	// One guard for both values: a half-written plan (expiration without a PIN)
	// would let a retry generate a different PIN than the one already queued.
	result := r.db.WithContext(ctx).
		Model(&entity.Transaction{}).
		Where("id = ? AND provision_target_expiration IS NULL AND pin_ciphertext IS NULL", id).
		Updates(map[string]any{
			"provision_target_expiration": target,
			"pin_ciphertext":              ciphertext,
			"pin_key_version":             keyVersion,
			"updated_at":                  at,
		})
	if result.Error != nil {
		r.logger.Error("store provisioning plan", zap.Uint("transaction_id", id), zap.Error(result.Error))
		return false, fmt.Errorf("store provisioning plan for %d: %w", id, result.Error)
	}
	return result.RowsAffected > 0, nil
}

func (r *transactionRepository) WithTx(
	ctx context.Context,
	fn func(context.Context, database.Tx) error,
) error {
	err := database.WithinTx(ctx, r.db, func(tx database.Tx) error {
		return fn(ctx, tx)
	})
	if err != nil {
		// The caller that composed the transaction reports it: logging here would
		// report the same failure twice (the statements inside already log theirs).
		return fmt.Errorf("provisioning transaction: %w", err)
	}
	return nil
}

func (r *transactionRepository) MarkProvisioned(
	ctx context.Context,
	tx database.Tx,
	id uint,
	at time.Time,
) (bool, error) {
	result := tx.DB().WithContext(ctx).
		Model(&entity.Transaction{}).
		Where("id = ? AND state = ?", id, entity.StatePaid).
		Updates(map[string]any{
			"state":      entity.StateProvisioned,
			"updated_at": at,
		})
	if result.Error != nil {
		r.logger.Error("mark transaction provisioned", zap.Uint("transaction_id", id), zap.Error(result.Error))
		return false, fmt.Errorf("mark transaction %d provisioned: %w", id, result.Error)
	}
	return result.RowsAffected > 0, nil
}

func (r *transactionRepository) PaidIDs(ctx context.Context, limit int) ([]uint, error) {
	var ids []uint
	err := r.db.WithContext(ctx).
		Model(&entity.Transaction{}).
		Where("state = ?", entity.StatePaid).
		Order("id ASC").
		Limit(limit).
		Pluck("id", &ids).Error
	if err != nil {
		r.logger.Error("read paid transactions", zap.Error(err))
		return nil, fmt.Errorf("read paid transactions: %w", err)
	}
	return ids, nil
}

func (r *transactionRepository) ReconcilableIDs(ctx context.Context, now time.Time, limit int) ([]uint, error) {
	var ids []uint
	err := r.db.WithContext(ctx).
		Model(&entity.Transaction{}).
		Where("state = ? AND expires_at > ?", entity.StatePending, now).
		Order("expires_at ASC").
		Limit(limit).
		Pluck("id", &ids).Error
	if err != nil {
		r.logger.Error("read reconcilable transactions", zap.Error(err))
		return nil, fmt.Errorf("read reconcilable transactions: %w", err)
	}
	return ids, nil
}

func (r *transactionRepository) LatestProvisioned(
	ctx context.Context,
	phoneNumber string,
) (*entity.Transaction, error) {
	var row entity.Transaction
	err := r.db.WithContext(ctx).
		Where("phone_number = ? AND state = ?", phoneNumber, entity.StateProvisioned).
		Order("id DESC").
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		r.logger.Error("read latest provisioned transaction", zap.Error(err))
		return nil, fmt.Errorf("read latest provisioned transaction: %w", err)
	}
	return &row, nil
}

func (r *transactionRepository) ListByPhone(
	ctx context.Context,
	phoneNumber string,
	params ListParams,
) ([]entity.Transaction, int64, error) {
	// A fresh statement per query: reusing one *gorm.DB for count and page would
	// let the second call inherit the first one's SELECT list.
	query := func() *gorm.DB {
		return r.db.WithContext(ctx).Model(&entity.Transaction{}).
			Where("phone_number = ?", phoneNumber)
	}

	var total int64
	if err := query().Count(&total).Error; err != nil {
		r.logger.Error("count transaction history", zap.String("phone_number", phone.Mask(phoneNumber)),
			zap.Error(err))
		return nil, 0, fmt.Errorf("count transaction history: %w", err)
	}

	var rows []entity.Transaction
	err := query().
		Order("id DESC").
		Offset((params.Page - 1) * params.PageSize).
		Limit(params.PageSize).
		Find(&rows).Error
	if err != nil {
		r.logger.Error("list transaction history", zap.String("phone_number", phone.Mask(phoneNumber)),
			zap.Error(err))
		return nil, 0, fmt.Errorf("list transaction history: %w", err)
	}
	return rows, total, nil
}

// ListForPanel is the panel's search. The count and the page are built by the same
// expression, so the total a caller paginates with always describes the rows it
// asked for.
func (r *transactionRepository) ListForPanel(
	ctx context.Context,
	params PanelListParams,
) ([]entity.Transaction, int64, error) {
	// The page bounds belong with the SQL, not with one caller's politeness: a
	// zero PageSize would otherwise mean "no LIMIT" and hand back the whole table.
	if params.Page < 1 {
		params.Page = 1
	}
	if params.PageSize < 1 {
		params.PageSize = 1
	}

	// A fresh statement per query: reusing one *gorm.DB for count and page would
	// let the second call inherit the first one's SELECT list.
	query := func() *gorm.DB {
		statement := r.db.WithContext(ctx).Model(&entity.Transaction{})
		if params.State != nil {
			statement = statement.Where("state = ?", *params.State)
		}
		if params.PhoneNumber != "" {
			statement = statement.Where("phone_number = ?", params.PhoneNumber)
		}
		if params.PackageID > 0 {
			statement = statement.Where("package_id = ?", params.PackageID)
		}
		if params.From != nil {
			statement = statement.Where("created_at >= ?", *params.From)
		}
		if params.To != nil {
			statement = statement.Where("created_at < ?", *params.To)
		}
		return statement
	}

	var total int64
	if err := query().Count(&total).Error; err != nil {
		r.logger.Error("count panel transactions", zap.Error(err))
		return nil, 0, fmt.Errorf("count panel transactions: %w", err)
	}

	// Only the columns the panel maps. The row also holds the sealed PIN and the
	// payment instructions; a read surface that never shows them has no reason to
	// carry them through memory (ADR 0016).
	var rows []entity.Transaction
	err := query().
		Select("id", "reference", "phone_number", "package_id", "package_name", "amount_idr",
			"channel", "channel_name", "state", "gateway_reference", "provision_attempts",
			"created_at", "paid_at", "expires_at").
		Order("created_at DESC, id DESC").
		Offset((params.Page - 1) * params.PageSize).
		Limit(params.PageSize).
		Find(&rows).Error
	if err != nil {
		r.logger.Error("list panel transactions", zap.Error(err))
		return nil, 0, fmt.Errorf("list panel transactions: %w", err)
	}
	return rows, total, nil
}

func (r *transactionRepository) UnprovisionedWithoutSnapshot(
	ctx context.Context,
	afterID uint,
	limit int,
) ([]SnapshotTarget, error) {
	query := r.db.WithContext(ctx).
		Model(&entity.Transaction{}).
		Select("id", "package_id").
		Where("state IN (?, ?) AND id > ? AND (duration_minutes = 0 OR rate_limit = '')",
			entity.StatePending, entity.StatePaid, afterID).
		Order("id")
	if limit > 0 {
		query = query.Limit(limit)
	}

	var targets []SnapshotTarget
	if err := query.Scan(&targets).Error; err != nil {
		r.logger.Error("read transactions without a catalog snapshot", zap.Error(err))
		return nil, fmt.Errorf("read transactions without a catalog snapshot: %w", err)
	}
	return targets, nil
}

func (r *transactionRepository) FillSnapshot(
	ctx context.Context,
	id uint,
	durationMinutes int,
	rateLimit string,
) (bool, error) {
	result := r.db.WithContext(ctx).
		Model(&entity.Transaction{}).
		Where("id = ? AND state IN (?, ?) AND (duration_minutes = 0 OR rate_limit = '')",
			id, entity.StatePending, entity.StatePaid).
		Updates(map[string]any{
			"duration_minutes": gorm.Expr(
				"CASE WHEN duration_minutes = 0 THEN ? ELSE duration_minutes END", durationMinutes),
			"rate_limit": gorm.Expr(
				"CASE WHEN rate_limit = '' THEN ? ELSE rate_limit END", rateLimit),
		})
	if result.Error != nil {
		r.logger.Error("fill transaction snapshot", zap.Uint("transaction_id", id), zap.Error(result.Error))
		return false, fmt.Errorf("fill transaction snapshot for %d: %w", id, result.Error)
	}
	return result.RowsAffected > 0, nil
}

func (r *transactionRepository) ExpirePending(
	ctx context.Context,
	phoneNumber string,
	packageID uint,
	now time.Time,
) ([]Expired, error) {
	return r.expire(ctx, now,
		"phone_number = ? AND package_id = ? AND state = ? AND expires_at <= ?",
		phoneNumber, packageID, entity.StatePending, now,
	)
}

func (r *transactionRepository) ExpireOverdue(ctx context.Context, now time.Time) ([]Expired, error) {
	return r.expire(ctx, now,
		"state = ? AND expires_at <= ?", entity.StatePending, now,
	)
}

// expire is the one guarded UPDATE both expiry paths use: closing a deadline is
// the same operation whether it is scoped to one session or to the whole table.
// RETURNING keeps that single statement while still naming every row it changed,
// which is what the transition log needs (ADR 0018).
func (r *transactionRepository) expire(
	ctx context.Context,
	now time.Time,
	condition string,
	args ...any,
) ([]Expired, error) {
	returning := make([]Expired, 0)

	statement := `UPDATE transactions
		SET state = ?, updated_at = ?
		WHERE deleted_at IS NULL AND ` + condition + `
		RETURNING id, reference, phone_number`
	parameters := append([]any{entity.StateExpired, now}, args...)

	err := r.db.WithContext(ctx).Raw(statement, parameters...).Scan(&returning).Error
	if err != nil {
		r.logger.Error("expire overdue transactions", zap.String("condition", condition), zap.Error(err))
		return nil, fmt.Errorf("expire overdue transactions: %w", err)
	}
	return returning, nil
}

func (r *transactionRepository) BumpProvisionAttempts(
	ctx context.Context,
	id uint,
	at time.Time,
) (int, error) {
	var attempt int
	err := r.db.WithContext(ctx).Raw(
		`UPDATE transactions
		SET provision_attempts = provision_attempts + 1, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL
		RETURNING provision_attempts`,
		at, id,
	).Scan(&attempt).Error
	if err != nil {
		r.logger.Error("count provisioning attempt", zap.Uint("transaction_id", id), zap.Error(err))
		return 0, fmt.Errorf("count provisioning attempt for %d: %w", id, err)
	}
	return attempt, nil
}

// ProvisionCounts sums the provisioning backlog: rows still waiting, and the
// attempts they have already cost. Both are zero once the backlog clears.
func (r *transactionRepository) ProvisionCounts(ctx context.Context) (ProvisionCounts, error) {
	var counts ProvisionCounts
	err := r.db.WithContext(ctx).Raw(`
		SELECT
			COUNT(*) AS paid_awaiting,
			COALESCE(SUM(provision_attempts), 0) AS attempts
		FROM transactions
		WHERE state = ? AND deleted_at IS NULL`,
		entity.StatePaid,
	).Scan(&counts).Error
	if err != nil {
		r.logger.Error("count paid transactions", zap.Error(err))
		return ProvisionCounts{}, fmt.Errorf("count paid transactions: %w", err)
	}
	return counts, nil
}
