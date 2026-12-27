package worker

import "testing"

// Ref: japaconnect-engineering/sections/11-job-queue-asynq.md (Amendment 2026-12-27).
func TestNewServersOnePerTier(t *testing.T) {
	t.Parallel()

	servers := NewServers(&Config{
		RedisAddr:           "localhost:6379",
		CriticalConcurrency: 10,
		DefaultConcurrency:  5,
		LowConcurrency:      2,
	})

	if len(servers) != 3 {
		t.Fatalf("NewServers returned %d servers, want 3 (one per tier)", len(servers))
	}

	seen := map[any]bool{}

	for _, srv := range servers {
		if srv == nil {
			t.Fatal("NewServers returned a nil server")
		}

		if seen[srv] {
			t.Fatal("NewServers returned duplicate server instances — tiers must be isolated")
		}

		seen[srv] = true
	}
}
