package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	adminhandler "github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/admin/handler"
	transactionsdto "github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/dto"
	transactionservice "github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/service"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/middleware"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/expirystate"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/phone"
)

// stubSubscribers answers the panel's subscriber surface; the tests below drive
// only what they exercise and record what the handler asked for.
type stubSubscribers struct {
	page     *transactionsdto.AdminSubscriberPage
	listErr  error
	lastList *transactionsdto.AdminSubscriberFilter

	verification *transactionsdto.AdminSubscriberVerification
	verifyErr    error
	lastVerify   string
}

func (s *stubSubscribers) ListSubscribers(
	_ context.Context,
	filter *transactionsdto.AdminSubscriberFilter,
) (*transactionsdto.AdminSubscriberPage, error) {
	s.lastList = filter
	return s.page, s.listErr
}

func (s *stubSubscribers) VerifySubscriber(
	_ context.Context,
	phoneNumber string,
) (*transactionsdto.AdminSubscriberVerification, error) {
	s.lastVerify = phoneNumber
	return s.verification, s.verifyErr
}

func subscriberEngine(t *testing.T, subscribers *stubSubscribers, resolver stubResolver) *gin.Engine {
	t.Helper()

	gin.SetMode(gin.TestMode)
	guard := middleware.NewAdminGuard(resolver,
		middleware.AdminCookieSettings{Name: "hotspot_admin"}, zap.NewNop())

	engine := gin.New()
	adminhandler.NewSubscriberHandler(subscribers, guard).RegisterRoutes(engine.Group("/api"))
	return engine
}

func panelSubscriberPage() *transactionsdto.AdminSubscriberPage {
	return &transactionsdto.AdminSubscriberPage{
		Items: []transactionsdto.AdminSubscriberSummaryResponse{
			{
				PhoneNumber:    "6281200000001",
				PackageID:      7,
				PackageName:    "Paket Mingguan",
				AmountIDR:      25000,
				PurchaseCount:  3,
				State:          expirystate.StateExpiring,
				AppExpiresAt:   "2026-10-24T08:00:00Z",
				LastPurchaseAt: "2026-10-22T08:00:00Z",
			},
		},
		TotalCount: 1,
		Page:       1,
		PageSize:   20,
	}
}

// ADR 0024 §3 gives every role the subscriber list and the verification: it is the
// read support answers calls with, and it holds no credential to withhold.
func TestSubscriberHandlerServesEveryRoleAndWithholdsNoCredential(t *testing.T) {
	t.Parallel()

	for _, role := range []string{"owner", "support", "auditor"} {
		subscribers := &stubSubscribers{page: panelSubscriberPage()}
		engine := subscriberEngine(t, subscribers, stubResolver{role: role})

		recorder := doPackageRequest(t, engine, http.MethodGet, "/api/admin/subscribers", "", true)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s list = %d (%s)", role, recorder.Code, recorder.Body.String())
		}

		var body struct {
			Data       []map[string]any `json:"data"`
			TotalCount int64            `json:"total_count"`
			Page       int              `json:"page"`
			PageSize   int              `json:"page_size"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s list: %v", role, err)
		}
		if len(body.Data) != 1 || body.TotalCount != 1 || body.Page != 1 || body.PageSize != 20 {
			t.Fatalf("%s envelope = %+v", role, body)
		}
		if _, leaked := body.Data[0]["pin"]; leaked {
			t.Fatalf("%s response carries a pin field: %s", role, recorder.Body.String())
		}
	}
}

func TestSubscriberHandlerRefusesAnUnauthenticatedCall(t *testing.T) {
	t.Parallel()

	engine := subscriberEngine(t, &stubSubscribers{page: panelSubscriberPage()},
		stubResolver{role: "owner"})

	for _, path := range []string{
		"/api/admin/subscribers",
		"/api/admin/subscribers/6281200000001/verify",
	} {
		recorder := doPackageRequest(t, engine, http.MethodGet, path, "", false)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s = %d, want 401 (%s)", path, recorder.Code, recorder.Body.String())
		}
	}
}

func TestSubscriberHandlerPassesTheFilterThroughUnchanged(t *testing.T) {
	t.Parallel()

	subscribers := &stubSubscribers{page: panelSubscriberPage()}
	engine := subscriberEngine(t, subscribers, stubResolver{role: "support"})

	recorder := doPackageRequest(t, engine, http.MethodGet,
		"/api/admin/subscribers?phone_number=081200000001"+
			"&expires_from=2026-10-23&expires_to=2026-10-24&page=2&page_size=50", "", true)
	if recorder.Code != http.StatusOK {
		t.Fatalf("list = %d (%s)", recorder.Code, recorder.Body.String())
	}

	if subscribers.lastList == nil {
		t.Fatal("the handler never asked the service")
	}
	if subscribers.lastList.PhoneNumber != "081200000001" ||
		subscribers.lastList.ExpiresFrom != "2026-10-23" ||
		subscribers.lastList.ExpiresTo != "2026-10-24" ||
		subscribers.lastList.Page != 2 ||
		subscribers.lastList.PageSize != 50 {
		t.Fatalf("filter reached the service as %+v", subscribers.lastList)
	}
}

func TestSubscriberHandlerMapsTheListRefusals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		listErr  error
		path     string
		wantCode int
		wantKey  string
	}{
		{
			name: "a filter the search cannot answer",
			listErr: &transactionservice.FilterError{
				Field: "phone_number", Reason: "Phone Number tidak valid.",
			},
			path:     "/api/admin/subscribers?phone_number=bukan-nomor",
			wantCode: http.StatusUnprocessableEntity,
			wantKey:  "Phone Number tidak valid.",
		},
		{
			name:     "the sentinel without a field reason",
			listErr:  transactionservice.ErrFilterInvalid,
			path:     "/api/admin/subscribers",
			wantCode: http.StatusUnprocessableEntity,
			wantKey:  "Filter pengguna tidak valid.",
		},
		{
			name:     "an unexpected failure stays generic",
			listErr:  errors.New("postgres exploded"),
			path:     "/api/admin/subscribers",
			wantCode: http.StatusInternalServerError,
			wantKey:  "Terjadi kesalahan pada server.",
		},
		{
			name:     "a malformed page is the transport's own refusal",
			path:     "/api/admin/subscribers?page=dua",
			wantCode: http.StatusBadRequest,
			wantKey:  "Filter tidak valid: page dan page_size harus angka dalam rentangnya.",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			engine := subscriberEngine(t, &stubSubscribers{
				page:    panelSubscriberPage(),
				listErr: testCase.listErr,
			}, stubResolver{role: "owner"})

			recorder := doPackageRequest(t, engine, http.MethodGet, testCase.path, "", true)
			if recorder.Code != testCase.wantCode {
				t.Fatalf("%s = %d, want %d (%s)",
					testCase.path, recorder.Code, testCase.wantCode, recorder.Body.String())
			}
			if message, _ := errorPayload(t, recorder.Body.Bytes())["message"].(string); message != testCase.wantKey {
				t.Fatalf("message = %q, want %q", message, testCase.wantKey)
			}
		})
	}
}

// The verification is the honesty boundary of this ticket: a MySQL outage has its
// own status and its own sentence, so no screen can render it as "expired".
func TestSubscriberHandlerReportsVerificationTruthfully(t *testing.T) {
	t.Parallel()

	appExpiry, radiusExpiry := "2026-10-24T08:00:00Z", "2026-10-24T09:00:00Z"
	cases := []struct {
		name         string
		verification *transactionsdto.AdminSubscriberVerification
		verifyErr    error
		wantCode     int
		wantMatch    bool
		wantMessage  string
		registered   bool
	}{
		{
			name: "matching expirations",
			verification: &transactionsdto.AdminSubscriberVerification{
				AppExpiry: &appExpiry, FreeRADIUSExpiry: &appExpiry, Match: true,
			},
			wantCode:  http.StatusOK,
			wantMatch: true,
		},
		{
			name: "different expirations",
			verification: &transactionsdto.AdminSubscriberVerification{
				AppExpiry: &appExpiry, FreeRADIUSExpiry: &radiusExpiry,
			},
			wantCode: http.StatusOK,
		},
		{
			name:         "an unknown account on both sides is not a match",
			verification: &transactionsdto.AdminSubscriberVerification{},
			wantCode:     http.StatusOK,
		},
		{
			name:        "free radius cannot be read",
			verifyErr:   transactionservice.ErrVerifyUnavailable,
			wantCode:    http.StatusServiceUnavailable,
			wantMessage: "Tidak dapat diverifikasi: FreeRADIUS tidak menjawab.",
		},
		{
			name:        "a phone number that is not one",
			verifyErr:   phone.ErrInvalid,
			wantCode:    http.StatusBadRequest,
			wantMessage: "Phone Number tidak valid.",
		},
		{
			name:        "an unexpected failure stays generic",
			verifyErr:   errors.New("postgres exploded"),
			wantCode:    http.StatusInternalServerError,
			wantMessage: "Terjadi kesalahan pada server.",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			subscribers := &stubSubscribers{
				verification: testCase.verification,
				verifyErr:    testCase.verifyErr,
			}
			engine := subscriberEngine(t, subscribers, stubResolver{role: "auditor"})

			recorder := doPackageRequest(t, engine, http.MethodGet,
				"/api/admin/subscribers/6281200000001/verify", "", true)
			if recorder.Code != testCase.wantCode {
				t.Fatalf("verify = %d, want %d (%s)",
					recorder.Code, testCase.wantCode, recorder.Body.String())
			}

			if testCase.wantCode != http.StatusOK {
				message, _ := errorPayload(t, recorder.Body.Bytes())["message"].(string)
				if message != testCase.wantMessage {
					t.Fatalf("message = %q, want %q", message, testCase.wantMessage)
				}
				return
			}

			var body struct {
				Data struct {
					AppExpiry        *string `json:"app_expiry"`
					FreeRADIUSExpiry *string `json:"freeradius_expiry"`
					Match            bool    `json:"match"`
				} `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode verify body %q: %v", recorder.Body.String(), err)
			}
			if body.Data.Match != testCase.wantMatch {
				t.Fatalf("match = %v, want %v", body.Data.Match, testCase.wantMatch)
			}
			if subscribers.lastVerify != "6281200000001" {
				t.Fatalf("verification was asked about %q", subscribers.lastVerify)
			}
		})
	}
}
