// This file holds the panel's Transaction read surface: the search an operator runs
// while answering a buyer's call. It is a read-only view — the panel never changes a
// Transaction — and it is deliberately separate from the buyer's History so neither
// contract can grow a field the other must not have (PRD #35).
package service

import (
	"context"
	"errors"

	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/dto"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/entity"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/repository"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/panelwindow"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/phone"
)

// ErrFilterInvalid is the panel's "this search cannot be answered" sentinel. The
// handler maps it to one 422 with the reason, and a caller branches on the value
// rather than on message text.
var ErrFilterInvalid = errors.New("transaction filter is invalid")

// Panel page bounds, the same numbers the buyer's history uses so the panel has one
// pagination shape to learn (PRD #35).
const (
	defaultPanelPageSize = 20
	maxPanelPageSize     = 100
)

// FilterError names the refused filter and why, in the words the panel shows. It
// implements Is so every rule reads as ErrFilterInvalid while the message still
// tells the operator what to fix.
type FilterError struct {
	Field  string
	Reason string
}

// Error is the operator-facing reason, never a Go value dump.
func (e *FilterError) Error() string { return e.Reason }

// Is makes errors.Is(err, ErrFilterInvalid) true for every filter rule.
func (e *FilterError) Is(target error) bool { return target == ErrFilterInvalid }

// ListTransactions answers the panel's search. It reads the page once and the SMS
// statuses once for the whole page, so a page of a hundred rows is two queries, not
// a hundred.
func (s *service) ListTransactions(
	ctx context.Context,
	filter *dto.AdminTransactionFilter,
) (*dto.AdminTransactionPage, error) {
	params, err := panelParams(filter)
	if err != nil {
		return nil, err
	}

	rows, total, err := s.repo.ListForPanel(ctx, params)
	if err != nil {
		return nil, err
	}

	statuses, err := s.sms.LatestStatuses(ctx, panelPhoneNumbers(rows))
	if err != nil {
		// The rows are the answer to the call; inventing an SMS status to keep the
		// list rendering would be worse than saying the read failed.
		return nil, err
	}

	items := make([]dto.AdminTransactionSummaryResponse, 0, len(rows))
	for index := range rows {
		row := &rows[index]
		status, hasStatus := statuses[row.PhoneNumber]
		items = append(items, toAdminSummary(row, status, hasStatus))
	}
	return &dto.AdminTransactionPage{
		Items:      items,
		TotalCount: total,
		Page:       params.Page,
		PageSize:   params.PageSize,
	}, nil
}

// panelParams turns the panel's query into the repository's own params, which is
// where every rule about a searchable value lives. The transport's binding tags are
// one caller's gate, not the boundary.
func panelParams(filter *dto.AdminTransactionFilter) (repository.PanelListParams, error) {
	params := repository.PanelListParams{Page: 1, PageSize: defaultPanelPageSize}
	if filter == nil {
		return params, nil
	}

	params.Page, params.PageSize = panelPage(filter.Page, filter.PageSize)

	state, err := panelState(filter.State)
	if err != nil {
		return params, err
	}
	params.State = state

	phoneNumber, err := panelPhoneNumber(filter.PhoneNumber)
	if err != nil {
		return params, err
	}
	params.PhoneNumber = phoneNumber
	params.PackageID = filter.PackageID

	window, err := panelWindow(filter.From, filter.To, "")
	if err != nil {
		return params, err
	}
	params.From = window.From
	params.To = window.To
	return params, nil
}

// panelState keeps one state only when the lifecycle knows it. An unknown value is
// a typo, and answering it with an empty page would read as "no such Transaction".
func panelState(raw string) (*entity.State, error) {
	if raw == "" {
		return nil, nil
	}

	state := entity.State(raw)
	if !state.Known() {
		return nil, &FilterError{Field: "state", Reason: "State transaksi tidak dikenal."}
	}
	return &state, nil
}

// panelPhoneNumber canonicalizes the input because the panel may receive the number
// in the form the buyer typed it; a search that only matched the canonical form
// would answer "no results" for a real customer. An input that is not a Phone Number
// cannot match any row.
func panelPhoneNumber(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}

	normalized, err := phone.Normalize(raw)
	if err != nil {
		return "", &FilterError{Field: "phone_number", Reason: "Phone Number tidak valid."}
	}
	return normalized, nil
}

// panelPage clamps the page bounds every panel list uses. A zero size would
// otherwise mean "no LIMIT" and hand back the whole table, and a page below one
// would compute a negative offset. One helper, so a new list cannot inherit a
// different clamp by copying one of them.
func panelPage(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = defaultPanelPageSize
	}
	if pageSize > maxPanelPageSize {
		pageSize = maxPanelPageSize
	}
	return page, pageSize
}

// panelWindow parses the day bounds every panel list shares. fieldPrefix names the
// two fields in the caller's own search ("" for from/to, "expires_" for
// expires_from/expires_to), so the refused field is the one the operator typed.
func panelWindow(rawFrom, rawTo, fieldPrefix string) (panelwindow.Window, error) {
	window, err := panelwindow.Of(rawFrom, rawTo)
	if err != nil {
		var dateError *panelwindow.DateError
		if errors.As(err, &dateError) {
			return panelwindow.Window{}, &FilterError{
				Field:  fieldPrefix + dateError.Field,
				Reason: dateError.Reason,
			}
		}
		return panelwindow.Window{}, err
	}
	return window, nil
}

// panelPhoneNumbers collects the page's Phone Numbers for the one status read.
func panelPhoneNumbers(rows []entity.Transaction) []string {
	numbers := make([]string, 0, len(rows))
	for index := range rows {
		numbers = append(numbers, rows[index].PhoneNumber)
	}
	return numbers
}
