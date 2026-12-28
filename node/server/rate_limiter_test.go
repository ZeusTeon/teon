package server

import "testing"

func TestRateLimiterRejectsAfterLimit(t *testing.T) {
	limiter := NewRateLimiter(2)

	if !limiter.Allow("client-a") {
		t.Fatal("expected first request to pass")
	}
	if !limiter.Allow("client-a") {
		t.Fatal("expected second request to pass")
	}
	if limiter.Allow("client-a") {
		t.Fatal("expected third request to be rejected")
	}
	if !limiter.Allow("client-b") {
		t.Fatal("expected another client to pass")
	}
}
