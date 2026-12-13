package cache

import (
	"testing"
	"time"
)

func TestTTLCacheExpiration(t *testing.T) {
	c := NewTTLCache[string, string](5 * time.Minute)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	c.nowFunc = func() time.Time { return now }

	c.Set("banks:NG", "wema")
	if v, ok := c.Get("banks:NG"); !ok || v != "wema" {
		t.Fatalf("expected cached value 'wema', got %q (ok=%v)", v, ok)
	}

	now = now.Add(6 * time.Minute)
	if _, ok := c.Get("banks:NG"); ok {
		t.Fatal("expected expired entry to miss")
	}
}
