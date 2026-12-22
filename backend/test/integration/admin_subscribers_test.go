package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	transactionsdto "github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/dto"
	transactionentity "github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/entity"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/expirystate"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/httpx"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/testutil"
)

// adminSubscribersEnvelope is GET /api/admin/subscribers as the panel reads it.
type adminSubscribersEnvelope struct {
	Data       []transactionsdto.AdminSubscriberSummaryResponse `json:"data"`
	TotalCount int64                                            `json:"total_count"`
	Page       int                                              `json:"page"`
	PageSize   int                                              `json:"page_size"`
}

// subscriberPurchase seeds one provisioned Transaction: what the buyer paid, when,
// and the Active Period end provisioning wrote into FreeRADIUS. The target
// expiration is what the aggregate reads, because that is the only place the
// application records how long the buyer actually got.
func subscriberPurchase(
	t *testing.T,
	harness *testutil.APIHarness,
	phoneNumber string,
	packageID uint,
	packageName string,
	amountIDR int64,
	createdAt, expiresAt time.Time,
) *transactionentity.Transaction {
	row := &transactionentity.Transaction{
		Reference:                 fmt.Sprintf("TRX-SUB-%s-%d", phoneNumber, createdAt.UnixNano()),
		PhoneNumber:               phoneNumber,
		PackageID:                 packageID,
		PackageName:               packageName,
		AmountIDR:                 amountIDR,
		DurationMinutes:           1440,
		RateLimit:                 "5M/5M",
		Channel:                   "BRIVA",
		ChannelName:               "BRIVA",
		State:                     transactionentity.StateProvisioned,
		GatewayReference:          "GW-" + phoneNumber,
		ProvisionAttempts:         1,
		CreatedAt:                 createdAt,
		ExpiresAt:                 createdAt.Add(time.Hour),
		ProvisionTargetExpiration: &expiresAt,
	}
	return seedPanelTransaction(t, harness, row)
}

func listPanelSubscribers(
	t *testing.T,
	harness *testutil.APIHarness,
	cookie *http.Cookie,
	query url.Values,
) (*httptestResponse, adminSubscribersEnvelope) {
	t.Helper()

	path := "/api/admin/subscribers"
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	recorder := harness.DoRequest(t, http.MethodGet, path, nil, withCookie(cookie, ownerIP))

	envelope := adminSubscribersEnvelope{}
	if recorder.Code == http.StatusOK {
		if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decode %s response %q: %v", path, recorder.Body.String(), err)
		}
	}
	return &httptestResponse{code: recorder.Code, body: recorder.Body.Bytes()}, envelope
}

func verifySubscriber(
	t *testing.T,
	harness *testutil.APIHarness,
	cookie *http.Cookie,
	phoneNumber string,
) (*httptestResponse, transactionsdto.AdminSubscriberVerification) {
	t.Helper()

	path := "/api/admin/subscribers/" + phoneNumber + "/verify"
	recorder := harness.DoRequest(t, http.MethodGet, path, nil, withCookie(cookie, ownerIP))

	verification := transactionsdto.AdminSubscriberVerification{}
	if recorder.Code == http.StatusOK {
		var envelope struct {
			Data transactionsdto.AdminSubscriberVerification `json:"data"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decode %s response %q: %v", path, recorder.Body.String(), err)
		}
		verification = envelope.Data
	}
	return &httptestResponse{code: recorder.Code, body: recorder.Body.Bytes()}, verification
}

// TestAdminSubscribers_ThreePurchasesAreOneRow is the aggregate's whole reason to
// exist: a buyer who extended twice is one subscriber whose Active Period ends at
// the last target FreeRADIUS was given, not three rows an operator has to add up.
func TestAdminSubscribers_ThreePurchasesAreOneRow(t *testing.T) {
	harness := newPanelHarness(t)
	cookie := panelOwner(t, harness)
	now := harness.Doubles.Now()

	base := now.Add(-72 * time.Hour)
	lastExpiry := now.Add(48 * time.Hour)
	subscriberPurchase(t, harness, "6281200000501", 1, "Paket Harian", 5000, base, now.Add(-24*time.Hour))
	subscriberPurchase(t, harness, "6281200000501", 2, "Paket Mingguan", 25000,
		base.Add(24*time.Hour), now.Add(24*time.Hour))
	subscriberPurchase(t, harness, "6281200000501", 3, "Paket Bulanan", 50000,
		base.Add(48*time.Hour), lastExpiry)

	response, envelope := listPanelSubscribers(t, harness, cookie, url.Values{})
	if response.code != http.StatusOK {
		t.Fatalf("list = %d (%s)", response.code, response.body)
	}
	if envelope.TotalCount != 1 || len(envelope.Data) != 1 {
		t.Fatalf("total = %d with %d rows, want one subscriber", envelope.TotalCount, len(envelope.Data))
	}

	row := envelope.Data[0]
	if row.PhoneNumber != "6281200000501" {
		t.Fatalf("phone_number = %q", row.PhoneNumber)
	}
	if row.PurchaseCount != 3 {
		t.Fatalf("purchase_count = %d, want 3", row.PurchaseCount)
	}
	if want := lastExpiry.Format(time.RFC3339); row.AppExpiresAt != want {
		t.Fatalf("app_expires_at = %q, want the last target %q", row.AppExpiresAt, want)
	}
	// The newest purchase's snapshot, not the catalog and not the older purchases.
	if row.PackageName != "Paket Bulanan" || row.AmountIDR != 50000 {
		t.Fatalf("row shows %q/%d, want the newest purchase's Paket Bulanan/50000",
			row.PackageName, row.AmountIDR)
	}
	if row.State != expirystate.StateActive {
		t.Fatalf("state = %q, want active for an Active Period two days out", row.State)
	}
}

// TestAdminSubscribers_ClassifiesWithTheAccountThreshold keeps the panel and the
// buyer's own page on one rule: both compute "almost over" from the same window, so
// the same expiration cannot read as active on one surface and expiring on the
// other.
func TestAdminSubscribers_ClassifiesWithTheAccountThreshold(t *testing.T) {
	harness := newPanelHarness(t)
	cookie := panelOwner(t, harness)
	now := harness.Doubles.Now()

	// The deployment's default window is 24 hours (account.expiry_warning_hours).
	subscriberPurchase(t, harness, "6281200000601", 1, "Paket Harian", 5000,
		now.Add(-time.Hour), now.Add(25*time.Hour))
	subscriberPurchase(t, harness, "6281200000602", 1, "Paket Harian", 5000,
		now.Add(-time.Hour), now.Add(24*time.Hour))
	subscriberPurchase(t, harness, "6281200000603", 1, "Paket Harian", 5000,
		now.Add(-time.Hour), now.Add(-time.Minute))

	response, envelope := listPanelSubscribers(t, harness, cookie, url.Values{})
	if response.code != http.StatusOK {
		t.Fatalf("list = %d (%s)", response.code, response.body)
	}

	got := make(map[string]string, len(envelope.Data))
	for _, row := range envelope.Data {
		got[row.PhoneNumber] = string(row.State)
	}
	want := map[string]string{
		"6281200000601": string(expirystate.StateActive),
		"6281200000602": string(expirystate.StateExpiring),
		"6281200000603": string(expirystate.StateExpired),
	}
	for phoneNumber, wantState := range want {
		if got[phoneNumber] != wantState {
			t.Fatalf("%s state = %q, want %q", phoneNumber, got[phoneNumber], wantState)
		}
	}

	// Soonest expiring first: the operator's next call is the one that ends first.
	if envelope.Data[0].PhoneNumber != "6281200000603" {
		t.Fatalf("first row = %q, want the expired one first", envelope.Data[0].PhoneNumber)
	}
}

// TestAdminSubscribers_OnlyListsBuyersThisApplicationSoldTo is the contract the
// panel states in words: it reads the application's purchase records, so an account
// somebody created by writing to FreeRADIUS directly is simply not on this list.
func TestAdminSubscribers_OnlyListsBuyersThisApplicationSoldTo(t *testing.T) {
	harness := newPanelHarness(t)
	cookie := panelOwner(t, harness)
	now := harness.Doubles.Now()

	// An account that exists only in FreeRADIUS: no Transaction here at all.
	harness.Doubles.RadiusReader.SetExpiration("6281200000701", now.Add(10*time.Hour))
	// A purchase that never got provisioned: it must not be counted either.
	seedPanelTransaction(t, harness, panelTransactionAt(
		"6281200000702", 1, transactionentity.StatePaid, now.Add(-time.Hour)))

	response, envelope := listPanelSubscribers(t, harness, cookie, url.Values{})
	if response.code != http.StatusOK {
		t.Fatalf("list = %d (%s)", response.code, response.body)
	}
	if len(envelope.Data) != 0 || envelope.TotalCount != 0 {
		t.Fatalf("list = %+v, want an empty page: neither number was sold a provisioned Package",
			envelope)
	}

	// The verification still answers for the FreeRADIUS-only account, and it says the
	// application has no record of it rather than pretending it is inactive.
	verifyResponse, verification := verifySubscriber(t, harness, cookie, "6281200000701")
	if verifyResponse.code != http.StatusOK {
		t.Fatalf("verify = %d (%s)", verifyResponse.code, verifyResponse.body)
	}
	if verification.AppExpiry != nil {
		t.Fatalf("app_expiry = %v, want null for a number with no purchase", *verification.AppExpiry)
	}
	if verification.Match {
		t.Fatal("match = true, want false when the application has no record")
	}
}

// TestAdminSubscribers_AnswersTheExpiryWindowAndPhoneSearch covers both filters, and
// the day they mean: the panel's day is WIB, so a row that expires at 00:30 WIB is on
// that day, not on the UTC one.
func TestAdminSubscribers_AnswersTheExpiryWindowAndPhoneSearch(t *testing.T) {
	harness := newPanelHarness(t)
	cookie := panelOwner(t, harness)
	now := harness.Doubles.Now()

	// 23 October 00:30 WIB is 22 October 17:30 UTC.
	wibMorning := time.Date(2026, time.October, 22, 17, 30, 0, 0, time.UTC)
	wibEvening := time.Date(2026, time.October, 23, 16, 0, 0, 0, time.UTC)

	subscriberPurchase(t, harness, "6281200000801", 1, "Paket Harian", 5000,
		now.Add(-time.Hour), wibMorning)
	subscriberPurchase(t, harness, "6281200000802", 1, "Paket Harian", 5000,
		now.Add(-time.Hour), wibEvening)

	cases := []struct {
		name  string
		query url.Values
		want  []string
	}{
		{
			name:  "everything",
			query: url.Values{},
			want:  []string{"6281200000801", "6281200000802"},
		},
		{
			name:  "one whole WIB day",
			query: url.Values{"expires_from": {"2026-10-23"}, "expires_to": {"2026-10-23"}},
			want:  []string{"6281200000801", "6281200000802"},
		},
		{
			name:  "from a day onwards",
			query: url.Values{"expires_from": {"2026-10-24"}},
			want:  []string{},
		},
		{
			name:  "the phone number typed the national way",
			query: url.Values{"phone_number": {"081200000802"}},
			want:  []string{"6281200000802"},
		},
		{
			name:  "a filter that matches nothing is an empty page, not an error",
			query: url.Values{"phone_number": {"081200000899"}},
			want:  []string{},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			response, envelope := listPanelSubscribers(t, harness, cookie, testCase.query)
			if response.code != http.StatusOK {
				t.Fatalf("status = %d (%s)", response.code, response.body)
			}

			got := make([]string, 0, len(envelope.Data))
			for _, row := range envelope.Data {
				got = append(got, row.PhoneNumber)
			}
			if len(got) != len(testCase.want) {
				t.Fatalf("rows = %v, want %v", got, testCase.want)
			}
			for index := range got {
				if got[index] != testCase.want[index] {
					t.Fatalf("rows = %v, want %v", got, testCase.want)
				}
			}
			if envelope.TotalCount != int64(len(testCase.want)) {
				t.Fatalf("total_count = %d, want %d", envelope.TotalCount, len(testCase.want))
			}
		})
	}

	// A typo is the search's own 422, not an empty page.
	response, _ := listPanelSubscribers(t, harness, cookie,
		url.Values{"expires_from": {"23-10-2026"}})
	if response.code != http.StatusUnprocessableEntity {
		t.Fatalf("bad day = %d (%s), want 422", response.code, response.body)
	}
	var body httpx.ErrorResponse
	if err := json.Unmarshal(response.body, &body); err != nil {
		t.Fatalf("decode refusal: %v", err)
	}
	if body.Error.Code != httpx.CodeInvalidRequest {
		t.Fatalf("code = %q, want %q", body.Error.Code, httpx.CodeInvalidRequest)
	}
}

// TestAdminSubscribers_VerificationComparesWithFreeRADIUS is the ticket's honesty
// test: agreement, disagreement and an unreadable FreeRADIUS must be three different
// answers, and the last one must not look like "expired".
func TestAdminSubscribers_VerificationComparesWithFreeRADIUS(t *testing.T) {
	harness := newPanelHarness(t)
	cookie := panelOwner(t, harness)
	now := harness.Doubles.Now()

	appExpiry := now.Add(10 * time.Hour)
	subscriberPurchase(t, harness, "6281200000901", 1, "Paket Harian", 5000,
		now.Add(-time.Hour), appExpiry)

	t.Run("FreeRADIUS agrees", func(t *testing.T) {
		harness.Doubles.RadiusReader.SetExpiration("6281200000901", appExpiry)

		response, verification := verifySubscriber(t, harness, cookie, "6281200000901")
		if response.code != http.StatusOK {
			t.Fatalf("verify = %d (%s)", response.code, response.body)
		}
		if !verification.Match {
			t.Fatalf("match = false, want true for two equal expirations")
		}
		if verification.AppExpiry == nil || verification.FreeRADIUSExpiry == nil {
			t.Fatalf("both sides must be reported: %+v", verification)
		}
	})

	t.Run("FreeRADIUS disagrees", func(t *testing.T) {
		harness.Doubles.RadiusReader.SetExpiration("6281200000901", appExpiry.Add(time.Hour))

		response, verification := verifySubscriber(t, harness, cookie, "6281200000901")
		if response.code != http.StatusOK {
			t.Fatalf("verify = %d (%s)", response.code, response.body)
		}
		if verification.Match {
			t.Fatal("match = true, want false for two different expirations")
		}
		if verification.AppExpiry == nil || verification.FreeRADIUSExpiry == nil {
			t.Fatalf("both sides must be reported: %+v", verification)
		}
		if *verification.AppExpiry == *verification.FreeRADIUSExpiry {
			t.Fatalf("the two sides were reported as equal: %+v", verification)
		}
	})

	t.Run("FreeRADIUS cannot be read", func(t *testing.T) {
		harness.Doubles.RadiusReader.Err = fmt.Errorf("mysql is down")
		t.Cleanup(func() { harness.Doubles.RadiusReader.Err = nil })

		response, _ := verifySubscriber(t, harness, cookie, "6281200000901")
		if response.code != http.StatusServiceUnavailable {
			t.Fatalf("verify = %d (%s), want 503", response.code, response.body)
		}

		var body httpx.ErrorResponse
		if err := json.Unmarshal(response.body, &body); err != nil {
			t.Fatalf("decode refusal: %v", err)
		}
		if body.Error.Code != httpx.CodeDependencyFailed {
			t.Fatalf("code = %q, want %q", body.Error.Code, httpx.CodeDependencyFailed)
		}
		if body.Error.Message != "Tidak dapat diverifikasi: FreeRADIUS tidak menjawab." {
			t.Fatalf("message = %q, want the operator's own sentence", body.Error.Message)
		}
	})

	t.Run("the path segment is not a Phone Number", func(t *testing.T) {
		response, _ := verifySubscriber(t, harness, cookie, "bukan-nomor")
		if response.code != http.StatusBadRequest {
			t.Fatalf("verify = %d (%s), want 400", response.code, response.body)
		}
	})
}

// TestAdminSubscribers_OpenToEveryRole is the subscriber column of ADR 0024 §3: all
// three roles read, because this is the surface support answers calls with and it
// holds no credential.
func TestAdminSubscribers_OpenToEveryRole(t *testing.T) {
	harness := newPanelHarness(t)
	now := harness.Doubles.Now()
	subscriberPurchase(t, harness, "6281200001101", 1, "Paket Harian", 5000,
		now.Add(-time.Hour), now.Add(10*time.Hour))
	harness.Doubles.RadiusReader.SetExpiration("6281200001101", now.Add(10*time.Hour))

	ownerCookie := panelOwner(t, harness)
	_, ownerPassword := ownerCredentials()

	for _, role := range []struct {
		role     string
		email    string
		password string
	}{
		{"support", "support-pengguna@example.test", "kata-sandi-support-yang-panjang"},
		{"auditor", "auditor-pengguna@example.test", "kata-sandi-auditor-yang-panjang"},
	} {
		if response := createAdminRow(t, harness, ownerCookie, role.email, role.role,
			role.password, ownerIP); response.code != http.StatusCreated {
			t.Fatalf("create %s = %d (%s)", role.role, response.code, response.body)
		}
	}

	roles := map[string]string{
		"owner":   ownerPassword,
		"support": "kata-sandi-support-yang-panjang",
		"auditor": "kata-sandi-auditor-yang-panjang",
	}
	emails := map[string]string{
		"owner":   ownerCredentialsEmail(),
		"support": "support-pengguna@example.test",
		"auditor": "auditor-pengguna@example.test",
	}

	for role, password := range roles {
		cookie := mustAdminSession(t, harness, emails[role], password, ownerIP)

		response, envelope := listPanelSubscribers(t, harness, cookie, url.Values{})
		if response.code != http.StatusOK {
			t.Fatalf("%s list = %d (%s)", role, response.code, response.body)
		}
		if len(envelope.Data) != 1 {
			t.Fatalf("%s saw %d rows, want 1", role, len(envelope.Data))
		}

		verifyResponse, verification := verifySubscriber(t, harness, cookie, "6281200001101")
		if verifyResponse.code != http.StatusOK {
			t.Fatalf("%s verify = %d (%s)", role, verifyResponse.code, verifyResponse.body)
		}
		if !verification.Match {
			t.Fatalf("%s verify = %+v, want a match", role, verification)
		}
	}

	// No session at all is 401 for both reads, never 403: "sign in", not "not you".
	for _, path := range []string{
		"/api/admin/subscribers",
		"/api/admin/subscribers/6281200001101/verify",
	} {
		recorder := harness.DoRequest(t, http.MethodGet, path, nil, nil)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s = %d, want 401", path, recorder.Code)
		}
	}
}

// TestAdminSubscriberContract_FixtureMatchesDTO keeps the shared fixture, the DTO and
// the panel's zod schema one shape, so a field either side forgets fails here or
// there.
func TestAdminSubscriberContract_FixtureMatchesDTO(t *testing.T) {
	raw := loadContract(t, "admin-subscribers.response.json")

	var envelope adminSubscribersEnvelope
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		t.Fatalf("fixture does not decode into the panel's subscriber DTO: %v", err)
	}
	if len(envelope.Data) != 1 {
		t.Fatalf("fixture carries %d rows, want 1", len(envelope.Data))
	}

	row := envelope.Data[0]
	if row.PhoneNumber == "" || row.PackageName == "" || row.AppExpiresAt == "" ||
		row.LastPurchaseAt == "" || row.PurchaseCount == 0 {
		t.Fatalf("fixture row is incomplete: %+v", row)
	}
	if envelope.TotalCount != 1 || envelope.Page != 1 || envelope.PageSize != 20 {
		t.Fatalf("fixture envelope = %+v", envelope)
	}

	// The verification fixture is decoded by the panel's schema test, so both sides
	// read the same body here too.
	verifyRaw := loadContract(t, "admin-subscriber-verify.response.json")
	var verifyEnvelope struct {
		Data transactionsdto.AdminSubscriberVerification `json:"data"`
	}
	verifyDecoder := json.NewDecoder(bytes.NewReader(verifyRaw))
	verifyDecoder.DisallowUnknownFields()
	if err := verifyDecoder.Decode(&verifyEnvelope); err != nil {
		t.Fatalf("fixture does not decode into the panel's verification DTO: %v", err)
	}
	if verifyEnvelope.Data.AppExpiry == nil || verifyEnvelope.Data.FreeRADIUSExpiry == nil {
		t.Fatalf("fixture verification is incomplete: %+v", verifyEnvelope.Data)
	}
	if verifyEnvelope.Data.Match {
		t.Fatalf("fixture claims a match while reporting two different expiries: %+v",
			verifyEnvelope.Data)
	}
	verifyRoundTrip, err := json.Marshal(verifyEnvelope)
	if err != nil {
		t.Fatalf("marshal the panel's verification envelope: %v", err)
	}
	assertSameJSONShape(t, decodeJSON(t, verifyRaw), decodeJSON(t, verifyRoundTrip), "$")

	roundTrip, err := json.Marshal(envelope)
	if err != nil {
		t.Fatalf("marshal the panel's subscriber envelope: %v", err)
	}
	assertSameJSONShape(t, decodeJSON(t, raw), decodeJSON(t, roundTrip), "$")
}
