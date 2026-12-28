package ratelimit

import (
	"testing"
	"time"
)

// TestLimiterBoundsRateAndConcurrency checks fixed-window rollover, global and
// per-subject slots, safe release and fail-closed eviction at the key limit.
// TestLimiterBoundsRateAndConcurrency проверяет смену окна, глобальные и
// персональные слоты, освобождение и закрытый отказ при лимите ключей.
func TestLimiterBoundsRateAndConcurrency(t *testing.T) {
	now := time.Date(2026, 8, 4, 12, 0, 0, 0, time.UTC)
	limiter := New(Config{Window: time.Minute, Limit: 2, MaximumKeys: 2, PreAuthConcurrency: 1, GlobalHTTPConcurrency: 2, PerSubjectHTTPConcurrency: 1, GlobalWebSocketConcurrency: 2, PerSubjectWebSocketConcurrency: 1})
	limiter.now = func() time.Time { return now }
	if !limiter.Allow("actor-a") || !limiter.Allow("actor-a") || limiter.Allow("actor-a") {
		t.Fatal("fixed window limit is not closed")
	}
	release, ok := limiter.AcquireHTTP("actor-a")
	if !ok {
		t.Fatal("first concurrency slot was rejected")
	}
	if _, ok := limiter.AcquireHTTP("actor-a"); ok {
		t.Fatal("second subject HTTP slot was accepted")
	}
	otherRelease, ok := limiter.AcquireHTTP("actor-b")
	if !ok {
		t.Fatal("one subject exhausted another subject quota")
	}
	otherRelease()
	release()
	if release, ok := limiter.AcquireHTTP("actor-a"); !ok {
		t.Fatal("released concurrency slot was not reusable")
	} else {
		release()
	}
	now = now.Add(time.Minute)
	if !limiter.Allow("actor-a") {
		t.Fatal("new fixed window was rejected")
	}
	if !limiter.Allow("actor-b") || limiter.Allow("actor-c") {
		t.Fatal("bounded key registry did not fail closed while all keys were current")
	}
	now = now.Add(time.Minute)
	if !limiter.Allow("actor-c") {
		t.Fatal("expired inactive key was not cleaned deterministically")
	}
}

// TestRetryWindowDoesNotSlide verifies that rejected attempts do not extend a window or consume the next one.
// TestRetryWindowDoesNotSlide проверяет, что отказ не сдвигает окно и не расходует следующий лимит.
func TestRetryWindowDoesNotSlide(t *testing.T) {
	now := time.Unix(1, 0)
	limiter := New(Config{Window: time.Minute, Limit: 1, MaximumKeys: 1, PreAuthConcurrency: 1,
		GlobalHTTPConcurrency: 2, PerSubjectHTTPConcurrency: 1, GlobalWebSocketConcurrency: 2, PerSubjectWebSocketConcurrency: 1})
	limiter.now = func() time.Time { return now }
	if !limiter.Allow("first") {
		t.Fatal("initial request rejected")
	}
	now = now.Add(25500 * time.Millisecond)
	if ok, wait := limiter.AllowWithRetry("first"); ok || wait != 34500*time.Millisecond {
		t.Fatalf("unexpected remaining interval: %v, %v", ok, wait)
	}
	if ok, wait := limiter.AllowWithRetry("second"); ok || wait != 0 {
		t.Fatalf("other subject obtained a window: %v, %v", ok, wait)
	}
	now = now.Add(34500 * time.Millisecond)
	if ok, wait := limiter.AllowWithRetry("first"); !ok || wait != 0 {
		t.Fatalf("new window was not admitted: %v, %v", ok, wait)
	}
}
