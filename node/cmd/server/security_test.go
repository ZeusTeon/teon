package main

import "testing"

func TestWalletHTTPExceptionIsRestrictedToLoopback(t *testing.T) {
	for _, test := range []struct {
		bind, url string
		allowed   bool
	}{
		{"127.0.0.1", "http://localhost:8080", true},
		{"::1", "http://[::1]:8080", true},
		{"0.0.0.0", "http://localhost:8080", false},
		{"::", "http://localhost:8080", false},
		{"127.0.0.1", "http://example.com", false},
		{"127.0.0.1", "http://localhost.evil.example:8080", false},
		{"127.0.0.1", "http://user:secret@localhost:8080", false},
		{"0.0.0.0", "https://teon.nexus", true},
	} {
		if got := isSafeWalletEndpoint(test.bind, test.url); got != test.allowed {
			t.Errorf("%s %s: got %v", test.bind, test.url, got)
		}
	}
}
