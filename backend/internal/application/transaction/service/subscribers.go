// This file holds the panel's subscriber surface: the aggregate of provisioned
// Transactions, and the verification of one Phone Number against FreeRADIUS. It
// is a separate surface from Service because only this one needs the FreeRADIUS
// read port — checkout must never wait on MySQL, and a constructor that cannot be
// built without it would say otherwise.
package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/provisioning"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/dto"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/repository"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/clock"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/expirystate"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/panelwindow"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/phone"
)

// ErrVerifyUnavailable means the application's own record was read but FreeRADIUS
// could not be. It is deliberately not "no match": a MySQL outage must never be
// rendered as a buyer whose account is fine being marked expired (PRD slice 2
// butir 3).
var ErrVerifyUnavailable = errors.New("free radius cannot be read")

// SubscriberSettings is the one knob this surface needs: the same "almost over"
// window Account Status uses. It is read from account.expiry_warning_hours, not
// from a second key, so one deployment has one threshold.
type SubscriberSettings struct {
	// ExpiryWarning is the window before the Active Period end that counts as
	// "expiring" (ADR 0017).
	ExpiryWarning time.Duration
}

// SubscriberReader is the panel's subscriber surface. Both methods are read-only:
// nothing here changes a Transaction or a FreeRADIUS row.
type SubscriberReader interface {
	// ListSubscribers returns one page of buyers aggregated per Phone Number,
	// classified with Account Status's own threshold.
	ListSubscribers(ctx context.Context, filter *dto.AdminSubscriberFilter) (
		*dto.AdminSubscriberPage, error)
	// VerifySubscriber compares the Active Period end the purchase records imply
	// with the one FreeRADIUS holds, for one Phone Number.
	VerifySubscriber(ctx context.Context, phoneNumber string) (
		*dto.AdminSubscriberVerification, error)
}

type subscriberReader struct {
	repo        repository.Repository
	expirations provisioning.ExpirationReader
	clock       clock.Clock
	settings    SubscriberSettings
	logger      *zap.Logger
}

// NewSubscriberReader builds the panel's subscriber surface; Fx injects the
// repository, the FreeRADIUS read port, the shared clock and the threshold.
func NewSubscriberReader(
	repo repository.Repository,
	expirations provisioning.ExpirationReader,
	clock clock.Clock,
	settings SubscriberSettings,
	logger *zap.Logger,
) SubscriberReader {
	return &subscriberReader{
		repo:        repo,
		expirations: expirations,
		clock:       clock,
		settings:    settings,
		logger:      logger,
	}
}

func (s *subscriberReader) ListSubscribers(
	ctx context.Context,
	filter *dto.AdminSubscriberFilter,
) (*dto.AdminSubscriberPage, error) {
	params, err := subscriberParams(filter)
	if err != nil {
		return nil, err
	}

	rows, total, err := s.repo.ListSubscribers(ctx, params)
	if err != nil {
		return nil, err
	}

	now := s.clock.Now()
	items := make([]dto.AdminSubscriberSummaryResponse, 0, len(rows))
	for index := range rows {
		items = append(items, toSubscriberSummary(&rows[index], now, s.settings.ExpiryWarning))
	}
	return &dto.AdminSubscriberPage{
		Items:      items,
		TotalCount: total,
		Page:       params.Page,
		PageSize:   params.PageSize,
	}, nil
}

func (s *subscriberReader) VerifySubscriber(
	ctx context.Context,
	phoneNumber string,
) (*dto.AdminSubscriberVerification, error) {
	normalized, err := phone.Normalize(phoneNumber)
	if err != nil {
		// The handler answers this as a bad request: a path segment that is not a
		// Phone Number names nothing to verify.
		return nil, err
	}

	appExpiry, found, err := s.repo.SubscriberExpiration(ctx, normalized)
	if err != nil {
		return nil, err
	}

	current, err := s.expirations.Expiration(ctx, normalized)
	if err != nil {
		s.logger.Error("read freeradius expiration for verification",
			zap.String("phone_number", normalized), zap.Error(err))
		return nil, fmt.Errorf("%w: %w", ErrVerifyUnavailable, err)
	}

	verification := &dto.AdminSubscriberVerification{}
	if found {
		verification.AppExpiry = formatInstant(appExpiry)
	}
	if current.Found {
		verification.FreeRADIUSExpiry = formatInstant(current.ExpiresAt)
	}

	// Two nulls are not a match: neither side holding a period is the empty state,
	// and saying "cocok" there would claim agreement about nothing. Epoch seconds
	// are the unit FreeRADIUS stores, so sub-second drift cannot split a match.
	verification.Match = found && current.Found &&
		appExpiry.Unix() == current.ExpiresAt.Unix()
	return verification, nil
}

// subscriberParams turns the panel's query into the repository's params, which is
// where every rule about a searchable value lives.
func subscriberParams(filter *dto.AdminSubscriberFilter) (repository.SubscriberListParams, error) {
	params := repository.SubscriberListParams{Page: 1, PageSize: defaultPanelPageSize}
	if filter == nil {
		return params, nil
	}

	if filter.Page > 0 {
		params.Page = filter.Page
	}
	if filter.PageSize > 0 {
		params.PageSize = filter.PageSize
	}
	if params.PageSize > maxPanelPageSize {
		params.PageSize = maxPanelPageSize
	}

	phoneNumber, err := panelPhoneNumber(filter.PhoneNumber)
	if err != nil {
		return params, err
	}
	params.PhoneNumber = phoneNumber

	window, err := panelwindow.Of(filter.ExpiresFrom, filter.ExpiresTo)
	if err != nil {
		return params, subscriberDayError(err)
	}
	params.ExpiresFrom = window.From
	params.ExpiresTo = window.To
	return params, nil
}

// subscriberDayError renames the refused bound to this search's own fields, so the
// panel can put the message beside the input the operator actually typed.
func subscriberDayError(err error) error {
	var dateError *panelwindow.DateError
	if errors.As(err, &dateError) {
		return &FilterError{Field: "expires_" + dateError.Field, Reason: dateError.Reason}
	}
	return err
}

// formatInstant renders one expiration the way every panel column and fixture
// writes it: UTC, RFC 3339.
func formatInstant(at time.Time) *string {
	formatted := at.UTC().Format(time.RFC3339)
	return &formatted
}

// toSubscriberSummary maps one aggregate row for the panel's list. The state comes
// from pkg/expiry, the same call Account Status makes, so "almost over" flips on
// the same second on both surfaces.
func toSubscriberSummary(
	row *repository.SubscriberAggregate,
	now time.Time,
	warning time.Duration,
) dto.AdminSubscriberSummaryResponse {
	return dto.AdminSubscriberSummaryResponse{
		PhoneNumber:    row.PhoneNumber,
		PackageID:      row.PackageID,
		PackageName:    row.PackageName,
		AmountIDR:      row.AmountIDR,
		PurchaseCount:  row.PurchaseCount,
		State:          expirystate.Classify(row.AppExpiresAt, now, warning),
		AppExpiresAt:   row.AppExpiresAt.UTC().Format(time.RFC3339),
		LastPurchaseAt: row.LastPurchaseAt.UTC().Format(time.RFC3339),
	}
}
