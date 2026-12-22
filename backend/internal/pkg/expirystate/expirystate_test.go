package expirystate_test

import (
	"testing"
	"time"

	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/expirystate"
)

// The boundary is the whole point of this package: two surfaces (Account Status
// and the panel's subscriber list) must agree on when an Active Period is
// "almost over", so the edges are pinned rather than sampled.
func TestClassify_PinsTheWarningWindowEdges(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 23, 8, 0, 0, 0, time.UTC)
	warning := 24 * time.Hour

	cases := []struct {
		name      string
		expiresAt time.Time
		want      expirystate.State
	}{
		{name: "well beyond the window is active", expiresAt: now.Add(25 * time.Hour), want: expirystate.StateActive},
		{name: "one nanosecond beyond the window is still active", expiresAt: now.Add(warning + time.Nanosecond), want: expirystate.StateActive},
		{name: "exactly the window is almost over", expiresAt: now.Add(warning), want: expirystate.StateExpiring},
		{name: "one nanosecond inside the window is almost over", expiresAt: now.Add(warning - time.Nanosecond), want: expirystate.StateExpiring},
		{name: "exactly now is expired", expiresAt: now, want: expirystate.StateExpired},
		{name: "a passed expiration is expired", expiresAt: now.Add(-time.Minute), want: expirystate.StateExpired},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			if got := expirystate.Classify(testCase.expiresAt, now, warning); got != testCase.want {
				t.Fatalf("Classify(%s) = %q, want %q",
					testCase.expiresAt.Sub(now), got, testCase.want)
			}
		})
	}
}

// The remaining time is measured against the caller's clock, never the wall
// clock: both surfaces compute their state from the injected clock.
func TestClassify_UsesTheCallersClock(t *testing.T) {
	t.Parallel()

	expiresAt := time.Date(2026, time.October, 24, 8, 0, 0, 0, time.UTC)
	warning := 24 * time.Hour

	if got := expirystate.Classify(expiresAt, expiresAt.Add(-48*time.Hour), warning); got != expirystate.StateActive {
		t.Fatalf("two days before the end = %q, want %q", got, expirystate.StateActive)
	}
	if got := expirystate.Classify(expiresAt, expiresAt, warning); got != expirystate.StateExpired {
		t.Fatalf("at the end = %q, want %q", got, expirystate.StateExpired)
	}
}
