// Package handler adapts the panel's subscriber routes to HTTP. The aggregate and
// the verification rule live in the transaction domain; this file resolves the
// admin, enforces the role matrix and maps the domain's refusals onto the shared
// envelope (golden rule 2).
package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	transactionsdto "github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/dto"
	transactionservice "github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/service"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/middleware"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/httpx"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/phone"
)

// SubscriberHandler serves `/api/admin/subscribers`. It depends on the transaction
// domain's narrow read surface, never on its repository (golden rule 5).
type SubscriberHandler struct {
	subscribers transactionservice.SubscriberReader
	guard       *middleware.AdminGuard
}

// NewSubscriberHandler builds the handler; Fx injects the subscriber surface and
// the admin guard.
func NewSubscriberHandler(
	subscribers transactionservice.SubscriberReader,
	guard *middleware.AdminGuard,
) *SubscriberHandler {
	return &SubscriberHandler{subscribers: subscribers, guard: guard}
}

// RegisterRoutes mounts the panel's subscriber reads. Every role may use both
// (ADR 0024 §3): this is how support answers "is my internet still active", and
// neither route reveals a credential.
func (h *SubscriberHandler) RegisterRoutes(api *gin.RouterGroup) {
	panel := api.Group("/admin/subscribers", h.guard.Require())
	{
		panel.GET("", h.ListSubscribers)
		panel.GET("/:phone_number/verify", h.VerifySubscriber)
	}
}

// ListSubscribers returns one page of subscribers aggregated from the
// application's own provisioned Transactions. Accounts that exist only in
// FreeRADIUS are not part of this list, and the response says so in its shape:
// every row here was sold by this system (PRD slice 2 butir 3).
//
//	@Summary		List active subscribers
//	@Description	One row per Phone Number with a provisioned purchase: last Active Period end,
//	@Description	latest Package snapshot, purchase count and derived state. Accounts created
//	@Description	outside the application do not appear.
//	@Tags			admin-subscribers
//	@Produce		json
//	@Param			phone_number	query		string	false	"Exact Phone Number; the form a buyer types is accepted"
//	@Param			expires_from	query		string	false	"First Active Period end included, YYYY-MM-DD"
//	@Param			expires_to		query		string	false	"Last Active Period end included, YYYY-MM-DD"
//	@Param			page			query		int		false	"Page, starting at 1"
//	@Param			page_size		query		int		false	"Rows per page, at most 100"
//	@Success		200	{object}	httpx.PagedEnvelope{data=[]transactionsdto.AdminSubscriberSummaryResponse}
//	@Failure		400	{object}	httpx.ErrorResponse	"page, page_size or one of the day bounds is not a value in range"
//	@Failure		401	{object}	httpx.ErrorResponse	"no live admin session"
//	@Failure		422	{object}	httpx.ErrorResponse	"a filter value the search cannot answer"
//	@Router			/admin/subscribers [get]
func (h *SubscriberHandler) ListSubscribers(c *gin.Context) {
	var filter transactionsdto.AdminSubscriberFilter
	if err := c.ShouldBindQuery(&filter); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeInvalidRequest,
			"Filter tidak valid: page dan page_size harus angka dalam rentangnya.")
		return
	}

	page, err := h.subscribers.ListSubscribers(c.Request.Context(), &filter)
	if err != nil {
		writeSubscriberListError(c, err)
		return
	}

	httpx.Paged(c, http.StatusOK, page.Items, page.TotalCount, page.Page, page.PageSize)
}

// VerifySubscriber compares the Active Period end this system's records imply with
// the one FreeRADIUS holds, so an operator can tell "our row is stale" from "the
// buyer is fine". FreeRADIUS being unreachable is its own answer (503): it is not a
// mismatch and not an inactive account.
//
//	@Summary		Verify one subscriber against FreeRADIUS
//	@Description	Returns the application's recorded Active Period end, the one FreeRADIUS holds,
//	@Description	and whether they agree. A null side means that side holds no Active Period at all.
//	@Tags			admin-subscribers
//	@Produce		json
//	@Param			phone_number	path	string	true	"Phone Number, canonical or as the buyer typed it"
//	@Success		200	{object}	httpx.Envelope{data=transactionsdto.AdminSubscriberVerification}
//	@Failure		400	{object}	httpx.ErrorResponse	"the path segment is not a Phone Number"
//	@Failure		401	{object}	httpx.ErrorResponse	"no live admin session"
//	@Failure		503	{object}	httpx.ErrorResponse	"FreeRADIUS could not be read"
//	@Router			/admin/subscribers/{phone_number}/verify [get]
func (h *SubscriberHandler) VerifySubscriber(c *gin.Context) {
	verification, err := h.subscribers.VerifySubscriber(
		c.Request.Context(), c.Param("phone_number"))
	if err != nil {
		writeSubscriberVerifyError(c, err)
		return
	}

	httpx.Data(c, http.StatusOK, verification)
}

// writeSubscriberListError maps the search's refusals onto the panel's statuses.
// The filter reasons are operator-facing copy; an unexpected failure stays a
// generic 500 so no internal text leaks.
func writeSubscriberListError(c *gin.Context, err error) {
	var filterError *transactionservice.FilterError

	switch {
	case errors.As(err, &filterError):
		httpx.Error(c, http.StatusUnprocessableEntity, httpx.CodeInvalidRequest, filterError.Reason)
	case errors.Is(err, transactionservice.ErrFilterInvalid):
		httpx.Error(c, http.StatusUnprocessableEntity, httpx.CodeInvalidRequest,
			"Filter pengguna tidak valid.")
	default:
		httpx.Internal(c)
	}
}

// writeSubscriberVerifyError keeps "cannot verify" apart from "no match": the
// operator must be able to tell a broken MySQL from a buyer whose record
// disagrees (PRD slice 2 butir 3).
func writeSubscriberVerifyError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, transactionservice.ErrVerifyUnavailable):
		httpx.Error(c, http.StatusServiceUnavailable, httpx.CodeDependencyFailed,
			"Tidak dapat diverifikasi: FreeRADIUS tidak menjawab.")
	case errors.Is(err, phone.ErrInvalid):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeInvalidRequest,
			"Phone Number tidak valid.")
	default:
		httpx.Internal(c)
	}
}
