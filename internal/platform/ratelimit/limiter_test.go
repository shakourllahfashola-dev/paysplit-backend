package ratelimit

import (
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func TestKeyedLimiterEnforcesBurst(t *testing.T) {
	lim := NewKeyedLimiter(rate.Every(time.Minute), 3, 5*time.Minute)

	for i := range 3 {
		if !lim.Allow("login:user@example.com") {
			t.Fatalf("expected request %d within burst to pass", i+1)
		}
	}
	if lim.Allow("login:user@example.com") {
		t.Fatal("expected 4th request to be rate-limited")
	}
	if !lim.Allow("login:other@example.com") {
		t.Fatal("expected independent key to have its own bucket")
	}
}
