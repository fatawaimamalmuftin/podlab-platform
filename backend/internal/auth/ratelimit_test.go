package auth

import "testing"

func TestRenderClientIPUsesFinalAddress(t *testing.T) {
	if got := renderClientIP("198.51.100.1, 203.0.113.20"); got != "203.0.113.20" {
		t.Fatalf("renderClientIP() = %q, want 203.0.113.20", got)
	}
	if got := renderClientIP("not-an-ip, 203.0.113.21"); got != "203.0.113.21" {
		t.Fatalf("renderClientIP() with malformed prefix = %q, want 203.0.113.21", got)
	}
	if got := renderClientIP("203.0.113.21, not-an-ip"); got != "" {
		t.Fatalf("renderClientIP() with malformed final address = %q, want empty", got)
	}
	if got := renderClientIP("not-an-ip"); got != "" {
		t.Fatalf("renderClientIP() with invalid chain = %q, want empty", got)
	}
}

func TestVercelClientIPRejectsProxyChains(t *testing.T) {
	if got := vercelClientIP("203.0.113.22"); got != "203.0.113.22" {
		t.Fatalf("vercelClientIP() = %q, want 203.0.113.22", got)
	}
	if got := vercelClientIP("203.0.113.22, 198.51.100.22"); got != "" {
		t.Fatalf("vercelClientIP() accepted a proxy chain: %q", got)
	}
	if got := vercelClientIP("not-an-ip"); got != "" {
		t.Fatalf("vercelClientIP() accepted invalid IP: %q", got)
	}
}
