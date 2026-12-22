package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/provisioning"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/dto"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/repository"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/application/transaction/service"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/expirystate"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/phone"
)

// subscriberRow is one Phone Number as the panel's subscriber list receives it
// from the aggregate: the newest purchase's snapshot, the last Active Period end
// among all its purchases, and how many purchases that took.
func subscriberRow(phoneNumber string, expiresAt time.Time, purchases int64) repository.SubscriberAggregate {
	return repository.SubscriberAggregate{
		PhoneNumber:    phoneNumber,
		PackageID:      7,
		PackageName:    "Paket Mingguan",
		AmountIDR:      25000,
		PurchaseCount:  purchases,
		AppExpiresAt:   expiresAt,
		LastPurchaseAt: expiresAt.Add(-48 * time.Hour),
	}
}

// The panel's subscriber list answers "who is online, and until when" from the
// application's own purchase records. The three states are the same three Account
// Status shows, computed from the same warning window (ADR 0017).
func TestListSubscribers_ClassifiesTheLastActivePeriodWithTheAccountThreshold(t *testing.T) {
	t.Parallel()

	f := newFixture()
	now := f.clock.now
	f.subscribers.rows = []repository.SubscriberAggregate{
		subscriberRow(testPhone, now.Add(25*time.Hour), 3),
		subscriberRow(otherPhone, now.Add(24*time.Hour), 1),
		subscriberRow("6281200000009", now.Add(-time.Minute), 2),
	}

	page, err := f.subscribersReader.ListSubscribers(
		context.Background(), &dto.AdminSubscriberFilter{})
	if err != nil {
		t.Fatalf("ListSubscribers: %v", err)
	}

	wantStates := []expirystate.State{
		expirystate.StateActive,
		expirystate.StateExpiring,
		expirystate.StateExpired,
	}
	if len(page.Items) != len(wantStates) {
		t.Fatalf("items = %d, want %d", len(page.Items), len(wantStates))
	}
	for index, want := range wantStates {
		if page.Items[index].State != want {
			t.Fatalf("item %d state = %q, want %q", index, page.Items[index].State, want)
		}
	}

	first := page.Items[0]
	if first.PhoneNumber != testPhone || first.PurchaseCount != 3 {
		t.Fatalf("row = %+v, want %q with 3 purchases", first, testPhone)
	}
	if first.PackageID != 7 || first.PackageName != "Paket Mingguan" || first.AmountIDR != 25000 {
		t.Fatalf("row shows %+v, want the snapshot of the newest purchase", first)
	}
	if first.AppExpiresAt != now.Add(25*time.Hour).Format(time.RFC3339) {
		t.Fatalf("app_expires_at = %q", first.AppExpiresAt)
	}
	if first.LastPurchaseAt != now.Add(-23*time.Hour).Format(time.RFC3339) {
		t.Fatalf("last_purchase_at = %q", first.LastPurchaseAt)
	}
}

// The warning window is a setting, not a constant: the panel must move with
// account.expiry_warning_hours rather than keep a second copy of it. The same two
// expirations classify differently under a one-hour window, which is what proves
// the value is read rather than hardcoded.
func TestListSubscribers_UsesTheConfiguredWarningWindow(t *testing.T) {
	t.Parallel()

	f := newFixture()
	shortWindow := service.NewSubscriberReader(
		f.repo,
		f.subscriberRadius,
		f.clock,
		service.SubscriberSettings{ExpiryWarning: time.Hour},
		f.logger,
	)
	f.subscribers.rows = []repository.SubscriberAggregate{
		subscriberRow(testPhone, f.clock.now.Add(5*time.Hour), 1),
		subscriberRow(otherPhone, f.clock.now.Add(30*time.Minute), 1),
	}

	page, err := shortWindow.ListSubscribers(context.Background(), &dto.AdminSubscriberFilter{})
	if err != nil {
		t.Fatalf("ListSubscribers: %v", err)
	}
	if page.Items[0].State != expirystate.StateActive {
		t.Fatalf("five hours out = %q, want active under a one-hour window", page.Items[0].State)
	}
	if page.Items[1].State != expirystate.StateExpiring {
		t.Fatalf("thirty minutes out = %q, want expiring under a one-hour window", page.Items[1].State)
	}
}

// The operator searches the way the buyer speaks: the national form ("0812…")
// and the canonical one must find the same row.
func TestListSubscribers_NormalisesThePhoneNumberSearch(t *testing.T) {
	t.Parallel()

	f := newFixture()

	if _, err := f.subscribersReader.ListSubscribers(context.Background(),
		&dto.AdminSubscriberFilter{PhoneNumber: "0812-0000-0001"}); err != nil {
		t.Fatalf("ListSubscribers: %v", err)
	}

	if len(f.subscribers.asked) != 1 {
		t.Fatalf("repository was asked %d times, want once", len(f.subscribers.asked))
	}
	if got := f.subscribers.asked[0].PhoneNumber; got != testPhone {
		t.Fatalf("phone_number passed down = %q, want %q", got, testPhone)
	}
}

// The expiry window is a day range the operator types, read in WIB and half-open,
// exactly like the other two panel lists.
func TestListSubscribers_TurnsTheExpiryDaysIntoAHalfOpenWindow(t *testing.T) {
	t.Parallel()

	f := newFixture()

	_, err := f.subscribersReader.ListSubscribers(context.Background(),
		&dto.AdminSubscriberFilter{ExpiresFrom: "2026-10-23", ExpiresTo: "2026-10-23"})
	if err != nil {
		t.Fatalf("ListSubscribers: %v", err)
	}

	asked := f.subscribers.asked[0]
	if asked.ExpiresFrom == nil || asked.ExpiresTo == nil {
		t.Fatalf("window = %+v, want both bounds", asked)
	}
	// 23 October in WIB starts at 22 October 17:00 UTC.
	if want := time.Date(2026, time.October, 22, 17, 0, 0, 0, time.UTC); !asked.ExpiresFrom.Equal(want) {
		t.Fatalf("expires_from = %s, want %s", asked.ExpiresFrom, want)
	}
	if want := asked.ExpiresFrom.Add(24 * time.Hour); !asked.ExpiresTo.Equal(want) {
		t.Fatalf("expires_to = %s, want one day after expires_from (%s)", asked.ExpiresTo, want)
	}
}

func TestListSubscribers_RefusesAFilterItCannotAnswer(t *testing.T) {
	t.Parallel()

	f := newFixture()

	cases := []struct {
		name   string
		filter dto.AdminSubscriberFilter
		field  string
	}{
		{
			name:   "not a phone number",
			filter: dto.AdminSubscriberFilter{PhoneNumber: "bukan-nomor"},
			field:  "phone_number",
		},
		{
			name:   "expires_from is not a day",
			filter: dto.AdminSubscriberFilter{ExpiresFrom: "23-10-2026"},
			field:  "expires_from",
		},
		{
			name:   "expires_to is not a day",
			filter: dto.AdminSubscriberFilter{ExpiresTo: "kemarin"},
			field:  "expires_to",
		},
		{
			name: "the range runs backwards",
			filter: dto.AdminSubscriberFilter{
				ExpiresFrom: "2026-10-24", ExpiresTo: "2026-10-23",
			},
			field: "expires_from",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := f.subscribersReader.ListSubscribers(context.Background(), &testCase.filter)
			if !errors.Is(err, service.ErrFilterInvalid) {
				t.Fatalf("error = %v, want ErrFilterInvalid", err)
			}

			var refused *service.FilterError
			if !errors.As(err, &refused) {
				t.Fatalf("error = %v, want the filter's own reason", err)
			}
			if refused.Field != testCase.field {
				t.Fatalf("refused field = %q, want %q", refused.Field, testCase.field)
			}
		})
	}

	// A refused filter must not reach the database at all.
	if len(f.subscribers.asked) != 0 {
		t.Fatalf("repository was asked %d times for a refused filter", len(f.subscribers.asked))
	}
}

func TestListSubscribers_BoundsThePageLikeEveryOtherPanelList(t *testing.T) {
	t.Parallel()

	f := newFixture()
	f.subscribers.rows = []repository.SubscriberAggregate{subscriberRow(testPhone, f.clock.now, 1)}

	if _, err := f.subscribersReader.ListSubscribers(context.Background(),
		&dto.AdminSubscriberFilter{PageSize: 5000}); err != nil {
		t.Fatalf("ListSubscribers: %v", err)
	}
	if got := f.subscribers.asked[0].PageSize; got != 100 {
		t.Fatalf("page_size = %d, want the cap 100", got)
	}

	if _, err := f.subscribersReader.ListSubscribers(context.Background(),
		&dto.AdminSubscriberFilter{}); err != nil {
		t.Fatalf("ListSubscribers: %v", err)
	}
	if got := f.subscribers.asked[1].Page; got != 1 {
		t.Fatalf("page = %d, want 1", got)
	}
}

// Verify answers the one question the list cannot: does FreeRADIUS hold the same
// end the application's records do? A buyer whose Active Period was edited by hand
// is exactly who this is for.
func TestVerifySubscriber_ComparesTheAppRecordWithFreeRADIUS(t *testing.T) {
	t.Parallel()

	t.Run("the same instant matches", func(t *testing.T) {
		f := newFixture()
		appExpiry := f.clock.now.Add(10 * time.Hour)
		f.subscribers.expiration = &appExpiry
		f.subscriberRadius.expirations[testPhone] = provisioning.Expiration{ExpiresAt: appExpiry, Found: true}

		verification, err := f.subscribersReader.VerifySubscriber(context.Background(), testPhone)
		if err != nil {
			t.Fatalf("VerifySubscriber: %v", err)
		}
		if !verification.Match {
			t.Fatalf("match = false, want true for two equal expirations")
		}
		if verification.AppExpiry == nil || *verification.AppExpiry != appExpiry.Format(time.RFC3339) {
			t.Fatalf("app_expiry = %v", verification.AppExpiry)
		}
		if verification.FreeRADIUSExpiry == nil ||
			*verification.FreeRADIUSExpiry != appExpiry.Format(time.RFC3339) {
			t.Fatalf("freeradius_expiry = %v", verification.FreeRADIUSExpiry)
		}
	})

	t.Run("a different instant does not match", func(t *testing.T) {
		f := newFixture()
		appExpiry := f.clock.now.Add(10 * time.Hour)
		f.subscribers.expiration = &appExpiry
		f.subscriberRadius.expirations[testPhone] = provisioning.Expiration{
			ExpiresAt: appExpiry.Add(time.Minute), Found: true,
		}

		verification, err := f.subscribersReader.VerifySubscriber(context.Background(), testPhone)
		if err != nil {
			t.Fatalf("VerifySubscriber: %v", err)
		}
		if verification.Match {
			t.Fatal("match = true, want false for two different expirations")
		}
	})

	t.Run("an account FreeRADIUS does not know is not a match", func(t *testing.T) {
		f := newFixture()
		appExpiry := f.clock.now.Add(10 * time.Hour)
		f.subscribers.expiration = &appExpiry

		verification, err := f.subscribersReader.VerifySubscriber(context.Background(), testPhone)
		if err != nil {
			t.Fatalf("VerifySubscriber: %v", err)
		}
		if verification.Match {
			t.Fatal("match = true, want false when FreeRADIUS holds no expiration")
		}
		if verification.FreeRADIUSExpiry != nil {
			t.Fatalf("freeradius_expiry = %v, want null", *verification.FreeRADIUSExpiry)
		}
	})

	t.Run("a phone the application never sold to has no app record", func(t *testing.T) {
		f := newFixture()
		f.subscriberRadius.expirations[testPhone] = provisioning.Expiration{
			ExpiresAt: f.clock.now.Add(time.Hour), Found: true,
		}

		verification, err := f.subscribersReader.VerifySubscriber(context.Background(), testPhone)
		if err != nil {
			t.Fatalf("VerifySubscriber: %v", err)
		}
		if verification.AppExpiry != nil {
			t.Fatalf("app_expiry = %v, want null", *verification.AppExpiry)
		}
		if verification.Match {
			t.Fatal("match = true, want false when the application has no record")
		}
	})
}

// "Cannot verify" is not "not active": a FreeRADIUS outage must not be rendered as
// a buyer whose account is fine being marked expired (PRD slice 2 butir 3).
func TestVerifySubscriber_ReportsABrokenFreeRADIUSAsUnavailable(t *testing.T) {
	t.Parallel()

	f := newFixture()
	appExpiry := f.clock.now.Add(time.Hour)
	f.subscribers.expiration = &appExpiry
	f.subscriberRadius.err = errors.New("mysql is down")

	_, err := f.subscribersReader.VerifySubscriber(context.Background(), testPhone)
	if !errors.Is(err, service.ErrVerifyUnavailable) {
		t.Fatalf("error = %v, want ErrVerifyUnavailable", err)
	}
}

func TestVerifySubscriber_RefusesAPhoneNumberThatIsNotOne(t *testing.T) {
	t.Parallel()

	f := newFixture()

	if _, err := f.subscribersReader.VerifySubscriber(context.Background(), "bukan-nomor"); !errors.Is(err, phone.ErrInvalid) {
		t.Fatalf("error = %v, want phone.ErrInvalid", err)
	}
}

// Verify answers for the canonical form too, so a link copied from a support ticket
// with the buyer's own formatting still works.
func TestVerifySubscriber_NormalisesThePhoneNumber(t *testing.T) {
	t.Parallel()

	f := newFixture()
	f.subscriberRadius.expirations[testPhone] = provisioning.Expiration{
		ExpiresAt: f.clock.now.Add(time.Hour), Found: true,
	}

	if _, err := f.subscribersReader.VerifySubscriber(context.Background(), "0812-0000-0001"); err != nil {
		t.Fatalf("VerifySubscriber: %v", err)
	}
	if len(f.subscribers.verified) != 1 || f.subscribers.verified[0] != testPhone {
		t.Fatalf("app record was read for %v, want %q", f.subscribers.verified, testPhone)
	}
}

// fakeSubscriberRadius stands in for the FreeRADIUS read port with one expiration
// per Phone Number, which the provisioning fake cannot do (it answers one value
// for every number).
type fakeSubscriberRadius struct {
	expirations map[string]provisioning.Expiration
	err         error
}

func (r *fakeSubscriberRadius) Expiration(
	_ context.Context,
	phoneNumber string,
) (provisioning.Expiration, error) {
	if r.err != nil {
		return provisioning.Expiration{}, r.err
	}
	return r.expirations[phoneNumber], nil
}
