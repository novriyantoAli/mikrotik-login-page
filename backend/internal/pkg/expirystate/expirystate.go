// Package expirystate holds the one rule that turns an Active Period end into the
// three states the interface shows: active, expiring, expired.
//
// It is a package rather than a private helper because two surfaces answer the
// same question — Account Status (ADR 0017) and the Admin Panel's subscriber
// list — and a second copy of the comparison is how "almost over" starts meaning
// two different things in one deployment. There is no "none" state here: an
// absent expiration is the caller's own empty state, not a fourth way to be
// expired.
package expirystate

import "time"

// State is how an Active Period reads at one instant.
type State string

// The three states an existing expiration can be in.
const (
	// StateActive means the Active Period ends later than the warning window.
	StateActive State = "active"
	// StateExpiring means it ends within the warning window but not yet.
	StateExpiring State = "expiring"
	// StateExpired means the expiration has passed.
	StateExpired State = "expired"
)

// Classify reports where expiresAt stands relative to now. The boundary is
// `<=`, so an Active Period with exactly the warning window left is already
// "expiring" and one that ends exactly now is "expired" — the same comparison
// the Login Page makes, so both surfaces flip on the same second.
func Classify(expiresAt, now time.Time, warning time.Duration) State {
	switch remaining := expiresAt.Sub(now); {
	case remaining <= 0:
		return StateExpired
	case remaining <= warning:
		return StateExpiring
	default:
		return StateActive
	}
}
