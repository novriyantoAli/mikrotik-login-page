package dto

import "github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/expirystate"

// AdminSubscriberFilter is the panel's subscriber search: the questions an
// operator asks while a buyer is on the phone — "is this number still online,
// and until when". The day bounds name the Active Period end the operator read
// in the list, not the purchase date, and they are days in the deployment's own
// zone (WIB) exactly like the other two panel lists.
type AdminSubscriberFilter struct {
	// PhoneNumber is the exact number, accepted in the form the buyer types it.
	// The panel searches for the caller, not for a segment of the customer base.
	PhoneNumber string `form:"phone_number"`
	// ExpiresFrom/ExpiresTo bound the Active Period end, `YYYY-MM-DD`, inclusive
	// of both named days.
	ExpiresFrom string `form:"expires_from"`
	ExpiresTo   string `form:"expires_to"`
	Page        int    `form:"page" binding:"omitempty,min=1"`
	PageSize    int    `form:"page_size" binding:"omitempty,min=1,max=100"`
}

// AdminSubscriberSummaryResponse is one Phone Number in the panel's subscriber
// list. It is an aggregate of the buyer's provisioned Transactions — the
// application's own purchase records — never a read of FreeRADIUS: FreeRADIUS
// knows accounts this system never sold, and the panel must not pretend it can
// list them (PRD slice 2 butir 3).
//
// PackageName and AmountIDR are the snapshot of the newest purchase (ADR 0026),
// and PurchaseCount is how many provisioned purchases that Phone Number made, so
// three Extends read as one subscriber with three purchases.
type AdminSubscriberSummaryResponse struct {
	PhoneNumber    string            `json:"phone_number" example:"6281234567890"`
	PackageID      uint              `json:"package_id" example:"1"`
	PackageName    string            `json:"package_name" example:"Paket Harian"`
	AmountIDR      int64             `json:"amount_idr" example:"5000"`
	PurchaseCount  int64             `json:"purchase_count" example:"3"`
	State          expirystate.State `json:"state" example:"active"`
	AppExpiresAt   string            `json:"app_expires_at" example:"2026-10-23T09:00:00Z"`
	LastPurchaseAt string            `json:"last_purchase_at" example:"2026-10-21T09:00:00Z"`
}

// AdminSubscriberPage is one page of the subscriber list plus the numbers the
// panel paginates with.
type AdminSubscriberPage struct {
	Items      []AdminSubscriberSummaryResponse
	TotalCount int64
	Page       int
	PageSize   int
}

// AdminSubscriberVerification is the answer to "does FreeRADIUS agree with our
// record". A nil side means that side holds no Active Period for the Phone
// Number at all, which is different from holding a different one. An unreadable
// FreeRADIUS is not this response: the handler reports it as unavailable, so no
// screen can show a MySQL outage as "expired" (PRD slice 2 butir 3).
type AdminSubscriberVerification struct {
	AppExpiry        *string `json:"app_expiry" example:"2026-10-23T09:00:00Z"`
	FreeRADIUSExpiry *string `json:"freeradius_expiry" example:"2026-10-23T09:00:00Z"`
	Match            bool    `json:"match" example:"true"`
}
