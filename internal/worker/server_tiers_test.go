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
	tiers := map[string]bool{}

	for _, ts := range servers {
		if ts.Server == nil {
			t.Fatal("NewServers returned a nil server")
		}

		if seen[ts.Server] {
			t.Fatal("NewServers returned duplicate server instances — tiers must be isolated")
		}

		seen[ts.Server] = true
		tiers[ts.Tier] = true
	}

	for _, want := range []string{QueueCritical, QueueDefault, QueueLow} {
		if !tiers[want] {
			t.Errorf("no server labeled for tier %q — labels must be intrinsic, not positional", want)
		}
	}
}
